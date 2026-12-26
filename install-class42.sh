#!/usr/bin/env bash
# Pinned bootstrap for the Class42 upgrade, not a bare-OS installer.
set -Eeuo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
[[ $EUID == 0 ]] || { echo 'Run as root' >&2; exit 1; }
case ${1:---upgrade} in --check|--upgrade|--retire-sfu) ;; *) exit 2;; esac
sha=9a98a597a0ade634297d12a1d78906d05969c536060db5ecc80b96c25e756237
work=$(mktemp -d /root/.class42.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 --max-time 240 https://raw.githubusercontent.com/Maxess/bacirat-function/class42/release/class42/class42-linux-amd64.tar.gz -o "$work/package"
echo "$sha  $work/package" | sha256sum -c -
tar --no-same-owner -xzf "$work/package" -C "$work"
bash "$work/class42/install.sh" "${1:---upgrade}"
