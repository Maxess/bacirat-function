package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Films past the bots' 50 MB ceiling are cut into parts that each fit
// under it with a stream copy — no re-encode — and every part opens
// cleanly on its keyframe-aligned start.
func TestSplitFilm(t *testing.T) {
	if _, e := exec.LookPath("ffmpeg"); e != nil {
		t.Skip("FFmpeg required")
	}
	d := t.TempDir()
	film := filepath.Join(d, "film.mp4")
	out, e := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi",
		"-i", "testsrc=duration=45:size=320x240:rate=15", "-f", "lavfi", "-i", "sine=duration=45",
		"-c:v", "libx264", "-g", "15", "-b:v", "700k", "-c:a", "aac", "-b:a", "80k", film).CombinedOutput()
	if e != nil {
		t.Fatal(string(out), e)
	}
	st, e := os.Stat(film)
	if e != nil {
		t.Fatal(e)
	}
	const limit = 800000
	if st.Size() <= limit {
		t.Fatalf("fixture is only %d bytes — it would never be split", st.Size())
	}
	parts, cleanup, e := splitFilm(film, limit)
	if e != nil {
		t.Fatal(e)
	}
	defer cleanup()
	if len(parts) < 2 {
		t.Fatalf("parts = %d, want the film cut in two", len(parts))
	}
	for i, part := range parts {
		pst, e := os.Stat(part)
		if e != nil {
			t.Fatal(e)
		}
		if pst.Size() > limit {
			t.Fatalf("part %d is %d bytes, over the %d limit", i+1, pst.Size(), limit)
		}
		if b, e := exec.Command("ffmpeg", "-v", "error", "-i", part, "-f", "null", "-").CombinedOutput(); e != nil {
			t.Fatalf("part %d does not open: %v %s", i+1, e, b)
		}
	}
	// mediaDuration must read the container itself — the probe the
	// split sizing depends on.
	if dur, e := mediaDuration(film); e != nil || dur < 44 || dur > 46 {
		t.Fatalf("duration = %v, %v", dur, e)
	}
}
