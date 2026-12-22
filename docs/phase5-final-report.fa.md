# Phase 5 — native lifecycle و signed release 0.2.30

این سند خلاصهٔ تصمیم‌ها و evidenceهای Phase 5 را در repository نگه می‌دارد. برای جزئیات routeها، tables و parity detailها، [workbook فارسی 0.2.30](system-architecture-fa-0.2.30.xlsx) و [PARITY-MATRIX](../release/native/PARITY-MATRIX.fa.md) ملاک هستند.

## Scope و تصمیم‌های طراحی

- هستهٔ Go/Pion/SQLite با دو execution mode: `core` و `worker`؛ worker فقط deferred jobs، rendering و delivery را اجرا می‌کند و HTTPS/Pion جدا ندارد.
- lease و cancellation برای jobها، strict JSON برای configuration و health/capacity/gateway instrumentation.
- unitهای systemd با `Type=notify`، watchdog، restart policy، resource limits و hardening؛ core و worker runtime directory جدا دارند.
- SQLite با WAL، foreign keys و `sqlite_state.py` برای backup/restore/check؛ backup باید self-contained باشد و sidecarهای ناقص را قبول نکند.
- release payload با `RELEASE.json`، `RELEASE.sig` و public key Ed25519 تأیید می‌شود. private signing key هرگز در package یا repository قرار نمی‌گیرد.
- مسیر update نصب native موجود non-destructive است؛ مسیر `--replace` legacy Class42 است و مسیر تازهٔ clean-VPS با `--fresh` جدا شده است.

## نسخه و artifactهای حفظ‌شده

- native Go source baseline: `8459a19d445a5d0119f4c3f173916462a25643a9`.
- signed bundle revision: `12`.
- archive: [`artifacts/baci-native-replacement-0.2.30.tar.gz`](../artifacts/baci-native-replacement-0.2.30.tar.gz).
- SHA-256 archive: `ba7409f65f246e95e6e86c0e5e43fc14a80813b97d965d38accb9ed347458c7d`.
- public verification key: [`artifacts/baci-native-replacement-0.2.30.public-key.pem`](../artifacts/baci-native-replacement-0.2.30.public-key.pem).
- release: [`class45-parity.26`](https://github.com/Maxess/bacirat-function/releases/tag/class45-parity.26) به‌صورت prerelease.
- workbook final: [`docs/system-architecture-fa-0.2.30.xlsx`](system-architecture-fa-0.2.30.xlsx), 27 sheet, SHA-256 `76a98f59d555a00ea29c2717f6d336df4030ec168eff41991ccc075c58234600`.
- دانلود پایدار workbook با commit pin:
  `https://raw.githubusercontent.com/Maxess/bacirat-function/ef6b5eff3ab8a35f24e58fc74597fc5e740db608/docs/system-architecture-fa-0.2.30.xlsx`.

> آرشیو signed revision 12 برای حفظ امضای موجود بازنویسی نشده است. installer تازهٔ clean-VPS و launcher از repository گرفته می‌شوند و payload داخل همان آرشیو امضاشده تأیید می‌شود. package.sh برای بسته‌های آینده fresh-install.sh را هم در manifest قرار می‌دهد.

## Parity و discrepancy ثبت‌شده

- workbook: 27 sheet، 23 table، 29 HTTPS route به‌علاوهٔ `/healthz` جدا، 185 test و 14 benchmark در source inventory؛ این اعداد source inspection هستند، نه result اجرای production.
- parity detail: 76 row با `61 ✅ · 5 🟡 · 1 ❌ · 9 ⚙️`.
- summary قدیمی: `58 ✅ · 5 🟡 · 1 ❌ · 9 ⚙️ · 73`.
- تفاوت 73/76 و 58/61 عمداً force نشده و در workbook ثبت شده است؛ عدد summary را به detailها تغییر ندهید.

## Test evidence و محدودیت‌ها

- `python3 -m unittest tests.test_phase5_release`: 9 test در این checkout pass شد.
- `bash tests/native-update.sh`: مسیر update unsigned و signed archive در staging pass شد.
- `bash tests/native-fresh.sh`: پیش‌شرط read-only، refusal، dependency gate، core/worker، administrator، SQLite و rollback در staging pass شد؛ با signed archive هم تمرین شد.
- binary واقعی native در staging با certificate خودامضا روی پورت آزمایشی اجرا شد: HTTPS index، health socketهای core و worker و resource واقعی `runtime/pdf.worker.min.mjs` pass شدند. این rehearsal systemd یا VPS واقعی نیست.
- clean installer/launcher commit `f47e09ebc4438365cba94e425458c818b630b8b8`: دانلود واقعی از GitHub API و signed preflight در staging pass شد.
- این tests با fake systemctl/account/network انجام می‌شوند. rehearsal واقعی Ubuntu 24.04 با systemd و FFmpeg انجام نشده است.
- اجرای کامل Go testها قبلاً در dependency resolution برای `golang.org/x/crypto`، `x/net`، `x/sys` و `x/time` متوقف شد؛ این یک passing result نیست.
- sandbox فعلی FFmpeg و systemd واقعی ندارد؛ بنابراین production acceptance، TURN/WAN، real browser، backup/restore واقعی و ظرفیت VPS اثبات نشده است.

## Install experience حفظ‌شده

راهنمای مرحله‌به‌مرحلهٔ نصب از صفر، update، TLS، FFmpeg، PDF runtime، credential اولیه و rollback در [native-fresh-install-vps.fa.md](native-fresh-install-vps.fa.md) است. تصمیم‌های legacy replacement و parity در [README native](../release/native/README.fa.md) و [PARITY.fa.md](../release/native/PARITY.fa.md) نگه داشته شده‌اند.
