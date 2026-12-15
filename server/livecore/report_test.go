package livecore

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestReportDelivery(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	g := NewGateway("https://lab.invalid", dir)
	defer g.Stop()
	k := Key{"pion:bell-10-test", "test"}
	r, err := g.core.Open(k, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = g.report(k); err == nil {
		t.Fatal("read open report")
	}
	start := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	err = r.do(func(st *state) error {
		for _, ev := range []struct {
			at   int
			kind Kind
			user string
		}{{0, MediaUp, "student-1"}, {1, MediaUp, "teacher-1"}, {4, MediaDown, "teacher-1"}, {6, MediaUp, "teacher-1"}, {8, MediaDown, "student-1"}} {
			st.now = start.Add(time.Duration(ev.at) * time.Second)
			st.emit(Event{Kind: ev.kind, Member: Member{User: ev.user, Staff: ev.user == "teacher-1"}})
		}
		st.now = start.Add(9 * time.Second)
		st.end()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-r.Done()
	for i := 0; i < 2; i++ {
		v, e := g.report(k)
		if e != nil || v.Active != 6 || v.Seconds["student-1"] != 5 || v.First["student-1"] != start.Unix()+1 {
			t.Fatal(v, e)
		}
		if i == 0 {
			if err = os.Remove(journalPath(dir, k) + ".report"); err != nil {
				t.Fatal(err)
			}
		}
	}
	body := `{"Lesson":"pion:bell-10-test","Epoch":"test"}`
	for _, public := range []bool{true, false} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/report", strings.NewReader(body))
		if public {
			g.ServeHTTP(w, req)
			if w.Code != 404 {
				t.Fatal(w.Code)
			}
		} else {
			g.Control(w, req)
			if w.Code != 200 {
				t.Fatal(w.Code)
			}
		}
	}
}
func TestReportDeadline(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	g := NewGateway("https://lab.invalid", dir)
	defer g.Stop()
	k := Key{"pion:bell-10-time", "time"}
	end := time.Now().Add(80 * time.Millisecond)
	r, e := g.core.Open(k, end)
	if e != nil {
		t.Fatal(e)
	}
	<-r.Done()
	v, e := g.report(k)
	if e != nil || v.Ended != end.Unix() || v.Started != 0 {
		t.Fatal(v, e)
	}
}
