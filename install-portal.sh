#!/usr/bin/env bash
set -euo pipefail
umask 077
case ${1:-} in
 --full|--check|--install|--fresh-media) mode=$1; shift;;
 *) echo 'Usage: bash install-portal.sh --full | --check | --install | --fresh-media [media options]'; exit 2;;
esac
archive=baci-portal-0.5.1-rc1.tar.gz
sha=a8846efb96b252b1d85ca68b323b56b79d76ee18b43a61cc931bad4dfae0d2dd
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
