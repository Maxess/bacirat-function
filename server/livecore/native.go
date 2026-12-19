package livecore

import "context"

// AdmitNative is for trusted in-process callers only. Never decode Request from a browser.
func (g *Gateway) AdmitNative(r Request) (string, error) { return g.issue(r) }

// Admitted reports whether identity currently holds a seat in the room — the
// gate for lesson-scoped operations such as board uploads.
func (g *Gateway) Admitted(k Key, user string) bool {
	g.core.mu.Lock()
	r := g.core.rooms[k.Lesson]
	g.core.mu.Unlock()
	if r == nil || r.key != k {
		return false
	}
	held := false
	_ = r.do(func(st *state) error {
		_, held = st.people[user]
		return nil
	})
	return held
}
func (g *Gateway) EndNative(k Key) error {
	return g.retire(Request{Lesson: k.Lesson, Epoch: k.Epoch}, true)
}

func (g *Gateway) NativeHealth(ctx context.Context) map[string]roomHealth {
	h, _ := g.snapshotHealth(ctx, false)
	return h
}
func (g *Gateway) NativeAttendance(k Key, end int64) (map[string]int64, error) {
	r, e := g.readReport(k, end)
	return r.Seconds, e
}
func (g *Gateway) NativeRecord(r Request) (string, error) {
	c, e := g.recording(r)
	if e != nil {
		return "", e
	}
	r.Timeline = true
	return g.issueWithCapture(r, c)
}

func (g *Gateway) CompletedBell(k Key, deadline int64) (finalReport, error) {
	return g.readReport(k, deadline)
}
