#!/bin/bash
# Temporary, exclusive Class42 maintenance window. Persistent route stays untouched.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 077
fail(){ echo "Trial: $*" >&2; exit 1; }
[[ $EUID == 0 ]] || fail 'root required'
exec 9>/run/baci-install.lock
flock -n 9 || fail 'installer busy'
d=/run/baci45-window
route=/etc/baci/portal.caddy
edge=/etc/school-classroom/Caddyfile
https=school-classroom-https.service
restore(){
  rm -f "$d/school.json"
  systemctl stop baci45-window.service || true
  if [[ $route -ef $d/route ]]; then
    umount "$route" || fail 'Cannot restore route'
  fi
  systemctl start baci-live.service || fail 'Check baci-live.service'
  systemctl restart "$https" || fail 'Check HTTPS service'
  systemctl stop baci45-return.timer || true
  rm -f "$d/active"
  echo 'Class42 services restored. Verify login.'
}
if [[ ${1:-} == restore ]];then
  [[ -f $d/active ]] || fail 'No active window'
  restore; exit
fi
source /etc/os-release
[[ $ID == ubuntu && $VERSION_ID == 24.04 && $(uname -m) == x86_64 ]] || fail 'Ubuntu 24.04 amd64 required'
[[ ! -e $d/active && -f $route && ! -L $route && -S /run/baci-live/control.sock ]] || fail 'Check existing Class42 or active trial'
if findmnt -rn -M "$route" >/dev/null; then fail 'Already mounted';fi
grep -Fxq 'import /etc/baci/portal.caddy' "$edge" || fail 'Unrecognized edge'
grep -Fq 'reverse_proxy 127.0.0.1:7896' "$route" || fail 'Unexpected WS route'
host=$(awk 'NR==1{print $1}' "$route")
[[ $host =~ ^[a-zA-Z0-9.-]+$ && $(cat /etc/baci/live-pilot-class) == all ]] || fail 'Unknown portal'
python3 -I -c 'import json,sys;sys.exit(json.load(open("/etc/baci/pion-network.json"))["Network"]!={"SharedUDP":18969})' || fail 'Unsupported network'
for unit in baci-live "$https" php8.3-fpm; do systemctl is-active -q "$unit" || fail "$unit inactive";done
idle(){
runuser -u www-data -- php -r '
require "/opt/baci-portal/server/portal/bootstrap.php";
foreach (["active","pion_active","pion_pending","pion_movies"] as $b) if ($s->rows($b,1)) {fwrite(STDERR,"Busy: $b\n");exit(1);}
foreach(cl_rec_pending($s) as $j) if(($j["flight"]["until"]??0)>time())exit(1);'
[[ -z $(ss -Htn state established sport = :7896) ]] || fail 'Live connections'
}
idle
install -d -m700 "$d"
curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 https://raw.githubusercontent.com/Maxess/bacirat-function/00a1c59814b7747ffaf138d16953cd94127ac751/release/class45/baci-linux-amd64.gz -o "$d/server.gz"
echo "c7228b0ba7d3fe83c6eb885d51180180ab6fa8e931962026aa8e9b1fd4a6f15a  $d/server.gz" |sha256sum -c -
echo "https://$host/ will replace the entire portal for 30 minutes. School teacher and student logins enabled after manual sync. Manual bells. No historical migration. Close admissions and snapshot first."
read -rp 'Type TRIAL45 to proceed: ' confirm </dev/tty
[[ $confirm == TRIAL45 ]] || fail 'Cancelled'
# /run is commonly mounted noexec. Stage beside the existing Class42 engine.
bin=/usr/local/libexec/baci45-window
install -d -o root -g root -m755 "$bin"
stage=$(mktemp "$bin/.baci.XXXXXXXX")
trap 'rm -f "$stage"' EXIT
gzip -dc "$d/server.gz" >"$stage"
chmod 755 "$stage"
if ! runuser -u nobody -- "$stage" -help >/dev/null; then
  findmnt -T "$stage" -no TARGET,OPTIONS >&2
  fail 'Cannot execute native binary; Class42 not switched'
fi
mv -fT "$stage" "$bin/baci"
trap - EXIT
work=$(mktemp -d /var/lib/baci45-window.XXXXXXXX)
cat >"$d/route" <<SITE
$host {
    bind 0.0.0.0
    header X-Frame-Options DENY
    reverse_proxy 127.0.0.1:7896
}
SITE
chmod 644 "$d/route"
cp "$0" "$d/restore.sh"
echo "Separate trial data retained at $work"
cd "$work"
for name in admin teacher student;do
 args=(-add "$name"); if [[ $name == admin ]];then args+=(-admin);fi; if [[ $name == teacher ]];then args+=(-teacher);fi
 pass=$("$bin/baci" "${args[@]}");printf '%s password: %s\n' "$name" "$pass" >/dev/tty
done
if ! id baci45trial &>/dev/null;then useradd -r -U -M -s /usr/sbin/nologin baci45trial;fi
[[ $(id -u baci45trial) != 0 ]] || exit 1
chown -R baci45trial:baci45trial "$work"
idle
systemd-run --collect --unit=baci45-return --on-active=30m --timer-property=AccuracySec=1s /bin/bash "$d/restore.sh" restore
touch "$d/active"
trap 'restore' EXIT
trap 'exit 1' HUP INT TERM
systemctl stop "$https"
idle
systemctl stop baci-live.service
mount --bind "$d/route" "$route"
[[ $route -ef $d/route ]]
runuser -u www-data -- php -r '$c=require "/etc/baci/portal.php";echo json_encode(["url"=>$c["url"],"key"=>$c["key"]],JSON_THROW_ON_ERROR);' >"$d/school.json"
systemd-run --collect -p "LoadCredential=school.json:$d/school.json" --unit=baci45-window --uid=baci45trial --working-directory="$work" -p NoNewPrivileges=yes -p ProtectSystem=strict -p "ReadWritePaths=$work" -p ProtectHome=yes "$bin/baci" -local-proxy -origin "https://$host"
systemctl start "$https"
curl --noproxy '*' --retry-all-errors --retry 4 --max-time 6 --resolve "$host:443:127.0.0.1" -fsS "https://$host/" |grep -F '/web/portal.css'
trap - EXIT HUP INT TERM
echo "Trial active: https://$host/   Restore now: bash $d/restore.sh restore"
