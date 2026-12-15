#!/usr/bin/env bash
set -euo pipefail
umask 077
case ${1:---easy} in
 --room) mode=--room;;
 --easy) mode=--easy;;
 --upgrade-check|--upgrade|--full|--check|--install|--fresh-media) mode=$1; shift;;
 *) echo 'Usage: bash install-portal.sh --room | --easy | --upgrade-check [--detached] | --upgrade [--detached] | --full | --check | --install | --fresh-media [media options]'; exit 2;;
esac
archive=baci-portal-0.5.26-rc1.tar.gz
sha=69d56f5f888160fd8bd4b9831b043ed73e5179c6be0b9f71cf656a844cba7c51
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
if [[ $mode == --room ]]; then
 bash "$work/server/portal/room-update.sh"
elif [[ $mode == --easy ]]; then
 bash "$work/server/portal/easy.sh"
elif [[ $mode == --fresh-media ]]; then
 bash "$work/install-vps.sh" "$@"
else
 bash "$work/server/portal/setup.sh" "$mode" "$@"
fi
