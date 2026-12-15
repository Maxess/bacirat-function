#!/usr/bin/env bash
# Bootstrap a fixed, checksum-verified offline update in a private root directory.
set -Eeuo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
[[ $EUID == 0 ]] || { echo 'با sudo اجرا کنید.' >&2;exit 1; }
rev=7b2c2f67e99f6bf48327495efde3acecda048883
sha=1e8d444dbef0fe2113a5b3f5673f30a7fb8238c0000c0c2257cade43b25f302b
base=/root/baci-pion-update-2
if [[ ! -d $base ]]; then
  work=$(mktemp -d /root/.baci-pion.XXXXXXXX)
  trap 'rm -rf "$work"' EXIT
  curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 --max-time 180 "https://raw.githubusercontent.com/Maxess/bacirat-function/$rev/artifacts/baci-pion-update-2-linux-amd64.tar.gz" -o "$work/update.tgz"
  echo "$sha  $work/update.tgz" | sha256sum -c -
  mkdir "$work/release"
  tar --no-same-owner -xzf "$work/update.tgz" -C "$work/release"
  echo "$sha" >"$work/release/.release"
  mv -T "$work/release" "$base"
fi
[[ ! -L $base && $(cat "$base/.release") == "$sha" ]] || exit 1
bash "$base/update-pion.sh" "$@"
