package livecore

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeIVFPart writes a minimal structurally valid IVF (32-byte header plus
// frames of 10-byte payloads) — exactly what crash recovery must recognize.
func writeIVFPart(t *testing.T, path string, frames int, lastPts uint64) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	hdr := make([]byte, 32)
	copy(hdr[0:4], "DKIF")
	binary.LittleEndian.PutUint16(hdr[6:8], 32)
	binary.LittleEndian.PutUint16(hdr[10:12], 640)
	binary.LittleEndian.PutUint16(hdr[12:14], 360)
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(frames))
	if _, err := f.Write(hdr); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < frames; i++ {
		fh := make([]byte, 12)
		binary.LittleEndian.PutUint32(fh[0:4], 10)
		pts := lastPts
		if i != frames-1 && frames > 1 {
			pts = lastPts * uint64(i) / uint64(frames-1)
		}
		binary.LittleEndian.PutUint64(fh[4:12], pts)
		if _, err := f.Write(append(fh, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10)); err != nil {
			t.Fatal(err)
		}
	}
}

// writeOGGPart writes one minimal OggS page with the given final granule.
func writeOGGPart(t *testing.T, path string, granule uint64) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	page := make([]byte, 27+1) // header + one segtable byte
	copy(page[0:4], "OggS")
	binary.LittleEndian.PutUint64(page[6:14], granule)
	binary.LittleEndian.PutUint32(page[14:18], 1) // serial
	page[26] = 1                                  // one segment
	page[27] = 8                                  // segment length
	if _, err := f.Write(append(page, 1, 2, 3, 4, 5, 6, 7, 8)); err != nil {
		t.Fatal(err)
	}
}

func newSession(t *testing.T) (root, dir string) {
	t.Helper()
	root = t.TempDir()
	dir = filepath.Join(root, "epoch24charsmustbeok1234")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return root, dir
}

// Crash after the writer died mid-segment: a valid selected .part with a
// manifest open event (dead pid) must be finalized under the recovered
// track- name anchored at its real timeline position.
func TestRecoverSelectedSegment(t *testing.T) {
	root, dir := newSession(t)
	base := "1700000000000-4-rX92f"
	part := filepath.Join(dir, base+".ivf.part")
	writeIVFPart(t, part, 3, 180000) // 2s of media @90k
	mtime := time.Now().Add(-10 * time.Minute).Truncate(time.Millisecond)
	if err := os.Chtimes(part, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	if err := appendManifest(dir, manifestEvent{T: "open", File: base + ".ivf", Kind: 4, Selected: true}, false); err != nil {
		t.Fatal(err)
	}
	sum := RecoverMovies(root)
	if sum.Finalized != 1 || sum.Corrupt != 0 || sum.Skipped != 0 {
		t.Fatalf("summary = %+v", sum)
	}
	at := mtime.Add(-2 * time.Second).UnixMilli()
	end := mtime.UnixMilli()
	want := fmt.Sprintf("track-%013d-%013d-4-rX92f.ivf", end, at)
	if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
		t.Fatalf("recovered name missing: %v", err)
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatal(".part must be gone")
	}
	events := readManifest(dir)
	if len(events) != 2 || events[1].T != "recover" || !events[1].Degraded || events[1].Final != want {
		t.Fatalf("events = %+v", events)
	}
	if len(events[1].Sha256) != 64 {
		t.Fatal("recover event must record the hash")
	}
	// Idempotent: a second scan finds nothing.
	again := RecoverMovies(root)
	if again.Finalized+again.Corrupt+again.Skipped != 0 {
		t.Fatalf("second scan = %+v", again)
	}
}

// Structurally invalid bytes are parked as .corrupt — never deleted, never
// published as healthy media.
func TestRecoverCorruptParksBytes(t *testing.T) {
	root, dir := newSession(t)
	base := "1700000000000-4-bad001"
	part := filepath.Join(dir, base+".ivf.part")
	garbage := []byte("this is not a container at all, definitely corrupt")
	if err := os.WriteFile(part, garbage, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := appendManifest(dir, manifestEvent{T: "open", File: base + ".ivf", Kind: 4, Selected: true}, false); err != nil {
		t.Fatal(err)
	}
	sum := RecoverMovies(root)
	if sum.Corrupt != 1 || sum.Finalized != 0 {
		t.Fatalf("summary = %+v", sum)
	}
	corrupt := filepath.Join(dir, base+".ivf.corrupt")
	got, err := os.ReadFile(corrupt)
	if err != nil {
		t.Fatalf(".corrupt missing: %v", err)
	}
	if string(got) != string(garbage) {
		t.Fatal("corrupt bytes were altered — must be preserved")
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatal(".part must be gone")
	}
	events := readManifest(dir)
	if len(events) != 2 || events[1].T != "recover" || !events[1].Degraded || events[1].Reason == "" {
		t.Fatalf("events = %+v", events)
	}
}

// A legacy .part (no manifest — written by an older build) keeps its exact
// name: with no metadata the recovery must never shift timeline positions.
func TestRecoverLegacyKeepsName(t *testing.T) {
	root, dir := newSession(t)
	base := "1700000000000-4-legacy1"
	part := filepath.Join(dir, base+".ivf.part")
	writeIVFPart(t, part, 2, 90000)
	mtime := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	if err := os.Chtimes(part, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	sum := RecoverMovies(root)
	if sum.Finalized != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	if _, err := os.Stat(filepath.Join(dir, base+".ivf")); err != nil {
		t.Fatalf("legacy final name missing: %v", err)
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatal(".part must be gone")
	}
}

// Live writers are never touched: a manifest open event whose pid is alive,
// and a fresh manifest-less .part, are both skipped.
func TestRecoverSkipsLiveAndFresh(t *testing.T) {
	root, dir := newSession(t)
	live := "1700000000000-4-live01"
	if err := os.WriteFile(filepath.Join(dir, live+".ivf.part"), []byte("DKIF-partial-live-writer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := appendManifest(dir, manifestEvent{T: "open", File: live + ".ivf", Kind: 4, Pid: os.Getpid()}, false); err != nil {
		t.Fatal(err)
	}
	fresh := "1700000000000-4-fresh1"
	if err := os.WriteFile(filepath.Join(dir, fresh+".ivf.part"), []byte("DKIF-no-manifest-yet"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := RecoverMovies(root)
	if sum.Skipped != 2 || sum.Finalized != 0 || sum.Corrupt != 0 {
		t.Fatalf("summary = %+v", sum)
	}
	for _, n := range []string{live, fresh} {
		if _, err := os.Stat(filepath.Join(dir, n+".ivf.part")); err != nil {
			t.Fatalf("%s must remain untouched: %v", n, err)
		}
	}
}

// Audio recovery anchors the start from the Ogg granule (48 kHz).
func TestRecoverAudioGranule(t *testing.T) {
	root, dir := newSession(t)
	base := "1700000000000-2-voice1"
	part := filepath.Join(dir, base+".ogg.part")
	writeOGGPart(t, part, 96000) // 2s @48k
	mtime := time.Now().Add(-30 * time.Minute).Truncate(time.Millisecond)
	if err := os.Chtimes(part, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	if err := appendManifest(dir, manifestEvent{T: "open", File: base + ".ogg", Kind: 2, Selected: true}, false); err != nil {
		t.Fatal(err)
	}
	sum := RecoverMovies(root)
	if sum.Finalized != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	at := mtime.Add(-2 * time.Second).UnixMilli()
	want := fmt.Sprintf("track-%013d-%013d-2-voice1.ogg", mtime.UnixMilli(), at)
	if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
		t.Fatalf("audio recovered name missing (want %s): %v", want, err)
	}
}
