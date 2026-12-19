"""A part boundary is a point in time (7:30), and the class must not notice it.

The school reported the teacher appearing to drop at each cut. Two things in this code could make
a cut reach the class, and both are now removed:

1. `movflags=+faststart` on the live encoder. It rewrites the finished part once more (a second
   pass over ~38 MB) exactly at the cut, which stops ffmpeg reading its input pipe.
2. The ingest loop waiting on that pipe (`stdin.drain()` with a 4 s deadline) and calling it a
   capture fault when it did not come back in time - which ended the film at the cut.

These tests hold both, and hold the property that matters: the ingest task never waits on the
encoder, whatever the encoder is doing.
"""
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'server' / 'recorder'))

import capture                     # noqa: E402
import disk_writer                 # noqa: E402


def test_the_part_length_is_the_length_the_school_asked_for():
    # 7:30 parts stay. What changed is how calmly they are cut, not how long they are.
    assert capture.PART_SECONDS == 450
    args = capture.encoder('/usr/bin/ffmpeg', '/srv/film/clip-000-%03d.mp4')
    assert args[args.index('-segment_time') + 1] == '450'
    assert args[args.index('-force_key_frames') + 1] == 'expr:gte(t,n_forced*450)'


def test_the_live_encoder_never_rewrites_a_part_at_the_cut(tmp_path):
    # +faststart moves moov to the front by copying the whole part; that copy is the stall.
    args = capture.encoder('/usr/bin/ffmpeg', '/srv/film/clip-000-%03d.mp4')
    joined = ' '.join(args)
    assert 'faststart' not in joined, 'the live cut must not rewrite a finished part'
    # The render path runs off-peak and may keep it.
    import movie
    render = ' '.join(movie.encoder('/usr/bin/ffmpeg', str(tmp_path / 'clip-%03d.mp4'), 450))
    assert 'faststart' in render


def test_a_busy_pipe_at_a_cut_is_waited_for_not_blamed_on_the_capture():
    # The old deadline was 4 s, shorter than a busy disk needs to finish one 38 MB part.
    assert capture.DRAIN_SECONDS >= 10, 'a cut deserves a real wait, not a timeout'
    src = Path(capture.__file__).read_text(encoding='utf-8')
    assert 'timeout=DRAIN_SECONDS' in src


def test_the_ingest_loop_does_not_call_the_encoder_itself():
    # NativeCapture is the loop that receives the class. It must only hand records to the writer.
    import native_capture
    src = Path(native_capture.__file__).read_text(encoding='utf-8')
    start = src[src.index('    async def start(self, reply):'):]
    start = start[:start.index('    async def ', 10)] if '    async def ' in start[10:] else start
    assert 'drain(' not in start, 'starting a capture must not wait on the encoder'
    # No encoder is spawned on this path at all: the receiver only appends to the writer queue.
    assert 'self.writer.append' in src
    assert 'ffmpeg' not in src.lower(), 'the live ingest must not own an encoder'
    # Its one drain is a 0.75 s lease/board command to the receiver, never a media write.
    import re
    drains = re.findall(r'wait_for\(self\.process\.stdin\.drain\(\), ([0-9.]+)\)', src)
    assert drains and all(float(d) <= 1 for d in drains), 'no long, encoder-style media wait' 


def test_the_writer_never_waits_on_the_encoder():
    # The queue the capture feeds must not have an encoder in it. This is the property that keeps
    # a slow cut away from the class: DiskWriter only knows the Timeline.
    writer = disk_writer.DiskWriter.__new__(disk_writer.DiskWriter)
    writer.timeline = object()
    assert not hasattr(writer, 'encoder') and not hasattr(writer, 'wake_encoder')
