#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
bash -n install-live.sh
work=$(mktemp -d)
trap 'if [[ -n ${pid:-} ]]; then kill "$pid" || true; wait "$pid" || true; fi; rm -rf "$work"' EXIT
archive=artifacts/livecore-pilot-linux-amd64.tar.gz
echo "$(sed -n 's/^sha=//p' install-live.sh)  $archive" | sha256sum -c -
tar -xzf "$archive" -C "$work" baci-live
mkdir -m700 "$work/log"
origin=https://test.invalid
"$work/baci-live" -origin "$origin" -socket "$work/control.sock" -journal "$work/log" & pid=$!
for i in {1..50}; do [[ -S $work/control.sock ]] && break; sleep .1; done
sed -n "/<<'PY'/,/^PY$/p" install-live.sh | sed "1d;\$d;s|/run/baci-live/|$work/|" > "$work/check.py"
python3 -I "$work/check.py" "$origin"
