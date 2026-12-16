package livecore

import (
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"slices"
	"testing"
	"time"
)

func TestStableAudioHandover(t *testing.T) {
	st := &state{people: map[string]*Session{}}
	a, b := &Session{}, &Session{}
	x, y, z := &link{source: Mic}, &link{source: Mic}, &link{source: Mic}
	st.attachMic(a, x)
	st.attachMic(b, y)
	third := &link{source: Mic}
	st.attachMic(&Session{}, third)
	st.attachMic(a, z)
	if x.slot != 1 || y.slot != 2 || third.slot != 3 || z.slot != 0 {
		t.Fatal("three slots plus legacy overflow expected")
	}
	lane := x.publish
	tr, _ := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus}, "voice", "lab")
	self, other := &link{track: tr, peer: a}, &link{track: tr, peer: b}
	lane.listeners.Store(&[]*link{self, other})
	now := time.Now()
	p := &rtp.Packet{Header: rtp.Header{Timestamp: 50000, SequenceNumber: 65535}}
	lane.forward(x, p, now)
	if self.voiceSeq != 0 || other.voiceSeq != 1 {
		t.Fatal("self audio")
	}
	x.stopped.Store(true)
	lane.owner.Store(nil)
	st.attachMic(b, z)
	lane.listeners.Store(&[]*link{self, other})
	lane.forward(x, p, now.Add(time.Second))
	p.Timestamp = 20
	lane.forward(z, p, now.Add(20*time.Millisecond))
	if lane.stamp != 50960 || self.voiceSeq != 1 || other.voiceSeq != 1 || p.Timestamp != 20 {
		t.Fatal("stale owner or clock discontinuity", lane.stamp)
	}
}
func TestReorderDeadline(t *testing.T) {
	var got []uint16
	r := reorder{wait: 55 * time.Millisecond, limit: 6, emit: func(p *rtp.Packet) { got = append(got, p.SequenceNumber) }}
	now := time.Now()
	send := func(seq uint16) { r.push(arrival{&rtp.Packet{Header: rtp.Header{SequenceNumber: seq}}, now}, now) }
	for _, s := range []uint16{65534, 0, 0, 65535, 2, 3} {
		send(s)
	}
	if r.drain(now.Add(50*time.Millisecond), false) != 5*time.Millisecond {
		t.Fatal("sliding deadline")
	}
	r.drain(now.Add(55*time.Millisecond), false)
	send(1)
	if !slices.Equal(got, []uint16{65534, 65535, 0, 2, 3}) {
		t.Fatal(got)
	}
}
