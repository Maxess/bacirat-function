#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
[[ $EUID == 0 && -f /etc/baci/full-install ]] || { echo 'فقط برای نصب کامل پرتال با sudo'; exit 1; }
exec 9>/run/baci-install.lock
flock -n 9 || exit 1
src=school-addon/upload/online-classroom
dst=/opt/baci-portal/$src
for file in core.php assets/classroom.js; do
  cmp -s "$src/$file" "$dst/$file" && continue
  pin=67e80d4393f92752c4ad10039df08bec901a578fce1b0f4906429d9e66ae96df
  if [[ $file == assets/* ]]; then pin=3870ba7665bcec5584c8d37becb5ee6a635035c8c8777911d6b4e4ced5654d24; fi
  echo "$pin  $dst/$file" | sha256sum --status -c - || { echo "فایل محلی متفاوت است: $file"; exit 1; }
done
php -l "$src/core.php"
for file in core.php assets/classroom.js; do
  cmp -s "$src/$file" "$dst/$file" && continue
  install -m 0600 "$dst/$file" "/etc/baci/${file##*/}.before-room"
  tmp=$(mktemp "$dst/$file.XXXXXX")
  install -m 0644 "$src/$file" "$tmp"
  mv "$tmp" "$dst/$file"
done
systemctl start school-classroom-sfu.service school-classroom-admission.service school-classroom-https.service php8.3-fpm
systemctl reload php8.3-fpm
runuser -u www-data -- php -r '
require "/opt/baci-portal/server/portal/bootstrap.php";
$_SERVER["HTTPS"]="on";
$_SERVER["HTTP_HOST"]=parse_url($config["site_origin"],PHP_URL_HOST);
try { cl_rpc(cl_config(),"","ListRooms",["names"=>[]]); }
catch (Throwable $e) { fwrite(STDERR,"ROOM-RPC: ارتباط داخلی با رسانه تأیید نشد.\n"); exit(1); }
echo "ROOM-RPC: OK\n";'
domain=$(awk 'NR==1{print $1}' /etc/baci/portal.caddy)
for js in classroom-entry board room-attention classroom livekit-client.umd; do
  expected="$dst/assets/$js.js"
  if [[ $js == livekit-client.umd ]]; then expected=/var/lib/baci-portal/livekit-client.umd.js; fi
  curl -fsS --max-time 10 --resolve "$domain:443:127.0.0.1" "https://$domain/?app=room&route=asset&name=assets/$js.js" | cmp -s - "$expected" || { echo "ROOM-ASSET: $js"; exit 1; }
done
echo 'ROOM-ASSETS: OK'
