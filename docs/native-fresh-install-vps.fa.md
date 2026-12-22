# نصب native 0.2.30 از صفر روی VPS خالی

> **وضعیت:** این مسیر برای نصب pilot تهیه شده است و هنوز acceptance واقعی مرورگر، TURN/WAN، ظرفیت VPS و production را اثبات نمی‌کند. قبل از استفادهٔ عملیاتی، snapshot و آزمون backup/restore لازم است.
>
> این راهنما جایگزین `install.sh --replace` و `easy-install.sh` نیست. آن‌ها مسیر legacy Class42 هستند. مسیر تازه، `install.sh --fresh` یا `fresh-install.sh` است و سرویس‌های قدیمی را retire نمی‌کند.

## ۱. این نصب چه می‌کند و چه نمی‌کند

- روی **Ubuntu 24.04 LTS amd64** با systemd و دسترسی root اجرا می‌شود.
- `/opt/baci`، `/var/lib/baci`، `baci.service` و `baci-worker.service` را فقط وقتی بسازد که همهٔ آن‌ها و کاربر `baci` از قبل وجود نداشته باشند.
- SQLite تازه می‌سازد و یک مدیر محلی با رمز تصادفی ایجاد می‌کند. هیچ حساب، گزارش، کتاب، کلاس، ضبط یا دادهٔ قدیمی از Class42/PHP/MariaDB import نمی‌شود.
- core و worker را با unitهای hardened شروع و enable می‌کند؛ HTTPS روی TCP `443` و shared UDP روی `18969` (قابل تغییر با `--udp-port`) است.
- runtime PDF.js از `books/pdf-resources.zip` داخل بسته نصب می‌شود. بدون این فایل، نمایش کتاب/PDF ناقص است و preflight رد می‌شود.
- FFmpeg با `libx264` پیش‌نیاز ضبط است. `--install-deps` فقط در `--apply` و پس از confirmation، با apt-get آن را نصب می‌کند؛ پیش‌شرط read-only هیچ package‌ای نصب نمی‌کند.
- `--replace` و `--update` migration legacy انجام نمی‌دهند. برای مهاجرت دادهٔ واقعی باید export/import جداگانه و آزمون‌شده طراحی و اجرا شود.

## ۲. پیش از شروع: DNS، TLS و firewall

1. روی VPS تازه، Ubuntu 24.04 LTS amd64 نصب و به‌روز کنید و snapshot بگیرید.
2. نام دامنهٔ موردنظر (مثلاً `school.example.org`) را به IPv4 VPS متصل کنید. installer hostname/IP بدون port می‌گیرد.
3. TCP `443` و UDP `18969` باید در firewall و پانل ارائه‌دهنده باز باشند. اگر UDP `0` داده شود، shared mux خاموش می‌شود؛ برای کلاس واقعی مسیر media جداگانه بررسی شود.
4. گواهی full-chain و کلید خصوصی بدون رمز آماده کنید. کلید باید owner-only باشد (`chmod 600 privkey.pem`). مسیرها absolute باشند؛ symlinkهای معمول Let’s Encrypt پذیرفته و resolve می‌شوند، اما certificate/key باید با hostname یا IP مطابقت داشته باشند و certificate دست‌کم یک ساعت اعتبار داشته باشد.
5. اگر از صفر گواهی می‌گیرید، می‌توانید از Certbot با چالش HTTP استفاده کنید. برای نمونه (TCP `80` باید موقتاً در firewall باز باشد):

   ```bash
   sudo apt-get update
   sudo apt-get install -y certbot
   sudo certbot certonly --standalone --preferred-challenges http \
     --http-01-port 80 --non-interactive --agree-tos \
     -m admin@example.org -d school.example.org
   ```

   پس از صدور، مسیرهای معمول این‌ها هستند:

   ```text
   /etc/letsencrypt/live/school.example.org/fullchain.pem
   /etc/letsencrypt/live/school.example.org/privkey.pem
   ```

   کلید خصوصی را در repository، چت، log یا آرگومان عمومی قرار ندهید. renew شدن گواهی بعد از حذف Caddy قدیم باید با یک مسیر جداگانه تنظیم شود.

## ۳. ابزارهای پایه روی VPS کاملاً خالی

```bash
sudo apt-get update
sudo apt-get install -y \
  ca-certificates curl git openssl python3 ffmpeg \
  iproute2 util-linux passwd coreutils gzip grep
```

`ffmpeg` باید `libx264` داشته باشد:

```bash
ffmpeg -hide_banner -encoders 2>/dev/null | grep -w libx264
```

اگر این دستور خروجی نداشت، نصب ناقص است؛ installer هم پیش از تغییر target آن را رد می‌کند. می‌توان `--install-deps` را فقط در مرحلهٔ apply داد.

## ۴. دریافت launcher و preflight

دو روش معادل وجود دارد. روش launcher برای VPS خالی مناسب‌تر است؛ روش clone برای بررسی source و ثبت نسخه توصیه می‌شود.

### روش launcher

```bash
curl -fsSL -H 'Accept: application/vnd.github.raw+json' \
  'https://api.github.com/repos/Maxess/bacirat-function/contents/release/native/fresh-install-from-github.sh?ref=arena/2d94c576-bacirat-function' \
  -o /tmp/baci-fresh-install.sh

sudo env BACI_NATIVE_REF=arena/2d94c576-bacirat-function \
  bash /tmp/baci-fresh-install.sh --check \
  --host school.example.org \
  --cert /etc/letsencrypt/live/school.example.org/fullchain.pem \
  --key /etc/letsencrypt/live/school.example.org/privkey.pem
```

launcher فایل‌های `fresh-install.sh` و `verify_release.py` را از همان ref می‌گیرد، آرشیو امضاشدهٔ `0.2.30` و public key را دانلود می‌کند، سپس preflight را اجرا می‌کند. برای production بهتر است `BACI_NATIVE_REF` را با **full commit hash** همان نسخه جایگزین کنید و خروجی verification را نگه دارید.

### روش clone

```bash
git clone --branch arena/2d94c576-bacirat-function \
  https://github.com/Maxess/bacirat-function.git /tmp/baci-native
cd /tmp/baci-native

sudo env BACI_NATIVE_REF=arena/2d94c576-bacirat-function \
  bash release/native/fresh-install-from-github.sh --check \
  --host school.example.org \
  --cert /etc/letsencrypt/live/school.example.org/fullchain.pem \
  --key /etc/letsencrypt/live/school.example.org/privkey.pem
```

خروجی `Fresh preflight OK` فقط یعنی package، TLS، PDF runtime، ports، destination و FFmpeg در این محیط بررسی شده‌اند. این خروجی acceptance production نیست.

## ۵. اعمال نصب تازه

بعد از preflight موفق و در maintenance-window:

```bash
sudo env BACI_NATIVE_REF=arena/2d94c576-bacirat-function \
  bash /tmp/baci-fresh-install.sh --apply --confirm INSTALL_NATIVE \
  --host school.example.org \
  --cert /etc/letsencrypt/live/school.example.org/fullchain.pem \
  --key /etc/letsencrypt/live/school.example.org/privkey.pem \
  --install-deps
```

گزینه‌های اختیاری:

```text
--udp-port 18969                 # 0 برای خاموش کردن shared mux
--network-config /root/secure/network.json
--backup-dir /root/baci-native-fresh   # مسیر تازه؛ پیش‌فرض timestamped است
--admin-user admin               # نام مدیر محلی تازه
```

`network.json` باید owner-only، حداکثر ۴۰۹۶ بایت و strict JSON با فیلدهای `livecore.Network` باشد. `SharedUDP` اگر داده شود باید با `--udp-port` یکی باشد. TURN `Secret` در argv یا unit نوشته نمی‌شود.

نصب تازه credential اولیه را در terminal چاپ نمی‌کند. آن‌ها فقط در فایل root-only داخل backup نوشته می‌شوند:

```bash
sudo cat /root/baci-native-fresh-TIMESTAMP/initial-admin.txt
sudo systemctl status baci.service baci-worker.service --no-pager
sudo journalctl -u baci.service -u baci-worker.service -n 100 --no-pager
```

پس از ورود، رمز اولیه را تغییر دهید و backup حاوی credential را از logها و دسترسی‌های غیرضروری دور نگه دارید. هیچ credential یا دادهٔ production کاربری در repository قرار داده نشده است.

## ۶. به‌روزرسانی نصب native موجود

اگر قبلاً همین native نصب شده است، **نه** `--fresh` و نه `--replace` بزنید. مسیر non-destructive update است:

```bash
cd /tmp/baci-native
sudo env \
  BACI_NATIVE_ARCHIVE="$PWD/artifacts/baci-native-replacement-0.2.30.tar.gz" \
  BACI_NATIVE_PUBLIC_KEY="$PWD/artifacts/baci-native-replacement-0.2.30.public-key.pem" \
  bash release/native/install.sh --update --check

sudo env \
  BACI_NATIVE_ARCHIVE="$PWD/artifacts/baci-native-replacement-0.2.30.tar.gz" \
  BACI_NATIVE_PUBLIC_KEY="$PWD/artifacts/baci-native-replacement-0.2.30.public-key.pem" \
  bash release/native/install.sh --update --apply --confirm UPDATE_NATIVE
```

update فقط binary را با backup و health check به‌روز می‌کند؛ SQLite، accounts، TLS، network، books، movies و unit موجود را preserve می‌کند. این مسیر migration Class42 نیست.

## ۷. safety، rollback و recovery

- preflight read-only است و در صورت missing FFmpeg یا busy port، apt-get، useradd یا stop/disable اجرا نمی‌کند.
- اگر destination، unit یا حساب `baci` از قبل وجود داشته باشد، نصب تازه رد می‌شود.
- اگر health check یا start worker/core شکست بخورد، installer تلاش می‌کند فقط فایل‌ها/حساب/unitهایی را که خودش ساخته است rollback کند. backup و diagnostics نگه داشته می‌شوند.
- اگر rollback خودکار کامل نشد، service را stop کنید، backup را بررسی کنید و recovery دستی انجام دهید؛ داده را حذف نکنید.
- نصب fresh هیچ سرویس legacy را stop، disable یا حذف نمی‌کند. اگر Caddy/Nginx/Apache یا سرویس دیگری TCP `443` را اشغال کرده باشد، preflight متوقف می‌شود.

## ۸. آزمون‌های انجام‌شده و محدودیت‌ها

در این checkout می‌توان staging testها را دوباره اجرا کرد:

```bash
bash tests/native-fresh.sh
bash tests/native-update.sh
python3 -m unittest tests.test_phase5_release
```

برای مسیر signed archive:

```bash
BACI_NATIVE_TEST_ARCHIVE="$PWD/artifacts/baci-native-replacement-0.2.30.tar.gz" \
BACI_NATIVE_TEST_PUBLIC_KEY="$PWD/artifacts/baci-native-replacement-0.2.30.public-key.pem" \
  bash tests/native-fresh.sh
```

این tests با fake systemctl/account/network در staging اجرا می‌شوند؛ واقعیت binary، release verifier، SQLite و TLS را تمرین می‌کنند. همچنین binary واقعی با certificate خودامضا روی پورت آزمایشی اجرا شد و HTTPS index، health socketهای core/worker و PDF runtime بررسی شدند. **rehearsal واقعی Ubuntu 24.04 با systemd و FFmpeg انجام نشده است** و نباید به‌عنوان production acceptance اعلام شود.

## ۹. preservation و مستندات مرتبط

تمام گزارش‌های Phase 0–5، parity matrix، طراحی VPS، workbook و artifacts منتشرشده در repository نگه داشته شده‌اند. شاخص کامل در [native 0.2.30 preservation index](native-0.2.30-preservation.fa.md) است.

- [README native](../release/native/README.fa.md)
- [پارتی ماتریس](../release/native/PARITY-MATRIX.fa.md)
- [workbook فارسی 0.2.30](system-architecture-fa-0.2.30.xlsx)
- [گزارش نهایی Phase 4](phase4-final-report.md)
- [راهنمای تاریخی نصب VPS از GitHub](install-vps-from-github.fa.md)
