package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestBotPostContextCancellation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
	}))
	defer func() {
		close(release)
		srv.Close()
	}()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		botPostContext(ctx, srv.URL, "application/json", bytes.NewBufferString(`{}`))
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("delivery request did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("delivery HTTP request ignored cancellation")
	}
}

func TestMediaDurationContextCancelsFFmpeg(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexec sleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := mediaDurationContext(ctx, "unused")
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled ffmpeg probe returned success")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ffmpeg probe ignored context cancellation")
	}
}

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
