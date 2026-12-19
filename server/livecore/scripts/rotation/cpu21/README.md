# Activity profile (local rotation harness only)

Use the parent rotation fixture including `mixed.ivf`, `low.ivf`, `book_load` dependencies and a clean mode-0700 movies directory per trial. Use the **Class 18 archive binary** for `single` and `dual`, not an engine rebuilt from the latest experimental voice branch. Build `/tmp/load` from the current `scripts/rotation`. The old classroom workload deliberately remains available without `ACTIVITY_PROFILE`; it does not distribute the separate screen to subscribers. In this profile each of nine screen publishers has one subscription from every other participant in its room, including staff. No changes to the production client.

```
export ACTIVITY_PROFILE=1 SECONDS_TEST=210 VOICE_BUNDLE=1 CLASSROOM=1 CLASS15=1
export PIN_CORES=1 PUPILS300=1 METER=1 PREVIEW=1 TIMELINE=1 THUMBNAILS=1
# From /tmp/bench, with the absolute rotation directory in $runner:
SERVER_TWO_CORES=0 python3 "$runner/run.py" baci
# Preserve baci.stats and baci.jsonl, then reset fixtures, and repeat with SERVER_TWO_CORES=1.
```

Both use GOMAXPROCS=2. The generator is pinned to core 1, server to 0 or 0,1. Receive buffer ceiling 4194304. Both VP8 camera and screen use the 320x180 10 fps test clip. The first camera has a second 256x144 8 fps layer. The second camera uses mixed.ivf. Screen audio and board archive tracks transmit only during full. Six microphones per room are connected; `one` drives the first, `three` alternates groups of three. Timeline capture stays configured throughout. Inactive means sample transmission paused, **not** tracks disconnected. Board includes chat and page events; the separate local PDF fixture starts once after READY. No recording on/off comparison. The initial warmup is not part of the measured window.

For `rtcp`, use the single-core settings with Class 18 source at 9b32540 and change only `report.NewSenderInterceptor()` in `downstream.go` to `report.NewSenderInterceptor(report.SenderInterval(2*time.Second))` (add `time` import). Build using Go 1.25.5 with CGO_ENABLED=0, -trimpath -buildvcs=false -ldflags='-s -w'. This is a diagnostic experiment, not a recommended deployment.

`python3 metrics.py` reads the retained raw samples. Each activity runs twice, in opposing order. CPU is process CPU seconds per elapsed second × 100, not machine utilization. We discard about two seconds on either side of each window. RTP counts use the full marker-to-marker interval and can include delayed packets from the previous activity. Do not add these means to estimate capacity.
