package livecore

import (
	"encoding/json"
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

func TestExpiredJournalRecovery(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	g := NewGateway("https://lab.invalid", dir)
	defer g.Stop()
	k := Key{"pion:bell-10-expired", "expired"}
	start := time.Now().Add(-time.Hour).Truncate(time.Second)
	f, err := os.Create(journalPath(dir, k))
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for i, e := range []Event{{Kind: MediaUp, Member: Member{User: "teacher-1", Staff: true}}, {Kind: MediaUp, Member: Member{User: "student-1"}}, {Kind: Drawn}} {
		e.Seq = uint64(i + 1)
		e.At = start.Add(time.Duration(i) * 5 * time.Second)
		if err := enc.Encode(e); err != nil {
			t.Fatal(err)
		}
	}
	f.WriteString(`{"Seq":4`)
	f.Close()
	for _, deadline := range []int64{0, start.Unix() + 1, time.Now().Unix() + 60} {
		if _, err = g.readReport(k, deadline); err == nil {
			t.Fatal("unsafe recovery")
		}
	}
	v, err := g.readReport(k, start.Unix()+1800)
	if err != nil || !v.Recovered || v.Active != 10 || v.Seconds["student-1"] != 5 || v.Ended != start.Unix()+10 {
		t.Fatal(v, err)
	}
	f, _ = os.OpenFile(journalPath(dir, k), os.O_WRONLY|os.O_APPEND, 0600)
	f.WriteString("bad\n")
	f.Close()
	if _, err = g.readReport(k, start.Unix()+1800); err == nil {
		t.Fatal("accepted corrupt complete record")
	}
}
