#!/usr/bin/env bash
set -euo pipefail
umask 077
cd "$(dirname "$0")/../.."
source server/portal/budget.sh
portal_detect
source /etc/os-release
[[ $ID == ubuntu && $VERSION_ID == 24.04 && $(uname -m) == x86_64 ]] || { echo 'Requires Ubuntu 24.04 amd64'; exit 1; }
if [[ ${1:-} == --check ]]; then
  df -h /; free -h; echo 'No changes made. Check memory headroom for MariaDB and PHP-FPM.'; exit
fi
[[ $EUID == 0 ]] || exit 2
upgrade=false
connection=connected
if (( $# > 1 )); then
  [[ $# == 2 && $2 == --detached && ( $1 == --upgrade-check || $1 == --upgrade ) ]] || exit 2
  connection=detached
fi
case ${1:-} in
  --upgrade-check|--upgrade)
    [[ -f /etc/school-classroom/offline-vps.json ]] || { echo 'No managed offline media installation. Refusing to overwrite.'; exit 1; }
    python3 -IB server/portal/upgrade.py check "$connection"
    for path in /etc/php/8.3/fpm /var/lib/mysql /etc/baci /opt/baci-portal /var/lib/baci-portal; do
      [[ ! -e $path ]] || { echo "Existing $path: cannot install a second portal. For pending cutover use sudo bash /opt/baci-portal/server/portal/cutover.sh"; exit 1; }
    done
    if [[ $1 == --upgrade-check ]]; then exit; fi
    upgrade=true
    if [[ $connection == detached ]]; then
      read -rp 'Old site queue cannot be checked. Confirm no pending lessons or recordings and old site retired. Type DETACHED: ' consent
      [[ $consent == DETACHED ]] || exit 1
    fi
    read -rp 'Snapshot taken, new lessons disabled, and ready for service restart? Type UPGRADE: ' confirm
    [[ $confirm == UPGRADE ]] || exit 1;;
  --install|--full) ;;
  *) exit 2;;
esac
full=false
if [[ $1 == --full ]]; then
  full=true
  for path in /etc/school-classroom /opt/school-classroom /etc/baci /etc/php/8.3/fpm /var/lib/mysql /opt/baci-portal /var/lib/baci-portal /etc/mysql; do
    [[ ! -e $path ]] || { echo "Fresh VPS required: found $path; stopping." >&2; exit 1; }
  done
fi
recording=false
recsecret=''
base=/opt/baci-portal
private=/var/lib/baci-portal
cfg=/etc/baci/portal.php
if [[ ! -e $cfg ]]; then
  easy=false
  if $full && [[ ${BACI_EASY:-} == yes ]]; then
    easy=true
    read -rp 'نشانی مدرسه (مثال school.ir یا school.ir/subfolder): ' school
    school=https://${school#https://}
    suffix=${school#https://}; suffix=${suffix%%/*}; suffix=${suffix#www.}
    read -rp "دامنه کلاس [class.$suffix]: " domain
    domain=${domain:-class.$suffix}
  else
    read -rp 'Portal hostname (class.example.org): ' domain
  fi
  if $upgrade; then
    read -r media ip old profile < <(python3 -c 'import json; s=json.load(open("/etc/school-classroom/offline-vps.json")); print(s["media"],s["ipv4"],s["origin"],s["profile"])')
    read -rp "Media hostname [$media]: " replacement
    media=${replacement:-$media}
    read -rp "Public VPS IPv4 for DNS A records [$ip]: " replacement
    ip=${replacement:-$ip}
    [[ https://$domain != "$old" ]] || { echo 'Use a distinct portal hostname.'; exit 1; }
  else
    if $easy; then
      read -rp "دامنه رسانه [media.$suffix]: " media
      media=${media:-media.$suffix}
    else read -rp 'Media hostname: ' media; fi
  fi
  for host in "$domain" "$media"; do [[ $host =~ ^[a-z0-9][a-z0-9.-]*\.[a-z]{2,}$ ]] || exit 2; done
  [[ $domain != "$media" ]] || exit 2
  $easy || read -rp 'School base URL (https://school.example.org or https://school.example.org/subfolder): ' school
  school=${school%/}
  [[ $school =~ ^https://([a-z0-9.-]+)(/[a-zA-Z0-9_.-]+)*$ && $school != *..* ]] || { echo 'Invalid school URL'; exit 2; }
  schoolhost=${BASH_REMATCH[1]}
  [[ $schoolhost != "$domain" && $schoolhost != "$media" ]] || { echo 'Use distinct school, portal and media hosts.'; exit 2; }
  bridge=''
  $easy || read -rp 'Bridge path relative to school URL [plugins/class-bridge.php]: ' bridge
  bridge=${bridge:-plugins/class-bridge.php}
  [[ $bridge =~ ^[a-zA-Z0-9_./-]+$ && $bridge != *..* ]] || exit 2
  url="$school/${bridge#/}"
  echo "School bridge: $url"
  read -rsp 'کلید مشترک ۶۴ کاراکتری مدرسه: ' shared; echo
  [[ $shared =~ ^[a-fA-F0-9]{64}$ ]] || exit 2
  if $full || $upgrade; then
    if $easy; then
      guess=$(python3 -IB server/portal/wizard.py ip "$domain" 2>/dev/null || true)
      read -rp "IPv4 عمومی VPS را با پنل میزبان تطبیق دهید [$guess]: " ip
      ip=${ip:-$guess}
      python3 -IB server/portal/wizard.py check "$domain" "$media" "$ip" "$url" <<<"$shared"
    elif $full; then read -rp 'Public VPS IPv4: ' ip; fi
    if $upgrade; then python3 -IB server/portal/upgrade.py dns "$domain" "$media" "$ip"; fi
    getent ahostsv4 "$domain" | awk '{print $1}' | grep -Fx "$ip" >/dev/null || { echo 'Portal DNS must point to this IPv4'; exit 1; }
    if $full; then
      if ! bash install-vps.sh --tls auto --profile "$profile" --site "https://$domain" --media "$media" --ipv4 "$ip"; then
        echo "نصب رسانه کامل نشد. در خطای TLS، رکورد مستقیم رسانه و ورودی 443 پنل میزبان را بررسی کنید؛ درخواست صدور گواهی را پشت سر هم تکرار نکنید." >&2
        exit 1
      fi
    fi
    read -r api secret recsecret < <(python3 -c 'import json; p=json.load(open("/etc/school-classroom/site-pairing.json")); print(p["api_key"],p["api_secret"],p["recording_secret"])')
    [[ $recsecret =~ ^[a-f0-9]{64}$ ]] || exit 2
    if [[ $profile != live ]]; then recording=true; fi
  else
    read -rsp 'LiveKit API key: ' api; echo
    read -rsp 'LiveKit API secret: ' secret; echo
  fi
  [[ $shared =~ ^[a-fA-F0-9]{64}$ && $api =~ ^[a-zA-Z0-9_-]{12,64}$ && $secret =~ ^[a-zA-Z0-9_-]{32,128}$ ]] || { echo 'Invalid credentials format'; exit 2; }
fi
export DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l
umask 022
apt-get update
apt-get install -y --no-install-recommends php8.3-cli php8.3-fpm php8.3-mysql php8.3-curl php8.3-zip php8.3-mbstring php8.3-gd mariadb-server unzip cron
if $full || $upgrade; then
  # Only tune the new dedicated installation. Leave existing PHP and SQL servers alone.
  cat >/etc/mysql/mariadb.conf.d/95-baci.cnf <<SQL
[mariadb]
skip-networking
innodb_buffer_pool_size=${buffer}M
max_connections=$((workers+12))
key_buffer_size=8M
aria_pagecache_buffer_size=8M
table_open_cache=256
performance_schema=OFF
SQL
  chmod 644 /etc/mysql/mariadb.conf.d/95-baci.cnf
  systemctl restart mariadb
  sed -i -E 's/^pm = dynamic/pm = ondemand/' /etc/php/8.3/fpm/pool.d/www.conf
fi
umask 077
systemctl enable --now mariadb cron php8.3-fpm
install -d -m 0755 "$base" "$base/server" "$base/school-addon"
install -d -m 0750 -o www-data -g www-data "$private"
if [[ ! -e $cfg ]]; then
  [[ ! -e /etc/baci/portal.caddy ]]
  pass=$(openssl rand -hex 24)
  mariadb <<SQL
CREATE DATABASE baci_classroom CHARACTER SET utf8mb4;
CREATE USER 'baci_portal'@'localhost' IDENTIFIED BY '$pass';
GRANT SELECT, INSERT, UPDATE, DELETE, CREATE ON baci_classroom.* TO 'baci_portal'@'localhost';
SQL
  if [[ ! -d /etc/baci ]]; then install -d -m 0755 /etc/baci; fi
  cat > "$cfg" <<PHP
<?php
return ['dsn'=>'mysql:unix_socket=/run/mysqld/mysqld.sock;dbname=baci_classroom;charset=utf8mb4',
'user'=>'baci_portal','password'=>'$pass','private'=>'$private','school_url'=>'$school','url'=>'$url','key'=>'$shared',
'config'=>['site_origin'=>'https://$domain','signal_url'=>'wss://$media','enabled'=>true,
'record_lessons'=>$recording,'recording_secret'=>'$recsecret',
'room_prefix'=>'test-$(openssl rand -hex 10)','api_key'=>'$api','api_secret'=>'$secret','max_participants'=>40,
'attendance_min_minutes'=>5,'general_class'=>true,'grade_classes'=>true]];
PHP
  chown root:www-data "$cfg"; chmod 0640 "$cfg"
  cat > /etc/baci/portal.caddy <<CADDY
$domain {
    bind 0.0.0.0
    root * $base/server/portal/public
    header X-Frame-Options DENY
    handle /portal.css {
        file_server
    }
    @portal path / /login /plugins/school-plugins.php
    handle @portal {
        reverse_proxy unix//run/php/baci-portal.sock {
            transport fastcgi {
                env HTTPS on
                env SCRIPT_FILENAME $base/server/portal/public/index.php
            }
        }
    }
    handle {
        respond 404
    }
}
CADDY
  chmod 0644 /etc/baci/portal.caddy
fi
cp -R server/portal "$base/server/"
mkdir -p "$base/school-addon/upload"
cp -R school-addon/upload/online-classroom "$base/school-addon/upload/"
chmod -R a+rX "$base/server" "$base/school-addon"
unzip -jo artifacts/school-classroom-plugin-v0.4.44.zip assets/livekit-client.umd.js assets/pdf-resources.zip -d "$private"
chmod 644 "$private/livekit-client.umd.js" "$private/pdf-resources.zip"
bash server/portal/prepare-assets.sh "$base"
if $full && $recording; then python3 -IB server/portal/recorder-retry.py; fi
runuser -u www-data -- php "$base/server/portal/cli.php" install
edgegroup=www-data; if getent group caddy >/dev/null; then edgegroup=caddy; fi
if getent group school-classroom-tls >/dev/null; then edgegroup=school-classroom-tls; fi
cat >/etc/php/8.3/fpm/pool.d/baci-portal.conf <<POOL
[baci-portal]
user = www-data
group = www-data
listen = /run/php/baci-portal.sock
listen.owner = www-data
listen.group = $edgegroup
listen.mode = 0660
listen.allowed_clients = 127.0.0.1
pm = ondemand
pm.max_children = $workers
pm.max_requests = 500
pm.process_idle_timeout = 10s
php_admin_value[upload_max_filesize] = 20M
php_admin_value[post_max_size] = 22M
POOL
php-fpm8.3 -t
if $full && $recording; then bash server/portal/economy.sh; fi
systemctl reload php8.3-fpm
if $full || $upgrade; then mariadb -e "REVOKE CREATE ON baci_classroom.* FROM 'baci_portal'@'localhost'"; fi
cat >/etc/cron.d/baci-portal <<CRON
* * * * * www-data flock -n $private/tick.lock php $base/server/portal/cli.php tick
* * * * * www-data flock -n $private/deliver.lock php $base/server/portal/cli.php deliver
CRON
chmod 644 /etc/cron.d/baci-portal
if $upgrade; then
  cp -R server/migration "$base/server/"
  printf '%s %s %s\n' "$connection" "$media" "$ip" >/etc/baci/pending-upgrade
  exec bash "$base/server/portal/cutover.sh"
fi
if $full; then
  touch /etc/baci/full-install
  exec bash "$base/server/portal/finish.sh"
fi
echo 'Portal staged. Configure school bridge, run initial, then import /etc/baci/portal.caddy in your active Caddyfile. Media configuration unchanged.'
