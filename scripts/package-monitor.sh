#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d);trap 'rm -rf "$tmp"' EXIT
cp server/portal/public/portal.css server/livecore/pilot/{dashboard,monitor,movie}.php server/livecore/scripts/{movie_queue,render}.py server/recorder/transport.py "$tmp/"
{ cat server/livecore/pilot/pion-client.mjs;echo;cat server/livecore/pilot/portal-room.js; } >"$tmp/pion-room.js"
gzip -nc "$tmp/pion-room.js" >"$tmp/pion-room.js.gz"
tar --mtime=@0 --owner=0 --group=0 --mode=644 -czf artifacts/pion-monitor.tar.gz -C "$tmp" portal.css dashboard.php monitor.php movie.php movie_queue.py render.py transport.py pion-room.js pion-room.js.gz
sha256sum artifacts/pion-monitor.tar.gz
