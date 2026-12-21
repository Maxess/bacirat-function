# PHASE 0 — COMPLETE SOURCE AUDIT
## Baci Class45 Native · Architecture Optimization & Production-Grade Transformation

- **Baseline version**: 0.2.29 / `class45-parity.25` / commit `9485843` (+ docs `b5fe415`)
- **Audit date**: 2026-12-19
- **Baseline test results** (before any change):
  - `go test ./... -count=1` → **PASS** (livecore 2.8s, cmd/native 0.44s)
  - `go test -race ./... -count=1` → **PASS** (livecore 4.2s, cmd/native 4.7s)
  - Test counts: livecore **66**, cmd/native **62**
- **Toolchain**: Go 1.27.5 (wheel), pion/webrtc **v4.2.26**, pion/interceptor **v0.1.51**, go.work with 5 local golang.org/x replaces.

> No code changes were made during Phase 0. Every "Planned change" below is subject to
> Phase 1+ implementation and its own tests.

---

## 0. Source-level media execution map (SFU)

All SFU files live in `server/livecore/` (package `livecore`, 7638 LOC); the HTTP portal in
`server/livecore/cmd/native/` (9320 LOC); frontend in `cmd/native/web/` (4864 LOC).

### RTP ingress (per published track)

```
browser ──UDP──▶ Pion ICE (bufferedNet: RCVBUF 4MiB / SNDBUF 2MiB, logged)
        ──▶ TrackRemote.ReadRTP()            [1 goroutine per published link]
             inner reader goroutine (pion.go OnTrack → reorder.go receive())
             │  non-blocking push → incoming chan
             │    audio cap 16 · video cap 128 · screen cap 384
             │    FULL ⇒ video: drop + coalesced PLI (150 ms) · audio: drop
             ▼
        reorder window (per publisher, NOT per subscriber)
             audio: limit 6, wait 55 ms · video: limit 64, wait 70 ms
             in-order packets leave immediately; timer-driven drain
             ▼ emit (same goroutine, synchronous, allocation-light)
             1. q ← recordPacket(p)        capture chan cap 256, non-blocking
             2. l.recorder.write(p)        journal/segment recorder (mutex+chan)
             3. l.track.WriteRTP(p)        VIDEO fanout = Pion TrackLocalStaticRTP
                                           → all subscriber bindings (shared track)
             4. l.publish.forward(l,p,now) AUDIO = 3-lane relay (lanes.go)
```

### Audio path (3 voice lanes per room — `lanes.go`, `voice_slots=3`)

- Each room owns **3 reusable Opus lanes**; a publishing mic claims a free lane (`attachMic`).
- `audioLane.forward`: single per-lane `clock` mutex; reuses ONE `scratch rtp.Packet`
  (zero per-packet allocation); rewrites the RTP timestamp onto a lane clock
  (discontinuity: `delta > 48000*10` or generation change ⇒ re-anchor + Marker);
  per-listener sequence rewrite (`l.voiceSeq++`) so each listener has its own track
  (`voiceTrack`, per-binding SSRC/PT header rewrite) and never consumes its own speech.
- Self-audio suppressed at lane level (`l.peer != src.peer`), not by UI trust.
- Listener membership = atomic snapshot pointer (`atomic.Pointer[[]*link]`), copied only
  for the affected slot by the room actor.
- A subscriber with `slot` receives all three lanes on ONE PeerConnection
  (`multi` bundle, `extra` links); `laneVideo` bundles a student camera with lane audio.

### Video path

- Publisher track object is **shared** with subscribers (`l.track = v.track`); fanout is
  Pion's `TrackLocalStaticRTP` bindings loop — no custom video queue exists today.
- Subscribers use a **stripped downstream API** (`downstreamAPI`):
  codecs Opus+VP8 (nack, nack-pli feedback) · interceptors = SenderReport (2 s)
  + NACK **responder** (size 128, DisableCopy) + custom `videoHeader` (freezes header
  before NACK retention). No RR, no TWCC, no stats, no loss trackers per listener.
- Publisher API = `webrtc.NewAPI(WithSettingEngine(se))` → **Pion defaults registered**
  (verified in webrtc v4.2.26 `api.go`): NACK generator **and** responder,
  RTCP reports (RR receiver + SR sender), stats interceptor, **TWCC sender**
  (browser-side upload BWE), simulcast ext headers. No `cc/gcc/pacing/jitterbuffer`
  interceptors — the SFU does not run its own congestion controller.
- Subscriber PLI/FIR → `handleFeedback` (1500 B buffer per sender) → `link.keyframe()`
  coalesced at 150 ms → PLI to publisher.
- Screen low-layer demand: `requestScreenLayer` coalesces viewer hints at 8 s →
  `screenDemand` chan(cap 1) → WS notify → browser re-requests layer.

### Room actor (`room.go`)

- One goroutine per room (`r.run`) owns all mutable state; external calls enter via
  `inbox: make(chan func(*state))` (**unbuffered** — senders block until processed) with
  a reply chan (cap 1). Timer arms deadline/expiry/teacher-abandon/minute ticks.
- Every op ends with `reconcilePhase → flushMedia → restoreBoard → scheduleMinutes →
  flushJournal`. `markMedia` batches transport-transition projections (`dirty` map).
- Per-room locks: `mediaMu` (projection), lane `clock`s (fanout), `trackRecorder.mu`.
- WS loop (gateway ServeHTTP): 1 reader + 1 writer goroutine; token bucket
  40 tokens, refill 20/s (command rate limit); read limits 8 KB (8192) / 48 KB (pion);
  ping every 6 s; read deadline 18 s refreshed by pong; write deadline 5 s per frame.

### Recording path (track-based — intact)

```
emit → capture q (cap 256, non-blocking; FULL ⇒ packet dropped, live unaffected)
     → capture goroutine: CreateTemp(...part) → oggwriter/ivfwriter (bufio 4096)
     → frameGate (video keyframe-gated) / captureClock (monotonic re-stamp,
        SR-anchored mediaTime, Opus silence fill for gaps ≥ 20 ms)
     → close + os.Rename(.part → final)   [atomic; fsync NOT per packet]
     → disk reserve check every 5 s (≥ 512 MiB free else stop capture)
```

- Selection/exclusion (`selectRecording`) keeps **one picture always on**;
  segment boundaries honour authorized intervals; no names/SIDs in file paths.

---

## 1. AUDIT MATRIX

### A. SFU performance & QoS (Priority 1)

| Feature | Current implementation | Runtime status | Deficiency | Planned change |
|---|---|---|---|---|
| RTP ingress decoupling | per-link reader goroutine → bounded `incoming` chan (16/128/384) → reorder window (55/70 ms, limit 6/64) | **Operational** | none material | keep; expose drop counters |
| Audio forwarding | 3-lane relay, scratch-packet reuse, per-listener seq+SSRC rewrite, lane clock re-anchor | **Operational** (tests: StableAudioHandover, VoiceMembershipSnapshot, VoiceBinding) | fanout holds lane `clock` across ALL listener SRTP writes — a stalled socket write delays the lane | measure; if needed move per-listener write off the lane lock (bounded worker) |
| Video forwarding | shared publisher track → Pion bindings loop, synchronous in reader goroutine | **Operational** | no per-destination queue; a slow subscriber's SNDBUF-full write blocks that publisher's fanout (audio lane on same link affected only via same reader) | add per-destination bounded egress + codec-aware drop (Phase 1); keep Pion binding semantics |
| Queue bounds | incoming (16/128/384), capture (256), events (64), notice (2), answers (4), inbox unbuffered | **Operational** | video egress to subscribers has NO explicit queue; overflow behavior implicit (kernel buffer) | explicit bounded video egress + saturation metric |
| Backpressure/drop policy | full `incoming` ⇒ video drop + coalesced PLI (150 ms); audio silent drop | **Operational** | no per-stream backlog telemetry; no slow-receiver detection | backlog gauges + slow-receiver state (Phase 1/4) |
| NACK | publisher: Pion default generator+responder; subscriber: responder(128) only | **Operational** | SFU→subscriber loss recovery depends on browser NACK; SFU does not NACK publishers' retransmits? (generator present on publisher API ✓) | verify with lossy-network test; keep Pion, no duplicate CC |
| PLI/FIR | `handleFeedback` → `keyframe()` coalesced 150 ms | **Operational** (TestPilotLimitsAndMediaRevocation etc.) | none | keep |
| SR/RR/TWCC | publisher: RR+SR+TWCC-sender defaults; subscriber: SR 2 s | **Operational** | subscriber side has no RR (SFU doesn't report receive quality to... n/a — SFU is sender) | keep; document |
| Congestion control | none on SFU; browser upload BWE via TWCC-sender | **Operational by design** | no SFU-side pacing for video egress | evaluate `pacing` interceptor only if measurements justify |
| Reorder/jitter | per-publisher gap window, non-sliding deadline, timer drain | **Operational** (TestReorderDeadline, TestCaptureDelayedBurst) | none | keep |
| Selective forwarding | role/rights-gated subscriptions (`required()`, `Sources`, `Excluded`, `ArchiveBoard` never subscribed), audience counts in health | **Operational** (TestPublisherSubscriptions, TestBundleListenersAndPresence) | students' cameras already only go to explicit subscribers; **no demand-based video subscription pruning under load** | Phase 1/4: shed non-essential video subscriptions first |
| Four-level quality | `quality.go`: 4 fields × {low/medium/high/default}, presets, admin keys, `cl_set_quality` parity | **Operational** (TestSetQualityParity, TestDiagnosticQuality) | levels are **manual/staff-set**; no hysteresis loop because no auto-switching exists; browser getStats only feeds health | Phase 3.5: add loss/RTT/queue-aware automatic nudges ONLY with hysteresis + min residence, preserving the four-level contract |
| TURN/ICE | HMAC-SHA1 time-limited REST creds, RelayOnly mode, NAT1To1, port range, shared UDP mux (port 18969) | **Operational** (TestNetwork, TestSockets31, TestPionRelay, scripts/turnprobe) | relay allocation limits / reconnect / ICE-restart not covered by automated tests | Phase 1: turnprobe-based scenario tests |
| UDP buffers | SO_RCVBUF 4 MiB / SO_SNDBUF 2 MiB + one-time logging of effective values | **Operational** | rmem_max clamp may silently reduce (logged only) | document sysctl guidance in install.sh |
| Per-peer metrics | browser getStats → `quality` (rtt/loss/kbps/speaking) → roomHealth aggregates (Poor/Warning/MaxRTT/MaxLoss) | **Operational** (TestLoadCounters, health capacity=1) | **no server-side per-peer forwarding CPU / queue-wait / alloc metrics** | Phase 1: server-side counters (packets, drops, egress wait) |

### B. Core / Worker resource isolation (Priority 2)

| Feature | Current implementation | Runtime status | Deficiency | Planned change |
|---|---|---|---|---|
| Execution modes | single mode: `baci-linux-amd64` runs portal+SFU+filmLoop+delivery+loops (main.go) | **Operational** | rendering/delivery share the process & CPU with live classes | Phase 2: `core` / `worker` subcommands, shared packages, same binary |
| Job queue | `films` table (epoch PK, state working/ready/failed/stopped) + `filmLoop` in-process ticker; startup `DELETE WHERE state='working'` | **Operational** (TestMovieScope, movie_test) | no lease/ownership; single in-process worker; crash ⇒ jobs silently reset; no cross-process claim | Phase 2: lease columns (owner, lease_until, attempts), atomic claim in tx, idempotent states |
| Retry/backoff | `report_retry` (attempts, next_at) for attendance reports | **Operational** | only for reports; delivery retries inline | generalize bounded retry policy for worker jobs |
| systemd units | one unit `baci.service` generated by install.sh: hardening (ProtectSystem=strict, NoNewPrivileges, CAP_NET_BIND_SERVICE), LimitNOFILE=8192, Restart=on-failure | **Operational** | **no CPUWeight/CPUQuota/MemoryMax/IOWeight/TasksMax**; no second unit | Phase 2: `baci-core.service` + `baci-worker.service` with core-priority weights (port pilot units' Nice/CPUQuota/IOWeight) |
| Prior art | `pilot/baci-live.service`, `pilot/baci-movies.service` (oneshot, Nice=15, CPUQuota=100%, IOWeight=5), `baci-movies.timer` (OnUnitInactiveSec=2min) | reference | pilot units are for the retired PHP stack | **reuse concepts** in Phase 2 units |
| Upgrade compatibility | update.sh: stop unit → backup (binary/unit/TLS/DB/state) → stage → replace → health_check → verify_preserved → rollback on failure; maintenance-window check (no established TCP conns) | **Operational** (0.2.29 applied in production) | assumes ONE unit; DB schema changes need explicit migration steps; WebRTC UDP media not directly probed (WS conns are the proxy signal) | Phase 2: update both units; keep schema backward-compatible; check room health via control socket before stop |
| Offline install | install.sh/easy-install.sh, SHA256SUMS, raw-path update block | **Operational** | — | preserve |

### C. Recording integrity & crash recovery (Priority 3)

| Feature | Current implementation | Runtime status | Deficiency | Planned change |
|---|---|---|---|---|
| Track-based capture | per-track ogg/ivf, `.part` + atomic rename, one-picture rule | **Operational** (TestCapture, TestRecordingKeepsOnePicture, TestRecordingPacketOwnership) | — | keep (never MediaRecorder) |
| Timing metadata | RTP ts+seq+SSRC; `captureClock` monotonic re-stamp; RTCP SR anchors (`observeReport`, `mediaTime`, ±1 s plausibility); `senderBase` per session | **Operational** | SR mapping kept **only in memory**; no persisted manifest of clocks/codec/segments | Phase 5.2: versioned per-session JSON manifest (lightweight, backward-compatible reader) |
| Crash safety | `.part` never delivered; startup deletes `state='working'`; journal replay (`finishedBoard`, `load`) | **Operational** (TestExpiredJournalRecovery, TestRestore) | no fsync policy (rename without fsync ⇒ power-loss can leave empty/partial final file); orphan `.part` files not reaped; no integrity check pre-render | Phase 5.3: periodic flush + fsync at segment close, orphan sweep, manifest validation before render |
| Disk pressure | 512 MiB reserve check every 5 s; capture stops with log | **Operational** | no admin surface for "capture stopped: storage reserve" beyond failed films | surface in pulse/monitor |
| Reconnect/discontinuity | lane generation re-anchor; reorder gap window; captureClock drift correction (350 ms sustained, ±rate/2 jump reset); Opus silence fill | **Operational** (TestCaptureDelayedBurst) | SSRC change mid-track ⇒ OnTrack CAS fails ⇒ link cleanup (no mid-track resume); codec change unsupported | document as limitation; handle SSRC change as new segment if cheap |
| Rendering validation | `tracks()` scans segments; partial file prevents delivery; frameGate keyframe-start | **Operational** | no explicit pre-flight validation report (timing ranges, discontinuities) | Phase 5.5: validate before ffmpeg; reject corrupt inputs with state='failed' + reason |
| A/V sync | captureClock anchors both audio & video to same monotonic timeline; film render uses `.part` boundaries | **Operational** (film tests + ffmpeg stills) | A/V sync error not measured in CI | Phase 6: measure with synthetic streams |

### D. Adaptive capacity & admission control (Priority 4)

| Feature | Current implementation | Runtime status | Deficiency | Planned change |
|---|---|---|---|---|
| Metrics collection | `SampleCapacity` every 5 s: cgroup cpu.stat/memory.current, /proc/stat, /proc/net/dev, UDP RcvbufErrors; per-room snapshotHealth (traffic, frames, subscriptions, mics/cameras/screens/recordings) | **Operational** (capacity_test, TestLoadCounters) | no GC pause / goroutine / fd / disk-latency metrics; no NACK/PLI counters; queue depths not sampled | Phase 6.1: extend readLoad + runtime metrics (bounded, no media) |
| Baseline learning | `learning.go`: moving mean per activity-mix `[rooms,users,mics,cameras,screens,recordings]`, 7-day retention, outlier rejection, cap 128 models, persisted `capacity-v1.json` | **Operational** | learning never **acts** — no admission decisions | Phase 6.3: GREEN/YELLOW/RED controller consuming learned baselines + hysteresis |
| Seat limit | `seats` table (default 220), `MaxPeople` | **Operational** (TestExact220Seats) | single user-count metric only | keep as hard cap; add workload-based soft admission |
| Degradation | screen layer requests, quality presets, camera pause (`bundle-video`), exclusions | **Operational** | no ordered load-shedding ladder | Phase 6.4: shed order = video subs → video quality → video publishers → new admissions; never audio/board |
| Admin visibility | `pulse` (movies/notices/failed/review/active/stuck/seatLimit), health `capacity=1` (live+series+models) | **Operational** | no state-change reasons / incident history | Phase 6.5: capacity state + last reason + recent overload log in monitor |

### E. Self-healing, reliability & operational security (Priority 5)

| Feature | Current implementation | Runtime status | Deficiency | Planned change |
|---|---|---|---|---|
| Process health | `snapshotHealth` (Poor/Warning/Stalls/LossSamples/MediaReports vs Online), `NativePulse` (serviceRoot cgroup), pulse stuck-lessons | **Operational** | no goroutine/fd/heap gauges; no queue-growth alarm | Phase 7.1: cheap runtime stats (readMemStats on tick, bounded) |
| Graceful shutdown | SIGINT/SIGTERM → `srv.Close()` (**abrupt**), `g.Stop()`, cancel loops, wait SampleCapacity | **Partial** | no `srv.Shutdown` drain; active classrooms killed mid-flight; captures finalize only if goroutines happen to finish; no drain window | Phase 7.2: ordered shutdown (stop admissions → drain rooms with timeout → close DB → exit); worker stops claiming first |
| SQLite | `WAL`, `_busy_timeout=5000`, `_foreign_keys=on`, **MaxOpenConns(1)** | **Operational** | single conn ⇒ all writes serialized (safe but no concurrency for worker phase); no backup API usage; checkpoint not managed | Phase 7.3: `VACUUM INTO`/backup-based snapshot with test; pool sizing per mode |
| Update security | SHA256SUMS + `--check` + backup/rollback + lock + maintenance window | **Operational** | no signature (SHA only, key = same channel as payload) | Phase 7.4: signed manifest (ed25519, public key in binary), verify before install |
| HTTP timeouts | ReadHeader 5 s, Read 15 s, Write **240 s**, Idle 60 s, MaxHeader 16 KB | **Operational** | **WriteTimeout applies from request-header read (Go server.go:1038) ⇒ SSE `/portal/join-events` dies every ~240 s** → EventSource reconnect cycle (retry 3000 ms; state re-sent on connect — functionally invisible but a reconnect every 4 min). WS safe (per-message deadlines override after hijack + pings every 6 s) | Phase 7.5: per-request write-deadline control (ResponseController) for SSE; test long-lived SSE |
| Origin/CSRF/sessions | `CheckOrigin` exact origin; `__Host-baci` cookie, sha256 token, 8 h expiry; ticket single-use; login rate limit 15/min/IP; CSP `script-src 'self'` | **Operational** (auth_test, parity) | — | keep |
| Idle-during-update | `check_service_idle`: established TCP conns on HTTPS port while unit active ⇒ refuse | **Operational** | absence of TCP ≠ absence of media is *mostly* covered because every session holds a `/live/ws` TCP conn; edge: WS dropped during PC linger | Phase 2: also query control-socket room health before stop |

### F. Test & measurement infrastructure (Phase 9 baseline)

| Asset | Status | Notes |
|---|---|---|
| Unit/integration tests | **128 total** (livecore 66 + native 62), `-race` green | parity/fixture/portal/attendance/movie/xclass/delivery |
| `scripts/rotation/` harness | **exists** — run.py, soak.py, stress, weak.go, validate.sh, measurements/{report.html,samples.csv,summary.json}, prior campaigns cpu17–cpu26, class15, board11 | Phase 9 must EXTEND this (189-participant workload), not reinvent |
| `scripts/turnprobe/` | exists (TURN relay probing) | reuse for Phase 1 network scenarios |
| ffmpeg | required for film tests; static build (restorable from pypi imageio_ffmpeg) | needed Phase 3/6 |

---

## 2. Constraint compliance check (before Phase 1)

1. No rewrite — all changes incremental on the above map. ✔ planned
2. Keep Pion — no media-server replacement. ✔
3. No microservice sprawl — two modes, one binary, shared packages. ✔
4. Offline-first preserved — package.sh/update.sh stay the delivery path. ✔
5. Class45 parity — `parity_test.go` + PARITY-MATRIX remain gating. ✔
6. Existing tests never removed; baseline recorded above. ✔
7. Every optimization measurable — metrics first (Phase 1 counters), then change. ✔

## 3. Environment recovery note (this workspace)

Toolchain was rebuilt on 2026-12-19 after workspace reset: Go wheel → `/home/user/toolchains/package/go`, gomods ×5 → `/home/user/gomods`, `/home/user/go.work` (absolute `use`). ffmpeg not yet restored (restore before Phase 3 film tests):
`pip install imageio-ffmpeg` → copy binary to `/home/user/bin/ffmpeg`.
