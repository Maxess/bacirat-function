#!/usr/bin/env bash
set -euo pipefail
umask 077
case ${1:---easy} in
 --room) mode=--room;;
 --easy) mode=--easy;;
 --upgrade-check|--upgrade|--full|--check|--install|--fresh-media) mode=$1; shift;;
 *) echo 'Usage: bash install-portal.sh --room | --easy | --upgrade-check [--detached] | --upgrade [--detached] | --full | --check | --install | --fresh-media [media options]'; exit 2;;
esac
archive=baci-portal-0.5.14-rc1.tar.gz
sha=9b7d7a547aff161ce9fcd273788be6aa33e4a3c95dafb8aa505886fdf8d36a60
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
