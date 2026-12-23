# PHASE 2 — CORE / WORKER RESOURCE ISOLATION (implemented)

Part of the Baci production-grade transformation. Baselines: `docs/phase0-audit.md`,
`docs/phase1-sfu-qos.md`. Tests: 132 total (128 + 4 new), `-race` green.

## Execution modes (same binary, no new artifacts)

```
baci-linux-amd64            → core   (identical to every pre-split invocation)
baci-linux-amd64 core       → core   (explicit form)
baci-linux-amd64 worker     → worker (deferred jobs only)
```

`splitMode()` strips the subcommand before `flag.Parse`, so every existing
flag, one-shot CLI (`-add`, `-admin`, `-school`, `-import-history`), unit and
script keeps working byte-identically. The worker branch runs **before** the
HTTPS-origin check and creates no listener, no gateway, no certificate
requirement.

| Core (default) | Worker (`baci worker`) |
|---|---|
| HTTPS portal, auth, admin | bot delivery (`deliveryLoop`) |
| film rendering (`filmLoop`/`encodeNext`) | deferred reports + history archive (`attendanceLoop`) |
| Pion SFU, signaling, rooms, capture | cleanup (`keepSweep`) |
| school sync (`syncLoop`) | lease heartbeat = cross-process stop signal |
| capacity sampling (`SampleCapacity`) | |
| **enqueues** delivery fences | **performs** the outbound sends |
| admin film actions (stop/retry/unlock) via DB | |

Film rendering returns to the core after the execution-mode split, so its
post-`recordDelay` encode can use the core service's available CPU, memory,
I/O and task capacity. A live classroom never depends on the worker for media;
if the worker is down, classes and rendering continue while outbound delivery
waits.

## Job queue: leases, ownership, bounded retries

Schema (backward-compatible `ALTER TABLE` migrations, duplicate-column
guarded — the exact pattern already used for `lessons.closed_at`; an old
binary rolled back simply ignores the new columns):

```
films.owner        TEXT     -- "hostname:pid" of the claiming process
films.lease_until  INTEGER  -- unix seconds; expired = reclaimable
films.attempts     INTEGER  -- render attempts, bound = 3
films.last_error   TEXT     -- failure diagnostic (render error text / bound message)
films.send_target  TEXT     -- delivery fence target key (group signature)
```

Render claim (`claimFilm`) is one atomic statement: fresh `INSERT` wins new
jobs; `ON CONFLICT … WHERE state='working' AND lease_until<=now AND attempts<3`
reclaims crashed renders; the attempt bound parks the job as `failed` with
`last_error='render lease expired repeatedly'` instead of spinning. The
global `DELETE FROM films WHERE state='working'` startup hack is **gone**
(it would have killed a second process's live render).

Heartbeat (`renewLease`, every 5 s, lease +120 s) doubles as the
cross-process **stop signal**: zero rows ⇒ admin stopped the job or another
claimant reclaimed it ⇒ the render context is cancelled. The final state write
is guarded by `state='working' AND owner=?`, so a stopped or reclaimed job is
never clobbered. Shutdown leaves `state='working'` with a live lease → reclaim
≤ 2 min later; `attempts` keeps it bounded. The core is now the sole render
claimant; the worker retains the delivery fence lease.

Delivery uses the same table as a fence queue:

1. Core `deliver` handler: validates, then atomically flips
   `delivery='' → 'در ارسال' (+send_target)` — every status code (400/404/409/503/303)
   and the redirect are **identical** to the synchronous handler. The
   minutes-long 45 MB upload no longer occupies an HTTPS handler (and can no
   longer collide with `WriteTimeout=240s`).
2. Worker claims fresh fences (`lease_until=0`) with a 15-minute lease,
   single-flight per process (`shipping` lock), sends, then writes the same
   terminal states as before: `ارسال تأیید شد · label` + `purgeDelivered`,
   or `نیازمند بررسی · label`.
3. **An expired delivery lease is never replayed** — the send outcome is
   ambiguous and the bridge/bots must not receive duplicates (the original
   handler's "commit the fence before any outbound POST" invariant). It
   transitions to `نیازمند بررسی · label` for manual review, and the admin
   unlock path recognizes that state unchanged.

SQLite: both processes open the same WAL database with `busy_timeout=5000`,
`MaxOpenConns(1)` each; every claim/heartbeat is a single short statement —
no transaction is held across render or network I/O.

## systemd units

**New installs** (`install.sh`): `write_worker_unit()` emits
`/etc/systemd/system/baci-worker.service` beside the unchanged
`baci.service`, enabled + started after the core's final health check.

```
PartOf=baci.service            # stopping core stops worker (maintenance)
After=baci.service
ExecStart=/opt/baci/baci worker
TasksMax=256 · TimeoutStopSec=45s · LimitNOFILE=4096
# No Phase-2 CPUQuota, CPUWeight, MemoryMax or IOWeight throttle: deferred
# FFmpeg work retains the pre-split process's available resource priority.
+ the same sandbox hardening as core, WITHOUT CAP_NET_BIND_SERVICE
```

**Upgrades** (`update.sh`, apply mode only):
- `ensure_worker_unit()` creates the worker unit **only if missing**, derived
  from the existing `baci.service` (User/Group/WorkingDirectory/ExecStart
  path). A recognized generated worker has only the four exact Phase-2 render
  throttles removed; custom units and all other directives are preserved. The
  core unit is never rewritten.
- Stop order: worker → core (deferred delivery must not hold the DB or the
  binary being replaced while the core render is stopped). Start order: core →
  health check → worker.
- A previously-active worker must restart or the update **fails**; a
  newly-created unit starts best-effort (its jobs are lease-protected).
- `rollback()` stops the worker first, **removes a unit this update
  created** (the previous binary has no `worker` subcommand and would run a
  second full service from it), restores any pre-existing worker unit whose
  render throttles were removed, restores binary+state, then restarts core
  and a pre-existing worker exactly as they were. A systemd reload follows
  either worker-unit change.
- `--check` performs no changes; `assert_preserved`/`verify_preserved`
  untouched paths remain byte-identical.

## Tests (new; full suite + `-race` green)

| Test | Proves |
|---|---|
| `TestSplitMode` | subcommand stripping, default=core, flag values named "worker" untouched |
| `TestFilmClaimLifecycle` | single-winner live lease, reclaim bumps attempts, bound parks `failed`+`last_error`, renew refuses non-owned rows |
| `TestLeaseStopSignal` | admin stop breaks the heartbeat; foreign owner not renewed; reclaim restores renewal |
| `TestDeliveryFenceClaimAndExpiry` | single-winner fence (409 semantics), single claim, expiry → `نیازمند بررسی · target` (no replay), admin unlock still matches |

Smoke (real binary): `baci worker` starts the three deferred loops without `-origin`,
drains cleanly on SIGTERM ("drained and exiting"); `baci` with no args fails
with the same `expected HTTPS origin`; `baci worker -add …` one-shot works.

## Deliberately unchanged

- Class45 parity semantics of every admin film action (stop/retry/unlock
  strings, receipts, purge rules) — state machine preserved, only the
  executor moved.
- `syncLoop` stays in core (timetable admission is portal-adjacent, cheap).
- `package.sh` needs no change: units are generated by install/update scripts.
- Film rendering is back in the core service, which has no Phase-2 CPU,
  memory, I/O or task quota. The worker keeps process isolation and task/file
  limits for deferred jobs. The renderer uses `superfast`, no `nice`, and
  explicit automatic (`0`) filter/encoder threading. The first queue pass is
  immediate, while the SQL `recordDelay` eligibility gate is unchanged.
  Phase-3 pre-render integrity validation and crash-recovery leases remain.
  This identifies the configuration restoration, not a measured production
  speedup. **Benchmarking on the production VPS remains an operational
  acceptance step**, not a claimed result.
