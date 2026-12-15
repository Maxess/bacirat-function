#!/usr/bin/env bash
# Bootstrap a fixed, checksum-verified offline update in a private root directory.
set -Eeuo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
[[ $EUID == 0 ]] || { echo 'با sudo اجرا کنید.' >&2;exit 1; }
rev=b5a9cde1edc8875138b1bad27cc9d91fdcd0d5bb
sha=167d71df237ce350e1a4202917a08b350d0958c5d67a2464c2802aa3098a3ee0
base=/root/baci-pion-update-3
if [[ ! -d $base ]]; then
  work=$(mktemp -d /root/.baci-pion.XXXXXXXX)
  trap 'rm -rf "$work"' EXIT
  curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 --max-time 180 "https://raw.githubusercontent.com/Maxess/bacirat-function/$rev/artifacts/baci-pion-update-3-linux-amd64.tar.gz" -o "$work/update.tgz"
  echo "$sha  $work/update.tgz" | sha256sum -c -
  mkdir "$work/release"
  tar --no-same-owner -xzf "$work/update.tgz" -C "$work/release"
  echo "$sha" >"$work/release/.release"
  mv -T "$work/release" "$base"
fi
[[ ! -L $base && $(cat "$base/.release") == "$sha" ]] || exit 1
bash "$base/update-pion.sh" "$@"
