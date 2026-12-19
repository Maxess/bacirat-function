"""The 7:30 cut repair must accept exactly the reviewed pack and refuse everything else.

It replaces two modules of a live Recorder through a read-only bind mount and restarts only that
service, so a wrong pack or a drifted install has to fail closed - before any file or unit changes.
"""
import importlib.util
import shutil
import subprocess
import sys
import tempfile
import unittest
from io import BytesIO
from pathlib import Path
from zipfile import ZipFile

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'server' / 'recorder'))
INSTALLER = ROOT / 'server' / 'recorder' / 'repair-cut-v0.4.23-r3.py'
BUILD = ROOT / 'scripts' / 'build-managed-school.py'
STOCK = ROOT / 'artifacts' / 'baci-classroom-recorder-v0.4.23.zip'


def load_installer():
    spec = importlib.util.spec_from_file_location('cut_repair', INSTALLER)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class CutRepairTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory()
        out = Path(cls.temp.name)
        subprocess.run([sys.executable, str(BUILD), '--cut-repair', '--output-dir', str(out)],
                       check=True, capture_output=True)
        cls.pack = out / 'baci-classroom-recorder-cut-v0.4.23-r3.zip'
        cls.cut = load_installer()

    @classmethod
    def tearDownClass(cls):
        cls.temp.cleanup()

    def test_the_pack_is_reproducible_from_the_pin(self):
        # A rebuild must reproduce the exact bytes the installer refuses anything else than.
        with tempfile.TemporaryDirectory() as other:
            subprocess.run([sys.executable, str(BUILD), '--cut-repair', '--output-dir', other],
                           check=True, capture_output=True)
            rebuilt = Path(other) / self.pack.name
            self.assertEqual(rebuilt.read_bytes(), self.pack.read_bytes())
        self.assertIn(f"PATCH_SHA256 = '{__import__('hashlib').sha256(self.pack.read_bytes()).hexdigest()}'",
                      INSTALLER.read_text(encoding='utf-8'))

    def test_it_carries_only_the_two_reviewed_modules_and_the_guards(self):
        with ZipFile(self.pack) as archive:
            self.assertEqual(set(archive.namelist()),
                             {'capture.py', 'recording.py', 'inventories.json', 'maintenance.py'})
            recorded = archive.read('recording.py')
            captured = archive.read('capture.py')
        # The repair must not reintroduce the boundary stall, nor lose the 7:30 part length.
        self.assertNotIn(b"'-segment_format_options'", captured)
        self.assertIn(b'PART_SECONDS = 450', captured)
        self.assertIn(b'DRAIN_SECONDS, DRAIN_TRIES = 20.0, 2', captured)
        self.assertIn(b'class Oversize(CaptureError)', captured)
        self.assertIn(b"return 'size' if getattr(error, 'oversize', False) else 'capture'", recorded)

    def test_the_reviewed_pack_is_accepted(self):
        up, inventories, files = self.cut.read_patch(self.pack)
        self.assertEqual(sorted(files), ['capture.py', 'recording.py'])
        # One inventory per baseline, because r3/r4 differ from the stock zip in seven files.
        self.assertEqual(sorted(inventories), ['r3', 'r4'])
        for name, inventory in inventories.items():
            self.assertEqual(set(inventory), up.PROGRAM | up.UNITS, name)
            self.assertEqual(len(inventory), 34)

    def test_every_install_a_school_can_have_is_accepted_and_a_modified_one_is_not(self):
        import hashlib
        import tempfile
        up, inventories, _ = self.cut.read_patch(self.pack)

        def verdict(pack, http_fix, tamper=None):
            with tempfile.TemporaryDirectory() as temp:
                base = Path(temp) / '0.4.23'
                # What a school can have installed: r3 as shipped, or the as-shipped r4 (r3
                # plus its own reviewed scheduler, frozen beside the pack). The fresh r4 bundle
                # folds in both cut fixes and is deliberately refused: it needs no repair.
                with ZipFile(ROOT / 'artifacts' / 'baci-classroom-recorder-v0.4.23-r3.zip') as archive:
                    files = {name: archive.read(name) for name in archive.namelist()}
                if pack == '-r4':
                    files['recording.py'] = (ROOT / 'artifacts/candidates/cut-r3/recording-0.4.23-r4-as-shipped.py').read_bytes()
                elif pack == '-fresh':
                    with ZipFile(ROOT / 'artifacts' / 'baci-classroom-recorder-v0.4.23-r4.zip') as archive:
                        files = {name: archive.read(name) for name in archive.namelist()}
                for name, raw in files.items():
                    (base / name).parent.mkdir(parents=True, exist_ok=True)
                    (base / name).write_bytes(raw)
                if http_fix:
                    (base / 'transport.py').write_bytes((ROOT / 'server/recorder/transport.py').read_bytes())
                if tamper:
                    (base / tamper).write_bytes((base / tamper).read_bytes() + b'\n')
                recorded = hashlib.sha256((base / 'recording.py').read_bytes()).hexdigest()
                matched = [k for k, v in inventories.items() if recorded == v['recording.py']]
                if len(matched) != 1:
                    return None
                inventory, changed = inventories[matched[0]], []
                for name in sorted(up.PROGRAM):
                    found = hashlib.sha256((base / name).read_bytes()).hexdigest()
                    if name == 'transport.py' and found in self.cut.STOCK_TRANSPORT:
                        continue
                    if found != inventory[name]:
                        changed.append(name)
                return matched[0] if not changed else changed

        for pack in ('-r3', '-r4'):
            for http_fix in (False, True):
                self.assertIn(verdict(pack, http_fix), ('r3', 'r4'),
                              f'{pack} with http_fix={http_fix} must be recognised')
        self.assertEqual(verdict('-r4', True, 'archive.py'), ['archive.py'],
                         'a modified installed module must be refused')
        self.assertIsNone(verdict('-fresh', False),
                          'the fresh bundle already carries both cut fixes and needs no repair')

    def test_a_tampered_pack_is_refused_before_anything_runs(self):
        with tempfile.TemporaryDirectory() as temp:
            bad = Path(temp) / 'bad.zip'
            shutil.copy(self.pack, bad)
            with bad.open('ab') as fp:
                fp.write(b'\0')
            with self.assertRaisesRegex(ValueError, 'does not match the reviewed payload'):
                self.cut.read_patch(bad)

    def test_a_pack_with_the_wrong_layout_is_refused(self):
        # Same pin but a different member set: rebuild one by hand and point the pin at it.
        with ZipFile(self.pack) as archive:
            main = archive.read('maintenance.py')
            inventories = archive.read('inventories.json')
            recorded = archive.read('recording.py')
        payload = BytesIO()
        with ZipFile(payload, 'w') as archive:
            archive.writestr('recording.py', recorded)
            archive.writestr('inventories.json', inventories)
            archive.writestr('maintenance.py', main)
        with tempfile.TemporaryDirectory() as temp:
            bad = Path(temp) / 'extra.zip'
            bad.write_bytes(payload.getvalue())
            self.cut.PATCH_SHA256 = __import__('hashlib').sha256(bad.read_bytes()).hexdigest()
            try:
                with self.assertRaisesRegex(ValueError, 'Unexpected layout'):
                    self.cut.read_patch(bad)
            finally:
                spec = importlib.util.spec_from_file_location('cut_again', INSTALLER)
                fresh = importlib.util.module_from_spec(spec)
                spec.loader.exec_module(fresh)
                self.cut.PATCH_SHA256 = fresh.PATCH_SHA256

    def test_only_the_two_modules_are_bound_over_the_release(self):
        repair = (ROOT / 'server' / 'recorder' / 'repair-cut-v0.4.23-r3.py').read_text(encoding='utf-8')
        self.assertIn("FIXED = ('capture.py', 'recording.py')", repair)
        self.assertIn("DROPIN = '71-cut-r3.conf'", repair)
        self.assertIn("BindReadOnlyPaths={self.patch / name}:{self.base / name}", repair)
        # Only the Recorder is stopped; the renderer and the SFU must not be touched.
        self.assertIn("up.sys_command('systemctl', 'stop', up.RECORDER)", repair)
        self.assertNotIn("'stop', up.POSTPROCESS", repair)
        self.assertNotIn("'stop', SFU", repair)

    def test_it_refuses_a_second_application(self):
        repair = (ROOT / 'server' / 'recorder' / 'repair-cut-v0.4.23-r3.py').read_text(encoding='utf-8')
        self.assertIn("'A cut repair or a custom drop-in already exists. Do not apply again.'", repair)

    def test_the_stock_baselines_are_the_reviewed_installs(self):
        import hashlib
        cut = self.cut
        stock = ZipFile(STOCK)
        self.assertTrue(hashlib.sha256(stock.read('capture.py')).hexdigest().startswith(cut.STOCK_CAPTURE))
        with ZipFile(ROOT / 'artifacts' / 'baci-classroom-recorder-v0.4.23-r3.zip') as archive:
            self.assertTrue(hashlib.sha256(archive.read('recording.py')).hexdigest().startswith(cut.STOCK_RECORDING['r3']))
            # capture.py is identical in the stock packs, so one constant covers every install.
            self.assertEqual(hashlib.sha256(archive.read('capture.py')).hexdigest(), hashlib.sha256(stock.read('capture.py')).hexdigest())
        # The as-shipped r4 a school can be running is r3 plus its own reviewed scheduler.
        as_shipped = (ROOT / 'artifacts/candidates/cut-r3/recording-0.4.23-r4-as-shipped.py').read_bytes()
        self.assertTrue(hashlib.sha256(as_shipped).hexdigest().startswith(cut.STOCK_RECORDING['r4']))


if __name__ == '__main__':
    unittest.main()
