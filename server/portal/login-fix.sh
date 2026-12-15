#!/usr/bin/env bash
set -euo pipefail
source_dir=$(dirname "$0")
target=/opt/baci-portal/server/portal/dashboard.php
if cmp -s "$source_dir/dashboard.php" "$target"; then exit 0; fi
if ! echo '091742dade48238ad9b6ea9530291a37e7de65a0ff9c7462c872eab1fdddf448  /opt/baci-portal/server/portal/dashboard.php' | sha256sum --status -c - && ! echo 'b232c4d4c23cae39db1715a96b13e11f5f31a176ced176c90ac3ac9203cee7f4  /opt/baci-portal/server/portal/dashboard.php' | sha256sum --status -c - && ! echo '9fdcb2f0dd9152364d8d7e4e0ef0f58f62640739ddcc7c4d40a0d1509c39c733  /opt/baci-portal/server/portal/dashboard.php' | sha256sum --status -c -; then
  echo 'نسخه فرم ورود متفاوت است؛ فایل سفارشی تغییر نکرد.' >&2
  exit 1
fi
candidate=$(mktemp "$target.XXXXXX")
trap 'rm -f "$candidate"' EXIT
install -m 0644 "$source_dir/dashboard.php" "$candidate"
php -l "$candidate"
cp -p "$target" "$target.before-login-fix"
mv -f "$candidate" "$target"
systemctl reload php8.3-fpm
echo 'مسیر ارسال فرم ورود اصلاح شد.'
