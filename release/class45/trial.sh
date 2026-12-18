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
if [[ -e $d/active ]]; then
  systemctl list-timers --all baci45-return.timer --no-pager
  read -rp 'Active trial. End classes and finish downloads first. Type RESTORE42 to stop the current trial and restore Class42: ' old </dev/tty
  [[ $old == RESTORE42 ]] || fail 'Kept current trial'
  restore
  for i in {1..30};do [[ -S /run/baci-live/control.sock ]] && break; sleep .3;done
fi
[[ -f $route && ! -L $route ]] || fail 'Expected regular /etc/baci/portal.caddy'
[[ -S /run/baci-live/control.sock ]] || fail 'Class42 socket missing: check systemctl status baci-live.service'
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
command -v ffmpeg >/dev/null || fail 'FFmpeg required for MP4. Class42 unchanged.'
ffmpeg -hide_banner -encoders 2>/dev/null | grep -w libx264 >/dev/null || fail 'FFmpeg libx264 encoder missing'
install -d -m700 "$d"
curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 https://raw.githubusercontent.com/Maxess/bacirat-function/9a6d72e9e51f303a861757bef4a58cc38ccefa2f/release/class45/baci-linux-amd64.gz -o "$d/server.gz"
echo "a618bf7f7136dd5c05296e20da065772462a83c068668d8043ff7b2739cedfd2  $d/server.gz" |sha256sum -c -
read -rp 'Maintenance duration in minutes (30 or 120; default 30): ' minutes </dev/tty
minutes=${minutes:-30}
[[ $minutes == 30 || $minutes == 120 ]] || fail 'Choose 30 or 120'
echo "https://$host/ will replace the entire portal for $minutes minutes. School teacher and student logins enabled after manual sync. Manual bells. Read-only historical attendance copy. Close admissions and snapshot first."
read -rp 'Type TRIAL45 to proceed: ' confirm </dev/tty
[[ $confirm == TRIAL45 ]] || fail 'Cancelled'
# /run is commonly mounted noexec. Stage beside the existing Class42 engine.
bin=/usr/local/libexec/baci45-window
install -d -o root -g root -m755 "$bin"
stage=$(mktemp "$bin/.baci.XXXXXXXX")
trap 'rm -f "$stage"' EXIT
gzip -dc "$d/server.gz" >"$stage"
chmod 755 "$stage"
if ! runuser -u nobody -- "$stage" -help >/dev/null 2>&1; then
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
# Read only the existing portal's cached editions. Do not expose its private directory.
mkdir -m700 "$work/books"
if [[ -f /var/lib/baci-portal/pdf-resources.zip ]]; then
 runuser -u www-data -- php -r '
 require "/opt/baci-portal/server/portal/bootstrap.php";
 $year=cl_current_year($db);$items=[];
 foreach(array_replace(cl_book_seed($year),iterator_to_array($s->scan("textbook:".$year))) as $key=>$v){
  $grade=(int)explode(":",(string)$key)[0];
  if(!isset(CL_BOOK_GRADES[$grade])||empty($v["pdf"])||($v["year"]??null)!==$year)continue;
  $path=cl_portal_book_path($v);
  if(is_link($path)||!is_file($path)||filesize($path)>67108864)continue;
  $items[]=["File"=>basename($path),"Name"=>(string)$v["name"],"Year"=>$year,"Code"=>(string)$v["code"],"Grade"=>$grade,"Label"=>CL_BOOK_GRADES[$grade]];
 }echo json_encode($items,JSON_THROW_ON_ERROR);' > books/index.json
 python3 -I - <<'PY'
import json,os,re,shutil,stat
names={'pdf-resources.zip'}
for item in json.load(open('books/index.json')):
    name=item['File']
    if not re.fullmatch(r'edition-[0-9a-f]{64}\.pdf',name): raise SystemExit('Invalid book filename')
    names.add(name)
for name in names:
    with os.fdopen(os.open('/var/lib/baci-portal/'+name,os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK),'rb') as src:
        st=os.fstat(src.fileno())
        if not stat.S_ISREG(st.st_mode) or st.st_size>67108864 or shutil.disk_usage('.').free<st.st_size+1073741824: raise SystemExit('Unsafe cache or insufficient disk space')
        with open('books/'+name,'xb') as out: shutil.copyfileobj(src,out)
print('Local textbook PDFs:',len(names)-1)
PY
fi
runuser -u www-data -- php -r '
 require "/opt/baci-portal/server/portal/bootstrap.php";
 $count=0;
 foreach($s->scan("lesson") as $key=>$v){
  if(($v["phase"]??null)!=="finished"||empty($v["started"]))continue;
  $item=["id"=>(string)$key,"subject"=>(string)($v["subject"]??""),"class_name"=>(string)($v["class_name"]??""),"started"=>(int)$v["started"],"attendance_min_minutes"=>(int)($v["attendance_min_minutes"]??5),"roster"=>(object)($v["roster"]??[]),"seconds"=>(object)array_map("intval",$v["seconds"]??[])];
  echo json_encode($item,JSON_THROW_ON_ERROR),PHP_EOL;$count++;
 }
 echo json_encode(["id"=>"#end","started"=>$count]),PHP_EOL;' | "$bin/baci" -import-history
for name in admin teacher student;do
 args=(-add "$name"); if [[ $name == admin ]];then args+=(-admin);fi; if [[ $name == teacher ]];then args+=(-teacher);fi
 pass=$("$bin/baci" "${args[@]}");printf '%s password: %s\n' "$name" "$pass" >/dev/tty
done
if ! id baci45trial &>/dev/null;then useradd -r -U -M -s /usr/sbin/nologin baci45trial;fi
[[ $(id -u baci45trial) != 0 ]] || exit 1
chown -R baci45trial:baci45trial "$work"
idle
systemd-run --collect --unit=baci45-return --on-active="${minutes}m" --timer-property=AccuracySec=1s /bin/bash "$d/restore.sh" restore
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
