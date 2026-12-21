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
// needs: the shared SQLite file, the brand title and the school bridge.
// No gateway, no listener, no TLS material.
type workerOptions struct {
	db     *sql.DB
	title  string
	bridge bridge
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
func runWorker(opts workerOptions) {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	check(os.MkdirAll("movies", 0700))
	// Crash recovery scan before any loop claims work: idempotent, and a
	// concurrent core run only skips live writers (pid liveness).
	if sum := livecore.RecoverMovies("movies"); sum.Finalized+sum.Corrupt > 0 {
		log.Printf("recovery: %d finalized, %d corrupt, %d skipped", sum.Finalized, sum.Corrupt, sum.Skipped)
	}
	check(os.MkdirAll("lessons", 0700))
	check(os.MkdirAll("resources", 0700))
	p := &portal{
		db:           opts.db,
		title:        opts.title,
		schoolBridge: opts.bridge,
		lessonDir:    "lessons",
		resourceDir:  "resources",
		jobs:         make(chan struct{}, 2),
	}
	loops := []struct {
		name string
		fn   func(context.Context)
	}{
		{"film", p.filmLoop},
		{"delivery", p.deliveryLoop},
		{"attendance", p.attendanceLoop},
		{"sweep", p.keepSweep},
	}
	var wg sync.WaitGroup
	for _, l := range loops {
		wg.Add(1)
		go func(name string, fn func(context.Context)) {
			defer wg.Done()
			log.Printf("worker %s loop started", name)
			fn(ctx)
			log.Printf("worker %s loop stopped", name)
		}(l.name, l.fn)
	}
	wg.Wait()
	log.Printf("worker %s drained and exiting", workerID)
}

// renewLease is the render heartbeat: it extends the claim and doubles as
// the cross-process stop signal. Zero rows means another actor changed the
// job (admin stop, retry, or a different worker's reclaim) — the caller
// must cancel its render immediately.
func (p *portal) renewLease(id string) bool {
	res, e := p.db.Exec(`UPDATE films SET lease_until=unixepoch()+120 WHERE epoch=? AND state='working' AND owner=?`, id, workerID)
	if e != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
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
		return true
	}
	// Not claimable: distinguish "attempt bound reached" from "another
	// state owns the row" (failed/stopped/ready are pending an explicit
	// admin action, exactly like the pre-split queue).
	p.db.Exec(`UPDATE films SET state='failed', last_error='render lease expired repeatedly' WHERE epoch=? AND state='working' AND lease_until<=unixepoch() AND attempts>=3`, id)
	return false
}

// stopRenderWatch renews the lease every 30 s while encodeNext renders and
// cancels the render the moment renewal fails or the process is shutting
// down. The deferred close(done) guarantees the watcher exits with the job.
func (p *portal) stopRenderWatch(ctx context.Context, id string, cancel context.CancelFunc) (finish func()) {
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				if !p.renewLease(id) {
					cancel()
					return
				}
			}
		}
	}()
	return func() { close(done) }
}
