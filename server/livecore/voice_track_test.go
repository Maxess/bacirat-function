package livecore

import (
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"sync"
	"testing"
	"time"
)

type voiceProbe struct {
	webrtc.TrackLocalContext
	webrtc.TrackLocalWriter
	id    string
	mu    sync.Mutex
	count int
	got   rtp.Header
}

func (p *voiceProbe) snapshot() (int, rtp.Header) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.count, p.got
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
	p.mu.Lock()
	p.got = *h
	p.count++
	p.mu.Unlock()
	return len(b), nil
}
func newVoiceTest(t testing.TB, p *voiceProbe) *webrtc.TrackLocalStaticRTP {
	v, err := webrtc.NewTrackLocalStaticRTP(p.CodecParameters()[0].RTPCodecCapability, "mic", "class")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// voiceTrack writes asynchronously through its bounded queue; delivery is
// eventually-consistent, so tests wait for the expected count.
func waitVoice(t testing.TB, p *voiceProbe, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if n, _ := p.snapshot(); n >= want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	n, _ := p.snapshot()
	t.Fatalf("voice count=%d want %d", n, want)
}

func TestVoiceBinding(t *testing.T) {
	p := &voiceProbe{id: "first"}
	v := &voiceTrack{TrackLocalStaticRTP: newVoiceTest(t, p)}
	packet := &rtp.Packet{Header: rtp.Header{Version: 2, SSRC: 5, PayloadType: 97, SequenceNumber: 65535, Marker: true, Padding: true}, PaddingSize: 3}
	v.WriteRTP(packet) // before Bind: discarded, never queued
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
	waitVoice(t, p, 1)
	_, got := p.snapshot()
	if got.SSRC != 123 || got.PayloadType != 111 || got.PaddingSize != 3 || !got.Marker || got.SequenceNumber != 65535 || packet.SSRC != 5 || packet.PayloadType != 97 {
		t.Fatal(got)
	}
	if err := v.Unbind(p); err != nil {
		t.Fatal(err)
	}
	v.WriteRTP(packet) // unbound: must never reach any writer
	if _, err := v.Bind(other); err != nil {
		t.Fatal(err)
	}
	v.WriteRTP(packet)
	waitVoice(t, other, 1)
	time.Sleep(30 * time.Millisecond)
	pc, _ := p.snapshot()
	oc, _ := other.snapshot()
	if pc != 1 || oc != 1 {
		t.Fatal(pc, oc)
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

// Phase-1 open item: bounded staleness. An item older than voiceMaxAge at
// drain time is skipped (counted, bucketed) while fresh audio still flows.
func TestVoiceStalePolicy(t *testing.T) {
	p := &voiceProbe{id: "stale"}
	v := &voiceTrack{TrackLocalStaticRTP: newVoiceTest(t, p)}
	if _, err := v.Bind(p); err != nil {
		t.Fatal(err)
	}
	defer v.Unbind(p)
	// Inject directly so the age is controlled: one second-old item first,
	// then a fresh one — FIFO drain must skip the old and write the new.
	v.q <- voiceItem{h: rtp.Header{SequenceNumber: 1}, payload: []byte{1}, at: time.Now().Add(-time.Second)}
	v.q <- voiceItem{h: rtp.Header{SequenceNumber: 2}, payload: []byte{2}, at: time.Now()}
	waitVoice(t, p, 1)
	time.Sleep(50 * time.Millisecond)
	if n, _ := p.snapshot(); n != 1 {
		t.Fatalf("wrote %d packets, stale one must be skipped", n)
	}
	if v.stale.Load() != 1 {
		t.Fatalf("stale = %d, want 1", v.stale.Load())
	}
	// 1000 ms falls in the ≤1600 ms bucket (index 5); the fresh item in ≤50.
	if v.ageHist[5].Load() != 1 || v.ageHist[0].Load() < 1 {
		var hist [8]uint64
		for i := range v.ageHist {
			hist[i] = v.ageHist[i].Load()
		}
		t.Fatalf("histogram = %v", hist)
	}
	if ms := v.ageMax.Load() / 1000; ms < 900 {
		t.Fatalf("ageMax = %dms", ms)
	}
}
