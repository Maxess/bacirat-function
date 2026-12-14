#!/usr/bin/env bash
set -euo pipefail
umask 077
case ${1:-} in
 --upgrade-check|--upgrade|--full|--check|--install|--fresh-media) mode=$1; shift;;
 *) echo 'Usage: bash install-portal.sh --upgrade-check | --upgrade | --full | --check | --install | --fresh-media [media options]'; exit 2;;
esac
archive=baci-portal-0.5.2-rc1.tar.gz
sha=7b296e24b843a20d9a54eb472321037c3955a66f1d057ade2c8dc92d69f2be60
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
if [[ -f $(dirname "$0")/artifacts/$archive ]]; then
 cp "$(dirname "$0")/artifacts/$archive" "$work/package"
else
 curl -fsSL --proto '=https' --retry 3 "https://raw.githubusercontent.com/Maxess/bacirat-function/arena/d9fb567b-bacirat-function/artifacts/$archive" -o "$work/package"
fi
echo "$sha  $work/package" | sha256sum -c -
tar -xzf "$work/package" -C "$work" --no-same-owner
bash -n "$work/server/portal/setup.sh"
if [[ $mode == --fresh-media ]]; then
 bash "$work/install-vps.sh" "$@"
else
 bash "$work/server/portal/setup.sh" "$mode"
fi
