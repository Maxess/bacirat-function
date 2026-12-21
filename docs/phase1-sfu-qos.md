# PHASE 1 — SFU PERFORMANCE & ADVANCED QoS (implemented)

Part of the Baci production-grade transformation. Baseline: `docs/phase0-audit.md`
(0.2.29, all tests + `-race` green before any change).

## What changed (files)

| File | Change |
|---|---|
| `livecore/egress.go` **(new)** | `egressTrack`: per-subscriber bounded egress for shared publisher tracks. Replaces the synchronous `TrackLocalStaticRTP` bindings loop. Same interface (ID/StreamID/RID/Kind/Bind/Unbind/WriteRTP) ⇒ SDP, negotiation and ReplaceTrack flows unchanged. |
| `livecore/voice_track.go` | Lane listener tracks now write through a bounded queue (256 packets ≈ 5 s) with one drain goroutine; the socket write no longer runs under the lane clock, so a stalled listener cannot delay the lane's other listeners. Header rewrite (SSRC/PT/padding) and single-bind/`ErrDenied` contract preserved. |
| `livecore/pion.go` | Publisher links create an `egressTrack` (recovery callback = coalesced PLI via `link.keyframe`); lane links keep `voiceTrack` (now async); new `link.inDrops` counter for ingress overflow. |
| `livecore/reorder.go` | Ingress queue overflow increments `inDrops` (previously invisible). |
| `livecore/health.go` | New room-health metrics: `InDrops`, `EgressDrops`, `EgressForced`, `VoiceDrops`, `SlowRx`, plus per-publisher `Egress` detail rows (bindings, queue depth, drops, forced, slow) under `details=1`. |
| `livecore/egress_test.go` **(new)** | 6 tests + benchmark (below). |
| `livecore/voice_track_test.go` | Adapted to the async delivery contract — **every original assertion kept**, waits added. |

## Design decisions

- **Per-destination queues, one drain goroutine per binding** — a slow
  subscriber fills only its own queue; other subscribers, the audio lanes,
  reorder and capture are unaffected (the publisher reader only snapshots an
  atomic binding list and enqueues).
- **Queue bounds** derived from the quality presets' encoder caps
  (camera ≤ 350 kbps, screen ≤ 500 kbps ⇒ ≤ ~55 pps): video 160 packets
  ≈ 2.9 s, audio 256 ≈ 5 s. No unbounded media buffering exists.
- **Codec-aware video shedding**: frames are dropped only whole, only at
  frame boundaries (enter skip when the queue crosses 3/4 full at a frame
  start; a queue-full burst finishes dropping the current frame). Never an
  arbitrary mid-frame VP8 drop.
- **Recovery**: the first packet enqueued after a skip episode requests a
  publisher keyframe (PLI) with a 2 s per-binding cooldown, so a chronically
  slow receiver cannot create sustained keyframe pressure. PLI itself goes
  through the existing 150 ms coalescer (`link.keyframe`).
- **Audio policy**: tail-drop, no frame logic, never reorders (single FIFO
  drain per listener).
- **Allocation-free hot path**: verified `0 allocs/op` (the residual
  channel-waiter parking happens in the drain goroutine, not the reader).

## Tests (all green, including `-race`)

| Test | Proves |
|---|---|
| `TestEgressSlowReceiverIsolation` | gated socket on binding A ⇒ binding B receives all 100 packets in order while A stays within cap+1; reader never blocks |
| `TestEgressFrameBoundaries` | every delivered frame complete (5/5), skipped frames whole, slow state observable, recovery PLI fired on resume |
| `TestEgressOrderAndHeaderRewrite` | per-binding SSRC/PT rewrite, FIFO order, publisher packet never mutated |
| `TestEgressAudioTailDrop` | audio sheds by tail-drop only (no forced/slow accounting) within cap/cap+1 |
| `TestEgressUnbindStopsDelivery` | no delivery after Unbind, double-Unbind fails, rebind starts fresh |
| `TestVoiceBinding` (adapted) | original contract: pre-bind discard, single-bind `ErrDenied`, wrong-Unbind error, header rewrite incl. padding, post-Unbind silence |
| Full suite | `go test ./... -count=1` **PASS** · `go test -race ./... -count=1` **PASS** (128 tests, livecore 66 + native 62) |

## Benchmarks (Xeon 2.60 GHz, measured)

| Benchmark | Result | Meaning |
|---|---|---|
| `BenchmarkEgressEnqueue` | **117–374 ns/op, 0 allocs/op** | publisher reader cost per packet per track (all bindings) |
| `BenchmarkVoiceFanout/static` (raw Pion, sync) | 2 744 ns / 59 listeners ≈ 46 ns each | old-style direct write to a probe (no SRTP) |
| `BenchmarkVoiceFanout/single` (voiceTrack async) | 4 277 ns / 59 ≈ +26 ns each | enqueue overhead per listener; socket time moved to drain goroutines |

Reader hold-time comparison (per video packet, N subscribers): the previous
synchronous fanout performed N interceptor+SRTP+socket writes **on the reader**
(≈ 1–3 µs each in production ⇒ tens–hundreds of µs blocked per packet); the
reader now performs N bounded enqueues (≈ 0.1–0.4 µs each) and never touches a
socket. Socket time moved entirely to per-binding drain goroutines.

## Intentionally unchanged (Phase 0 findings, not defects)

- Role/rights-gated selective forwarding, lane audio topology, reorder window,
  capture queue (256, bounded), NACK/PLI/TWCC interceptor setup — all already
  correct and operational; not rewritten.
- Demand-based video-subscription shedding and GREEN/YELLOW/RED admission →
  Phase 4 (adaptive capacity), not Phase 1.
- TURN relay scenario tests → Phase 6 (`scripts/turnprobe` exists).
- 189-participant load/soak comparison → Phase 6 (`scripts/rotation` harness).
