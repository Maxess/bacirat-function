#!/usr/bin/env bash
# Build the native Go/Pion/SQLite replacement binary and its offline checksum.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 022
cd "$(dirname "$0")/../../server/livecore"
out=${1:?Usage: bash release/native/build.sh OUTPUT_DIRECTORY}
mkdir -p "$out"
go_bin=${GO:-go}
modargs=()
# -mod=mod is invalid in workspace mode; a workspace build uses the default
# readonly resolution, which the go.work replaces already satisfy.
if [[ -z ${GOWORK:-} || ${GOWORK} == off ]]; then
  modargs+=(-mod=mod)
fi
if [[ -n ${BACI_GO_MODFILE:-} ]]; then
  modargs+=(-modfile="$BACI_GO_MODFILE")
fi
CGO_ENABLED=1 GOOS=linux GOARCH=amd64 "$go_bin" build \
  "${modargs[@]}" -trimpath -buildvcs=false \
  -tags 'sqlite_omit_load_extension netgo osusergo' \
  -ldflags '-s -w -extldflags=-static' \
  -o "$out/baci-linux-amd64" ./cmd/native
# -n omits the source filename and mtime, making repeated offline builds
# byte-for-byte reproducible when the toolchain and source are identical.
gzip -9 -n -c "$out/baci-linux-amd64" >"$out/baci-linux-amd64.gz"
rm -f -- "$out/baci-linux-amd64"
(cd "$out" && sha256sum baci-linux-amd64.gz >SHA256SUMS)
printf 'Built %s\n' "$out/baci-linux-amd64.gz"
