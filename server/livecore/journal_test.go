package livecore

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestore(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	k := Key{"math", "epoch"}
	deadline := time.Now().Add(time.Hour)
	c := Core{JournalDir: dir}
	r, e := c.Open(k, deadline)
	if e != nil {
		t.Fatal(e)
	}
	a, _ := join(t, r, "a", "1", true)
	b, _ := join(t, r, "b", "2", false)
	if a.Grant("b", "2", Write) != nil || b.Draw([]Point{{5, 6}}) != nil || b.Post("hello") != nil {
		t.Fatal("write")
	}
	c.Stop()
	logs, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if len(logs) != 1 {
		t.Fatal(logs)
	}
	f, _ := os.OpenFile(logs[0], os.O_WRONLY|os.O_APPEND, 0600)
	f.WriteString(`{"Seq":`)
	f.Close()
	d := Core{JournalDir: dir}
	defer d.Stop()
	r, e = d.Open(k, deadline)
	if e != nil {
		t.Fatal(e)
	}
	b, v := join(t, r, "b", "new", false)
	if len(v.People) != 1 || v.People[0].Rights != 0 || len(v.Board) != 1 || v.Chat[0].Text != "hello" || b.Draw([]Point{{1, 1}}) != ErrDenied {
		t.Fatal(v)
	}
	a, _ = join(t, r, "a", "3", true)
	a.End()
	<-r.Done()
	if _, err := d.Open(k, deadline); err != ErrClosed {
		t.Fatal("reopened", err)
	}
	f, _ = os.Open(logs[0])
	defer f.Close()
	lines := bufio.NewScanner(f)
	var seq uint64
	for lines.Scan() {
		var e Event
		seq++
		if json.Unmarshal(lines.Bytes(), &e) != nil || e.Seq != seq {
			t.Fatal("journal gap")
		}
	}
	if lines.Err() != nil {
		t.Fatal(lines.Err())
	}
}
func TestAttendance(t *testing.T) {
	var a Attendance
	start := time.Now()
	for _, item := range []struct {
		k  Kind
		id string
		n  int
	}{{Joined, "p", 0}, {Joined, "t", 1}, {Left, "t", 5}, {Joined, "t", 9}, {Restarted, "", 50}, {Joined, "p", 51}, {Joined, "t", 52}, {Ended, "", 55}} {
		a.Observe(Event{Kind: item.k, At: start.Add(time.Duration(item.n) * time.Second), Member: Member{User: item.id, Staff: item.id == "t"}})
	}
	if a.Elapsed["p"] != 7*time.Second {
		t.Fatal(a.Elapsed)
	}
}

func BenchmarkSupervisedDraw(b *testing.B) {
	var a Attendance
	now := time.Now()
	a.Observe(Event{At: now, Kind: Joined, Member: Member{User: "teacher", Staff: true}})
	for i := 0; i < 59; i++ {
		a.Observe(Event{At: now, Kind: Joined, Member: Member{User: fmt.Sprintf("student-%d", i)}})
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.Observe(Event{At: now.Add(time.Duration(i) * time.Millisecond), Kind: Drawn})
	}
}

func TestSupervisionClock(t *testing.T) {
	var a Attendance
	start := time.Unix(1000, 0)
	emit := func(at int, kind Kind, user string, staff bool) {
		a.Observe(Event{At: start.Add(time.Duration(at) * time.Second), Kind: kind, Member: Member{User: user, Staff: staff}})
	}
	emit(0, Joined, "student-1", false)
	emit(2, Joined, "A", true)
	emit(3, Joined, "A", true)
	emit(4, Joined, "B", true)
	emit(5, Left, "A", true)
	emit(7, Left, "B", true)
	emit(8, Joined, "student-2", false)
	emit(10, Joined, "A", true)
	emit(12, Left, "student-1", false)
	emit(13, Joined, "student-1", false)
	emit(14, Drawn, "A", true)
	emit(20, Restarted, "", false)
	emit(22, Joined, "A", true)
	emit(23, Ended, "", false)
	if a.duration != 10*time.Second || a.Elapsed["student-1"] != 8*time.Second || a.Elapsed["student-2"] != 4*time.Second || a.first["student-2"] != 1010 {
		t.Fatal(a)
	}
}
