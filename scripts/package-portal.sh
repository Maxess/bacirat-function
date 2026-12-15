#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
archive=artifacts/baci-portal-0.5.10-rc1.tar.gz
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
lib=$stage/server/migration
mkdir -p "$lib/payload"
cp server/offline/setup.py server/admission.py server/metrics.py "$lib/"
cp server/install.py "$lib/vps_media.py"
cp server/recorder/transport.py "$lib/payload/baci-classroom-recorder-school-http-v0.4.23.py"
tar --exclude=__pycache__ --sort=name --mtime=@0 --owner=0 --group=0 -czf "$archive" server/portal school-addon/upload/online-classroom artifacts/school-classroom-plugin-v0.4.44.zip install-vps.sh -C "$stage" server/migration
sha256sum "$archive"
