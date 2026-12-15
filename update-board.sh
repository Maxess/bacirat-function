#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
[[ $EUID == 0 && -f /etc/baci/pion-swap/active ]] || { echo 'Active Pion pilot required'; exit 1; }
exec 9>/run/baci-install.lock
flock -n 9
rev=7b4855b40a1871f15b1aa49d0f929741efd25053
base=/opt/baci-portal
src=$base/school-addon/upload/online-classroom/assets/pion-room.js
web=$base/server/portal/static-livepilot1/pion-room.js
old=205a192d637a1cfc109d93452e009043ceacc179403bb7ff345fdd759ab4d6d9
new=dbb039dcadcfb31aabeb5bc3adb6a00637a968d32ed13fd1ed1882a621e41d1d
prior=52525ead2bb5f07a4fadd8d492d2c5cf960b1622150a4af5834cdc697dcb9c49
work=$(mktemp -d /opt/.board.XXXXXXXX)
trap 'rm -rf "$work"' EXIT
for f in "$src" "$web"; do
  sum=$(sha256sum "$f" | cut -d' ' -f1)
  [[ $sum == "$old" || $sum == "$prior" || $sum == "$new" ]] || { echo 'Unexpected portal version'; exit 1; }
done
for name in pion-client.mjs portal-room.js; do
  curl -fsSL --retry 3 "https://raw.githubusercontent.com/Maxess/bacirat-function/$rev/server/livecore/pilot/$name" -o "$work/$name"
done
cd "$work"
{ cat pion-client.mjs; echo; cat portal-room.js; } >room
echo "$new  room" | sha256sum -c -
gzip -n -c room >room.gz
cp room source
chmod 644 source room room.gz
mv -fT source "$src"
mv -fT room "$web"
mv -fT room.gz "$web.gz"
echo 'PION: BOARD UI OK'
