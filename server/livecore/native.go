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

// DocGate carries the live-room facts that Class42 content.php checks
// before serving anything: membership (cl_check_live / cl_entered), the
// document on the board right now ($state['doc']) and the current board
// presenter (cl_controls_board).
type DocGate struct {
	Seated    bool
	PageBook  string
	Presenter string
}

// DocGate reports those facts for one identity. A missing room is an
// error: content never ships through an empty doorway.
func (g *Gateway) DocGate(k Key, user string) (DocGate, error) {
	if !valid(k.Lesson) || !valid(k.Epoch) {
		return DocGate{}, ErrInvalid
	}
	g.core.mu.Lock()
	r := g.core.rooms[k.Lesson]
	g.core.mu.Unlock()
	if r == nil || r.key != k {
		return DocGate{}, ErrClosed
	}
	var out DocGate
	err := r.do(func(st *state) error {
		_, out.Seated = st.people[user]
		out.PageBook = st.page.Book
		out.Presenter = st.boardPresenter()
		return nil
	})
	return out, err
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
