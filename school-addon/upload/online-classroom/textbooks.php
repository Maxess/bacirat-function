<?php
declare(strict_types=1);

const CL_BOOK_LIMIT = 64 * 1024 * 1024;
const CL_BOOK_TIMEOUT = 28;
const CL_BOOK_GRADES = [1=>'اول', 'دوم', 'سوم', 'چهارم', 'پنجم', 'ششم', 'هفتم', 'هشتم', 'نهم', 'دهم', 'یازدهم', 'دوازدهم'];

function cl_book_class_key(array $class): string
{
    return hash('sha256', $class['year'] . ':' . $class['id'] . ':' . $class['key']);
}

function cl_book_grade(ClassroomStore $s, array $class): int
{
    $saved = $s->get('textbook-grades', cl_book_class_key($class));
    if ($saved !== null) return $saved['grade'];
    if (preg_match('~\A([1-9]|1[0-2])/[0-9]+\z~', cl_class_label($class['name']), $m)) return (int)$m[1];
    $key = cl_class_key($class['name']);
    foreach (CL_BOOK_GRADES as $grade=>$name) if ($key === $name || $key === 'پایه' . $name) return $grade;
    return 0; // Fail closed for ambiguous/local class names.
}

// Stable identities are independent of the publisher's yearly code, title and URL.
function cl_book_bindings(): array
{
    return [7=>['پیام‌های آسمانی'=>'7:religion', 'پیام‌های آسمان'=>'7:religion', 'تربیت دینی'=>'7:religion',
        'از من تا خدا'=>'7:religion', 'ریاضی'=>'7:math', 'علوم'=>'7:science', 'علوم تجربی'=>'7:science']];
}

function cl_book_mapping_key(int $grade, string $subject, ?array $class = null): string
{
    return ($class === null ? 'g' . $grade : 'c' . cl_book_class_key($class)) . ':' . substr(hash('sha256', cl_class_key($subject)), 0, 32);
}

function cl_book_seed(string $year): array
{
    if ($year !== '1405/1406') return [];
    $items = [];
    // Public catalogue metadata only; downloads are tested separately on the school host.
    foreach ([
        ['7:religion','تربیت دینی (از من تا خدا)','741',14215],
        ['7:math','ریاضی (هفتم)','705',14199],
        ['7:science','علوم تجربی (هفتم)','706',14200],
    ] as [$key,$name,$code,$node]) {
        $items[$key] = ['year'=>$year,'book'=>$key,'name'=>$name,'code'=>$code,'sha256'=>'',
            'detail'=>'http://chap.sch.ir/books/' . $node,
            'pdf'=>'http://chap.sch.ir/sites/default/files/lbooks/1405-1406/555/C' . $code . '.pdf'];
    }
    return $items;
}

function cl_book_edition(ClassroomStore $s, string $year, string $key): ?array
{
    $edition = $s->get('textbook:' . $year, $key) ?? cl_book_seed($year)[$key] ?? null;
    return ($edition['year'] ?? null) === $year && !empty($edition['pdf']) ? $edition : null;
}

function cl_book_for_slot(ClassroomStore $s, array $class, string $subject): array
{
    $year = $class['year'];
    $grade = cl_book_grade($s, $class);
    if (!$grade) return ['year'=>$year,'status'=>'unmapped','reason'=>'پایهٔ کلاس مشخص نیست.'];
    $map = $s->get('textbook-map', cl_book_mapping_key($grade,$subject,$class))
        ?? $s->get('textbook-map', cl_book_mapping_key($grade,$subject));
    $key = $map['book'] ?? '';
    if ($map === null) foreach (cl_book_bindings()[$grade] ?? [] as $label=>$seed) {
        if (cl_class_key($label) === cl_class_key($subject)) { $key = $seed; break; }
    }
    $edition = $key === '' ? null : cl_book_edition($s,$year,$key);
    if ($edition === null) return ['year'=>$year,'status'=>'unmapped','reason'=>$key === ''
        ? 'برای این درس کتابی تعیین نشده است.' : 'نسخهٔ مصوب این درس برای سال جاری ثبت نشده است.'];
    return ['year'=>$year,'status'=>'queued','edition'=>$edition];
}

function cl_book_url(string $value, string $kind = 'pdf'): ?string
{
    if (strlen($value) > 1200 || preg_match('/[\x00-\x20\x7F\\\\]/', $value)) return null;
    if (!preg_match('~\A(https?://(?:www\.)?chap\.sch\.ir)(/[^?#]*)\z~', $value,$m)) return null;
    $path = rawurldecode($m[2]);
    if (preg_match('~(?:^|/)\.{1,2}(?:/|$)~', $path)) return null;
    if ($kind === 'detail') return preg_match('~\A/books/[1-9][0-9]{0,8}\z~',$path) ? $m[1] . $path : null;
    return preg_match('~\A/sites/default/files/(?:[A-Za-z0-9._-]+/){0,10}[A-Za-z0-9_.-]{1,140}\.pdf\z~i',$path) ? $m[1] . $path : null;
}

function cl_book_key(int $grade, string $slug): string
{
    if (!isset(CL_BOOK_GRADES[$grade]) || !preg_match('/\A[a-z0-9][a-z0-9-]{0,39}\z/', $slug)) {
        throw new ClassroomError(422, 'پایه یا شناسهٔ کتاب معتبر نیست؛ شناسه را با حروف کوچک انگلیسی، رقم یا خط تیره بنویس.');
    }
    return $grade . ':' . $slug;
}

function cl_book_edition_input(string $year, string $book, array $form): array
{
    $field = static fn($k): string => is_string($form[$k] ?? null) ? trim($form[$k]) : '';
    $name = cl_safe_label($field('name'),105);
    $code = $field('code');
    $detail = $field('detail');
    $pdf = cl_book_url($field('pdf'));
    $sha = strtolower($field('sha256'));
    if ($year === '' || $name === '' || !preg_match('/\A[0-9]{1,10}\z/', $code) || !$pdf
        || ($detail !== '' && ($detail = cl_book_url($detail, 'detail')) === null)
        || ($sha !== '' && !preg_match('/\A[a-f0-9]{64}\z/', $sha))) {
        throw new ClassroomError(422, 'سال، عنوان، کد انگلیسی، لینک PDF رسمی chap.sch.ir یا اثرانگشت معتبر نیست.');
    }
    // If the publisher includes a year in the link, refuse a clearly wrong edition.
    if (preg_match('~/(1[34][0-9]{2}-1[34][0-9]{2})(?:/|$)~', $pdf, $m) && cl_year($m[1]) !== $year) {
        throw new ClassroomError(422, 'سال داخل لینک PDF با سال انتخاب‌شده هم‌خوانی ندارد.');
    }
    return ['year'=>$year,'book'=>$book,'name'=>$name,'code'=>$code,'detail'=>$detail,'pdf'=>$pdf,'sha256'=>$sha];
}

/** DNS may return local/special-use addresses. Check and pin a public IPv4 address in cURL. */
function cl_book_public_ip(string $ip): bool
{
    if (!filter_var($ip,FILTER_VALIDATE_IP,FILTER_FLAG_IPV4 | FILTER_FLAG_NO_PRIV_RANGE | FILTER_FLAG_NO_RES_RANGE)) return false;
    if (defined('FILTER_FLAG_GLOBAL_RANGE') && !filter_var($ip,FILTER_VALIDATE_IP,FILTER_FLAG_GLOBAL_RANGE)) return false;
    [$a,$b,$c] = array_map('intval',explode('.',$ip));
    return $a < 224 && !($a === 100 && $b >= 64 && $b <= 127) && !($a === 198 && in_array($b,[18,19],true))
        && !($a === 192 && $b === 0 && in_array($c,[0,2],true)) && !($a === 198 && $b === 51 && $c === 100)
        && !($a === 203 && $b === 0 && $c === 113);
}

/** One transfer/probe per school. Do not take any media/class/session lock here. */
function cl_book_transfer_slot()
{
    $dir = cl_context()['plugin_dir'];
    $path = $dir . '/textbook-transfer.lock';
    if (realpath($dir) !== $dir || is_link($path) || !($fp = @fopen($path, 'c+b'))) {
        throw new ClassroomError(503,'فضای خصوصی دریافت کتاب در دسترس نیست.');
    }
    @chmod($path,0600);
    if (!flock($fp,LOCK_EX | LOCK_NB)) { fclose($fp); throw new ClassroomError(429,'یک دریافت کتاب روی هاست در حال انجام است؛ کمی بعد دوباره امتحان کن.'); }
    return $fp;
}

/** Stream a bounded, complete PDF only. Never use school credentials, proxies, or redirects. */
function cl_book_download(array $edition, $out, ?callable $stillNeeded = null): int
{
    $url = $edition['pdf'];
    if (cl_book_url($url) !== $url || !function_exists('curl_init') || !function_exists('gethostbynamel')) {
        throw new ClassroomError(503, 'لینک رسمی یا افزونهٔ PHP cURL روی این هاست در دسترس نیست.');
    }
    $parts = parse_url($url);
    $host = $parts['host'];
    $port = $parts['scheme'] === 'https' ? 443 : 80;
    $ips = array_values(array_filter(gethostbynamel($host) ?: [], 'cl_book_public_ip'));
    if (!$ips) throw new ClassroomError(502,'هاست مدرسه نشانی عمومی پایگاه کتاب را پیدا نکرد.');
    $curl = curl_init($url);
    $bytes = 0;
    $stop = null;
    $hash = hash_init('sha256');
    curl_setopt_array($curl,[CURLOPT_PROXY=>'', CURLOPT_RESOLVE=>[$host . ':' . $port . ':' . $ips[0]],
        CURLOPT_FOLLOWLOCATION=>false, CURLOPT_CONNECTTIMEOUT=>4, CURLOPT_TIMEOUT=>CL_BOOK_TIMEOUT,
        CURLOPT_SSL_VERIFYPEER=>true, CURLOPT_SSL_VERIFYHOST=>2, CURLOPT_HTTPHEADER=>['Accept-Encoding: identity'],
        CURLOPT_MAXFILESIZE=>CL_BOOK_LIMIT,
        CURLOPT_WRITEFUNCTION=>static function ($unused, string $part) use ($out,$hash,$stillNeeded,&$bytes,&$stop): int {
            if ($stillNeeded !== null && !$stillNeeded()) { $stop = 'cancel'; return 0; }
            $n = strlen($part);
            if ($bytes + $n > CL_BOOK_LIMIT) { $stop = 'large'; return 0; }
            if (fwrite($out,$part) !== $n) { $stop = 'disk'; return 0; }
            hash_update($hash,$part);
            $bytes += $n;
            return $n;
        }]);
    $ok = curl_exec($curl);
    $status = (int)curl_getinfo($curl, CURLINFO_RESPONSE_CODE);
    if ($stop === 'large' || curl_errno($curl) === CURLE_FILESIZE_EXCEEDED) throw new ClassroomError(413,'حجم PDF رسمی بیش از ۶۴ مگابایت است.');
    if ($stop === 'disk') throw new ClassroomError(503,'نوشتن نسخهٔ موقت کتاب روی هاست مدرسه کامل نشد.');
    if ($stop === 'cancel') throw new ClassroomError(409,'این دریافت دیگر برای زنگ فعال نیست.');
    if ($status >= 300 && $status < 400) throw new ClassroomError(502,'نشانی رسمی تغییرمسیر می‌دهد؛ مدیر باید نشانی مستقیم جدید را ثبت کند.');
    if ($ok !== true || $status !== 200) throw new ClassroomError(502,'PDF رسمی از هاست مدرسه کامل دریافت نشد.');
    cl_book_validate_bytes($out,$bytes);
    if ($edition['sha256'] !== '' && !hash_equals($edition['sha256'],hash_final($hash))) {
        throw new ClassroomError(422,'محتوای دریافت‌شده با اثرانگشت نسخهٔ مصوب یکسان نیست.');
    }
    return $bytes;
}

function cl_book_validate_bytes($fp, int $bytes): void
{
    if ($bytes < 128 || $bytes > CL_BOOK_LIMIT || !fflush($fp) || fseek($fp,0) !== 0
        || !preg_match('/\A%PDF-[12]\.\d/', (string)fread($fp,12)) || fseek($fp,max(0,$bytes-2048)) !== 0
        || !preg_match('/%%EOF\s*\z/', (string)stream_get_contents($fp,2048))) {
        throw new ClassroomError(422,'پاسخ پایگاه یک PDF کامل نیست.');
    }
}

function cl_book_probe(array $edition, ?callable $download = null): int
{
    $slot = cl_book_transfer_slot();
    $fp = null;
    try {
        // Mode 0600; unlink immediately on the Linux host so even a killed worker leaves no PDF.
        $path = cl_context()['plugin_dir'] . '/textbook-probe-' . bin2hex(random_bytes(16));
        $fp = @fopen($path,'x+b');
        if (!$fp) throw new ClassroomError(503,'آزمون نوشتن فایل موقت ممکن نیست.');
        @chmod($path,0600);
        if (!@unlink($path)) throw new ClassroomError(503,'آزمون بدون فایل ماندگار روی این هاست ممکن نیست.');
        return ($download ?? 'cl_book_download')($edition,$fp);
    } finally {
        if (is_resource($fp)) fclose($fp);
        if (isset($path) && is_file($path)) @unlink($path);
        fclose($slot);
    }
}
