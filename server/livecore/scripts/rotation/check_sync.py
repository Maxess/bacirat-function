"""Measure simultaneous brightness/tone edges on decoded reference movies."""
from array import array
import json
from pathlib import Path
import subprocess
import sys


def edges(flags, rate, trim=0):
    # Ignore the first 10 s (ICE, keyframe warm-up and measurement restart).
    # Screen only: exclude final 400 ms so stream teardown is not a test pulse.
    return [(i/rate, state) for i, state in enumerate(flags[:len(flags)-trim])
            if i >= 10*rate and state != flags[i-1]]


def check(path, screen=False):
    cmd = ['ffmpeg', '-nostdin', '-v', 'error', '-xerror', '-threads', '1', '-i', str(path)]
    def decode(*args):
        return subprocess.check_output(cmd + list(args) + ['-'])
    center='1190:380' if screen else '800:450'
    video = decode('-an', '-vf', f'fps=15,crop=4:4:{center},scale=1:1', '-pix_fmt', 'gray', '-f', 'rawvideo')
    pcm = array('h', decode('-vn', '-ar', '8000', '-ac', '1', '-f', 's16le'))
    if sys.byteorder == 'big':
        pcm.byteswap()
    bright = edges([v > 128 for v in video], 15, 6 if screen else 0)
    audible = edges([max(map(abs,pcm[i:i+160])) > 250 for i in range(0,len(pcm),160)], 50, 20 if screen else 0)
    delta = [round(1000*(t-u)) for t,on in bright for u,sound in audible
             if sound == on and abs(t-u) < 1]
    tail = round(len(video)/15-len(pcm)/8000, 3)
    ok = (len(delta) == len(bright) == len(audible) and len(delta) >= (len(video)/15-12)/2
          and bool(delta) and max(map(abs,delta)) <= 200 and abs(tail) <= .25)
    return dict(room=path.parent.name, seconds=round(len(video)/15,2), tail_s=tail,
                brightness=len(bright), audio=len(audible), video_minus_audio_ms=delta, ok=ok)


if __name__ == '__main__':
    rows = [check(Path(sys.argv[1])/'class.mp4',screen=True)] if sys.argv[2:]==['screen'] else [check(p) for p in sorted(Path(sys.argv[1]).glob('*/film.mp4'))]
    print(json.dumps(rows,indent=2))
    if not rows or not all(r['ok'] for r in rows):
        sys.exit(1)
