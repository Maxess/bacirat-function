package livecore

import (
	"testing"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

type unsupportedProbe struct{ *voiceProbe }

func (unsupportedProbe) CodecParameters() []webrtc.RTPCodecParameters { return nil }
func TestPublisherSubscriptions(t *testing.T) {
	a, b := &voiceProbe{id: "a"}, &voiceProbe{id: "b"}
	tr := &publisherTrack{TrackLocalStaticRTP: newVoiceTest(t, a)}
	pkt := &rtp.Packet{Payload: []byte{1, 2}}
	if _, err := tr.Bind(unsupportedProbe{a}); err == nil || tr.bindings.Load() != 0 {
		t.Fatal("failed negotiation changed count")
	}
	for _, c := range []*voiceProbe{a, b} {
		if _, err := tr.Bind(c); err != nil {
			t.Fatal(err)
		}
	}
	tr.WriteRTP(pkt)
	if tr.Unbind(a) != nil || tr.Unbind(a) == nil || tr.bindings.Load() != 1 {
		t.Fatal("double unbind")
	}
	tr.WriteRTP(pkt)
	if tr.Unbind(b) != nil || tr.bindings.Load() != 0 {
		t.Fatal("last unbind")
	}
	tr.WriteRTP(pkt)
	if _, err := tr.Bind(a); err != nil {
		t.Fatal(err)
	}
	tr.WriteRTP(pkt)
	if a.count != 2 || b.count != 2 {
		t.Fatal(a.count, b.count)
	}
}
func BenchmarkIdlePublisher(b *testing.B) {
	tr := newVoiceTest(b, &voiceProbe{})
	idle := &publisherTrack{TrackLocalStaticRTP: tr}
	pkt := &rtp.Packet{Payload: make([]byte, 100)}
	b.Run("static", func(b *testing.B) {
		for b.Loop() {
			tr.WriteRTP(pkt)
		}
	})
	b.Run("idle", func(b *testing.B) {
		for b.Loop() {
			idle.WriteRTP(pkt)
		}
	})
}
