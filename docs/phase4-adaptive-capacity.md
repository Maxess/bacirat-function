# Phase 4 — Adaptive Capacity & Intelligent Admission Control

Scope: Task-24 priority 4. Reuse the existing capacity learning, quality,
health and egress infrastructure; add only the missing controller, telemetry
completions, admission verdicts, shadow-mode rollout and admin controls.

## A. Audit of existing capacity functionality (before any code)

Measured by reading the actual execution paths (`capacity.go`, `learning.go`,
`quality.go`, `health.go`, `egress.go`, `downstream.go`, `udp.go`, `lanes.go`,
`voice_track.go`, `capture_queue.go`, `gateway.go`, `room.go`, `pulse.go`,
`monitor.go`, `pulse.js`, `worker.go`, SQLite schema).

| Capability | Existing implementation | Runtime status | Missing for Phase 4 |
|---|---|---|---|
| Capacity learning | `SampleCapacity` 5 s ticker → `loadPoint` (cgroup CPU, memory.current, /proc/stat, net dev, UDP RcvbufErrors) + per-room aggregates X[6] (rooms/users/mics/cams/screens/recordings), Traffic[3]; `learning.go` moving means per activity mix (CPU cores, MiB, Mbps), 7-day window, persisted `capacity-v1.json`, restored at boot | ✅ running in core — **learning never acts** (Phase-0 finding) | An actuator that consumes it |
| Participant limits | `MaxPeople=220` global; per-room `a.Limit` (limits.seats) at `Room.join` → `ErrFull`; ticket pool ≤2048 in `issue()` | ✅ static only | State-aware admission verdicts with reasons |
| Per-source quality | `cl_set_quality` → `st.levels`/`st.profiles` + `QualityLevels` journal event → clients re-encode; admin defaults in `features.quality` (`ValidateQualityConfig`) | ✅ staff-driven only | Temporary adaptive override + restore |
| Audio queue age | `voice_track.go` 400 ms stale-skip + 8-bucket histogram → `roomHealth.VoiceAgeMs/VoiceStale/VoiceAgeBuckets` (Phase 3) | ✅ | Use as the audio-protection input |
| Video queue depth | `egress.go` `stats{Bindings,Queued,Drops,Forced,Slow}` per publisher → `roomHealth.Egress` (detail rows only, `details=1`) | ✅ but totals only in details mode | Always-on aggregate for the controller |
| Egress/ingress drops | per-binding drops/forced; `inDrops` → `roomHealth.InDrops/EgressDrops/EgressForced` | ✅ | — |
| Slow receivers | binding `skipping` → `stats.Slow` | ✅ | — |
| Active subscriptions | `roomHealth.Subscriptions`, `Traffic[2]` series | ✅ | — |
| Capture pressure | Phase-3 `CaptureAgeMs/CaptureWriteMs/Capture*Drops` (kept separate from voice) | ✅ | Controller input (distinct thresholds) |
| Worker usage | pulse shows `films` failed/review counts; NO worker cgroup CPU/mem; NO lease/backlog counts | ⚠️ partial | worker cgroup read + backlog/lease push |
| CPU/memory samples | `readLoad` + `NativePulse` (cores, cpuLimit, ram/free, disk, services cgroup) | ✅ | %, per-core already derivable; **PSI, FD, heap/GC/goroutines missing** |
| PSI | none | ❌ | `/proc/pressure/{cpu,memory,io}` |
| RTT/loss | browser reports → `linkSample` → `MaxRTT/MaxLoss/Warning/Poor` | ✅ (browser-measured) | — |
| Jitter | not collected (downstream API has no RR reader; browser report has no field) | ❌ | documented limitation (K.3) |
| NACK/PLI counts | Pion interceptors internal, not exported | ❌ | documented limitation (K.3) |
| TURN relay usage | coturn cgroup CPU in `NativePulse`; relay allocations not collected | ⚠️ | documented limitation (K.3) |
| Per-room bandwidth | browser `SendKbps/ReceiveKbps` + Traffic aggregates | ✅ | — |
| Capacity forecast UI | `pulse.js` estimates (marginal costs, scenarios, margins, labeled «نه فاصلهٔ اطمینان آماری») | ✅ | Go-side controller state/actions to display |
| GREEN/YELLOW/RED state machine | none | ❌ | the controller |
| Admission control | static limits only | ❌ | verdicts + shadow |
| Load shedding | egress frame-aware drops exist but are **reactive** (queue-full), not policy | ⚠️ | role-aware policy gate |
| Shadow mode | none | ❌ | |
| Admin controls | settings form (seats, quality); pulse monitor | ⚠️ | adaptive mode/thresholds + state display |
| Config storage | `preferences.features` JSON (validated, round-tripped through settings form), `limits.seats` | ✅ | adaptive block (backward-compatible JSON field) |

**Do-not-duplicate list** (verified present, reused as-is): capacity series +
learning models, browser RTT/loss, egress/capture/voice Phase-1/3 counters,
quality preset pipeline, pulse forecast, seat limits, journal events.

**Verification caveats**: `loadPoint.CPU` is cgroup `usage_usec` (engine
quota scope), `Idle/Total` are whole-VPS `/proc/stat` — both already used by
`pulse.js`; the controller consumes the same paths, never a second sampler.


## B — طراحی و تصمیم‌ها
الف) **بدون شمارنده تکراری**: هر چیزی که /admin/pulse از قبل می‌خواند دست‌نخورده ماند؛ تله‌متری جدید فقط فیلدهای اضافه است: `mediaSample` (اجبار از ریپورت صوتی/کپچر + صف egress از همان شمارنده‌های `stats`)، `collectSystem` (فقط خواندنی: PSI، file-nr، دلتای بار شبکهٔ موجود، cgroup خودِ موتور — بدون شمارندهٔ جدید)، worker cgroup از `cpu.stat`/`memory.current` در همان تیک‌تر ۵ ثانیه‌ای. کنترلر داخل همان حلقهٔ `SampleCapacity` اجرا می‌شود (بدون go routine، بدون نوشتن پایگاه‌داده، بدون عکس سلامتی اضافه).
ب) **چندبُعدی بدون فرمول مبهم**: نمره از بدترین بُعدِ فعال می‌آید (`evaluate` خالص و تست‌شدنی)؛ هر بُعد در `/admin/pulse → adaptive.dimensions` با مقدار/آستانه/سطح خودش دیده می‌شود. مشارکت‌کننده هرگز بُعد نیست؛ یادگیری بار `capacity-v1.json` (بخش C) سر جایش است.
ج) **ماشین حالت**: GREEN/RED = هر کدام نیازمند N نمونهٔ متوالی (`SamplesEnter=3`، `SamplesExit=6`) + حداقل سکونت (`MinResidenceSec=30`) + سرمایه‌ای (`CooldownSec=15`)؛ پله‌ای یکی‌یکی (RED→YELLOW→GREEN)؛ اضطراری (صوتی/حافظه/پردازندهٔ قرمز) با یک نمونه وارد می‌شود؛ نمونهٔ ناقص (PSI/فایل ناموجود = خطای سنسور) هرگز باعث تشدید نمی‌شود (برعکس قرمزهای واقعی).
د) **کلاس‌های gate** (بازاستفاده از صف‌های فریم‌آگاه egress): `gateClassCam=1`، `gateClassScreen=2`، صدا و تخته = کلاس ۰ (هرگز gate نمی‌شوند). سرکوب فقط در مرز فریم فعال می‌شود و با Marker آزاد می‌شود (PLI برای بازیابی) — دقیقاً همان دستگاه `pending/forced` که Phase-3 دارد.
ه) **پذیرش**: `admitTicket` چهار حکم ALLOWED/ALLOWED_WITH_DEGRADATION/DEFERRED/REJECTED با دلیل؛ kindهای new_room/join/recording در `issueWithCapture` (کلید = lesson:epoch مثل رفتار موجود). در هر حالت غیرفعال، رفتار پیشین دقیقاً حفظ می‌شود (کپسول‌های موجود سر جایشان).
و) **سایه اول**: پیش‌فرض `shadow`؛ `enforce` فقط با تنظیم مدیر (`features.adaptive.mode`)؛ خاموش‌کردن اضطراری = همان انتخاب «خاموش». اعمال بی‌درنگ، بدون ری‌استارت اتاق‌ها (`SetAdaptive`).
ز) **بازگشت حالت سبز**: `applyAdaptiveState` روی هر اتاقِ باز: ذخیرهٔ تحت‌الفعل سطوح کارکنان (حتی اگر explicit نبوده → نگاشت مصنوعیِ پیش‌فرض) و بازگرداندن لِترالِ همان نقشه در سبز؛ ارسال رویداد `QualityLevels` با Origin=capacity (بدون journal جدید).

## C — اندازه‌گیری ظرفیت
- سیگنال‌ها (همه خواندنی، همان تیک ۵ ثانیه‌ای): CPU کوتاه‌بلند/کل سیستم، PSI cpu/mem/io، حافظهٔ cgroup، دیسک، خطای UDP، FD، ترافیک RX/TX، عمق صف egress/کار، سن صوتی/کپچر، بار یادگیری ترکیبی موجود (`learning Mean[3]`)، **بار worker** (cgroup جدای baci-worker — از سمت core، نه worker).
- **Core/Worker از هم جدا**: `System.WorkerCPUPct/WorkerMem` فقط وقتی واحد وجود دارد؛ `NativePulse.WorkerCPU` و `Backlog` (SQL فقط از worker) متمایز.
- پیش‌بینی/سقف اثبات‌شده در `/admin/pulse → adaptive` با برچسب «predicted» نمایش داده می‌شود (هیچ عددی به‌عنوان سقف معرفی نمی‌شود).

## D — state machine
پیاده‌سازی: `adaptive.go` (`evaluate` + `tick`)؛ تست‌ها: hysteresis (تک‌نمونه و نوسان اطراف آستانه)، نردبان RED و بازگشت پلکانی، سرمایه/سکونت، اضطراری صوتی (یک نمونه → RED)، سنسور ناقص (هرگز تشدید)، تمایز آستانهٔ صوت/کپچر.

## E — shedding (ترتیب و قوانین)
1. در زرد: محدودیت ویدیوی دوربین دانش‌آموز (gate کلاس ۱) — صدا/تخته/محتوای دبیر دست‌نخورده.
2. در قرمز: + محدودیت صفحهٔ دانش‌آموز (کلاس ۲) + پایین‌آوردن موقت کیفیت منابع دانش‌آموز (`studentCamera/studentScreen → low` با ذخیرهٔ اصل).
3. پذیرش: زرد = کلاس جدید با افت کیفیت (ALLOWED_WITH_DEGRADATION)؛ قرمز = تعویق کلاس/ضبط جدید؛ ورود به کلاس موجود در هر حالت آزاد (اتاق برقرار هرگز قطع نمی‌شود — هیچ‌وقت klasloos/اتمام کلاس برای معیار ظرفیت).
4. صدا هرگز غیرفعال نمی‌شود (کلاس صوتی gate ندارد — تست TestEgressClassGate).
5. هر تصمیم با دلیلِ `adaptive.decisions` توضیح داده می‌شود؛ `gates` فعال نشان‌دهندهٔ وضعیت فعلی است.

## F — پذیرش و verdicts
`admitTicket(kind, now)`: در غیرفعال = همیشه ALLOWED بدون ثبت؛ در سایه = پیش‌بینی با پیشوند SHADOW_* ثبت و ALLOWED واقعی؛ در اجرا = حکم واقعی. تست‌ها هر چهار حالت × kind را پوشش می‌دهند؛ شناسه‌های شرکت‌کننده/کلاس از `setWorkload` (تغذیه‌شده از همان تیک).

## G — config و ماندگاری
- `features.adaptive` در preferences (بدون ALTER؛ JSON افزایشی → سازگاری عقبرو: فرم‌های قدیمی بدون فیلد = بلاک ندارد).
- `Validate()` مرزها را رد می‌کند (حالت/آستانه‌های وارونه/خارج از بازه) — ذخیره نامعتبر = 400 و هیچ تغییری نوشته نمی‌شود (تست).
- بقا: تاریخچه/وضعیت در `adaptive-v1.json` (فقط در لحظهٔ گذار، نه هر نمونه؛ بازیابی خراب = نادیده). بوت: `SetAdaptive` از ذخیره‌شده + پیش‌فرض سایه در نبودِ بلاک. تیک بدون SQLite.

## H — تست‌ها (وضعیت)
- `go test ./...` و `go test -race ./...` هر دو **سبز** (هر دو بسته).
- پوشش: state machine، admission، gate فریم (کل صوت و مرز فریم/آزادسازی/PLI)، اعمال/بازگردانی کیفیت، پایداری، تله‌متری (PSI/FD/دلتا)، یکپارچه‌سازی چنداتاقه (بلیط، ورود در قرمز، درِ کلاس جدید، خواننده‌های همزمان زیر race)، roundtrip فرم تنظیمات.
- بنچ: `AdaptiveTick 511 ns/op (4 alloc)` — سربار هر ۵ ثانیه ناچیز؛ مسیرهای رسانه بدون رگرسیون: CaptureQueuePush 152ns، EgressEnqueue 163ns، VoiceFanout/static 2408ns (دامنهٔ Phase-3).

## I — پایش / UI
`/admin/pulse` افزوده‌ای: `adaptive.state/mode/reasons/duration/dims/history/decisions/gates/backlog` (هیچ فیلد قبلی تغییر نکرد — تست‌های قبلی سبز ماندند). در پورتال: کارت «کنترلر ظرفیت» در pulse.js + بخش «ظرفیت تطبیقی» در settings.html (حالت/سقف‌ها/آستانه‌ها/کلیدها) + وضعیت قرمز در status bar. صفر درخواست خارجی.

## J — عملیات
- system: تغییری لازم ندارد؛ کنترلر داخل همان فرایند core است (تیک موجود).
- ایمنی خاموش: انتخاب «خاموش» = رفتار پیشین کامل؛ حذف بلاک از preferences = پیش‌فرض سایه.
- اضطراری: در صفحهٔ تنظیمات با یک انتخاب غیرفعال می‌شود (بدون SSH).

## K — مقایسهٔ قبل/بعد
| سنجه | قبل (Phase-3) | بعد (Phase-4) | نوع |
|---|---|---|---|
| واکنش به فشار CPU/صوت | فقط نمایش در pulse | ماشین حالت سایه/اجرا با آستانه/سرمایه | tested |
| کنترل دوربین/صفحهٔ دانش‌آموز | بدون | gate فریم‌آگاه در زرد/قرمز + بازگشت با PLI | tested |
| کیفیت منابع دانش‌آموز | فقط دستی | کاهش خودکار + بازگردانی لِترال در سبز | tested |
| پذیرش کلاس/ضبط در فشار | فقط سقف 220 | چهار حکم با دلیل + تفکیک ورود/کلاس جدید/ضبط | tested |
| سربار کنترلر | — | 511 ns هر ۵ ثانیه، صفر SQLite در تیک | measured |
| مسیرهای رسانه | 147.6–160.4 / 140–169 / 2282–2969 ns | 152.2 / 163.1 / 2408 ns | measured (بدون رگرسیون) |

**موارد باز Phase-3** (حفظ‌شده، در `docs/phase3-recording-integrity.md`): ۱) آزمون crash هنگام رندر با خروجی بایت‌به‌بایت، ۲) اندازه‌گیری مسیر کپچر پیش از هر تغییر، ۳) پوشش کامل تحویل «نیازمند بررسی» در هر دو حالت کارگزار، ۴) نهایی‌سازی دستی/تأیید کاربری برای نسخه‌های آزمایشی.
