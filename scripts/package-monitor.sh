#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
tar --mtime=@0 --owner=0 --group=0 --mode=644 -czf artifacts/pion-monitor.tar.gz -C server/livecore/pilot dashboard.php monitor.php movie.php -C ../scripts movie_queue.py
sha256sum artifacts/pion-monitor.tar.gz
