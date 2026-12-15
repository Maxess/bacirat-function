"""One-shot timer worker for a trusted, private, per-recording job directory."""
import fcntl
import json
import os
from pathlib import Path
import sys
import time
from render import render

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / 'recorder'))
from transport import send_video, PART_LIMIT


def run(job, now, encode=render, send=send_video):
    if job.is_symlink() or job.stat().st_mode & 0o077 or job.stat().st_uid != os.geteuid():
        raise ValueError('Expected private job directory')
    with (job/'lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        plan = json.loads((job/'plan.json').read_text())
        if plan.get('consent') is not True or not (job/'closed').is_file() or now < plan['not_before']:
            return 'waiting'
        if (job/'attempt').exists():
            return 'review'
        film = job/'film.mp4'
        if not film.exists():
            encode(job/'capture', film)
        if film.is_symlink() or not 0 < film.stat().st_size <= PART_LIMIT:
            return 'size'
        if not plan.get('deliver'):
            return 'rendered'
        permit = json.loads((job/'permit.json').read_text())
        if permit['epoch'] != plan['epoch'] or permit['until'] <= time.time():
            return 'expired'
        # An interruption after this durable fence requires human reconciliation.
        with (job/'attempt').open('x') as out:
            os.fsync(out.fileno())
        os.fsync(lock.fileno())
        fd = os.open(job, os.O_DIRECTORY)
        try:
            os.fsync(fd)
        finally:
            os.close(fd)
        result, receipt = send(permit, film)
        (job/'result.json').write_text(json.dumps(dict(result=result, receipt=receipt)))
        return result


if __name__ == '__main__':
    os.umask(0o077)
    print(run(Path(sys.argv[1]), time.time()))
