package livecore

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// A lane owns one dedicated track per listener, never a shared publisher
// track. Keep Pion codec negotiation and its interceptor/SRTP writer, but
// move the socket write behind a bounded queue: a stalled listener must not
// hold the lane clock and delay audio for the lane's other listeners.
// Ordering within one listener's stream is preserved (single drain goroutine,
// FIFO); overflow tail-drops and is counted — audio never reorders, never
// buffers without bound.
const voiceQueueCap = 256 // ≈ 5 s at Opus cadence (~50 pps)

// voiceMaxAge bounds staleness: an item older than this at drain time is
// dropped (counted as stale) instead of being written seconds late. A stalled
// socket otherwise turns into growing latency for the whole listener stream;
// a seq gap the receiver covers with Opus PLC is the smaller evil. Phase-1
// open item — policy, histogram and test live here.
const voiceMaxAge = 400 * time.Millisecond

// voiceAgeBucketsMs are the drain-side age histogram edges (ms): 8 buckets
// from ≤50 ms to >3200 ms — P50/P95/P99 fall out of these counts. A slice on
// purpose: ranging an array value would copy it on every drained packet.
var voiceAgeBucketsMs = []int64{50, 100, 200, 400, 800, 1600, 3200}

type voiceItem struct {
	h       rtp.Header
	payload []byte
	at      time.Time // enqueue time — drain measures queue age against it
}

type voiceTrack struct {
	*webrtc.TrackLocalStaticRTP
	mu     sync.Mutex
	writer webrtc.TrackLocalWriter
	ssrc   uint32
	pt     uint8
	q      chan voiceItem
	done   chan struct{}
	drops  atomic.Uint64
	stale  atomic.Int64 // dropped at drain for exceeding voiceMaxAge
	ageMax atomic.Int64 // µs
	// ageHist[i] counts drained items in bucket i (see voiceAgeBucketsMs).
	ageHist [8]atomic.Uint64
}

func (v *voiceTrack) noteAge(d time.Duration) {
	us := d.Microseconds()
	v.ageMax.Store(max(v.ageMax.Load(), us))
	ms := d.Milliseconds()
	for i, b := range voiceAgeBucketsMs {
		if ms <= b {
			v.ageHist[i].Add(1)
			return
		}
	}
	v.ageHist[7].Add(1)
}

func (v *voiceTrack) Bind(c webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.writer != nil {
		return webrtc.RTPCodecParameters{}, ErrDenied
	}
	codec, err := v.TrackLocalStaticRTP.Bind(c)
	if err == nil {
		v.writer = c.WriteStream()
		v.ssrc = uint32(c.SSRC())
		v.pt = uint8(codec.PayloadType)
		if v.q == nil {
			v.q = make(chan voiceItem, voiceQueueCap)
		}
		if v.done == nil {
			v.done = make(chan struct{})
			go v.run(v.done)
		}
	}
	return codec, err
}
func (v *voiceTrack) Unbind(c webrtc.TrackLocalContext) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.TrackLocalStaticRTP.Unbind(c); err != nil {
		return err
	}
	v.writer = nil
	if v.done != nil {
		close(v.done)
		v.done = nil
	}
	return nil
}

// WriteRTP rewrites the header for this binding and enqueues without ever
// blocking the lane. The drain goroutine performs the actual socket write
// outside the lock, so Bind/Unbind and the lane forward stay responsive.
func (v *voiceTrack) WriteRTP(p *rtp.Packet) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.writer == nil {
		return nil
	}
	h := p.Header
	h.SSRC = v.ssrc
	h.PayloadType = v.pt
	if h.PaddingSize == 0 {
		h.PaddingSize = p.PaddingSize
	}
	select {
	case v.q <- voiceItem{h: h, payload: p.Payload, at: time.Now()}:
		return nil
	default:
		v.drops.Add(1)
		return nil
	}
}

func (v *voiceTrack) run(done chan struct{}) {
	for {
		select {
		case <-done:
			return
		case it := <-v.q:
			age := time.Since(it.at)
			v.noteAge(age)
			if age > voiceMaxAge {
				v.stale.Add(1) // bounded staleness: skip, never deliver late
				continue
			}
			v.mu.Lock()
			w := v.writer
			v.mu.Unlock()
			if w == nil {
				continue // unbound: never write after Unbind returns
			}
			_, _ = w.WriteRTP(&it.h, it.payload)
		}
	}
}
