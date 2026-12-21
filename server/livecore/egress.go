package livecore

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// Per-subscriber bounded egress for shared publisher tracks. The publisher's
// reader goroutine only snapshots the binding list and enqueues; each binding
// drains on its own goroutine, so a stalled subscriber socket can never delay
// another subscriber, the audio lanes, reorder, or capture — one slow
// participant stays isolated to its own queue.
//
// Video drops whole frames only, at frame boundaries (never mid-frame, never
// arbitrary VP8 packets), and asks the publisher for a keyframe when it
// resumes so the subscriber re-syncs on a clean reference. Audio tail-drops.
// Every queue is bounded: there is no unbounded media buffering in the SFU.

const (
	// Queue depths are derived from the quality presets' encoder caps:
	// camera ≤ 350 kbps and screen ≤ 500 kbps ⇒ ≤ ~55 packets/s, so a
	// 160-packet video queue buffers ≈ 2.9 s; Opus runs ~50 pps, so 256
	// audio packets buffer ≈ 5 s.
	egressVideoQueue   = 160
	egressAudioQueue   = 256
	egressHighWaterDiv = 4 // frame-skip entry at 3/4 of capacity
	// Recovery keyframes are rate-limited per binding so a chronically slow
	// receiver cannot turn into sustained keyframe pressure on the publisher.
	egressPLICooldownMs = 2000
)

type egressItem struct {
	h       rtp.Header
	payload []byte
}

type egressBinding struct {
	id        string
	ssrc      uint32
	pt        uint8
	writer    webrtc.TrackLocalWriter
	q         chan egressItem
	done      chan struct{}
	audio     bool
	onRecover func()
	highWater int
	// Phase-4 adaptive class gate: class is fixed at subscribe time (which
	// subscriber × which source), gates points at the gateway's mask and is
	// consulted only on the video path — one atomic load per packet. Audio
	// bindings keep class 0 and are never gated.
	class    uint8
	gates    *atomic.Uint32
	skipping atomic.Bool   // observability for the health snapshot
	enq      atomic.Uint64 // packets handed to this subscriber's queue
	drops    atomic.Uint64 // packets skipped by policy (frames) or tail-drop
	forced   atomic.Uint64 // mid-frame queue-full drops (video)
	muted    atomic.Uint64 // packets suppressed by the adaptive class gate

	// Frame-skip state, owned by the publisher reader goroutine: packets
	// reach WriteRTP in order through the per-publisher reorder window, so
	// a plain bool is enough. lastPLI is unix milliseconds.
	afterMarker bool
	pending     bool // currently skipping a frame episode
	mutedSkip   bool // currently suppressed by the adaptive gate
	needPLI     bool
	lastPLI     int64
}

// push decides, in reader order, whether this packet enters the queue.
func (b *egressBinding) push(p *rtp.Packet, now time.Time) {
	if b.audio {
		b.enqueue(p)
		return
	}
	// Adaptive class gate (Phase 4): suppression takes effect only at a
	// frame boundary and releases on the next Marker, so the subscriber
	// never sees a torn frame; the release requests a keyframe so video
	// resumes on a clean reference. Audio and unclassed bindings bypass
	// this entirely.
	if b.class != 0 && b.gates != nil && b.gates.Load()&(1<<b.class) != 0 && b.afterMarker {
		b.mutedSkip = true
	}
	if b.mutedSkip {
		b.muted.Add(1)
		b.afterMarker = p.Marker
		if p.Marker {
			b.mutedSkip = false
			b.needPLI = true
		}
		return
	}
	frameStart := b.afterMarker
	if b.pending {
		// A skipped frame ends at its Marker; the next frame re-evaluates
		// against the queue depth.
		b.drops.Add(1)
		if p.Marker {
			b.pending = false
			b.skipping.Store(false)
		}
		b.afterMarker = p.Marker
		return
	}
	if frameStart && len(b.q) >= b.highWater {
		// Enter skip mode only at a frame boundary so the subscriber never
		// receives a torn frame.
		b.pending = true
		b.needPLI = true
		b.skipping.Store(true)
		b.drops.Add(1)
		if p.Marker { // single-packet frame skipped entirely
			b.pending = false
			b.skipping.Store(false)
		}
		b.afterMarker = p.Marker
		return
	}
	if !b.enqueue(p) {
		// Queue is full mid-frame: drop the rest of this frame and ask for
		// a keyframe on recovery — the partial frame is already lost.
		// enqueue already counted the drop.
		b.forced.Add(1)
		b.pending = true
		b.needPLI = true
		b.skipping.Store(true)
		if p.Marker {
			b.pending = false
			b.skipping.Store(false)
		}
		b.afterMarker = p.Marker
		return
	}
	if b.needPLI && b.onRecover != nil {
		ms := now.UnixMilli()
		if ms-b.lastPLI >= egressPLICooldownMs {
			b.lastPLI = ms
			b.needPLI = false
			go b.onRecover()
		}
	}
	b.afterMarker = p.Marker
}

// enqueue copies the header (SSRC/PT rewritten per binding) into the bounded
// queue without ever blocking the reader. ReadRTP allocates a fresh payload
// per packet, so retaining the slice is safe — the same invariant the NACK
// responder relies on.
func (b *egressBinding) enqueue(p *rtp.Packet) bool {
	h := p.Header
	h.SSRC = b.ssrc
	h.PayloadType = b.pt
	// writeStream sees header and payload separately; carry padding there.
	if p.PaddingSize != 0 && h.PaddingSize == 0 {
		h.PaddingSize = p.PaddingSize
	}
	select {
	case b.q <- egressItem{h: h, payload: p.Payload}:
		b.enq.Add(1)
		return true
	default:
		b.drops.Add(1)
		return false
	}
}

// run drains one binding. Writes happen outside any lock so a stalled socket
// never blocks Bind/Unbind or the enqueue path.
func (b *egressBinding) run() {
	for {
		select {
		case <-b.done:
			return
		case it := <-b.q:
			_, _ = b.writer.WriteRTP(&it.h, it.payload)
		}
	}
}

// egressTrack is the publisher-side source track. It satisfies the same
// interface as TrackLocalStaticRTP (ID/StreamID/RID/Kind/Bind/Unbind plus
// single-argument WriteRTP) so the SDP, negotiation and ReplaceTrack flows
// stay byte-identical; only the fanout underneath becomes asynchronous and
// bounded.
type egressTrack struct {
	id, streamID string
	codec        webrtc.RTPCodecCapability
	onRecover    func()
	audio        bool
	queueCap     int            // test seam; 0 ⇒ preset defaults
	gates        *atomic.Uint32 // gateway class mask; nil ⇒ never gated

	mu   sync.Mutex
	list atomic.Pointer[[]*egressBinding]
	live map[string]*egressBinding // by binding (sender) id, mu-guarded
}

func newEgressTrack(codec webrtc.RTPCodecCapability, id, streamID string, onRecover func(), gates *atomic.Uint32) *egressTrack {
	return &egressTrack{
		id:        id,
		streamID:  streamID,
		codec:     codec,
		onRecover: onRecover,
		gates:     gates,
		audio:     strings.HasPrefix(strings.ToLower(codec.MimeType), "audio/"),
	}
}

// classTrack wraps a shared publisher egressTrack with the SUBSCRIBER's
// video class (computed at AddTrack). The SDP-facing interface stays
// byte-identical; only Bind carries the extra class to the new binding.
type classTrack struct {
	*egressTrack
	class uint8
}

func (c *classTrack) Bind(ctx webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	return c.egressTrack.bindClass(ctx, c.class)
}

// classedTrack attaches a class to video egress tracks only; audio lanes
// (voiceTrack) and unknown tracks pass through untouched — classroom audio
// can never enter the gate path.
func classedTrack(t interface {
	webrtc.TrackLocal
	WriteRTP(*rtp.Packet) error
}, class uint8) interface {
	webrtc.TrackLocal
	WriteRTP(*rtp.Packet) error
} {
	if class == 0 {
		return t
	}
	if et, ok := t.(*egressTrack); ok && !et.audio {
		return &classTrack{egressTrack: et, class: class}
	}
	return t
}

// matchCodec mirrors Pion's fuzzy search for our controlled SDPs: exact
// MIME+fmtp first, then MIME alone (the downstream API registers exactly one
// codec per kind).
func matchCodec(want webrtc.RTPCodecCapability, have []webrtc.RTPCodecParameters) (webrtc.RTPCodecParameters, bool) {
	var mimeOnly webrtc.RTPCodecParameters
	foundMime := false
	for _, c := range have {
		if !strings.EqualFold(c.RTPCodecCapability.MimeType, want.MimeType) {
			continue
		}
		if c.RTPCodecCapability.SDPFmtpLine == want.SDPFmtpLine {
			return c, true
		}
		if !foundMime {
			mimeOnly, foundMime = c, true
		}
	}
	return mimeOnly, foundMime
}

func (t *egressTrack) Bind(ctx webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	return t.bindClass(ctx, 0)
}

func (t *egressTrack) bindClass(ctx webrtc.TrackLocalContext, class uint8) (webrtc.RTPCodecParameters, error) {
	codec, ok := matchCodec(t.codec, ctx.CodecParameters())
	if !ok {
		return webrtc.RTPCodecParameters{}, webrtc.ErrUnsupportedCodec
	}
	cap := t.queueCap
	if cap <= 0 {
		cap = egressVideoQueue
		if t.audio {
			cap = egressAudioQueue
		}
	}
	b := &egressBinding{
		id:        ctx.ID(),
		ssrc:      uint32(ctx.SSRC()),
		pt:        uint8(codec.PayloadType),
		writer:    ctx.WriteStream(),
		q:         make(chan egressItem, cap),
		done:      make(chan struct{}),
		audio:     t.audio,
		onRecover: t.onRecover,
		highWater: cap - cap/egressHighWaterDiv,
		class:     class,
		gates:     t.gates,
	}
	t.mu.Lock()
	if t.live == nil {
		t.live = map[string]*egressBinding{}
	}
	if old := t.live[b.id]; old != nil {
		// ReplaceTrack can re-bind the same sender; retire the old queue.
		close(old.done)
		t.removeLocked(old)
	}
	t.live[b.id] = b
	next := append(append([]*egressBinding(nil), t.snapshotLocked()...), b)
	t.list.Store(&next)
	t.mu.Unlock()
	go b.run()
	return codec, nil
}

func (t *egressTrack) Unbind(ctx webrtc.TrackLocalContext) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.live[ctx.ID()]
	if b == nil {
		return webrtc.ErrUnbindFailed
	}
	close(b.done)
	delete(t.live, b.id)
	t.removeLocked(b)
	return nil
}

func (t *egressTrack) removeLocked(b *egressBinding) {
	old := t.snapshotLocked()
	next := make([]*egressBinding, 0, len(old))
	for _, x := range old {
		if x != b {
			next = append(next, x)
		}
	}
	t.list.Store(&next)
}

func (t *egressTrack) snapshotLocked() []*egressBinding {
	if p := t.list.Load(); p != nil {
		return *p
	}
	return nil
}

// WriteRTP is the publisher reader's hot path: one snapshot, one time.Now,
// per-binding header copies into bounded queues. Never blocks, never allocates
// per packet (verified by BenchmarkEgressEnqueue).
func (t *egressTrack) WriteRTP(p *rtp.Packet) error {
	lst := t.list.Load()
	if lst == nil || len(*lst) == 0 {
		return nil
	}
	now := time.Now()
	for _, b := range *lst {
		b.push(p, now)
	}
	return nil
}

func (t *egressTrack) ID() string                       { return t.id }
func (t *egressTrack) StreamID() string                 { return t.streamID }
func (t *egressTrack) RID() string                      { return "" }
func (t *egressTrack) Codec() webrtc.RTPCodecCapability { return t.codec }
func (t *egressTrack) Kind() webrtc.RTPCodecType {
	switch {
	case strings.HasPrefix(strings.ToLower(t.codec.MimeType), "audio/"):
		return webrtc.RTPCodecTypeAudio
	case strings.HasPrefix(strings.ToLower(t.codec.MimeType), "video/"):
		return webrtc.RTPCodecTypeVideo
	}
	return webrtc.RTPCodecType(0)
}

// stats feeds the health snapshot: totals plus per-publisher detail rows.
type egressStats struct {
	Bindings int
	Queued   int
	Drops    uint64
	Forced   uint64
	Slow     int
	Muted    uint64 // packets suppressed by the adaptive class gate
}

func (t *egressTrack) stats() egressStats {
	t.mu.Lock()
	bindings := append([]*egressBinding(nil), t.snapshotLocked()...)
	t.mu.Unlock()
	var s egressStats
	for _, b := range bindings {
		s.Bindings++
		s.Queued += len(b.q)
		s.Drops += b.drops.Load()
		s.Forced += b.forced.Load()
		s.Muted += b.muted.Load()
		if b.skipping.Load() {
			s.Slow++
		}
	}
	return s
}
