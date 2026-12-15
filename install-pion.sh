#!/usr/bin/env bash
# Bootstrap a fixed, checksum-verified offline update in a private root directory.
set -Eeuo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
[[ $EUID == 0 ]] || { echo 'با sudo اجرا کنید.' >&2;exit 1; }
rev=a45acd33adf22a702ea8019ab310e846ad5301de
sha=b945b62cdf4a447e80b4dc2d311aacd889f6adee6f6f608f82d5819bf07d9b63
base=/root/baci-pion-update-1
if [[ ! -d $base ]]; then
  work=$(mktemp -d /root/.baci-pion.XXXXXXXX)
  trap 'rm -rf "$work"' EXIT
  curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 --max-time 180 "https://raw.githubusercontent.com/Maxess/bacirat-function/$rev/artifacts/baci-pion-update-1-linux-amd64.tar.gz" -o "$work/update.tgz"
  echo "$sha  $work/update.tgz" | sha256sum -c -
  mkdir "$work/release"
  tar --no-same-owner -xzf "$work/update.tgz" -C "$work/release"
  echo "$sha" >"$work/release/.release"
  mv -T "$work/release" "$base"
fi
[[ ! -L $base && $(cat "$base/.release") == "$sha" ]] || exit 1
bash "$base/update-pion.sh" "$@"
