package main

import (
	"baci/livecore"
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

// workerOptions carries exactly what the deferred-job half of the binary
// needs: the shared SQLite file, the brand title, origin and school bridge.
// It has no listener or TLS material; its Gateway is only a journal reader.
type workerOptions struct {
	db               *sql.DB
	title            string
	origin           string
	bridge           bridge
	healthSocket     string
	watchdogInterval time.Duration
}

// workerID identifies this process in films.owner so a crashed or stalled
// worker's leases can be attributed and reclaimed by any other instance.
var workerID = func() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "local"
	}
	return fmt.Sprintf("%s:%d", host, os.Getpid())
}()

// runWorker executes the four deferred loops and blocks until SIGINT/SIGTERM
// drains them. Shutdown contract: loops stop between jobs; an active render
// is cancelled through its context and stays state='working' with a live
// lease, so any worker (including the next start) reclaims it after the
// lease expires — never a duplicate, never a silently lost job.
func runWorker(opts workerOptions) error {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	return runWorkerContext(ctx, opts)
}

// newWorkerPortal builds the deferred-job portal with a read-only view of the
// core's durable journal. In particular, attendance cannot succeed with a nil
// gateway merely because the worker has no Pion listener of its own.
func newWorkerPortal(opts workerOptions) (*portal, error) {
	if opts.db == nil {
		return nil, fmt.Errorf("worker database is required")
	}
	// Attendance and report archiving read the same durable journal as the
	// core. The worker deliberately does not configure Pion or open a listener;
	// this Gateway is only a read-only journal/report reader for deferred jobs.
	if err := os.MkdirAll("journal", 0700); err != nil {
		return nil, err
	}
	g := livecore.NewGateway(opts.origin, "journal")
	g.Movies = "movies"
	return &portal{
		db:           opts.db,
		g:            g,
		title:        opts.title,
		schoolBridge: opts.bridge,
		lessonDir:    "lessons",
		resourceDir:  "resources",
		jobs:         make(chan struct{}, 2),
		progress:     make(chan struct{}, 1),
	}, nil
}

func runWorkerContext(ctx context.Context, opts workerOptions) error {
	if opts.db == nil {
		return fmt.Errorf("worker database is required")
	}
	if err := os.MkdirAll("movies", 0700); err != nil {
		return err
	}
	// Crash recovery scan before any loop claims work: idempotent, and a
	// concurrent core run only skips live writers (pid liveness).
	if sum := livecore.RecoverMovies("movies"); sum.Finalized+sum.Corrupt > 0 {
		log.Printf("recovery: %d finalized, %d corrupt, %d skipped", sum.Finalized, sum.Corrupt, sum.Skipped)
	}
	if err := os.MkdirAll("lessons", 0700); err != nil {
		return err
	}
	if err := os.MkdirAll("resources", 0700); err != nil {
		return err
	}
	p, err := newWorkerPortal(opts)
	if err != nil {
		return err
	}
	defer p.g.Stop()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	health, err := listenHealthSocket(opts.healthSocket, healthHandler("worker", func() bool { return runCtx.Err() == nil }))
	if err != nil {
		return err
	}
	defer health.Close()
	loops := []workerLoop{
		{"film", p.filmLoop},
		{"delivery", p.deliveryLoop},
		{"attendance", p.attendanceLoop},
		{"sweep", p.keepSweep},
	}
	watchdogDone := make(chan struct{})
	go func() {
		defer close(watchdogDone)
		runWatchdog(runCtx, opts.watchdogInterval, p.progress, func() { _ = notifyWatchdog("worker") })
	}()
	if err := notifyReady("worker"); err != nil {
		cancel()
		<-watchdogDone
		return err
	}
	failure := superviseWorkerLoopsWithTimeout(runCtx, loops, p.markProgress, 30*time.Second)
	cancel()
	<-watchdogDone
	notifyStopping("worker")
	log.Printf("worker %s drained and exiting", workerID)
	return failure
}

const (
	// The native units use a ten-second watchdog notification interval and a
	// thirty-second WatchdogSec. Renew well inside that interval; a healthy
	// render must not depend on the 120-second lease expiring first.
	renderLeaseRenewInterval   = 5 * time.Second
	deliveryLeaseRenewInterval = 5 * time.Second
	leaseRenewTimeout          = 2 * time.Second
)

// renewLease is the render heartbeat: it extends the claim and doubles as
// the cross-process stop signal. Zero rows means another actor changed the
// job (admin stop, retry, or a different worker's reclaim) — the caller
// must cancel its render immediately.
func (p *portal) renewLease(id string) bool {
	return p.renewLeaseContext(context.Background(), id)
}

func (p *portal) renewLeaseContext(ctx context.Context, id string) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	res, e := p.db.ExecContext(ctx, `UPDATE films SET lease_until=unixepoch()+120 WHERE epoch=? AND state='working' AND owner=?`, id, workerID)
	if e != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// renewDeliveryLeaseContext extends only this worker's live delivery fence.
// A zero-row result is a stop signal, just like render lease loss: the send
// must be cancelled and must not be allowed to confirm or overwrite another
// worker's claim.
func (p *portal) renewDeliveryLeaseContext(ctx context.Context, id string) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	res, e := p.db.ExecContext(ctx, `UPDATE films SET lease_until=unixepoch()+900 WHERE epoch=? AND state='ready' AND delivery='در ارسال' AND owner=?`, id, workerID)
	if e != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// stopDeliveryWatch keeps a long, cancellable delivery alive without
// fabricating progress after its fence has been lost. Each heartbeat follows
// a successful owner-guarded lease renewal.
func (p *portal) stopDeliveryWatch(ctx context.Context, id string, cancel context.CancelFunc) func() {
	return p.stopDeliveryWatchInterval(ctx, id, cancel, deliveryLeaseRenewInterval)
}

func (p *portal) stopDeliveryWatchInterval(ctx context.Context, id string, cancel context.CancelFunc, interval time.Duration) func() {
	if ctx == nil {
		ctx = context.Background()
	}
	if interval <= 0 {
		interval = deliveryLeaseRenewInterval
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
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				renewCtx, renewCancel := context.WithTimeout(ctx, leaseRenewTimeout)
				renewed := p.renewDeliveryLeaseContext(renewCtx, id)
				renewCancel()
				if !renewed {
					heartbeat.stop()
					if cancel != nil {
						cancel()
					}
					return
				}
				heartbeat.mark(ctx, p)
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			<-stopped
		})
	}
}

// claimFilm atomically takes a render job. The plain INSERT wins fresh
// jobs; the ON CONFLICT branch reclaims only expired working leases below
// the attempt bound, so two workers can never render the same epoch and a
// crash-looping job is parked as 'failed' with a diagnostic instead of
// spinning forever.
func (p *portal) claimFilm(id string) bool {
	res, e := p.db.Exec(`INSERT INTO films(epoch,state,owner,lease_until,attempts) VALUES(?,'working',?,unixepoch()+120,1)
		ON CONFLICT(epoch) DO UPDATE SET owner=excluded.owner, lease_until=excluded.lease_until,
			attempts=films.attempts+1, state='working'
		WHERE films.state='working' AND films.lease_until<=unixepoch() AND films.attempts<3`, id, workerID)
	if e != nil {
		return false
	}
	if n, _ := res.RowsAffected(); n == 1 {
		p.markProgress()
		return true
	}
	// Not claimable: distinguish "attempt bound reached" from "another
	// state owns the row" (failed/stopped/ready are pending an explicit
	// admin action, exactly like the pre-split queue).
	p.db.Exec(`UPDATE films SET state='failed', last_error='render lease expired repeatedly' WHERE epoch=? AND state='working' AND lease_until<=unixepoch() AND attempts>=3`, id)
	return false
}

// stopRenderWatch renews the lease while encodeNext renders and cancels the
// render the moment renewal fails or the process is shutting down. Only a
// successful renewal emits watchdog progress: a lost lease or a database
// failure therefore stops both the render and its heartbeat instead of
// masking the failure. The finish function also waits for the watcher, so a
// late renewal cannot race with the render's final state update.
func (p *portal) stopRenderWatch(ctx context.Context, id string, cancel context.CancelFunc) func() {
	return p.stopRenderWatchInterval(ctx, id, cancel, renderLeaseRenewInterval)
}

func (p *portal) stopRenderWatchInterval(ctx context.Context, id string, cancel context.CancelFunc, interval time.Duration) func() {
	if ctx == nil {
		ctx = context.Background()
	}
	if interval <= 0 {
		interval = renderLeaseRenewInterval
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
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				renewCtx, renewCancel := context.WithTimeout(ctx, leaseRenewTimeout)
				renewed := p.renewLeaseContext(renewCtx, id)
				renewCancel()
				if !renewed {
					heartbeat.stop()
					if cancel != nil {
						cancel()
					}
					return
				}
				heartbeat.mark(ctx, p)
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			<-stopped
		})
	}
}
