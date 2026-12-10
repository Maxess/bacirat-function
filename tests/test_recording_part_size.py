"""One film part must stay far below the messenger's own upload ceiling.

Bale documents 50 MB for sendVideo (docs.bale.ai), Telegram allows more and Rubika less, so a
part that fits Bale fits all three. Measured with this project's own encoder on the VPS build
(ffmpeg 7.1.6): 450 s of the real 1280x720 canvas was 38.8 MiB - only 13% under the old
45 MB rail, and the 1280k buffer let a part spike above its average. 240 s measures ~21 MiB.
"""
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'server' / 'recorder'))

import movie                      # noqa: E402
import transport                  # noqa: E402

BALE_LIMIT = 50 * 1000 * 1000     # documented per-video ceiling
MIB = 1024 * 1024


def test_a_part_is_cut_short_enough_for_every_messenger():
    # Measured on the real canvas: 21.09 MiB for a 240 s part (ffmpeg 7.1.6). Allow 25% for a
    # busier screen share and check the result against Bale's documented 50 MB.
    measured = 21.09 * MIB
    worst = measured * 1.25
    assert worst < BALE_LIMIT * 0.75, (
        f"a {movie.PART_SECONDS}s part could reach {worst / MIB:.1f} MiB, "
        f"too close to Bale's {BALE_LIMIT / MIB:.0f} MiB")
    # A 40-minute lesson must not need an absurd number of parts either.
    assert -(-2400 // movie.PART_SECONDS) == 10


def test_the_transport_rail_is_below_the_documented_ceiling():
    assert transport.PART_LIMIT < BALE_LIMIT, 'the rail must never exceed the messenger limit'
    assert transport.PART_LIMIT > 21.09 * MIB * 2, 'but must fit a real part with room'


def test_a_two_hour_bell_still_fits_the_part_rail():
    # MAX_DURATION is 7250 s; the part count must stay under MAX_PARTS (48).
    parts = -(-7250 // movie.PART_SECONDS)
    assert parts <= 48, f'a two-hour bell would need {parts} parts'


def test_an_oversized_part_is_reported_as_its_own_reason():
    # A film that captured perfectly must never be blamed as a broken capture.
    assert issubclass(transport.Oversize, transport.ProtocolError)
    assert getattr(transport.Oversize(), 'oversize', False) is True


def test_a_file_over_the_rail_raises_oversize(tmp_path):
    big = tmp_path / 'lesson.mp4'
    big.write_bytes(b'\0' * (transport.PART_LIMIT + 1))
    try:
        transport.multipart('https://example.test/x', {}, 'video', big)
    except transport.Oversize:
        return
    except transport.ProtocolError:
        raise AssertionError('an oversized part must be distinguishable from a failed capture')
    raise AssertionError('an oversized part must be refused before the provider is called')
