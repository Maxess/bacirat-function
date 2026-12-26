"""Offline timeline and legacy capture export. Never run inside the media process."""
import argparse
import contextlib
import os
from pathlib import Path
import re
import subprocess
import struct
import shutil
import sys
import tempfile


def prepare_video(path, scratch):
    # Keep VP8 decode order and original captures. Patch timestamps only on
    # a private copy, created lazily on the first repeated/backwards frame.
    size = path.stat().st_size
    fixed = scratch/path.name
    last = -1
    with path.open('rb') as f, contextlib.ExitStack() as stack:
        header = f.read(32)
        if len(header)!=32 or header[:4]!=b'DKIF' or header[8:12]!=b'VP80':
            raise ValueError('Invalid IVF header')
        den, num = struct.unpack_from('<II', header, 16)
        if not den or not num:
            raise ValueError('Invalid video clock')
        if size == 32:
            print('Skipping header-only video:', path.name, file=sys.stderr)
            return None, 0
        copy = None
        while f.tell() < size:
            raw = f.read(12)
            if len(raw)!=12:
                raise ValueError('Truncated frame header')
            length, pts = struct.unpack('<IQ', raw)
            if not length or f.tell()+length > size:
                raise ValueError('Truncated frame')
            if pts <= last:
                if copy is None:
                    shutil.copyfile(path, fixed)
                    copy = stack.enter_context(fixed.open('r+b'))
                pts = last+1
                copy.seek(f.tell()-8)
                copy.write(struct.pack('<Q', pts))
            if pts*num > 10800*den:
                raise ValueError('Invalid video clock')
            last = pts
            f.seek(length, 1)
        return (fixed if copy else path), last*num/den + 0.1


def classroom(sources, labels, tmp):
    # Reserve non-overlapping rectangles for every source, including reconnects.
    boxes = {}
    layers = ['drawbox=x=26:y=69:w=1548:h=2:c=0x33465e:t=fill']
    labels = [str(v or '')[:32] for v in (list(labels or [])+['']*3)[:3]]
    school, subject, teacher = labels
    font = Path('/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf')
    def text(value, right, y, size, color='e1edff'):
        if not font.exists() or not value:
            return
        # Never interpolate school-provided text into the filter expression.
        path = Path(tmp)/f'label{len(layers)}.txt'
        path.write_text(' '.join(value.split()),encoding='utf-8')
        layers.append(f'drawtext=fontfile={font}:textfile={path}:expansion=none:fontsize={size}:fontcolor=0x{color}:x={right}-tw:y={y}')
    def rect(x,y,w,h,color):
        layers.append(f'drawbox=x={x}:y={y}:w={w}:h={h}:c=0x{color}:t=fill')
    def panel(x,y,w,h):
        rect(x,y,w,h,'30425c')
        rect(x+2,y+2,w-4,h-4,'16243a')
    title='  •  '.join(v for v in (school,'کلاس مجازی',subject) if v)
    text(title,1510,22,min(26,1450//len(title)))
    rect(1532,16,42,40,'185058')
    rect(1542,28,22,14,'5eddd2')
    rect(26,16,310,40,'1d334d')
    text('طراحی و توسعه : سید مهدی بیات',319,26,18,'b5d6ea')
    if 128 in sources:
        return {128:(16,78,1568,810)},layers
    main=[k for k in (4,64) if k in sources]
    h=568 if main and 2 in sources else 792
    for index,k in enumerate(main):
        w=766 if len(main)==2 else 1548
        x=26+index*782
        panel(x,86,w,h)
        rect(x+16,132,w-32,2,'2a3b54')
        rect(x+w-30,105,10,10,'53d5cd')
        text('تختهٔ کلاس' if k==64 else 'صفحهٔ مشترک',x+w-44,99,21)
        boxes[k]=(x+14,144,w-28,h-72)
    if 2 in sources:
        y=670 if main else 86
        panel(26,y,1548,878-y)
        rect(1380,y+16,2,846-y,'30425c')
        rect(1544,y+30,10,10,'b3aaff')
        text('وب‌کم‌ها',1530,y+22,21)
        text('نمای کلاس',1546,y+68,17,'a8bfd9')
        text(teacher[:14],1546,y+116,17)
        boxes[2]=(542,y+14,320,180) if main else (40,100,1326,764)
    for x,y,w,h in boxes.values():
        rect(x,y,w,h,'091426')
    return boxes,layers


def render(directory, output, labels=None):
    if output.exists() or list(directory.glob('*.part')):
        raise ValueError('Capture incomplete or target already exists')
    with tempfile.TemporaryDirectory(dir=output.parent) as scratch:
        _render(directory, output, labels, Path(scratch))



def timeline_audio(command, audio, start, duration, scratch):
    # Reuse a sparse PCM lane whenever two microphone segments don't overlap.
    # Avoid a long adelay buffer and an open decoder per past speaker.
    lanes = []
    for at, _, path, end in sorted(audio):
        pos = (at-start)*96  # 48 kHz, mono, signed 16-bit
        lane = next((p for p in lanes if p.stat().st_size <= pos), None)
        if lane is None:
            lane = scratch/f'audio-{len(lanes)}.pcm'
            lane.touch()
            lanes.append(lane)
        with lane.open('r+b') as stream:
            stream.seek(pos)
            subprocess.run(command+['-threads','1','-i',str(path),'-vn','-t',str((end-at)/1000),
                           '-ar','48000','-ac','1','-f','s16le','pipe:1'], stdout=stream, check=True)
    args = command.copy()
    for lane in lanes:
        args += ['-f','s16le','-ar','48000','-ac','1','-i',str(lane)]
    if lanes:
        mix = f'amix=inputs={len(lanes)}:duration=longest:dropout_transition=0,volume={len(lanes)},alimiter=limit=0.95,apad'
        args += ['-filter_complex',mix]
    else:
        args += ['-f','lavfi','-i','anullsrc=r=48000:cl=mono']
    track = scratch/'mix.m4a'
    subprocess.run(args+['-t',str(duration),'-c:a','aac','-b:a','80k',str(track)],check=True)
    for lane in lanes:
        lane.unlink()
    return track


def layout(active):
    # Main row: board, then shares. Camera-only scenes use the entire stage.
    import math
    main = [i for kind in (64,4) for i,k in active if k==kind]
    cams = [i for i,k in active if k==2]
    def grid(ids, y, height):
        if not ids:
            return
        cols = min(len(ids),math.ceil(math.sqrt(len(ids)*810/height)))
        rows = math.ceil(len(ids)/cols)
        w,h = 1568//cols//2*2, height//rows//2*2
        for j,i in enumerate(ids):
            yield i,(16+j%cols*w,y+j//cols*h,w-4,h-4)
    strip = min(360,204+60*((len(cams)-1)//5)) if cams and main else 0
    yield from grid(main,78,810-strip)
    yield from grid(cams,888-strip if main else 78,strip if main else 810)


def timeline_render(segments, output, labels, scratch):
    start = min(s[0] for s in segments)
    duration = (max(s[3] for s in segments)-start)/1000
    if not 0 < duration <= 10800:
        raise ValueError('Invalid class timeline')
    command = [os.getenv('FFMPEG','ffmpeg'),'-nostdin','-v','error','-xerror','-filter_complex_threads','1']
    audio = [s for s in segments if s[1] in (1,16)]
    video = sorted(s for s in segments if s[1] not in (1,16))
    track = timeline_audio(command,audio,start,duration,scratch)
    _,layers = classroom({128},labels,scratch)
    filters = [f'color=c=0x101c30:s=1600x900:r=15:d={duration},'+','.join(layers)+'[base0]']
    # Recompute only at a start/stop boundary. Coalesce identical rectangles.
    placements = [{} for _ in video]
    boundaries = sorted({t for a,_,_,b in video for t in (a,b)})
    for a,b in zip(boundaries,boundaries[1:]):
        active = [(i,k) for i,(t,k,_,end) in enumerate(video) if t<=a<end]
        for i,rect in layout(active):
            spans = placements[i].setdefault(rect,[])
            if spans and spans[-1][1]==a:
                spans[-1][1]=b
            else:
                spans.append([a,b])
    layer=0
    for i,(at,_,path,end) in enumerate(video):
        # WebRTC changes VP8 resolution midstream. Rebuilding the graph resets
        # every overlay clock, leaving the last frame frozen until the end.
        command += ['-reinit_filter','0','-threads','1','-i',str(path)]
        places = placements[i]
        tags = ''.join(f'[p{i}_{j}]' for j in range(len(places)))
        filters.append(f'[{i}:v]settb=AVTB,setpts=PTS-STARTPTS+{at-start}*1000,split={len(places)}'+tags)
        for j,((x,y,w,h),spans) in enumerate(places.items()):
            show = '+'.join(f'gte(t,{(a-start)/1000})*lt(t,{(b-start)/1000})' for a,b in spans)
            filters.append(f'[p{i}_{j}]scale={w}:{h}:force_original_aspect_ratio=decrease,setsar=1[v{layer}]')
            filters.append(f"[base{layer}][v{layer}]overlay={x}+({w}-w)/2:{y}+({h}-h)/2:enable='{show}':eof_action=repeat[base{layer+1}]")
            layer+=1
    graph=scratch/'scene.txt'
    graph.write_text(';'.join(filters))
    result=scratch/'film.mp4'
    subprocess.run(command+['-i',str(track),'-filter_complex_script',str(graph),'-map',f'[base{layer}]',
                   '-map',f'{len(video)}:a','-t',str(duration),'-c:a','copy','-c:v','libx264','-threads','1',
                   '-pix_fmt','yuv420p','-preset','veryfast','-crf','25','-maxrate','700k','-bufsize','1400k',
                   '-g','75','-movflags','+faststart',str(result)],check=True)
    os.link(result,output)


def _render(directory, output, labels, scratch):
    timeline=[]
    for f in sorted(directory.glob('track-*')):
        match=re.fullmatch(r'track-(\d{13})-(\d{13})-(1|2|4|16|64)-\d+\.(ogg|ivf)',f.name)
        if not match or f.is_symlink() or not f.is_file():
            raise ValueError('Invalid timeline file')
        end,at,kind=map(int,match.groups()[:3])
        if end<at or (kind in (1,16))!=(f.suffix=='.ogg'):
            raise ValueError('Invalid timeline segment')
        if f.suffix=='.ivf':
            f,_=prepare_video(f,scratch)
            if f is None:continue
        timeline.append((at,kind,f,max(at+1,end)))
    if timeline:
        return timeline_render(timeline,output,labels,scratch)
    segments = []
    lengths = {}
    for f in sorted(directory.iterdir()):
        m = re.fullmatch(r'(\d{13})-(1|2|4|16|64|128)-\d+\.(ogg|ivf)', f.name)
        if m and not f.is_symlink() and f.is_file():
            if f.suffix == '.ivf':
                f, seconds = prepare_video(f, scratch)
                if f is None:
                    continue
                lengths[f] = seconds
            segments.append((int(m[1]), int(m[2]), f))
    if any(k==128 for _,k,_ in segments):
        segments=[s for s in segments if s[1] in (1,16,128)]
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
            duration=max(duration,delay/1000+lengths[filename])
            video.append((source,i,delay,lengths[filename]))
    if audio:
        mix.append(''.join(audio)+f'amix=inputs={len(audio)}:duration=longest:dropout_transition=0,volume={len(audio)},alimiter=limit=0.95,apad=whole_len={int(duration*48000)},asetpts=N/SR/TB[a]')
    else:
        mix.append(f'anullsrc=r=48000:cl=stereo,atrim=duration={duration}[a]')
    with tempfile.TemporaryDirectory(dir=output.parent) as tmp:
        boxes,layers=classroom({v[0] for v in video},labels,tmp)
        filters.append(f'color=c=0x101c30:s=1600x900:r=15:d={duration},'+','.join(layers)+'[base0]')
        for j,(source,i,delay,length) in enumerate(video):
            x,y,w,h=boxes[source]
            filters.append(f'[{i}:v]scale={w}:{h}:force_original_aspect_ratio=decrease,setsar=1,setpts=PTS-STARTPTS+{delay}/1000/TB[v{i}]')
            # Allow a short reconnect gap, never freeze a composite for a long audio tail.
            eof = 'repeat:repeatlast=1' if source==128 else 'pass:repeatlast=0'
            if source==128:
                eof += f":enable='between(t,{delay/1000},{delay/1000+length+2})'"
            filters.append(f'[base{j}][v{i}]overlay={x}+({w}-w)/2:{y}+({h}-h)/2:eof_action={eof}[base{j+1}]')
        result=Path(tmp)/'film.mp4'
        # A VP8 size change can reinitialize a shared filter graph and
        # restart its audio clock. Finish AAC independently, then copy it.
        track = Path(tmp)/'mix.m4a'
        subprocess.run(sound + ['-filter_complex',';'.join(mix),'-map','[a]',
                       '-t',str(min(duration,10800)),'-c:a','aac','-b:a','64k',str(track)],check=True)
        command += ['-i',str(track),'-filter_complex',';'.join(filters),'-map',f'[base{len(video)}]','-map',f'{len(video)}:a:0',
                    '-t',str(min(duration,10800)),'-c:v','libx264','-pix_fmt','yuv420p','-preset','veryfast',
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
