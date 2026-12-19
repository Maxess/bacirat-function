"""Timer dispatcher. No media parsing or credential storage as root."""
import json
import os
import re
import subprocess
import signal
import time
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


def resource_pressure(root=Path('/proc')):
    # Back off before starting expensive work. Existing systemd CPU quota,
    # nice and IO weight still apply. Never gate delivery of a completed film.
    try:
        available = next(int(line.split()[1]) for line in (root/'meminfo').read_text().splitlines()
                         if line.startswith('MemAvailable:'))
        return available < 512 * 1024 or os.getloadavg()[0] > 1.5 * (os.cpu_count() or 1)
    except (OSError, StopIteration, ValueError):
        return False


def media(epoch, permit=None):
    command = ['/usr/bin/python3', '-I', str(Path(__file__).resolve()), epoch]
    if permit is not None:
        return invoke('baci-live', command, permit)
    if not (WORK/epoch/'film.mp4').exists() and resource_pressure():
        return dict(result='failed',reason='pressure')
    plan=portal('render',epoch=epoch)
    if not plan:
        return dict(result='waiting')
    # Only this private render group is stopped. Never interrupt an upload.
    with subprocess.Popen(['/usr/sbin/runuser','-u','baci-live','--',*command],
                          start_new_session=True, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
        proc.stdin.write(json.dumps({'prepare':True,'provider':plan.get('provider'),'labels':plan.get('labels',[]),'retry_id':plan.get('retry_id','')}).encode())
        proc.stdin.close()
        deadline=time.monotonic()+10800
        try:
            while True:
                try:
                    proc.wait(timeout=5)
                    if proc.returncode:
                        raise RuntimeError('renderer failed')
                    return json.loads(proc.stdout.read())
                except subprocess.TimeoutExpired:
                    if shutil.disk_usage(WORK).free < 512*1024**2:
                        return dict(result='failed',reason='disk')
                    if time.monotonic()>deadline or not portal('check',epoch=epoch):
                        return dict(result='waiting')
        finally:
            if proc.poll() is None:
                try:
                    os.killpg(proc.pid,signal.SIGTERM)
                except ProcessLookupError:
                    pass


def dispatch(control=portal, worker=media):
    for epoch in control('list'):
        if not re.fullmatch('[a-f0-9]{24}', epoch):
            continue
        try:
            phase='render'
            status = worker(epoch)
            if status.get('result')=='failed':
                control('defer',epoch=epoch,reason=status['reason'])
                continue
            while status.get('result') in ('ready','more'):
                phase='group'
                permit = control('permit', epoch=epoch)
                if not permit or permit.get('epoch') != epoch:
                    break
                phase='delivery'
                status = worker(epoch, permit)
            if status.get('result') in ('accepted', 'uncertain', 'retry', 'rejected', 'size', 'missing'):
                control('result', epoch=epoch, result=status['result'], receipt=status.get('receipt',''),
                        **({'diagnostic':status['diagnostic']} if status.get('diagnostic') else {}))
        except Exception:
            print('Movie deferred',epoch,phase,file=sys.stderr)
            if phase != 'delivery':
                try:
                    control('defer',epoch=epoch,reason=phase)
                except Exception:
                    print('Movie progress unavailable',file=sys.stderr)


def split_movie(film, parts, limit):
    """Pack consecutive GOPs by interleaved file offsets, not average bitrate."""
    import tempfile
    probe = subprocess.check_output(['ffprobe','-v','error','-select_streams','v:0',
        '-show_entries','packet=pos,flags','-of','csv=p=0',str(film)])
    keys = []
    for frame,row in enumerate(probe.splitlines()):
        pos,flags = row.split(b',')[:2]
        if b'K' in flags:
            keys.append((frame,int(pos)))
    if not keys or keys[0][0]!=0:
        return False
    # MP4 remuxing adds fresh sample tables. Measure actual output and
    # reduce the packing budget if any part would exceed the hard rail.
    budget = limit
    for _ in range(6):
        cuts=[]
        start=keys[0][1]
        for j,(_,pos) in enumerate(keys[1:]+[(None,film.stat().st_size)],1):
            if pos-start>budget:
                frame,boundary=keys[j-1]
                if boundary==start:
                    return False
                cuts.append(str(frame))
                start=boundary
        if not cuts and len(keys)>1:
            cuts.append(str(keys[-1][0]))
        if not cuts:
            return False
        with tempfile.TemporaryDirectory(dir=film.parent) as temp:
            subprocess.run(['ffmpeg','-nostdin','-v','error','-i',str(film),'-map','0','-c','copy',
                '-f','segment','-segment_frames',','.join(cuts),'-reset_timestamps','1',
                str(Path(temp)/'%06d.mp4')],check=True)
            sizes=[p.stat().st_size for p in Path(temp).glob('*.mp4')]
            if len(sizes)!=len(cuts)+1 or not min(sizes):
                return False
            if max(sizes)<=limit:
                Path(temp).rename(parts)
                return True
            budget-=max(sizes)-limit+4096
    return False


def process(epoch, permit=None):
    # Only the unprivileged service user accesses the private capture directory.
    import fcntl
    import time
    sys.path.insert(0, str(Path(__file__).resolve().parent))
    from delivery import render, send_video, PART_LIMIT
    from transport import movie_limit
    limit = movie_limit((permit or {}).get('provider'), PART_LIMIT)
    retry = (permit or {}).get('retry_id','')
    if retry and not re.fullmatch('[0-9a-f]{24}',retry): raise ValueError('Invalid retry ID')
    labels=(permit or {}).get('labels')
    if permit and permit.get('prepare'): permit=None
    job = WORK/epoch
    if retry and not job.exists():return dict(result='missing')
    if not job.is_dir() or job.is_symlink() or job.stat().st_uid != os.geteuid() or job.stat().st_mode & 0o077:
        raise ValueError('private capture required')
    with (job/'lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        # Give a confirmed operator retry its own durable attempt fence. Never
        # discard original receipts or resend acknowledged multipart segments.
        prefix = retry+'-' if retry else ''
        result = job/(prefix+'result.json')
        attempt = job/(prefix+'attempt')
        temporary = job/(prefix+'receipt.tmp')
        if result.exists():
            return json.loads(result.read_text())
        if attempt.exists():
            return dict(result='uncertain',diagnostic='interrupted-attempt')
        film = job/'film.mp4'
        parts = job/'parts'
        if retry and not film.exists(): return dict(result='missing')
        if not film.exists():
            if permit:
                raise ValueError('missing film')
            raw = sum(f.stat().st_size for f in job.iterdir() if f.suffix in ('.ogg', '.ivf') and not f.is_symlink())
            if shutil.disk_usage(job).free < 1024**3 + 2*raw:
                return dict(result='failed',reason='disk')
            try:
                if labels:
                    render(job, film, labels)
                else:
                    render(job, film)
            except (ValueError, subprocess.CalledProcessError) as exc:
                reason = 'ffmpeg' if isinstance(exc, subprocess.CalledProcessError) else 'capture'
                print('Movie deferred',epoch,reason,exc.returncode if reason=='ffmpeg' else str(exc),file=sys.stderr)
                return dict(result='failed',reason=reason)
        if film.is_symlink() or not film.stat().st_size:
            return dict(result='size')
        videos = [film]
        # Reuse the original boundaries across retries, including legacy jobs.
        if parts.exists() or film.stat().st_size > limit:
            if not parts.exists():
                if permit or shutil.disk_usage(job).free < film.stat().st_size + 1024**3:
                    return dict(result='waiting')
                if not split_movie(film, parts, limit):
                    return dict(result='size')
            videos = sorted(parts.glob('*.mp4'))
            if not videos or any(p.is_symlink() or not 0 < p.stat().st_size <= limit for p in videos):
                return dict(result='size')
        if not permit:
            return dict(result='ready')
        if permit['epoch'] != epoch or permit['until'] <= time.time():
            return dict(result='waiting')
        # One freshly verified permit per part. A crash after the attempt marker
        # but before a durable receipt must never cause a duplicate group post.
        i = 0
        while i < len(videos)-1 and (job/f'sent-{i}').exists():
            i += 1
        if len(videos)>1:
            permit=dict(permit,caption=f"{permit['caption']} · {i+1}/{len(videos)}")
        with attempt.open('x') as marker:
            os.fsync(marker.fileno())
        fd = os.open(job, os.O_DIRECTORY)
        try:
            os.fsync(fd)
            outcome, receipt = send_video(permit, videos[i])
            more = outcome=='accepted' and receipt and i+1 < len(videos)
            record = dict(result=outcome, receipt=receipt)
            if permit.get('_diagnostic'):
                record['diagnostic']=permit['_diagnostic']
            with temporary.open('x') as f:
                json.dump(record, f); f.flush(); os.fsync(f.fileno())
            temporary.replace(job/f'sent-{i}' if more else result)
            os.fsync(fd)
            if more:
                attempt.unlink()
                os.fsync(fd)
                return dict(result='more')
            return record
        finally:
            os.close(fd)


if __name__ == '__main__':
    os.umask(0o077)
    if len(sys.argv)==1 and os.geteuid()==0:
        dispatch()
    elif len(sys.argv)==2 and os.geteuid()!=0 and re.fullmatch('[a-f0-9]{24}',sys.argv[1]):
        request=json.load(sys.stdin)
        if request.get('prepare'):
            # Allow TemporaryDirectory to release partial PCM and video if a
            # new lesson starts during the off-peak rendering window.
            def interrupted(signum, frame):
                raise SystemExit(1)
            signal.signal(signal.SIGTERM,interrupted)
        print(json.dumps(process(sys.argv[1],request)))
    else:
        sys.exit(2)
