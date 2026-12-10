"""Verify the site-only update, including its trust pin and unchanged Recorder protocol."""
from hashlib import sha256
from io import BytesIO
import json
from pathlib import Path
import unittest
from zipfile import ZipFile

ROOT = Path(__file__).resolve().parents[1]
ARTIFACTS = ROOT / 'artifacts'
PLUGIN = 'school-classroom-plugin-v0.4.24.zip'
UPDATE = 'baci-plugin-manager-update-v0.1.30.zip'
FULL = 'baci-plugin-manager-v0.1.30.zip'
BUNDLE = 'baci-classroom-site-upgrade-v0.4.24.zip'
GUIDE = ROOT / 'docs/baci-classroom-site-v0.4.24.fa.txt'
GATEWAY = 'plugins/school-plugins.php'


def hashes(data):
    return {name: checksum for checksum, name in (line.split('  ', 1) for line in data.decode('ascii').splitlines())}


class SiteReleaseTest(unittest.TestCase):
    def test_site_bundle_inventory_and_digests(self):
        expected = hashes((ARTIFACTS / 'SHA256SUMS-v0.4.24.txt').read_bytes())
        self.assertEqual(set(expected), {PLUGIN, UPDATE, FULL, BUNDLE})
        for name, digest in expected.items():
            self.assertEqual(sha256((ARTIFACTS / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(ARTIFACTS / BUNDLE) as bundle:
            self.assertCountEqual(bundle.namelist(), [PLUGIN, UPDATE, 'START-HERE-fa.txt', 'SHA256SUMS.txt'])
            packaged = hashes(bundle.read('SHA256SUMS.txt'))
            self.assertEqual(set(packaged), {PLUGIN, UPDATE, 'START-HERE-fa.txt'})
            for name, digest in packaged.items():
                self.assertEqual(sha256(bundle.read(name)).hexdigest(), digest, name)
            for name in (PLUGIN, UPDATE):
                self.assertEqual(packaged[name], expected[name])
            self.assertEqual(bundle.read('START-HERE-fa.txt'), GUIDE.read_bytes())
            with ZipFile(BytesIO(bundle.read(UPDATE))) as update, \
                    ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.29.zip') as old:
                self.assertCountEqual(update.namelist(), old.namelist())
                self.assertEqual([name for name in update.namelist() if update.read(name) != old.read(name)], [GATEWAY])

    def test_gateway_trusts_exact_site_manifest_with_one_new_setting(self):
        with ZipFile(ARTIFACTS / PLUGIN) as plugin, ZipFile(ARTIFACTS / UPDATE) as update, \
                ZipFile(ARTIFACTS / FULL) as full, ZipFile(ARTIFACTS / 'school-classroom-plugin-v0.4.23.zip') as old:
            raw = plugin.read('plugin.json')
            manifest = json.loads(raw)
            previous = json.loads(old.read('plugin.json'))
            manager = update.read(GATEWAY)
            self.assertIn(b"const MPM_VERSION = '0.1.30';", manager)
            self.assertIn(f"'0.4.24' => '{sha256(raw).hexdigest()}'".encode('ascii'), manager)
            for name in update.namelist():
                self.assertEqual(full.read(name), update.read(name), name)
            self.assertEqual(manifest['version'], '0.4.24')
            self.assertEqual(manifest['preserve_settings_from'], previous['preserve_settings_from'] + ['0.4.23'])
            new_fields = [field for field in manifest['settings'] if field not in previous['settings']]
            [field] = new_fields
            self.assertEqual((field['key'], field['type'], field['min'], field['max'], field['default']),
                             ('attendance_min_minutes', 'integer', 0, 120, 0))
            self.assertEqual([old_field for old_field in manifest['settings'] if old_field != field], previous['settings'])
            self.assertEqual(manifest['routes'], previous['routes'])
            self.assertCountEqual(plugin.namelist(), ['plugin.json', *manifest['files']])
            for name, digest in manifest['files'].items():
                self.assertEqual(sha256(plugin.read(name)).hexdigest(), digest, name)
            for name in ('recording.php', 'recording-api.php', 'recordings-view.php', 'assets/board.js',
                         'assets/livekit-client.umd.js', 'assets/pdf-resources.zip'):
                self.assertEqual(plugin.read(name), old.read(name), name)
            self.assertIn(b"CL_REC_RELEASE = '0.4.23'", plugin.read('recording.php'))


class Site25ReleaseTest(unittest.TestCase):
    def test_bundle_only_updates_the_site_and_keeps_the_trust_chain(self):
        plugin = 'school-classroom-plugin-v0.4.25.zip'
        update = 'baci-plugin-manager-update-v0.1.32.zip'
        full = 'baci-plugin-manager-v0.1.32.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.25.zip'
        guide = 'START-HERE-fa.txt'
        expected = hashes((ARTIFACTS / 'SHA256SUMS-v0.4.25.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((ARTIFACTS / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(ARTIFACTS / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, guide, 'SHA256SUMS.txt'])
            self.assertEqual(hashes(outer.read('SHA256SUMS.txt')), {
                plugin: expected[plugin], update: expected[update], guide: sha256(outer.read(guide)).hexdigest(),
            })
            for name in (plugin, update):
                self.assertEqual(sha256(outer.read(name)).hexdigest(), expected[name], name)
            self.assertEqual(outer.read(guide), (ROOT / 'docs/baci-classroom-site-v0.4.25.fa.txt').read_bytes())
        with ZipFile(ARTIFACTS / update) as updater, ZipFile(ARTIFACTS / full) as complete, \
                ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.31.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(complete.read(n) == updater.read(n) for n in updater.namelist()))
            gateway = updater.read(GATEWAY)
            self.assertIn(b"const MPM_VERSION = '0.1.32';", gateway)
        with ZipFile(ARTIFACTS / plugin) as new, ZipFile(ARTIFACTS / PLUGIN) as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.25' => '{sha256(raw).hexdigest()}'".encode('ascii'), gateway)
            self.assertEqual(current['version'], '0.4.25')
            self.assertEqual(current['settings'], prior['settings'])
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.24'])
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            for name, digest in current['files'].items():
                data = new.read(name)
                self.assertEqual(sha256(data).hexdigest(), digest, name)
            for name in ('recording-api.php', 'assets/board.js', 'assets/livekit-client.umd.js', 'assets/pdf-resources.zip'):
                self.assertEqual(new.read(name), old.read(name), name)
            source = new.read('recording.php')
            self.assertIn(b'CL_REC_PROTOCOL = 2;', source)
            self.assertIn(b"CL_REC_RELEASE = '0.4.23';", source)


class Site26ReleaseTest(unittest.TestCase):
    def test_bundle_only_updates_the_site_and_keeps_the_trust_chain(self):
        plugin = 'school-classroom-plugin-v0.4.26.zip'
        update = 'baci-plugin-manager-update-v0.1.33.zip'
        full = 'baci-plugin-manager-v0.1.33.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.26.zip'
        guide = 'START-HERE-fa.txt'
        expected = hashes((ARTIFACTS / 'SHA256SUMS-v0.4.26.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((ARTIFACTS / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(ARTIFACTS / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, guide, 'SHA256SUMS.txt'])
            self.assertEqual(hashes(outer.read('SHA256SUMS.txt')), {
                plugin: expected[plugin], update: expected[update], guide: sha256(outer.read(guide)).hexdigest(),
            })
            for name in (plugin, update):
                self.assertEqual(sha256(outer.read(name)).hexdigest(), expected[name], name)
            self.assertEqual(outer.read(guide), (ROOT / 'docs/baci-classroom-site-v0.4.26.fa.txt').read_bytes())
        with ZipFile(ARTIFACTS / update) as updater, ZipFile(ARTIFACTS / full) as complete, \
                ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.32.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(complete.read(n) == updater.read(n) for n in updater.namelist()))
            self.assertEqual(complete.read('README-fa.md'), (ROOT / 'plugin-manager/README-fa.md').read_bytes())
            gateway = updater.read(GATEWAY)
            self.assertIn(b"const MPM_VERSION = '0.1.33';", gateway)
        with ZipFile(ARTIFACTS / plugin) as new, ZipFile(ARTIFACTS / 'school-classroom-plugin-v0.4.25.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.26' => '{sha256(raw).hexdigest()}'".encode('ascii'), gateway)
            self.assertEqual(current['version'], '0.4.26')
            self.assertEqual(current['settings'], prior['settings'])
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.25'])
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            for name, digest in current['files'].items():
                data = new.read(name)
                self.assertEqual(sha256(data).hexdigest(), digest, name)
            for name in ('recording-api.php', 'assets/board.js', 'assets/livekit-client.umd.js', 'assets/pdf-resources.zip'):
                self.assertEqual(new.read(name), old.read(name), name)
            source = new.read('recording.php')
            self.assertIn(b'CL_REC_PROTOCOL = 2;', source)
            self.assertIn(b"['archiveCamera']", source)
            self.assertIn(b"CL_REC_RELEASE = '0.4.23';", source)


class Site27ReleaseTest(unittest.TestCase):
    def test_upgrade_keeps_settings_routes_and_stock_media_assets(self):
        plugin = 'school-classroom-plugin-v0.4.27.zip'
        update = 'baci-plugin-manager-update-v0.1.34.zip'
        full = 'baci-plugin-manager-v0.1.34.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.27.zip'
        guide = 'START-HERE-fa.txt'
        expected = hashes((ARTIFACTS / 'SHA256SUMS-v0.4.27.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((ARTIFACTS / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(ARTIFACTS / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, guide, 'SHA256SUMS.txt'])
            self.assertEqual(hashes(outer.read('SHA256SUMS.txt')), {
                plugin: expected[plugin], update: expected[update], guide: sha256(outer.read(guide)).hexdigest(),
            })
            for name in (plugin, update):
                self.assertEqual(sha256(outer.read(name)).hexdigest(), expected[name], name)
            self.assertEqual(outer.read(guide), (ROOT / 'docs/baci-classroom-site-v0.4.27.fa.txt').read_bytes())
        with ZipFile(ARTIFACTS / update) as updater, ZipFile(ARTIFACTS / full) as complete, \
                ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.33.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(updater.read(n) == complete.read(n) for n in updater.namelist()))
            gateway = updater.read(GATEWAY)
            self.assertIn(b"const MPM_VERSION = '0.1.34';", gateway)
        with ZipFile(ARTIFACTS / plugin) as new, ZipFile(ARTIFACTS / 'school-classroom-plugin-v0.4.26.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.27' => '{sha256(raw).hexdigest()}'".encode('ascii'), gateway)
            self.assertEqual(current['version'], '0.4.27')
            self.assertEqual(current['settings'], prior['settings'])
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.26'])
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            self.assertEqual({n for n in current['files'] if new.read(n) != old.read(n)}, {'recording.php','store.php','deactivate.php'})
            for name, digest in current['files'].items():
                data = new.read(name)
                self.assertEqual(sha256(data).hexdigest(), digest, name)


class Site28ReleaseTest(unittest.TestCase):
    def test_upgrade_keeps_settings_routes_and_stock_media_assets(self):
        plugin = 'school-classroom-plugin-v0.4.28.zip'
        update = 'baci-plugin-manager-update-v0.1.35.zip'
        full = 'baci-plugin-manager-v0.1.35.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.28.zip'
        guide = 'START-HERE-fa.txt'
        expected = hashes((ARTIFACTS / 'SHA256SUMS-v0.4.28.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((ARTIFACTS / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(ARTIFACTS / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, guide, 'SHA256SUMS.txt'])
            self.assertEqual(hashes(outer.read('SHA256SUMS.txt')), {
                plugin: expected[plugin], update: expected[update], guide: sha256(outer.read(guide)).hexdigest(),
            })
            for name in (plugin, update):
                self.assertEqual(sha256(outer.read(name)).hexdigest(), expected[name], name)
            self.assertEqual(outer.read(guide), (ROOT / 'docs/baci-classroom-site-v0.4.28.fa.txt').read_bytes())
        with ZipFile(ARTIFACTS / update) as updater, ZipFile(ARTIFACTS / full) as complete, \
                ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.34.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(updater.read(n) == complete.read(n) for n in updater.namelist()))
            gateway = updater.read(GATEWAY)
            self.assertIn(b"const MPM_VERSION = '0.1.35';", gateway)
        with ZipFile(ARTIFACTS / plugin) as new, ZipFile(ARTIFACTS / 'school-classroom-plugin-v0.4.27.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.28' => '{sha256(raw).hexdigest()}'".encode('ascii'), gateway)
            self.assertEqual(current['version'], '0.4.28')
            self.assertEqual(current['settings'], prior['settings'])
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.27'])
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            self.assertEqual({n for n in current['files'] if new.read(n) != old.read(n)}, {'activity.php','lesson.php','assets/classroom.js'})
            for name, digest in current['files'].items():
                data = new.read(name)
                self.assertEqual(sha256(data).hexdigest(), digest, name)


class Site29ReleaseTest(unittest.TestCase):
    def test_upgrade_keeps_settings_routes_and_stock_media_assets(self):
        plugin = 'school-classroom-plugin-v0.4.29.zip'
        update = 'baci-plugin-manager-update-v0.1.36.zip'
        full = 'baci-plugin-manager-v0.1.36.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.29.zip'
        guide = 'START-HERE-fa.txt'
        expected = hashes((ARTIFACTS / 'SHA256SUMS-v0.4.29.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((ARTIFACTS / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(ARTIFACTS / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, guide, 'SHA256SUMS.txt'])
            self.assertEqual(hashes(outer.read('SHA256SUMS.txt')), {
                plugin: expected[plugin], update: expected[update], guide: sha256(outer.read(guide)).hexdigest(),
            })
            for name in (plugin, update):
                self.assertEqual(sha256(outer.read(name)).hexdigest(), expected[name], name)
            self.assertEqual(outer.read(guide), (ROOT / 'docs/baci-classroom-site-v0.4.29.fa.txt').read_bytes())
        with ZipFile(ARTIFACTS / update) as updater, ZipFile(ARTIFACTS / full) as complete, \
                ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.35.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(updater.read(n) == complete.read(n) for n in updater.namelist()))
            gateway = updater.read(GATEWAY)
            self.assertIn(b"const MPM_VERSION = '0.1.36';", gateway)
        with ZipFile(ARTIFACTS / plugin) as new, ZipFile(ARTIFACTS / 'school-classroom-plugin-v0.4.28.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.29' => '{sha256(raw).hexdigest()}'".encode('ascii'), gateway)
            self.assertEqual(current['version'], '0.4.29')
            self.assertEqual(current['settings'], prior['settings'])
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.28'])
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            self.assertEqual(set(new.namelist()) - set(old.namelist()),
                             {'lite.php', 'lite-view.php', 'assets/classroom-entry.js', 'assets/classroom-lite.css'})
            self.assertEqual({n for n in prior['files'] if new.read(n) != old.read(n)},
                             {'index.php','lesson.php','content.php','room-view.php','assets/classroom.js','assets/classroom.css'})
            self.assertEqual(len(current['files']), 33)
            for name, digest in current['files'].items():
                data = new.read(name)
                self.assertEqual(sha256(data).hexdigest(), digest, name)


class Site30ReleaseTest(unittest.TestCase):
    def test_recovery_site_rebuild_changes_no_media_assets_settings_or_routes(self):
        plugin = 'school-classroom-plugin-v0.4.30.zip'
        update = 'baci-plugin-manager-update-v0.1.37.zip'
        full = 'baci-plugin-manager-v0.1.37.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.30.zip'
        guide = 'START-HERE-fa.txt'
        expected = hashes((ARTIFACTS / 'SHA256SUMS-v0.4.30.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((ARTIFACTS / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(ARTIFACTS / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, guide, 'SHA256SUMS.txt'])
            self.assertEqual(hashes(outer.read('SHA256SUMS.txt')), {
                plugin: expected[plugin], update: expected[update], guide: sha256(outer.read(guide)).hexdigest(),
            })
            for name in (plugin, update):
                self.assertEqual(sha256(outer.read(name)).hexdigest(), expected[name], name)
            self.assertEqual(outer.read(guide), (ROOT / 'docs/baci-classroom-site-v0.4.30.fa.txt').read_bytes())
        with ZipFile(ARTIFACTS / update) as updater, ZipFile(ARTIFACTS / full) as complete, \
                ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.36.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(updater.read(n) == complete.read(n) for n in updater.namelist()))
            gateway = updater.read(GATEWAY)
            self.assertIn(b"const MPM_VERSION = '0.1.37';", gateway)
        with ZipFile(ARTIFACTS / plugin) as new, ZipFile(ARTIFACTS / 'school-classroom-plugin-v0.4.29.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.30' => '{sha256(raw).hexdigest()}'".encode('ascii'), gateway)
            self.assertEqual(current['version'], '0.4.30')
            self.assertEqual(current['settings'], prior['settings'])
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.29'])
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            self.assertCountEqual(new.namelist(), old.namelist())
            self.assertEqual({n for n in prior['files'] if new.read(n) != old.read(n)},
                             {'index.php','lite.php','lite-view.php','room-view.php','assets/classroom-entry.js',
                              'assets/classroom.js','assets/classroom.css'})
            for name, digest in current['files'].items():
                data = new.read(name)
                self.assertEqual(sha256(data).hexdigest(), digest, name)


class Site31ReleaseTest(unittest.TestCase):
    def test_page_delivery_preserves_original_routes_media_settings_and_archive_assets(self):
        plugin = 'school-classroom-plugin-v0.4.31.zip'
        update = 'baci-plugin-manager-update-v0.1.38.zip'
        full = 'baci-plugin-manager-v0.1.38.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.31.zip'
        guide = 'START-HERE-fa.txt'
        expected = hashes((ARTIFACTS / 'SHA256SUMS-v0.4.31.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((ARTIFACTS / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(ARTIFACTS / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, guide, 'SHA256SUMS.txt'])
            self.assertEqual(hashes(outer.read('SHA256SUMS.txt')), {
                plugin: expected[plugin], update: expected[update], guide: sha256(outer.read(guide)).hexdigest(),
            })
            for name in (plugin, update):
                self.assertEqual(sha256(outer.read(name)).hexdigest(), expected[name], name)
            self.assertEqual(outer.read(guide), (ROOT / 'docs/baci-classroom-site-v0.4.31.fa.txt').read_bytes())
        with ZipFile(ARTIFACTS / update) as updater, ZipFile(ARTIFACTS / full) as complete, \
                ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.37.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(updater.read(n) == complete.read(n) for n in updater.namelist()))
            gateway = updater.read(GATEWAY)
            self.assertIn(b"const MPM_VERSION = '0.1.38';", gateway)
        with ZipFile(ARTIFACTS / plugin) as new, ZipFile(ARTIFACTS / 'school-classroom-plugin-v0.4.30.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.31' => '{sha256(raw).hexdigest()}'".encode('ascii'), gateway)
            self.assertEqual(current['version'], '0.4.31')
            self.assertEqual(current['settings'], prior['settings'])
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.30'])
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            self.assertCountEqual(new.namelist(), old.namelist())
            self.assertEqual({n for n in prior['files'] if new.read(n) != old.read(n)},
                             {'activity.php','api.php','content.php','index.php','lite.php','lite-view.php','room-view.php',
                              'assets/board.js','assets/classroom.js','assets/classroom.css','assets/classroom-lite.css'})
            for name, digest in current['files'].items():
                data = new.read(name)
                self.assertEqual(sha256(data).hexdigest(), digest, name)


class Site32ReleaseTest(unittest.TestCase):
    def test_annual_catalog_site_package_is_pinned_site_only_and_reproducible(self):
        plugin = 'school-classroom-plugin-v0.4.32.zip'
        update = 'baci-plugin-manager-update-v0.1.39.zip'
        full = 'baci-plugin-manager-v0.1.39.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.32.zip'
        expected = hashes((ARTIFACTS / 'SHA256SUMS-v0.4.32.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((ARTIFACTS / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(ARTIFACTS / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, 'START-HERE-fa.txt', 'SHA256SUMS.txt'])
            self.assertEqual(outer.read('START-HERE-fa.txt'), (ROOT / 'docs/baci-classroom-site-v0.4.32.fa.txt').read_bytes())
            self.assertEqual(hashes(outer.read('SHA256SUMS.txt')),
                {n: sha256(outer.read(n)).hexdigest() for n in (plugin, update, 'START-HERE-fa.txt')})
            for name in (plugin, update):
                self.assertEqual(expected[name], sha256(outer.read(name)).hexdigest())
        with ZipFile(ARTIFACTS / update) as updater, ZipFile(ARTIFACTS / full) as complete, \
                ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.38.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(updater.read(n) == complete.read(n) for n in updater.namelist()))
            gateway = updater.read(GATEWAY)
            self.assertIn(b"const MPM_VERSION = '0.1.39';", gateway)
        with ZipFile(ARTIFACTS / plugin) as new, ZipFile(ARTIFACTS / 'school-classroom-plugin-v0.4.31.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.32' => '{sha256(raw).hexdigest()}'".encode(), gateway)
            self.assertEqual(current['version'], '0.4.32')
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['settings'], prior['settings'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.31'])
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            self.assertEqual(set(new.namelist()) - set(old.namelist()),
                {'textbooks.php', 'textbooks-view.php', 'book-import.php', 'class-files.php'})
            self.assertEqual(set(old.namelist()) - set(new.namelist()),
                {'lite.php', 'lite-view.php', 'assets/classroom-lite.css'})
            # This archived release is immutable; the working tree may contain the next, unreleased site UI.
            for name, digest in current['files'].items():
                self.assertEqual(sha256(new.read(name)).hexdigest(), digest, name)


class Site33ReleaseTest(unittest.TestCase):
    def test_existing_032_site_can_install_a_newer_033_package(self):
        plugin = 'school-classroom-plugin-v0.4.33.zip'
        update = 'baci-plugin-manager-update-v0.1.41.zip'
        full = 'baci-plugin-manager-v0.1.41.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.33.zip'
        expected = hashes((ARTIFACTS / 'SHA256SUMS-v0.4.33.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((ARTIFACTS / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(ARTIFACTS / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, 'START-HERE-fa.txt', 'SHA256SUMS.txt'])
            self.assertEqual(outer.read('START-HERE-fa.txt'), (ROOT / 'docs/baci-classroom-site-v0.4.33.fa.txt').read_bytes())
            self.assertEqual(hashes(outer.read('SHA256SUMS.txt')),
                {n: sha256(outer.read(n)).hexdigest() for n in (plugin, update, 'START-HERE-fa.txt')})
            for name in (plugin, update):
                self.assertEqual(expected[name], sha256(outer.read(name)).hexdigest())
        with ZipFile(ARTIFACTS / update) as updater, ZipFile(ARTIFACTS / full) as complete, \
                ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.40.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(updater.read(n) == complete.read(n) for n in updater.namelist()))
            gateway = updater.read(GATEWAY)
            with ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.41.zip') as published:
                self.assertEqual(gateway, published.read(GATEWAY), 'the archived .33 manager remains immutable')
            self.assertIn(b"const MPM_VERSION = '0.1.41';", gateway)
        with ZipFile(ARTIFACTS / plugin) as new, ZipFile(ARTIFACTS / 'school-classroom-plugin-v0.4.32.zip') as old:
            raw, prior_raw = new.read('plugin.json'), old.read('plugin.json')
            current, prior = json.loads(raw), json.loads(prior_raw)
            self.assertIn(f"'0.4.33' => '{sha256(raw).hexdigest()}'".encode(), gateway)
            self.assertIn(f"'0.4.32' => '{sha256(prior_raw).hexdigest()}'".encode(), gateway)
            self.assertEqual(current['version'], '0.4.33')
            self.assertEqual(current['settings'], prior['settings'])
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.32'])
            self.assertEqual(current['files'], prior['files'], 'the new release retains the exact reviewed payload')
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            self.assertCountEqual(new.namelist(), old.namelist())
            for name, digest in current['files'].items():
                data = new.read(name)
                self.assertEqual(sha256(data).hexdigest(), digest, name)
                self.assertEqual(data, old.read(name), name)


class Site34ReleaseTest(unittest.TestCase):
    def test_waiting_room_release_preserves_the_full_trust_chain(self):
        plugin = 'school-classroom-plugin-v0.4.34.zip'
        update = 'baci-plugin-manager-update-v0.1.45.zip'
        full = 'baci-plugin-manager-v0.1.45.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.34.zip'
        guide = ROOT / 'docs/baci-classroom-site-v0.4.34.fa.txt'
        expected = hashes((ARTIFACTS / 'SHA256SUMS-v0.4.34.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((ARTIFACTS / name).read_bytes()).hexdigest(), digest, name)

        with ZipFile(ARTIFACTS / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, 'START-HERE-fa.txt', 'SHA256SUMS.txt'])
            self.assertEqual(outer.read('START-HERE-fa.txt'), guide.read_bytes())
            packaged = hashes(outer.read('SHA256SUMS.txt'))
            self.assertEqual(set(packaged), {plugin, update, 'START-HERE-fa.txt'})
            for name, digest in packaged.items():
                self.assertEqual(sha256(outer.read(name)).hexdigest(), digest, name)

        with ZipFile(ARTIFACTS / update) as updater, \
                ZipFile(ARTIFACTS / full) as complete, \
                ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.44.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(updater.read(n) == complete.read(n) for n in updater.namelist()))
            gateway = updater.read(GATEWAY)
            self.assertIn(b"const MPM_VERSION = '0.1.45';", gateway)
            self.assertIn(b"'0.4.33' => '017987b19dd6148cd010dcbd7c7f0876035ab6eea6f0c20e7aa560fe02601150'", gateway)

        with ZipFile(ARTIFACTS / plugin) as new, \
                ZipFile(ARTIFACTS / 'school-classroom-plugin-v0.4.33.zip') as old:
            raw, prior_raw = new.read('plugin.json'), old.read('plugin.json')
            current, prior = json.loads(raw), json.loads(prior_raw)
            digest = sha256(raw).hexdigest()
            self.assertIn(f"'0.4.34' => '{digest}'".encode(), gateway)
            self.assertEqual(current['version'], '0.4.34')
            self.assertEqual(current['settings'], prior['settings'])
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.33'])
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            self.assertCountEqual(new.namelist(), old.namelist())
            changed = {name for name in current['files'] if new.read(name) != old.read(name)}
            self.assertEqual(changed, {
                'room-view.php', 'assets/classroom-entry.js', 'assets/classroom.css', 'assets/classroom.js',
            })
            for name, checksum in current['files'].items():
                self.assertEqual(sha256(new.read(name)).hexdigest(), checksum, name)


class Site35CandidateTest(unittest.TestCase):
    def test_candidate_integrity_and_compatibility(self):
        directory = ARTIFACTS / 'candidates/site-0.4.35'
        plugin = 'school-classroom-plugin-v0.4.35.zip'
        update = 'baci-plugin-manager-update-v0.1.46.zip'
        full = 'baci-plugin-manager-v0.1.46.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.35.zip'
        expected = hashes((directory / 'SHA256SUMS-v0.4.35.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((directory / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(directory / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, 'START-HERE-fa.txt', 'SHA256SUMS.txt'])
            self.assertEqual(outer.read('START-HERE-fa.txt'), (ROOT / 'docs/baci-classroom-site-v0.4.35.fa.txt').read_bytes())
            self.assertIn('ناقص'.encode(), outer.read('START-HERE-fa.txt'))
            for name, digest in hashes(outer.read('SHA256SUMS.txt')).items():
                self.assertEqual(sha256(outer.read(name)).hexdigest(), digest)
            self.assertEqual(outer.read(plugin), (directory / plugin).read_bytes())
            self.assertEqual(outer.read(update), (directory / update).read_bytes())
        with ZipFile(directory / update) as updater, ZipFile(directory / full) as complete, \
             ZipFile(ARTIFACTS / 'baci-plugin-manager-update-v0.1.45.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(updater.read(n) == complete.read(n) for n in updater.namelist()))
            gateway = updater.read(GATEWAY)
            # The 0.4.35 candidate is a frozen artifact: compare it with the 0.1.46 manager
            # ZIP it shipped from, not with the live source (which moves on with each release).
            with ZipFile(ARTIFACTS / 'candidates/site-0.4.35/baci-plugin-manager-v0.1.46.zip') as frozen:
                self.assertEqual(gateway, frozen.read(GATEWAY))
            self.assertIn(b"const MPM_VERSION = '0.1.46';", gateway)
        with ZipFile(directory / plugin) as new, ZipFile(ARTIFACTS / 'school-classroom-plugin-v0.4.34.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.35' => '{sha256(raw).hexdigest()}'".encode(), gateway)
            self.assertEqual(current['version'], '0.4.35')
            self.assertEqual(current['settings'], prior['settings'])
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.34'])
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            for name, digest in current['files'].items():
                self.assertEqual(sha256(new.read(name)).hexdigest(), digest, name)
            # 0.4.35 is frozen too: it only has to differ from 0.4.34 in the sources it shipped.
            for name in ('media.php','recording.php'):
                self.assertNotEqual(new.read(name), old.read(name), name)



class Site36ReleaseTest(unittest.TestCase):
    def test_grace_minutes_release_keeps_the_full_trust_chain(self):
        directory = ARTIFACTS / 'candidates/site-0.4.36'
        plugin = 'school-classroom-plugin-v0.4.36.zip'
        update = 'baci-plugin-manager-update-v0.1.47.zip'
        full = 'baci-plugin-manager-v0.1.47.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.36.zip'
        expected = hashes((directory / 'SHA256SUMS-v0.4.36.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((directory / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(directory / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, 'START-HERE-fa.txt', 'SHA256SUMS.txt'])
            self.assertEqual(outer.read('START-HERE-fa.txt'), (ROOT / 'docs/baci-classroom-site-v0.4.36.fa.txt').read_bytes())
            for name, digest in hashes(outer.read('SHA256SUMS.txt')).items():
                self.assertEqual(sha256(outer.read(name)).hexdigest(), digest)
        with ZipFile(directory / update) as updater, ZipFile(directory / full) as complete, \
             ZipFile(ARTIFACTS / 'candidates/site-0.4.35/baci-plugin-manager-update-v0.1.46.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(updater.read(n) == complete.read(n) for n in updater.namelist()))
            gateway = updater.read(GATEWAY)
            # 0.4.36 is a frozen artifact: compare it with the 0.1.47 manager inside its own package.
            with ZipFile(directory / full) as frozen:
                self.assertEqual(gateway, frozen.read(GATEWAY))
            self.assertIn(b"const MPM_VERSION = '0.1.47';", gateway)
        with ZipFile(directory / plugin) as new, \
             ZipFile(ARTIFACTS / 'candidates/site-0.4.35/school-classroom-plugin-v0.4.35.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.36' => '{sha256(raw).hexdigest()}'".encode(), gateway)
            self.assertEqual(current['version'], '0.4.36')
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.35'])
            # Adding a reviewed setting is a compatible change: nothing is renamed or removed,
            # and the new control appears exactly once with a documented default.
            prior_keys = [field['key'] for field in prior['settings']]
            current_keys = [field['key'] for field in current['settings']]
            self.assertEqual([key for key in current_keys if key not in prior_keys], ['bell_grace_minutes'])
            self.assertEqual(current_keys[:prior_keys.index('bell_hours') + 1], prior_keys[:prior_keys.index('bell_hours') + 1])
            grace = current['settings'][current_keys.index('bell_grace_minutes')]
            self.assertEqual(grace['type'], 'select')
            self.assertEqual(grace['default'], '5')
            self.assertEqual(grace['options'], ['0', '5', '15', '20'])
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            for name, digest in current['files'].items():
                self.assertEqual(sha256(new.read(name)).hexdigest(), digest, name)
            # 0.4.36 is a frozen artifact. Compare it with the matching ZIP in its own directory,
            # not with the live source, which moves on with every later release.
            for name in ('school.php', 'lesson.php'):
                self.assertNotEqual(new.read(name), old.read(name), name)
            for name in ('core.php', 'activity.php', 'media.php', 'recording.php', 'assets/classroom.js'):
                self.assertEqual(new.read(name), old.read(name), name)


class Site37ReleaseTest(unittest.TestCase):
    """The teacher-outage release. A dropped connection must not end a lesson."""

    def test_outage_release_keeps_the_full_trust_chain(self):
        directory = ARTIFACTS / 'candidates/site-0.4.37'
        plugin = 'school-classroom-plugin-v0.4.37.zip'
        update = 'baci-plugin-manager-update-v0.1.48.zip'
        full = 'baci-plugin-manager-v0.1.48.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.37.zip'
        expected = hashes((directory / 'SHA256SUMS-v0.4.37.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((directory / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(directory / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, 'START-HERE-fa.txt', 'SHA256SUMS.txt'])
            self.assertEqual(outer.read('START-HERE-fa.txt'),
                             (ROOT / 'docs/baci-classroom-site-v0.4.37.fa.txt').read_bytes())
            for name, digest in hashes(outer.read('SHA256SUMS.txt')).items():
                self.assertEqual(sha256(outer.read(name)).hexdigest(), digest)
        with ZipFile(directory / update) as updater, ZipFile(directory / full) as complete, \
             ZipFile(ARTIFACTS / 'candidates/site-0.4.36/baci-plugin-manager-update-v0.1.47.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            self.assertTrue(all(updater.read(n) == complete.read(n) for n in updater.namelist()))
            gateway = updater.read(GATEWAY)
            # 0.4.37 is a frozen artifact: compare it with the 0.1.48 manager inside its own package.
            with ZipFile(directory / full) as frozen:
                self.assertEqual(gateway, frozen.read(GATEWAY))
            self.assertIn(b"const MPM_VERSION = '0.1.48';", gateway)
        with ZipFile(directory / plugin) as new, \
             ZipFile(ARTIFACTS / 'candidates/site-0.4.36/school-classroom-plugin-v0.4.36.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            # The catalog pins the manifest digest, so a rebuilt plugin cannot be swapped silently.
            self.assertIn(f"'0.4.37' => '{sha256(raw).hexdigest()}'".encode(), gateway)
            self.assertEqual(current['version'], '0.4.37')
            self.assertEqual(current['routes'], prior['routes'])
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.36'])
            # This release adds behaviour, not settings: the form must not drift.
            self.assertEqual([field['key'] for field in current['settings']],
                             [field['key'] for field in prior['settings']])
            self.assertCountEqual(new.namelist(), ['plugin.json', *current['files']])
            for name, digest in current['files'].items():
                self.assertEqual(sha256(new.read(name)).hexdigest(), digest, name)

    def test_the_outage_timeline_ships_in_the_plugin(self):
        with ZipFile(ARTIFACTS / 'candidates/site-0.4.37/school-classroom-plugin-v0.4.37.zip') as plugin:
            lesson = plugin.read('lesson.php').decode()
            # 5 / 15 / 20 minutes, measured from the moment the teacher drops.
            for probe in ("CL_TEACHER_GRACE = 300", "CL_TEACHER_ABANDON = 900", "CL_TEACHER_BOARD_KEEP = 1200",
                          "function cl_evict_pupils", "function cl_purge_finished", "function cl_purge_finished_for",
                          "'waiting-teacher'", "outage_since"):
                self.assertIn(probe, lesson, probe)
            # A real drop must not pause the bell on the spot.
            self.assertNotIn("cl_pause($lesson);\n            cl_retire_transport($s, $cfg, $lesson, $now, $rpc);\n        } else", lesson)
            self.assertIn('outage_since', plugin.read('events.php').decode())
            # The film continues through the outage and is told to resume, never restarted.
            recording = plugin.read('recording.php').decode()
            self.assertIn('function cl_rec_resume', recording)
            self.assertIn("cmd['resume'] = true", recording)
            # Staff keep every input regardless of the per-user restrictions.
            self.assertIn("['mic', 'camera', 'screen']", plugin.read('media.php').decode())
            self.assertIn('RemoveParticipant', plugin.read('core.php').decode())
            # The board control starts pressed, matching the server default.
            self.assertIn('aria-pressed="true"', plugin.read('room-view.php').decode())
            self.assertIn('boardShown', plugin.read('assets/classroom.js').decode())


class Site38ReleaseTest(unittest.TestCase):
    """The release that put the board, the book and the leave path right."""

    def test_trust_chain(self):
        directory = ARTIFACTS / 'candidates/site-0.4.38'
        plugin = 'school-classroom-plugin-v0.4.38.zip'
        update = 'baci-plugin-manager-update-v0.1.49.zip'
        full = 'baci-plugin-manager-v0.1.49.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.38.zip'
        expected = hashes((directory / 'SHA256SUMS-v0.4.38.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((directory / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(directory / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, 'START-HERE-fa.txt', 'SHA256SUMS.txt'])
            self.assertEqual(outer.read('START-HERE-fa.txt'),
                             (ROOT / 'docs/baci-classroom-site-v0.4.38.fa.txt').read_bytes())
            for name, digest in hashes(outer.read('SHA256SUMS.txt')).items():
                self.assertEqual(sha256(outer.read(name)).hexdigest(), digest)
        with ZipFile(directory / update) as updater, ZipFile(directory / full) as complete, \
             ZipFile(ARTIFACTS / 'candidates/site-0.4.37/baci-plugin-manager-update-v0.1.48.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            gateway = updater.read(GATEWAY)
            # Its own manager ZIP is the reference; the live source moves on with later releases.
            self.assertEqual(gateway, complete.read(GATEWAY))
            self.assertIn(b"const MPM_VERSION = '0.1.49';", gateway)
        with ZipFile(directory / plugin) as new, \
             ZipFile(ARTIFACTS / 'candidates/site-0.4.37/school-classroom-plugin-v0.4.37.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.38' => '{sha256(raw).hexdigest()}'".encode(), gateway)
            self.assertEqual(current['version'], '0.4.38')
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.37'])
            self.assertEqual([field['key'] for field in current['settings']],
                             [field['key'] for field in prior['settings']])
            for name, digest in current['files'].items():
                self.assertEqual(sha256(new.read(name)).hexdigest(), digest, name)

    def test_the_board_and_book_reach_the_recorder(self):
        with ZipFile(ARTIFACTS / 'candidates/site-0.4.38/school-classroom-plugin-v0.4.38.zip') as plugin:
            activity = plugin.read('activity.php').decode()
            # The recorder polls compactly. Without head on that reply board.js resets its canvas
            # and the film keeps the empty-board message, which is what shipped in 0.4.37.
            self.assertIn("return ['rev'=>$rev, 'head'=>$clock, 'cursor'=>$cursor, 'write'=>$write]", activity)
            self.assertIn("'head'=>$clock, 'cursor'=>$cursor", activity)
            # A compact reset still needs the document metadata, or the answer is discarded.
            self.assertIn('A reset on a compact poll', activity)
            # The default book must not be stripped from the archive, and the recorder may fetch it.
            self.assertIn('$omit = false;', activity)
            self.assertIn('The default book is a board source like any other',
                          plugin.read('recording.php').decode())

    def test_a_leave_does_not_close_the_class(self):
        with ZipFile(ARTIFACTS / 'candidates/site-0.4.38/school-classroom-plugin-v0.4.38.zip') as plugin:
            lesson = plugin.read('lesson.php').decode()
            self.assertIn('not a decision to end the class', lesson)
            # The old behaviour paused the bell and then deleted the room on the same request.
            self.assertNotIn("if ($lesson['phase'] === 'live' && !cl_has_staff($lesson, $now)) cl_pause($lesson);\n    $s->put($lesson['id'], $lesson);",
                             lesson)
            self.assertIn('A leave never tears the room down on the spot', plugin.read('api.php').decode())


class Site39ReleaseTest(unittest.TestCase):
    """The release that stopped a teacher drop from emptying the pupils' page."""

    def test_trust_chain(self):
        directory = ARTIFACTS / 'candidates/site-0.4.39'
        plugin = 'school-classroom-plugin-v0.4.39.zip'
        update = 'baci-plugin-manager-update-v0.1.50.zip'
        full = 'baci-plugin-manager-v0.1.50.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.39.zip'
        expected = hashes((directory / 'SHA256SUMS-v0.4.39.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((directory / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(directory / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, 'START-HERE-fa.txt', 'SHA256SUMS.txt'])
            self.assertEqual(outer.read('START-HERE-fa.txt'),
                             (ROOT / 'docs/baci-classroom-site-v0.4.39.fa.txt').read_bytes())
            for name, digest in hashes(outer.read('SHA256SUMS.txt')).items():
                self.assertEqual(sha256(outer.read(name)).hexdigest(), digest)
        with ZipFile(directory / update) as updater, ZipFile(directory / full) as complete, \
             ZipFile(ARTIFACTS / 'candidates/site-0.4.38/baci-plugin-manager-update-v0.1.49.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            gateway = updater.read(GATEWAY)
            # Its own manager ZIP is the reference; the live source moves on with later releases.
            self.assertEqual(gateway, complete.read(GATEWAY))
            self.assertIn(b"const MPM_VERSION = '0.1.50';", gateway)
        with ZipFile(directory / plugin) as new, \
             ZipFile(ARTIFACTS / 'candidates/site-0.4.38/school-classroom-plugin-v0.4.38.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.39' => '{sha256(raw).hexdigest()}'".encode(), gateway)
            self.assertEqual(current['version'], '0.4.39')
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.38'])
            self.assertEqual([field['key'] for field in current['settings']],
                             [field['key'] for field in prior['settings']])
            for name, digest in current['files'].items():
                self.assertEqual(sha256(new.read(name)).hexdigest(), digest, name)

    def test_a_stale_sample_cannot_close_a_live_class(self):
        with ZipFile(ARTIFACTS / 'candidates/site-0.4.39/school-classroom-plugin-v0.4.39.zip') as plugin:
            lesson = plugin.read('lesson.php').decode()
            # The sample clock only marks when attendance was last credited. A pupil tab in the
            # background polls every twelve seconds - longer than the eleven-second sample TTL - so
            # letting it decide liveness threw whole classes to the waiting page.
            self.assertNotIn("$lesson['sample'] >= $now - CL_SAMPLE_TTL && $now < $lesson['deadline']", lesson)
            self.assertIn("return $lesson['phase'] === 'live' && $now < $lesson['deadline']", lesson)
            self.assertIn('The sample clock is deliberately not part of this test', lesson)
            # Attendance still refuses to credit an unsampled gap.
            self.assertIn("if ($lesson['phase'] === 'live' && $elapsed <= CL_SAMPLE_TTL", lesson)

    def test_only_an_excess_room_retires_the_bell(self):
        with ZipFile(ARTIFACTS / 'candidates/site-0.4.39/school-classroom-plugin-v0.4.39.zip') as plugin:
            lesson = plugin.read('lesson.php').decode()
            self.assertIn('if (count($observed) > count($staff) + count($roster)) cl_pause($lesson);', lesson)
            self.assertNotIn('if (count($observed) !== count($staff) + count($roster)) cl_pause($lesson);', lesson)
            self.assertIn('only the excess case retires the bell', lesson)


class Site40ReleaseTest(unittest.TestCase):
    """The release that stopped a flaky line from emptying a running class."""

    def test_trust_chain(self):
        directory = ARTIFACTS / 'candidates/site-0.4.40'
        plugin = 'school-classroom-plugin-v0.4.40.zip'
        update = 'baci-plugin-manager-update-v0.1.51.zip'
        full = 'baci-plugin-manager-v0.1.51.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.40.zip'
        expected = hashes((directory / 'SHA256SUMS-v0.4.40.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((directory / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(directory / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, 'START-HERE-fa.txt', 'SHA256SUMS.txt'])
            self.assertEqual(outer.read('START-HERE-fa.txt'),
                             (ROOT / 'docs/baci-classroom-site-v0.4.40.fa.txt').read_bytes())
            for name, digest in hashes(outer.read('SHA256SUMS.txt')).items():
                self.assertEqual(sha256(outer.read(name)).hexdigest(), digest)
        with ZipFile(directory / update) as updater, ZipFile(directory / full) as complete, \
             ZipFile(ARTIFACTS / 'candidates/site-0.4.39/baci-plugin-manager-update-v0.1.50.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            gateway = updater.read(GATEWAY)
            self.assertEqual(gateway, complete.read(GATEWAY))
            self.assertIn(b"const MPM_VERSION = '0.1.51';", gateway)
        with ZipFile(directory / plugin) as new, \
             ZipFile(ARTIFACTS / 'candidates/site-0.4.39/school-classroom-plugin-v0.4.39.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.40' => '{sha256(raw).hexdigest()}'".encode(), gateway)
            self.assertEqual(current['version'], '0.4.40')
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.39'])
            self.assertEqual([field['key'] for field in current['settings']],
                             [field['key'] for field in prior['settings']])
            for name, digest in current['files'].items():
                self.assertEqual(sha256(new.read(name)).hexdigest(), digest, name)

    def test_a_failed_media_lookup_does_not_pause_a_running_bell(self):
        with ZipFile(ARTIFACTS / 'candidates/site-0.4.40/school-classroom-plugin-v0.4.40.zip') as plugin:
            lesson = plugin.read('lesson.php').decode()
            self.assertIn('says nothing at all about the class', lesson)
            # A room the media server has really lost is still retired, and a start that never
            # happened may still stop: the fix must not open a hole.
            self.assertIn("if ($error->status === 409) {\n            cl_pause($lesson);", lesson)
            self.assertIn('if ($starting) {\n            cl_pause($lesson);', lesson)

    def test_a_pupil_pulse_survives_a_teacher_outage(self):
        with ZipFile(ARTIFACTS / 'candidates/site-0.4.40/school-classroom-plugin-v0.4.40.zip') as plugin:
            lesson = plugin.read('lesson.php').decode()
            # The pulse used to be dropped while no supervisor was present, which made admission
            # read false and sent the pupil's page back to "connecting to the class".
            self.assertIn('Every pulse is recorded, whoever sent it', lesson)
            self.assertNotIn("if ($lesson['phase'] === 'live' && !cl_has_staff($lesson, $now) && !cl_is_staff($actor)) {\n                $lesson['outage_since'] ??= $now;\n            } else {", lesson)
            # Staff is still only ever what the server verified; a pupil pulse never widens it.
            self.assertIn("$lesson['pulses'][$id] = ['sid'=>$sid, 'at'=>$now]", lesson)

    def test_the_start_phase_and_the_page_tolerate_a_thin_line(self):
        with ZipFile(ARTIFACTS / 'candidates/site-0.4.40/school-classroom-plugin-v0.4.40.zip') as plugin:
            lesson = plugin.read('lesson.php').decode()
            js = plugin.read('assets/classroom.js').decode()
            self.assertIn("if ($quick && $lesson['phase'] !== 'starting') cl_pause($lesson);", lesson)
            self.assertIn('readmitGrace = 40000', js)


class Site41ReleaseTest(unittest.TestCase):
    """The release that made a film survive a glitch, and every stage recoverable by hand."""

    def test_trust_chain(self):
        directory = ARTIFACTS / 'candidates/site-0.4.41'
        plugin = 'school-classroom-plugin-v0.4.41.zip'
        update = 'baci-plugin-manager-update-v0.1.52.zip'
        full = 'baci-plugin-manager-v0.1.52.zip'
        bundle = 'baci-classroom-site-upgrade-v0.4.41.zip'
        expected = hashes((directory / 'SHA256SUMS-v0.4.41.txt').read_bytes())
        self.assertEqual(set(expected), {plugin, update, full, bundle})
        for name, digest in expected.items():
            self.assertEqual(sha256((directory / name).read_bytes()).hexdigest(), digest, name)
        with ZipFile(directory / bundle) as outer:
            self.assertCountEqual(outer.namelist(), [plugin, update, 'START-HERE-fa.txt', 'SHA256SUMS.txt'])
            self.assertEqual(outer.read('START-HERE-fa.txt'),
                             (ROOT / 'docs/baci-classroom-site-v0.4.41.fa.txt').read_bytes())
            for name, digest in hashes(outer.read('SHA256SUMS.txt')).items():
                self.assertEqual(sha256(outer.read(name)).hexdigest(), digest)
        with ZipFile(directory / update) as updater, ZipFile(directory / full) as complete, \
             ZipFile(ARTIFACTS / 'candidates/site-0.4.40/baci-plugin-manager-update-v0.1.51.zip') as previous:
            self.assertCountEqual(updater.namelist(), previous.namelist())
            self.assertEqual([n for n in updater.namelist() if updater.read(n) != previous.read(n)], [GATEWAY])
            gateway = updater.read(GATEWAY)
            self.assertEqual(gateway, complete.read(GATEWAY))
            self.assertIn(b"const MPM_VERSION = '0.1.52';", gateway)
        with ZipFile(directory / plugin) as new, \
             ZipFile(ARTIFACTS / 'candidates/site-0.4.40/school-classroom-plugin-v0.4.40.zip') as old:
            raw = new.read('plugin.json')
            current, prior = json.loads(raw), json.loads(old.read('plugin.json'))
            self.assertIn(f"'0.4.41' => '{sha256(raw).hexdigest()}'".encode(), gateway)
            self.assertEqual(current['version'], '0.4.41')
            self.assertEqual(current['preserve_settings_from'], prior['preserve_settings_from'] + ['0.4.40'])
            for name, digest in current['files'].items():
                self.assertEqual(sha256(new.read(name)).hexdigest(), digest, name)

    def test_a_fault_is_a_gap_not_the_end_of_the_film(self):
        with ZipFile(ARTIFACTS / 'candidates/site-0.4.41/school-classroom-plugin-v0.4.41.zip') as plugin:
            rec = plugin.read('recording.php').decode()
            self.assertIn('Destroying them here is what', rec)
            # The old code turned any fault into a terminal discard straight away.
            self.assertNotIn("if ($action === 'fault' && in_array($job['state'], ['recording','queued'], true) && !isset($job['flight'])) {\n            cl_rec_terminal($s, $job, $job['state'] === 'recording' ? 'discarded' : 'failed',", rec)
            # A full disk still ends the capture: there is nowhere to write.
            self.assertIn("if ($reason === 'space' && $job['state'] === 'recording')", rec)
            self.assertIn('CL_REC_FAULT_TRIES', rec)

    def test_a_captured_film_is_not_erased_by_a_hiccup(self):
        with ZipFile(ARTIFACTS / 'candidates/site-0.4.41/school-classroom-plugin-v0.4.41.zip') as plugin:
            rec = plugin.read('recording.php').decode()
            self.assertIn('consent alone decides', rec)
            self.assertIn('return cl_lesson_live($lesson, $now) || cl_rec_resume($job);', rec)

    def test_every_stage_can_be_recovered_or_dropped_by_hand(self):
        with ZipFile(ARTIFACTS / 'candidates/site-0.4.41/school-classroom-plugin-v0.4.41.zip') as plugin:
            rec = plugin.read('recording.php').decode()
            view = plugin.read('recordings-view.php').decode()
            self.assertIn('function cl_rec_control(', rec)
            for op in ['retry-capture', 'retry-render', 'retry-send', 'stop-capture', 'drop-film', 'drop-send']:
                self.assertIn(f"'{op}'", rec, op)
            # Scoped to the school's own class and year, and to its own supervisor.
            self.assertIn("($job['year'] ?? null) !== $class['year']", rec)
            self.assertIn('کنترل ضبط فقط برای دبیر همین زنگ یا مدیر مجاز است', rec)
            # The page offers the action for the stage it stopped at, and posts with CSRF.
            for label in ['همین حالا بساز', 'ادامهٔ ضبط همین فیلم', 'پایان ضبط و ساخت فیلم', 'ارسال دوباره']:
                self.assertIn(label, view, label)
            self.assertIn('name="recOp"', view)
            self.assertIn('name="csrf"', view)


if __name__ == '__main__':
    unittest.main()
