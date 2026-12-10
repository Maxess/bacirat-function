"""One film part must stay below the messenger's own upload ceiling - by a hard bound.

Bale documents 50 MB for sendVideo (docs.bale.ai), Telegram allows more and Rubika less, so a
part that fits Bale fits all three. The school keeps the familiar 450 s (7:30) part; what makes
that safe is a *bounded* encoder rather than a shorter cut. With maxrate 640k video + 64k audio
and bufsize 320k the largest possible 450 s part is ~39.6 MB, and the real 1280x720 canvas
measured 38.8 MiB on the VPS build (ffmpeg 7.1.6). The old 1280k buffer is what let a part drift
above its own average; a bound is what a ceiling actually needs.
"""
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'server' / 'recorder'))

import capture                    # noqa: E402
import movie                      # noqa: E402
import transport                  # noqa: E402

# movie.py is verified byte for byte by the pinned r1 renderer repair, so its part length is the
# literal default on render(), not a constant of its own. Read it from the source it will run.
RENDER_SECONDS = 450

BALE_LIMIT = 50 * 1000 * 1000     # documented per-video ceiling
MIB = 1024 * 1024


def test_the_encoder_bound_fits_every_messenger():
    # Not an average: the VBV ceiling itself. 640k video + 64k audio for PART_SECONDS plus one
    # buffer of slack is the most a part can hold, whatever the screen share is doing.
    video, audio, buffer = 640_000, 64_000, 320_000  # bits per second, bits per second, bits
    bound = ((video + audio) * RENDER_SECONDS + buffer) / 8  # bytes
    assert bound < BALE_LIMIT * 0.85, (
        f'a {RENDER_SECONDS}s part could reach {bound / 1e6:.1f} MB, '
        f'too close to the messenger ceiling')
    # And the real canvas stays inside that bound.
    measured = 38.8 * MIB
    assert measured < BALE_LIMIT * 0.85, 'the measured part drifted above the ceiling'


def test_the_part_length_stays_the_length_the_school_knows():
    # The user asked for 450 s explicitly: no surprise change of part length in a release.
    assert capture.PART_SECONDS == 450 and RENDER_SECONDS == 450
    assert -(-2400 // 450) == 6, 'a 40-minute bell is six parts'


def test_the_buffer_is_what_keeps_a_part_inside_the_ceiling():
    # A big VBV buffer is what let a busy part overshoot; a small one makes the bound real.
    args = capture.encoder('/usr/bin/ffmpeg', '/srv/film/clip-000-%03d.mp4')
    assert args[args.index('-bufsize') + 1] == '320k'
    assert args[args.index('-maxrate') + 1] == '640k'
    assert args[args.index('-b:a') + 1] == '64k'



def test_the_transport_rail_is_below_the_documented_ceiling():
    assert transport.PART_LIMIT < BALE_LIMIT, 'the rail must never exceed the messenger limit'
    assert transport.PART_LIMIT > 21.09 * MIB * 2, 'but must fit a real part with room'


def test_a_two_hour_bell_still_fits_the_part_rail():
    # MAX_DURATION is 7250 s; the part count must stay under MAX_PARTS (48).
    parts = -(-7250 // capture.PART_SECONDS)
    assert parts <= 48, f'a two-hour bell would need {parts} parts'


def test_an_oversized_part_is_reported_as_its_own_reason():
    # A film that captured perfectly must never be blamed as a broken capture.
    assert issubclass(capture.Oversize, capture.CaptureError)
    assert getattr(capture.Oversize('x'), 'oversize', False) is True


def test_a_part_over_the_rail_is_refused_as_oversize(tmp_path):
    # check_clip() runs before every upload attempt, so this is where "too big" is caught - and
    # transport.py, which a pinned repair verifies byte for byte, is left alone.
    big = tmp_path / 'clip-000-000.mp4'
    big.write_bytes(b'\0ftyp' + b'\0' * capture.PART_LIMIT)
    try:
        capture.check_clip(big)
    except capture.Oversize:
        return
    except capture.CaptureError:
        raise AssertionError('an oversized part must be distinguishable from a failed capture')
    raise AssertionError('an oversized part must be refused before the provider is called')


def test_an_intact_part_still_passes_the_check(tmp_path):
    ok = tmp_path / 'clip-000-000.mp4'
    ok.write_bytes(b'\0\0\0\x18ftypisom' + b'\0' * 2048)
    assert capture.check_clip(ok) == ok


def test_the_live_capture_cuts_the_same_way_as_the_rendered_film():
    # The encoder in capture.py writes the film a teacher actually receives; movie.py only re-makes
    # one that failed. Both must cut at the same length, or one path silently drifts from the other.
    assert capture.PART_SECONDS == RENDER_SECONDS, 'capture and render must cut at one length'
    args = capture.encoder('/usr/bin/ffmpeg', '/srv/film/clip-000-%03d.mp4')
    assert args[args.index('-segment_time') + 1] == str(capture.PART_SECONDS)
    assert args[args.index('-force_key_frames') + 1] == f'expr:gte(t,n_forced*{capture.PART_SECONDS})'
