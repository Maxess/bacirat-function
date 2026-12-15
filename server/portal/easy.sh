#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
[[ $EUID == 0 ]] || { echo 'با sudo اجرا کنید.'; exit 1; }
exec 9>/run/baci-install.lock
flock -n 9 || { echo 'نصب دیگری در حال اجراست.'; exit 1; }
if [[ -f /etc/baci/full-install && -f /etc/baci/portal.php && -f /etc/baci/portal.caddy ]]; then
  echo 'پرتال موجود شناسایی شد؛ بررسی بدون نصب مجدد یا جایگزینی اطلاعات.'
  systemctl start mariadb php8.3-fpm cron school-classroom-https.service
  bash server/portal/login-fix.sh
  bash server/portal/auth-update.sh
  bash server/portal/finish.sh
  exec 9>&-
  bash server/portal/room-update.sh
else
  echo 'نصب اختصاصی Ubuntu 24.04 — ابتدا افزونه مدرسه و اجازه همگام‌سازی را فعال کنید.'
  BACI_EASY=yes bash server/portal/setup.sh --full
fi
domain=$(awk 'NR==1{print $1}' /etc/baci/portal.caddy)
ip=$(python3 -IB -c 'import json;print(json.load(open("/etc/school-classroom/offline-vps.json"))["ipv4"])')
python3 -IB server/portal/wizard.py ip "$domain" | grep -Fxq "$ip" || { echo "رکورد A مستقیم $domain باید فقط $ip باشد."; exit 1; }
echo "صفحه ورود روی سرور سالم است. در مرورگر خود باز کنید: https://$domain/"
read -rp 'صفحه ورود نمایش داده شد؟ [y/N] ' answer || answer=n
if [[ ${answer,,} != yes && ${answer,,} != y && $answer != بله ]]; then
  echo "دسترسی بیرونی تأیید نشد. در پنل میزبان ورودی TCP 443 به $ip و رکورد A بدون پروکسی را بررسی کنید. برای رسانه TCP 7881 و UDP 7882 نیز لازم است. نصب را پاک نکنید."
  exit 1
fi
echo 'صفحه ورود از مرورگر شما تأیید شد. با حساب مدیرکل مدرسه وارد شوید.'
