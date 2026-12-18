# Baci native replacement — preview 0.2

> این بسته فعلاً pilot است و معادل کامل Class42 نیست. برای scope کامل UI و امکانات، [PARITY.fa.md](PARITY.fa.md) و phaseهای آن را ببینید؛ تا pass شدن acceptanceها نباید از این installer برای production استفاده شود.

این بسته برای **جایگزینی کامل معماری قبلی** ساخته شده است، نه sidecar. پس از اجرا، `baci.service` تنها سرویس Baci است و پرتال، Pion و SQLite در همان یک باینری اجرا می‌شوند. نصب جدید با SQLite خالی شروع می‌شود و هیچ حساب، گزارش، کتاب یا ضبط قدیمی به آن وارد نمی‌شود.

> هشدار: `--replace` عملیاتی تخریبی و maintenance-window است. فقط روی VPS اختصاصی کلاس با چیدمان شناخته‌شدهٔ Class42 اجرا شود. قبل از آن snapshot خارجی ماشین و دیتابیس نیز بگیرید. این نسخه هنوز acceptance مرورگر واقعی، TURN/WAN و ظرفیت VPS را اثبات نکرده است.

## چه چیزی حذف می‌شود

پس از backup و health check موقت روی `18443`، installer سرویس‌های شناخته‌شدهٔ قدیمی را stop/disable می‌کند؛ از جمله LiveKit، موتور Go قدیم، Recorder، Caddy/HTTPS قدیم، PHP-FPM، MariaDB و sidecar آزمایشی قبلی. مسیرها و unitهای سفارشی Baci به بکاپ منتقل می‌شوند و unitهای سفارشی از `/etc/systemd/system` برداشته می‌شوند. cron فایل‌های `baci-portal` و `baci-pion-school` نیز منتقل می‌شوند.

بسته‌های عمومی سیستم‌عامل و حساب‌های unrelated حذف یا apt-purge نمی‌شوند. بنابراین «حذف کامل» به معنی حذف سرویس‌ها و مسیرهای فعال Baci قدیمی است، نه حذف بسته‌های سیستم‌عامل. اگر سرویس عمومی Caddy/Nginx/Apache/coturn فعال و مشترک باشد، installer متوقف می‌شود و هیچ چیزی را حذف نمی‌کند.

## پیش‌نیازها

- Ubuntu 24.04 LTS amd64 با systemd و نشست root
- چیدمان شناخته‌شدهٔ Class42 با `/etc/baci/portal.caddy`، `/etc/baci/portal.php` و `/opt/baci-portal`
- هیچ کلاس، اتصال رسانه، ضبط یا delivery فعالی نباشد؛ installer صف‌های PHP را بررسی می‌کند
- `openssl`, `curl`, `ss`, `findmnt`, `ffmpeg` با `libx264`, PHP CLI و `mariadb-dump`؛ MariaDB برای dump باید فعال باشد
- گواهی full-chain و کلید خصوصی بدون رمز با hostname/IP matching و اعتبار دست‌کم یک ساعت
- پورت `18443` برای health check موقت و پورت نهایی `443` و UDP `18969` آزاد یا متعلق به سرویس قدیمی باشند
- فضای کافی برای بکاپ؛ مسیر بکاپ باید روی همان filesystem باشد تا انتقال داده‌ها atomic بماند

## نصب مستقیم از ریپو

`install.sh`، `baci-linux-amd64.gz` و `SHA256SUMS` در همین مسیر نسخه‌بندی شده‌اند. بعد از انتشار، این سه فایل را از یک commit مشخص دانلود و کنار هم بگذارید؛ installer checksum binary را بررسی می‌کند. برای ساخت مجدد بسته نیز:

```bash
bash release/native/package.sh /tmp/baci-native-replacement
```

این دستور binary static، `install.sh`، README، licenses، `SHA256SUMS`، آرشیو tar و checksum را می‌سازد و بستهٔ موجود را بازنویسی نمی‌کند. برای ساخت فقط binary: `bash release/native/build.sh OUTPUT_DIRECTORY`.

## حالت ساده با `--auto`

اگر hostname و فایل‌های TLS روی VPS قابل تشخیص باشند، نیازی به وارد کردن آن‌ها نیست:

```bash
sudo bash install.sh --replace --auto --confirm REPLACE_NATIVE
```

`--auto` hostname را از `/etc/baci/portal.caddy` و گواهی/کلید را از مسیرهای TLS فعلی Caddy، storage گواهی خودکار Caddy، Let’s Encrypt و `/etc/school-classroom/tls` پیدا می‌کند و symlinkها را به regular file تبدیل می‌کند. اگر پیدا نشد، installer بدون تغییر متوقف می‌شود و باید `--cert` و `--key` را explicit بدهید. برای اجرای یک‌خطی از ریپو نیز `easy-install.sh` همین مسیر را با `BACI_NATIVE_REF` روی یک commit ثابت اجرا می‌کند.

## پیش‌شرط بدون تغییر

```bash
sudo bash install.sh --check --auto
```

خروجی `Preflight OK` به معنی تست رسانه یا acceptance production نیست. اگر hostname با portal فعلی متفاوت باشد یا مسیر legacy mount باشد، installer توقف می‌کند.

## یک دستور جایگزینی کامل

```bash
sudo bash install.sh --replace \
  --host school.example.org \
  --cert /root/tls/fullchain.pem \
  --key /root/tls/privkey.pem \
  --confirm REPLACE_NATIVE
```

گزینه‌های اختیاری:

```bash
--udp-port 18969                 # 0 برای خاموش کردن shared mux
--network-config /root/secure/network.json
--backup-dir /root/baci-backup   # مسیر تازه و خالی لازم است
--admin-user admin               # نام مدیر محلی تازه
```

`network.json` باید owner-only و حداکثر ۴096 بایت باشد و فیلدهای `livecore.Network` (مانند `SharedUDP`، `PublicIP`، `TURN` و `Secret`) را داشته باشد. secret در argv یا unit نوشته نمی‌شود.

## ترتیب اجرا و rollback

1. checksum بسته و TLS و idle بودن صف‌های قدیمی بررسی می‌شود.
2. backup شامل archiveٔ config/code (`legacy-files.tar.gz`)، dump دیتابیس (`database.sql`)، config و unitها ساخته می‌شود.
3. باینری تازه با SQLite خالی و یک مدیر محلی روی `18443` health check می‌شود.
4. بعد از stop/disable سرویس‌های قدیمی، archiveٔ state در `legacy-state.tar.gz` ساخته می‌شود و سپس مسیرها به بکاپ منتقل می‌شوند. اگر این archive ناموفق باشد، rollback اجرا می‌شود.
5. unit نهایی قبل از restart reload می‌شود؛ سپس `baci.service` روی HTTPS `443` و UDP `18969` شروع و health check می‌شود.

اگر هر مرحلهٔ cutover ناموفق باشد، installer تلاش می‌کند مسیرها و unitها را برگرداند و سرویس‌های قبلی را restart کند. فایل‌های تازه‌ای که این installer ساخته است، در صورت عدم تداخل با مسیر legacy، پاک می‌شوند؛ بکاپ برای recovery نگه داشته می‌شود. لاگ نهایی:

```bash
journalctl -u baci.service -n 100 --no-pager
```

## ورود اولیه

نصب جدید هیچ حساب مدرسه‌ای نمی‌سازد. یک مدیر محلی با رمز تصادفی ساخته می‌شود. در پایان نصب، URL، username و password اولیه در خروجی terminal چاپ می‌شوند و همان credentialها در فایل root-only داخل بکاپ نیز ذخیره می‌شوند. خروجی terminal ممکن است در log ذخیره شود؛ پس از یادداشت کردن رمز، آن را از log پاک کنید:

```bash
cat /root/baci-native-backup-TIMESTAMP/initial-admin.txt
```

پس از ورود، همگام‌سازی مدرسه را با JSON امضاشده و آزمون جداگانه انجام دهید. برای NAT/TURN و تمدید گواهی، چون Caddy قدیم حذف شده است، باید مسیر renewal جدیدی تنظیم شود.

## محدودیت‌ها

این نسخه fresh install است و migration داده را انجام نمی‌دهد. بکاپ old data برای recovery است، نه import خودکار. آزمون real-browser، TURN/WAN، backup/restore، ارسال ربات، ضبط طولانی و ظرفیت واقعی VPS هنوز باید قبل از استفادهٔ عملیاتی تأیید شوند.
