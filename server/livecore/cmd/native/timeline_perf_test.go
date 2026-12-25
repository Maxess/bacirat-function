package main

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
