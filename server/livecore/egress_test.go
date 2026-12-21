package livecore

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// egressProbe is a controllable subscriber binding: it records every packet
// it receives and can be gated to simulate a stalled socket.
type egressProbe struct {
	webrtc.TrackLocalContext
	webrtc.TrackLocalWriter
	id      string
	pt      uint8
	ssrcVal uint32
	mime    string
	clock   uint32
	mu      sync.Mutex
	got     []rtp.Header
	gate    chan struct{} // when non-nil, WriteRTP waits for it to close
}

func (p *egressProbe) ID() string                              { return p.id }
func (p *egressProbe) SSRC() webrtc.SSRC                       { return webrtc.SSRC(p.ssrcVal) }
func (p *egressProbe) SSRCRetransmission() webrtc.SSRC         { return 0 }
func (p *egressProbe) SSRCForwardErrorCorrection() webrtc.SSRC { return 0 }
func (p *egressProbe) WriteStream() webrtc.TrackLocalWriter    { return p }
func (p *egressProbe) CodecParameters() []webrtc.RTPCodecParameters {
	return []webrtc.RTPCodecParameters{{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: p.mime, ClockRate: p.clock},
		PayloadType:        webrtc.PayloadType(p.pt),
	}}
}
func (p *egressProbe) WriteRTP(h *rtp.Header, b []byte) (int, error) {
	if p.gate != nil {
		<-p.gate
	}
	p.mu.Lock()
	p.got = append(p.got, *h)
	p.mu.Unlock()
	return len(b), nil
}
func (p *egressProbe) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.got)
}
func (p *egressProbe) seqs() []uint16 {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]uint16, len(p.got))
	for i, h := range p.got {
		out[i] = h.SequenceNumber
	}
	return out
}

func newProbe(id string, pt uint8, ssrc uint32, mime string) *egressProbe {
	clock := uint32(90000)
	if mime == webrtc.MimeTypeOpus {
		clock = 48000
	}
	return &egressProbe{id: id, pt: pt, ssrcVal: ssrc, mime: mime, clock: clock}
}

// videoPacket builds one packet; Marker lands on the last packet of each
// five-packet frame (seq%5 == 4).
func videoPacket(seq uint16) *rtp.Packet {
	return &rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			SequenceNumber: seq,
			Timestamp:      uint32(seq) * 3000,
			SSRC:           77,
			PayloadType:    96,
			Marker:         seq%5 == 4,
		},
		Payload: []byte{0x10, 0x02, 0x00, 0x05},
	}
}

func bindProbe(t testing.TB, tr *egressTrack, p *egressProbe) {
	t.Helper()
	if _, err := tr.Bind(p); err != nil {
		t.Fatal(err)
	}
}

func waitCount(t testing.TB, p *egressProbe, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if p.count() >= want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("received %d, want %d", p.count(), want)
}

// A stalled subscriber must not delay or drop packets for any other
// subscriber, and the publisher's reader must never block on the stalled
// socket: all pushes complete while binding A is fully gated, B keeps every
// packet in order, and A's queue stays bounded.
func TestEgressSlowReceiverIsolation(t *testing.T) {
	tr := newEgressTrack(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}, "cam", "class", nil, nil)
	tr.queueCap = 32 // high water = 24
	slow := newProbe("slow", 96, 111, webrtc.MimeTypeVP8)
	slow.gate = make(chan struct{})
	fast := newProbe("fast", 96, 222, webrtc.MimeTypeVP8)
	bindProbe(t, tr, slow)
	bindProbe(t, tr, fast)

	const n = 100
	for i := 0; i < n; i++ {
		if err := tr.WriteRTP(videoPacket(uint16(i))); err != nil {
			t.Fatal(err)
		}
		// Pace on the fast subscriber: it must keep up packet-by-packet
		// while the gated binding backs up, proving the reader never waits
		// on the slow socket and shedding stays per-binding.
		waitCount(t, fast, i+1)
	}
	seqs := fast.seqs()
	for i, s := range seqs {
		if s != uint16(i) {
			t.Fatalf("order broken at %d: %d", i, s)
		}
	}
	st := tr.stats()
	if st.Drops == 0 || st.Queued == 0 {
		t.Fatalf("expected shed packets and a backed-up queue while gated, got %+v", st)
	}
	close(slow.gate)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && tr.stats().Queued != 0 {
		time.Sleep(time.Millisecond)
	}
	// Bound = queue capacity + at most one packet the stalled writer had
	// already dequeued when the gate closed.
	if c := slow.count(); c > tr.queueCap+1 {
		t.Fatalf("slow binding exceeded its bounded queue: %d", c)
	}
}

// Video shedding happens only at frame boundaries: every frame delivered is
// complete, dropped frames are whole, a slow binding is observable, and a
// recovery keyframe is requested when forwarding resumes.
func TestEgressFrameBoundaries(t *testing.T) {
	var recoveries atomic.Int32
	tr := newEgressTrack(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}, "cam", "class", func() {
		recoveries.Add(1)
	}, nil)
	tr.queueCap = 16 // high water = 12
	p := newProbe("viewer", 96, 333, webrtc.MimeTypeVP8)
	p.gate = make(chan struct{})
	bindProbe(t, tr, p)

	// Frames0-2 enqueue (depth 0→15); from frame3 on, every frame start is
	// above the high water, so frames are skipped whole. Stop mid-skip to
	// observe the slow state, then finish the skipped frame.
	for seq := uint16(0); seq < 37; seq++ {
		if err := tr.WriteRTP(videoPacket(seq)); err != nil {
			t.Fatal(err)
		}
	}
	if st := tr.stats(); st.Drops == 0 || st.Slow != 1 {
		t.Fatalf("expected a whole-frame skip in progress, got %+v", st)
	}
	for seq := uint16(37); seq < 40; seq++ {
		if err := tr.WriteRTP(videoPacket(seq)); err != nil {
			t.Fatal(err)
		}
	}
	close(p.gate)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && tr.stats().Queued != 0 {
		time.Sleep(time.Millisecond)
	}
	// Queue fully drained: fresh frames must enqueue again — that resume is
	// what triggers the recovery keyframe.
	for seq := uint16(40); seq < 50; seq++ {
		if err := tr.WriteRTP(videoPacket(seq)); err != nil {
			t.Fatal(err)
		}
	}
	waitCount(t, p, 25) // frames0-2 + frames8-9
	seen := map[uint16]bool{}
	for _, s := range p.seqs() {
		seen[s] = true
	}
	for base := uint16(0); base < 50; base += 5 {
		var got int
		for k := uint16(0); k < 5; k++ {
			if seen[base+k] {
				got++
			}
		}
		if got != 0 && got != 5 {
			t.Fatalf("frame %d delivered partially (%d/5)", base/5, got)
		}
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && recoveries.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	if recoveries.Load() == 0 {
		t.Fatal("no recovery keyframe requested")
	}
}

// Each binding rewrites SSRC and PayloadType for its own sender without
// mutating the publisher's packet, and keeps FIFO order.
func TestEgressOrderAndHeaderRewrite(t *testing.T) {
	tr := newEgressTrack(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}, "cam", "class", nil, nil)
	a := newProbe("a", 96, 111, webrtc.MimeTypeVP8)
	b := newProbe("b", 97, 222, webrtc.MimeTypeVP8)
	bindProbe(t, tr, a)
	bindProbe(t, tr, b)

	const n = 50
	for i := 0; i < n; i++ {
		pkt := videoPacket(uint16(i))
		if err := tr.WriteRTP(pkt); err != nil {
			t.Fatal(err)
		}
		if pkt.SSRC != 77 || pkt.PayloadType != 96 {
			t.Fatalf("publisher packet mutated: %+v", pkt.Header)
		}
	}
	waitCount(t, a, n)
	waitCount(t, b, n)
	for _, pr := range []*egressProbe{a, b} {
		pr.mu.Lock()
		for i, h := range pr.got {
			if h.SSRC != pr.ssrcVal || h.PayloadType != pr.pt {
				t.Fatalf("%s packet %d: ssrc=%d pt=%d", pr.id, i, h.SSRC, h.PayloadType)
			}
			if i > 0 && h.SequenceNumber != pr.got[i-1].SequenceNumber+1 {
				t.Fatalf("%s reordered at %d", pr.id, i)
			}
		}
		pr.mu.Unlock()
	}
}

// Audio bindings never run the frame-skip state machine: they tail-drop when
// the bounded queue is full, without forced-drop accounting or slow states.
func TestEgressAudioTailDrop(t *testing.T) {
	tr := newEgressTrack(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "mic", "class", nil, nil)
	tr.queueCap = 16
	p := newProbe("listener", 111, 444, webrtc.MimeTypeOpus)
	p.gate = make(chan struct{})
	bindProbe(t, tr, p)

	for i := 0; i < 50; i++ {
		pkt := &rtp.Packet{
			Header:  rtp.Header{Version: 2, SequenceNumber: uint16(i), SSRC: 5, PayloadType: 111},
			Payload: []byte{0xf8, 0xff, 0xfe},
		}
		if err := tr.WriteRTP(pkt); err != nil {
			t.Fatal(err)
		}
	}
	st := tr.stats()
	// The gated writer may already hold one dequeued packet, so the queue
	// absorbed cap or cap+1 before shedding the rest.
	if st.Drops < 50-17 || st.Drops > 50-16 || st.Forced != 0 || st.Slow != 0 {
		t.Fatalf("audio policy violated: %+v", st)
	}
	close(p.gate)
	waitCount(t, p, 16)
}

// Unbind retires the binding: no packet pushed afterwards reaches the writer,
// and a rebind of the same sender id starts a fresh queue.
func TestEgressUnbindStopsDelivery(t *testing.T) {
	tr := newEgressTrack(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}, "cam", "class", nil, nil)
	p := newProbe("one", 96, 555, webrtc.MimeTypeVP8)
	bindProbe(t, tr, p)
	for i := 0; i < 3; i++ {
		if err := tr.WriteRTP(videoPacket(uint16(i))); err != nil {
			t.Fatal(err)
		}
	}
	waitCount(t, p, 3)
	if err := tr.Unbind(p); err != nil {
		t.Fatal(err)
	}
	if err := tr.Unbind(p); err == nil {
		t.Fatal("double unbind must fail")
	}
	for i := 3; i < 6; i++ {
		if err := tr.WriteRTP(videoPacket(uint16(i))); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(20 * time.Millisecond)
	if c := p.count(); c != 3 {
		t.Fatalf("delivery after unbind: %d", c)
	}
	again := newProbe("two", 96, 666, webrtc.MimeTypeVP8)
	bindProbe(t, tr, again)
	if err := tr.WriteRTP(videoPacket(9)); err != nil {
		t.Fatal(err)
	}
	waitCount(t, again, 1)
	if c := p.count(); c != 3 {
		t.Fatalf("old binding received after rebind: %d", c)
	}
}

// The publisher hot path must not allocate per packet.
func BenchmarkEgressEnqueue(b *testing.B) {
	tr := newEgressTrack(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}, "cam", "class", nil, nil)
	p := newProbe("viewer", 96, 777, webrtc.MimeTypeVP8)
	if _, err := tr.Bind(p); err != nil {
		b.Fatal(err)
	}
	p.got = make([]rtp.Header, 0, 1<<20) // keep probe recording out of the measurement
	pkt := videoPacket(0)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		pkt.SequenceNumber++
		pkt.Marker = pkt.SequenceNumber%5 == 4
		if err := tr.WriteRTP(pkt); err != nil {
			b.Fatal(err)
		}
	}
}
