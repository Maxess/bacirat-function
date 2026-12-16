"""Measure simultaneous brightness/tone edges on decoded reference movies."""
from array import array
import json
from pathlib import Path
import subprocess
import sys


def edges(flags, rate):
    # Ignore the first 10 s (ICE, keyframe warm-up and measurement restart).
    return [(i/rate, state) for i, state in enumerate(flags)
            if i >= 10*rate and state != flags[i-1]]


def check(path):
    cmd = ['ffmpeg', '-nostdin', '-v', 'error', '-xerror', '-threads', '1', '-i', str(path)]
    def decode(*args):
        return subprocess.check_output(cmd + list(args) + ['-'])
    video = decode('-an', '-vf', 'fps=15,crop=4:4:800:450,scale=1:1', '-pix_fmt', 'gray', '-f', 'rawvideo')
    pcm = array('h', decode('-vn', '-ar', '8000', '-ac', '1', '-f', 's16le'))
    if sys.byteorder == 'big':
        pcm.byteswap()
    bright = edges([v > 128 for v in video], 15)
    audible = edges([max(map(abs,pcm[i:i+160])) > 250 for i in range(0,len(pcm),160)], 50)
    delta = [round(1000*(t-u)) for t,on in bright for u,sound in audible
             if sound == on and abs(t-u) < 1]
    tail = round(len(video)/15-len(pcm)/8000, 3)
    ok = (len(delta) == len(bright) == len(audible) and len(delta) >= (len(video)/15-12)/2
          and bool(delta) and max(map(abs,delta)) <= 200 and abs(tail) <= .25)
    return dict(room=path.parent.name, seconds=round(len(video)/15,2), tail_s=tail,
                brightness=len(bright), audio=len(audible), video_minus_audio_ms=delta, ok=ok)


if __name__ == '__main__':
    rows = [check(p) for p in sorted(Path(sys.argv[1]).glob('*/film.mp4'))]
    print(json.dumps(rows,indent=2))
    if not rows or not all(r['ok'] for r in rows):
        sys.exit(1)
