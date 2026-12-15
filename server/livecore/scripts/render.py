"""Offline single-presenter lab export. Never run inside the media process."""
import argparse
import os
from pathlib import Path
import re
import subprocess
import tempfile


def render(directory, output):
    if output.exists() or list(directory.glob('*.part')):
        raise ValueError('Capture incomplete or target already exists')
    segments = []
    for f in sorted(directory.iterdir()):
        m = re.fullmatch(r'(\d{13})-(1|2|4|16)-\d+\.(ogg|ivf)', f.name)
        if m and not f.is_symlink() and f.is_file():
            segments.append((int(m[1]), int(m[2]), f))
    if not segments or len(segments)>48:
        raise ValueError('Expected 1–48 closed segments')
    start = min(t for t, _, _ in segments)
    command = [os.getenv('FFMPEG','ffmpeg'), '-nostdin', '-v','error','-xerror', '-filter_complex_threads','1']
    duration = 0
    filters, audio, video = [], [], []
    for i,(at, source, filename) in enumerate(segments):
        delay = at-start
        if delay > 10800000:
            raise ValueError('Not a single class')
        command += ['-threads','1','-i',str(filename)]
        if source in (1,16):
            # Finite background even on FFmpeg versions that buffer -shortest.
            with filename.open('rb') as stream:
                stream.seek(max(0, filename.stat().st_size-65536))
                header=stream.read().rsplit(b'OggS',1)[-1]
            samples=int.from_bytes(header[2:10],'little')
            if not 0<samples<=48000*10800:
                raise ValueError('Invalid Opus clock')
            duration=max(duration,delay/1000+samples/48000)
            filters.append(f'[{i}:a]asetpts=PTS-STARTPTS,aresample=48000,adelay={delay}|{delay}[a{i}]')
            audio.append(f'[a{i}]')
        else:
            width,height=(960,540) if source==4 else (240,136)
            filters.append(f'[{i}:v]scale={width}:{height}:force_original_aspect_ratio=decrease,setsar=1,setpts=PTS-STARTPTS+{delay}/1000/TB[v{i}]')
            video.append((source,i))
    if not audio:
        raise ValueError('No audio clock for this export')
    filters.append(''.join(audio)+f'amix=inputs={len(audio)}:duration=longest:dropout_transition=0,volume={len(audio)},alimiter=limit=0.95[a]')
    filters.append(f'color=c=0x152032:s=960x540:r=15:d={duration}[base0]')
    for j,(source,i) in enumerate(sorted(video,reverse=True)):
        pos='(W-w)/2:(H-h)/2' if source==4 else 'W-w-12:H-h-12'
        filters.append(f'[base{j}][v{i}]overlay={pos}:eof_action=pass:repeatlast=0[base{j+1}]')
    with tempfile.TemporaryDirectory(dir=output.parent) as tmp:
        result=Path(tmp)/'film.mp4'
        command += ['-filter_complex',';'.join(filters),'-map',f'[base{len(video)}]','-map','[a]',
                    '-shortest','-t','10800','-c:v','libx264','-pix_fmt','yuv420p','-preset','veryfast',
                    '-threads','1','-crf','25','-c:a','aac','-b:a','64k','-movflags','+faststart',str(result)]
        subprocess.run(command, check=True)
        os.link(result,output)


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('directory',type=Path)
    parser.add_argument('output',type=Path)
    args=parser.parse_args()
    os.nice(10)
    render(args.directory,args.output)
