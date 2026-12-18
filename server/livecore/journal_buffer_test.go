package livecore

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestJournalCoalescesAndFlushesAtOperationBoundary(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	core := Core{JournalDir: dir}
	defer core.Stop()
	key := Key{Lesson: "math", Epoch: "epoch"}
	r, err := core.Open(key, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	join(t, r, "student-1", "sid", false)
	var buffered int
	if err = r.do(func(st *state) error {
		st.emit(Event{Kind: Posted, Member: Member{User: "student-1"}, Text: "one"})
		st.emit(Event{Kind: Posted, Member: Member{User: "student-1"}, Text: "two"})
		buffered = st.log.buffer.Buffered()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if buffered == 0 {
		t.Fatal("events bypassed the journal write coalescer")
	}
	raw, err := os.ReadFile(journalPath(dir, key))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 3 {
		t.Fatalf("operation returned before its journal flush: %q", raw)
	}
	for _, line := range lines[len(lines)-2:] {
		var event Event
		if json.Unmarshal([]byte(line), &event) != nil || event.Kind != Posted {
			t.Fatalf("invalid flushed event: %s", line)
		}
	}
}
