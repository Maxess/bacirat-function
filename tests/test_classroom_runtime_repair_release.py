from __future__ import annotations

import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from zipfile import ZipFile

ROOT = Path(__file__).resolve().parents[1]
ARTIFACTS = ROOT / 'artifacts'
SOURCE = ROOT / 'release/classroom-runtime-repair/school-plugins.php'
BASE_PLUGIN = ARTIFACTS / 'school-classroom-plugin-v0.4.32-base-669d5ab6.zip'
UPDATE = ARTIFACTS / 'baci-plugin-manager-update-v0.1.42.zip'
FULL = ARTIFACTS / 'baci-plugin-manager-v0.1.42.zip'
BUNDLE = ARTIFACTS / 'baci-classroom-site-repair-v0.1.42.zip'
SUMS = ARTIFACTS / 'SHA256SUMS-classroom-runtime-repair-v0.1.42.txt'
BASE_UPDATE = ARTIFACTS / 'reference/baci-plugin-manager-update-v0.1.39-669d5ab6.zip'
BASE_FULL = ARTIFACTS / 'reference/baci-plugin-manager-v0.1.39-669d5ab6.zip'
GATEWAY = 'plugins/school-plugins.php'


def sha(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sums(raw: bytes) -> dict[str, str]:
    result = {}
    for line in raw.decode('ascii').splitlines():
        digest, name = line.split('  ', 1)
        result[name] = digest
    return result


class ClassroomRuntimeRepairReleaseTest(unittest.TestCase):
    def test_published_hashes_and_pinned_inputs(self):
        expected = {
            UPDATE.name: '743adc676eeec2cd4c15d7cd438b3e52077a1c919ae2f80c8bdda41959e6f127',
            FULL.name: 'ec92b482cd613b21476d74f85dd34eb95f001f77d6f3bdd6bec948aa694c686c',
            BASE_PLUGIN.name: '28aa94b4cbe5c08da7f01cf957a2bd95a6be56452f090388120ec0b24363d2aa',
            BUNDLE.name: '8c5493337472ede049ffb0664c1e4b445c6e9a0f697cb5d39553590362efa328',
        }
        self.assertEqual(sums(SUMS.read_bytes()), expected)
        for name, digest in expected.items():
            self.assertEqual(sha((ARTIFACTS / name).read_bytes()), digest, name)
        self.assertEqual(sha(BASE_UPDATE.read_bytes()), 'a024f9590e8ace30c884f7090bce60b3dab57718e168d06af268c14103a680e3')
        self.assertEqual(sha(BASE_FULL.read_bytes()), '4293bbd813aefdd839a474df6f947a14c37c78c490ed77e3277a7e58dc484a54')

    def test_manager_archives_are_exact_039_overlays_except_for_reviewed_gateway(self):
        source = SOURCE.read_bytes()
        self.assertIn(b"const MPM_VERSION = '0.1.42';", source)
        self.assertIn(b'function mpm_classroom_idle_report', source)
        self.assertIn(b'function mpm_reconcile_idle_runtime', source)
        for release, baseline in ((UPDATE, BASE_UPDATE), (FULL, BASE_FULL)):
            with ZipFile(release) as new, ZipFile(baseline) as old:
                self.assertCountEqual(new.namelist(), old.namelist())
                self.assertEqual([name for name in new.namelist() if new.read(name) != old.read(name)], [GATEWAY])
                self.assertEqual(new.read(GATEWAY), source)
        with ZipFile(UPDATE) as update, ZipFile(FULL) as full:
            for name in update.namelist():
                self.assertEqual(update.read(name), full.read(name), name)

    def test_exact_032_base_and_known_published_032_variant_are_pinned(self):
        with ZipFile(BASE_PLUGIN) as archive:
            manifest_raw = archive.read('plugin.json')
            manifest = json.loads(manifest_raw)
            self.assertEqual(manifest['version'], '0.4.32')
            self.assertEqual(sha(manifest_raw), '147d3d3ef5af698aad4df10d29861521b69a006ed65447ae9a3e78f714288ed1')
            self.assertEqual(len(manifest['files']), 37)
            self.assertCountEqual(archive.namelist(), ['plugin.json', *manifest['files']])
            for name, digest in manifest['files'].items():
                self.assertEqual(sha(archive.read(name)), digest, name)
        gateway = SOURCE.read_bytes()
        self.assertIn(b"'0.4.32' => '147d3d3ef5af698aad4df10d29861521b69a006ed65447ae9a3e78f714288ed1'", gateway)
        self.assertIn(b"ff60381e1db0c306c40a549c530275807f15994c2fe3d51314fe1dc09e51dc85", gateway)
        # The already-published manager-side .32 variant remains accepted too.
        with ZipFile(ARTIFACTS / 'school-classroom-plugin-v0.4.32.zip') as archive:
            self.assertEqual(json.loads(archive.read('plugin.json'))['version'], '0.4.32')

    def test_bundle_contains_only_the_update_pair_guide_and_inner_checksums(self):
        inner_names = ['baci-plugin-manager-update-v0.1.42.zip',
                       'school-classroom-plugin-v0.4.32.zip', 'START-HERE-fa.txt']
        with ZipFile(BUNDLE) as archive:
            self.assertCountEqual(archive.namelist(), [*inner_names, 'SHA256SUMS.txt'])
            self.assertEqual(archive.read(inner_names[0]), UPDATE.read_bytes())
            self.assertEqual(archive.read(inner_names[1]), BASE_PLUGIN.read_bytes())
            self.assertIn(b'669d5ab6cdc77f1019698edba0d084c860c6f3fc', archive.read('START-HERE-fa.txt'))
            self.assertEqual(sums(archive.read('SHA256SUMS.txt')),
                             {name: sha(archive.read(name)) for name in inner_names})

    def test_builder_reproduces_all_archives_byte_for_byte(self):
        names = [UPDATE.name, FULL.name, BASE_PLUGIN.name, BUNDLE.name, SUMS.name]
        with tempfile.TemporaryDirectory() as temp:
            subprocess.run([sys.executable, str(ROOT / 'scripts/build-classroom-runtime-repair.py'),
                            '--output-dir', temp], check=True, cwd=ROOT)
            for name in names:
                self.assertEqual(Path(temp, name).read_bytes(), (ARTIFACTS / name).read_bytes(), name)


if __name__ == '__main__':
    unittest.main()
