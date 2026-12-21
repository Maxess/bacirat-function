package livecore

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtp"
)

// captureQueue is the bounded async input of one recording: packet reads from
// the SFU goroutine hand off here, the writer goroutine (segment) drains.
// Phase 3: age/depth/write-latency metrics and frame-aware shedding.
//
// Shedding rules (never block the SFU, never write torn frames):
//   - audio: tail-drop (the next Opus packet is equally fresh; a seq gap the
//     receiver covers with PLC — silence never stalls behind a full queue);
//   - video: drop WHOLE frames only — once a drop is decided the queue skips
//     every packet until after the next frame's Marker bit, so the IVF writer
//     never receives a partial frame (frameGate already guards reordering;
//     this guards saturation).
//
// Drop counters are cumulative and monotonic; overflowEpoch bumps on every
// drop so the writer can append a manifest event without per-packet locking.
type captureQueue struct {
	ch chan arrival

	mu     sync.Mutex // push/close only; readers use atomics
	closed bool
	// frame state (single Push caller — receive() is serialized)
	afterMarker bool
	skipping    bool

	audio bool

	audioDrops, videoDrops, forcedDrops atomic.Uint64
	overflowEpoch                       atomic.Uint64
	depthMax                            atomic.Int32
	ageMaxUs, writeMaxUs, syncMaxUs     atomic.Int64
	writes                              atomic.Uint64
	reanchors, driftApplies             atomic.Uint64
	maxDriftUs                          atomic.Int64
}

// Queue bounds. Audio gets the deeper pool: silence-fills and bursts must not
// shed first (the Phase-1 lesson). 512 pkts = 10s of Opus at 50pps.
const (
	captureAudioQueue = 512
	captureVideoQueue = 256
)

func newCaptureQueue(audio bool) *captureQueue {
	capq := captureVideoQueue
	if audio {
		capq = captureAudioQueue
	}
	return &captureQueue{ch: make(chan arrival, capq), audio: audio}
}

// Push hands one packet to the queue. Never blocks: on saturation it sheds
// per the rules above. Safe to call from the SFU goroutine; Close may race
// (both take mu — the send is non-blocking so mu is never held long).
func (q *captureQueue) Push(p *rtp.Packet, at time.Time) {
	if q == nil {
		return
	}
	q.push(arrival{p: recordPacket(p), at: at})
}

func (q *captureQueue) push(a arrival) {
	if q == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	if d := int32(len(q.ch)); d > q.depthMax.Load() {
		q.depthMax.Store(d)
	}
	if q.audio {
		select {
		case q.ch <- a:
		default:
			q.audioDrops.Add(1)
			q.overflowEpoch.Add(1)
		}
		return
	}
	// video: whole-frame shedding at frame boundaries.
	if q.skipping {
		q.videoDrops.Add(1)
		q.overflowEpoch.Add(1)
		if a.p.Marker {
			q.skipping = false
		}
		q.afterMarker = a.p.Marker
		return
	}
	// A frame about to start into a near-full queue: shed it whole now.
	if q.afterMarker && len(q.ch) >= cap(q.ch)*3/4 {
		q.skipping = true
		q.videoDrops.Add(1)
		q.overflowEpoch.Add(1)
		if a.p.Marker {
			q.skipping = false
		}
		q.afterMarker = a.p.Marker
		return
	}
	select {
	case q.ch <- a:
	default:
		q.forcedDrops.Add(1)
		q.videoDrops.Add(1)
		q.overflowEpoch.Add(1)
		q.skipping = true
		if a.p.Marker {
			q.skipping = false
		}
	}
	q.afterMarker = a.p.Marker
}

// Close is idempotent (recording(nil) and the OnTrack defer both call it).
// Closing never drains: the writer drains the channel itself until closed.
func (q *captureQueue) Close() {
	if q == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.closed = true
	close(q.ch)
}

func (q *captureQueue) noteWrite(d time.Duration) {
	q.writes.Add(1)
	q.writeMaxUs.Store(max(q.writeMaxUs.Load(), d.Microseconds()))
}
func (q *captureQueue) noteSync(d time.Duration) {
	q.syncMaxUs.Store(max(q.syncMaxUs.Load(), d.Microseconds()))
}

// noteReanchor records a clock discontinuity: the sender timeline jumped by
// more than half a second and the writer re-anchored onto wall time.
func (q *captureQueue) noteReanchor(ticks int64, rate int64) {
	q.reanchors.Add(1)
	q.noteDrift(ticks, rate)
}
func (q *captureQueue) noteDriftApply(ticks int64, rate int64) {
	q.driftApplies.Add(1)
	q.noteDrift(ticks, rate)
}
func (q *captureQueue) noteDrift(ticks int64, rate int64) {
	if rate <= 0 {
		return
	}
	if ticks < 0 {
		ticks = -ticks
	}
	us := ticks * 1_000_000 / rate
	q.maxDriftUs.Store(max(q.maxDriftUs.Load(), us))
}
func (q *captureQueue) noteAge(d time.Time, now time.Time) {
	q.ageMaxUs.Store(max(q.ageMaxUs.Load(), now.Sub(d).Microseconds()))
}
func (q *captureQueue) stats() (depthMax int, ageMaxMs, writeMaxMs int64, audioDrops, videoDrops, forced uint64) {
	return int(q.depthMax.Load()),
		q.ageMaxUs.Load() / 1000,
		q.writeMaxUs.Load() / 1000,
		q.audioDrops.Load(), q.videoDrops.Load(), q.forcedDrops.Load()
}
