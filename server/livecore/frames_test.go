package livecore

import (
	"github.com/pion/rtp"
	"testing"
)

type testFrames []uint16

func (f *testFrames) Close() error                 { return nil }
func (f *testFrames) WriteRTP(p *rtp.Packet) error { *f = append(*f, p.SequenceNumber); return nil }
func TestFrameGate(t *testing.T) {
	var got testFrames
	requests := 0
	g := frameGate{request: func() { requests++ }}
	send := func(seq uint16, first, end, key bool) {
		payload := []byte{0, 1, 2, 3}
		if first {
			payload[0] = 16
		}
		if key {
			payload[1] = 0
		}
		if err := g.push(&rtp.Packet{Header: rtp.Header{SequenceNumber: seq, Marker: end}, Payload: payload}, &got); err != nil {
			t.Fatal(err)
		}
	}
	send(65534, true, false, true)
	send(0, false, true, false)
	send(65535, false, false, false)
	send(0, false, true, false)
	send(1, true, false, false)
	send(3, false, true, false)
	send(4, true, true, false)
	send(5, true, true, true)
	if err := g.drain(&got, true); err != nil {
		t.Fatal(err)
	}
	if requests == 0 || len(got) != 4 || got[1] != 65535 || got[3] != 5 {
		t.Fatal(requests, got)
	}
}
