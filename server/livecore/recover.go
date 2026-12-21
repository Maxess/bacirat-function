package livecore

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// RecoverSummary counts what crash recovery found across all sessions.
type RecoverSummary struct {
	Finalized int      // valid .part → published under its recovered final name
	Corrupt   int      // .part failed validation → parked as .corrupt (bytes kept)
	Skipped   int      // live writer or too-recent/unknown: left untouched
	Files     []string // paths of every touched segment
}

// RecoverMovies scans every session directory under root for interrupted
// captures (.part). Deterministic and idempotent — safe to call from both
// core and worker at boot, and safe to call twice: it never deletes bytes,
// never touches a live writer's files (pid liveness from the manifest open
// event, freshness heuristic for legacy files), and every outcome is logged
// into manifest.jsonl so a partial reconstruction is always identified.
func RecoverMovies(root string) RecoverSummary {
	var sum RecoverSummary
	dirs, err := os.ReadDir(root)
	if err != nil {
		return sum
	}
	for _, d := range dirs {
		if d.IsDir() {
			recoverSession(filepath.Join(root, d.Name()), &sum)
		}
	}
	return sum
}

func recoverSession(dir string, sum *RecoverSummary) {
	events := readManifest(dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".part") {
			continue
		}
		base := strings.TrimSuffix(name, ".part")
		part := filepath.Join(dir, name)
		ev, known := manifestOpen(events, base)
		if known && ev.Pid > 0 && processAlive(ev.Pid) {
			sum.Skipped++ // a live writer still owns this segment
			continue
		}
		info, ierr := e.Info()
		if !known && ierr == nil && time.Since(info.ModTime()) < 5*time.Minute {
			sum.Skipped++ // no manifest, too fresh to judge provenance
			continue
		}
		audio := strings.HasSuffix(name, ".ogg.part")
		if known {
			audio = ev.Kind == 2
		}
		size, sha, verr := hashAndVerify(part, audio)
		if verr != nil {
			// Explicitly identified, never deleted: park the bytes.
			corrupt := filepath.Join(dir, base+".corrupt")
			if err := os.Rename(part, corrupt); err != nil {
				continue
			}
			syncDir(dir)
			_ = appendManifest(dir, manifestEvent{
				T: "recover", File: base, Final: base + ".corrupt",
				Degraded: true, Reason: verr.Error(), Bytes: size,
			}, true)
			sum.Corrupt++
			sum.Files = append(sum.Files, corrupt)
			continue
		}
		final := recoverFinalName(dir, base, part, ev, known, audio)
		if err := os.Rename(part, final); err != nil {
			continue // someone else already recovered it — idempotent
		}
		syncDir(dir)
		_ = appendManifest(dir, manifestEvent{
			T: "recover", File: base, Final: filepath.Base(final),
			Degraded: true, Bytes: size, Sha256: sha, Selected: known && ev.Selected,
			Reason: "crash recovery", OpenAt: ev.OpenAt,
		}, true)
		sum.Finalized++
		sum.Files = append(sum.Files, final)
	}
}

// recoverFinalName re-derives the name the finalizer WOULD have produced:
// media duration (container walk) anchors the start, the file's mtime is the
// last write (crash instant), so the segment lands at its real timeline
// position. Legacy files without a manifest keep their original name —
// never shifted on unknown metadata.
func recoverFinalName(dir, base, part string, ev manifestEvent, known, audio bool) string {
	if !known {
		return filepath.Join(dir, base)
	}
	dur := mediaDuration(part, audio)
	var mtime time.Time
	if info, err := os.Stat(part); err == nil {
		mtime = info.ModTime()
	} else {
		mtime = time.Now()
	}
	at := mtime.Add(-dur).UnixMilli()
	end := mtime.UnixMilli()
	parts := strings.SplitN(base, "-", 3)
	if len(parts) != 3 {
		return filepath.Join(dir, base) // defensive: unknown shape
	}
	source, rnd := parts[1], parts[2]
	final := fmt.Sprintf("%013d-%s-%s", at, source, rnd)
	if ev.Selected {
		final = fmt.Sprintf("track-%013d-%s", end, final)
	}
	return filepath.Join(dir, final)
}

// mediaDuration reads the container's last timestamp — no decoding.
func mediaDuration(path string, audio bool) time.Duration {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0
	}
	last, _, err := walkContainer(f, st.Size(), audio)
	if err != nil {
		return 0
	}
	if audio {
		return time.Duration(last) * time.Second / 48000
	}
	return time.Duration(last) * time.Second / 90000
}

// processAlive reports whether a pid exists (EPERM = exists, not ours).
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
