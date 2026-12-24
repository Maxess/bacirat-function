# native 0.2.31 و VPS 1.3.7 — پیش‌انتشار unsigned

> **وضعیت:** این release یک pre-release unsigned است. native 0.2.31 شامل اصلاح retry رندر فیلم است؛ بسته legacy کامل، همان آرشیو Verified v1.3.7 است و در این release بازسازی یا آزمون VM جدید نشده است. این سند acceptance production، مرورگر واقعی، TURN/WAN یا ظرفیت VPS را اثبات نمی‌کند.

release روی branch `arena/2d94c576-bacirat-function` و بدون merge روی `main` ساخته می‌شود. برای production، `REF` را با **full commit hash همان release** جایگزین کنید. native unsigned با `BACI_NATIVE_ALLOW_UNSIGNED=1` و update-from-github با checksum inventory کار می‌کند؛ این بسته signed نیست.

## ۱) native: نصب از صفر روی VPS خالی

پیش‌نیاز: Ubuntu 24.04 LTS amd64، systemd، DNS و گواهی full-chain با کلید خصوصی بدون رمز، و پورت‌های لازم. نصب fresh داده قدیمی Class42/PHP/MariaDB را import نمی‌کند.

### launcher از GitHub

```bash
REF=class45-parity.27
curl -fsSL -H 'Accept: application/vnd.github.raw+json' \
  "https://api.github.com/repos/Maxess/bacirat-function/contents/release/native/fresh-install-from-github.sh?ref=$REF" \
  -o /tmp/baci-fresh-install-0.2.31.sh

sudo env BACI_NATIVE_REF="$REF" BACI_NATIVE_UNSIGNED=1 \
  bash /tmp/baci-fresh-install-0.2.31.sh --check \
  --host school.example.org \
  --cert /etc/letsencrypt/live/school.example.org/fullchain.pem \
  --key /etc/letsencrypt/live/school.example.org/privkey.pem
```

پس از `Fresh preflight OK` و در maintenance-window:

```bash
sudo env BACI_NATIVE_REF="$REF" BACI_NATIVE_UNSIGNED=1 \
  bash /tmp/baci-fresh-install-0.2.31.sh --apply --confirm INSTALL_NATIVE \
  --host school.example.org \
  --cert /etc/letsencrypt/live/school.example.org/fullchain.pem \
  --key /etc/letsencrypt/live/school.example.org/privkey.pem \
  --install-deps
```

### آرشیو unsigned برای نصب offline

آرشیو و checksum را از همان ref در repository بگیرید (بدون نیاز به asset release):

```bash
REF=class45-parity.27
BASE='https://api.github.com/repos/Maxess/bacirat-function/contents'
cd /tmp
curl -fsSL -H 'Accept: application/vnd.github.raw+json' \
  --get --data-urlencode "ref=$REF" \
  "$BASE/artifacts/baci-native-replacement-0.2.31-unsigned.tar.gz" \
  -o baci-native-replacement-0.2.31-unsigned.tar.gz
curl -fsSL -H 'Accept: application/vnd.github.raw+json' \
  --get --data-urlencode "ref=$REF" \
  "$BASE/artifacts/baci-native-replacement-0.2.31-unsigned.tar.gz.sha256" \
  -o baci-native-replacement-0.2.31-unsigned.tar.gz.sha256
sha256sum -c baci-native-replacement-0.2.31-unsigned.tar.gz.sha256
mkdir -p /tmp/baci-native-0.2.31
tar -xzf baci-native-replacement-0.2.31-unsigned.tar.gz -C /tmp/baci-native-0.2.31
PKG=/tmp/baci-native-0.2.31/baci-native-replacement-0.2.31-unsigned

sudo env BACI_NATIVE_ALLOW_UNSIGNED=1 \
  bash "$PKG/fresh-install.sh" --check \
  --host school.example.org \
  --cert /etc/letsencrypt/live/school.example.org/fullchain.pem \
  --key /etc/letsencrypt/live/school.example.org/privkey.pem
```

apply همان فرمان با `--apply --confirm INSTALL_NATIVE` و در صورت نیاز `--install-deps` است، فقط پس از پیش‌بررسی و maintenance-window.

## ۲) native: به‌روزرسانی نصب native موجود

فقط برای نصب native موجود استفاده کنید؛ نه برای VPS خالی و نه legacy Class42.

```bash
REF=class45-parity.27
curl -fsSL -H 'Accept: application/vnd.github.raw+json' \
  "https://api.github.com/repos/Maxess/bacirat-function/contents/release/native/update-from-github.sh?ref=$REF" \
  -o /tmp/baci-update-from-github-0.2.31.sh
sudo env BACI_NATIVE_REF="$REF" \
  bash /tmp/baci-update-from-github-0.2.31.sh --check
```

پس از backup خارجی ماشین، بستن کلاس‌ها و maintenance-window:

```bash
sudo env BACI_NATIVE_REF="$REF" \
  bash /tmp/baci-update-from-github-0.2.31.sh --apply --confirm UPDATE_NATIVE
```

این مسیر unit، TLS، network و SQLite موجود را preserve می‌کند و `--replace` یا `easy-install.sh` نیست.

## ۳) legacy کامل: نصب از صفر

بسته کامل legacy همچنان انتشار موجود [`vps-offline-v1.3.7`](https://github.com/Maxess/bacirat-function/releases/tag/vps-offline-v1.3.7) است. روی VPS خالی Ubuntu 24.04 amd64، پس از بررسی هش و آماده‌سازی DNS/TLS:

```bash
work=$(mktemp -d) && cd "$work"
curl -fL \
  https://github.com/Maxess/bacirat-function/releases/download/vps-offline-v1.3.7/install-vps.sh \
  -o install-vps.sh
printf '%s  %s\n' '056e187903986b0232598e8f7455f231b4887386dfa97feaf47801a63367b4be' install-vps.sh | sha256sum -c
sudo bash ./install-vps.sh --check
# پس از preflight و maintenance-window:
sudo bash ./install-vps.sh
```

آرشیو نصب و checksum رسمی:

- [baci-classroom-vps-offline-v1.3.7-ubuntu24.04-amd64.tar.gz](https://github.com/Maxess/bacirat-function/releases/download/vps-offline-v1.3.7/baci-classroom-vps-offline-v1.3.7-ubuntu24.04-amd64.tar.gz)
- [SHA256SUMS](https://github.com/Maxess/bacirat-function/releases/download/vps-offline-v1.3.7/baci-classroom-vps-offline-v1.3.7-ubuntu24.04-amd64-SHA256SUMS.txt)
- [راهنمای کامل فارسی](https://github.com/Maxess/bacirat-function/releases/download/vps-offline-v1.3.7/baci-vps-install-v1.3.7-fa.md)

پس از نصب fresh، ZIP سایت و pairing طبق همان راهنما لازم است؛ نصب fresh جایگزین داده یا سایت موجود نیست.

## ۴) legacy موجود: فقط updateهای component-specific

برای نصب مدیریت‌شدهٔ legacy سازگار، پس از backup، بستن کلاس‌ها و تخلیه صف، از پوشهٔ والد آرشیو جدید استخراج‌شده:

```bash
sudo bash baci-classroom-vps-offline/install.sh --update-recorder --check
sudo bash baci-classroom-vps-offline/install.sh --update-udp --check
# فقط اگر پیش‌بررسی مربوط قبول شد و maintenance-window مجاز است:
sudo bash baci-classroom-vps-offline/install.sh --update-recorder
sudo bash baci-classroom-vps-offline/install.sh --update-udp
```

`--update-recorder` فقط برای Recorder مدیریت‌شدهٔ r3/r4 و `--update-udp` فقط برای نصب SFU مدیریت‌شدهٔ سازگار است. این‌ها update عمومی کل پلتفرم نیستند. روی VPS موجود، `install-vps.sh` یا `install.sh` را به‌عنوان fresh install اجرا نکنید.

## محدودیت‌ها

- native 0.2.31 unsigned است و signed release نیست.
- native fresh نصب Class42/PHP/MariaDB موجود را migration نمی‌کند.
- legacy v1.3.7 در این release بازسازی نشده و آزمون VM جدید ندارد؛ تنها همان bytes و release قبلی لینک شده است.
- قبل از production، backup/restore، browser، recording، TURN/WAN و reboot persistence را جداگانه آزمون کنید.
