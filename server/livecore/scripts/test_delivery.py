import json
from pathlib import Path
import tempfile
import unittest
from delivery import run


class Delivery(unittest.TestCase):
    def test_once(self):
        with tempfile.TemporaryDirectory() as d:
            job = Path(d)
            (job/'plan.json').write_text(json.dumps(dict(epoch='one', consent=True, deliver=True, not_before=11)))
            (job/'permit.json').write_text(json.dumps(dict(epoch='one', until=4000000000)))
            calls = []
            def send(permit, film):
                calls.append(film.read_bytes())
                return 'uncertain', ''
            def tick(t):
                return run(job, t, lambda _, f: f.write_bytes(b'movie'), send)
            self.assertEqual(tick(12), 'waiting')
            (job/'closed').touch()
            self.assertEqual(tick(10), 'waiting')
            self.assertEqual(tick(11), 'uncertain')
            self.assertEqual(tick(12), 'review')
            self.assertEqual(calls, [b'movie'])


if __name__ == '__main__':
    unittest.main()
