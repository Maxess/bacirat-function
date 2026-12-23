# Baci native install/update — preview 0.2.30

> این بسته فعلاً pilot است و معادل کامل Class42 نیست. برای scope کامل UI و امکانات، [PARITY.fa.md](PARITY.fa.md) و phaseهای آن را ببینید؛ تا pass شدن acceptanceها نباید از این installer برای production استفاده شود.

## نصب از صفر روی VPS خالی (مسیر تازه و غیرمخرب)

برای Ubuntu 24.04 LTS amd64 خالی، از [`fresh-install.sh`](fresh-install.sh) یا `install.sh --fresh` استفاده کنید. launcher مستقیم از GitHub نیز [`fresh-install-from-github.sh`](fresh-install-from-github.sh) است. راهنمای کامل مرحله‌به‌مرحله: [نصب native از صفر](../../docs/native-fresh-install-vps.fa.md). دستورهای زیر از **repository root** اجرا می‌شوند.

```bash
sudo bash release/native/fresh-install.sh --check \
  --host school.example.org --cert /root/tls/fullchain.pem --key /root/tls/privkey.pem
sudo bash release/native/fresh-install.sh --apply --confirm INSTALL_NATIVE \
  --host school.example.org --cert /root/tls/fullchain.pem --key /root/tls/privkey.pem
```

برای استفاده از signed archive، مسیر absolute آن و public key را بدهید:

```bash
sudo env \
  BACI_NATIVE_ARCHIVE="$PWD/artifacts/baci-native-replacement-0.2.30.tar.gz" \
  BACI_NATIVE_PUBLIC_KEY="$PWD/artifacts/baci-native-replacement-0.2.30.public-key.pem" \
  bash release/native/fresh-install.sh --check \
  --host school.example.org --cert /root/tls/fullchain.pem --key /root/tls/privkey.pem
```

این مسیر destination، unitها و حساب `baci` موجود را رد می‌کند، core و worker را می‌سازد، SQLite تازه و administrator محلی ایجاد می‌کند و هیچ سرویس legacy را stop/disable یا حذف نمی‌کند. FFmpeg با `libx264` و `books/pdf-resources.zip` پیش‌نیاز هستند. credential اولیه فقط در backup root-only نوشته می‌شود.

## سه مسیر نصب/update را قاطی نکنید

- **`--fresh`**: نصب تازه روی VPS خالی و non-destructive؛ هیچ migration legacy انجام نمی‌دهد.
- **`--update`**: update binary نصب native موجود با backup و health check؛ unit، SQLite، accounts، TLS، network، books و recordings را preserve می‌کند.
- **`--replace` و `easy-install.sh`**: فقط legacy replacement برای چیدمان شناخته‌شدهٔ Class42؛ برای VPS خالی استفاده نکنید. این مسیر destructive است و داده را import نمی‌کند.

این بسته برای **جایگزینی کامل معماری قبلی** در مسیر legacy ساخته شده است، نه sidecar. پس از نصب legacy replacement، `baci.service` تنها سرویس Baci است و پرتال، Pion و SQLite در همان یک باینری اجرا می‌شوند. نصب تازه با SQLite خالی شروع می‌شود و هیچ حساب، گزارش، کتاب یا ضبط قدیمی به آن وارد نمی‌شود.

`--update` فقط binaryِ `/opt/baci/baci` را به‌روزرسانی می‌کند و unit، SQLite، حساب‌ها، TLS، network، کتاب‌ها، ضبط‌ها و سایر state را جایگزین یا بازنویسی نمی‌کند. `--replace` هرگز به‌عنوان update نصب native موجود استفاده نشود.

> هشدار: `--replace` عملیاتی تخریبی و maintenance-window است. فقط روی VPS اختصاصی کلاس با چیدمان شناخته‌شدهٔ Class42 اجرا شود. قبل از آن snapshot خارجی ماشین و دیتابیس نیز بگیرید. حتی مسیر `--update` هم به maintenance-window و backup نیاز دارد. این نسخه هنوز acceptance مرورگر واقعی، TURN/WAN و ظرفیت VPS را اثبات نکرده است.

## چه چیزی در مسیر legacy `--replace` حذف می‌شود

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

`install.sh`، `fresh-install.sh`، `fresh-install-from-github.sh`، `update-from-github.sh`، `update.sh`، `easy-install.sh`، `school-bridge.sh`، `baci-linux-amd64.gz` و `SHA256SUMS` در همین مسیر نسخه‌بندی شده‌اند. بعد از انتشار، فایل‌های package را از یک commit مشخص دانلود و کنار هم بگذارید؛ installer checksum binary را بررسی می‌کند و در بستهٔ signed، signature را هم verify می‌کند. برای ساخت مجدد بسته نیز:

```bash
bash release/native/package.sh /tmp/baci-native-replacement
# یا نام مخصوص package update:
bash release/native/package.sh /tmp/baci-native-update
```

این دستور binary static، هر دو installer، README و PARITY، licenses، `SHA256SUMS`، آرشیو tar و checksum را می‌سازد و بستهٔ موجود را بازنویسی نمی‌کند. برای ساخت فقط binary: `bash release/native/build.sh OUTPUT_DIRECTORY`.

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

## به‌روزرسانی نصب native موجود (غیرمخرب)

اگر قبلاً با همین معماری native نصب شده‌اید، **نه** از `--replace` استفاده کنید. پیش‌شرط read-only را اجرا کنید:

```bash
sudo bash install.sh --update --check
```

سپس در maintenance-window و پس از backup خارجی ماشین، update را اجرا کنید:

```bash
sudo bash install.sh --update --apply --confirm UPDATE_NATIVE
```

می‌توان `update.sh` را مستقیم نیز فراخواند؛ همان گزینه‌ها را دارد. مسیر backup پیش‌فرض `/root/baci-native-update-TIMESTAMP` است و با `--backup-dir PATH` می‌توان مسیر تازهٔ دیگری انتخاب کرد.

### به‌روزرسانی مستقیم از GitHub

برای نصب native موجود، launcher زیر را از همان ref دانلود و preflight را اجرا کنید:

```bash
curl -fsSL -H 'Accept: application/vnd.github.raw+json' \
  'https://api.github.com/repos/Maxess/bacirat-function/contents/release/native/update-from-github.sh?ref=arena/2d94c576-bacirat-function' \
  -o /tmp/baci-update-from-github.sh
sudo env BACI_NATIVE_REF=arena/2d94c576-bacirat-function \
  bash /tmp/baci-update-from-github.sh --check
```

در maintenance-window و پس از backup خارجی ماشین، apply را بزنید:

```bash
sudo env BACI_NATIVE_REF=arena/2d94c576-bacirat-function \
  bash /tmp/baci-update-from-github.sh --apply --confirm UPDATE_NATIVE
```

launcher فایل‌های `update.sh`، `sqlite_state.py`، `baci-linux-amd64.gz`، `SHA256SUMS` و `books/pdf-resources.zip` را از همان ref دانلود و checksumها را بررسی می‌کند. برای production مقدار `BACI_NATIVE_REF` را با **full commit hash** همان نسخه جایگزین کنید. بستهٔ repository امضای `RELEASE.json` ندارد و launcher صریحاً حالت سازگاری legacy با `BACI_NATIVE_ALLOW_UNSIGNED=1` را فعال می‌کند؛ برای مسیر signed release از `BACI_NATIVE_ARCHIVE` و public key مربوط به همان release استفاده کنید. این launcher نه نصب تازه است و نه `--replace`.

### چه چیزی حفظ می‌شود

- `baci.service` و drop-inهای آن، از جمله `ExecStart`، کاربر، گروه، قابلیت‌ها و تنظیمات hardening؛ unit بازنویسی نمی‌شود.
- `/var/lib/baci` شامل `baci.db`، حساب‌ها و نشست‌ها، school snapshot، books، movies، journal و سایر داده‌ها.
- `cert.pem`، `key.pem` و `network.json` و تنظیمات NAT/TURN موجود؛ نیازی به وارد کردن دوبارهٔ HOST، cert یا key نیست.
- وضعیت enabled service تغییر نمی‌کند. اگر سرویس قبل از update inactive بوده باشد، فقط برای health check شروع می‌شود و بعد دوباره stop می‌شود.

فقط `/opt/baci/baci` با binary تازه جایگزین می‌شود. قبل از stop شدن سرویس، package checksum و gzip بررسی می‌شوند؛ بعد از stop، کپی کامل base، state و unit با `diff` تأیید می‌شود. binary تازه داخل همان filesystem staging می‌شود و با rename atomic جایگزین می‌گردد. سپس service start و HTTPS health check انجام می‌شود.

برای آرشیو امضاشدهٔ انتشار، فایل `RELEASE.json` و `RELEASE.sig` داخل بسته هستند، اما کلید خصوصی هرگز در بسته یا ریپو قرار نمی‌گیرد. کلید عمومی انتشار به‌صورت asset جداگانه منتشر می‌شود؛ پیش از `--check` یا `--apply` مسیر مطلق آن را با متغیر `BACI_NATIVE_PUBLIC_KEY` و مسیر مطلق آرشیو را با `BACI_NATIVE_ARCHIVE` بدهید. launcher تازه همین archive را verify می‌کند و installer را از repository می‌گیرد. **آرشیو signed revision 12 برای حفظ امضای موجود بازنویسی نشده است**؛ package.sh برای bundleهای آینده `fresh-install.sh` را هم در inventory قرار می‌دهد.

### safety و rollback

Preflight نصب موجود، مسیرهای mount یا symlink، unit غیرمنتظره، بستهٔ خراب و connectionهای فعال native را رد می‌کند. اگر start یا health check ناموفق باشد، installer تلاش می‌کند binary قبلی و state را از backup برگرداند و سرویس قبلی را به وضعیت active یا inactive اولیه برگرداند. backup و treeٔ state ناموفق برای بررسی نگه داشته می‌شوند. اگر rollback خودکار ممکن نباشد، سرویس را stop کرده و از مسیر backup گزارش‌شده recovery دستی انجام دهید؛ داده را حذف نکنید.

این update migration از Class42/PHP/MariaDB نیست و acceptance production را اثبات نمی‌کند. پیش از استفادهٔ عملیاتی، backup/restore واقعی، ورود با حساب موجود، browser، recording، TURN/WAN و reboot persistence را جداگانه آزمون کنید.

## یک دستور جایگزینی کامل legacy (فقط Class42 شناخته‌شده)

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

نصب جدید هیچ حساب مدرسه‌ای نمی‌سازد. یک مدیر محلی با رمز تصادفی ساخته می‌شود. در مسیر legacy `--replace` credentialها در terminal چاپ می‌شوند و در فایل root-only داخل بکاپ نیز ذخیره می‌شوند؛ در مسیر تازهٔ `--fresh` فقط فایل root-only backup credentialها را نگه می‌دارد و رمز در terminal چاپ نمی‌شود. خروجی terminal legacy ممکن است در log ذخیره شود؛ پس از یادداشت کردن رمز، آن را از log پاک کنید:

```bash
cat /root/baci-native-backup-TIMESTAMP/initial-admin.txt
```

پس از ورود، همگام‌سازی مدرسه را با JSON امضاشده و آزمون جداگانه انجام دهید. برای NAT/TURN و تمدید گواهی، چون Caddy قدیم حذف شده است، باید مسیر renewal جدیدی تنظیم شود.

## همگام‌سازی با پلاگین کلاس مجازی مدرسه

native به MariaDB یا جدول‌های مدرسه وصل نمی‌شود. منبع اطلاعات همان پل امضاشدهٔ افزونهٔ کلاس مجازی سایت مدرسه است: `plugins/class-bridge.php`. در مدیر افزونه‌ها، `portal_origin` باید نشانی HTTPS native باشد، `bridge_sync` فعال باشد و ساعت زنگ‌ها در تنظیمات افزونه ثبت شده باشد. کلید مشترک را فقط از همان پنل و فقط روی ماشین native وارد کنید؛ کلید را در چت، آرگومان فرمان یا لاگ نگذارید.

**روش پیشنهادی (بصری، بدون SSH و بدون ری‌استارت):** با حساب مدیر وارد `/admin/settings` شوید. در بخش «همگام‌سازی اطلاعات»، فرم «اتصال به مدرسه» نشانی کامل پل و کلید مشترک را می‌گیرد و پس از ذخیره بی‌درنگ فعال می‌شود (همان لحظه دکمهٔ «همگام‌سازی با مدرسه» ظاهر می‌شود). مقدارها در جدول `bridge_cfg` داخل SQLite با دسترسی خود سرویس می‌نشینند؛ کلید هرگز در پاسخ صفحه، لاگ یا آرگومان فرمان نمی‌آید. دکمهٔ «قطع اتصال» به حالت قبل (فایل boot یا trial) برمی‌گرداند.

**روش جایگزین (SSH):** از بستهٔ استخراج‌شدهٔ native روی ماشین، فایل JSON را با دو ورودی مخفی بسازید (نشانی کامل پل، نه فقط دامنهٔ سایت):

```bash
umask 077
read -rp 'School bridge URL: ' url
read -rsp 'Shared key: ' key; echo
printf '%s\n%s\n' "$url" "$key" | python3 -c 'import json,sys; print(json.dumps({"url":sys.stdin.readline().strip(),"key":sys.stdin.readline().strip()}))' > /root/baci-school.json
unset url key
chmod 600 /root/baci-school.json
bash school-bridge.sh --check < /root/baci-school.json
bash school-bridge.sh --apply < /root/baci-school.json
systemctl restart baci.service
```

`--apply` فقط `/etc/baci-native/school.json` را با دسترسی مناسب کاربر سرویس نصب می‌کند؛ unit، SQLite، حساب‌ها، TLS و network را تغییر نمی‌دهد و service را restart نمی‌کند. restart بالا فقط برای بارگذاری credential است. سپس با مدیر محلی یا مدیر مدرسه وارد `/admin/settings` شوید و «همگام‌سازی با مدرسه» را بزنید. `school-bridge.sh --status` فقط شمار ردیف‌های snapshot را چاپ می‌کند.

**نشست‌ها پس از sync پابرجا می‌مانند:** همگام‌سازی دستی یا خودکار دبیران و دانش‌آموزانِ واردشده را خارج نمی‌کند؛ فقط حساب‌هایی که در دادهٔ جدید مسدود یا حذف شده‌اند همان لحظه قطع می‌شوند. اگر دبیری هنگام برگزاری پیام «زمان این زنگ نیست…» دید (مثلاً شب هنگام)، تیک «شروع فقط در روز و ساعت زنگ مدرسه» را در تنظیمات بردارید یا `manualBells`/`weeklyBells` را برای برگزاری خارج از ساعت فعال کنید.

برنامهٔ هفتگی از `class_schedules` و `bells` همین snapshot ساخته می‌شود. پس از sync، سال تحصیلی فعال، نام کلاس، روز و شمارهٔ زنگ را در داشبورد بررسی کنید. برای شروع دستی زنگ‌های خارج از ساعت، گزینه‌های مربوطه را در همان تنظیمات فعال کنید؛ دانش‌آموز فقط طبق سیاست حضور می‌تواند وارد شود. sync موفق به‌تنهایی معادل acceptance کامل Class42 نیست و phasesهای `PARITY.fa.md` همچنان لازم‌اند.

## محدودیت‌ها

`--fresh` برای VPS خالی است و migration داده انجام نمی‌دهد. `--replace` فقط legacy replacement است و بکاپ old data برای recovery است، نه import خودکار. `--update` فقط binaryِ نصب native موجود را عوض می‌کند و migration legacy انجام نمی‌دهد. آزمون real-browser، TURN/WAN، backup/restore، ارسال ربات، ضبط طولانی و ظرفیت واقعی VPS هنوز باید قبل از استفادهٔ عملیاتی تأیید شوند.
