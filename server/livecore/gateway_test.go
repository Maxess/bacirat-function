package livecore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testOrigin = "https://class.example.test"

type lab struct {
	*Gateway
	url      string
	t        *testing.T
	deadline int64
}

func start(t *testing.T) *lab {
	g := &Gateway{Origin: testOrigin}
	sv := httptest.NewServer(g)
	t.Cleanup(sv.Close)
	t.Cleanup(g.Stop)
	return &lab{g, "ws" + strings.TrimPrefix(sv.URL, "http") + "/live/ws", t, time.Now().Unix() + 600}
}
func (l *lab) ticket(id int) string {
	b, _ := json.Marshal(Request{false, "test", "epoch", fmt.Sprint(id), fmt.Sprintf("PA_%d", id), id == 0, l.deadline, "", 0})
	w := httptest.NewRecorder()
	l.Control(w, httptest.NewRequest("POST", "/ticket", bytes.NewReader(b)))
	var token struct{ Ticket string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &token) != nil || len(token.Ticket) != 64 {
		l.t.Fatal(w.Code, w.Body.String())
	}
	return token.Ticket
}
func (l *lab) dial(token string) *websocket.Conn {
	ws, _, err := websocket.DefaultDialer.Dial(l.url, http.Header{"Origin": {testOrigin}})
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(func() { ws.Close() })
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := ws.WriteJSON(map[string]string{"ticket": token}); err != nil {
		l.t.Fatal(err)
	}
	return ws
}

type packet struct {
	Snapshot *Snapshot
	Event    *Event
	Error    string
	Wake     string
}

func (l *lab) read(ws *websocket.Conn) packet {
	var p packet
	if err := ws.ReadJSON(&p); err != nil {
		l.t.Fatal(err)
	}
	return p
}
func TestSocketFlow(t *testing.T) {
	l := start(t)
	if ws, res, err := websocket.DefaultDialer.Dial(l.url, http.Header{"Origin": {"https://other.test"}}); err == nil || res.StatusCode != 403 {
		t.Fatal(ws, err)
	}
	key := l.ticket(0)
	a := l.dial(key)
	if l.read(a).Snapshot.Seq != 1 {
		t.Fatal("snapshot")
	}
	replay := l.dial(key)
	if _, _, err := replay.ReadMessage(); err == nil {
		t.Fatal("replay")
	}
	b := l.dial(l.ticket(1))
	l.read(b)
	l.read(a)
	b.WriteJSON(command{Op: "end"})
	if l.read(b).Error == "" {
		t.Fatal("escalation")
	}
	a.WriteJSON(command{Op: "grant", User: "1", SID: "PA_1", Rights: Write})
	l.read(a)
	l.read(b)
	b.WriteJSON(command{Op: "draw", Points: []Point{{1, 2}}})
	if l.read(a).Event.Kind != Drawn {
		t.Fatal("draw")
	}
	l.read(b)
	c := l.dial(l.ticket(1))
	snap := l.read(c).Snapshot
	if len(snap.Board) != 1 {
		t.Fatal("resync")
	}
	c.WriteJSON(command{Op: "draw", Points: []Point{{1, 2}}})
	if l.read(c).Error == "" {
		t.Fatal("stale grant")
	}
	if _, _, err := b.ReadMessage(); err == nil {
		t.Fatal("duplicate SID remained live")
	}
	a.WriteJSON(command{Op: "end"})
	if l.read(c).Event.Kind != Ended {
		t.Fatal("end")
	}
	if _, err := l.issue(Request{false, "test", "epoch", "2", "PA_2", false, l.deadline, "", 0}); err == nil {
		t.Fatal("reopened")
	}
}

// The lesson's staff own the screen-wake policy (Class42 set-wake): the
// choice broadcasts to every device and rides along in later snapshots.
func TestWakeMode(t *testing.T) {
	l := start(t)
	at := func(name string, ws *websocket.Conn) packet {
		t.Logf("read %s", name)
		return l.read(ws)
	}
	a := l.dial(l.ticket(0)) // staff
	if p := at("a/snapshot", a); p.Snapshot == nil || p.Snapshot.Seq != 1 {
		t.Fatalf("snapshot %+v", p)
	}
	b := l.dial(l.ticket(1)) // pupil
	at("b/snapshot", b)
	at("a/join", a)

	b.WriteJSON(command{Op: "wake", Mode: "live"})
	if at("b/denied", b).Error == "" {
		t.Fatal("pupil wake must be denied")
	}
	a.WriteJSON(command{Op: "wake", Mode: "turbo"})
	if at("a/badmode", a).Error == "" {
		t.Fatal("unknown mode must be rejected")
	}

	a.WriteJSON(command{Op: "wake", Mode: "idle"})
	for name, ws := range map[string]*websocket.Conn{"a": a, "b": b} {
		if got := at(name+"/wake", ws).Wake; got != "idle" {
			t.Fatalf("broadcast = %q", got)
		}
	}
	c := l.dial(l.ticket(2))
	if got := at("c/snapshot", c).Snapshot.Wake; got != "idle" {
		t.Fatalf("snapshot wake = %q", got)
	}
}

func TestSockets31(t *testing.T) {
	l := start(t)
	var clients []*websocket.Conn
	for i := 0; i < 31; i++ {
		ws := l.dial(l.ticket(i))
		p := l.read(ws)
		if len(p.Snapshot.People) != i+1 {
			t.Fatal("size")
		}
		clients = append(clients, ws)
	}
	for i, c := range clients {
		for j := i + 1; j < 31; j++ {
			if l.read(c).Event.Kind != Joined {
				t.Fatal("join")
			}
		}
	}
	for n := 0; n < 20; n++ {
		if err := clients[0].WriteJSON(command{Op: "post", Text: "سلام"}); err != nil {
			t.Fatal(err)
		}
		for _, c := range clients {
			e := l.read(c).Event
			if e.Seq != uint64(32+n) || e.Text != "سلام" {
				t.Fatal(e)
			}
		}
	}
}

func TestPilotLimitsAndMediaRevocation(t *testing.T) {
	l := start(t)
	req := Request{false, "chat:test", "epoch", "teacher-1", "PA_1", true, l.deadline, "", 0}
	key, err := l.issue(req)
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := l.consume(key)
	if err != nil {
		t.Fatal(err)
	}
	if l.execute(s, command{Op: "end"}) != ErrDenied {
		t.Fatal("chat admission controlled lesson")
	}
	if l.execute(s, command{Op: "post", Text: "سلام"}) != nil || l.execute(s, command{Op: "post", Text: "again"}) != ErrDenied {
		t.Fatal("rate")
	}
	stale := req
	stale.SID = "old"
	l.retire(stale, false)
	if len(s.events) != 1 {
		t.Fatal("stale sid")
	}
	key, _ = l.issue(req)
	l.retire(req, false)
	if _, _, err = l.consume(key); err != ErrDenied {
		t.Fatal("ticket not removed")
	}
	if s.Post("late") != ErrDenied {
		t.Fatal("left")
	}
	if err = l.retire(req, true); err != nil {
		t.Fatal(err)
	}
	if _, err = l.issue(req); err == nil {
		t.Fatal("retired")
	}
}

func TestPrivateHealth(t *testing.T) {
	g := &Gateway{}
	defer g.Stop()
	k := Key{"pion:bell-7-a", "a"}
	end := time.Now().Add(time.Minute)
	if _, err := g.core.Open(k, end); err != nil {
		t.Fatal(err)
	}
	s, _, err := g.core.Join(Admission{Room: k, User: "student-100", SID: "private", Until: end})
	if err != nil {
		t.Fatal(err)
	}
	if g.execute(s, command{Op: "quality", Loss: 1001}) != ErrInvalid {
		t.Fatal("bound")
	}
	if err = g.execute(s, command{Op: "quality", Loss: 90, RTT: 321}); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	g.Control(w, httptest.NewRequest("POST", "/health", nil))
	var h map[string]roomHealth
	if json.Unmarshal(w.Body.Bytes(), &h) != nil || h["a"].Poor != 1 || h["a"].Online != 1 || strings.Contains(w.Body.String(), "student") {
		t.Fatal(w.Body.String())
	}
}

func TestDiagnosticQuality(t *testing.T) {
	g := &Gateway{}
	defer g.Stop()
	k := Key{"pion:bell-7-b", "b"}
	end := time.Now().Add(time.Minute)
	if _, err := g.core.Open(k, end); err != nil {
		t.Fatal(err)
	}
	s, _, err := g.core.Join(Admission{Room: k, User: "learner", Name: "sample-name", SID: "private", Until: end})
	if err != nil {
		t.Fatal(err)
	}
	bad, rx, tx := 1001, 59, 0
	if g.execute(s, command{Op: "quality", SendLoss: &bad}) != ErrInvalid {
		t.Fatal("invalid loss")
	}
	if err = g.execute(s, command{Op: "quality", ReceiveLoss: &rx, SendLoss: &tx, RTT: 74}); err != nil {
		t.Fatal(err)
	}
	read := func(path string) roomHealth {
		w := httptest.NewRecorder()
		g.Control(w, httptest.NewRequest("POST", path, nil))
		var rooms map[string]roomHealth
		if json.Unmarshal(w.Body.Bytes(), &rooms) != nil || strings.Contains(w.Body.String(), "private") {
			t.Fatal(w.Body.String())
		}
		return rooms["b"]
	}
	if len(read("/health").Details) > 0 {
		t.Fatal("default response exposed names")
	}
	h := read("/health?details=1")
	if h.Warning != 1 || h.Poor != 0 || h.LossSum != 59 || len(h.Details) != 1 || h.Details[0].Name != "sample-name" || *h.Details[0].ReceiveLoss != 59 || *h.Details[0].SendLoss != 0 {
		t.Fatal(h)
	}
	s.quality.Store(&linkSample{at: time.Now().Add(-31 * time.Second), loss: 90})
	h = read("/health?details=1")
	if h.Samples != 0 || len(h.Details) > 0 {
		t.Fatal(h)
	}
}

// Class42 cl_set_access parity: the four-bit mask per member and per group,
// guests that never hold the board pen, and ink handed out only by the
// current board presenter (cl_controls_board) while any staff may withdraw.
func TestAccessGrantParity(t *testing.T) {
	c := Core{}
	k := Key{"pion:bell-1-e", "e"}
	r, e := c.Open(k, time.Now().Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	host, _ := join(t, r, "teacher-7", "1", true)
	other, _ := join(t, r, "admin-9", "2", true)
	pupil, _ := join(t, r, "student-4", "3", false)
	guest, _ := join(t, r, "guest-a", "4", false)

	// Guests: mic and camera yes, pen never.
	if e := host.Grant("guest-a", "4", Mic|Camera); e != nil {
		t.Fatal("guest media", e)
	}
	if e := host.Grant("guest-a", "4", Write); e != ErrDenied {
		t.Fatal("guest pen", e)
	}
	// A stale SID never receives a grant.
	if e := host.Grant("student-4", "wrong", Mic); e != ErrDenied {
		t.Fatal("stale sid", e)
	}
	// Ink only from the presenter (the opener is connected): the other
	// supervisor is refused, the presenter succeeds, withdrawal is open
	// to any staff.
	if e := other.Grant("student-4", "3", Write); e != ErrDenied {
		t.Fatal("non-presenter pen", e)
	}
	if e := host.Grant("student-4", "3", Write); e != nil {
		t.Fatal("presenter pen", e)
	}
	if e := other.Grant("student-4", "3", 0); e != nil {
		t.Fatal("withdraw", e)
	}
	// Group: mic reaches everyone; group ink follows the presenter rule
	// and skips guests entirely.
	if e := other.grantGroup(Mic, true); e != nil {
		t.Fatal("group mic", e)
	}
	if guest.member.Rights&Mic == 0 {
		t.Fatal("guest missed group mic")
	}
	if e := other.grantGroup(Write, true); e != ErrDenied {
		t.Fatal("group pen by non-presenter", e)
	}
	if e := host.grantGroup(Write, true); e != nil {
		t.Fatal("group pen", e)
	}
	if guest.member.Rights&Write != 0 {
		t.Fatal("guest received group pen")
	}
	if pupil.member.Rights&Write == 0 {
		t.Fatal("pupil missed group pen")
	}
	// A fresh guest joins without the pen even though the group holds it.
	fresh, _ := join(t, r, "guest-b", "5", false)
	if fresh.member.Rights&Write != 0 {
		t.Fatal("fresh guest joined with pen")
	}
	// When the opener leaves, the next supervisor becomes the presenter.
	if e := host.Leave(); e != nil {
		t.Fatal(e)
	}
	if e := other.Grant("student-4", "3", Write); e != nil {
		t.Fatal("fallback presenter", e)
	}
	c.Stop()
}

// Class42 cl_leave_lesson (L72): an announced exit removes only the
// caller — the bell keeps its room and board, leaving is not a ban, and
// even every staff member walking out does not end the class; only
// pion-close (or the locked timetable) does.
func TestLeaveContract(t *testing.T) {
	c := Core{}
	k := Key{"pion:bell-1-e", "e"}
	r, e := c.Open(k, time.Now().Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	g := &Gateway{}
	host, _ := join(t, r, "teacher-7", "1", true)
	other, _ := join(t, r, "admin-9", "2", true)
	pupil, _ := join(t, r, "student-4", "3", false)

	// The announced leave op walks the reference's leave path: only the
	// caller steps out.
	if e := g.execute(other, command{Op: "leave"}); e != nil {
		t.Fatal(e)
	}
	_, snap := join(t, r, "student-5", "5", false)
	has := func(user string) bool {
		for _, m := range snap.People {
			if m.User == user {
				return true
			}
		}
		return false
	}
	if has("admin-9") {
		t.Fatal("leaver still in the room")
	}
	if !has("teacher-7") {
		t.Fatal("host vanished")
	}
	if !has("student-4") {
		t.Fatal("pupil vanished")
	}
	// The room is alive: grants still work.
	if e := host.Grant("student-4", "3", Mic); e != nil {
		t.Fatal("room dead", e)
	}
	// Leaving is not a ban — the same identity joins again.
	again, _ := join(t, r, "admin-9", "2b", true)
	// A second announced leave from the already-removed session is
	// denied, never fatal, and never touches the reconnected member.
	if e := g.execute(other, command{Op: "leave"}); e != ErrDenied {
		t.Fatal("double leave", e)
	}
	// Even every staff member leaving keeps the bell alive — ending
	// needs pion-close, not absence.
	if e := g.execute(host, command{Op: "leave"}); e != nil {
		t.Fatal(e)
	}
	if e := g.execute(again, command{Op: "leave"}); e != nil {
		t.Fatal(e)
	}
	if e := g.execute(pupil, command{Op: "leave"}); e != nil {
		t.Fatal(e)
	}
	join(t, r, "student-6", "6", false)
	c.Stop()
}

// Class42's status timeline (L68 / lesson.php CL_TEACHER_ABANDON): a room
// that loses every staff member enters waiting-teacher — people, board and
// film stay alive for the grace window — a returning supervisor clears it,
// and past fifteen minutes the bell closes itself. Before this, only
// pion-close could ever end a native room.
func TestTeacherOutageEviction(t *testing.T) {
	c := Core{}
	k := Key{"pion:bell-1-e", "e"}
	r, e := c.Open(k, time.Now().Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	g := &Gateway{}
	phase := func() (string, time.Time, time.Time) {
		t.Helper()
		var p string
		var since, next time.Time
		if e := r.do(func(st *state) error {
			p, since, next = st.phase, st.outageSince, st.next
			return nil
		}); e != nil {
			t.Fatal(e)
		}
		return p, since, next
	}
	teacher, _ := join(t, r, "teacher-7", "1", true)
	join(t, r, "student-4", "3", false)
	if p, _, _ := phase(); p != "" {
		t.Fatalf("live room has phase %q", p)
	}
	// The announced leave stamps the outage: waiting-teacher with the room
	// timer armed for CL_TEACHER_ABANDON, and a fresh pupil join carries
	// the phase on the wire while the room stays open.
	if e := g.execute(teacher, command{Op: "leave"}); e != nil {
		t.Fatal(e)
	}
	p, since, next := phase()
	if p != phaseWaiting || since.IsZero() {
		t.Fatalf("outage not stamped: %q %v", p, since)
	}
	// The room timer is armed no later than the abandon deadline (an
	// earlier attendance tick may win the min — reconcile re-arms it).
	if d := time.Until(next); d <= 0 || d > 15*time.Minute+10*time.Second {
		t.Fatalf("abandon timer not armed: %v", d)
	}
	_, snap := join(t, r, "student-5", "5", false)
	if snap.Phase != phaseWaiting {
		t.Fatalf("wire phase %q", snap.Phase)
	}
	// A returning supervisor clears the outage — no cut, no new film.
	teacher, _ = join(t, r, "teacher-7", "1b", true)
	if p, since, _ := phase(); p != "" || !since.IsZero() {
		t.Fatalf("return did not clear: %q %v", p, since)
	}
	// Past the abandon deadline the bell ends by itself, and the ended
	// room never reopens from a later ticket.
	old := teacherAbandon
	teacherAbandon = 0
	defer func() { teacherAbandon = old }()
	if e := g.execute(teacher, command{Op: "leave"}); e != nil {
		t.Fatal(e)
	}
	select {
	case <-r.done:
	case <-time.After(2 * time.Second):
		t.Fatal("outage eviction never ended the room")
	}
	if _, _, e := r.Join(Admission{r.key, "student-4", "9", false, r.deadline, "", 0}); e != ErrClosed {
		t.Fatalf("rejoin after eviction: %v", e)
	}
	c.Stop()
}

// Class42 cl_set_quality (L81): staff pick the four CL_QUALITY_FIELDS
// levels — a partial, extra or unknown set never reaches the room — and
// every member (including the next joiner through the snapshot) follows.
func TestSetQualityParity(t *testing.T) {
	c := Core{}
	k := Key{"pion:bell-1-e", "e"}
	r, e := c.Open(k, time.Now().Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	g := &Gateway{}
	teacher, _ := join(t, r, "teacher-7", "1", true)
	pupil, _ := join(t, r, "student-4", "2", false)
	good := map[string]string{"teacherCamera": "high", "studentCamera": "low", "teacherScreen": "medium", "studentScreen": "default"}

	// Only staff may set the quality of the class.
	if e := g.execute(pupil, command{Op: "set-quality", Levels: good}); e != ErrDenied {
		t.Fatal("pupil set", e)
	}
	// Exactly the four fields — a partial set is rejected.
	if e := g.execute(teacher, command{Op: "set-quality", Levels: map[string]string{"teacherCamera": "high"}}); e != ErrInvalid {
		t.Fatal("partial", e)
	}
	// An extra field is rejected too.
	extra := map[string]string{"teacherCamera": "high", "studentCamera": "low", "teacherScreen": "medium", "studentScreen": "default", "guestCamera": "low"}
	if e := g.execute(teacher, command{Op: "set-quality", Levels: extra}); e != ErrInvalid {
		t.Fatal("extra", e)
	}
	// Every value must be a known level.
	bad := map[string]string{"teacherCamera": "ultra", "studentCamera": "low", "teacherScreen": "medium", "studentScreen": "default"}
	if e := g.execute(teacher, command{Op: "set-quality", Levels: bad}); e != ErrInvalid {
		t.Fatal("value", e)
	}
	// The valid set lands, resolves against the admin config into
	// profiles, and reaches a fresh joiner through the snapshot.
	g.QualityConfig = func() map[string]string {
		return map[string]string{"default_teacher_camera": "high", "camera_high_size": "360x360"}
	}
	if e := g.execute(teacher, command{Op: "set-quality", Levels: good}); e != nil {
		t.Fatal(e)
	}
	_, snap := join(t, r, "student-5", "3", false)
	if len(snap.Levels) != 4 || snap.Levels["teacherCamera"] != "high" || snap.Levels["studentScreen"] != "default" {
		t.Fatal(snap.Levels)
	}
	// cl_video_profile with the admin size override: the high camera
	// becomes 360x360@18 (encoder cap 350 kbps), while the unpicked
	// student screen stays at the low preset — 640x360@5 / 70 kbps.
	if tc := snap.Profiles["teacherCamera"]; tc.Width != 360 || tc.Height != 360 || tc.FrameRate != 18 || tc.Bitrate != 350000 {
		t.Fatal("teacherCamera", tc)
	}
	if ss := snap.Profiles["studentScreen"]; ss.Width != 640 || ss.Height != 360 || ss.FrameRate != 5 || ss.Bitrate != 70000 {
		t.Fatal("studentScreen", ss)
	}
	// "default" follows the admin's default_teacher_camera pick (high).
	allDefault := map[string]string{"teacherCamera": "default", "studentCamera": "default", "teacherScreen": "default", "studentScreen": "default"}
	if e := g.execute(teacher, command{Op: "set-quality", Levels: allDefault}); e != nil {
		t.Fatal(e)
	}
	_, snap2 := join(t, r, "student-6", "6", false)
	if tc := snap2.Profiles["teacherCamera"]; tc.Width != 360 || tc.FrameRate != 18 {
		t.Fatal("admin default", tc)
	}
	c.Stop()
}

// Class42 content.php gates (L88): DocGate reports seat, the document on
// the board and the presenter — the facts behind cl_check_live,
// $state['doc'] and cl_controls_board.
func TestDocGate(t *testing.T) {
	g := &Gateway{}
	k := Key{"pion:bell-1-e", "e"}
	r, e := g.core.Open(k, time.Now().Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	host, _ := join(t, r, "teacher-7", "1", true)
	join(t, r, "student-4", "2", false)

	// An identity outside the room holds no seat.
	if gate, e := g.DocGate(k, "student-9"); e != nil || gate.Seated {
		t.Fatal("unseated", gate, e)
	}
	// A pupil inside the room is seated, sees the board document and
	// the presenter — and cannot change either.
	gate, e := g.DocGate(k, "student-4")
	if e != nil || !gate.Seated || gate.Presenter != "teacher-7" || gate.PageBook != "" {
		t.Fatal("pupil", gate, e)
	}
	// The board document follows Op:page.
	if e := host.Show(Page{Book: "doc-" + strings.Repeat("a", 32), Number: 1}); e != nil {
		t.Fatal(e)
	}
	if gate, e = g.DocGate(k, "student-4"); e != nil || gate.PageBook != "doc-"+strings.Repeat("a", 32) {
		t.Fatal("page", gate, e)
	}
	// A missing room is an error, not an open door.
	if _, e := g.DocGate(Key{"pion:bell-1-x", "x"}, "teacher-7"); e == nil {
		t.Fatal("missing room")
	}
	g.core.Stop()
}
