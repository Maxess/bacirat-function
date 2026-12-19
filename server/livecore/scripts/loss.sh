#!/usr/bin/env bash
# Inject sequence gaps only in a temporary test binary, never in the release.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
python3 - "$work" <<'PY'
import json, sys
from pathlib import Path
work=Path(sys.argv[1]); src=Path('pion.go').resolve()
s=src.read_text(); anchor='_ = l.track.WriteRTP(pkt)'
assert s.count(anchor)==1
s=s.replace('q := s.capture.start','began := time.Now(); q := s.capture.start').replace(anchor,'''if elapsed:=time.Since(began); l.source==Mic && elapsed>=4*time.Second && elapsed<14*time.Second && pkt.SequenceNumber%5==0 {continue}
                '''+anchor)
(work/'probe.go').write_text(s)
(work/'overlay.json').write_text(json.dumps({'Replace':{str(src):str(work/'probe.go')}}))
PY
go build -overlay="$work/overlay.json" -o "$work/probe" ./cmd/livecore
LOSS_TEST=1 COMPARE=1 node scripts/browser.cjs "$work/probe"
