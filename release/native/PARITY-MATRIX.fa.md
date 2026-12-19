# ماتریس برابری Class42 — وضعیت native

این سند **inventory فاز ۱** از [PARITY.fa.md](PARITY.fa.md) است؛ اعلام completion نیست. هر سطر یک قابلیت از مرجع Class42 را با معادل native، شاهد کد/تست و وضعیت آن نشان می‌دهد. مرجع، Class42 legacy در همین repository است: پرتال در `server/portal/` و کلاس در `school-addon/upload/online-classroom/`.

**علائم:**

- ✅ — کاملِ ادعاشده؛ دست‌کم یک شاهد کد یا تست دارد.
- 🟡 — جزئی؛ هسته هست اما قرارداد، نقش، صفحه‌بندی یا لبهٔ Class42 را ندارد.
- ❌ — در native نیست؛ باید در phaseهای بعد port یا معادل‌سازی شود.
- ➖ — در معماری Go/Pion منسوخ است؛ معادل native دلیل دیگری دارد و قرارداد Class42 حفظ نمی‌شود.

آخرین بازبینی: پس از ادغام شاخهٔ Class42 (`38f0c54`) و incremental فاز ۲ (ورود/نشست، گزارش‌ها و صفحه‌بندی).

## ۰. ورود، نشست و نقش‌ها

| قابلیت | مرجع Class42 | وضعیت | شاهد native |
|---|---|---|---|
| ورود نقش‌دار مدرسه با انتخاب نقش (admin/teacher/student) | `server/portal/public/index.php` مسیر `/login` | ✅ | `cmd/native/main.go` (`login`)، `portal.go` (`schoolLogin`) — `TestSchoolRoles` |
| ورود محلی مدیرِ تازه بدون snapshot مدرسه | — (نیاز bridge) | ✅ | `main.go` — `TestDashboardLocalAdminWithoutSchoolSnapshot` |
| ترتیب دقیق resolution نام مدیر مدرسه با fallback امن | `admins` سپس `{role}s` | ✅ | `auth.go` (`adminLogin`) — `TestAdminNameResolution` |
| ورود دانش‌آموز با رمز یا سریال شناسنامه | `baciSerialProof` | ✅ | `schoolLogin` با `portal-serial-v1` و `serial_proofs` |
| محدودیت نرخ ورود (شمارش ۲۰ تلاش در دقیقه برای هر IP) | `login-limit` | ✅ | پنجرهٔ per-IP (۲۰) و per-user (۱۵) در جدول `attempts` با ریست پس از ورود موفق؛ پشت reverse-proxy فقط شمارندهٔ کاربر فعال می‌شود — `TestLoginRateLimitAndRemember` |
| «مرا به خاطر بسپار» ۱۴ روزه و نشست ۱۲ ساعته | cookie با `until` | ✅ | `loginTTL`/`sessionCookie` (۱۲ ساعت پیش‌فرض، ۱۴ روز با remember) و چک‌باکس در `login.html` — `TestLoginRateLimitAndRemember` |
| مسدودسازی حساب (`blocked`) و اعمال بلافاصله در هر درخواست | `$s->get('blocked',…)` | ✅ | `routes()` و `users()` — پوشش در `TestSchoolRoles` |
| باطل‌سازی نشست با تغییر version snapshot مدرسه | `$_SESSION['version']` | ✅ | `schoolSession` (عدم تطابق version → nil) — `TestSchoolSnapshotCacheUsesRevision` |
| خروج و پاک‌سازی هر دو جدول نشست | `session_destroy` | ✅ | `logoutTokens` / `logout` |
| سازگاری هش رمزهای PHP (argon/bcrypt) | `password_verify` | ✅ | `auth.go` (`verifyPassword`) — `TestArgonPHP` |

## ۱. سازگاری routeها، queryها و دارایی‌ها

| قابلیت | مرجع Class42 | وضعیت | شاهد native |
|---|---|---|---|
| فونت پرتال با cache طولانی | `route=font` (Vazirmatn FD) | ➖ | فونت Shabnam FD در `/web/` (embedded) |
| سرو JS/CSS با نسخهٔ hash و `immutable` | `route=asset` + `v=portal-529` | 🟡 | `/web/` با `max-age=300`؛ بدون hash/immutable — `TestStaticAssetsSkipPrivateSessionLookup` |
| منابع pdf.js (cmaps/wasm/runtime) از zip خصوصی | `route=pdf` | ✅ | `GET /pdf` (`pdfResources`) |
| قرارداد سیمی API اتاق (`app=room&route=api`، اکشن‌های `api.php`) | `api.php` | ❌ | فاز ۳؛ فعلاً `POST /lesson` و `POST /` با قرارداد `pion-*` و WS مبتنی بر `Op` |
| بستهٔ HTML/JS کلاس (`app=room&route=content`) | `content.php` | ❌ | قالب‌های `student.html` / `teacher.html` (ساختار متفاوت) |
| recording API سراسری | `route=recording` → `recording-api.php` | 🟡 | فقط `/admin/films` (لیست/کنترل/پخش) |
| callback رویدادهای رسانه | `route=events` (LiveKit HS256) | ➖ | معماری Pion: journal و `NativeHealth` |
| پارامترهای query قدیمی (`?view=`, `?class=`, `?users=`, `?offset=`) | `index.php` و `dashboard.php` | 🟡 | `view=` برای داشبورد هست؛ `class=` جایگزین `slot=` شده؛ `offset=` نیست |
| صفحهٔ ورود و ریدایرکت `/` | `home()` | ✅ | `room()` و `dashboard()` |

## ۲. کلاس، تقویم، فایل‌های کلاس و کتاب‌ها

| قابلیت | مرجع Class42 | وضعیت | شاهد native |
|---|---|---|---|
| فهرست کلاس‌های من با گروه‌بندی «در حال برگزاری / امروز / هفته» | `view=classes` | ✅ | `dashboard()` با `Groups` |
| دسترسی کلاس بر اساس برنامهٔ هفتگی، نقش و پنجرهٔ زنگ | `cl_access_class` | ✅ | `person.allows` + `school.window` — `TestWindowAndRoll`، `TestRolesAndEpoch` |
| ساخت کلاس دستی (`create-xclass` نمره‌ای/عمومی) | `index.php` POST | ❌ | کلاس‌ها فقط از snapshot مدرسه می‌آیند |
| کلاس/ورود آزمایشی جمعه | `CL_FRIDAY_SLOT` | 🟡 | با پرچم‌های `FridayClasses`/`FridayStudents` و پنجرهٔ strict؛ slot مجزا و رفتار «آزمایش جمعهٔ ۲۴ ساعته» پورت نشده |
| شروع دستی زنگ‌های امروز/هفتگی/تکراری | `repeat/weekly/manual_bells` | ✅ | `options` + `lesson()` — `TestNativeClass42OptionsRoundTrip` |
| تقویم شمسی و ساعت تهران در مرز نمایش | `calendar.php` | 🟡 | `time.In(tehran)` همه‌جا هست؛ یکدستی ارقام/تاریخ فارسی در خروجی‌ها کامل نیست |
| فایل‌های کلاس و منابع (`class-files.php`، `resource-save/use/remove`) | `class-files.php` | ❌ | — |
| فهرست کتاب‌ها و انتخاب/سند در اتاق | `textbooks.php` + `book-*` | ✅ | `books.go` + اکشن‌های `pion-books`/`pion-select`/`pion-document` — `TestBookSelection` |
| ورود/بررسی کتاب (`book-import`، `accept/hold/reject/retry`) | `book-import.php` | ❌ | — |
| نمای مدیریت کتاب‌ها | `textbooks-view.php` | 🟡 | `view=books` فقط فهرست read-only |

## ۳. کلاس زنده (تخته، چت، صفحه، صدا)

| قابلیت | مرجع Class42 | وضعیت | شاهد native |
|---|---|---|---|
| ورود با بلیط و سقف صندلی | `ticket` | ✅ | `pion-ticket` + `AdmitNative` + `seats()` — `TestRolesAndEpoch` |
| باز و بسته کردن زنگ توسط دبیر | `open` / `close` | ✅ | `pion-open` / `pion-close` |
| چت اتاق | `chat` | ✅ | WS `post` در `gateway.go` + `pion-room.js` |
| تخته: قلم، واگرد، پاک‌کردن، صفحه، پیش‌نمایش، زوم | `board-ink/clear/page/preview` | ✅ | `gateway.go` (`draw`/`undo`/`clear`/`page`/`preview`) |
| لیزر با محو شدن از انتها | `board-ink` (lossy) | ✅ | مسیر lossy در `livecore` + `pion-room.js` |
| آپلود تصویر/PDF روی تخته | `upload` / `board-preview` | 🟡 | فرم `board-upload` هست؛ فایل اصلی ذخیره نمی‌شود و rasterize در presenter انجام می‌شود |
| اشتراک صفحه با لایه‌های کم‌مصرف | `screen-access` | ✅ | `screen` / `screenLow` / `screenAudio` در `pion-room.js` |
| اجازه/لغو میکروفون و دوربین توسط دبیر | `set-access` | ✅ جزئی | `grant` / `group-grant` در `gateway.go` |
| کنترل کیفیت هر منبع در اتاق | `set-quality` | 🟡 | تله‌متری `quality` و یادگیری ظرفیت هست؛ انتخاب دستی کیفیت per-source و پیش‌فرض‌های چهارگانهٔ `quality.php` نیست |
| قفل/سیاست روشن‌ماندن صفحه | `set-wake` | ✅ | `teacher.html` (`wake-control`) |
| ورود مهمان با لینک، بدون نشست مدرسه | `cl_guest_login` | ✅ | `guest.go` (`invite`/`guest`) — `TestGuestScope` |
| صدا/voice و مسیر کم‌مصرف وبکم | `media.php` | ✅ جزئی | `voice_track.go` و لایه‌های وبکم در `livecore` |
| حفظ نشست و بازیابی پس از قطع اتصال | `status`/`board-sync` | 🟡 | journal و بازیابی در `livecore` هست؛ برابری رفتاری با `board-sync` اثبات نشده |
| برابری قرارداد سیمی (`status/open/leave/…`) | `api.php` | ❌ | فاز ۳ |

## ۴. گزارش‌ها و حضور

| قابلیت | مرجع Class42 | وضعیت | شاهد native |
|---|---|---|---|
| گزارش جلسات برگزارشده + مدت حضور با صفحه‌بندی | `view=reports` | ✅ | دبیر bucket خودش، مدیر مدرسه و مدیر کل کل bucket را با صفحه‌بندی ۲۰تایی می‌بینند؛ غیرمسئول 403 می‌گیرد — `TestReportsScopeAndPaging`؛ آرشیو `/admin/history` جدا است |
| حداقل حضور معتبر (دقیقه) | `attendance_min_minutes` | ✅ | `options.Minimum` + `makeRoll` — `TestWindowAndRoll` |
| نخستین حضور تأییدشده بدون حدس برای گزارش قدیمی | `cl_first_presence_clock` | ✅ جزئی | `first_seen` از journal موتور (`CompletedBell`) |
| ارسال خودکار گزارش به مدرسه با retry و backoff | `portal-outbox` | ✅ | `attendanceLoop` + جدول `report_retry` |
| اعلان حضور/غیبت با فیلتر roster | `notifications.php` | ✅ | `sendAttendance(..., filtered=true)` با `notice_present`/`notice_absent` |
| ارسال دستی گزارش توسط مدیر | فرم داشبورد | ✅ | `sendReport` (`/admin/send`) |
| بازبرگزاری زنگ پایان‌یافته با گزارش مستقل | `repeat_bells` | ✅ | `lesson()` با `opt.RepeatBells` |
| نمایش تاریخ شمسی و ساعت تهران در گزارش | `cl_day` | 🟡 | قالب `2006/01/02` لاتین؛ ارقام فارسی یکدست نیست |
| جزئیات گزارش (صفحهٔ detail هر جلسه) | `reports.php` | 🟡 | فقط فهرست `People` با دقیقه در `history()` |

## ۵. ضبط، ساخت و تحویل فیلم

| قابلیت | مرجع Class42 | وضعیت | شاهد native |
|---|---|---|---|
| شروع ضبط توسط دبیر/مدیر مجاز | `start-recording` | ✅ | `b.Record` + `NativeRecord` |
| انتخاب منبع ضبط (صدا/دوربین/…) | `record-source` | ❌ | — |
| صف ساخت فیلم با تأخیر تنظیمی پس از زنگ | `job.php` + `recording_delay` | ✅ | `filmLoop`/`encodeNext` + `RecordDelay` — `TestRenderMP4` |
| توقف، تلاش مجدد و باز کردن قفل ارسال | کنترل‌های recording | ✅ | `changeFilm` (`stop`/`retry`/`unlock`) — `TestFilmControl` |
| ادامهٔ ساخت پس از قطع/خطا (resume) | بازیابی وقفه | 🟡 | stateهای `failed`/`stopped` و retry هست؛ resume واقعی وسط ساخت اثبات نشده |
| لیست فیلم‌ها، پخش و وضعیت تحویل | `recordings-view.php` | 🟡 | `/admin/films` فقط برای مدیر؛ نمای دبیر/کلاس ندارد |
| ارسال تأییدشده به گروه مدرسه با ربات | `recording.php` | ✅ | `deliver` با چک‌باکس تأیید |
| تخصیص گروه پیش‌فرض هر کلاس | `recordings-view.php` (super_admin) | 🟡 | انتخاب دستی per-film از گروه‌های امضاشدهٔ snapshot؛ تخصیص per-class نیست |
| state machine کامل recording و API آن (`retry/cancel/resume/…`) | `recording-api.php` | ❌ | فاز ۴ |

## ۶. کاربران، تنظیمات، مانیتور، ظرفیت و اعلان‌ها

| قابلیت | مرجع Class42 | وضعیت | شاهد native |
|---|---|---|---|
| فهرست کاربران مدرسه با صفحه‌بندی ۵۰تایی | `?users=…&offset=` | ✅ | بلوک `Accounts` با `page` و پیوند Prev/Next در `dashboard.html` — `TestAccountsPagination` |
| مسدود/رفع مسدود از داشبورد | `toggle` | ✅ | `users()` |
| تنظیمات کامل کلاس (تأخیر فیلم، زنگ‌ها، وبکم، ظفیت، اعلان‌ها، حد حضور) | فرم «تنظیمات کلاس» | ✅ | `settings.html` + `saveOptions` — `TestSettingsAccess`، `TestNativeClass42OptionsRoundTrip` |
| پیش‌فرض کیفیت چهارگانه (نقش × نوع منبع) | `quality.php` | 🟡 | پیش‌فرض‌های موتور هست؛ UI و قرارداد `quality.php` نیست |
| مانیتور کلاس‌های فعال | داشبورد مدیر | ✅ | `/admin/pulse` + `monitor.html` |
| آمار و ظرفیت (تعداد نفرات، بهینه‌سازی) | `capacity.php` | ✅ جزئی | `SampleCapacity` + `learning.go`/`capacity.go` در `livecore` |
| همگام‌سازی دستی و خودکار هر ۳۰ دقیقه | فرم «همگام‌سازی با مدرسه» | ✅ | `settings` (POST sync) + `syncLoop` — `TestScheduledSchool`، `TestSchoolBridge` |
| نمایش آخرین دریافت و صف گزارش‌های در انتظار | شمارندهٔ `portal-outbox` | 🟡 | `Stamp` و `Stats` در `settings.html` هست؛ شمارندهٔ صف جدا ندارد |
| اعلان‌ها با سه provider (بله/تلگرام/روبیکا) | `notifications.php` `CL_PROVIDERS` | ✅ جزئی | `delivery.go` هر سه provider را دارد (`TestBotInventory`)؛ محدودیت‌ها و قالب پیام برابری کامل ندارد |

## ۷. همگام‌سازی مدرسه و معناشناسی نشست

| قابلیت | مرجع Class42 | وضعیت | شاهد native |
|---|---|---|---|
| دریافت امضاشدهٔ snapshot و اعتبارسنجی | `syncPortal` | ✅ | `bridge.fetch` + `validateSchool` — `TestSchoolBridge` |
| تحویل credential امن (بدون نوشتن روی دیسک) | systemd credential | ✅ | `school_config.go` — `TestSchoolBridgeConfigHandoff`، `TestLoadSchoolBridgePreservesCredentialHandoff` |
| مرحله‌بندی snapshot بدون دادن دسترسی اتاق | staging | ✅ | `stage`/`ensureSchoolStage` |
| جلوگیری از sync با کلاس فعال | — | ✅ | `errActive` در `refresh` |
| نام‌های مبهم/ردیف‌های تکراری fail-closed | `cl_school_user` | ✅ | `TestSchoolAccountIndexKeepsFirstMatchFailClosed`، `TestAmbiguousSchoolClassIsDenied` |
| باطل‌سازی نشست با version و بررسی blocked در هر درخواست | نسخهٔ snapshot | ✅ | `identifySchoolRequest` + `schoolSession` |
| دادهٔ تازه؛ بدون import حساب/گزارش قدیمی | — (non-negotiable) | ✅ | SQLite خالی + snapshot امضاشده (design) |
| همگام‌سازی دوطرفهٔ account/role با semantics کامل Class42 | رفتار portal قدیم | 🟡 | دریافت و index می‌شود؛ invalidation رمز/نقش در میانهٔ نشست فقط با تغییر version اثبات شده |

## شکاف‌های اولویت‌دار برای phaseهای بعد

۱. **فاز ۲ (پرتال و مدل مدرسه):** ساخت کلاس دستی، نمای مدیریت کتاب‌ها، ورود/بررسی کتاب، فایل‌ها و منابع کلاس.
۲. **فاز ۳ (کلاس زنده):** پورت قرارداد سیمی `api.php` (دست‌کم `status/open/ticket/leave/close/chat/board-*/screen-access/set-*`) و برابری `content.php`، سپس پذیرش browser و Pion/TURN/WAN.
۳. **فاز ۴ (گزارش و ضبط):** صفحهٔ detail گزارش، دامنهٔ دبیر، `record-source`، state machine کامل recording با resume، تخصیص per-class گروه‌ها، نمای فیلم غیرمدیر.
۴. **فاز ۵ (cutover):** inventory واقعی VPS، backup/rollback، browser role tests و TURN/WAN.

## شاهدهای تست موجود

`TestSchoolRoles`، `TestArgonPHP`، `TestAdminNameResolution`، `TestDashboardLocalAdminWithoutSchoolSnapshot`، `TestAmbiguousSchoolClassIsDenied`، `TestScheduledSchool`، `TestRolesAndEpoch`، `TestGuestScope`، `TestWindowAndRoll`، `TestClass42ScheduleLabels`، `TestBookSelection`، `TestNativeClass42OptionsRoundTrip`، `TestHistoricalImportAtomic`، `TestRenderMP4`، `TestBotInventory`، `TestFilmControl`، `TestSchoolBridge`، `TestSettingsAccess`، `TestSchoolSnapshotCacheUsesRevision`، `TestSchoolAccountIndexKeepsFirstMatchFailClosed`، `TestStaticAssetsSkipPrivateSessionLookup`، `TestSchoolBridgeConfigHandoff`، `TestLoadSchoolBridgePreservesCredentialHandoff`، `TestReadNetworkConfigIsPrivateAndRetainsDefaults`.

این فهرست فقط پوشش unit/integration محلی است؛ browser role test و پذیرش TURN/WAN در فاز ۵ انجام می‌شود.
