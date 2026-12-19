package livecore

import (
	"github.com/pion/rtp"
	"testing"
	"time"
)

func TestCaptureTimeline(t *testing.T) {
	var frames testFrames
	now := time.Now()
	clock := captureClock{sink: &frames, audio: true, at: now}
	send := func(ts uint32, marker bool) uint32 {
		p := &rtp.Packet{Header: rtp.Header{Timestamp: ts, Marker: marker}, Payload: []byte{0xf8, 0xff, 0xfe}}
		if err := clock.WriteRTP(p); err != nil {
			t.Fatal(err)
		}
		return p.Timestamp
	}
	send(999, true)
	clock.at = now.Add(2 * time.Second)
	send(1959, true)
	if len(frames) != 101 || clock.samples != 96960 {
		t.Fatal(len(frames), clock.samples)
	}
	clock = captureClock{sink: &frames, at: now}
	send(123, true)
	clock.at = now.Add(3 * time.Second)
	if send(7, false) != 270000 || send(7, true) != 270000 {
		t.Fatal("frame clock")
	}
}

func TestCaptureDelayedBurst(t *testing.T) {
	start := time.Now()
	var frames testFrames
	c := captureClock{sink: &frames, audio: true}
	for i := 0; i < 100; i++ {
		ms := 20 * i
		if i >= 20 && i < 35 {
			ms = 700
		}
		c.at = start.Add(time.Duration(ms) * time.Millisecond)
		err := c.WriteRTP(&rtp.Packet{Header: rtp.Header{Timestamp: 0xffffff00 + uint32(i)*960}, Payload: []byte{0xf8, 0xff, 0xfe}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(frames) != 100 || c.samples != 96000 {
		t.Fatalf("false gap: %d samples", c.samples)
	}
}
