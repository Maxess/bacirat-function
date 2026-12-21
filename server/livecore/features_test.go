package livecore

import (
	"github.com/pion/rtp"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNetwork(t *testing.T) {
	g := NewGateway("https://test.invalid", "")
	if g.ConfigureNetwork(Network{RelayOnly: true}) == nil {
		t.Fatal("relay without TURN")
	}
	if g.ConfigureNetwork(Network{PublicIP: "127.0.0.1"}) == nil {
		t.Fatal("loopback")
	}
	n := Network{PublicIP: "203.0.113.3", MinUDP: 41000, MaxUDP: 41099, TURN: "turn:relay.example.org:3478", Secret: strings.Repeat("a", 32)}
	if g.ConfigureNetwork(n) != nil {
		t.Fatal("network")
	}
	a, b := n.ice(time.Now()), n.ice(time.Now())
	if a[0].Credential == b[0].Credential || a[0].Credential == n.Secret {
		t.Fatal("credential")
	}
}
func TestPages(t *testing.T) {
	d := t.TempDir()
	os.Chmod(d, 0700)
	c := Core{JournalDir: d}
	k := Key{"pion:test", "epoch"}
	until := time.Now().Add(time.Minute)
	r, e := c.Open(k, until)
	if e != nil {
		t.Fatal(e)
	}
	a, _ := join(t, r, "a", "T", true)
	b, _ := join(t, r, "b", "P", false)
	p := Page{"book", 1}
	if b.Show(p) != ErrDenied || a.Show(Page{"../x", 1}) != ErrInvalid {
		t.Fatal("access")
	}
	a.Draw([]Point{{1, 2}})
	a.Show(p)
	v := View{200, 300, 400}
	if b.SetView(p, v) != ErrDenied || a.SetView(p, View{401, 0, 0}) != ErrInvalid || a.SetView(p, v) != nil {
		t.Fatal("view")
	}
	a.Draw([]Point{{3, 4}})
	c.Stop()
	c2 := Core{JournalDir: d}
	defer c2.Stop()
	r, e = c2.Open(k, until)
	if e != nil {
		t.Fatal(e)
	}
	_, snap := join(t, r, "a", "T", true)
	if snap.View != v || snap.Page != p || snap.Board[0].Points[0].X != 3 || snap.Pages[0].Board[0].Points[0].X != 1 {
		t.Fatal(snap)
	}
}
func TestCapture(t *testing.T) {
	c := Capture{Room: Key{"pion:lab", "one"}, Directory: t.TempDir()}
	l := &link{source: ScreenSound}
	if c.start(Key{}, l, false) != nil {
		t.Fatal("scope")
	}
	q := c.start(c.Room, l, false)
	for i := 1; i <= 4; i++ {
		q.push(arrival{at: time.Now(), p: &rtp.Packet{Header: rtp.Header{Timestamp: uint32(i * 960), SequenceNumber: uint16(i)}, Payload: []byte{0xf8, 0xff, 0xfe}}})
	}
	q.Close()
	for i := 0; i < 100; i++ {
		time.Sleep(10 * time.Millisecond)
		files, _ := filepath.Glob(c.Directory + "/*.ogg")
		if len(files) == 1 {
			data, _ := os.ReadFile(files[0])
			if len(data) > 100 && string(data[:4]) == "OggS" {
				return
			}
		}
	}
	t.Fatal("no audio")
}
func TestConnectedOnly(t *testing.T) {
	st := state{r: &Room{key: Key{"pion:test", "epoch"}}}
	start := time.Now()
	for i, e := range []Event{{Kind: Joined, Member: Member{User: "t", Staff: true}}, {Kind: Joined, Member: Member{User: "s"}}, {Kind: MediaUp, Member: Member{User: "s"}}, {Kind: MediaUp, Member: Member{User: "t", Staff: true}}, {Kind: MediaDown, Member: Member{User: "s"}}, {Kind: Ended}} {
		e.At = start.Add(time.Duration(i) * time.Second)
		st.observe(e)
	}
	if st.attendance.Elapsed["s"] != time.Second {
		t.Fatal(st.attendance.Elapsed)
	}
}

func TestSharedUDPValidation(t *testing.T) {
	for _, cfg := range []Network{{SharedUDP: 80}, {SharedUDP: 18969, MinUDP: 40000, MaxUDP: 40100}} {
		g := NewGateway("https://test.invalid", "")
		if g.ConfigureNetwork(cfg) != ErrInvalid {
			g.Stop()
			t.Fatal("unsafe or conflicting port")
		}
	}
}

func TestBoardSupervision(t *testing.T) {
	c := Core{}
	defer c.Stop()
	r, err := c.Open(Key{"pion:bell-demo", "epoch"}, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := join(t, r, "teacher", "T", true)
	b, _ := join(t, r, "student", "P", false)
	check := func(want bool) {
		t.Helper()
		if err := b.apply(func(st *state) error {
			if b.online != want {
				return ErrInvalid
			}
			return nil
		}); err != nil {
			t.Fatal(want, err)
		}
	}
	if b.boardMode(true, true) != ErrDenied || b.boardMode(false, true) != nil {
		t.Fatal("watch")
	}
	check(false)
	a.boardMode(false, true)
	a.boardMode(true, true)
	check(true)
	b.boardMode(false, false)
	check(false)
	b.boardMode(false, true)
	check(true)
	if a.ink([]Point{{1, 2}}, 4, &Page{}) != nil || b.undo() != ErrDenied || a.undo() != nil {
		t.Fatal("ink")
	}
	a.Leave()
	check(false)
}

func TestMovieScope(t *testing.T) {
	g := NewGateway("https://test.invalid", "")
	g.Movies = t.TempDir()
	epoch := strings.Repeat("a", 24)
	req := Request{Lesson: "pion:bell-10-" + epoch, Epoch: epoch}
	if _, err := g.recording(req); err == nil {
		t.Fatal("student capture")
	}
	req.Staff = true
	c, err := g.recording(req)
	if err != nil || c.Directory != filepath.Join(g.Movies, epoch) {
		t.Fatal(err)
	}
	req.Epoch = "../"
	if _, err := g.recording(req); err == nil {
		t.Fatal("epoch mismatch")
	}
}

func TestLiveSupervisedMinutes(t *testing.T) {
	var a Attendance
	at := time.Now()
	user := "student-2"
	a.Observe(Event{At: at, Kind: Joined, Member: Member{User: user}})
	a.Observe(Event{At: at.Add(time.Minute), Kind: Joined, Member: Member{User: "host", Staff: true}})
	if p := a.presence(user, at.Add(2*time.Minute)); !p.Online || p.Millis != 60000 {
		t.Fatal(p)
	}
	a.Observe(Event{At: at.Add(2 * time.Minute), Kind: Left, Member: Member{User: "host", Staff: true}})
	if p := a.presence(user, at.Add(3*time.Minute)); p.Millis != 60000 {
		t.Fatal(p)
	}
	a.Observe(Event{At: at.Add(4 * time.Minute), Kind: Left, Member: Member{User: user}})
	if p := a.presence(user, at.Add(5*time.Minute)); p.Online || p.Millis != 60000 {
		t.Fatal(p)
	}
}

func TestSessionClockRejoins(t *testing.T) {
	st := state{r: &Room{key: Key{"pion:bell-2-abc", "abc"}}}
	start := time.Unix(100, 0)
	user := "student-2"
	at := func(ms int, kind Kind, staff bool) {
		id := user
		if staff {
			id = "teacher-1"
		}
		st.observe(Event{Kind: kind, Member: Member{User: id, Staff: staff}, At: start.Add(time.Duration(ms) * time.Millisecond), SessionClock: kind == Joined})
	}
	at(0, Joined, true)
	at(100, Joined, false)
	at(300, MediaUp, false)
	at(500, MediaDown, false)
	at(1750, Left, false)
	if p := st.attendance.presence(user, start.Add(10*time.Second)); p.Online || p.Millis != 1650 {
		t.Fatal(p)
	}
	at(11000, Joined, false)
	at(17500, Left, false)
	at(22000, Joined, false)
	if p := st.attendance.presence(user, start.Add(24*time.Second)); !p.Online || p.Millis != 10150 {
		t.Fatal(p)
	}
	at(24000, Ended, false)
	if st.attendance.summary(st.r.key, start.Add(24*time.Second)).Seconds[user] != 10 {
		t.Fatal(st.attendance.Elapsed)
	}
}

func TestScheduledJoinPublishesClockWithoutMedia(t *testing.T) {
	r, err := New(Key{"pion:bell-7-clock", "clock"}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	teacher, _ := join(t, r, "teacher-1", "staff", true)
	for _, sid := range []string{"p1", "p2", "p3"} {
		p, snap := join(t, r, "student-1", sid, false)
		e := <-teacher.Events()
		if e.Kind != Joined || e.Presence == nil || !e.Presence.Online || !snap.Supervised || !snap.Presence["student-1"].Online {
			t.Fatal(e, snap)
		}
		if err := p.Leave(); err != nil {
			t.Fatal(err)
		}
		e = <-teacher.Events()
		if e.Kind != Left || e.Presence == nil || e.Presence.Online {
			t.Fatal(e)
		}
	}
}

func TestMinuteFeedBrowserReplacement(t *testing.T) {
	r, err := New(Key{"pion:bell-5-clock", "clock"}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	teacher, _ := join(t, r, "teacher-1", "staff", true)
	teacher.minuteFeed.Store(true)
	id := "student-7"
	old, _ := join(t, r, id, "browser-one", false)
	<-teacher.Events()
	// Move the accumulated server credit close to the next minute boundary.
	if err := old.apply(func(st *state) error { st.attendance.Elapsed[id] = 119 * time.Second; return nil }); err != nil {
		t.Fatal(err)
	}
	_, snap := join(t, r, id, "browser-two", false)
	if len(snap.People) != 2 || snap.Presence[id].Millis < 119000 || !snap.Presence[id].Online {
		t.Fatal(snap)
	}
	if (<-teacher.Events()).Kind != Left || (<-teacher.Events()).Kind != Joined {
		t.Fatal("replacement order")
	}
	for _, want := range []string{`{"Minutes":{"student-7":1}}`, `{"Minutes":{"student-7":2}}`} {
		select {
		case ev := <-teacher.Events():
			if string(ev.wire) != want {
				t.Fatalf("want %s got %s", want, ev.wire)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("missing minute update")
		}
	}
}
