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
	owner            atomic.Pointer[link]
	listeners        atomic.Pointer[[]*link]
	clock            sync.Mutex
	last, generation uint64
	stamp, input     uint32
	at               time.Time
}

func (a *audioLane) update(st *state) {
	var out []*link
	for _, s := range st.people {
		for _, l := range s.links {
			for _, v := range l.extra {
				if v.listen == a && !v.stopped.Load() {
					out = append(out, v)
					st.markMedia(s)
				}
			}
			if l.listen == a && !l.stopped.Load() {
				out = append(out, l)
				st.markMedia(s)
			}
		}
	}
	a.listeners.Store(&out)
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
		a.update(st)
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
	out := *p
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
				_ = l.track.WriteRTP(&out)
			}
		}
	}
}
