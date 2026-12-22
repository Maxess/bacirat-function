package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// connectionTracker keeps a wait group for every HTTP handler, including SSE
// and hijacked WebSocket handlers. Closing the tracker prevents new work while
// allowing the existing handlers to drain; Wait is therefore race-free with
// respect to Add.
type connectionTracker struct {
	mu        sync.Mutex
	accepting bool
	wg        sync.WaitGroup
}

func newConnectionTracker() *connectionTracker {
	return &connectionTracker{accepting: true}
}

func (t *connectionTracker) wrap(next http.Handler) http.Handler {
	if next == nil {
		next = http.DefaultServeMux
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.mu.Lock()
		if !t.accepting {
			t.mu.Unlock()
			http.Error(w, "server shutting down", http.StatusServiceUnavailable)
			return
		}
		t.wg.Add(1)
		t.mu.Unlock()
		defer t.wg.Done()
		next.ServeHTTP(w, r)
	})
}

func (t *connectionTracker) close() {
	t.mu.Lock()
	t.accepting = false
	t.mu.Unlock()
}

func (t *connectionTracker) wait(timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		t.wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// healthSocket is a private, per-process Unix HTTP endpoint. It is deliberately
// separate from the public HTTPS listener so Core and Worker readiness can be
// checked independently without exposing credentials or classroom data.
type healthSocket struct {
	path     string
	listener net.Listener
	server   *http.Server
	info     os.FileInfo
	done     chan struct{}
}

func listenHealthSocket(path string, handler http.Handler) (*healthSocket, error) {
	if path == "" {
		return nil, nil
	}
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("health socket path must be absolute")
	}
	path = filepath.Clean(path)
	dir := filepath.Dir(path)
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil || resolvedDir != dir {
		return nil, fmt.Errorf("health socket parent must not contain symlinks")
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("health socket parent must be a real directory")
	}
	dirStat, ok := dirInfo.Sys().(*syscall.Stat_t)
	if !ok || dirInfo.Mode().Perm()&022 != 0 || dirStat.Uid != 0 && int(dirStat.Uid) != os.Getuid() {
		return nil, fmt.Errorf("health socket parent must be private to root or the current user")
	}
	if old, err := os.Lstat(path); err == nil {
		if old.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("refusing to replace non-socket health path")
		}
		oldStat, ok := old.Sys().(*syscall.Stat_t)
		if !ok || old.Mode().Perm()&077 != 0 || oldStat.Uid != 0 && int(oldStat.Uid) != os.Getuid() {
			return nil, fmt.Errorf("refusing to replace an unsafe health socket")
		}
		probe, probeErr := net.DialTimeout("unix", path, 250*time.Millisecond)
		if probeErr == nil {
			_ = probe.Close()
			return nil, fmt.Errorf("health socket is already in use")
		}
		if !errors.Is(probeErr, syscall.ECONNREFUSED) && !errors.Is(probeErr, syscall.ENOENT) {
			return nil, fmt.Errorf("cannot safely replace health socket: %w", probeErr)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		listener.Close()
		os.Remove(path)
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		listener.Close()
		os.Remove(path)
		return nil, err
	}
	h := &healthSocket{path: path, listener: listener, info: info, done: make(chan struct{})}
	h.server = &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 2 * time.Second,
		IdleTimeout:       5 * time.Second,
	}
	go func() {
		defer close(h.done)
		_ = h.server.Serve(listener)
	}()
	return h, nil
}

func (h *healthSocket) Close() error {
	if h == nil {
		return nil
	}
	err := h.server.Close()
	<-h.done
	if current, statErr := os.Lstat(h.path); statErr == nil && current.Mode()&os.ModeSocket != 0 && os.SameFile(h.info, current) {
		if removeErr := os.Remove(h.path); err == nil {
			err = removeErr
		}
	}
	return err
}

func healthHandler(role string, healthy func() bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if healthy == nil || !healthy() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"role": role, "status": "unavailable"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"role": role, "status": "ok"})
	})
	return mux
}

// markProgress is a non-blocking heartbeat source for the watchdog. A busy
// job must not be able to fill the channel and block classroom or worker work.
func (p *portal) markProgress() {
	if p.progress == nil {
		return
	}
	select {
	case p.progress <- struct{}{}:
	default:
	}
}

// progressHeartbeat serializes the final heartbeat decision with stop. Once
// stop returns, no ticker in that watcher can emit another progress event.
type progressHeartbeat struct {
	mu      sync.Mutex
	stopped bool
}

func (h *progressHeartbeat) mark(ctx context.Context, p *portal) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped || ctx.Err() != nil {
		return
	}
	p.markProgress()
}

func (h *progressHeartbeat) stop() {
	h.mu.Lock()
	h.stopped = true
	h.mu.Unlock()
}

// runWithProgress keeps a bounded, context-aware blocking operation visible
// to the watchdog. It is intended for school HTTP calls with their own
// deadlines, not for an unbounded render or an arbitrary goroutine.
func (p *portal) runWithProgress(ctx context.Context, fn func()) {
	p.runWithProgressInterval(ctx, 5*time.Second, fn)
}

func (p *portal) runWithProgressInterval(ctx context.Context, interval time.Duration, fn func()) {
	if p.progress == nil || ctx == nil {
		fn()
		return
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	var heartbeat progressHeartbeat
	stopOnCancel := context.AfterFunc(ctx, heartbeat.stop)
	go func() {
		defer func() {
			stopOnCancel()
			heartbeat.stop()
			close(stopped)
		}()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				heartbeat.mark(ctx, p)
			}
		}
	}()
	defer func() {
		close(done)
		<-stopped
	}()
	fn()
}

// runWatchdog sends systemd watchdog notifications only while the supplied
// progress source is advancing. If progress stops, notifications stop too;
// systemd's WatchdogSec then provides the actual crash detection bound.
func runWatchdog(ctx context.Context, interval time.Duration, progress <-chan struct{}, send func()) {
	if interval <= 0 || send == nil {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastProgress := time.Now()
	var lastSent time.Time
	seenProgress := false
	sendIfDue := func(now time.Time) {
		if seenProgress && now.Sub(lastProgress) <= interval && now.Sub(lastSent) >= interval {
			send()
			lastSent = now
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-progress:
			lastProgress = time.Now()
			seenProgress = true
			sendIfDue(lastProgress)
		case <-ticker.C:
			sendIfDue(time.Now())
		}
	}
}
