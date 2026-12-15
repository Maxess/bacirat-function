#!/usr/bin/env bash
set -euo pipefail
src=$(dirname "$0")
dst=/opt/baci-portal/server/portal
for file in data.php public/index.php; do
  cmp -s "$src/$file" "$dst/$file" && continue
  pin=45fdf06262a7f32124ae3313a5d6d6ba1aae6bcbaf6f10d7d3080b44120e57e9
  if [[ $file == public/index.php ]]; then pin=de93175ff18e73403e17e1fab1b6158f477adfeba6ac48cc4c1987d1fbd7e449; fi
  if [[ $file == public/index.php ]] && echo "cd82fc057eaecd67511536641c15901da0c63267cb055739d8f1c76617c6d6f4  $dst/$file" | sha256sum --status -c -; then pin=cd82fc057eaecd67511536641c15901da0c63267cb055739d8f1c76617c6d6f4; fi
  if [[ $file == public/index.php ]] && echo "75f3044efc927334a506b659518146d0ffd94e541071d4f23457fc66792bf886  $dst/$file" | sha256sum --status -c -; then continue; fi
  if [[ $file == public/index.php ]] && echo "bc553f544d35e301d8cd3e2979676c7b7c357210fbef752e431ed98f07ed28a6  $dst/$file" | sha256sum --status -c -; then continue; fi
  if [[ $file == public/index.php ]] && echo "aafd4a35b8959a28e2b1aee908bdfb07a58311ddd3ca61642d8b9dac8698d401  $dst/$file" | sha256sum --status -c -; then continue; fi
  if [[ $file == data.php ]] && echo "61c57c6d131abe8812145be2f5fe9aa3b59d61a3fe9eb6f2c29bf670c9c1db2c  $dst/$file" | sha256sum --status -c -; then continue; fi
  if [[ $file == public/index.php ]] && echo "f69d906adb85e0ecd1b0b6f557c208a5e35f94c7f9a6c5748066a2b22e846862  $dst/$file" | sha256sum --status -c -; then continue; fi
  echo "$pin  $dst/$file" | sha256sum --status -c - || { echo "فایل محلی متفاوت است: $file"; exit 1; }
  php -l "$src/$file"
done
for file in data.php public/index.php; do
  cmp -s "$src/$file" "$dst/$file" && continue
  install -m 0600 "$dst/$file" "/etc/baci/${file##*/}.before-serial"
  tmp=$(mktemp "$dst/$file.XXXXXX")
  install -m 0644 "$src/$file" "$tmp"
  mv "$tmp" "$dst/$file"
  changed=yes
done
if [[ ${changed:-} == yes ]]; then systemctl reload php8.3-fpm; fi
read -rp 'با افزونه فعال 0.5.2 یا جدیدتر، اطلاعات مدرسه جایگزین و نشست‌ها بسته شوند؟ خارج از کلاس [y/N] ' consent || consent=n
case ${consent,,} in
  y|yes|بله)
    runuser -u www-data -- php -r '
      require "/opt/baci-portal/server/portal/bootstrap.php";
      try {
        $data=exchangeSchool($portal,"snapshot");
        foreach ($data["students"] as $student) if (!isset($student["serial_proofs"])) exit(2);
        if ($s->rows("active",1)) exit(3);
        importSchool($s,$data,null);
        echo "Student serials: ",iterator_count($s->scan("student-serial")),PHP_EOL;
      } catch (Throwable $e) { exit(1); }
    ' || { echo 'دریافت انجام نشد. نسخه و فعال بودن پل، مجوز دریافت و نبود کلاس فعال را بررسی کنید.'; exit 1; };;
esac
