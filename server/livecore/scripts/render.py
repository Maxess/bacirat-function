"""Offline single-presenter lab export. Never run inside the media process."""
import argparse
import os
from pathlib import Path
import re
import subprocess
import struct
import tempfile


def video_seconds(path):
    # IVF stores the presentation time in each frame, not in the frame count.
    size = path.stat().st_size
    with path.open('rb') as f:
        header = f.read(32)
        den, num = struct.unpack_from('<II', header, 16)
        last = None
        while f.tell() < size:
            length, last = struct.unpack('<IQ', f.read(12))
            if f.seek(length, 1) > size:
                raise ValueError('Truncated frame')
        if last is None or not den or not num or last*num > 10800*den:
            raise ValueError('Invalid video clock')
        return last*num/den + 0.1


def render(directory, output):
    if output.exists() or list(directory.glob('*.part')):
        raise ValueError('Capture incomplete or target already exists')
    segments = []
    for f in sorted(directory.iterdir()):
        m = re.fullmatch(r'(\d{13})-(1|2|4|16|64)-\d+\.(ogg|ivf)', f.name)
        if m and not f.is_symlink() and f.is_file():
            segments.append((int(m[1]), int(m[2]), f))
    if not segments or len(segments)>48:
        raise ValueError('Expected 1–48 closed segments')
    start = min(t for t, _, _ in segments)
    command = [os.getenv('FFMPEG','ffmpeg'), '-nostdin', '-v','error','-xerror', '-filter_complex_threads','1']
    sound = command.copy()
    mix = []
    duration = 0
    filters, audio, video = [], [], []
    for at, source, filename in segments:
        delay = at-start
        if delay > 10800000:
            raise ValueError('Not a single class')
        args = ['-threads','1','-i',str(filename)]
        if source in (1,16):
            sound += args
            i = len(audio)
            # Finite background even on FFmpeg versions that buffer -shortest.
            with filename.open('rb') as stream:
                stream.seek(max(0, filename.stat().st_size-65536))
                header=stream.read().rsplit(b'OggS',1)[-1]
            samples=int.from_bytes(header[2:10],'little')
            if not 0<samples<=48000*10800:
                raise ValueError('Invalid Opus clock')
            duration=max(duration,delay/1000+samples/48000)
            # Regenerate audio timestamps from decoded samples. Preserve the
            # wall-clock offset as silence even when an Opus stream resets PTS.
            mix.append(f'[{i}:a]aresample=48000,asetpts=N/SR/TB,adelay={delay}|{delay}[a{i}]')
            audio.append(f'[a{i}]')
        else:
            command += args
            i = len(video)
            duration=max(duration,delay/1000+video_seconds(filename))
            width,height=(960,540) if source in (4,64) else (240,136)
            filters.append(f'[{i}:v]scale={width}:{height}:force_original_aspect_ratio=decrease,setsar=1,setpts=PTS-STARTPTS+{delay}/1000/TB[v{i}]')
            video.append((source,i))
    if audio:
        mix.append(''.join(audio)+f'amix=inputs={len(audio)}:duration=longest:dropout_transition=0,volume={len(audio)},alimiter=limit=0.95,apad=whole_len={int(duration*48000)},asetpts=N/SR/TB[a]')
    else:
        mix.append(f'anullsrc=r=48000:cl=stereo,atrim=duration={duration}[a]')
    filters.append(f'color=c=0x152032:s=960x540:r=15:d={duration}[base0]')
    for j,(source,i) in enumerate(sorted(video,key=lambda pair:(-pair[0],pair[1]))):
        pos='(W-w)/2:(H-h)/2' if source in (4,64) else 'W-w-12:H-h-12'
        filters.append(f'[base{j}][v{i}]overlay={pos}:eof_action=pass:repeatlast=0[base{j+1}]')
    with tempfile.TemporaryDirectory(dir=output.parent) as tmp:
        result=Path(tmp)/'film.mp4'
        # A VP8 size change can reinitialize a shared filter graph and
        # restart its audio clock. Finish AAC independently, then copy it.
        track = Path(tmp)/'mix.m4a'
        subprocess.run(sound + ['-filter_complex',';'.join(mix),'-map','[a]',
                       '-t',str(min(duration,10800)),'-c:a','aac','-b:a','64k',str(track)],check=True)
        command += ['-i',str(track),'-filter_complex',';'.join(filters),'-map',f'[base{len(video)}]','-map',f'{len(video)}:a:0',
                    '-shortest','-t','10800','-c:v','libx264','-pix_fmt','yuv420p','-preset','veryfast',
                    '-threads','1','-crf','25','-maxrate','700k','-bufsize','1400k','-g','75','-c:a','copy','-movflags','+faststart',str(result)]
        subprocess.run(command, check=True)
        os.link(result,output)


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('directory',type=Path)
    parser.add_argument('output',type=Path)
    args=parser.parse_args()
    os.nice(10)
    render(args.directory,args.output)
