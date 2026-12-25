package livecore

import (
	"testing"

	"github.com/pion/rtp"
)

// This is the common no-recording path: every incoming RTP packet reaches
// trackRecorder.write, although recording is disabled for most live rooms.
func BenchmarkTrackRecorderWriteInactive(b *testing.B) {
	var recorder trackRecorder
	packet := &rtp.Packet{Payload: []byte{0xF8, 0xFF, 0xFE}}
	b.ReportAllocs()
	for b.Loop() {
		recorder.write(packet)
	}
}

func TestTrackRecorderFastGate(t *testing.T) {
	var recorder trackRecorder
	packet := &rtp.Packet{Header: rtp.Header{SequenceNumber: 7}, Payload: []byte{1, 2, 3}}

	// Inactive recording must leave the packet untouched and enqueue nothing.
	recorder.write(packet)
	if recorder.queue != nil {
		t.Fatal("inactive recorder unexpectedly has a queue")
	}

	q := make(chan arrival, 1)
	recorder.mu.Lock()
	recorder.queue = q
	recorder.active.Store(recorderActive)
	recorder.mu.Unlock()

	recorder.write(packet)
	select {
	case got := <-q:
		if got.p == packet || got.p.SequenceNumber != packet.SequenceNumber || len(got.p.Payload) != len(packet.Payload) {
			t.Fatal("active recorder did not queue an independent RTP packet header")
		}
	default:
		t.Fatal("active recorder did not enqueue the packet")
	}

	recorder.mu.Lock()
	recorder.active.Store(recorderTransition)
	recorder.queue = nil
	recorder.active.Store(recorderInactive)
	recorder.mu.Unlock()
	recorder.write(packet)
}