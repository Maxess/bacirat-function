package livecore

import (
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"time"
)

// Keep a short gap window per publisher, never per subscriber. In-order RTP
// leaves immediately. The oldest waiting packet sets a non-sliding deadline.
type arrival struct {
	p  *rtp.Packet
	at time.Time
}
type reorder struct {
	next    uint16
	started bool
	pending map[uint16]arrival
	wait    time.Duration
	limit   int
	emit    func(*rtp.Packet)
}

func (r *reorder) push(x arrival, now time.Time) time.Duration {
	seq := x.p.SequenceNumber
	if !r.started {
		r.started = true
		r.next = seq
	}
	if int16(seq-r.next) >= 0 {
		if seq == r.next {
			r.emit(x.p)
			r.next++
		} else {
			if r.pending == nil {
				r.pending = make(map[uint16]arrival)
			}
			if _, ok := r.pending[seq]; !ok {
				r.pending[seq] = x
			}
		}
	}
	return r.drain(now, false)
}
func (r *reorder) drain(now time.Time, flush bool) time.Duration {
	for len(r.pending) > 0 {
		if x, ok := r.pending[r.next]; ok {
			delete(r.pending, r.next)
			r.emit(x.p)
			r.next++
			continue
		}
		oldest := now
		gap := uint16(65535)
		for n, x := range r.pending {
			if x.at.Before(oldest) {
				oldest = x.at
			}
			gap = min(gap, n-r.next)
		}
		left := r.wait - now.Sub(oldest)
		if !flush && left > 0 && len(r.pending) < r.limit {
			return left
		}
		r.next += gap
	}
	return 0
}

// Decouple draining Pion from fanout. No per-packet goroutines or unbounded
// backlog; a slow listener must not stop the shared ICE ingress reader.
func (l *link) receive(t *webrtc.TrackRemote, q chan arrival) {
	size := 128
	if l.source == Screen || l.source == ScreenLow {
		size = 384
	}
	if l.audio() {
		size = 16
	}
	incoming := make(chan arrival, size)
	go func() {
		defer close(incoming)
		for {
			p, _, err := t.ReadRTP()
			if err != nil || l.stopped.Load() {
				return
			}
			select {
			case incoming <- arrival{p, time.Now()}:
			default:
				l.inDrops.Add(1)
				if !l.audio() {
					l.keyframe()
				}
			}
		}
	}()
	r := reorder{limit: 64, wait: 70 * time.Millisecond, emit: func(pkt *rtp.Packet) {
		if l.stopped.Load() {
			return
		}
		if q != nil {
			select {
			case q <- arrival{recordPacket(pkt), time.Now()}:
			default:
			}
		}
		l.recorder.write(pkt)
		pkt.Extension = false
		pkt.ExtensionProfile = 0
		pkt.Extensions = nil
		if l.source != ArchiveBoard {
			_ = l.track.WriteRTP(pkt)
		}
		if l.publish != nil && len(pkt.Payload) > 0 {
			l.publish.forward(l, pkt, time.Now())
		}
	}}
	if l.audio() {
		r.limit = 6
		r.wait = 55 * time.Millisecond
	}
	var timer *time.Timer
	var alarm <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		var delay time.Duration
		select {
		case x, ok := <-incoming:
			if !ok {
				r.drain(time.Now(), true)
				return
			}
			delay = r.push(x, time.Now())
		case now := <-alarm:
			delay = r.drain(now, false)
		}
		if delay > 0 {
			if timer == nil {
				timer = time.NewTimer(delay)
			} else {
				timer.Reset(delay)
			}
			alarm = timer.C
		} else if alarm != nil {
			timer.Stop()
			alarm = nil
		}
	}
}
