"""Phase 5 release, SQLite and lifecycle acceptance tests (stdlib only)."""
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import sys
import tarfile
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
NATIVE = ROOT / "release" / "native"
VERIFIER = NATIVE / "verify_release.py"
SQLITE = NATIVE / "sqlite_state.py"


def run(command, **kwargs):
    return subprocess.run(command, capture_output=True, text=True, **kwargs)


class Phase5ReleaseTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory(prefix="phase5-release-test-")
        cls.work = Path(cls.temp.name)
        cls.private = cls.work / "signing-key.pem"
        cls.public = cls.work / "public-key.pem"
        subprocess.run(["openssl", "genpkey", "-algorithm", "ED25519", "-out", str(cls.private)], check=True, capture_output=True)
        subprocess.run(["openssl", "pkey", "-in", str(cls.private), "-pubout", "-out", str(cls.public)], check=True, capture_output=True)

    @classmethod
    def tearDownClass(cls):
        cls.temp.cleanup()

    def make_archive(self, name="signed", revision=1):
        folder = self.work / name
        bundle = folder / "bundle"
        (bundle / "books").mkdir(parents=True)
        for filename in ("install.sh", "update.sh", "easy-install.sh", "school-bridge.sh", "verify_release.py", "sqlite_state.py", "README.fa.md", "PARITY.fa.md"):
            shutil.copy2(NATIVE / filename, bundle / filename)
        shutil.copy2(NATIVE / "books" / "pdf-resources.zip", bundle / "books" / "pdf-resources.zip")
        # The update harness only needs an executable smoke-test binary; using
        # /bin/true keeps this test independent of a Go compiler.
        (bundle / "baci-linux-amd64.gz").write_bytes(gzip.compress(Path("/bin/true").read_bytes(), mtime=0))
        lines = []
        for filename in ("baci-linux-amd64.gz", "books/pdf-resources.zip"):
            lines.append("%s  %s" % (hashlib.sha256((bundle / filename).read_bytes()).hexdigest(), filename))
        (bundle / "SHA256SUMS").write_text("\n".join(lines) + "\n")
        subprocess.run(["python3", str(VERIFIER), "write-manifest", str(bundle), "--revision", str(revision)], check=True, capture_output=True)
        subprocess.run(["python3", str(VERIFIER), "sign", str(bundle / "RELEASE.json"), "--key", str(self.private), "--output", str(bundle / "RELEASE.sig")], check=True, capture_output=True)
        archive = folder / (name + ".tar.gz")
        with tarfile.open(archive, "w:gz") as tar:
            tar.add(bundle, arcname="bundle")
        return archive, bundle

    def test_signed_archive_round_trip_and_tamper_refusal(self):
        archive, bundle = self.make_archive("round-trip")
        output = self.work / "round-trip-output"
        result = run(["python3", str(VERIFIER), "verify-archive", str(archive), "--public-key", str(self.public), "--output-dir", str(output)])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((output / "baci-linux-amd64.gz").read_bytes(), (bundle / "baci-linux-amd64.gz").read_bytes())
        (output / "baci-linux-amd64.gz").write_bytes(b"tampered")
        result = run(["python3", str(VERIFIER), "verify-directory", str(output), "--public-key", str(self.public)])
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("checksum", result.stderr)

    def test_unsafe_archive_and_duplicate_json_are_refused_before_extraction(self):
        archive, bundle = self.make_archive("unsafe")
        unsafe = self.work / "unsafe-path.tar.gz"
        with tarfile.open(unsafe, "w:gz") as tar:
            info = tarfile.TarInfo("../escape")
            info.size = 1
            tar.addfile(info, io.BytesIO(b"x"))
        output = self.work / "unsafe-output"
        result = run(["python3", str(VERIFIER), "verify-archive", str(unsafe), "--public-key", str(self.public), "--output-dir", str(output)])
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(output.exists())

        # A repeated slash is not a harmless alias: reject the raw archive
        # spelling even when the normalized inventory name and hash match.
        ambiguous = self.work / "ambiguous-path.tar.gz"
        with tarfile.open(archive, "r:gz") as source, tarfile.open(ambiguous, "w:gz") as target:
            for member in source.getmembers():
                data = source.extractfile(member).read() if member.isfile() else None
                if member.name == "bundle/books/pdf-resources.zip":
                    member.name = "bundle/books//pdf-resources.zip"
                target.addfile(member, io.BytesIO(data) if data is not None else None)
        ambiguous_output = self.work / "ambiguous-output"
        result = run(["python3", str(VERIFIER), "verify-archive", str(ambiguous), "--public-key", str(self.public), "--output-dir", str(ambiguous_output)])
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(ambiguous_output.exists())

        manifest = bundle / "RELEASE.json"
        value = json.loads(manifest.read_text())
        # Keep a valid inventory but make the JSON itself ambiguous.
        manifest.write_text('{"format":"baci-native-release/1","revision":1,"revision":1,"files":' + json.dumps(value["files"], sort_keys=True) + '}\n')
        (bundle / "RELEASE.sig").unlink()
        subprocess.run(["python3", str(VERIFIER), "sign", str(manifest), "--key", str(self.private), "--output", str(bundle / "RELEASE.sig")], check=True, capture_output=True)
        result = run(["python3", str(VERIFIER), "verify-directory", str(bundle), "--public-key", str(self.public)])
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("duplicate", result.stderr)

    def test_archive_collision_symlink_output_and_non_ed25519_key_are_refused(self):
        archive, bundle = self.make_archive("collision")
        collision = self.work / "collision.tar.gz"
        with tarfile.open(collision, "w:gz") as tar:
            tar.add(bundle, arcname="bundle")
            for name in ("prefix", "prefix/child"):
                info = tarfile.TarInfo("bundle/" + name)
                info.size = 1
                tar.addfile(info, io.BytesIO(b"x"))
        output = self.work / "collision-output"
        result = run(["python3", str(VERIFIER), "verify-archive", str(collision), "--public-key", str(self.public), "--output-dir", str(output)])
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(output.exists())

        outside = self.work / "outside"
        outside.mkdir()
        linked = self.work / "linked"
        linked.symlink_to(outside, target_is_directory=True)
        result = run(["python3", str(VERIFIER), "verify-archive", str(archive), "--public-key", str(self.public), "--output-dir", str(linked / "extract")])
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((outside / "extract").exists())

        rsa_private = self.work / "rsa-private.pem"
        rsa_public = self.work / "rsa-public.pem"
        subprocess.run(["openssl", "genpkey", "-algorithm", "RSA", "-pkeyopt", "rsa_keygen_bits:2048", "-out", str(rsa_private)], check=True, capture_output=True)
        subprocess.run(["openssl", "pkey", "-in", str(rsa_private), "-pubout", "-out", str(rsa_public)], check=True, capture_output=True)
        result = run(["python3", str(VERIFIER), "verify-directory", str(bundle), "--public-key", str(rsa_public)])
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Ed25519", result.stderr)

    def test_private_key_material_is_not_packaged(self):
        _, bundle = self.make_archive("key-check")
        before = (bundle / "RELEASE.json").read_bytes()
        (bundle / "accidental-key.pem").write_bytes(self.private.read_bytes())
        result = run(["python3", str(VERIFIER), "write-manifest", str(bundle), "--revision", "2"])
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual((bundle / "RELEASE.json").read_bytes(), before)
        self.assertNotIn("accidental-key.pem", (bundle / "RELEASE.json").read_text())

    def test_signed_end_to_end_update_harness(self):
        archive, _ = self.make_archive("harness")
        environment = dict(os.environ, BACI_NATIVE_TEST_ARCHIVE=str(archive), BACI_NATIVE_TEST_PUBLIC_KEY=str(self.public))
        result = run(["bash", str(ROOT / "tests" / "native-update.sh")], env=environment, timeout=120)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("PASS native existing-install update", result.stdout)

    def test_unit_templates_have_real_lifecycle_directives(self):
        for filename in ("install.sh", "update.sh", "fresh-install.sh"):
            text = (NATIVE / filename).read_text()
            for directive in ("Type=notify", "NotifyAccess=main", "WatchdogSec=30s", "StartLimitBurst", "core-health.sock" if filename == "install.sh" else "worker-health.sock"):
                self.assertIn(directive, text, filename)
        for filename in ("install.sh", "update.sh", "fresh-install.sh"):
            self.assertIn("flock -n 9", (NATIVE / filename).read_text(), filename)


class Phase5SQLiteTest(unittest.TestCase):
    def test_wal_backup_restore_and_interrupted_destination(self):
        with tempfile.TemporaryDirectory(prefix="phase5-sqlite-") as folder:
            root = Path(folder)
            source = root / "original.db"
            connection = sqlite3.connect(source)
            connection.execute("PRAGMA journal_mode=WAL")
            connection.execute("PRAGMA wal_autocheckpoint=0")
            connection.execute("PRAGMA foreign_keys=ON")
            connection.execute("CREATE TABLE parent(id TEXT PRIMARY KEY)")
            connection.execute("CREATE TABLE child(id TEXT PRIMARY KEY, parent_id TEXT REFERENCES parent(id))")
            connection.execute("INSERT INTO parent VALUES ('p')")
            connection.execute("INSERT INTO child VALUES ('c', 'p')")
            connection.commit()
            self.assertTrue(Path(str(source) + "-wal").exists())
            backup = root / "backup.db"
            restored = root / "restored.db"
            source_paths = [source, Path(str(source) + "-wal"), Path(str(source) + "-shm")]
            before = {path: path.read_bytes() if path.exists() else None for path in source_paths}
            result = run(["python3", str(SQLITE), "backup", str(source), str(backup)])
            self.assertEqual(result.returncode, 0, result.stderr)
            for path, raw in before.items():
                self.assertEqual(path.read_bytes() if path.exists() else None, raw, path.name)
            result = run(["python3", str(SQLITE), "restore", str(backup), str(restored)])
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(connection.execute("SELECT * FROM child").fetchall(), [("c", "p")])
            check = sqlite3.connect(restored)
            self.assertEqual(check.execute("SELECT * FROM child").fetchall(), [("c", "p")])
            self.assertEqual(check.execute("PRAGMA foreign_key_check").fetchall(), [])
            check.close()
            sentinel = root / "existing.db"
            sentinel.write_bytes(b"do-not-replace")
            result = run(["python3", str(SQLITE), "backup", str(source), str(sentinel)])
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(sentinel.read_bytes(), b"do-not-replace")
            orphan = root / "orphan.db"
            orphan_wal = Path(str(orphan) + "-wal")
            orphan_wal.write_bytes(b"keep-existing-sidecar")
            result = run(["python3", str(SQLITE), "backup", str(source), str(orphan)])
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(orphan_wal.read_bytes(), b"keep-existing-sidecar")
            self.assertFalse(orphan.exists())
            connection.close()

    def test_crashed_wal_backup_preserves_source_and_is_self_contained(self):
        with tempfile.TemporaryDirectory(prefix="phase5-crashed-wal-") as folder:
            root = Path(folder)
            source = root / "crashed.db"
            script = (
                "import sqlite3,sys,os;"
                "c=sqlite3.connect(sys.argv[1]);"
                "c.execute('PRAGMA journal_mode=WAL');"
                "c.execute('PRAGMA wal_autocheckpoint=0');"
                "c.execute('CREATE TABLE t(value TEXT)');"
                "c.execute('INSERT INTO t VALUES (?)', ('from-wal',));"
                "c.commit();os._exit(0)"
            )
            subprocess.run([sys.executable, "-c", script, str(source)], check=True)
            wal = Path(str(source) + "-wal")
            self.assertTrue(wal.exists())
            before = {path: path.read_bytes() for path in (source, wal)}
            backup = root / "backup.db"
            result = run(["python3", str(SQLITE), "backup", str(source), str(backup)])
            self.assertEqual(result.returncode, 0, result.stderr)
            for path, raw in before.items():
                self.assertEqual(path.read_bytes(), raw, path.name)
            self.assertFalse(Path(str(backup) + "-wal").exists())
            self.assertFalse(Path(str(backup) + "-shm").exists())

            restored = root / "restored.db"
            result = run(["python3", str(SQLITE), "restore", str(backup), str(restored)])
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertFalse(Path(str(backup) + "-wal").exists())
            connection = sqlite3.connect(restored)
            try:
                self.assertEqual(connection.execute("SELECT value FROM t").fetchall(), [("from-wal",)])
            finally:
                connection.close()

    def test_foreign_key_violation_is_not_accepted(self):
        with tempfile.TemporaryDirectory(prefix="phase5-fk-") as folder:
            path = Path(folder) / "bad.db"
            connection = sqlite3.connect(path)
            connection.execute("PRAGMA foreign_keys=OFF")
            connection.execute("CREATE TABLE parent(id TEXT PRIMARY KEY)")
            connection.execute("CREATE TABLE child(parent_id TEXT REFERENCES parent(id))")
            connection.execute("INSERT INTO child VALUES ('missing')")
            connection.commit()
            connection.close()
            result = run(["python3", str(SQLITE), "check", str(path)])
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("foreign_key_check", result.stderr)


if __name__ == "__main__":
    unittest.main()
