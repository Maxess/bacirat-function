package livecore

import (
	"time"

	"github.com/pion/rtp"
)

// Archive only. Stamp complete frames on the same monotonic server timeline
// as audio, before disk I/O. Never rewrite timestamps on the live tracks.
type captureClock struct {
	sink
	start, at       time.Time
	audio           bool
	samples         int64
	last            uint32
	initial, origin uint32
	offset          int64
	driftAt         time.Time
	drift           int64
	inFrame         bool
	q               *captureQueue // live discontinuity metrics (nil in tests)
}

// Follow RTP between server anchors. A delayed burst is not a media gap:
// require sustained drift before changing the anchor, unless the sender clock
// has jumped or stopped outright. Use the smallest deviation over the window.
func (c *captureClock) position(ts uint32, rate int64) int64 {
	wall := c.at.Sub(c.start).Microseconds() * rate / 1000000
	pos := int64(ts-c.origin) + c.offset
	diff := wall - pos
	switch {
	case diff > rate/2 || diff < -rate/2:
		c.origin = ts
		c.offset = wall
		c.drift = 0
		if c.q != nil {
			c.q.noteReanchor(diff, rate)
		}
		return wall
	case diff < rate/25 && diff > -rate/25:
		c.drift = 0
	case c.drift == 0 || (c.drift < 0) != (diff < 0):
		c.drift = diff
		c.driftAt = c.at
	default:
		if diff > 0 {
			c.drift = min(diff, c.drift)
		} else {
			c.drift = max(diff, c.drift)
		}
		if c.at.Sub(c.driftAt) >= 350*time.Millisecond {
			pos += c.drift
			c.offset += c.drift
			if c.q != nil {
				c.q.noteDriftApply(c.drift, rate)
			}
			c.drift = 0
		}
	}
	return max(0, pos)
}

func (c *captureClock) WriteRTP(p *rtp.Packet) error {
	if len(p.Payload) == 0 {
		return nil
	}
	first := c.start.IsZero()
	if first {
		c.start = c.at
		c.initial = p.Timestamp
		c.origin = p.Timestamp
	}
	if !c.audio {
		if !c.inFrame {
			stamp := uint32(c.position(p.Timestamp, 90000))
			if !first && stamp <= c.last {
				stamp = c.last + 1
			}
			c.last = stamp
		}
		c.inFrame = !p.Marker
		p.Timestamp = c.last
		return c.sink.WriteRTP(p)
	}
	// Pion Ogg counts encoded samples, ignoring RTP gaps. Replace missing
	// time with 20 ms Opus silence, not a stretched final video frame.
	target := c.position(p.Timestamp, 48000)
	if c.samples-target > 4800 {
		return nil
	}
	for target-c.samples >= 960 {
		if err := c.sink.WriteRTP(&rtp.Packet{Payload: []byte{0xf8, 0xff, 0xfe}}); err != nil {
			return err
		}
		c.samples += 960
	}
	if err := c.sink.WriteRTP(p); err != nil {
		return err
	}
	c.samples += opusDuration(p.Payload)
	return nil
}

// RFC 6716 section 3.1, in 48 kHz samples. Called after writer validation.
func opusDuration(data []byte) int64 {
	toc := data[0]
	count := int64(1)
	switch toc & 3 {
	case 1, 2:
		count = 2
	case 3:
		if len(data) < 2 {
			return 0
		}
		count = int64(data[1] & 63)
	}
	i := (toc >> 3) & 3
	switch {
	case toc >= 128:
		return count * (120 << i)
	case toc >= 96:
		return count * (480 << (i & 1))
	default:
		return count * [4]int64{480, 960, 1920, 2880}[i]
	}
}
