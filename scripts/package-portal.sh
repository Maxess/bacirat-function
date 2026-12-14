#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
archive=artifacts/baci-portal-0.5.0-preview.tar.gz
tar --sort=name --mtime=@0 --owner=0 --group=0 -czf "$archive" server/portal school-addon/upload/online-classroom artifacts/school-classroom-plugin-v0.4.44.zip install-vps.sh
sha256sum "$archive"
