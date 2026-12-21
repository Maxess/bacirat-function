package livecore

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Recording manifest: one append-only `manifest.jsonl` per session directory,
// written with single O_APPEND writes (atomic on POSIX for the sizes we use).
// It carries what a filename alone cannot: creation metadata (selected flag,
// SSRC/clock/codec), overflow/discontinuity events, and the close record
// (final name, size, sha256, drops, latency). Recovery and render
// pre-validation read it; a torn final line is skipped (idempotent reader).
// Crash-safe by construction: no rewrite, no truncate, never deleted.
const manifestName = "manifest.jsonl"

type manifestEvent struct {
	V    int    `json:"v"`
	T    string `json:"t"`  // open | overflow | discontinuity | empty | writefail | close | recover
	At   int64  `json:"at"` // unix ms
	File string `json:"file,omitempty"`

	// open
	Kind   int    `json:"kind,omitempty"`
	Ssrc   uint32 `json:"ssrc,omitempty"`
	Source int    `json:"source,omitempty"`
	Pid    int    `json:"pid,omitempty"`

	// close / recover
	Final       string `json:"final,omitempty"`
	Bytes       int64  `json:"bytes,omitempty"`
	Sha256      string `json:"sha256,omitempty"`
	Pkts        int64  `json:"pkts,omitempty"`
	DurMs       int64  `json:"dur_ms,omitempty"`
	Selected    bool   `json:"selected,omitempty"`
	Degraded    bool   `json:"degraded,omitempty"`
	Reason      string `json:"reason,omitempty"`
	AudioDrops  int64  `json:"audio_drops,omitempty"`
	VideoDrops  int64  `json:"video_drops,omitempty"`
	ForcedDrops int64  `json:"forced_drops,omitempty"`
	AgeMaxUs    int64  `json:"age_max_us,omitempty"`
	WriteMaxUs  int64  `json:"write_max_us,omitempty"`
	SyncMaxUs   int64  `json:"sync_max_us,omitempty"`
	FlushMs     int64  `json:"flush_ms,omitempty"`
	FinalizeMs  int64  `json:"finalize_ms,omitempty"`
	Reanchors   int64  `json:"reanchors,omitempty"`
	Disconts    int64  `json:"disconts,omitempty"`
	OpenAt      int64  `json:"open_at,omitempty"` // unix ms of the segment's clock start
}

// appendManifest writes one event line. sync=true fsyncs (close/recover events);
// routine events ride the OS (a lost line only costs metadata we can rebuild).
func appendManifest(dir string, ev manifestEvent, sync bool) error {
	ev.V = 1
	if ev.At == 0 {
		ev.At = time.Now().UnixMilli()
	}
	b, err := json.Marshal(&ev)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	f, err := os.OpenFile(filepath.Join(dir, manifestName), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err == nil && sync {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// readManifest loads the events of one session dir. A torn trailing line is
// dropped; unreadable/corrupt lines are skipped (recover relies on this).
func readManifest(dir string) []manifestEvent {
	f, err := os.Open(filepath.Join(dir, manifestName))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []manifestEvent
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev manifestEvent
		if json.Unmarshal([]byte(line), &ev) == nil && ev.T != "" {
			out = append(out, ev)
		}
	}
	return out
}

// ManifestCloseBytes returns final-name → byte size for every intact close
// event — the integrity ledger render pre-validation checks its inputs
// against. Degraded/recovered segments are intentionally absent (they are
// identified by their recover events instead).
func ManifestCloseBytes(dir string) map[string]int64 {
	out := map[string]int64{}
	for _, ev := range readManifest(dir) {
		if ev.T == "close" && ev.Final != "" && ev.Bytes > 0 && !ev.Degraded {
			out[ev.Final] = ev.Bytes
		}
	}
	return out
}

// manifestOpen finds the open event for a temp base name (without .part).
func manifestOpen(events []manifestEvent, base string) (manifestEvent, bool) {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].T == "open" && events[i].File == base {
			return events[i], true
		}
	}
	return manifestEvent{}, false
}
