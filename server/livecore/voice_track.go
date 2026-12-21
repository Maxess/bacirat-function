package livecore

import (
	"sync"
	"sync/atomic"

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

type voiceItem struct {
	h       rtp.Header
	payload []byte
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
	case v.q <- voiceItem{h: h, payload: p.Payload}:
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
