package livecore

import (
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"testing"
)

type voiceProbe struct {
	webrtc.TrackLocalContext
	webrtc.TrackLocalWriter
	id    string
	count int
	got   rtp.Header
}

func (p *voiceProbe) ID() string                              { return p.id }
func (p *voiceProbe) SSRC() webrtc.SSRC                       { return 123 }
func (p *voiceProbe) SSRCRetransmission() webrtc.SSRC         { return 0 }
func (p *voiceProbe) SSRCForwardErrorCorrection() webrtc.SSRC { return 0 }
func (p *voiceProbe) WriteStream() webrtc.TrackLocalWriter    { return p }
func (p *voiceProbe) CodecParameters() []webrtc.RTPCodecParameters {
	return []webrtc.RTPCodecParameters{{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, PayloadType: 111}}
}
func (p *voiceProbe) WriteRTP(h *rtp.Header, b []byte) (int, error) {
	p.got = *h
	p.count++
	return len(b), nil
}
func newVoiceTest(t testing.TB, p *voiceProbe) *webrtc.TrackLocalStaticRTP {
	v, err := webrtc.NewTrackLocalStaticRTP(p.CodecParameters()[0].RTPCodecCapability, "mic", "class")
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func TestVoiceBinding(t *testing.T) {
	p := &voiceProbe{id: "first"}
	v := &voiceTrack{TrackLocalStaticRTP: newVoiceTest(t, p)}
	packet := &rtp.Packet{Header: rtp.Header{Version: 2, SSRC: 5, PayloadType: 97, SequenceNumber: 65535, Marker: true, Padding: true}, PaddingSize: 3}
	v.WriteRTP(packet)
	if _, err := v.Bind(p); err != nil {
		t.Fatal(err)
	}
	other := &voiceProbe{id: "other"}
	if _, err := v.Bind(other); err == nil {
		t.Fatal("second binding")
	}
	if v.Unbind(other) == nil {
		t.Fatal("wrong unbind")
	}
	v.WriteRTP(packet)
	if p.got.SSRC != 123 || p.got.PayloadType != 111 || p.got.PaddingSize != 3 || !p.got.Marker || p.got.SequenceNumber != 65535 || packet.SSRC != 5 || packet.PayloadType != 97 {
		t.Fatal(p.got)
	}
	if err := v.Unbind(p); err != nil {
		t.Fatal(err)
	}
	v.WriteRTP(packet)
	if _, err := v.Bind(other); err != nil {
		t.Fatal(err)
	}
	v.WriteRTP(packet)
	if p.count != 1 || other.count != 1 {
		t.Fatal(p.count, other.count)
	}
}
func BenchmarkVoiceFanout(b *testing.B) {
	for _, name := range []string{"static", "single"} {
		b.Run(name, func(b *testing.B) {
			type sender interface {
				webrtc.TrackLocal
				WriteRTP(*rtp.Packet) error
			}
			var listeners [59]sender
			for i := range listeners {
				p := &voiceProbe{id: "a"}
				tr := newVoiceTest(b, p)
				listeners[i] = tr
				if name == "single" {
					listeners[i] = &voiceTrack{TrackLocalStaticRTP: tr}
				}
				if _, err := listeners[i].Bind(p); err != nil {
					b.Fatal(err)
				}
			}
			packet := &rtp.Packet{Payload: make([]byte, 100)}
			b.ReportAllocs()
			for b.Loop() {
				packet.SequenceNumber++
				for _, l := range listeners {
					if err := l.WriteRTP(packet); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
