package livecore

import "time"

// Called only by the local adapter after an authenticated media callback.
// Old disconnects cannot evict a replacement or a later transport generation.
func (g *Gateway) retire(req Request, whole bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	k := Key{req.Lesson, req.Epoch}
	if !valid(k.Lesson) || !valid(k.Epoch) || (!whole && (!valid(req.User) || !valid(req.SID))) {
		return ErrInvalid
	}
	for key, t := range g.pending {
		if t.a.Room == k && (whole || (t.a.User == req.User && t.a.SID == req.SID)) {
			delete(g.pending, key)
		}
	}
	g.core.mu.Lock()
	r := g.core.rooms[k.Lesson]
	g.core.mu.Unlock()
	if r == nil || r.key != k {
		return nil
	}
	if whole {
		g.closed[k] = r.deadline
	}
	return r.do(func(st *state) error {
		if whole {
			st.end()
			return nil
		}
		if s := st.people[req.User]; s != nil && s.member.SID == req.SID {
			st.remove(s, ErrDenied)
			st.emit(Event{Kind: Left, Member: s.member})
		}
		return nil
	})
}

// Room activity is diagnostic. Never use socket presence to grant SFU privileges.
func (c *Core) Report(k Key) (map[string]time.Duration, error) {
	c.mu.Lock()
	r := c.rooms[k.Lesson]
	c.mu.Unlock()
	if r == nil || r.key != k {
		return nil, ErrClosed
	}
	out := make(map[string]time.Duration)
	err := r.do(func(st *state) error {
		for id, n := range st.attendance.Elapsed {
			out[id] = n
		}
		for id, since := range st.attendance.since {
			out[id] += st.attendance.duration - since
		}
		return nil
	})
	return out, err
}
