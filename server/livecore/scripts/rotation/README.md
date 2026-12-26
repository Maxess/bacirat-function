# Local SFU rotation benchmark

Run only in an isolated disposable Linux VM with no public listeners or production data. This is a benchmark fixture, not portal code. Use two CPUs, Go 1.25.5, GOMAXPROCS=2 and a hard FD limit >=65535. Build the client from the livecore module (`go build -o /tmp/load ./scripts/rotation`); the run used the matching Pion and Gorilla versions in Galène's module. Extract `baci-live` from the repository's `artifacts/pion-media.tar.gz` as `/tmp/baci` and build `github.com/jech/galene` commit `a625c003292fedcbeac1cedf26c78829870ffeba` as `/tmp/galene`. Set `runner` to the absolute path of this script directory. On a fresh VM:

```bash
mkdir -m700 /tmp/bench && cd /tmp/bench
mkdir groups data static
for i in {0..8}; do echo '{"wildcard-user":{"password":"localtest","permissions":"present"}}' >groups/r$i.json; done
echo '{"Network":{"SharedUDP":19183}}' >net.json
chmod 600 net.json
ffmpeg -v error -f lavfi -i testsrc2=s=320x180:r=10:d=4 -g 10 -c:v libvpx -b:v 150k clip.ivf
ffmpeg -v error -f lavfi -i sine=frequency=440:duration=3 -ac 2 -ar 48000 -c:a libopus -b:a 32k -page_duration 20000 clip.ogg
python3 "$runner/run.py" baci gal
python3 "$runner/summary.py"
```

Three rooms of 34 and six of 33. Each client has a distinct WebSocket and WebRTC transports. Each room sends one camera plus two simultaneous audio streams from alternating pairs of four other users. The inactive pair sends no audio samples. The four microphone transports are negotiated in warm-up, not recreated at every switch. No user subscribes to itself. During each 300 s measurement the expected audio count is 291 × 2 × 50 × 300 = 8,730,000 packets. Every 2 s the sending pair changes, for 150 windows and 149 changes. Receiver packet counters are after SRTP decryption, not decoded playback. Sequence gaps include reordering and exclude losses at the edges of a track. The histogram records the first audio packet per receiving track in each wall-clock window relative to the scheduled boundary, in integer ms. Late packets can create extra observations; not an end-to-end playout latency measurement.

`*.stats`: JSON arrays of monotonic time, measured-window flag, then server and client process counters (CPU seconds, resident MiB, FD count, OS threads). CPU uses deltas between first and last flagged samples. One core = 100%. `*.jsonl` contains line-oriented progress and a final JSON object. Test logs after client exit include abrupt WebSocket shutdown, outside the measured window. No recording, TURN, portal, browser UI, device capture or WAN impairment. Do not use this as a capacity guarantee.

## Stress extensions (isolated Baci only)

Build the **package** (`go build -o /tmp/load ./scripts/rotation`) including weak.go. Start each mode separately from the same private fixture directory, using `run.py baci` unless otherwise noted. Use the new engine built with `CGO_ENABLED=0 go build -o /tmp/baci ./cmd/livecore`. The historical binary in the installer is not modified by these tests.

* `SWITCH=1 SECONDS_TEST=30`: two simultaneous microphone permissions per room. The teacher revokes two grants and issues two every two seconds. Publishers and receiver peer connections are recreated. Clients wait for the grant and publisher answer. The original stress probe (`grant9`) instead waited a fixed 30 ms before subscriptions and paused sending audio during setup. `grantReady` is the revised driver. This is a worst-case synchronized switch, not a reproduction of the UI's pacing or retry logic.
* `WEAK=1 SECONDS_TEST=45`: randomly delay encrypted upstream RTP 50–110 ms, independently drop 3%, after warm-up. Does not change host network settings, ICE, signalling, RTCP or the downstream. `weak2` records holes filled within 63 packets of the highest sequence observed. `late` includes repeats. Gap counters are **not** permanent loss.
* `RECORD=1 SECONDS_TEST=60`: add `"Movies":"/tmp/bench/movies"` to net.json and create the empty directory mode 0700. Two synthetic staff tickets per room supply the separate composite and audio sources. Stable pair of microphones (one staff, one learner); one live camera and an additional recording-only VP8 replay. Includes capture warmup. After shutdown run `python3 scripts/render.py DIR DIR/film.mp4` for each room from livecore, then `ffmpeg -v error -xerror -i DIR/film.mp4 -map 0:v -map 0:a -f null -`. No uploads. Use an empty recording root on every run.
* `python3 soak.py OUTPUT_DIRECTORY` starts server and generator on the same machine. No other mode variables should be set. Replaces a rotating viewer per room each minute with a fresh ticket and five new peer connections. `con` counts cumulative connected transitions. CPU in the CSV is cumulative process seconds; the last two columns are cumulative changes in host UDP receive errors and the shared server socket drops since the first sample. Data and server are isolated from real schools.

Short-run files in `stress/`: heap samples are `go tool pprof -top` excerpts from local profiling builds with a forced GC and heap dump 15 s after READY. Process sampling used /proc every ~1 s, like run.py; UDP totals include setup and teardown on the entire host. No production profiling endpoint. `results.json` keeps compact counters for all exploratory runs. Comparisons are single observations, not confidence intervals.

### مسیرهای پایدار صوت
در محیط آزمایش بالا `SECONDS_TEST=30 SWITCH=1 STABLE=1 python3 run.py baci` دو مسیر دریافت را از ابتدا باز می‌کند؛ مرورگر در اولین نیاز باز می‌کند. برای حالت قدیمی STABLE=0 و برای اختلال بالارونده WEAK=1 بگذارید. داده‌های `stress/slots.json` با summary.py و تصحیح نرخ برای ۳۰ ثانیه تهیه شدند. baci اجرای نهایی است؛ legacy و weak آزمایش مقدماتی قبل از مستقل شدن شماره توالی هر شنونده هستند. در legacy دو نوبت از دست رفت. مقایسه هم‌زمان یا تکرارشده نیست. زمان اولین بسته در بازه، تأخیر واقعی پخش نیست. توالی خروجی صوت بازنویسی می‌شود؛ شکاف صفر به معنای نبود افت ورودی نیست.

دو ستون آخر نمونه‌های جدید و udpDelta به ترتیب افت سوکت ۱۹۱۸۳ و RcvbufErrors کل میزبان لینوکس هستند. در اجرای نهایی هر دو تغییر صفر داشتند. مقادیر خام SO_RCVBUF و SO_SNDBUF هر دو 425984 بودند. اگر سقف پایین است مدیر سیستم می‌تواند پس از بررسی بودجه حافظه، net.core.rmem_max و net.core.wmem_max را حداقل به 4194304 و 2097152 برساند و در پنجره نگهداری سرویس را مجدد اجرا و لاگ را بررسی کند. لینوکس معمولاً دو برابر درخواست را گزارش می‌کند. برنامه تنظیمات سراسری را تغییر نمی‌دهد.

### آزمون پیوستهٔ مجوز، ضبط و مقایسه

در محیط آزمایش بالا، موتور و تولیدکننده را از سورس همین نسخه کامپایل کنید. برای اجرای طولانی بدون جایگزینی شنونده از `SWITCH=1 STABLE=1 python3 "$runner/soak.py" /tmp/real90` استفاده کنید. در این حالت هر دو ثانیه مجوزها واقعاً پس گرفته و مجدداً صادر می‌شوند. پس از توقف کامل آزمایش، در `/tmp/bench`:

```bash
ffmpeg -v error -f lavfi -i 'color=white:s=320x180:r=10:d=2' -f lavfi -i 'color=black:s=320x180:r=10:d=2' -filter_complex '[0:v][1:v]concat=n=2:v=1:a=0' -r 10 -g 10 -c:v libvpx scene.ivf
bash "$runner/validate.sh" /tmp/results9
```

آزمون ضبط ۶۰ ثانیه‌ای علاوه بر وب‌کم و دو میکروفون زنده، ترک ترکیبی خصوصی و صدای اشتراک مدرس را با نشانه‌های هم‌زمان می‌فرستد. صدای دانش‌آموزان ضبط نمی‌شود. هر ۹ کلاس هم‌زمان ضبط و بعد به نوبت رندر می‌شوند. `sync.json` اختلاف تغییر روشنایی و شروع یا قطع صوت را در فیلم نهایی گزارش می‌کند؛ مثبت یعنی تصویر دیرتر است. تفکیک نمونه‌برداری تصویر ۱/۱۵ ثانیه و صوت ۲۰ میلی‌ثانیه است. حد پذیرش ۲۰۰ میلی‌ثانیه برای جفت‌ها و ۲۵۰ میلی‌ثانیه برای اختلاف طول ترک‌هاست. این آزمایش جای آزمون مرورگر و اینترنت واقعی نیست.

مقایسهٔ ۳۰۰ ثانیه‌ای به‌ازای هر موتور با چهار ناشر از پیش متصل، بدون ضبط و بدون تغییر مجوز است. `MARKERS=1` با طول padding مجاز Opus فرستنده را مشخص می‌کند تا بسته‌های مانده از زوج قبلی زمان اولین دریافت زوج جدید را مخدوش نکنند. دو ثانیهٔ اولیه حذف می‌شود. مبدأ زمان، مرز برنامه‌ریزی‌شدهٔ تعویض و مقصد، دریافت RTP نزد شنونده است، نه پخش بلندگو. نتایج این مقایسه را با تغییر مجوز واقعی یکی نگیرید.

## Interactive comparison (classroom/)
Use the fixture above and build the whole rotation package. Install reportlab and pymupdf. From the private fixture directory run `python3 "$runner/book_load.py"`, then:

```
ffmpeg -f lavfi -i testsrc2=size=320x180:rate=10:duration=3 -loop 1 -framerate 10 -t 2 -i page000.png -filter_complex '[1:v]scale=320:180,setsar=1[p];[0:v][p]concat=n=2:v=1:a=0' -c:v libvpx -g 10 -b:v 150k mixed.ivf
CLASSROOM=1 python3 "$runner/run.py" baci gal
python3 "$runner/classroom_results.py" > results.json
```
For the separate one-room recording probe configure Movies as above, then `TIMELINE=1 CLASSROOM=1 ROOMS=1 SECONDS_TEST=12 python3 "$runner/run.py" baci` and render after shutdown. Do not set RECORD or MARKERS in these modes.

### Board wire and receive queue (board11/)
Repeat the interactive scenario in fresh directories with Linux CPU IDs 0,1 available, `net.core.rmem_max` at least 4194304 and no change to default socket sizes. `PIN_CORES=1 CLASSROOM=1 python3 "$runner/run.py" baci` pins the engine and driver to separate cores on ONE host. Add `PREVIEW=1` for three intermediate paths per half-second stroke. Count non-durable previews separately from commits. Summarize with `PYTHONPATH="$runner" python3 -c 'import json,classroom_results as c;print(json.dumps(c.report(["baci"]),indent=2))'`. The first run used the compact encoder before adding preview support, the second the packaged binary. No TURN, WAN or remote generator in these runs.
