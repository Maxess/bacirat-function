package livecore

import (
	"github.com/pion/rtp"
	"sync"
	"sync/atomic"
	"time"
)

// Each room owns three reusable Opus slots. The actor is the sole writer of
// owner and listener snapshots. Only publisher readers touch the RTP clock.
// A track per listener lets us suppress self audio without trusting the UI.
const voiceSlots = 3

type audioLane struct {
	// Synchronous writers borrow this packet only while clock is held.
	scratch          rtp.Packet
	owner            atomic.Pointer[link]
	listeners        atomic.Pointer[[]*link]
	clock            sync.Mutex
	last, generation uint64
	stamp, input     uint32
	at               time.Time
}

// Membership changes are serialized by the room actor. Copy only the
// affected slot, never rescan all participants and their media links.
func (a *audioLane) membership(listener *link, add bool) {
	var old []*link
	if snapshot := a.listeners.Load(); snapshot != nil {
		old = *snapshot
	}
	next := make([]*link, 0, len(old)+1)
	for _, l := range old {
		if l != listener {
			next = append(next, l)
		}
	}
	if add {
		next = append(next, listener)
	}
	a.listeners.Store(&next)
}
func (l *link) subscribeLanes(add bool) {
	l.listen.membership(l, add)
	for _, v := range l.extra {
		v.listen.membership(v, add)
	}
}

// Speaker changes affect attendance, not listener membership.
func (a *audioLane) notify(st *state) {
	if list := a.listeners.Load(); list != nil {
		for _, l := range *list {
			st.markMedia(l.peer)
		}
	}
}
func (st *state) attachMic(s *Session, l *link) {
	for i := range st.lanes {
		a := &st.lanes[i]
		if a.owner.Load() != nil {
			continue
		}
		a.generation++
		l.generation = a.generation
		l.publish = a
		l.peer = s
		l.slot = i + 1
		a.owner.Store(l)
		a.notify(st)
		return
	}
}
func (a *audioLane) forward(src *link, p *rtp.Packet, now time.Time) {
	if a == nil || a.owner.Load() != src || src.stopped.Load() {
		return
	}
	a.clock.Lock()
	defer a.clock.Unlock()
	if a.owner.Load() != src || src.stopped.Load() {
		return
	}
	out := &a.scratch
	*out = *p
	if a.at.IsZero() {
		a.stamp = p.Timestamp
		out.Marker = true
	} else {

		delta := p.Timestamp - a.input
		if src.generation != a.last || delta == 0 || delta > 48000*10 {
			delta = uint32(max(960, now.Sub(a.at).Microseconds()*48/1000))
			out.Marker = true
		}
		a.stamp += delta
	}
	a.last = src.generation
	a.input = p.Timestamp
	a.at = now

	out.Timestamp = a.stamp
	if list := a.listeners.Load(); list != nil {
		for _, l := range *list {
			if a.owner.Load() != src || src.stopped.Load() {
				return
			}
			if l.peer != src.peer && !l.stopped.Load() {
				// A listener does not consume sequence numbers for its own speech.
				l.voiceSeq++
				out.SequenceNumber = l.voiceSeq
				_ = l.track.WriteRTP(out)
			}
		}
	}
}
