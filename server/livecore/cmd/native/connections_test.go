package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestConnectionTrackerDrainsAndRejectsAfterClose(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	tracker := newConnectionTracker()
	handler := tracker.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	done := make(chan struct{})
	go func() {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/events", nil))
		close(done)
	}()
	<-started
	tracker.close()
	rejected := httptest.NewRecorder()
	handler.ServeHTTP(rejected, httptest.NewRequest(http.MethodGet, "/events", nil))
	if rejected.Code != http.StatusServiceUnavailable {
		t.Fatalf("new handler after close: %d", rejected.Code)
	}
	close(release)
	<-done
	if !tracker.wait(time.Second) {
		t.Fatal("drained handler did not finish")
	}
}

func TestHealthSocketCleanupAndUnsafePath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "core-health.sock")
	h, err := listenHealthSocket(path, healthHandler("core", func() bool { return true }))
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
	response, err := client.Get("http://localhost/healthz")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("health status: %d", response.StatusCode)
	}
	if second, err := listenHealthSocket(path, healthHandler("core", func() bool { return true })); err == nil {
		_ = second.Close()
		_ = h.Close()
		t.Fatal("replaced an actively served health socket")
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("health socket was not removed: %v", err)
	}

	regular := filepath.Join(dir, "regular")
	if err := os.WriteFile(regular, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := listenHealthSocket(regular, http.NotFoundHandler()); err == nil {
		t.Fatal("replaced a regular file with a health socket")
	}
	if raw, err := os.ReadFile(regular); err != nil || string(raw) != "keep" {
		t.Fatalf("unsafe path was changed: %q, %v", raw, err)
	}

	outside := t.TempDir()
	linkedParent := filepath.Join(t.TempDir(), "linked-parent")
	if err := os.Symlink(outside, linkedParent); err != nil {
		t.Fatal(err)
	}
	if _, err := listenHealthSocket(filepath.Join(linkedParent, "health.sock"), http.NotFoundHandler()); err == nil {
		t.Fatal("accepted a health socket below a symlinked parent")
	}

	unsafeParent := t.TempDir()
	if err := os.Chmod(unsafeParent, 0777); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(unsafeParent, 0700)
	if _, err := listenHealthSocket(filepath.Join(unsafeParent, "health.sock"), http.NotFoundHandler()); err == nil {
		t.Fatal("accepted a health socket below a world-writable parent")
	}
}

func TestWorkerLoopFailureIsolation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	otherStarted := make(chan struct{})
	started := time.Now()
	err := superviseWorkerLoops(ctx, []workerLoop{
		{"broken", func(context.Context) {}},
		{"other", func(ctx context.Context) {
			close(otherStarted)
			<-ctx.Done()
		}},
	}, nil)
	<-otherStarted
	if err == nil || time.Since(started) >= 2*time.Second {
		t.Fatalf("worker failure was not isolated and bounded: %v", err)
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	normalStarted := make(chan struct{})
	go func() {
		<-normalStarted
		cancel2()
	}()
	err = superviseWorkerLoops(ctx2, []workerLoop{{"normal", func(ctx context.Context) {
		close(normalStarted)
		<-ctx.Done()
	}}}, nil)
	if err != nil {
		t.Fatalf("normal cancellation returned a failure: %v", err)
	}
}

func TestWorkerLoopPanicIsFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := superviseWorkerLoops(ctx, []workerLoop{{"panic", func(context.Context) { panic("fixture") }}}, nil)
	if err == nil {
		t.Fatal("panic was not reported as a worker failure")
	}
}

func TestWorkerLoopDrainTimeoutStartsAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- superviseWorkerLoopsWithTimeout(ctx, []workerLoop{{"stuck", func(context.Context) {
			close(started)
			<-release
			close(finished)
		}}}, nil, 20*time.Millisecond)
	}()
	<-started
	// A healthy worker must remain alive beyond the drain deadline. The old
	// implementation cancelled it here and made systemd restart every 30 s.
	select {
	case err := <-done:
		t.Fatalf("worker was cancelled while still healthy: %v", err)
	case <-time.After(60 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("ignored cancellation did not produce a drain timeout")
		}
	case <-time.After(time.Second):
		t.Fatal("drain deadline did not fire after cancellation")
	}
	close(release)
	<-finished
}

func TestWorkerLoopDrainTimeoutAllowsCleanShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- superviseWorkerLoopsWithTimeout(ctx, []workerLoop{{"healthy", func(ctx context.Context) {
			close(started)
			<-ctx.Done()
		}}}, nil, 20*time.Millisecond)
	}()
	<-started
	time.Sleep(60 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("healthy loop stopped before cancellation: %v", err)
	default:
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("clean shutdown failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("healthy loop did not drain")
	}
}

func TestRunWithProgressHeartbeatsDuringBoundedWork(t *testing.T) {
	p := &portal{progress: make(chan struct{}, 1)}
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		p.runWithProgressInterval(context.Background(), 20*time.Millisecond, func() { <-release })
		close(done)
	}()
	for i := 0; i < 3; i++ {
		select {
		case <-p.progress:
		case <-time.After(time.Second):
			close(release)
			t.Fatal("bounded work did not emit progress")
		}
	}
	close(release)
	<-done
}

func TestRunWithProgressStopsAtContextCancellation(t *testing.T) {
	p := &portal{progress: make(chan struct{}, 32)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		p.runWithProgressInterval(ctx, 20*time.Millisecond, func() {
			time.Sleep(50 * time.Millisecond)
			cancel()
		})
		close(done)
	}()
	<-done
	for {
		select {
		case <-p.progress:
			continue
		default:
			goto drained
		}
	}

drained:
	select {
	case <-p.progress:
		t.Fatal("heartbeat emitted after bounded work was cancelled")
	case <-time.After(60 * time.Millisecond):
	}
}

func TestProgressWatchdogStopsWhenProgressStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	progress := make(chan struct{}, 4)
	var sent atomic.Int32
	done := make(chan struct{})
	go func() {
		runWatchdog(ctx, 20*time.Millisecond, progress, func() { sent.Add(1) })
		close(done)
	}()
	progress <- struct{}{}
	time.Sleep(55 * time.Millisecond)
	withProgress := sent.Load()
	if withProgress == 0 {
		t.Fatal("watchdog did not report progress")
	}
	time.Sleep(70 * time.Millisecond)
	if got := sent.Load(); got != withProgress {
		t.Fatalf("watchdog continued without progress: before=%d after=%d", withProgress, got)
	}
	cancel()
	<-done
}

func TestNotifySystemdDatagram(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notify.sock")
	address, err := net.ResolveUnixAddr("unixgram", path)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUnixgram("unixgram", address)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("NOTIFY_SOCKET", path)
	if err := notifySystemd("READY=1", "STATUS=core ready"); err != nil {
		t.Fatal(err)
	}
	_ = listener.SetReadDeadline(time.Now().Add(time.Second))
	buffer := make([]byte, 256)
	n, _, err := listener.ReadFromUnix(buffer)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(buffer[:n]); got != "READY=1\nSTATUS=core ready" {
		t.Fatalf("notify payload: %q", got)
	}
}

func TestHealthHandlerIndependentRoles(t *testing.T) {
	for _, role := range []string{"core", "worker"} {
		recorder := httptest.NewRecorder()
		healthHandler(role, func() bool { return false }).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if recorder.Code != http.StatusServiceUnavailable || fmt.Sprint(recorder.Body.String()) == "" {
			t.Fatalf("%s health response: %d %s", role, recorder.Code, recorder.Body.String())
		}
	}
}
