package livecore

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func host(t testing.TB) *Room {
	t.Helper()
	r, err := New(Key{"math", "epoch1"}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	return r
}
func join(t testing.TB, r *Room, user, sid string, staff bool) (*Session, Snapshot) {
	t.Helper()
	s, v, err := r.Join(Admission{r.key, user, sid, staff, r.deadline, "", 0})
	if err != nil {
		t.Fatal(err)
	}
	return s, v
}
func TestRoom(t *testing.T) {
	r := host(t)
	teacher, _ := join(t, r, "t", "T", true)
	p, v := join(t, r, "p", "P", false)
	if v.Seq != 2 || len(v.People) != 2 {
		t.Fatal(v)
	}
	if p.End() != ErrDenied || p.Clear() != ErrDenied || p.Grant("p", "P", all) != ErrDenied || p.Draw([]Point{{1, 2}}) != ErrDenied {
		t.Fatal("listener escalated")
	}
	if teacher.Grant("p", "P", Write) != nil || teacher.Grant("p", "P", Write) != nil {
		t.Fatal("grant")
	}
	points := []Point{{5, 4}}
	if p.Draw(points) != nil {
		t.Fatal("draw")
	}
	points[0].X = 9
	if e := <-p.Events(); e.Seq != 3 || e.Kind != Granted {
		t.Fatal(e)
	}
	e := <-p.Events()
	if e.Seq != 4 || e.Points[0].X != 5 {
		t.Fatal(e)
	}
	e.Points[0].X = 10
	if p.Post("سلام") != nil {
		t.Fatal("post")
	}
	fresh, snap := join(t, r, "p", "P2", false)
	if snap.Board[0].Points[0].X != 5 || snap.Chat[0].Text != "سلام" {
		t.Fatal("snapshot")
	}
	snap.Board[0].Points[0].X = 12
	if p.Leave() != ErrDenied || p.Post("stale") != ErrDenied || teacher.Grant("p", "P", Write) != ErrDenied || fresh.Draw(points) != ErrDenied {
		t.Fatal("stale SID")
	}
	_, next := join(t, r, "q", "Q", false)
	if next.Board[0].Points[0].X != 5 {
		t.Fatal("shared memory escaped")
	}
	if teacher.Clear() != nil || teacher.End() != nil || fresh.Post("late") != ErrClosed {
		t.Fatal("close")
	}
}
func TestExpiry(t *testing.T) {
	r := host(t)
	a := Admission{r.key, "p", "p", false, r.deadline, "", 0}
	a.Room.Epoch = "old"
	if _, _, err := r.Join(a); err != ErrDenied {
		t.Fatal(err)
	}
	a.Room = r.key
	a.Until = time.Now().Add(-time.Second)
	if _, _, err := r.Join(a); err != ErrDenied {
		t.Fatal(err)
	}
	a.Until = time.Now().Add(50 * time.Millisecond)
	s, _, err := r.Join(a)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case _, ok := <-s.Events():
		if ok || s.Reason() != ErrDenied {
			t.Fatal("expiry")
		}
	case <-time.After(time.Second):
		t.Fatal("timer")
	}
}
func TestSlowConsumer(t *testing.T) {
	r := host(t)
	a, _ := join(t, r, "a", "a", true)
	b, _ := join(t, r, "b", "b", false)
	<-a.Events()
	for i := 0; i < 150; i++ {
		if err := a.Post(fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
		<-a.Events()
	}
	for range b.Events() {
	}
	if b.Reason() != ErrSlow {
		t.Fatal("not evicted")
	}
	_, v := join(t, r, "b", "c", false)
	if len(v.Chat) != MaxChat || v.Chat[0].Text != "30" {
		t.Fatal("history")
	}
}
func TestConcurrent(t *testing.T) {
	r := host(t)
	a, _ := join(t, r, "t", "t", true)
	var wg sync.WaitGroup
	for i := 0; i < 48; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if a.Post("hi") != nil {
				t.Error("post")
			}
		}()
	}
	wg.Wait()
	for i := 0; i < 48; i++ {
		if e := <-a.Events(); e.Seq != uint64(i+2) {
			t.Fatal(e)
		}
	}
}
func BenchmarkRoom31(b *testing.B) { benchPost(b, host(b)) }
func BenchmarkPion31(b *testing.B) {
	r, err := New(Key{"pion:bench", "epoch"}, time.Now().Add(time.Hour))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(r.Stop)
	benchPost(b, r)
}
func benchPost(b *testing.B, r *Room) {
	t, _ := join(b, r, "staff", "teacher", true)
	people := []*Session{t}
	for i := 0; i < 30; i++ {
		id := fmt.Sprint(i)
		p, _ := join(b, r, id, id, false)
		people = append(people, p)
	}
	for _, p := range people {
		for len(p.events) > 0 {
			<-p.Events()
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := t.Post("درس"); err != nil {
			b.Fatal(err)
		}
		for _, p := range people {
			<-p.Events()
		}
	}
}
func TestCore(t *testing.T) {
	var c Core
	defer c.Stop()
	deadline := time.Now().Add(time.Hour)
	k := Key{"math", "one"}
	r, err := c.Open(k, deadline)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := c.Open(k, deadline); again != r {
		t.Fatal("duplicate")
	}
	a := Admission{k, "a", "A", true, deadline, "", 0}
	s, _, err := c.Join(a)
	if err != nil {
		t.Fatal(err)
	}
	k.Epoch = "two"
	if _, err := c.Open(k, deadline); err != ErrDenied {
		t.Fatal("displaced room")
	}
	if s.End() != nil {
		t.Fatal("end")
	}
	<-r.Done()
	if _, err := c.Open(k, deadline); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Join(a); err != ErrDenied {
		t.Fatal("old admission")
	}
	c.Stop()
	if _, err := c.Open(k, deadline); err != ErrClosed {
		t.Fatal("shutdown")
	}
}

func TestStaffLeaveKeepsBoardSupervised(t *testing.T) {
	r, err := New(Key{"pion:bell-1-epoch1", "epoch1"}, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	a, _ := join(t, r, "teacher-1", "one", true)
	b, _ := join(t, r, "teacher-2", "two", true)
	if a.boardMode(true, true) != nil || a.boardMode(false, true) != nil || b.boardMode(false, true) != nil {
		t.Fatal("board")
	}
	if err := b.Leave(); err != nil {
		t.Fatal(err)
	}
	_, snap := join(t, r, "student-1", "three", false)
	if !snap.Teaching || !snap.Supervised {
		t.Fatal("assistant exit stopped teaching")
	}
	if err := a.Leave(); err != nil {
		t.Fatal(err)
	}
	_, snap = join(t, r, "student-2", "four", false)
	if snap.Teaching || snap.Supervised {
		t.Fatal("empty class still teaching")
	}
}

func TestClassLimitAndDefaults(t *testing.T) {
	r := host(t)
	teacher, _ := join(t, r, "teacher", "t", true)
	p, _ := join(t, r, "p", "p", false)
	if p.grantGroup(Mic, true) != ErrDenied || teacher.grantGroup(Screen, true) != ErrDenied {
		t.Fatal("unsafe grant")
	}
	for _, bit := range []Rights{Camera, Mic, Write} {
		if err := teacher.grantGroup(bit, true); err != nil {
			t.Fatal(err)
		}
	}
	late, v := join(t, r, "late", "l", false)
	if late.member.Rights != Mic|Camera|Write || v.GroupRights != late.member.Rights {
		t.Fatal("missing defaults")
	}
	if err := teacher.grantGroup(Camera, false); err != nil {
		t.Fatal(err)
	}
	a := Admission{Room: r.key, User: "new", SID: "new", Until: r.deadline, Limit: 3}
	if _, _, err := r.Join(a); err != ErrFull {
		t.Fatal(err)
	}
	a.Limit = 4
	next, _, err := r.Join(a)
	if err != nil || next.member.Rights != Mic|Write || p.member.Rights != Mic|Write || teacher.member.Rights != all {
		t.Fatal("incorrect scope", err)
	}
	a.SID = "replacement"
	if _, _, err = r.Join(a); err != nil {
		t.Fatal(err)
	}
}
func TestExact220Seats(t *testing.T) {
	r := host(t)
	var users []*Session
	for i := 0; i < 220; i++ {
		id := fmt.Sprint(i)
		s, v := join(t, r, id, id, i == 0)
		if len(v.People) != i+1 {
			t.Fatal(i)
		}
		for _, p := range users {
			<-p.Events()
		}
		users = append(users, s)
	}
	if _, _, err := r.Join(Admission{Room: r.key, User: "extra", SID: "extra", Until: r.deadline}); err != ErrFull {
		t.Fatal(err)
	}
	if err := users[0].grantGroup(Write, true); err != nil {
		t.Fatal(err)
	}
	for _, p := range users {
		if (<-p.Events()).Kind != GroupGranted {
			t.Fatal("missing group event")
		}
	}
}
