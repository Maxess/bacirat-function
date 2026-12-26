"""Capacity metrics service and the installer wiring that publishes it."""
import base64
import hashlib
import hmac
import importlib.util
import json
import time
import unittest
from pathlib import Path

from test_webhook_setup import installer

ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location('classroom_metrics', ROOT / 'server/metrics.py')
metrics = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(metrics)

KEY, SECRET = 'k' * 16, 's' * 48


def b64(raw):
    return base64.urlsafe_b64encode(raw).rstrip(b'=').decode()


def token(video=None, exp=None, secret=SECRET, iss=KEY):
    head = b64(json.dumps({'alg': 'HS256', 'typ': 'JWT'}).encode())
    body = b64(json.dumps({'iss': iss, 'exp': exp or int(time.time()) + 60,
                           'video': {'capacity': True} if video is None else video}).encode())
    sig = b64(hmac.digest(secret.encode(), f'{head}.{body}'.encode(), hashlib.sha256))
    return f'{head}.{body}.{sig}'


class MetricsAuthTest(unittest.TestCase):
    def test_only_a_fresh_signed_capacity_grant_is_accepted(self):
        now = time.time()
        self.assertTrue(metrics.capacity_token(token(), KEY, SECRET, now))
        self.assertFalse(metrics.capacity_token(token(exp=int(now) - 5), KEY, SECRET, now))
        self.assertFalse(metrics.capacity_token(token(secret='x' * 48), KEY, SECRET, now))
        self.assertFalse(metrics.capacity_token(token(video={'roomList': True}), KEY, SECRET, now))
        self.assertFalse(metrics.capacity_token(token(video={'capacity': False}), KEY, SECRET, now))
        self.assertFalse(metrics.capacity_token('not.a.token', KEY, SECRET, now))
        self.assertFalse(metrics.capacity_token(token(), 'other-key', SECRET, now))

    def test_snapshot_reports_memory_cpu_and_disk(self):
        snap = metrics.snapshot(sample=0.01)
        self.assertIs(snap['ok'], True)
        self.assertGreaterEqual(snap['cpu']['count'], 1)
        self.assertGreater(snap['mem']['total'], 0)
        self.assertIn('free', snap['disk'])
        self.assertLessEqual(snap['cpu']['used'], 1.0)


class InstallerWiringTest(unittest.TestCase):
    def test_capacity_route_is_published_next_to_the_catch_all(self):
        text = installer.caddy_config('media.example.test', 'https://school.example.test')
        self.assertIn(installer.CAPACITY_HANDLE, text)
        self.assertLess(text.index(installer.CAPACITY_HANDLE), text.index('    handle {\n        respond 404'))

    def test_the_capacity_insert_is_idempotent_and_refuses_unknown_files(self):
        original = 'site {\n    handle /healthz {\n        respond 200\n    }\n    handle {\n        respond 404\n    }\n}\n'
        once, changed = installer.caddy_capacity_insert(original)
        self.assertTrue(changed)
        self.assertIn(installer.CAPACITY_HANDLE, once)
        twice, changed = installer.caddy_capacity_insert(once)
        self.assertFalse(changed)
        self.assertEqual(once, twice)
        with self.assertRaises(ValueError):
            installer.caddy_capacity_insert('site {\n    respond 404\n}\n')

    def test_the_metrics_probe_gives_up_before_live_classes(self):
        unit = installer.metrics_unit()
        self.assertIn('\nOOMScoreAdjust=300\n', unit)
        self.assertIn('\nCPUWeight=10\n', unit)
        self.assertIn('metrics.py', unit)
        self.assertIn('admission.json', unit)


if __name__ == '__main__':
    unittest.main()
