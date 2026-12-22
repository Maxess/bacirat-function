package main

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

// Minimal job-queue fixture: the real schema plus the Phase-2 migrations,
// no school staging — these tests exercise only the cross-process queue.
func newJobFixture(t *testing.T) *portal {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	migrateFilms(db)
	return &portal{db: db, lessonDir: "lessons", resourceDir: "resources"}
}

const jobEpoch = "cafebabecafebabecafebabe"

func TestSplitMode(t *testing.T) {
	cases := []struct {
		args []string
		mode string
		rest []string
	}{
		{[]string{"baci"}, "core", []string{"baci"}},
		{[]string{"baci", "-origin", "https://x"}, "core", []string{"baci", "-origin", "https://x"}},
		{[]string{"baci", "core", "-listen", ":443"}, "core", []string{"baci", "-listen", ":443"}},
		{[]string{"baci", "worker"}, "worker", []string{"baci"}},
		{[]string{"baci", "worker", "-school-config", "/x"}, "worker", []string{"baci", "-school-config", "/x"}},
		// A value that happens to be "worker" is only skipped as argv[1].
		{[]string{"baci", "-title", "worker"}, "core", []string{"baci", "-title", "worker"}},
	}
	for _, c := range cases {
		mode, rest := splitMode(c.args)
		if mode != c.mode || len(rest) != len(c.rest) {
			t.Fatalf("%v → %q %v", c.args, mode, rest)
		}
		for i := range rest {
			if rest[i] != c.rest[i] {
				t.Fatalf("%v → %q %v", c.args, mode, rest)
			}
		}
	}
}

// The render claim must be single-winner, lease-guarded and attempt-bounded:
// a live lease blocks a second claim, an expired lease is reclaimed with a
// bumped attempt counter, and the bound parks the job as failed with a
// diagnostic instead of spinning forever.
func TestFilmClaimLifecycle(t *testing.T) {
	p := newJobFixture(t)
	if !p.claimFilm(jobEpoch) {
		t.Fatal("fresh claim lost")
	}
	var state, owner, lastErr string
	var lease, attempts int
	scan := func() {
		t.Helper()
		if e := p.db.QueryRow(`SELECT state, owner, lease_until, attempts, last_error FROM films WHERE epoch=?`, jobEpoch).
			Scan(&state, &owner, &lease, &attempts, &lastErr); e != nil {
			t.Fatal(e)
		}
	}
	scan()
	if state != "working" || owner != workerID || attempts != 1 || lease <= 0 {
		t.Fatalf("claim row: %s %s %d %d", state, owner, lease, attempts)
	}
	if p.claimFilm(jobEpoch) {
		t.Fatal("second claim won against a live lease")
	}
	scan()
	if attempts != 1 {
		t.Fatalf("live lease must not bump attempts: %d", attempts)
	}
	// Crash simulation: lease expires → reclaim, attempts=2.
	if _, e := p.db.Exec(`UPDATE films SET lease_until=unixepoch()-1 WHERE epoch=?`, jobEpoch); e != nil {
		t.Fatal(e)
	}
	if !p.claimFilm(jobEpoch) {
		t.Fatal("expired lease not reclaimed")
	}
	scan()
	if attempts != 2 || owner != workerID {
		t.Fatalf("reclaim: attempts=%d owner=%s", attempts, owner)
	}
	// Attempt three succeeds, the fourth is refused and parks the job.
	if _, e := p.db.Exec(`UPDATE films SET lease_until=unixepoch()-1 WHERE epoch=?`, jobEpoch); e != nil {
		t.Fatal(e)
	}
	if !p.claimFilm(jobEpoch) {
		t.Fatal("third claim lost")
	}
	if _, e := p.db.Exec(`UPDATE films SET lease_until=unixepoch()-1 WHERE epoch=?`, jobEpoch); e != nil {
		t.Fatal(e)
	}
	if p.claimFilm(jobEpoch) {
		t.Fatal("claim bound violated")
	}
	scan()
	if state != "failed" || !strings.Contains(lastErr, "lease expired") {
		t.Fatalf("bound parking: %s %q", state, lastErr)
	}
	if p.renewLease(jobEpoch) {
		t.Fatal("renew must fail once the job is no longer an owned working claim")
	}
}

// The heartbeat doubles as the cross-process stop signal: an admin stop or
// a foreign owner must cancel the render through renewLease==false.
func TestLeaseStopSignal(t *testing.T) {
	p := newJobFixture(t)
	if !p.claimFilm(jobEpoch) {
		t.Fatal("claim")
	}
	if !p.renewLease(jobEpoch) {
		t.Fatal("healthy lease must renew")
	}
	// Admin stop in the core process.
	if _, e := p.db.Exec(`UPDATE films SET state='stopped' WHERE epoch=? AND state='working'`, jobEpoch); e != nil {
		t.Fatal(e)
	}
	if p.renewLease(jobEpoch) {
		t.Fatal("admin stop must break the heartbeat")
	}
	// A different worker holds a live claim: our heartbeat must not touch it.
	if _, e := p.db.Exec(`UPDATE films SET state='working', owner='other:1', lease_until=unixepoch()+120 WHERE epoch=?`, jobEpoch); e != nil {
		t.Fatal(e)
	}
	if p.renewLease(jobEpoch) {
		t.Fatal("heartbeat must only renew the current owner's claim")
	}
	// Its lease expires and we reclaim: heartbeat works again.
	if _, e := p.db.Exec(`UPDATE films SET lease_until=unixepoch()-1 WHERE epoch=?`, jobEpoch); e != nil {
		t.Fatal(e)
	}
	if !p.claimFilm(jobEpoch) {
		t.Fatal("reclaim after foreign expiry")
	}
	if !p.renewLease(jobEpoch) {
		t.Fatal("own lease must renew")
	}
}

// Delivery: the core's fence is single-winner, a fresh fence is claimable
// exactly once, and an expired claim is handed to the administrator as
// 'نیازمند بررسی' — never replayed.
func waitForTestProgress(t *testing.T, progress <-chan struct{}) {
	t.Helper()
	select {
	case <-progress:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for lease heartbeat")
	}
}

func drainTestProgress(progress chan struct{}) {
	for {
		select {
		case <-progress:
			continue
		default:
			return
		}
	}
}

func assertNoTestProgress(t *testing.T, progress <-chan struct{}) {
	t.Helper()
	select {
	case <-progress:
		t.Fatal("heartbeat continued after the lease or operation stopped")
	case <-time.After(60 * time.Millisecond):
	}
}

func TestRenderWatchHeartbeatStopsOnLostLease(t *testing.T) {
	p := newJobFixture(t)
	p.progress = make(chan struct{}, 32)
	if !p.claimFilm(jobEpoch) {
		t.Fatal("claim")
	}
	drainTestProgress(p.progress)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finish := p.stopRenderWatchInterval(ctx, jobEpoch, cancel, 20*time.Millisecond)
	defer finish()
	waitForTestProgress(t, p.progress)
	if _, err := p.db.Exec(`UPDATE films SET state='stopped' WHERE epoch=?`, jobEpoch); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("lost render lease did not cancel the render")
	}
	finish()
	drainTestProgress(p.progress)
	assertNoTestProgress(t, p.progress)
}

func TestRenderWatchStopsOnShutdown(t *testing.T) {
	p := newJobFixture(t)
	p.progress = make(chan struct{}, 32)
	if !p.claimFilm(jobEpoch) {
		t.Fatal("claim")
	}
	drainTestProgress(p.progress)
	ctx, cancel := context.WithCancel(context.Background())
	finish := p.stopRenderWatchInterval(ctx, jobEpoch, cancel, 20*time.Millisecond)
	waitForTestProgress(t, p.progress)
	cancel()
	finish()
	drainTestProgress(p.progress)
	assertNoTestProgress(t, p.progress)
}

func TestDeliveryWatchHeartbeatStopsOnLostLease(t *testing.T) {
	p := newJobFixture(t)
	p.progress = make(chan struct{}, 32)
	if _, err := p.db.Exec(`INSERT INTO films(epoch,state,delivery,send_target) VALUES(?,'ready','در ارسال','target')`, jobEpoch); err != nil {
		t.Fatal(err)
	}
	if !p.claimDelivery(jobEpoch) {
		t.Fatal("delivery claim")
	}
	drainTestProgress(p.progress)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finish := p.stopDeliveryWatchInterval(ctx, jobEpoch, cancel, 20*time.Millisecond)
	defer finish()
	waitForTestProgress(t, p.progress)
	if _, err := p.db.Exec(`UPDATE films SET owner='other:1' WHERE epoch=?`, jobEpoch); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("lost delivery lease did not cancel the send")
	}
	finish()
	drainTestProgress(p.progress)
	assertNoTestProgress(t, p.progress)
}

func TestDeliveryWatchStopsOnShutdown(t *testing.T) {
	p := newJobFixture(t)
	p.progress = make(chan struct{}, 32)
	if _, err := p.db.Exec(`INSERT INTO films(epoch,state,delivery,send_target) VALUES(?,'ready','در ارسال','target')`, jobEpoch); err != nil {
		t.Fatal(err)
	}
	if !p.claimDelivery(jobEpoch) {
		t.Fatal("delivery claim")
	}
	drainTestProgress(p.progress)
	ctx, cancel := context.WithCancel(context.Background())
	finish := p.stopDeliveryWatchInterval(ctx, jobEpoch, cancel, 20*time.Millisecond)
	waitForTestProgress(t, p.progress)
	cancel()
	finish()
	drainTestProgress(p.progress)
	assertNoTestProgress(t, p.progress)
}

func TestDeliveryFinalizationRequiresOwnedLiveLease(t *testing.T) {
	p := newJobFixture(t)
	if _, err := p.db.Exec(`INSERT INTO films(epoch,state,delivery,send_target,owner,lease_until) VALUES(?, 'ready', 'در ارسال', 'target', ?, unixepoch()+60)`, jobEpoch, workerID); err != nil {
		t.Fatal(err)
	}
	if !p.finishDelivery(jobEpoch, "confirmed", true) {
		t.Fatal("owned live delivery claim could not be confirmed")
	}
	var delivery, owner string
	if err := p.db.QueryRow(`SELECT delivery,owner FROM films WHERE epoch=?`, jobEpoch).Scan(&delivery, &owner); err != nil {
		t.Fatal(err)
	}
	if delivery != "confirmed" || owner != "" {
		t.Fatalf("confirmation state: %q owner %q", delivery, owner)
	}

	foreign := jobEpoch + "-foreign"
	if _, err := p.db.Exec(`INSERT INTO films(epoch,state,delivery,send_target,owner,lease_until) VALUES(?, 'ready', 'در ارسال', 'target', 'other:1', unixepoch()+60)`, foreign); err != nil {
		t.Fatal(err)
	}
	if p.finishDelivery(foreign, "confirmed", true) {
		t.Fatal("foreign owner was allowed to confirm delivery")
	}
	if err := p.db.QueryRow(`SELECT delivery,owner FROM films WHERE epoch=?`, foreign).Scan(&delivery, &owner); err != nil {
		t.Fatal(err)
	}
	if delivery != "در ارسال" || owner != "other:1" {
		t.Fatalf("foreign claim was overwritten: %q %q", delivery, owner)
	}

	expired := jobEpoch + "-expired"
	if _, err := p.db.Exec(`INSERT INTO films(epoch,state,delivery,send_target,owner,lease_until) VALUES(?, 'ready', 'در ارسال', 'target', ?, unixepoch()-1)`, expired, workerID); err != nil {
		t.Fatal(err)
	}
	if p.finishDelivery(expired, "confirmed", true) {
		t.Fatal("expired lease was allowed to confirm delivery")
	}
	if !p.finishDelivery(expired, "نیازمند بررسی", false) {
		t.Fatal("owned expired claim could not be parked for review")
	}
}

func TestDeliveryFenceClaimAndExpiry(t *testing.T) {
	p := newJobFixture(t)
	if _, e := p.db.Exec(`INSERT INTO films(epoch,state) VALUES(?,'ready')`, jobEpoch); e != nil {
		t.Fatal(e)
	}
	enqueue := func() int64 {
		res, e := p.db.Exec(`UPDATE films SET delivery='در ارسال', send_target=?, owner='', lease_until=0 WHERE epoch=? AND state='ready' AND delivery=''`, "target-1", jobEpoch)
		if e != nil {
			t.Fatal(e)
		}
		n, _ := res.RowsAffected()
		return n
	}
	if enqueue() != 1 {
		t.Fatal("first fence lost")
	}
	if enqueue() != 0 {
		t.Fatal("double enqueue must be refused (409 semantics)")
	}
	if !p.claimDelivery(jobEpoch) {
		t.Fatal("fresh fence not claimable")
	}
	if p.claimDelivery(jobEpoch) {
		t.Fatal("double claim must fail")
	}
	var owner string
	var lease int
	if e := p.db.QueryRow(`SELECT owner, lease_until FROM films WHERE epoch=?`, jobEpoch).Scan(&owner, &lease); e != nil {
		t.Fatal(e)
	}
	if owner != workerID || lease <= 0 {
		t.Fatalf("claim fields: %s %d", owner, lease)
	}
	// Simulate a worker that died mid-send: lease expires → review, no replay.
	if _, e := p.db.Exec(`UPDATE films SET lease_until=unixepoch()-1 WHERE epoch=?`, jobEpoch); e != nil {
		t.Fatal(e)
	}
	p.deliverySweep(context.Background())
	var delivery string
	if e := p.db.QueryRow(`SELECT delivery FROM films WHERE epoch=?`, jobEpoch).Scan(&delivery); e != nil {
		t.Fatal(e)
	}
	if delivery != "نیازمند بررسی · target-1" {
		t.Fatalf("expiry must park for review with the stored target, got %q", delivery)
	}
	// The admin unlock fence still recognizes the state.
	res, e := p.db.Exec(`UPDATE films SET delivery='' WHERE epoch=? AND state='ready' AND delivery LIKE 'نیازمند بررسی%'`, jobEpoch)
	if e != nil {
		t.Fatal(e)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatal("unlock path lost")
	}
}
