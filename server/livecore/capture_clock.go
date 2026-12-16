package livecore

import (
	"time"

	"github.com/pion/rtp"
)

// Archive only. Stamp complete frames on the same monotonic server timeline
// as audio, before disk I/O. Never rewrite timestamps on the live tracks.
type captureClock struct {
	sink
	start, at time.Time
	audio     bool
	samples   int64
	last      uint32
	inFrame   bool
}

func (c *captureClock) WriteRTP(p *rtp.Packet) error {
	if len(p.Payload) == 0 {
		return nil
	}
	first := c.start.IsZero()
	if first {
		c.start = c.at
	}
	elapsed := c.at.Sub(c.start)
	if !c.audio {
		if !c.inFrame {
			stamp := uint32(elapsed.Microseconds() * 90 / 1000)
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
	// Use the sender clock for small jitter, server time for stalls/drift.
	if first {
		c.last = p.Timestamp
	}
	target := elapsed.Microseconds() * 48 / 1000
	relative := int64(p.Timestamp - c.last)
	if d := relative - target; d > -4800 && d < 4800 {
		target = relative
	}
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
