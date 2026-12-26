# ماتریس parity مرجع Class42 ← نسخهٔ native

این سند **inventory دقیق Phase 1** از [PARITY.fa.md](PARITY.fa.md) است: هر route، اکشن و نقش مرجع Class42 در برابر معادل native در `server/livecore/cmd/native`. ردیف‌های ❌ و 🟡 همان کارهای باقی‌ماندهٔ Phase 2 تا 5 هستند؛ با پورت هر مورد، ردیف را به‌روز کنید و تست مربوطه را نام ببرید. این سند اعلام completion نیست.

**مرجع‌ها:** `server/portal/public/index.php` و `dashboard.php` (پورتال) · `school-addon/upload/online-classroom/*.php` (کلاس) · لیست کامل در [PARITY.fa.md](PARITY.fa.md#مرجع-class42).

**راهنمای وضعیت:**

| نماد | معنا |
|---|---|
| ✅ | پیاده‌سازی‌شده و پوشش تست دارد |
| 🟡 | هسته پیاده‌سازی شده، قرارداد کامل یا دسترسی کامل نیست |
| ❌ | غایب است |
| ⚙️ | با معماری جایگزین شده (غیر HTTP / داخل فرایند) و با تست پوشش دارد |

**نقش‌ها در جدول‌ها:** `همه` = بدون ورود · `مهمان` · `دانش‌آموز` · `دبیر` · `مدیر کلاس` (admin با `manage_classes`) · `مدیر کل` (super_admin) · `مدیر محلی` (حساب `users/staff=2` بدون snapshot).

---

## خلاصهٔ پوشش

| بخش | ✅ | 🟡 | ❌ | ⚙️ | جمع |
|---|---|---|---|---|---|
| ۱. پورتال و authentication | 17 | 1 | 0 | 2 | 20 |
| ۲. کلاس زنده (api.php و دوستان) | 18 | 0 | 0 | 3 | 21 |
| ۳. گزارش‌ها، حضور و اعلان | 5 | 2 | 0 | 0 | 7 |
| ۴. ضبط و تحویل | 0 | 2 | 0 | 3 | 5 |
| ۵. کتاب‌ها و منابع | 7 | 0 | 1 | 0 | 8 |
| ۶. مدل مدرسه و ذخیره‌سازی | 7 | 0 | 0 | 0 | 7 |
| ۷. رسانه، کیفیت و ظرفیت | 4 | 0 | 0 | 1 | 5 |
| **جمع** | **58** | **5** | **1** | **9** | **73** |

---

## ۱. پورتال و authentication

مرجع: `server/portal/public/index.php` (مسیریاب، ورود، اکشن‌های مدیر) · `dashboard.php` (داشبورد و فرم‌ها).

| مرجع (`route` / اکشن) | نقش‌ها | معادل native | وضعیت | پوشش |
|---|---|---|---|---|
| `route=font` — فونت وازرماتن | همه | `GET /web/*` با فونت محلی Shabnam | ✅ | — |
| `route=asset` — JS/CSS با `v=portal-529` | همه | `GET /web/*` از FS جاسازی‌شده؛ `max-age=300` | ✅ | `TestStaticAssetsSkipPrivateSessionLookup` |
| `route=pdf` — PDF.js از `pdf-resources.zip` | کلاس | `GET /pdf` از `books/pdf-resources.zip` — **دارایی در بستهٔ نصب و به‌روزرسانی هم می‌آید** (`books/pdf-resources.zip` در bundle و مسیر خام) | ✅ | `TestPDFRuntimeResource`, `TestShippedPDFResources` |
| `route=events` — گیرندهٔ webhook LiveKit (HS256؛ `room_started/joined/left/aborted/finished`) | کلاس | — (جابه‌جایی معماری: موتور Pion رویدادها را خودش تولید می‌کند و رابط وب‌هوکی وجود ندارد) | ⚙️ | — |
| `route=recording` → `recording-api.php` | سیستم/دبیر | جابه‌جایی معماری: کنترل ضبط درون‌فرایندی (`POST /lesson Record:true` → `NativeRecord`)؛ لولهٔ Go با تست | ⚙️ | `TestFilmControl`, `TestRenderMP4` |
| `POST /login` با `role` — سقف ۲۰/دقیقه به‌ازای IP، `remember` ۱۴ روزه، serial proof دانش‌آموز | همه | `POST /login` — سقف ۱۵/دقیقه به‌ازای نام کاربری + semaphore هم‌زمانی + serial proof با HMAC | ✅ | `TestAuthenticationLifecycle`, `TestSchoolRoles`, `TestArgonPHP` |
| `POST logout` — نابودی session سمت سرور | همه | `POST /logout` — حذف `sessions` و `school_sessions` | ✅ | `TestAuthenticationLifecycle` |
| `GET /` — داشبورد با برنامهٔ امروز و زنگ زنده | همه | `GET /portal`؛ `GET /` برای session مدرسه‌ای ۳۰۳ به `/portal`؛ کارت‌های برنامه لینک «ورود/مشاهدهٔ کلاس» را برای هر بیننده‌ای که اجازهٔ ورود دارد نشان می‌دهند (نشست مدرسه‌ای و staff-2 محلی)؛ برند سایت = نام مدرسهٔ همگام‌شده (`school_name`، بدون `-title`)؛ دبیر فقط زنگ‌های امروز را می‌بیند (مدیر کل هفته را)؛ دانش‌آموز به‌جای برنامه یک دکمهٔ «ورود به کلاس» دارد که مستقیم به زنگِ فعالِ کلاسِ خودش می‌رود و باز کردن زنگ کلاس دیگر سمت سرور 403 می‌شود (`allows`)؛ کارت امروز برای دبیر دکمهٔ «شروع زنگ» می‌دهد؛ دکمهٔ دانش‌آموز بی‌رفرش و زنده روشن می‌شود: `GET /portal/join-events` یک استریم SSE به پنل باز نگه می‌دارد و لحظهٔ باز شدن کلاس (ثبت/بسته‌شدن درس، hook `joinWake`) از سمت اتاق push می‌شود — بدون رفرش و بدون پولینگ؛ با فعال شدن، انیمیشن حلقهٔ دور دکمه می‌خواهد کلیک شود و کلیک با ترنزیشن پردهٔ برند (دایره از مرکز دکمه باز می‌شود و کلاس همان پرده را بلند می‌کند) وارد اتاق می‌شود | ✅ | `TestRouteAuthorizationMatrix`, `TestLocalAdminOpensClass`, `TestBrandIsSchoolName`, `TestTeacherWeeklyShowsOnlyToday`, `TestClassPageCarriesStartBell`, `TestScheduledSchool`, `TestJoinEventsLiveActivation` |
| `?app=room&view=classes` + `action=create-xclass` ساخت کلاس تجمیعی | دبیر/مدیر | فرم POST روی دفتر کلاس + روت `POST /xclass`؛ جدول `xclasses` با id از `2000000000`، دروازه‌های `generalClass`/`gradeClasses` در تنظیمات، idempotent برای (نوع، پایه) و سال؛ ردیف‌های مجازی `x-<id>` ماشین زنگ را تغذیه می‌کنند | ✅ | `TestXClass`, `TestGradeNumber` |
| `?view=reports` فهرست و جزئیات با صفحه‌بندی `before` | دبیر (bucket خودش) | `GET /portal?view=reports` — دبیر زنگ‌های خودش (`history.teacher`)، مدیر کل/محلی همه، مدیر کلاس همه بدون ارسال، دانش‌آموز ۴۰۳؛ زنگ‌های بستهٔ بایگانی‌نشده همین‌جا بایگانی می‌شوند؛ فرم ارسال برای ردیف‌های `Ready` | ✅ | `TestDashboardReportsAccess`, `TestRouteAuthorizationMatrix` |
| `?view=textbooks` مدیریت کتاب‌ها | مدیر کلاس | داشبورد `view=books`: دسته‌بندی از **پایهٔ کتاب** (پایهٔ هفتم… تا دوازدهم + «سایر» برای دادهٔ قدیمی، سال جاری) با آکاردئون + شمارش؛ مدیر: افزودن/ویرایش/حذف کتاب با فرم **پایه (۱–۱۲) + شناسه (رقم ۱–۱۰، هر شناسه به یک پایه)** و **نام از ابشاری دروس برنامهٔ هفتگی** — بدون ناشر/نویسنده و بدون دستهٔ جدا — + بارگذاری PDF تا ۸MB؛ دریافت PDF برای مدیر و دبیر | ✅ | `TestScheduledSchool` (لیست), `TestBooksCatalogGroups`, `TestBooksCatalogCRUD` |
| `?view=recordings` تخصیص گروه‌ها و ضبط | مدیر کل | `GET /admin/films` + گروه‌ها از `groupBox` رمزنگاری‌شده | 🟡 | `TestFilmControl`, `TestBotInventory` |
| `?users=student\|teacher&offset=` فهرست صفحه‌بندی‌شده | مدیر | `GET /admin/users` → داشبورد `?view=students\|teachers&page=` | ✅ | `TestRouteAuthorizationMatrix` |
| `POST sync` دریافت اطلاعات جدید (فقط super_admin، حفظ نشست آغازگر) | مدیر کل | `POST /admin/settings action=sync` — bridge امضاشده، قفل هم‌زمانی، حفظ دادهٔ قبلی در خطا؛ **اتصال خودِ از فرم صفحهٔ تنظیمات** (`action=bridge`/`bridge-clear` → جدول `bridge_cfg`، بدون restart، کلید هرگز در پاسخ/لاگ) | ✅ | `TestSchoolBridge`, `TestSchoolSnapshotLifecycle`, `TestBridgeSettingsForm` |
| `POST capacity` تنظیمات: تأخیر ساخت ۱–۷۲۰، repeat/weekly/manual bells، webcam، ظرفیت ۴–۲۲۰، اعلان‌های حضور/غیاب، حداقل حضور | مدیر کل | `POST /admin/options` — همان فیلدها به‌علاوه `strict`، `friday*`، `auto`؛ ردِ strict حالا دلیل واقعی را می‌گوید (ساعت ثبت‌نشده/روز دیگر/خارج از بازه + راه‌حل) به‌جای پیام کلی | ✅ | `TestSettingsAccess`, `TestNativeClass42OptionsRoundTrip`, `TestWindowReason`, `TestStrictStartShowsReason` |
| `POST toggle` مسدود/رفع مسدود `student\|teacher-ID` | مدیر | `POST /admin/users/toggle` — الگوی سخت‌گیرانهٔ identity + `ON CONFLICT DO NOTHING` | ✅ | `TestRouteAuthorizationMatrix`, `TestFreshInstallation` |
| ورود مهمان `?guest=&class=` | مهمان | `GET/POST /guest` و `/guest/room` — کد یک‌بارمصرف، دامنهٔ همان کلاس/زنگ | ✅ | `TestGuestScope` |
| اعمال `blocked` روی همهٔ درخواست‌های غیرعمومی پیش از mux | دانش‌آموز/دبیر | wrapper `routes()` روی جدول `blocked` | ✅ | `TestRouteAuthorizationMatrix`, `TestSchoolRoles` |
| `Cache-Control: private` برای همهٔ پاسخ‌های شخصی/API | — | `no-store` پیش‌فرض؛ `public` فقط برای `/web/` و `/pdf` | ✅ | — |
| ورودهای شکست‌خورده با پیام inline و بدون بازتاب رمز | همه | صفحهٔ ورود با `role="alert"`، بدون نشت ورودی | ✅ | `TestAuthenticationLifecycle` |

## ۲. کلاس زنده

مرجع: `api.php` (اکشن‌های JSON با `app=room&route=api`) · `content.php` · `index.php` (ورود به اتاق) · `activity.php` (عمليات تخته) · `room-view.php` (UI).

| اکشن مرجع | نقش‌ها | معادل native | وضعیت | پوشش |
|---|---|---|---|---|
| `status` وضعیت یکپارچهٔ اتاق | همه | hello سمت WS + `pion-ticket` (`waiting:true` در صف؛ `keep:true` + snapshot فقط‌خواندنی تخته در پنجرهٔ ۲۰ دقیقهٔ پس از پایان (مگر `repeatBells` که در آن حالت `waiting:true` می‌دهد تا دکمهٔ «شروع زنگ» برگردد و زنگ دوباره برگزار شود)، ریپلای journal تا `Ended`) + زنگ زنده در `GET /portal` + `keepSweep` (پاک‌سازی فایل‌ها/scratch بعد از پنجره)؛ پالس HTTP ندارد چون presence بومی WS است؛ فاز `waiting-teacher` (ثبت outage هنگام نبودِ هر staff + بازگشت خودکار به live با دبیر) + تخلیهٔ خودکار ۱۵ دقیقه‌ای `CL_TEACHER_ABANDON` (بستن زنگ از شمارندهٔ اتاق؛ پنجرهٔ keep ۲۰ دقیقه‌ای دست‌نخورده) | ✅ | `TestRolesAndEpoch`, `TestWindowAndRoll`, `TestFinishedBoard`, `TestFinishedBoardKeep`, `TestKeepSweepPurges`, `TestTeacherOutageEviction`, `TestTeacherOutageRestores` |
| `open` باز کردن زنگ (محدودیت تکرار با `repeat_bells`) | دبیر/مدیر | `POST /lesson` با `pion-open` + محدودیت `RepeatBells` | ✅ | `TestSchoolRoles` |
| `ticket` بلیط ورود به رسانه | همه | `POST /lesson` و `POST /` با `pion-ticket`؛ `POST /ticket`؛ ورود هرگز با پنجرهٔ زنگ/strict بلاک نمی‌شود (چکِ strict فقط روی `pion-open`/شروع است و دلیل را JSON می‌دهد) | ✅ | `TestRouteAuthorizationMatrix`, `TestRolesAndEpoch`, `TestStrictStartShowsReason` |
| `close` بستن زنگ | دبیر/مدیر | `pion-close` → `EndNative` + بستن زنگ؛ دکمهٔ «توقف کلاس» مدیر (`POST /admin/close`) هر زنگِ بازی را می‌بندد — حتی زنگ‌های مهلت‌گذشتهٔ گیرکرده که pulse (`stuck`) آن‌ها را فهرست می‌کند | ✅ | `TestRolesAndEpoch`, `TestCloseStuckLesson` |
| `leave` خروج اعلام‌شده | همه | `Op:leave` صریح (اعلام‌شده) + قطع WS ضمنی — هر دو فقط عضوِ خروجی را حذف می‌کنند؛ زنگ و تخته زنده می‌ماند، خروج ممنوعیت نیست (بازپیوستن آزاد) و خروج همهٔ دبیران کلاس را فوراً تمام نمی‌کند — دبیرِ غایب فاز `waiting-teacher` می‌گیرد و پس از ۱۵ دقیقه (یا با `pion-close`) کلاس پایان می‌یابد؛ دکمهٔ خروج UI پیش از قطع، `Op:leave` را می‌فرستد | ✅ | `TestLeaveContract` + `TestRolesAndEpoch` |
| `board-sync` همگام‌سازی صفحه | ارائه‌دهنده | WS `Op:view` | ✅ | `TestBoardWire` |
| `board-ink` نوشتن/واگرد | ارائه‌دهنده/دانش‌آموز با مجوز | WS `Op:draw` و `Op:undo` | ✅ | `TestBoardWire` |
| `board-preview` پیش‌نمایش و لیزر | ارائه‌دهنده | WS `Op:preview` | ✅ | `TestBoardWire` |
| `board-page` تغییر صفحه/فایل | ارائه‌دهنده | WS `Op:page` | ✅ | `TestBoardWire` |
| `board-clear` پاک‌کردن صفحه | ارائه‌دهنده | WS `Op:clear` | ✅ | `TestBoardWire` |
| `chat` پیام متنی | حاضران | WS `Op:post` | ✅ | `TestBoardWire` |
| `screen-access` دسترسی اشتراک صفحه | دبیر/مدیر | جابه‌جایی معماری: «چه کسی مجاز به اشتراک است» با بیت `Screen` در `Op:grant` (به‌ازای هر نفر) و بازپس‌گیری فوری، کنترل می‌شود — برخلاف lease تک‌ارائه‌دهندهٔ Class42، اتاق native چند لایهٔ اشتراک هم‌زمان دارد (`screenLayers`) و میزبانِ فعال بازبینی می‌شود | ⚙️ | `TestAccessGrantParity` (بیت Screen در ماسک)، `TestPilotLimitsAndMediaRevocation` |
| `set-access` اجازهٔ میکروفون/دوربین/قلم | دبیر/مدیر | WS `Op:grant` (ماسک چهاربیتی به‌ازای هر نفر با تطابق SID) + `Op:group-grant` (mic/camera/write)؛ **مهمان هرگز قلم نمی‌گیرد**؛ فعال‌سازی قلم فقط با «ارائه‌دهندهٔ فعلی تخته» (باز کردنِ زنگ، وگرنه اولین دبیر وصل) و بازپس‌گیری با هر دبیر؛ گیت دوربین در لایهٔ admission (`CameraAllowed`) | ✅ | `TestAccessGrantParity` |
| `set-quality` کیفیت هر منبع | دبیر/مدیر | WS `Op:set-quality` — دقیقاً چهار فیلد `CL_QUALITY_FIELDS` با مقادیر default/low/medium/high (نیمه‌کاره یا ناشناخته رد می‌شود)، فقط دبیر؛ رویداد `QualityLevels` + Snapshot (شامل پروفایل‌های resolveشده) به همه؛ سرور `cl_video_profile` را با cfg مدیر حساب می‌کند و client روی قیدهای capture و سقف فرستنده می‌گذارد؛ بدون انتخاب، قیدهای کلاسیک پابرجاست | ✅ | `TestSetQualityParity` |
| `set-wake` قفل بیداری دستگاه | دبیر | WS `Op:wake` با حالت‌های `live/idle/system` → وضعیت اتاق در `Snapshot.Wake` + پخش `{"Wake":...}` برای همه؛ کلاینت `attention` در `pion-room.js` (پورت `room-attention.js` با idle پنج‌دقیقه‌ای) | ✅ | `TestWakeMode` |
| `start-recording` شروع ضبط | دبیر/مدیر | `POST /lesson` با `Record:true` → `NativeRecord` | ✅ | `TestFilmControl` |
| `record-source` انتخاب منبع ضبط | دبیر | WS `Op:record-view` → انحصار هر منبع (Camera/Screen/ArchiveBoard) در ترکیب فیلم؛ قانون «همیشه حداقل یک منبع تصویر فعال» — حتی پیش از شروع ضبط هم نمی‌شود همه را خاموش کرد و فیلمی که با همهٔ منابع خاموش شروع شود، منابع را برمی‌گرداند؛ UI «تغییر نمای ضبط» در اتاق | ✅ | `TestTimelineAccess`، `TestRecordingKeepsOnePicture` |
| `guest-access` فعال‌سازی دعوت مهمان | دبیر/مدیر | `pion-invite` با `enabled`: پیوند درس‌محورِ قابل استفادهٔ چندباره تا پایان زنگ (`guest_links`/`guest_sessions`)، لغو آنی، مهمانِ واردشده تا بستن زنگ می‌ماند؛ دکمهٔ اتاق «دعوت/لغو دعوت مهمان» | ✅ | `TestGuestScope` |
| `upload` فایل به اتاق | حاضران | `POST /upload` (multipart) — فقط با صندلی در اتاق (`Admitted`)، بودجهٔ Class42 (۱۶/۴۸ مگابایت، ۱۲ فایل)، PDF/PNG/JPEG/WebP؛ ذخیرهٔ خصوصی در `lessons/<epoch>/` + سرو range از همان مسیر کتاب‌ها (`doc-`)؛ UI در پنل «فایل‌های کلاس» | ✅ | `TestBoardUpload` |
| `book-import` ورود کتاب به اتاق | دبیر/مدیر | جابه‌جایی معماری: کتاب‌ها از قبل محلی‌اند (shelf `books/index.json` + سرو range) و `pion-select` همان «ورود کتاب به اتاق» را بی‌درنگ انجام می‌دهد؛ دریافت از chap.sch.ir به‌جای لولهٔ fetch/queue با دکمهٔ «دریافت PDF از chap.sch.ir» مدیر انجام می‌شود (URL رسمی → دانلود پین‌شده → قفسه) | ⚙️ | `TestBookSelection`, `TestOfficialBookImport` |
| `content.php` عکس/سند/PDF با مجوز کلاس | کلاس | **سند**: گیت صندلی (`DocGate` ≙ `cl_check_live`) + قاعدهٔ «غیردبیر فقط سندِ روی تخته» (`$state['doc']`) + نسخه‌های کتابخانه‌ای (`docs.resource`) فقط برای ارائه‌دهندهٔ تخته (`cl_controls_board`) — همه در `pion-document`/`pion-docinfo`؛ مدیریت کتابخانه مثل `class-files.php` بدون صندلی می‌ماند؛ **PDF**: قفسهٔ محلی + `selected` (book-import)؛ **عکس**: جابه‌جایی معماری — دادهٔ عکس پروفایل در مدرسهٔ native نیست، هویت زنده با کاشی وب‌کم است؛ **هر ردِ گیت حالا پاسخ JSON با `message` می‌دهد** (نه بدنهٔ خالی) | ⚙️ | `TestDocGate`، `TestBoardUpload` (۴۰۳ بدون صندلی)، `TestBookSelection`، `TestPionBooksLiveRoom` (۴۰۳ JSON بدون صندلی) |
| `index.php` ورود به کلاس با `class=` و بررسی دسترسی | کلاس | `GET /lesson?slot=` با `u.allows` (کلاس/سال/دبیر)؛ staff-2 محلی (بدون نشست مدرسه) هر کلاسی را باز می‌کند | ✅ | `TestRouteAuthorizationMatrix`, `TestAmbiguousSchoolClassIsDenied`, `TestLocalAdminOpensClass` |
| `create-xclass` ساخت کلاس تجمیعی | دبیر/مدیر | ادغام کامل با ماشین زنگ: ادمیشن grade/general (آینهٔ `cl_access_class`)، فهرست زنگ‌ها در پورتال — **دانش‌آموز کلاس خودش را همیشه می‌بیند و کلاس پایه/کلی ساخته‌شده توسط دبیر را فقط هنگام «در حال برگزاری»** — ، roll با کلاس و فراخوانی پایه‌ای (`cl_class_students`) و گزارش داخلی بدون bridge (رفتار `cl_reports`) | ✅ | `TestXClass`, `TestXClassRoll`, `TestXClassReportStaysPortalSide` |

## ۳. گزارش‌ها، حضور و اعلان

مرجع: `reports.php` · `notifications.php` · محاسبات حضور در `lesson.php`.

| مرجع | نقش‌ها | معادل native | وضعیت | پوشش |
|---|---|---|---|---|
| فهرست گزارش‌های دبیر با bucket `reports:teacher-ID` و صفحه‌بندی | دبیر | `GET /portal?view=reports` با فیلتر `history.teacher`؛ صفحهٔ تکراری `/admin/history` حذف شد (یک آرشیو = گزارش حضور)؛ هر جلسه آکاردئون با شمارش نفرات + صفحه‌بندی ۲۰تایی؛ کاربران با دسته‌بندی کلاسی | ✅ | `TestDashboardReportsAccess`, `TestHistoricalImportAtomic`, `TestReportsAccordion`, `TestAccountsGrouped`, `TestHistoryRouteRemoved` |
| جزئیات گزارش (`view=reports&lesson=`) با حاضران و حداقل حضور | دبیر/مدیر | جزئیات People روی همان `?view=reports` به‌صورت درون‌خطی | ✅ | `TestDashboardReportsAccess`, `TestWindowAndRoll` |
| محاسبهٔ حضور: حداقل دقیقه، اولین حضور، متن غیبت/کم‌حضور | سیستم | `makeRoll`، `attendanceLoop`، `sendAttendance`، `preferences.minimum` | ✅ | `TestWindowAndRoll`, `TestNativeClass42OptionsRoundTrip` |
| اعلان پایان کلاس به گروه مدرسه (outbox، بله/تلگرام/روبیکا، فعال‌سازی ربات) | سیستم | جدول `roll` + `groups()` از `groupBox` رمزنگاری‌شده + گزینه‌های `notice*` | 🟡 | `TestBotInventory` (ارسال واقعی Phase 4) |
| زنگ تکراری `repeat_bells` با گزارش مستقل | مدیر کل | گزینهٔ `RepeatBells` + شمارش زنگ‌های همان روز | ✅ | `TestNativeClass42OptionsRoundTrip`, `TestSchoolRoles` |
| درهای جمعه و آزمایش جمعه | دبیر/دانش‌آموز | `FridayClasses`/`FridayStudents` + بررسی روز در `lesson` | ✅ | `TestNativeClass42OptionsRoundTrip` |
| صف تأخیر ارسال اعلان‌ها (`portal-outbox`, TTL) | سیستم | ارسال فقط پس از پایان زنگ + صف retry با backoff نمایی (`report_retry`: attempts/next_at، سقف ۳۰ دقیقه)؛ ارسال اولیهٔ زمان‌بندی‌شده و TTL ندارد | 🟡 | `TestWindowAndRoll` |

## ۴. ضبط و تحویل

مرجع: `recording.php` (پایپ‌لاین renderer) · `recording-api.php` · `recordings-view.php` · `job.php` (cron).

| مرجع | نقش‌ها | معادل native | وضعیت | پوشش |
|---|---|---|---|---|
| پایپ‌لاین renderer: `claim/parts/plan/rendered/result/fault/maintenance/cleaned` | سرویس | معماری جایگزین: ffmpeg درون‌فرایندی `filmLoop`/`encodeNext`؛ چیدمان و متن‌های فیلم از فرمت قبلی (`frame.js`) پیروی می‌کند: تخته/صفحه تنها بزرگ، صفحه+تخته نیم‌به‌نیم (صفحه چپ)، وبکم دبیر (پوشش ≈درس) کنار تخته یا بزرگ تنها، بقیه وبکم‌ها در گالری پایین با lane ثابت. تایم‌لاین به بخش‌های بین لبهٔ هر تراک بریده می‌شود و هر بخش جداگانه چیدمان می‌گیرد: پنلی که ویدیو ندارد حذف و بقیه جای آن بزرگ‌تر می‌نشینند («در صورت نبود ویدیو خودش ظاهر نباشد») و همیشه دست‌کم یک منبع تصویر در ضبط هست. نوار ثابت بالا (rule، نشان، «نام مدرسه · کلاس مجازی · درس» و «طراحی و توسعه : سید مهدی بیات») روی همهٔ فریم‌ها در همهٔ حالت‌ها با `drawtext` و فونت فارسی تعبیه‌شده ترکیب می‌شود؛ برای سبک ماندن ریفلو، کروم هر بخش فقط در بازهٔ خودش رندر می‌شود (color با طول بخش + shift) و هر پنجره پیش از `scale` به بازه‌اش `trim` می‌شود؛ ب‌های هم‌شکل (لبهٔ فقط صوتی) ادغام می‌شوند، `scale` با `flags=bilinear` و رمزگذار با `preset=superfast` روی یک `format=yuv420p` واحد اجرا می‌شود. رندر با تمام هسته‌های پردازنده و بدون `nice`/تک‌رشته‌ای اجرا می‌شود (زمان‌بندی‌اش پس از کلاس و با recordDelay است) | ⚙️ | `TestRenderMP4`، `TestRenderReflow` (با FFmpeg)، `TestFilmLayout`، `TestFilmSplits` |
| `job.php` حالت‌های `cli/after-response/friday-cleanup` (بستن زنگ منقضی، book tick، batch تحویل) | cron | حلقه‌های `attendanceLoop`/`filmLoop`/`syncLoop`؛ حالت `friday-cleanup` غایب | ⚙️ | `TestFilmControl` |
| وضعیت‌های فیلم و کنترل: `retry/stop/unlock` و `send`+`confirm` | مدیر | `POST /admin/films` با `action=retry\|stop\|unlock\|send` و `changeFilm` شرطی؛ فقط پس از ارسال موفق تأییدشده فیلم و فایل‌های جلسه از دیسک پاک می‌شوند (`purgeDelivered` — رسید و گزارش می‌ماند)؛ فیلم‌های بزرگ‌تر از سقف ربات‌ها (۴۵ MB از سقف ۵۰ MB) هنگام ارسال به بخش‌های زیر ۵۰ مگابایتیِ کلید-تراز تقسیم می‌شوند (`splitFilm` با stream copy بدون ری‌انکود، هر بخش دوباره اندازه‌گیری می‌شود) و با شمارهٔ «بخش N از M» می‌روند؛ تأیید ارسال فقط پس از رسیدن همهٔ بخش‌هاست | ✅ | `TestFilmControl`, `TestDeliveredPurge`, `TestSplitFilm` |
| `recordings-view.php` تخصیص گروه/ربات/provider و `botToken` | مدیر کل | گروه‌ها از `groupBox` snapshot؛ ثبت گروه از UI غایب | 🟡 | `TestBotInventory` |
| `recording-api.php` قرارداد HTTP پایپ‌لاین | سرویس | جابه‌جایی معماری: کانال داخلی Go (`g.recording`/`NativeRecord` + `filmLoop`)؛ بدون HTTP | ⚙️ | `TestFilmControl`, `TestRenderMP4` |
| صف ساخت دستی و ارسال با تأخیر (recording_delay_minutes) | مدیر/سیستم | گزینهٔ `RecordDelay` در `preferences` + `encodeNext` | 🟡 | `TestNativeClass42OptionsRoundTrip` |

## ۵. کتاب‌ها و منابع

مرجع: `textbooks.php` · `textbooks-view.php` · `book-import.php` · `class-files.php`.

| مرجع | نقش‌ها | معادل native | وضعیت | پوشش |
|---|---|---|---|---|
| فهرست/ویرایش فهرست‌های کتاب (`textbooks.php`) | مدیر کلاس | CRUD کامل روی `books/index.json` از `view=books`: کتاب (**نام از ابشاری برنامهٔ هفتگی، شناسه، پایهٔ ۱–۱۲ — هر شناسه به یک پایه** (`cl_book_key`)، صفحات + فایل؛ بدون ناشر/نویسنده و بدون CRUD دسته — گروه‌بندی خودِ پایه است) از `POST /admin/books`؛ **مکانیزم رسمی**: لینک مستقیم PDF و صفحهٔ `chap.sch.ir/books/<node>` + اثرانگشت sha256 با اعتبارسنجی `cl_book_url` (هاست دقیق، بدون پورت/پرسوجو، بدون `..`، هم‌خوانی سال در لینک) + دکمهٔ «دریافت PDF از chap.sch.ir» (`fetch-pdf`): دانلود پین‌شده به IP عمومی، بدون redirect، ۲۸ ثانیه، ۶۴MB، بررسی ساختار PDF و اثرانگشت؛ سرو داخلی `GET /books/pdf` (دبیر/مدیر)؛ حالت خالی هم فرم افزودن را نشان می‌دهد | ✅ | `TestScheduledSchool`, `TestBooksCatalogGroups`, `TestBooksCatalogCRUD`, `TestOfficialBookImport` |
| مشاهدهٔ کتاب (`textbooks-view&book=`) | کلاس | `pion-document`/`pion-select` + WS `Op:page` | ✅ | `TestBookSelection` |
| انتخاب/بازکردن/بستن فایل در کلاس | حاضران | `pion-books` (** فقط کتاب‌های پایهٔ کلاس — آینهٔ `cl_book_for_slot`، بدون پایه = قفسهٔ خالی**)، `pion-select`، `pion-document` در `book()`؛ صفحه‌بندی کتاب: کش شش‌صفحه‌ای raster + پیش‌رندر صفحهٔ همسایه در بیکاری (با همان گاردهای اقتصاد رسانه) | ✅ | `TestBookSelection`, `TestTextbooksForSlot`, `TestPionBooksLiveRoom` |
| سرویس PDF.js و منابع (`route=pdf`) | همه | `GET /pdf` از `books/pdf-resources.zip` | ✅ | `TestPDFRuntimeResource`, `TestShippedPDFResources` |
| `book-hold/book-retry/book-reject` (ورود نسخهٔ اسکن‌شده) | مدیر | — | ❌ | — |
| `class-files`: `resources/resource-save/resource-remove` فایل‌های کلاس | دبیر/مدیر | جدول `classdocs` + `resources/<classKey>/`؛ `pion-resources`/`pion-resource-save` (فقط آپلودهای همان زنگ، ایدمپوتنت، سقف ۱۲)، `pion-resource-use` (کپی به زنگ جاری با dedupe)، `pion-resource-remove` (مالک یا admin)؛ UI پنل «فایل‌های کلاس» سیم‌کشی‌شده | ✅ | `TestClassResources` |
| `upload` سند جدید به اتاق | حاضران | `POST /upload` + `pion-docinfo`/`pion-docs` و نمایش همگانی با `Op:page` | ✅ | `TestBoardUpload` |
| صفحهٔ مدیریت کتاب در اتاق (`room-view` لینک books) | bookAdmin | انتخاب‌گر درون‌اتاق `chooseTextbook` («کتاب این زنگ» + گروه‌های پایهٔ همان قفسهٔ پایه‌ای کلاس) — **خودکار در ورود دبیر هنگام زنگ زنده** (`offerBook`)؛ مدیریت فهرست‌ها (CRUD + PDF) از `view=books` در پورتال | ✅ | `TestBookSelection`, `TestBooksCatalogCRUD`, `TestTextbooksForSlot` |

## ۶. مدل مدرسه و ذخیره‌سازی

مرجع: `school.php` · `store.php` · `calendar.php` · `server/portal/public/index.php`.

| مرجع | نقش‌ها | معادل native | وضعیت | پوشش |
|---|---|---|---|---|
| دریافت snapshot با HMAC، nonce و دفاع replay | سیستم | `bridge.exchange`/`sign` با `X-Baci` | ✅ | `TestSchoolBridge` |
| `bootstrap` سخت‌گیرانه در برابر `sync` آزاد | مدیر | `validateSchool` فقط در bootstrap؛ `stage`/`inspect` همیشه | ✅ | `TestSchoolSnapshotLifecycle`, `TestSchoolRoles` |
| انتخاب سال تحصیل فعال بدون ابهام | سیستم | `parseSchool` (is_default + status + `current_academic_year`) | ✅ | `TestClass42ScheduleLabels` |
| نسخهٔ snapshot و رفتار نشست‌ها با تغییر مدرسه | سیستم | نشست‌ها با sync زنده می‌مانند (sync در Class42 هم نشستی را باطل نمی‌کند)؛ `personFromRow` علیه دادهٔ جدید: حسابِ حذف/مسدودشده همان لحظه قطع؛ نسخهٔ payload فقط برای کش | ✅ | `TestSchoolSnapshotLifecycle` (بقا پس از sync + قطع با مسدودسازی)، `TestScheduledSchool` |
| `store.php` KV چندbucket با تراکنش | سیستم | جدول‌های SQLite (`blocked`, `attempts`, `roll`, …) | ✅ | `TestFreshInstallation` |
| `calendar.php` برنامهٔ هفتگی و پنجرهٔ زنگ | سیستم | `schedule.go` (`window`, `bellForPeriod`, `schoolPeriodKey`) | ✅ | `TestWindowAndRoll` |
| نرمال‌سازی برچسب کلاس/سال (اعربی، جداکننده‌ها، اعداد فارسی) | سیستم | `normalizeYear`, `schoolClassKey`, `digits` | ✅ | `TestClass42ScheduleLabels`, `TestAmbiguousSchoolClassIsDenied` |

## ۷. رسانه، کیفیت و ظرفیت

مرجع: `media.php` · `quality.php` · `capacity.php` · `events.php`.

| مرجع | نقش‌ها | معادل native | وضعیت | پوشش |
|---|---|---|---|---|
| `media.php` اتاق/سیگنال/لاگ رسانه (LiveKit RPC) | سیستم | معماری جایگزین: دروازهٔ Pion بومی (`AdmitNative`/`EndNative`/`NativeRecord`) | ✅ | `TestPionRelay`, `TestSocketFlow` |
| `capacity.php` مانیتور جاسازی‌شده | مدیر | `GET /admin/pulse` — ظرفیت، فیلم‌ها، اعلان‌ها، اتاق‌های زنده | ✅ | `TestRouteAuthorizationMatrix`, `TestFreshInstallation` |
| `quality.php` پیش‌فرض‌های وضوح/فریم هر منبع | مدیر کل | `features.quality` با کلیدهای مرجع (`default_*_*` و `camera/screen_*_size` و `*_fps`) از `POST /admin/options` با اعتبارسنجی `ValidateQualityConfig`؛ UI در صفحهٔ تنظیمات (۴ انتخاب سطح + اندازه/فریم هر سطح)؛ `set-quality` در `resolveQuality` اعمالشان می‌کند («پیش‌فرض افزونه» → `default_*_*` → `low`) | ✅ | `TestSetQualityParity` (پروفایل‌ها و default)، `TestNativeClass42OptionsRoundTrip` (ذخیره و رد fps نامعتبر) |
| `events.php` گیرندهٔ webhook LiveKit | کلاس | جابه‌جایی معماری: رویدادها از موتور Pion می‌آیند؛ گیرندهٔ وب‌هوکی در بومی وجود ندارد | ⚙️ | — |
| برآورد ظرفیت/تشخیص از دست رفتن مسیر | سیستم | `capacity.go`/`gateway` (بیرون از پورتال) | ✅ | `TestLoadCounters`, `TestHealthyProfile` |

---

## نقش‌ها: مرجع در برابر native

| Class42 | native | تفاوت قابل توجه |
|---|---|---|
| `super_admin` | نشست مدرسه‌ای با `role=admin` و `super()`؛ یا کاربر محلی `staff=2` | — |
| `admin` با `manage_classes` | `adminLogin` می‌پذیرد (`canManageClasses`) | — |
| `admin` بدون `manage_classes` | ورود رد می‌شود (`class-permission-missing`) | — **بدون تفاوت:** `cl_school_account` در Class42 هم (school.php:155-159) فقط `super_admin` یا دارندهٔ `all`/`manage_classes` را وارد می‌کند؛ ردیف این ستون قبلاً به‌اشتباه تفاوت اعلام کرده بود |
| دبیر (`teacher`/office) | نشست مدرسه‌ای `teacher`؛ در کلاس `Staff=true` | — |
| دانش‌آموز | نشست مدرسه‌ای `student` + ورود با serial proof | — |
| مهمان کلاس | کد یک‌بارمصرف `/guest` محدود به کلاس و زنگ | — |
| حساب مسدود | جدول `blocked` + بررسی در wrapper پیش از mux | — |
| بدون ورود | صفحهٔ ورود یا ۳۰۳ به `/portal` | — |
| مدیر نصب تازه (`users.staff=2`) | همیشه پس از اولین snapshot هم پابرجاست | ✅ مسیر native برای cutover بدون دادهٔ قدیمی |
| سطح دسترسی داخلی `staff=0/1` (کاربر محلی) | قالب دانش‌آموز/دبیر در `GET /`، بدون دسترسی مدرسه | — |

سطح‌های `access` در `room()`: `0` دانش‌آموز · `1` دبیر · `۲` مدیر (محلی یا super مدرسه). نشست مدرسه‌ای غیر super هیچ مسیر `/admin/*` را نمی‌گیرد.

## تست‌های قرارداد Phase 1

همه در `server/livecore/cmd/native` و با فرمان `go test ./...` در `server/livecore`:

| تست | قرارداد |
|---|---|
| `TestRouteAuthorizationMatrix` | ماتریس ۱۰ نقش × ۱۰ مسیر (کد پاسخ هر ترکیب) |
| `TestAuthenticationLifecycle` | ورودهای ناموفق/غیرفعال، serial proof، انقضای نشست، logout سمت سرور |
| `TestFreshInstallation` | دیتابیس خالی: صفحهٔ ورود بدون نقش مدرسه، ورود مدرسه ۵۰۳، مدیر محلی، sync بدون bridge |
| `TestSchoolSnapshotLifecycle` | revision فقط با تغییر payload، ردِ snapshot نامعتبر، بقای نشست پس از sync و قطع آن با مسدودسازی حساب |
| `TestSchoolRoles`, `TestRolesAndEpoch`, `TestSettingsAccess`, `TestSchoolBridge`, `TestAdminNameResolution`, `TestGuestScope` | پوشش‌های پیشین authentication/authorization |
| `TestBoardWire`, `TestDiagnosticQuality`, `TestPilotLimitsAndMediaRevocation` (بستهٔ `baci/livecore`) | قرارداد WS تخته/کیفیت/مجوزها |
| `TestWindowAndRoll`, `TestClass42ScheduleLabels`, `TestBookSelection`, `TestNativeClass42OptionsRoundTrip`, `TestFilmControl`, `TestBotInventory` | حضور، برنامه، کتاب، تنظیمات، فیلم و گروه‌ها |

## فیکسچرهای SQLite

- `testdata/school-snapshot.json` — snapshot مرجع با همهٔ نقش‌ها: مدیر کل، مدیر کلاس، مدیر غیرفعال، دبیر فعال/غیرفعال، سه دانش‌آموز (ورود serial، کلاس دیگر، مسدودشدنی)، دو کلاس و یک زنگ برنامه‌ریزی‌شده (`28`). نشانه‌های `HASH` و `PROOF` هنگام اجرا با bcrypt سازگار PHP و proof امضاشده جایگزین می‌شوند.
- `fixture_test.go` — سازندهٔ `newFixture(t, staged)`: دیتابیس درون‌حافظه‌ای با `schema` واقعی، اعتبارسنجی و stage از همان مسیر bridge، دروازهٔ Pion محلی، `schoolLogin`/`localSession`/`identities` برای ساخت نشست هر نقش.
- `staged=false` قرارداد «دادهٔ تازه» را می‌سازد: نصبی که هنوز snapshot امضاشده نگرفته است.

## به‌روزرسانی این سند

1. هر ردیف ❌/🟡 که port شد، وضعیت را عوض کن و نام تست را در ستون آخر بنویس؛ اگر تستی ندارد، اول بنویس `بدون تست` و تست را در همان تغییر اضافه کن.
2. اکشن تازهٔ مرجع را در همان بخش وارد کن؛ اکشن حذف‌شده را با تاریخ نگه ندار، حذفش کن.
3. تعدادهای جدول «خلاصهٔ پوشش» را به‌روز کن.
4. این سند جای [PARITY.fa.md](PARITY.fa.md) نیست؛ phaseها و تعریف «کامل» همان‌جا ملاک است.
