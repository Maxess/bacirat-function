#!/usr/bin/env bash
# Offline bundle entry point. Run from a root-owned release directory.
set -Eeuo pipefail
umask 077
cd "$(dirname "$0")"
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
fail(){ echo "PION: $*" >&2; exit 1; }
trap 'echo "PION: توقف در خط $LINENO؛ گزارش خطای بالا را بررسی کنید." >&2' ERR
[[ $EUID == 0 && $(uname -m) == x86_64 && -f /etc/baci/full-install ]] || fail 'نیاز به sudo و نصب کامل پرتال روی لینوکس x86_64'
case ${1:---check} in
 --rollback) exec bash server/livecore/scripts/cutover.sh --rollback;;
 --check) ;;
 --retry-all)
  [[ $# == 1 && -f /etc/baci/isolated-pion-test ]] || fail 'TEST-COPY only'
  (
    exec 9>/run/baci-install.lock
    flock -n 9 || fail 'install busy'
    state=/etc/baci/pion-swap
    tree=/opt/baci-portal.pion-swap
    [[ -d $state && ! -L $state && -d $tree && ! -L $tree && -f $tree/server/portal/live-adapter.php && ! -e /opt/baci-portal/server/portal/live-adapter.php ]] || fail 'Unexpected portal state'
    [[ $(ls -A1 "$state") == $'network\nportal.caddy' ]] && cmp -s "$state/portal.caddy" /etc/baci/portal.caddy || fail 'Unexpected rollback state'
    for f in /etc/baci/{pion-network.json,pion-lab.json,live-pilot-class} /etc/systemd/system/baci-live.service.d/80-pion-test.conf /etc/cron.d/baci-pion-school; do
      [[ ! -e $f && ! -L $f ]] || fail 'Configuration still active'
    done
    saved=$(mktemp -d /opt/.pion-retry.XXXXXXXX)
    backup=$(mktemp -d /etc/baci/.pion-retry.XXXXXXXX)
    echo "PION: preserving failed attempt in $saved and $backup"
    mv -T "$tree" "$saved/tree"
    mv -T "$state" "$backup/state" || { mv -T "$saved/tree" "$tree"; exit 1; }
  )
  set -- --activate all;;
 --activate-all) [[ $# == 1 ]] || exit 2; set -- --activate all;;
 --sync) exec runuser -u www-data -- php /opt/baci-portal/server/portal/cli.php school-sync;;
 --activate) [[ $# == 2 && $2 =~ ^[1-9][0-9]*(,[1-9][0-9]*)*$ ]] || fail 'نمونه: --activate 10,11';;
 *) fail '--check | --retry-all | --activate-all | --sync | --activate CLASS_IDS | --rollback';;
esac
base=/opt/baci-portal
[[ ! -e /etc/baci/pion-swap && ! -e $base.pion-swap && ! -e /etc/baci/live-pilot-class && ! -e /etc/baci/pion-lab.json ]] || fail 'آزمایش یا پشتیبان قبلی موجود است؛ دوباره نصب نکنید.'
for cmd in curl php python3 systemctl flock sha256sum tar runuser;do command -v "$cmd" >/dev/null || fail "$cmd";done
for unit in php8.3-fpm school-classroom-https mariadb;do systemctl is-active --quiet "$unit" || fail "$unit inactive";done
[[ -S /run/php/baci-portal.sock && -x /opt/school-classroom/caddy ]] || fail 'PHP / Caddy'
grep -Fxq 'import /etc/baci/portal.caddy' /etc/school-classroom/Caddyfile || fail 'Caddy import'
route=/etc/baci/portal.caddy
[[ $(grep -c '^    @portal path ' "$route") == 1 ]] && ! grep -q '/live/ws' "$route" || fail 'Caddy route conflict'
[[ ! -e /etc/systemd/system/baci-live.service.d/80-pion-test.conf && ! -e /etc/baci/pion-network.json ]] || fail 'Network configuration conflict'
work=$(mktemp -d);trap 'rm -rf "$work"' EXIT
sha=$(sed -n 's/^sha=//p' install-live.sh)
echo "$sha  artifacts/livecore-pilot-linux-amd64.tar.gz" | sha256sum -c -
echo '6da34c7501c4b1ad911c216cee057507146b8f5386d7b1ba250246cd7b761de0  artifacts/baci-portal-0.5.29-rc1.tar.gz' | sha256sum -c -
mkdir "$work"/{old,new}
tar xzf artifacts/livecore-pilot-linux-amd64.tar.gz -C "$work/new"
tar xzf artifacts/baci-portal-0.5.29-rc1.tar.gz -C "$work/old"
python3 -I server/livecore/scripts/portal_swap.py check "$work/old" "$work/new" || fail 'پایهٔ سازگار 0.5.29-rc1 لازم است؛ پرتال تغییر نکرد.'
python3 -I - <<'PY'
import socket,shutil
if shutil.disk_usage('/opt').free < 512*1024**2: raise SystemExit('Low disk space')
with socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as s: s.bind(('0.0.0.0',18969))
PY
runuser -u www-data -- php -r '
require "/opt/baci-portal/server/portal/bootstrap.php";
if (!$snapshot) exit(1);
foreach(["active","pion_active","pion_pending","pion_movies"] as $b) if($s->rows($b,1))exit(1);
foreach(cl_rec_pending($s) as $j) if (($j["flight"]["until"]??0)>time())exit(1);
if (!empty($argv[1]) && $argv[1]!=="all") {
 $classes=cl_all_classes($s,$config,$db,cl_current_year($db));
 foreach(explode(",",$argv[1]) as $id) if(!isset($classes[$id])) {fwrite(STDERR,"Unknown class: $id\n");exit(1);}
}' "${2:-}" || fail 'کلاس، وضعیت همگام‌سازی و صف‌های فعال را بررسی کنید.'
echo 'PION: PREFLIGHT OK (portal 0.5.29, UDP 18969 locally available)'
[[ ${1:---check} == --activate ]] || exit 0
printf '%s\n' 'فقط روی کپی آزمایشی جدا با snapshot، بدون کاربران واقعی و با دسترسی موقتاً بسته. وب‌سرور بازراه‌اندازی می‌شود.'
read -r -p 'برای تأیید شرایط بالا TEST-COPY را وارد کنید: ' answer </dev/tty
[[ $answer == TEST-COPY ]] || fail 'لغو شد'
bash install-live.sh
touch /etc/baci/isolated-pion-test
bash server/livecore/scripts/cutover.sh --activate "$2"
echo 'PION: راه‌اندازی آزمایشی انجام شد. دریافت صوت و تصویر را از شبکهٔ خارجی بررسی کنید.'
