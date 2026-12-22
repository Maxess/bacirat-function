#!/usr/bin/env bash
# One-command remote launcher for a FRESH native replacement only.
# WARNING: this is the legacy Class42 replacement path, not a clean-VPS native
# installer. For a clean VPS use fresh-install-from-github.sh; for an existing
# native installation use install.sh --update. Never use this as an update path.
# BACI_NATIVE_REF may pin downloads to a commit.
set -Eeuo pipefail
ref=${BACI_NATIVE_REF:-arena/2d94c576-bacirat-function}
base='https://api.github.com/repos/Maxess/bacirat-function/contents/release/native'
d=$(mktemp -d)
trap 'rm -rf -- "$d"' EXIT
cd "$d"
for f in install.sh baci-linux-amd64.gz SHA256SUMS; do
  curl -fsSL -H 'Accept: application/vnd.github.raw+json' "$base/$f?ref=$ref" -o "$f"
done
printf 'Native replacement: fresh SQLite; backup and preflight run before any service is stopped.\n' >&2
bash install.sh --check --auto
bash install.sh --replace --auto --confirm REPLACE_NATIVE
