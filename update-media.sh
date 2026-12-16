#!/usr/bin/env bash
# Maintenance-window update for the active, isolated shared-UDP portal pilot.
set -Eeuo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
state=/etc/baci/pion-swap
base=/opt/baci-portal
bin=/usr/local/libexec/baci-live
network=/etc/baci/pion-network.json
lab=/etc/baci/pion-lab.json
units=/etc/systemd/system
fail(){ echo "PION: $*" >&2;exit 1; }
[[ $EUID == 0 && -f $state/active && -f $state/network && -f /etc/baci/isolated-pion-test ]] || fail 'Active shared UDP test pilot required'
exec 9>/run/baci-install.lock
flock -n 9 || fail 'Another update is running'
movies=0
case ${1:-} in --movies) movies=1;; '') ;; *) fail 'Usage: update-media.sh [--movies]';; esac
cd "$base"
rev=085fca853bbbabad08ed006538a52f2bc0abdbb6
sha=61a2719826ab7ecb9099539e528de5083c0d9371351ee0a117307661b0c981ae
room=school-addon/upload/online-classroom
portal=server/portal
files=("$portal/live-adapter.php" "$room/index.php" "$room/assets/pion-room.js" "$portal/static-livepilot1/pion-room.js" "$portal/static-livepilot1/pion-room.js.gz" "$portal/movie.php" server/livecore/scripts/{render,movie_queue,delivery}.py server/recorder/transport.py)
if [[ -f $state/media && ( $movies == 0 || -f $state/movies ) ]];then echo 'PION: already installed';exit;fi
case $(sha256sum "$bin"|cut -d' ' -f1) in
 9584e856b4a3d8a6d832ba7d4ee2d0853ed6f0fcf8b7b39c10ce1c1c379c33b6|68ac64e8be3e0713868b7fbcc1b1ee729b34b14234443e8d504ee3fb2f75be91|006f221e0e46985ae14504c1ce424549dcb511c167ff006986972c38ccf157c9) ;;
 *) fail 'Unexpected engine';; esac
[[ -z $(find "$base" \( -type l -o ! -user root -o -perm /022 \) -print -quit) ]] || fail 'Unsafe portal permissions'
for f in "${files[@]}"; do [[ -f $f ]] || fail "Missing $f"; done
if ((movies));then
  [[ ! -e $state/movies && ! -e $units/baci-movies.timer && ! -e $units/baci-movies.service ]] || fail 'Existing movie service'
  command -v ffmpeg >/dev/null || fail 'نیاز به نصب ffmpeg است'
  ffmpeg -hide_banner -encoders 2>/dev/null | grep -w libx264 >/dev/null || fail 'FFmpeg libx264 required'
  runuser -u www-data -- php -r 'require "/opt/baci-portal/server/portal/bootstrap.php";if(!cl_rec_enabled($config))exit(1);printf("Delay: %d min\n",cl_rec_delay($config));' || fail 'ضبط در تنظیمات نصب پرتال فعال نیست؛ برای به‌روزرسانی بدون ارسال، گزینهٔ --movies را حذف کنید.'
  [[ $(df -Pk /var/lib/baci-live | awk 'END{print $4}') -gt 2097152 ]] || fail 'Need 2 GiB free for recording'
fi
work=$(mktemp -d);trap 'rm -rf "$work"' EXIT
curl -fsSL --retry 3 "https://raw.githubusercontent.com/Maxess/bacirat-function/$rev/artifacts/pion-media.tar.gz" -o "$work/update"
echo "$sha  $work/update"|sha256sum -c -
tar xzf "$work/update" -C "$work"
adapter="$work/overlay/server/portal/live-adapter.php"
curl -fsSL --retry 3 "https://raw.githubusercontent.com/Maxess/bacirat-function/fa52324b9c7d5068ee21813cbc731cce1978812f/server/livecore/pilot/adapter.php" -o "$adapter"
echo "73afa47a3a7b7cd8ad7947d2db34ffd1ff04578b4ba608d5082aecc758420d1f  $adapter" | sha256sum -c -
cp -r "$work/server/." "$work/overlay/server/"
for f in "${files[@]}";do [[ -f $work/overlay/$f ]]; if [[ $f == *.php ]];then php -l "$work/overlay/$f";fi;done
if ((movies));then
  echo 'ضبط انتخابی هر زنگ پس از تأخیر واقعاً به گروه مرتبط ارسال می‌شود. فقط از گروه آزمایشی مجاز استفاده کنید.'
  python3 -I - "$network" "$lab" "$work" <<'PY'
import json,sys,pathlib
net,lab=(json.loads(pathlib.Path(p).read_text()) for p in sys.argv[1:3])
if set(net)!={'Network'} or net['Network']['SharedUDP']!=18969 or lab.get('movies') is not False:sys.exit('Unexpected pilot configuration')
net['Movies']='/var/lib/baci-live/movies';lab['movies']=True
for name,data in [('network',net),('lab',lab)]: (pathlib.Path(sys.argv[3])/name).write_text(json.dumps(data))
PY
fi
read -rp 'فقط روی کپی آزمایشی با snapshot، پس از بستن دسترسی و پایان کلاس‌ها UPDATE را وارد کنید: ' answer </dev/tty
[[ $answer == UPDATE ]] || fail 'Cancelled'
runuser -u www-data -- php -r 'require "/opt/baci-portal/server/portal/bootstrap.php";foreach(["active","pion_active","pion_pending","pion_movies"] as $b)if($s->rows($b,1))exit(1);' || fail 'Active class or pending work'
backup=$(mktemp -d /root/baci-media.XXXXXXXX);echo "Backup: $backup"
mkdir "$backup/overlay"
cp --parents -p "${files[@]}" "$backup/overlay/"
cp -p "$bin" "$network" "$lab" "$backup/"
apply(){
 local f
 install -m755 "$1/baci-live" "$bin.next";mv -fT "$bin.next" "$bin"
 for f in "${files[@]}";do install -m644 "$1/overlay/$f" "$f.next";mv -fT "$f.next" "$f";done
 systemctl restart baci-live
 systemctl reload php8.3-fpm
}
restore(){
 trap - ERR;set +e;echo 'Restoring previous deployment' >&2
 if ((movies));then
  systemctl disable --now baci-movies.timer
  rm -f "$units"/baci-movies.{timer,service} "$state/movies"
  cp -p "$backup"/pion-{network,lab}.json /etc/baci/
  systemctl daemon-reload
 fi
 apply "$backup";exit 1
}
trap restore ERR
if ((movies));then
 install -d -m700 -o baci-live -g www-data /var/lib/baci-live/movies
 install -m600 -o baci-live -g www-data "$work/network" "$network"
 install -m640 -g www-data "$work/lab" "$lab"
 install -m644 "$work"/baci-movies.{timer,service} "$units/"
 systemctl daemon-reload
fi
apply "$work"
for i in {1..60};do [[ -S /run/baci-live/control.sock ]] && break;sleep .1;done
[[ -S /run/baci-live/control.sock ]]
systemctl is-active --quiet baci-live
if ((movies));then
 touch "$state/movies"
 systemctl enable --now baci-movies.timer
 systemctl is-active --quiet baci-movies.timer
 echo 'PION: MOVIE TIMER OK'
fi
echo "$sha" >"$state/media"
trap - ERR
echo 'PION: MEDIA UPDATE OK'
