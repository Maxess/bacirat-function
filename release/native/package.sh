#!/usr/bin/env bash
# Reproducible offline native replacement bundle. Existing bundles are never overwritten.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
out=${1:-$repo/artifacts/baci-native-replacement-0.2.0}
[[ $out == /* ]] || out=$PWD/$out
for path in "$out" "$out.tar.gz" "$out.tar.gz.sha256"; do
  [[ ! -e $path && ! -L $path ]] || { echo "Refusing to overwrite: $path" >&2; exit 1; }
done
mkdir -p "$(dirname "$out")"
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
bundle=$stage/$(basename "$out")
mkdir -p "$bundle"
bash "$repo/release/native/build.sh" "$bundle"
install -m755 "$repo/release/native/install.sh" "$bundle/install.sh"
install -m644 "$repo/release/native/README.fa.md" "$bundle/README.fa.md"
install -D -m644 "$repo/server/livecore/pilot/GO-LICENSE" "$bundle/licenses/GO-LICENSE"
install -D -m644 "$repo/release/class45/sqlite-driver-LICENSE" "$bundle/licenses/sqlite-driver-LICENSE"
tar -C "$stage" --sort=name --mtime=@0 --owner=0 --group=0 \
  -czf "$out.tar.gz" "$(basename "$out")"
(cd "$(dirname "$out")" && sha256sum "$(basename "$out.tar.gz")" >"$(basename "$out.tar.gz").sha256")
printf 'Bundle: %s\nChecksum: %s\n' "$out.tar.gz" "$out.tar.gz.sha256"
