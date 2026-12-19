#!/usr/bin/env bash
# Isolated fixture only, after soak.py exits. See README for setup.
set -euo pipefail
runner=$(cd "$(dirname "$0")" && pwd)
mkdir "$1"
out=$(realpath "$1")
cd /tmp/bench
mkdir -m700 movies
cp net.json "$out/net-original.json"
restore() { cat "$out/net-original.json" >net.json; }
trap restore EXIT
printf '%s\n' '{"Network":{"SharedUDP":19183},"Movies":"/tmp/bench/movies"}' >net.json
export MARKERS=1
RECORD=1 SWITCH=1 STABLE=1 SECONDS_TEST=60 python3 "$runner/run.py" baci
restore
trap - EXIT
for ext in log jsonl stats;do cp "baci.$ext" "$out/record.$ext";done
rooms=(movies/*)
[[ ${#rooms[@]} == 9 ]]
for d in "${rooms[@]}";do python3 "$runner/../render.py" "$d" "$d/film.mp4";done
rc=0
python3 "$runner/check_sync.py" movies >"$out/sync.json" || rc=1
SECONDS_TEST=300 python3 "$runner/run.py" baci gal
for ext in log jsonl stats;do cp "baci.$ext" "gal.$ext" "$out/";done
python3 "$runner/summary.py" >"$out/comparison.json"
exit "$rc"
