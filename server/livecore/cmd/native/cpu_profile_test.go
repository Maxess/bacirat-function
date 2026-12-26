package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCPUProfileControllerStartStopIsPrivateAndIdempotent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profiles")
	p := &cpuProfileController{dir: dir}

	path, err := p.Start()
	if err != nil {
		t.Fatal(err)
	}
	if path == "" {
		t.Fatal("Start returned an empty path")
	}
	if again, err := p.Start(); err != nil || again != path {
		t.Fatalf("second Start = (%q, %v), want same active path", again, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Fatalf("profile mode = %04o, want 0600", got)
	}

	// Exercise the sampler so the profile contains actual CPU samples.
	deadline := time.Now().Add(150 * time.Millisecond)
	var work uint64
	for time.Now().Before(deadline) {
		work++
	}
	if work == 0 {
		t.Fatal("CPU sample loop did not run")
	}

	saved, err := p.Stop()
	if err != nil {
		t.Fatal(err)
	}
	if saved != path {
		t.Fatalf("Stop returned %q, want %q", saved, path)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() == 0 {
		t.Fatal("profile is empty")
	}
	if again, err := p.Stop(); err != nil || again != "" {
		t.Fatalf("second Stop = (%q, %v), want empty path", again, err)
	}
}

func TestCPUProfileControllerRejectsNonPrivateDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "wide")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	p := &cpuProfileController{dir: dir}
	if _, err := p.Start(); err == nil {
		t.Fatal("Start accepted a profile directory accessible to other users")
	}
}


// A stale auto-stop callback from a previous profile must never stop a new
// profile started immediately after a manual stop.
func TestCPUProfileControllerOldTimerCannotStopNewProfile(t *testing.T) {
	p := &cpuProfileController{dir: filepath.Join(t.TempDir(), "profiles")}
	if _, err := p.Start(); err != nil {
		t.Fatal(err)
	}
	oldGeneration := p.generation
	if _, err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	secondPath, err := p.Start()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.stopGeneration(oldGeneration); err != nil {
		t.Fatal(err)
	}
	if p.file == nil || p.path != secondPath {
		t.Fatal("stale auto-stop stopped the newer profile")
	}
	if _, err := p.Stop(); err != nil {
		t.Fatal(err)
	}
}
