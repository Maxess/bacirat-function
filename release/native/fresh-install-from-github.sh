#!/usr/bin/env bash
# Download a pinned native payload and run the non-destructive clean-VPS installer.
# This is not an update or legacy replacement launcher. The signed archive is
# verified by verify_release.py before any target path or service is changed.
set -Eeuo pipefail
umask 077
export PATH=${BACI_NATIVE_PATH:-/usr/sbin:/usr/bin:/sbin:/bin}

ref=${BACI_NATIVE_REF:-arena/2d94c576-bacirat-function}
case $ref in
  ''|/*|*..*|*[!A-Za-z0-9._/-]*) printf 'Invalid BACI_NATIVE_REF; use a full commit or a simple branch name.\n' >&2; exit 1 ;;
esac
for cmd in curl mktemp bash env rm; do command -v "$cmd" >/dev/null || { printf 'Missing %s\n' "$cmd" >&2; exit 1; }; done

usage() {
  cat <<'EOF'
Usage (run with sudo for --apply):
  bash fresh-install-from-github.sh --check --host HOST --cert FULLCHAIN.pem --key PRIVATE.pem
  bash fresh-install-from-github.sh --apply --confirm INSTALL_NATIVE \
    --host HOST --cert FULLCHAIN.pem --key PRIVATE.pem

BACI_NATIVE_REF selects a Git commit or branch (default: the native 0.2.30
PR branch). For production, pin the full commit and retain the downloaded
archive, public key and verification output in your release records.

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
  curl -fsSL --proto '=https' -H 'Accept: application/vnd.github.raw+json' \
    --get --data-urlencode "ref=$ref" "$base/$path" -o "$work/$output"
  [[ -s $work/$output && -f $work/$output && ! -L $work/$output ]] || {
    printf 'Downloaded file is empty or unsafe: %s\n' "$path" >&2; exit 1;
  }
}
# Only the new installer and verifier are fetched from the source ref. The
# binary, PDF runtime and SQLite helper come from the signed payload itself.
fetch release/native/fresh-install.sh fresh-install.sh
fetch release/native/verify_release.py verify_release.py
fetch artifacts/baci-native-replacement-0.2.30.tar.gz baci-native-replacement-0.2.30.tar.gz
fetch artifacts/baci-native-replacement-0.2.30.public-key.pem baci-native-replacement-0.2.30.public-key.pem

printf 'Native fresh install: verifying the signed 0.2.30 payload before preflight.\n' >&2
# Do not allow an inherited unsigned-directory or package-dir mode to bypass
# the archive verification selected here.
env -u BACI_NATIVE_PACKAGE_DIR -u BACI_NATIVE_ALLOW_UNSIGNED \
  BACI_NATIVE_ARCHIVE="$work/baci-native-replacement-0.2.30.tar.gz" \
  BACI_NATIVE_PUBLIC_KEY="$work/baci-native-replacement-0.2.30.public-key.pem" \
  bash "$work/fresh-install.sh" "$@"
