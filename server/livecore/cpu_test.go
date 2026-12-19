package livecore

import (
	"bytes"
	"encoding/json"
	"github.com/pion/rtp"
	"testing"
)

func TestRecordingPacketOwnership(t *testing.T) {
	p := &rtp.Packet{Header: rtp.Header{Timestamp: 17, Marker: true, SequenceNumber: 301}, Payload: make([]byte, 500, 1500)}
	q := recordPacket(p)
	q.Timestamp++
	if !q.Marker || q.SequenceNumber != 301 || p.Timestamp != 17 || &p.Payload[0] != &q.Payload[0] || cap(q.Payload) != len(p.Payload) {
		t.Fatal("recorder header isolation or payload sharing")
	}
}

var packetSink *rtp.Packet

func BenchmarkCapturePacket(b *testing.B) {
	p := &rtp.Packet{Header: rtp.Header{Timestamp: 17, Marker: true}, Payload: make([]byte, 1100)}
	for _, tc := range []struct {
		name string
		copy func(*rtp.Packet) *rtp.Packet
	}{{"clone", (*rtp.Packet).Clone}, {"shared", recordPacket}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				packetSink = tc.copy(p)
			}
		})
	}
}
func TestSharedEvent(t *testing.T) {
	r := host(t)
	a, _ := join(t, r, "teacher", "T", true)
	b, _ := join(t, r, "student", "S", false)
	if err := a.Post("سلام <&>"); err != nil {
		t.Fatal(err)
	}
	next := func(s *Session) Event {
		for e := range s.Events() {
			if e.Kind == Posted {
				return e
			}
		}
		t.Fatal("missing post")
		return Event{}
	}
	x, y := next(a), next(b)
	want, _ := json.Marshal(struct{ Event Event }{x})
	if !bytes.Equal(x.wire, want) || len(y.wire) == 0 || &x.wire[0] != &y.wire[0] {
		t.Fatal("wire mismatch")
	}
}
