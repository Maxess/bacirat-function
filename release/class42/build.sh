#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
out=${1:?Output directory required}
mkdir -p "$out"; out=$(realpath "$out")
w=$(mktemp -d); trap 'rm -rf -- "$w"' EXIT
mkdir -p "$w/media" "$w/class42"
tar xzf artifacts/pion-media.tar.gz -C "$w/media"
python3 -I release/class42/pion_only.py "$w/media"
for f in "$w/media"/overlay/{server/portal/public/index,school-addon/upload/online-classroom/{api,index,room-view}}.php; do
  if command -v php >/dev/null; then php -l "$f"; fi
done
pkg=$w/class42
cp artifacts/pion-monitor.tar.gz release/class42/{install.sh,probe.sh,README.fa.md} "$pkg/"
tar --sort=name --mtime=@0 --owner=0 --group=0 -C "$w/media" -czf "$pkg/pion-media.tar.gz" overlay baci-live baci-movies.service baci-movies.timer GORILLA-LICENSE GO-LICENSE licenses server
cp update-media.sh "$pkg/update-media.sh"
sha=$(sha256sum "$pkg/pion-media.tar.gz" |cut -d' ' -f1)
sed -i "s/^sha=.*/sha=$sha/;s/^local42=0/local42=1/" "$pkg/update-media.sh"
(cd "$pkg"; sha256sum pion-*.tar.gz update-media.sh probe.sh >SHA256SUMS; bash -n install.sh; bash -n update-media.sh)
tar --sort=name --mtime=@0 --owner=0 --group=0 -C "$w" -czf "$out/class42-linux-amd64.tar.gz" class42
(cd "$out"; sha256sum class42-linux-amd64.tar.gz >SHA256SUMS; cat SHA256SUMS)
