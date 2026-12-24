#!/usr/bin/env bash
# Download a pinned native payload and run the non-destructive clean-VPS installer.
# This is not an update or legacy replacement launcher. A signed archive is
# verified by verify_release.py; unsigned mode verifies SHA256SUMS and requires
# the explicit BACI_NATIVE_ALLOW_UNSIGNED=1 compatibility opt-in.
set -Eeuo pipefail
umask 077
export PATH=${BACI_NATIVE_PATH:-/usr/sbin:/usr/bin:/sbin:/bin}

ref=${BACI_NATIVE_REF:-arena/2d94c576-bacirat-function}
unsigned=${BACI_NATIVE_UNSIGNED:-0}
case $ref in
  ''|/*|*..*|*[!A-Za-z0-9._/-]*) printf 'Invalid BACI_NATIVE_REF; use a full commit or a simple branch name.\n' >&2; exit 1 ;;
esac
[[ $unsigned == 0 || $unsigned == 1 ]] || { printf 'Invalid BACI_NATIVE_UNSIGNED; use 0 or 1.\n' >&2; exit 1; }
for cmd in curl mktemp bash env rm python3; do command -v "$cmd" >/dev/null || { printf 'Missing %s\n' "$cmd" >&2; exit 1; }; done

usage() {
  cat <<'EOF'
Usage (run with sudo for --apply):
  bash fresh-install-from-github.sh --check --host HOST --cert FULLCHAIN.pem --key PRIVATE.pem
  bash fresh-install-from-github.sh --apply --confirm INSTALL_NATIVE \
    --host HOST --cert FULLCHAIN.pem --key PRIVATE.pem

BACI_NATIVE_REF selects a Git commit or branch (default: the native 0.2.30
PR branch). For production, pin the full commit and retain the downloaded
archive, public key and verification output in your release records.

BACI_NATIVE_UNSIGNED=1 selects the unsigned repository payload instead of the
signed 0.2.30 archive. It verifies SHA256SUMS and sets the explicit
BACI_NATIVE_ALLOW_UNSIGNED=1 compatibility mode; it is not a signed release.

All arguments after the launcher options are passed to fresh-install.sh.
The launcher downloads a temporary copy; it never uses --replace or easy-install.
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
  curl -fsSL --proto '=https' --proto-redir '=https' -H 'Accept: application/vnd.github.raw+json' \
    --get --data-urlencode "ref=$ref" "$base/$path" -o "$work/$output"
  [[ -s $work/$output && -f $work/$output && ! -L $work/$output ]] || {
    printf 'Downloaded file is empty or unsafe: %s\n' "$path" >&2; exit 1;
  }
}
if [[ $unsigned == 1 ]]; then
  # An unsigned payload is a directory, not a signed archive. Fetch exactly the
  # files needed by fresh-install.sh and verify the same two-file inventory as
  # update-from-github.sh before invoking it. No RELEASE.json is downloaded.
  fetch release/native/fresh-install.sh fresh-install.sh
  fetch release/native/verify_release.py verify_release.py
  fetch release/native/sqlite_state.py sqlite_state.py
  fetch release/native/baci-linux-amd64.gz baci-linux-amd64.gz
  fetch release/native/SHA256SUMS SHA256SUMS
  fetch release/native/books/pdf-resources.zip books/pdf-resources.zip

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

  printf 'Native fresh install: verifying the unsigned repository payload with explicit legacy compatibility mode.\n' >&2
  env -u BACI_NATIVE_ARCHIVE -u BACI_NATIVE_PUBLIC_KEY \
    BACI_NATIVE_PACKAGE_DIR="$work" BACI_NATIVE_ALLOW_UNSIGNED=1 \
    bash "$work/fresh-install.sh" "$@"
  exit
fi

# Signed mode remains the default for compatibility with the existing 0.2.30
# release. Only the installer and verifier come from the source ref; the
# binary, PDF runtime and SQLite helper come from the signed payload itself.
fetch release/native/fresh-install.sh fresh-install.sh
fetch release/native/verify_release.py verify_release.py
fetch artifacts/baci-native-replacement-0.2.30.tar.gz baci-native-replacement-0.2.30.tar.gz
fetch artifacts/baci-native-replacement-0.2.30.public-key.pem baci-native-replacement-0.2.30.public-key.pem

printf 'Native fresh install: verifying the signed 0.2.30 payload before preflight.\n' >&2
# Do not allow an inherited unsigned-directory or package-dir mode to bypass
# the archive verification selected here.
env -u BACI_NATIVE_PACKAGE_DIR -u BACI_NATIVE_ALLOW_UNSIGNED -u BACI_NATIVE_UNSIGNED \
  BACI_NATIVE_ARCHIVE="$work/baci-native-replacement-0.2.30.tar.gz" \
  BACI_NATIVE_PUBLIC_KEY="$work/baci-native-replacement-0.2.30.public-key.pem" \
  bash "$work/fresh-install.sh" "$@"
