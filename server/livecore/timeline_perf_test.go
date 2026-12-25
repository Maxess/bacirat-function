package livecore

import (
	"testing"

	"github.com/pion/rtp"
)

// Common no-recording path: each incoming RTP packet reaches write(), even
// though most live rooms are not recording.
func BenchmarkTrackRecorderWriteInactive(b *testing.B) {
	var recorder trackRecorder
	packet := &rtp.Packet{Payload: []byte{0xF8, 0xFF, 0xFE}}
	b.ReportAllocs()
	for b.Loop() {
		recorder.write(packet)
	}
}
