#!/usr/bin/env bash
# Reproducible offline native install/update bundle. Existing bundles are never overwritten.
# BACI_NATIVE_UNSIGNED=1 creates an explicit unsigned directory payload (no
# RELEASE.json); installers require BACI_NATIVE_ALLOW_UNSIGNED=1 for that mode.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 022
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
unsigned=${BACI_NATIVE_UNSIGNED:-0}
[[ $unsigned == 0 || $unsigned == 1 ]] || { echo 'BACI_NATIVE_UNSIGNED must be 0 or 1' >&2; exit 1; }
if [[ $unsigned == 1 && -n ${BACI_NATIVE_SIGNING_KEY:-} ]]; then
  echo 'Choose either BACI_NATIVE_UNSIGNED=1 or BACI_NATIVE_SIGNING_KEY' >&2
  exit 1
fi
out=${1:-$repo/artifacts/baci-native-replacement-0.2.30}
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
install -m755 "$repo/release/native/fresh-install.sh" "$bundle/fresh-install.sh"
install -m755 "$repo/release/native/fresh-install-from-github.sh" "$bundle/fresh-install-from-github.sh"
install -m755 "$repo/release/native/update-from-github.sh" "$bundle/update-from-github.sh"
install -m755 "$repo/release/native/update.sh" "$bundle/update.sh"
install -m755 "$repo/release/native/easy-install.sh" "$bundle/easy-install.sh"
install -m755 "$repo/release/native/school-bridge.sh" "$bundle/school-bridge.sh"
install -m755 "$repo/release/native/verify_release.py" "$bundle/verify_release.py"
install -m755 "$repo/release/native/sqlite_state.py" "$bundle/sqlite_state.py"
install -m644 "$repo/release/native/README.fa.md" "$bundle/README.fa.md"
install -m644 "$repo/release/native/PARITY.fa.md" "$bundle/PARITY.fa.md"
install -D -m644 "$repo/server/livecore/pilot/GO-LICENSE" "$bundle/licenses/GO-LICENSE"
install -D -m644 "$repo/release/class45/sqlite-driver-LICENSE" "$bundle/licenses/sqlite-driver-LICENSE"
install -D -m644 "$repo/release/native/books/pdf.LICENSE.txt" "$bundle/licenses/pdfjs-LICENSE.txt"
# RELEASE.json is the signed inventory root. A signing key is an external
# provisioning input and is never copied into the bundle or its manifest.
# An unsigned preview deliberately has no RELEASE.json: fresh-install.sh and
# update.sh then require the explicit BACI_NATIVE_ALLOW_UNSIGNED=1 opt-in.
if [[ $unsigned == 1 ]]; then
  printf 'Unsigned preview: installers require BACI_NATIVE_ALLOW_UNSIGNED=1.\n' >&2
else
  python3 "$repo/release/native/verify_release.py" write-manifest "$bundle" --revision "${BACI_NATIVE_REVISION:-1}"
  if [[ -n ${BACI_NATIVE_SIGNING_KEY:-} ]]; then
    python3 "$repo/release/native/verify_release.py" sign "$bundle/RELEASE.json" \
      --key "$BACI_NATIVE_SIGNING_KEY" --output "$bundle/RELEASE.sig"
  fi
fi
tar -C "$stage" --sort=name --mtime=@0 --owner=0 --group=0 \
  -cf - "$(basename "$out")" | gzip -9 -n >"$out.tar.gz"
(cd "$(dirname "$out")" && sha256sum "$(basename "$out.tar.gz")" >"$(basename "$out.tar.gz").sha256")
printf 'Bundle: %s\nChecksum: %s\n' "$out.tar.gz" "$out.tar.gz.sha256"
