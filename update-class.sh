#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
[[ $EUID == 0 && -f /etc/baci/pion-swap/active && -f /etc/baci/isolated-pion-test ]] || { echo 'Active test pilot required'; exit 1; }
exec 9>/run/baci-install.lock
flock -n 9
rev=7bc2e9ccd334b79dadf45cb989729c3f62994dea
sha=6d300cca52500554811b019b5a250885a834d56aea24e6365d1a1ee5cda97087
base=/opt/baci-portal
bin=/usr/local/libexec/baci-live
room=school-addon/upload/online-classroom
portal=server/portal
files=("$portal/live-adapter.php" "$room/index.php" "$room/assets/pion-room.js" "$portal/static-livepilot1/pion-room.js" "$portal/static-livepilot1/pion-room.js.gz")
cd "$base"
if [[ -f /etc/baci/pion-swap/follow ]]; then echo 'Already updated'; exit; fi
sha256sum -c <<SUM
9584e856b4a3d8a6d832ba7d4ee2d0853ed6f0fcf8b7b39c10ce1c1c379c33b6  $bin
d0444a376bf1a84a416e05cd0b335b7675ce117f77f39969dd4b7e508f58dccc  $room/index.php
e8d91a6c2b57fd38da1df39e6851de6ed14ceccd893cb47dd355ddb902dbc474  $portal/live-adapter.php
SUM
for file in "${files[@]:2:2}";do
 case $(sha256sum "$file"|cut -d' ' -f1) in
  205a192d637a1cfc109d93452e009043ceacc179403bb7ff345fdd759ab4d6d9|52525ead2bb5f07a4fadd8d492d2c5cf960b1622150a4af5834cdc697dcb9c49|dbb039dcadcfb31aabeb5bc3adb6a00637a968d32ed13fd1ed1882a621e41d1d) ;;
  *) echo 'Unexpected UI version';exit 1;;
 esac
done
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
curl -fsSL --retry 3 "https://raw.githubusercontent.com/Maxess/bacirat-function/$rev/artifacts/pion-follow.tar.gz" -o "$work/update"
echo "$sha  $work/update" | sha256sum -c -
tar xzf "$work/update" -C "$work"
for f in "${files[@]:0:2}";do php -l "$work/overlay/$f";done
read -rp 'پس از خروج همه و بستن ورود به کلاس آزمایشی، UPDATE را وارد کنید: ' answer </dev/tty
[[ $answer == UPDATE ]] || exit 1
runuser -u www-data -- php -r 'require "/opt/baci-portal/server/portal/bootstrap.php";foreach(["active","pion_active","pion_pending","pion_movies"] as $b) if($s->rows($b,1))exit("busy\\n");echo "idle";' | grep -qx idle || { echo 'Active class or pending work';exit 1; }
backup=$(mktemp -d /root/baci-follow.XXXXXXXX)
echo "Backup: $backup"
mkdir "$backup/overlay"
cp --parents -p "${files[@]}" "$backup/overlay/"
cp -p "$bin" "$backup/baci-live"
apply(){
 local f
 install -m755 "$1/baci-live" "$bin.next"
 mv -fT "$bin.next" "$bin"
 for f in "${files[@]}";do install -m644 "$1/overlay/$f" "$f.next"; mv -fT "$f.next" "$f";done
 systemctl restart baci-live
 systemctl reload php8.3-fpm
}
restore(){ trap - ERR;echo 'Restoring prior release' >&2;apply "$backup";exit 1; }
trap restore ERR
apply "$work"
for i in {1..50};do [[ -S /run/baci-live/control.sock ]] && break;sleep .1;done
[[ -S /run/baci-live/control.sock ]]
systemctl is-active --quiet baci-live
echo "$sha" >/etc/baci/pion-swap/follow
trap - ERR
echo 'PION: SHARED VIEW OK'
