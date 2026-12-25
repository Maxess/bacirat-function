package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"sync"
	"time"
)

// cpuProfileController writes opt-in profiles under a private service-state
// directory. It exposes no network endpoint and automatically stops after
// 90 seconds so a forgotten diagnostic cannot profile indefinitely.
type cpuProfileController struct {
	mu    sync.Mutex
	dir   string
	file  *os.File
	path  string
	timer *time.Timer
}

func (p *cpuProfileController) Start() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.file != nil {
		return p.path, nil
	}
	if p.dir == "" {
		return "", fmt.Errorf("CPU profile directory is not configured")
	}
	if err := os.MkdirAll(p.dir, 0700); err != nil {
		return "", fmt.Errorf("create CPU profile directory: %w", err)
	}
	info, err := os.Lstat(p.dir)
	if err != nil {
		return "", fmt.Errorf("inspect CPU profile directory: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return "", fmt.Errorf("CPU profile directory must be a private, non-symlink directory (0700)")
	}
	name := "cpu-" + time.Now().UTC().Format("20060102T150405.000000000Z") + fmt.Sprintf("-%d.pprof", os.Getpid())
	path := filepath.Join(p.dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", fmt.Errorf("create CPU profile: %w", err)
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("start CPU profile: %w", err)
	}
	p.file = f
	p.path = path
	p.timer = time.AfterFunc(90*time.Second, func() {
		if saved, err := p.Stop(); err != nil {
			fmt.Fprintf(os.Stderr, "CPU profile auto-stop failed: %v\n", err)
		} else if saved != "" {
			fmt.Fprintf(os.Stderr, "CPU profile auto-stopped after 90 seconds: %s\n", saved)
		}
	})
	return path, nil
}

func (p *cpuProfileController) Stop() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.file == nil {
		return "", nil
	}
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	pprof.StopCPUProfile()
	path := p.path
	file := p.file
	p.file = nil
	p.path = ""
	if err := file.Close(); err != nil {
		return path, fmt.Errorf("close CPU profile: %w", err)
	}
	return path, nil
}
