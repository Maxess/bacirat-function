#!/usr/bin/env bash
# Download and run an update for an existing native baci.service from GitHub.
# This is not a fresh installer and never selects the destructive --replace path.
# The repository payload is the supported unsigned legacy package format. The
# launcher verifies SHA256SUMS and makes the unsigned opt-in explicit; signed
# production releases should use update.sh with BACI_NATIVE_ARCHIVE instead.
set -Eeuo pipefail
export PATH=${BACI_NATIVE_PATH:-/usr/sbin:/usr/bin:/sbin:/bin}
umask 077

ref=${BACI_NATIVE_REF:-arena/2d94c576-bacirat-function}
case $ref in
  ''|/*|*..*|*[!A-Za-z0-9._/-]*) printf 'Invalid BACI_NATIVE_REF; use a full commit or a simple branch name.\n' >&2; exit 1 ;;
esac
for cmd in curl mktemp bash env rm python3 gzip sha256sum; do
  command -v "$cmd" >/dev/null || { printf 'Missing %s\n' "$cmd" >&2; exit 1; }
done

usage() {
  cat <<'EOF'
Usage (run with sudo for --apply):
  bash update-from-github.sh --check
  bash update-from-github.sh --apply --confirm UPDATE_NATIVE [--backup-dir PATH]

BACI_NATIVE_REF selects a Git commit or branch (default: the native PR branch).
For production, pin the full commit and retain the downloaded checksum output.

The launcher downloads update.sh, sqlite_state.py, baci-linux-amd64.gz,
SHA256SUMS and books/pdf-resources.zip from that same ref. It verifies the
package checksums before running update.sh. The repository package has no
signed RELEASE.json, so the launcher deliberately uses the supported legacy
compatibility opt-in BACI_NATIVE_ALLOW_UNSIGNED=1. Use update.sh with a signed
archive and its public key for the signed production release path.

This updates only an existing native installation. Do not use it for a clean
VPS or a legacy Class42 replacement; those have separate installer paths.
EOF
}
if [[ ${1:-} == -h || ${1:-} == --help ]]; then usage; exit 0; fi
if [[ $# -eq 0 ]]; then usage >&2; exit 1; fi

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
base='https://api.github.com/repos/Maxess/bacirat-function/contents'
fetch() {
  local path=$1 output=$2
  mkdir -p "$work/$(dirname -- "$output")"
  curl -fsSL --proto '=https' --proto-redir '=https' \
    -H 'Accept: application/vnd.github.raw+json' \
    --get --data-urlencode "ref=$ref" "$base/$path" -o "$work/$output"
  [[ -s $work/$output && -f $work/$output && ! -L $work/$output ]] || {
    printf 'Downloaded file is empty or unsafe: %s\n' "$path" >&2; exit 1;
  }
}
fetch release/native/update.sh update.sh
fetch release/native/sqlite_state.py sqlite_state.py
fetch release/native/baci-linux-amd64.gz baci-linux-amd64.gz
fetch release/native/SHA256SUMS SHA256SUMS
fetch release/native/books/pdf-resources.zip books/pdf-resources.zip

# Validate the checksum inventory before invoking the updater. update.sh repeats
# the same validation immediately before any installation change.
python3 - "$work" <<'PY'
import hashlib
from pathlib import Path
import re
import sys
root = Path(sys.argv[1])
lines = (root / 'SHA256SUMS').read_text().splitlines()
expected = {'baci-linux-amd64.gz', 'books/pdf-resources.zip'}
seen = set()
for raw in lines:
    if not raw:
        continue
    match = re.fullmatch(r'([0-9a-fA-F]{64}) [ *](.+)', raw)
    if not match:
        raise SystemExit('unsafe SHA256SUMS line')
    digest, name = match.groups()
    parts = name.split('/')
    if (name in seen or name.startswith('/') or '\\' in name or
            any(part in ('', '.', '..') for part in parts) or
            name not in expected):
        raise SystemExit('unsafe or unexpected package path: ' + name)
    seen.add(name)
    path = root / name
    if not path.is_file() or path.is_symlink():
        raise SystemExit('missing package file: ' + name)
    if hashlib.sha256(path.read_bytes()).hexdigest() != digest.lower():
        raise SystemExit('package checksum mismatch: ' + name)
if seen != expected:
    raise SystemExit('incomplete package checksum inventory')
PY

printf 'Native GitHub update: verifying the unsigned repository payload with explicit legacy compatibility mode.\n' >&2
env -u BACI_NATIVE_ARCHIVE -u BACI_NATIVE_PUBLIC_KEY \
  BACI_NATIVE_PACKAGE_DIR="$work" BACI_NATIVE_ALLOW_UNSIGNED=1 \
  bash "$work/update.sh" "$@"
