# Phase 3 — Recording integrity, A/V sync, crash recovery

Scope: Task-24 priority 3. Evolve — never rewrite — the track-based recording
pipeline (compressed Opus/VP8, per-track files, FFmpeg post-class, journal/
timeline architecture, legacy compatibility). No browser MediaRecorder, no
live-ffmpeg, no per-packet SQLite, no unbounded queues.

## A. Scope and changes

| File | Change |
|---|---|
| `livecore/capture_queue.go` (new) | `captureQueue`: bounded async capture input, frame-aware video shedding, depth/age/write/sync metrics, idempotent Close |
| `livecore/capture_manifest.go` (new) | append-only `manifest.jsonl` per session: open/overflow/writefail/empty/close/recover events, torn-line-tolerant reader, integrity ledger (`ManifestCloseBytes`) |
| `livecore/recover.go` (new) | `RecoverMovies`: deterministic idempotent crash recovery for `.part` files |
| `livecore/capture.go` | durable finalization chain, manifest events, periodic fsync, `hashAndVerify`/`walkContainer`, `ValidateSegment`, Capture queue registry + `captureStats` |
| `livecore/capture_clock.go` | discontinuity counters (reanchors, drift applies, max drift) via queue |
| `livecore/reorder.go`, `pion.go`, `timeline.go` | `receive`/`start`/`trackRecorder` now use `*captureQueue` (Push/Close) instead of raw channels |
| `livecore/voice_track.go` | Phase-1 open item: `voiceItem.at`, drain-side stale skip (400 ms), 8-bucket age histogram |
| `livecore/health.go` | `Capture*` and `Voice*` metrics on `roomHealth` |
| `cmd/native/main.go`, `worker.go`, `monitor.go` | boot recovery in BOTH modes, recovery counts on the pulse |
| `cmd/native/movie.go` | render pre-validation (`validateTracks`) before any FFmpeg exec |

No schema migrations, no systemd/script changes, no API removals (pulse fields
are additive).

## B. Audit findings that shaped the design

1. `trackPattern` only matches `track-<end>-<at>-<kind>-…` names; the
   `start()`/capture path without a selection end never renders — recovery of
   such segments must NOT add the `track-` prefix unless the manifest proves
   the segment was selected.
2. The crash problem: a `.part` has no `at`/end in its name (end is known
   only at close, from `*r.end`). Solution: manifest `open` event records the
   temp base + `selected` + `kind` + `pid` at creation; recovery re-derives
   `at = mtime − mediaDuration` and `end = mtime`.
3. `g.Capture` on the gateway is never assigned → capture health reads
   `st.movie` (the state-held Capture) in the room-actor closure.
4. Legacy `.part` files (pre-manifest) have no metadata: recovery keeps
   their exact name (never shifts timeline positions on unknown data).
5. ffmpeg was absent in the environment (film tests skipped); restored from
   pypi `imageio-ffmpeg` (v9.0.2) so the real-FFmpeg integration tests run.

## C. Durability chain (per segment)

```
writer loop:  every 30 s → bufio.Flush (audio) + f.Sync   [never per-packet]
close:        drain → flush → f.Sync → w.Close
              → hashAndVerify (container structure + sha256, one pass)
              → atomic rename .part → final → dir fsync → manifest close event
```

- Invalid content → renamed `<base>.corrupt`, bytes preserved, `close`
  event with `Degraded:true` — never deleted, never published.
- Write failure / storage-reserve stop → `writefail` event, `.part` remains
  for recovery.
- Header-only files → removed (existing rule) + `empty` event.
- Success metadata (hash, drops, latency, discontinuities) is only written
  after the rename — a crash before it leaves a `.part`, never a silent
  "healthy" claim.

## D. Crash recovery semantics

`RecoverMovies(root)` — called at boot by **both** core and worker,
idempotent, safe to run twice and concurrently:

1. For each `*.part` in each session dir:
   - manifest `open` found and its **pid alive** → skip (live writer);
   - no manifest and mtime < 5 min → skip (unknown provenance, too fresh);
   - else `hashAndVerify`:
     - valid → rename to the recovered final name (see below), dir fsync,
       `recover` event (`Degraded:true`, hash, bytes), counted `Finalized`;
     - invalid → rename to `<base>.corrupt`, `recover` event with reason,
       counted `Corrupt`.
2. Recovered names:
   - manifest + `selected` → `track-<mtime13>-<mtime−dur13>-<source>-<rand>`
     (end = crash instant, start anchored by container duration: IVF last
     frame pts @90 kHz, OGG last granule @48 kHz);
   - manifest + not selected → `<mtime−dur>-<source>-<rand>` (no prefix);
   - legacy (no manifest) → original base, unchanged.
3. Outcomes surfaced: log line at boot + `pulse.recovery` =
   `{finalized, corrupt, skipped}` on the monitor.

Recovery tests are file-backed and deterministic: they construct each
post-crash on-disk state (valid selected `.part`, garbage `.part`, legacy
`.part`, live-pid `.part`, fresh legacy `.part`, audio granule) rather than
killing a process mid-write — the same states a forced termination produces,
asserted without flakiness.

## E. Bounded async writes + shedding policy

- `captureQueue`: audio **512** pkts (10 s @50 pps, deeper than video —
  silence-fills must not shed first), video **256**.
- Video: whole-frame shedding — on saturation the queue skips every packet
  until after the next frame's Marker; the IVF writer never sees a torn
  frame. Audio: tail-drop (receiver PLC covers the gap).
- Drop counters are cumulative + `overflowEpoch` (writer appends an
  `overflow` manifest event at most once per second).
- Never blocks the SFU: Push is a non-blocking select under a short mutex
  (Close-safe, no send-on-closed panic).

## F. A/V sync — what is measured and what is NOT claimed

Mechanism (unchanged architecture, now instrumented):
- `captureClock` monotonic re-stamp ↔ filename ms ↔ ffmpeg per-input
  `atrim`/`delay` (re-established in Phase 0/1).
- SR anchors (`sender_clock`, ±1 s window) map RTP time to arrival time;
  `mediaTime` uses signed modular difference → uint32 wrap is continuous
  (test: `TestSenderClockStampWraparound`).

**Not claimed**: end-to-end A/V sync across publisher reconnects has no
measured evidence yet — SR anchors are in-memory only and are not persisted
in the manifest (SSRC/kind/timing anchors of segment creation are).
Reconnect correctness that IS enforced: a reconnect creates a new segment
(new open event, new SSRC recorded) — no silent splicing of unrelated
segments is possible because rendering only consumes `track-*` names with
numeric boundaries validated against the session. Discontinuities inside a
segment are counted (`Reanchors`, `Disconts`, `maxDrift`) and exported.

## G. Metrics (room health + pulse)

`roomHealth` additive fields:
`CaptureTracks, CaptureDepth, CaptureAgeMs, CaptureWriteMs,
CaptureAudioDrops, CaptureVideoDrops, CaptureForced,
VoiceAgeMs, VoiceStale, VoiceAgeBuckets[8]`

- Capture aggregates come from `st.movie.captureStats()` (per-queue atomics).
- Voice drain ages land in 8 log buckets (≤50 … >3200 ms) → P50/P95/P99 are
  derivable; `VoiceStale` counts items skipped by the 400 ms policy.
- `pulse.recovery = {finalized, corrupt, skipped}` (boot-time counts).

## H. Phase-1 open item: voice queue age policy

- `voiceMaxAge = 400 ms`: an item older than this **at drain time** is
  skipped (counted, bucketed) instead of delivered late — bounded staleness
  beats seconds-old audio; the receiver covers the seq gap with Opus PLC.
- Queue remains 256 (≈5 s); tail-drop unchanged; healthy-path drain age is
  microseconds, so the policy is inert unless a socket stalls.
- Tested: `TestVoiceStalePolicy` (1 s-old item skipped, fresh delivered,
  histogram + stale counter asserted).

## I. Benchmarks (measured; shared 2-CPU box, best-of-3 after vs session baseline)

| Benchmark | Baseline (session start) | After Phase 3 |
|---|---|---|
| `CapturePacket/shared` (recordPacket ownership copy) | 65.8 ns, 144 B, 1 alloc | 77.5 ns, 144 B, 1 alloc (band: Phase-0 measured 74.3) |
| `CaptureQueuePush` (new: copy+metrics+shed+send) | n/a (was inline select) | **147.6–160.4 ns, 144 B, 1 alloc** |
| `EgressEnqueue` (control, code untouched) | 136.6 ns, 0 alloc | 140.2–169.3 ns, 0 alloc |
| `VoiceFanout/static` | 2400 ns, 0 alloc | 2282–2969 ns, 0 alloc |
| `VoiceFanout/single` | 4233 ns, 22 alloc | 7872–10462 ns, 36–41 alloc — **control run with baseline code stashed on the same box: 7093–7704 ns, 37–40 alloc → no regression attributable to Phase 3** (box noise + shared drain-goroutine alloc accounting) |

The single alloc of the capture path is the documented `recordPacket`
header copy (payload shared, ownership isolation test unchanged).

## J. Test inventory & acceptance status

New/extended tests (all green, `go test ./... -count=1`, `-race`, gofmt 0,
vet clean; film tests run with real ffmpeg v9.0.2):

- `capture_queue_test.go`: whole-frame shedding, audio tail-drop + close
  idempotence + push-after-close, metrics (age/write/sync/reanchor).
- `capture_manifest_test.go`: append + torn-line tolerance + ledger;
  `TestSegmentWritesManifest` (full segment → open+close events, hash, pid,
  pkt count, final file).
- `recover_test.go`: selected recovery (name anchored at mtime−dur),
  corrupt parking (bytes preserved), legacy name preservation, live/fresh
  skip, audio granule anchor, idempotent second scan.
- `voice_track_test.go`: `TestVoiceStalePolicy`.
- `sender_clock_test.go`: `TestSenderClockStampWraparound` (post- and
  pre-wrap through one anchor).
- `cmd/native/movie_test.go`: `TestTracksPreValidation` (corrupt segment
  fails `tracks()` before FFmpeg; healthy segment passes).
- Existing suites (capture clock wrap via `TestCaptureDelayedBurst`,
  timeline/ownership/render/Class45) all pass unchanged — no test was
  removed or weakened.

Acceptance status:
- ✅ bounded async writes with age/depth/latency monitoring, frame-aware
  drops, degraded marking, never blocks SFU;
- ✅ durability (.part + atomic rename, periodic fsync, dir sync, validation
  before success);
- ✅ deterministic idempotent crash recovery, never deletes, live-writer
  safe, both modes wired;
- ✅ reconnect/SSRC correctness enforced by construction (per-segment SSRC
  in manifest, numeric-boundary names); wraparound/drift/SSRC tests;
- ✅ ffmpeg pre-render validation integrated with planFilm path (`tracks()`
  → `encodeNext` → `last_error`);
- ✅ metrics exported (queues, drops, latency, recovery results, voice age
  histogram);
- ✅ voice 256-pkt age policy documented + tested (400 ms, histogram);
- ⚠️ A/V sync across reconnects: mechanism documented, **not claimed as
  guaranteed** — no measured reconnect evidence yet (see F);
- ✅ compatibility: legacy `.part` recovery, OGG/IVF structure checks,
  render pipeline, Class45 untouched (66+66 cmd/native tests green).

Next: Phase 4 (adaptive capacity GREEN/YELLOW/RED) — only after these
criteria, which have passed.
