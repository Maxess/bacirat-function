package livecore

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pion/rtp"
)

// Append-only events survive restarts; a torn trailing line is skipped.
func TestManifestAppendAndTornLine(t *testing.T) {
	dir := t.TempDir()
	if err := appendManifest(dir, manifestEvent{T: "open", File: "a", Kind: 4, Pid: 7}, false); err != nil {
		t.Fatal(err)
	}
	if err := appendManifest(dir, manifestEvent{T: "overflow", File: "a", VideoDrops: 3}, false); err != nil {
		t.Fatal(err)
	}
	if err := appendManifest(dir, manifestEvent{T: "close", File: "a", Final: "b", Bytes: 9, Sha256: "cc"}, true); err != nil {
		t.Fatal(err)
	}
	// Simulate a crash mid-append: a partial line with no newline.
	f, err := os.OpenFile(filepath.Join(dir, manifestName), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"v":1,"t":"clos`)
	_ = f.Close()

	events := readManifest(dir)
	if len(events) != 3 {
		t.Fatalf("events = %d, want 3 (torn line skipped)", len(events))
	}
	if events[0].T != "open" || events[0].Pid != 7 || events[2].Sha256 != "cc" {
		t.Fatalf("events = %+v", events)
	}
	ev, ok := manifestOpen(events, "a")
	if !ok || ev.Kind != 4 {
		t.Fatalf("open lookup = %+v %v", ev, ok)
	}
	got := ManifestCloseBytes(dir)
	if got["b"] != 9 {
		t.Fatalf("close bytes = %v", got)
	}
	// Degraded closes are identified, not part of the integrity ledger.
	if err := appendManifest(dir, manifestEvent{T: "close", File: "c", Final: "d", Bytes: 5, Degraded: true}, true); err != nil {
		t.Fatal(err)
	}
	if _, present := ManifestCloseBytes(dir)["d"]; present {
		t.Fatal("degraded close must not enter the ledger")
	}
}

// The close event of a finished segment carries the fields recovery and
// monitoring rely on (hash, drops, latency, discontinuities).
func TestSegmentWritesManifest(t *testing.T) {
	c := Capture{Room: Key{"pion:lab", "m1"}, Directory: t.TempDir()}
	l := &link{source: ScreenSound}
	q := c.start(c.Room, l, false)
	if q == nil {
		t.Fatal("no queue")
	}
	for i := 1; i <= 4; i++ {
		p := &rtp.Packet{Header: rtp.Header{Timestamp: uint32(i * 960), SequenceNumber: uint16(i)}, Payload: []byte{0xf8, 0xff, 0xfe}}
		q.push(arrival{at: time.Now(), p: p})
	}
	q.Close()
	var events []manifestEvent
	for i := 0; i < 100; i++ {
		events = readManifest(c.Directory)
		if len(events) == 2 && events[1].T == "close" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(events) != 2 || events[0].T != "open" || events[1].T != "close" {
		t.Fatalf("events = %+v", events)
	}
	cl := events[1]
	if len(cl.Sha256) != 64 || cl.Bytes <= 0 || cl.Final == "" || cl.Selected {
		t.Fatalf("close = %+v", cl)
	}
	if cl.Pkts != 4 {
		t.Fatalf("pkts = %d", cl.Pkts)
	}
	if _, err := os.Stat(filepath.Join(c.Directory, cl.Final)); err != nil {
		t.Fatal(err)
	}
	if events[0].Pid != os.Getpid() {
		t.Fatalf("open pid = %d", events[0].Pid)
	}
}
