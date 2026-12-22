# Native 0.2.30 — شاخص preservation repository

این سند برای جلوگیری از گم‌شدن اطلاعات، تغییرات، داده‌های طراحی و تجربهٔ install/update تهیه شده است. هدف آن جایگزین کردن تاریخچه نیست؛ مسیرهای source، گزارش‌ها، workbook و artifacts را به هم وصل می‌کند.

## ۱. نصب تازه و تجربهٔ کاربری

- [راهنمای نصب native از صفر روی VPS خالی](native-fresh-install-vps.fa.md): پیش‌نیاز Ubuntu/TLS/DNS/firewall، launcher، preflight، apply، update، credential و rollback.
- [README native](../release/native/README.fa.md): سه مسیر جدا `fresh`، `update` و legacy `replace`.
- `release/native/fresh-install.sh`: installer non-destructive clean-VPS.
- `release/native/fresh-install-from-github.sh`: launcher با archive signed و public key.
- `release/native/install.sh`: wrapper با `--fresh` و `--update`؛ مسیر legacy `--replace` حفظ شده است.
- `release/native/update.sh`: update نصب native موجود بدون overwrite state.
- `tests/native-fresh.sh` و `tests/native-update.sh`: staging harnessهای قابل بازاجرا.

## ۲. Phase 0–5 و تصمیم‌های معماری

| مرحله | سند | موضوع حفظ‌شده |
|---|---|---|
| Phase 0 | [phase0-audit.md](phase0-audit.md) | audit و شکاف‌های اولیه |
| Phase 1 | [phase1-sfu-qos.md](phase1-sfu-qos.md) | bounded egress، voice lanes و fanout |
| Phase 2 | [phase2-core-worker.md](phase2-core-worker.md) | core/worker و leased job queue |
| Phase 3 | [phase3-recording-integrity.md](phase3-recording-integrity.md) | integrity، A/V sync و crash recovery |
| Phase 4 | [phase4-adaptive-capacity.md](phase4-adaptive-capacity.md) | GREEN/YELLOW/RED shadow-first capacity controller |
| Phase 4 final | [phase4-final-report.md](phase4-final-report.md) | نتیجه و محدودیت‌های Phase 4 |
| Phase 5 | [phase5-final-report.fa.md](phase5-final-report.fa.md) | lifecycle، strict JSON، health، SQLite و signed release |
| Parity | [PARITY.fa.md](../release/native/PARITY.fa.md) و [PARITY-MATRIX.fa.md](../release/native/PARITY-MATRIX.fa.md) | نقش‌ها، routeها و discrepancyهای 73/76 |

معماری و تصمیم‌های VPS تاریخی نیز حفظ شده‌اند:

- [baci-go-sfu-sqlite-architecture.fa.md](baci-go-sfu-sqlite-architecture.fa.md)
- [architecture-report-0.2.16.fa.md](architecture-report-0.2.16.fa.md)
- [vps-noble-dependencies.fa.md](vps-noble-dependencies.fa.md)
- [vps-compact-rehearsal.fa.md](vps-compact-rehearsal.fa.md)
- [vps-efficiency-before-after.fa.md](vps-efficiency-before-after.fa.md)
- [vps-high-udp-optimization.fa.md](vps-high-udp-optimization.fa.md)
- [vps-school-capacity.fa.md](vps-school-capacity.fa.md)
- [vps-sfu-cpu.fa.md](vps-sfu-cpu.fa.md)
- [install-vps-from-github.fa.md](install-vps-from-github.fa.md) (مسیر تاریخی VPS/legacy؛ برای native fresh از راهنمای تازه استفاده کنید)

## ۳. Workbook و داده‌های طراحی

- [system-architecture-fa-0.2.30.xlsx](system-architecture-fa-0.2.30.xlsx): workbook نهایی 27 sheet، 23 table، 29 HTTPS route به‌علاوهٔ `/healthz`، 185 test و 14 benchmark در source inventory.
- SHA-256 workbook: `76a98f59d555a00ea29c2717f6d336df4030ec168eff41991ccc075c58234600`.
- دانلود commit-pinned:
  `https://raw.githubusercontent.com/Maxess/bacirat-function/ef6b5eff3ab8a35f24e58fc74597fc5e740db608/docs/system-architecture-fa-0.2.30.xlsx`.
- [system-architecture-fa.xlsx](system-architecture-fa.xlsx): workbook تاریخی 17 sheet مربوط به 0.2.29؛ بدون overwrite حفظ شده است.
- Parity detailها شامل 76 row و discrepancy summary `73` در workbook و PARITY-MATRIX ثبت شده‌اند؛ عدد اشتباه old assertion اصلاح نشده بلکه discrepancy حفظ شده است.

## ۴. Release artifacts و verification

| فایل | نقش |
|---|---|
| [baci-native-replacement-0.2.30.tar.gz](../artifacts/baci-native-replacement-0.2.30.tar.gz) | signed native payload revision 12 |
| [baci-native-replacement-0.2.30.tar.gz.sha256](../artifacts/baci-native-replacement-0.2.30.tar.gz.sha256) | checksum archive |
| [baci-native-replacement-0.2.30.public-key.pem](../artifacts/baci-native-replacement-0.2.30.public-key.pem) | public Ed25519 verification key |
| [SHA256SUMS](../release/native/SHA256SUMS) | checksum binary و PDF runtime در package directory |
| [verify_release.py](../release/native/verify_release.py) | signature، inventory، hash و safe extraction |
| [sqlite_state.py](../release/native/sqlite_state.py) | WAL backup/restore/check |

SHA-256 archive: `ba7409f65f246e95e6e86c0e5e43fc14a80813b97d965d38accb9ed347458c7d`.

Release page: [`class45-parity.26`](https://github.com/Maxess/bacirat-function/releases/tag/class45-parity.26) (prerelease). native Go baseline در Phase 5: `8459a19d445a5d0119f4c3f173916462a25643a9`.

Clean installer/launcher verification commit: `f47e09ebc4438365cba94e425458c818b630b8b8` (GitHub API download and signed preflight passed in staging).

**نکتهٔ integrity:** signed revision 12 برای حفظ signature موجود بازنویسی نشده است. launcher فایل‌های installer تازه را از ref repository می‌گیرد و payload را با `verify_release.py` تأیید می‌کند. package.sh برای bundleهای آینده `fresh-install.sh` را نیز در signed inventory قرار می‌دهد.

## ۵. داده و credential

- هیچ private signing key، private TLS key، live production user data یا credential واقعی در این اسناد قرار داده نشده است.
- fresh install یک administrator محلی تازه با رمز تصادفی می‌سازد و credential را در backup root-only می‌نویسد؛ آن را در repository ذخیره نمی‌کند.
- fresh SQLite خالی است. accounts، reports، books، recordings و سایر دادهٔ legacy import نمی‌شوند. برای migration واقعی باید یک فرآیند export/import جداگانه و آزمون‌شده مشخص شود.

## ۶. حدود evidence

نتایج staging و source inspection در [phase5-final-report.fa.md](phase5-final-report.fa.md) ثبت شده‌اند. آن‌ها معادل acceptance واقعی VPS، مرورگر، TURN/WAN، backup/restore تولیدی یا ظرفیت production نیستند. برای production، rehearsal واقعی Ubuntu 24.04 با systemd/FFmpeg و آزمون عملیاتی جداگانه لازم است.
