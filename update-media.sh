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
case ${1:-} in --monitor) ;; --movies) movies=1;; '') ;; *) fail 'Usage: update-media.sh [--monitor|--movies]';; esac
bundle=$(cd "$(dirname "$0")" && pwd -P)
local42=0
if ((local42));then
  [[ $# == 0 ]] || fail 'Use install.sh for Class42'
  (cd "$bundle" && sha256sum -c SHA256SUMS)
fi
cd "$base"
rev=d419a6588862fe1cbe05b6166d6c2ffd1b017b70
sha=7b0b04270b65181a22b36d9b12af542d47bd9e41e05d80f02ed70932342312aa
room=school-addon/upload/online-classroom
portal=server/portal
monitor_files(){
  mkdir "$work/monitor"
  if ((local42));then cp "$bundle/pion-monitor.tar.gz" "$work/monitor.tar.gz"
  else curl -fsSL --retry 3 "https://raw.githubusercontent.com/Maxess/bacirat-function/$rev/artifacts/pion-monitor.tar.gz" -o "$work/monitor.tar.gz";fi
  echo "aecc0d5e4e7b972c4960322c46f262c77ebd98be13490a602bad0d42c6b97615  $work/monitor.tar.gz" | sha256sum -c -
  tar xzf "$work/monitor.tar.gz" -C "$work/monitor"
  for f in "$work/monitor"/*.php;do php -l "$f";done
}
queue_status(){
  runuser -u www-data -- php -r '
    require "/opt/baci-portal/server/portal/bootstrap.php";
    $total=0;
    foreach(["active","pion_active","pion_pending","pion_movies"] as $b){
      $n=iterator_count($s->scan($b));$total+=$n;echo "$b=$n ";
    }
    echo PHP_EOL;exit($total?20:0);'
}
if [[ ${1:-} == --monitor ]];then
  [[ -z $(find "$base" \( -type l -o ! -user root -o -perm /022 \) -print -quit) ]] || fail 'Unsafe portal permissions'
  work=$(mktemp -d);trap 'rm -rf "$work"' EXIT
  monitor_files
  if ! cmp -s "$work/monitor/dashboard.php" "$portal/dashboard.php";then
    case $(sha256sum "$portal/dashboard.php" | cut -d' ' -f1) in
      54fc6b092eaf8ecaa8a0e435eb478e3f88bf57f0af72527a29b4b460c990fd12|e44283f44da79f4d645ba4ca3c5ad3444625f195d7957c6d8a3acb7626bc3dbc|adc033c8490d4dc25aa61d2a21c75a2241b403fc380c61a006aa4e1c2ec1a301|4e690921eda4c53c94f28d907bf287998a67723ee116a52030c98f24c581b0ee|5a0833e86f8b7d9115a817dff40b4e1fc84b13114d291fa22f7ee380cc746a92|3228c6a389f202d725d5918889fe83f85883eec37c098531d27b4f998a5ada65|34f1f266f23ef9174e5e43c5dda6261530fada2cb70824b7e578e4898b76c9e6|5550f40b842eb466b6aade1e59e2693e8c8f4b563a8cd3cd9002c1e8f8141feb|0d0d287f94e9592113425cf409ce2c6e4157cd427a6e7bcb8e699d29ddad70b2|e4bbaa2a7a8ebadc033702fc7c2e53f2edf1dcce56323beb5fee76cbb5f57347|44557bbd9ea391c0d67ae036182d27923928d4bfe52e4149f994d39392b2358d|c24fdbcb9a5674c19ab058c44be5de9619e86f073094b8c1ec5a7833cba129d3|be8630f21f37cbe9c8672272587b4aa7eb036cbf9f453ac9b0e7ae3437ffd8cc|cc58ebc67867c040f2eca589fc5bbc41c3c107da9899eb7e8430af87174dd799|2d464cd5013410e9c9e1f6a8d378ee1441ebbcec09b2e40c8ba70e3326841c41|e6171cb2f75c499148333beb4a1942e0069baef91779cfdf9c9926be4d30dabf) ;;
      *) fail 'Unexpected dashboard';;
    esac
  fi
  targets=(server/portal/public/portal.css server/portal/monitor.php server/portal/dashboard.php)
  if [[ -f $state/movies ]];then
    systemctl is-active --quiet baci-movies.service && fail 'Movie worker busy; retry after it finishes'
    targets+=(server/livecore/scripts/render.py server/portal/movie.php server/livecore/scripts/movie_queue.py server/recorder/transport.py)
  fi
  if [[ -f $state/media && $(cat "$state/media") == "$sha" ]];then
    sed -E 's/ui=class(4[01]|3[0-9]|[12][0-9]|[3-9])([^0-9]|$)/ui=class42\2/g' "$room/index.php" >"$work/monitor/index.php"
    php -l "$work/monitor/index.php"
    targets+=("$room/assets/pion-room.js" "$portal/static-livepilot1/pion-room.js" "$portal/static-livepilot1/pion-room.js.gz" "$room/index.php")
  fi
  backup=$(mktemp -d /root/baci-monitor.XXXXXXXX);echo "Backup: $backup"
  for f in "${targets[@]}";do
    if [[ -f $f ]];then cp --parents -p "$f" "$backup/";fi
    install -m644 "$work/monitor/${f##*/}" "$f.next"
    mv -fT "$f.next" "$f"
  done
  systemctl reload php8.3-fpm
  if [[ -f $state/movies ]] && systemctl is-active --quiet baci-movies.timer;then
    drop=$units/baci-movies.timer.d
    install -d -m755 "$drop"
    if [[ -f $drop/queue.conf ]];then cp -p "$drop/queue.conf" "$backup/";fi
    printf '[Timer]\nOnUnitInactiveSec=\nOnBootSec=15s\nOnUnitInactiveSec=15s\nAccuracySec=1s\n' >"$drop/queue.conf.next"
    chmod 644 "$drop/queue.conf.next"
    mv -fT "$drop/queue.conf.next" "$drop/queue.conf"
    systemctl daemon-reload
    systemctl restart baci-movies.timer
  fi
  echo 'PION: MONITOR OK /?monitor=1'
  queue_status || { rc=$?; [[ $rc == 20 ]] || fail 'Could not read queues'; }
  exit 0
fi
[[ -f $portal/monitor.php ]] || fail 'Install the monitor first: bash /root/update-media.sh --monitor'
files=("$portal/static-livepilot1/classroom.css" "$portal/static-livepilot1/classroom.css.gz" "$portal/public/portal.css" "$room/recordings-view.php" "$portal/monitor.php" "$portal/dashboard.php" "$portal/public/index.php" "$portal/live-adapter.php" "$room/book-import.php" "$room/textbooks-view.php" "$room/index.php" "$room/assets/pion-room.js" "$portal/static-livepilot1/pion-room.js" "$portal/static-livepilot1/pion-room.js.gz" "$portal/movie.php" server/livecore/scripts/{render,movie_queue,delivery}.py server/recorder/transport.py)
if ((local42));then files+=("$room/api.php" "$room/room-view.php");fi
if [[ -f $state/movies ]];then
 systemctl is-active --quiet baci-movies.timer || fail 'Check existing movie timer'
 systemctl is-active --quiet baci-movies.service && fail 'Movie processing in progress'
 movies=0
fi
if [[ -f $state/media && $(cat "$state/media") == "$sha" && $movies == 0 ]];then echo 'PION: already installed';exit;fi
case $(sha256sum "$bin"|cut -d' ' -f1) in
 3fcce1a3446591d126d0caa198fb8fab3891cb8b18a3640e3fb1624ddeaa87f3|1e0c11a9e176b0b72504de701759876ad28de49ffe2482fff40899255c298593|a3e41ae4eb54240bcf3494af5a9daa44ac91f88b535f6e4aa66e3bc1da4b8ef9|61b50e504d4a6c60446170129ec52d5c0368b0cebc5bf904afdc753680e0dcc9|9ef2a39c4a10e8d721a5e2de09351f85c865b21022b7d34509695209d295700a|3954eaf780cc588c07df5f502c2be4140080e8b7a57608f5d1f9c3fa5eab3097|8a034bddb8acce83d5554b5b8959a404e713975e26b8c4cb29c25fc43b1446ef|41eab3378c3b3276120be5a01974e88f2a527ce343173cd7d6ed217cd1f095f1|f5c6e0744b6f49483424e59c8e7d81ab8cc0d2a7519b343650cbe70984653f0a|0a3cf82d2033eaee06038f399bb3a25d67e588a6849e0d2259a182644872b191|4eecaf6860010c124076a699b11f7ff2d3e9235b992fc8a3efa907a7f3411658|c3cbdf10fbce9fdf3017b7e85f31ee59220e11cb6028baa5ca5ba45e72239a88|9afa593a353b5568e4a31bade420a0216aef7126b6c999bdb49b7a92e32145c6|9efa533afe36e09cdb02bf6e1bb7ce2cf19c1ac98534737cefc9cb65beff693d|ec47fe5e1ce7f31b34552e82b7247bfbe98c1a40cda3092c1824f1fed2d07bb2|c4869317f94a8e62423cad3df7719b115174432067130b93e870f1e004d83eab|9584e856b4a3d8a6d832ba7d4ee2d0853ed6f0fcf8b7b39c10ce1c1c379c33b6|68ac64e8be3e0713868b7fbcc1b1ee729b34b14234443e8d504ee3fb2f75be91|ff7925430dc07d185c2fbc71567a7fbaa2c85c30cba095f3ef9520c3df4d60ee|006f221e0e46985ae14504c1ce424549dcb511c167ff006986972c38ccf157c9) ;;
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
if ((local42));then cp "$bundle/pion-media.tar.gz" "$work/update"
else curl -fsSL --retry 3 "https://raw.githubusercontent.com/Maxess/bacirat-function/$rev/artifacts/pion-media.tar.gz" -o "$work/update";fi
echo "$sha  $work/update"|sha256sum -c -
tar xzf "$work/update" -C "$work"
cp -r "$work/server/." "$work/overlay/server/"
monitor_files
cp "$work/monitor/transport.py" "$work/overlay/server/recorder/transport.py"
cp "$work/monitor/pion-room.js" "$work/overlay/$room/assets/"
cp "$work/monitor/"pion-room.js* "$work/overlay/$portal/static-livepilot1/"
sed -Ei 's/ui=class(4[01]|3[0-9]|[12][0-9]|[3-9])([^0-9]|$)/ui=class42\2/g' "$work/overlay/$room/index.php"
cp "$work/monitor/monitor.php" "$work/overlay/server/portal/monitor.php"
cp "$work/monitor/dashboard.php" "$work/overlay/server/portal/dashboard.php"
cp "$work/monitor/movie.php" "$work/overlay/server/portal/movie.php"
cp "$work/monitor/movie_queue.py" "$work/overlay/server/livecore/scripts/movie_queue.py"
cp "$work/monitor/render.py" "$work/overlay/server/livecore/scripts/render.py"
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
read -rp 'پس از تهیهٔ snapshot، بستن دسترسی و پایان کلاس‌ها UPDATE را وارد کنید: ' answer </dev/tty
[[ $answer == UPDATE ]] || fail 'Cancelled'
queue_status || { rc=$?; [[ $rc == 20 ]] || fail 'Could not read queues'; fail 'مانع ارتقا؛ در پنل مدیر بخش مانیتور را بررسی کنید. نصب مانیتور: bash /root/update-media.sh --monitor'; }
backup=$(mktemp -d /root/baci-media.XXXXXXXX);echo "Backup: $backup"
# Optional system-wide receive ceiling, not a change to default socket sizes.
# Never lower a larger existing limit or overwrite a local policy file.
udp_conf=/etc/sysctl.d/95-baci-live-udp.conf
udp_changed=0
if [[ ${BACI_UDP_QUEUE:-0} == 1 ]];then
 udp_before=$(sysctl -n net.core.rmem_max)
 [[ $udp_before =~ ^[0-9]+$ ]] || fail 'Cannot read UDP receive limit'
 if ((udp_before<4194304));then
  [[ ! -e $udp_conf && ! -L $udp_conf ]] || fail "Check existing $udp_conf"
  echo "$udp_before" >"$backup/rmem_max"
 fi
fi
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
 if ((udp_changed));then
  rm -f "$udp_conf"
  sysctl -w "net.core.rmem_max=$udp_before"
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
if [[ -f $backup/rmem_max ]];then
 printf 'net.core.rmem_max = 4194304\n' >"$work/udp.conf"
 udp_changed=1
 install -m644 "$work/udp.conf" "$udp_conf"
 sysctl -w net.core.rmem_max=4194304
fi
install -m644 "$work/overlay/$portal/fonts/"Shabnam-* "$portal/fonts/"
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
if ((local42));then bash "$bundle/probe.sh";fi
echo "$sha" >"$state/media"
trap - ERR
echo 'PION: MEDIA UPDATE OK'
