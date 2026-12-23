package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// notifySystemd sends a datagram to systemd's notify socket. The socket may be
// filesystem-backed or Linux abstract (a leading @). No notification is attempted
// for ordinary manual runs, which do not set NOTIFY_SOCKET.
func notifySystemd(fields ...string) error {
	address := os.Getenv("NOTIFY_SOCKET")
	if address == "" {
		return nil
	}
	if strings.ContainsAny(address, "\x00\r\n") || address[0] != '@' && !filepath.IsAbs(address) {
		return fmt.Errorf("invalid NOTIFY_SOCKET")
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: address, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err = io.WriteString(conn, strings.Join(fields, "\n"))
	return err
}

func notifyReady(role string) error {
	return notifySystemd("READY=1", "STATUS="+role+" ready")
}
func notifyWatchdog(role string) error {
	return notifySystemd("WATCHDOG=1", "STATUS="+role+" progressing")
}
func notifyStopping(role string) {
	_ = notifySystemd("STOPPING=1", "STATUS="+role+" stopping")
}

// runCoreServer owns the listening socket and the complete shutdown sequence.
// In particular, http.Server.Shutdown does not wait for hijacked WebSockets;
// the connection tracker and Gateway.Stop therefore both participate in the
// bounded drain instead of assuming that closing the HTTPS listener is enough.
func runCoreServer(ctx context.Context, srv *http.Server, listenAddress string, proxy bool, healthPath string, progress <-chan struct{}, watchdogInterval time.Duration, stopGateway func()) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if proxy {
		listenAddress = "127.0.0.1:7896"
	}
	srv.Addr = listenAddress
	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		return err
	}
	serve := func() error { return srv.Serve(listener) }
	if !proxy {
		certificate, certErr := tls.LoadX509KeyPair("cert.pem", "key.pem")
		if certErr != nil {
			listener.Close()
			return certErr
		}
		tlsConfig := srv.TLSConfig
		if tlsConfig == nil {
			tlsConfig = &tls.Config{}
		} else {
			tlsConfig = tlsConfig.Clone()
		}
		tlsConfig.Certificates = []tls.Certificate{certificate}
		tlsConfig.MinVersion = tls.VersionTLS12
		srv.TLSConfig = tlsConfig
		// ServeTLS retains net/http's HTTP/2 setup and ALPN defaults.
		serve = func() error { return srv.ServeTLS(listener, "", "") }
	}
	defer listener.Close()
	tracker := newConnectionTracker()
	srv.Handler = tracker.wrap(srv.Handler)
	health, err := listenHealthSocket(healthPath, healthHandler("core", func() bool { return runCtx.Err() == nil }))
	if err != nil {
		return err
	}
	defer health.Close()

	stopDone := make(chan struct{})
	var stopOnce sync.Once
	requestStop := func() {
		stopOnce.Do(func() {
			go func() {
				if stopGateway != nil {
					stopGateway()
				}
				close(stopDone)
			}()
		})
	}
	defer requestStop()
	if err := notifyReady("core"); err != nil {
		return err
	}
	defer notifyStopping("core")
	watchdogDone := make(chan struct{})
	go func() {
		defer close(watchdogDone)
		runWatchdog(runCtx, watchdogInterval, progress, func() { _ = notifyWatchdog("core") })
	}()

	serveDone := make(chan error, 1)
	go func() { serveDone <- serve() }()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-runCtx.Done()
		tracker.close()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = srv.Shutdown(shutdownCtx)
		shutdownCancel()
		requestStop()
		timer := time.NewTimer(10 * time.Second)
		select {
		case <-stopDone:
		case <-timer.C:
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		if !tracker.wait(15 * time.Second) {
			_ = srv.Close()
		}
	}()

	serveErr := <-serveDone
	cancel()
	<-shutdownDone
	<-watchdogDone
	if ctx.Err() != nil && (serveErr == nil || errors.Is(serveErr, http.ErrServerClosed)) {
		return nil
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		return nil
	}
	return serveErr
}

// workerLoop is the unit supervised by the Worker process. A loop that returns
// without cancellation is a failure, not a reason to leave the other loops
// running with a partially healthy worker.
type workerLoop struct {
	name string
	fn   func(context.Context)
}

func superviseWorkerLoops(ctx context.Context, loops []workerLoop, progress func()) error {
	return superviseWorkerLoopsWithTimeout(ctx, loops, progress, 0)
}

// superviseWorkerLoopsWithTimeout cancels all loops when one fails or the
// parent is cancelled. The optional timeout is a *drain* deadline: it starts
// only after cancellation, never while healthy loops are doing their work.
// A zero timeout preserves the synchronous helper used by tests.
func superviseWorkerLoopsWithTimeout(ctx context.Context, loops []workerLoop, progress func(), timeout time.Duration) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failure error
	fail := func(err error) {
		mu.Lock()
		if failure == nil {
			failure = err
		}
		mu.Unlock()
		cancel()
	}
	for _, loop := range loops {
		wg.Add(1)
		go func(loop workerLoop) {
			defer wg.Done()
			returned := false
			defer func() {
				if recovered := recover(); recovered != nil {
					fail(fmt.Errorf("worker %s panic: %v", loop.name, recovered))
				} else if !returned && runCtx.Err() == nil {
					// Goexit also runs defers without returning from loop.fn.
					fail(fmt.Errorf("worker %s loop exited unexpectedly", loop.name))
				}
			}()
			if progress != nil {
				progress()
			}
			loop.fn(runCtx)
			returned = true
			if runCtx.Err() == nil {
				fail(fmt.Errorf("worker %s loop exited unexpectedly", loop.name))
			}
		}(loop)
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	result := func() error {
		mu.Lock()
		defer mu.Unlock()
		return failure
	}
	if timeout <= 0 {
		<-done
		return result()
	}
	// A healthy worker is long-lived. Waiting on a timer here would cancel a
	// render after 30 seconds and make systemd restart the whole worker.
	// Start the deadline only once a loop failed or the parent was cancelled.
	select {
	case <-done:
		return result()
	case <-runCtx.Done():
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return result()
	case <-timer.C:
		cancel()
		return fmt.Errorf("worker loops did not drain within %s", timeout)
	}
}
