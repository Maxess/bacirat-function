#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
for f in install-portal.sh server/portal/*.sh; do bash -n "$f"; done
source server/portal/budget.sh
portal_budget 768 1
[[ $workers == 2 && $profile == compact && $buffer == 48 ]]
portal_budget 8192 1
[[ $workers == 3 && $profile == compact && $buffer == 256 ]]
portal_budget 65536 32
[[ $workers == 24 && $profile == full && $buffer == 256 ]]
archive=$(sed -n 's/^archive=//p' install-portal.sh)
sha=$(sed -n 's/^sha=//p' install-portal.sh)
echo "$sha  artifacts/$archive" | sha256sum -c -
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tar xzf "artifacts/$archive" -C "$work"
for path in install-vps.sh server/portal school-addon/upload/online-classroom; do diff -qr "$path" "$work/$path"; done
python3 -IB tests/portal-upgrade.py "$work"
python3 -IB tests/portal-wizard.py "$work"
# A pre-existing media deployment is never a valid --full target.
sed -e 's|^source /etc/os-release|ID=ubuntu; VERSION_ID=24.04|' -e 's|/etc/school-classroom |/etc/passwd |' server/portal/setup.sh > "$work/server/portal/test.sh"
if [[ $EUID == 0 ]]; then
  if bash "$work/server/portal/test.sh" --full >"$work/log" 2>&1; then exit 1; fi
  grep -q 'Fresh VPS required' "$work/log"
fi
echo 'PASS installer budgets, syntax, checksum and packaged source'
form=$work/server/portal/dashboard.php
route=$(sed -n 's|.*<form method="post" action="\([^"]*\)">.*|\1|p' "$form")
[[ $route == /login ]]
grep -Fq "REQUEST_URI']==='$route'" "$work/server/portal/public/index.php"
grep -Fq "@portal path / $route " "$work/server/portal/setup.sh"
tar -xOf artifacts/baci-portal-0.5.7-rc1.tar.gz server/portal/dashboard.php > "$work/installed.php"
sed -e "s|/opt/baci-portal/server/portal/dashboard.php|$work/installed.php|g" -e 's/^php -l /true /;s/^systemctl reload /true /' "$work/server/portal/login-fix.sh" > "$work/server/portal/mock.sh"
bash "$work/server/portal/mock.sh"
cmp "$form" "$work/installed.php"
bash "$work/server/portal/mock.sh"
echo 'PASS login route and idempotent patch'
# Exercise the real upgrade inventory against the preceding package, without services.
mkdir "$work/installed" "$work/backups"
tar xzf artifacts/baci-portal-0.5.25-rc1.tar.gz -C "$work/installed"
sed -e '/^systemctl start/,$d' -e '/^\[\[ \$EUID/d' -e '/^exec 9>/d' -e '/^flock /d' \
  -e "s@/opt/baci-portal@$work/installed@g" -e "s@/etc/baci/@$work/backups/@g" -e 's/php -l /true /g' \
  "$work/server/portal/room-update.sh" > "$work/server/portal/patch-test.sh"
bash "$work/server/portal/patch-test.sh"
bash "$work/server/portal/patch-test.sh"
for file in "$work/installed/server/portal/static-526/"*.gz; do gzip -dc "$file" | cmp - "${file%.gz}"; done
for file in server/portal/{public/index.php,bootstrap.php,cli.php,data.php,groups.php,dashboard.php,public/portal.css} school-addon/upload/online-classroom/{api.php,activity.php,core.php,index.php,media.php,recording.php,recordings-view.php,school.php,room-view.php,lesson.php,book-import.php,assets/classroom.js}; do cmp "$work/$file" "$work/installed/$file"; done
echo 'PASS 0.5.25 room upgrade, repeated application and precompressed resources'
mkdir -p "$work/pool" "$work/units"
printf 'pm = ondemand\npm.process_idle_timeout = 15s\n' > "$work/pool/baci-portal.conf"
touch "$work/units/school-classroom-postprocess.service"
sed -e "s|/etc/php/8.3/fpm/pool.d|$work/pool|g;s|/etc/systemd/system|$work/units|g;s/php-fpm8.3 -t/true/g;s/systemctl daemon-reload/true/" server/portal/economy.sh > "$work/economy-test.sh"
for pass in 1 2; do bash "$work/economy-test.sh"; done
grep -qx 'pm.process_idle_timeout = 10s' "$work/pool/baci-portal.conf"
grep -qx 'CPUWeight=5' "$work/units/school-classroom-postprocess.service.d/55-baci-economy.conf"
echo 'PASS scoped economy settings and repeat installation'
