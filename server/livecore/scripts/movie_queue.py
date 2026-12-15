"""Timer dispatcher. No media parsing or credential storage as root."""
import json
import os
import re
import subprocess
import shutil
import sys
from pathlib import Path

BASE = Path('/opt/baci-portal/server/portal')
WORK = Path('/var/lib/baci-live/movies')


def invoke(user, command, payload):
    p = subprocess.run(['/usr/sbin/runuser', '-u', user, '--', *command],
                       input=json.dumps(payload).encode(), stdout=subprocess.PIPE,
                       check=True, timeout=10800)
    return json.loads(p.stdout)


def portal(action, **fields):
    return invoke('www-data', ['/usr/bin/php', '-d', 'display_errors=0', str(BASE/'movie.php')],
                  dict(action=action, **fields))


def media(epoch, permit=None):
    return invoke('baci-live', ['/usr/bin/python3', '-I', str(Path(__file__).resolve()), epoch], permit)


def dispatch(control=portal, worker=media):
    for epoch in control('list'):
        if not re.fullmatch('[a-f0-9]{24}', epoch):
            continue
        try:
            status = worker(epoch)
            if status.get('result') == 'ready':
                permit = control('permit', epoch=epoch)
                if not permit or permit.get('epoch') != epoch:
                    continue
                status = worker(epoch, permit)
            if status.get('result') in ('accepted', 'uncertain', 'retry', 'rejected', 'size'):
                control('result', epoch=epoch, result=status['result'], receipt=status.get('receipt',''))
        except Exception:
            print('Movie deferred; inspect private queue', file=sys.stderr)


def process(epoch, permit):
    # Only the unprivileged service user accesses the private capture directory.
    import fcntl
    import time
    sys.path.insert(0, str(Path(__file__).resolve().parent))
    from delivery import render, send_video, PART_LIMIT
    job = WORK/epoch
    if not job.is_dir() or job.is_symlink() or job.stat().st_uid != os.geteuid() or job.stat().st_mode & 0o077:
        raise ValueError('private capture required')
    with (job/'lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        result = job/'result.json'
        if result.exists():
            return json.loads(result.read_text())
        if (job/'attempt').exists():
            return dict(result='uncertain')
        film = job/'film.mp4'
        if not permit:
            if not film.exists():
                if shutil.disk_usage(job).free < 1024**3:
                    raise ValueError('storage reserve')
                render(job, film)
            return dict(result='ready')
        if permit['epoch'] != epoch or permit['until'] <= time.time():
            return dict(result='waiting')
        if film.is_symlink() or not 0 < film.stat().st_size <= PART_LIMIT:
            return dict(result='size')
        with (job/'attempt').open('x') as marker:
            os.fsync(marker.fileno())
        fd = os.open(job, os.O_DIRECTORY)
        try:
            os.fsync(fd)
            outcome, receipt = send_video(permit, film)
            record = dict(result=outcome, receipt=receipt)
            with (job/'receipt.tmp').open('x') as f:
                json.dump(record, f); f.flush(); os.fsync(f.fileno())
            (job/'receipt.tmp').replace(result)
            os.fsync(fd)
            return record
        finally:
            os.close(fd)


if __name__ == '__main__':
    os.umask(0o077)
    if len(sys.argv)==1 and os.geteuid()==0:
        dispatch()
    elif len(sys.argv)==2 and os.geteuid()!=0 and re.fullmatch('[a-f0-9]{24}',sys.argv[1]):
        print(json.dumps(process(sys.argv[1],json.load(sys.stdin))))
    else:
        sys.exit(2)
