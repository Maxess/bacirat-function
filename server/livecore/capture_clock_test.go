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
