# Native full-parity migration — Class42 reference

این سند نقشهٔ migration به معماری منسجم Go/Pion/SQLite است؛ اعلام completion نیست. مرجع، Class42 legacy موجود در همین repository همراه با `school-addon/upload/online-classroom` است. مسیر `--update` فقط برای به‌روزرسانی binaryِ نصب native موجود است و old Class42 data را import نمی‌کند؛ جزئیات آن در `README.fa.md` آمده است. inventory دقیق هر route/API/role و وضعیت پوشش آن در [ماتریس Phase 1](PARITY-MATRIX.fa.md) ثبت می‌شود.

## غیرقابل مذاکره

- sidecar یا coexistence با stack قدیمی در معماری هدف وجود ندارد.
- بعد از cutover، PHP، MariaDB، LiveKit، Recorder و Caddy/HTTPS قدیم به‌عنوان سرویس Baci فعال نمی‌مانند.
- fresh SQLite است؛ old accounts/reports به‌صورت خودکار import یا reconcile نمی‌شوند. accounts فعلی مدرسه فقط از signed school snapshot دریافت می‌شوند.
- backup و rollback باید قبل از هر cutover واقعی و پس از inventory و health checks تأیید شوند.
- UI و امکانات Class42 باید با آزمون role/API/browser معادل باشند، نه فقط ظاهر مشابه.

## مرجع Class42

- portal و authentication: `server/portal/public/index.php`, `server/portal/dashboard.php`, `server/portal/bootstrap.php`
- classroom UI و API: `school-addon/upload/online-classroom/{index,room-view,api,content,lesson}.php`
- reports و attendance: `school-addon/upload/online-classroom/reports.php`, `notifications.php`
- recordings و delivery: `recording.php`, `recording-api.php`, `recordings-view.php`, `job.php`
- books و resources: `textbooks.php`, `textbooks-view.php`, `book-import.php`, `class-files.php`
- settings/users/school model: `server/portal/public/index.php`, `school-addon/upload/online-classroom/school.php`, `store.php`
- media/board/assets: `media.php`, `quality.php`, `capacity.php`, `events.php`, `assets/`

## وضعیت فعلی native (پیش از phaseهای parity)

native موجود authentication محلی/school، school snapshot، dashboard ساده، Pion room، attendance/reports ابتدایی، films/delivery ابتدایی، books/PDF و monitor دارد. این‌ها پوشش complete Class42 نیستند. موارد زیر هنوز باید port یا معادل‌سازی و تست شوند:

1. legacy route و query compatibility و assets دقیق Class42.
2. class creation/access، calendar، class files، textbooks/resources و book actions.
3. board/chat/uploads/screen access و تمام actions API کلاس زنده.
4. reports detail، pagination، repeat lessons و delivery states کامل.
5. recording controls، interruption recovery، retry/cancel/resume و recording API.
6. users/blocking، settings کامل، monitoring/capacity/quality و notification providers.
7. school sync با semantics کامل Class42 — نشست‌ها پس از sync پابرجا می‌مانند (sync در Class42 هم نشستی را باطل نمی‌کند) و حساب‌هایی که دادهٔ جدید حذف یا مسدود کرده بلافاصله قطع می‌شوند.

## Phaseها و تعریف اتمام

### Phase 1 — inventory و contract

- parity matrix برای هر route/API/role و fixtureهای SQLite.
- tests برای authentication، authorization، school snapshot و داده‌های fresh.
- هیچ deployment یا retirement انجام نمی‌شود.

### Phase 2 — portal و school model

- ✅ گزارش دبیر: `GET /portal?view=reports` با بایگانی `history.teacher` و فرم ارسال ادمین (بسته شد؛ جزئیات در [PARITY-MATRIX](PARITY-MATRIX.fa.md)).
- ✅ `set-wake`: WS `Op:wake` + کلاینت `attention` (بسته شد).
- port dashboard، classes، users، subjects، books و settings به Go templates/SQLite.
- ✅ `upload` تخته: `POST /upload` با بودجه و دروازهٔ صندلی اتاق (بسته شد).
- ✅ `class-files` (ذخیره/استفاده/حذف منابع کلاس): `classdocs` + پنل فایل‌های کلاس (بسته شد).
- باقی‌مانده‌های ❌ پورتالی: ندارد (`book-import` → ⚙️، `create-xclass` → ✅).
- school sync signed، بدونِ ابطالِ نشست‌ها (طبق Class42؛ حساب‌های تغییریافته در دادهٔ جدید همان لحظه قطع می‌شوند).
- tests role matrix و pagination.

### Phase 3 — live classroom و Pion API

- port room UI/assets و API actions با preserving Class42 wire contract.
- board، chat، uploads، screen، quality، guest و capacity.
- browser و Pion/TURN/WAN acceptance.

### Phase 4 — attendance، reports و recordings

- reports detail، attendance calculations، repeat lessons.
- recording state machine، interruption recovery، render، delivery و retry/cancel/resume.
- tests برای failure و recovery، نه فقط مسیر happy path.

### Phase 5 — cutover و acceptance

- inventory واقعی VPS، verified backup/restore، fresh health checks و stable operation.
- فقط سپس retirement selected legacy stack.
- browser role tests، recording، school sync، TURN/WAN و reboot persistence.

## تعریف «کامل»

تا زمانی که تمام Phaseها و acceptanceها pass نشده‌اند، این نسخه pilot باقی می‌ماند و نباید به‌عنوان replacement کامل Class42 معرفی یا روی production استفاده شود.
