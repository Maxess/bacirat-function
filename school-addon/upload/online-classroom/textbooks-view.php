<?php
declare(strict_types=1);

header("Content-Security-Policy: default-src 'none'; style-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'");
$notice = $errorMessage = null;
$classes = $editions = $bindings = $entry = $subjects = $grades = [];
$editYear = $activeYear = $nextYear = '';
$action = cl_href(['view'=>'textbooks']);
$method = $_SERVER['REQUEST_METHOD'] ?? 'GET';
$csrf = cl_context()['csrf'];
try {
    $admin = cl_school_user($s->db,$_SESSION ?? [],'');
    if (!cl_is_super_admin($s->db,$admin)) throw new ClassroomError(403,'فهرست کتاب‌ها فقط در اختیار مدیر کل مدرسه است.');
    if (session_status() === PHP_SESSION_ACTIVE) session_write_close();
    try { $activeYear = cl_current_year($s->db); } catch (ClassroomError $ignored) {}
    if ($activeYear !== '') $nextYear = substr($activeYear,5) . '/' . ((int)substr($activeYear,5)+1);
    $form = $method === 'POST' ? $_POST : $_GET;
    $get = static fn($k): string => is_string($form[$k] ?? null) ? trim($form[$k]) : '';
    $editYear = cl_year($get('year') ?: $activeYear);
    if ($method === 'POST') {
        if ((isset($_SERVER['HTTP_ORIGIN']) && $_SERVER['HTTP_ORIGIN'] !== $cfg['site_origin']) || !hash_equals($csrf,$get('csrf'))) {
            throw new ClassroomError(403,'نشست فرم معتبر نیست؛ صفحه را دوباره باز کن.');
        }
        if ($editYear === '') throw new ClassroomError(422,'سال را به صورت ۱۴۰۵/۱۴۰۶ وارد کن.');
        $classes = cl_classes($s->db,$editYear);
        $scope = $get('class');
        $class = $scope === '' ? null : ($classes[cl_id($scope)] ?? throw new ClassroomError(422,'کلاس انتخاب‌شده در این سال وجود ندارد.'));
        $op = $get('op');
        $grade = cl_id($get('grade'));
        $redirect = ['view'=>'textbooks','year'=>$editYear,'saved'=>$op];
        if ($op==='remove-local' && !empty(cl_context()['portal']) && $editYear===$activeYear && $get('confirm')==='yes') {
            cl_remove_local($s,$get('digest'));
        } elseif ($op === 'sync-local' && !empty(cl_context()['portal']) && $editYear === $activeYear) {
            // A generation survives a concurrent tick finishing its previous job.
            $s->put('portal','book-request',['token'=>bin2hex(random_bytes(12))]);
        } elseif ($op === 'class-grade' && $class !== null) {
            $key = cl_book_class_key($class);
            if ($get('grade') === 'auto') $s->delete('textbook-grades',$key);
            elseif ($get('grade') === '0' || isset(CL_BOOK_GRADES[$grade])) $s->put('textbook-grades',$key,['grade'=>$grade]);
            else throw new ClassroomError(422,'پایه را انتخاب کن.');
        } elseif ($op === 'map' && isset(CL_BOOK_GRADES[$grade])) {
            $subject = cl_safe_label($get('subject'),100);
            if (cl_class_key($subject) === '' || ($class !== null && cl_book_grade($s,$class) !== $grade)) {
                throw new ClassroomError(422,'عنوان دقیق درس و پایهٔ همان کلاس را بررسی کن.');
            }
            $mode = $get('mapping');
            $key = cl_book_mapping_key($grade,$subject,$class);
            if ($mode === 'reset') $s->delete('textbook-map',$key);
            elseif (in_array($mode,['link','manual'],true)) {
                $book = $mode === 'manual' ? '' : cl_book_key($grade,$get('slug'));
                $s->put('textbook-map',$key,['grade'=>$grade,'subject'=>$subject,'book'=>$book]
                    + ($class === null ? [] : ['class'=>$class['name'],'year'=>$class['year']]));
            } else throw new ClassroomError(422,'نوع اتصال درس معتبر نیست.');
        } elseif (in_array($op,['edition','probe','disable'],true)) {
            $book = cl_book_key($grade,$get('slug'));
            $redirect['book'] = $book;
            if ($op === 'disable') $s->put('textbook:' . $editYear,$book,['year'=>$editYear,'book'=>$book,'pdf'=>'']);
            else {
                $entry = cl_book_edition_input($editYear,$book,$form);
                if ($op === 'probe') {
                    $bytes = cl_book_probe($entry);
                    $notice = 'دریافت کامل روی هاست و نشانگرهای PDF تأیید شد: ' . cl_persian_digits(number_format($bytes)) . ' بایت. کپی آزمایشی نگه داشته نشد. برای اعمال، «ثبت نسخهٔ بررسی‌شده» را بزن.';
                } else $s->put('textbook:' . $editYear,$book,$entry);
            }
        } elseif ($op !== 'year') throw new ClassroomError(422,'عملیات معتبر نیست.');
        if ($op !== 'probe') { header('Location: ' . cl_href($redirect),true,303); return; }
    } elseif (!in_array($method,['GET','HEAD'],true)) throw new ClassroomError(405,'نوع درخواست مجاز نیست.');
    if ($method !== 'POST' && $get('saved') !== '' && $get('saved') !== 'year') $notice = $get('saved')==='remove-local' ? 'فایل محلی حذف شد.' : ($get('saved') === 'sync-local'
        ? 'همگام‌سازی کتاب‌های سال جاری در صف قرار گرفت. برای مشاهدهٔ پیشرفت، وضعیت را به‌روزرسانی کنید.'
        : 'تغییر ذخیره شد؛ شروع زنگ‌های بعدی با تنظیم جدید انجام می‌شود.');
} catch (ClassroomError $error) {
    http_response_code($error->status);
    $errorMessage = $error->getMessage();
    if ($error->status === 403 || $error->status === 401) $editYear = '';
    elseif ($editYear === '') $editYear = $activeYear;
}
if ($editYear !== '') {
    $editions = array_replace(cl_book_seed($editYear),$s->rows('textbook:' . $editYear,500));
    ksort($editions);
    $entry = $entry ?: ($editions[is_string($_GET['book'] ?? null) ? $_GET['book'] : ''] ?? []);
    $classes = cl_classes($s->db,$editYear);
    foreach ($classes as $id=>$class) $grades[$id] = cl_book_grade($s,$class);
    foreach (cl_book_bindings() as $g=>$map) foreach ($map as $subject=>$book) {
        $bindings[cl_book_mapping_key($g,$subject)] = ['grade'=>$g,'subject'=>$subject,'book'=>$book];
    }
    $bindings = array_replace($bindings,$s->rows('textbook-map',1000));
    $bindings = array_filter($bindings, static fn($row) => ($row['year'] ?? $editYear) === $editYear);
    foreach (cl_query($s->db,'SELECT DISTINCT subject_name,academic_year FROM class_schedules',[]) as $row) {
        if (cl_year($row['academic_year']) === $editYear) $subjects[] = cl_safe_label($row['subject_name'],100);
    }
}
[$entryGrade,$entrySlug] = array_pad(explode(':',$entry['book'] ?? '',2),2,'');
?>
<!doctype html>
<html lang="fa" dir="rtl">
<head>
    <meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
    <title>کتاب‌های درسی کلاس مجازی</title>
    <link rel="stylesheet" href="<?= cl_html(cl_asset('classroom.css')) ?>">
</head>
<body><main class="school-main book-admin">
    <header class="banner">
        <nav><a href="<?= cl_html(cl_href(['view'=>'classes'])) ?>">کلاس مجازی</a><a href="http://www.chap.sch.ir/" rel="noreferrer" target="_blank">پایگاه رسمی کتاب‌های درسی ↗</a></nav>
        <h1>کتاب‌های درسی کلاس مجازی</h1>
        <p>کتاب بر اساس سال جاری مدرسه، پایه و عنوان درسِ برنامهٔ هفتگی انتخاب می‌شود. نسخهٔ سال قبل خودکار جایگزین نمی‌شود.</p>
    </header>
    <?php if ($errorMessage !== null): ?><section class="card"><p role="alert"><?= cl_html($errorMessage) ?></p></section><?php endif; ?>
    <?php if ($notice !== null): ?><section class="card"><p role="status"><?= cl_html($notice) ?></p></section><?php endif; ?>
    <?php if ($editYear !== '' || ($errorMessage === null && $activeYear === '')): ?>
    <section class="card">
        <h2>سال فهرست<?= $editYear ? ' · ' . cl_persian_digits($editYear) : '' ?></h2>
        <form method="post" action="<?= cl_html($action) ?>" class="actions">
            <input type="hidden" name="csrf" value="<?= cl_html($csrf) ?>">
            <label>بررسی سال <input name="year" value="<?= cl_html($editYear) ?>" placeholder="۱۴۰۵/۱۴۰۶" required maxlength="12" dir="ltr"></label>
            <button name="op" value="year">باز کردن فهرست</button>
            <?php if ($activeYear !== ''): ?><a href="<?= cl_html(cl_href(['view'=>'textbooks','year'=>$activeYear])) ?>">سال جاری · <?= cl_persian_digits($activeYear) ?></a>
            <a href="<?= cl_html(cl_href(['view'=>'textbooks','year'=>$nextYear])) ?>">آماده‌سازی سال بعد · <?= cl_persian_digits($nextYear) ?></a><?php endif; ?>
        </form>
        <p class="meta">ویرایش این فهرست، سال جاری مدرسه یا برنامهٔ هفتگی را تغییر نمی‌دهد.</p>
    </section>
    <?php endif; ?>
    <?php if ($editYear !== ''): ?>
    <section class="card">
        <h2>۱. پایهٔ کلاس</h2>
        <p>پایهٔ نام‌های صریح مثل «هفتم ۱» تشخیص داده می‌شود. برای نام‌های محلی پایه را مشخص کن.</p>
        <?php if ($classes): ?><form method="post" action="<?= cl_html($action) ?>" class="actions">
            <input type="hidden" name="csrf" value="<?= cl_html($csrf) ?>"><input type="hidden" name="year" value="<?= cl_html($editYear) ?>">
            <label>کلاس <select name="class" required><?php foreach ($classes as $c): ?><option value="<?= $c['id'] ?>"><?= cl_html($c['name'] . ' · ' . (CL_BOOK_GRADES[$grades[$c['id']]] ?? 'پایه نامشخص')) ?></option><?php endforeach; ?></select></label>
            <label>پایه <select name="grade"><option value="auto">از نام صریح کلاس</option><option value="0">نامشخص — بدون کتاب خودکار</option><?php foreach (CL_BOOK_GRADES as $g=>$label): ?><option value="<?= $g ?>"><?= $label ?></option><?php endforeach; ?></select></label>
            <button name="op" value="class-grade">ذخیرهٔ پایه</button>
        </form><?php else: ?><p>برای این سال هنوز کلاس ثبت نشده؛ می‌توانی نسخه‌ها و اتصال درس‌های پایه را از حالا آماده کنی.</p><?php endif; ?>
    </section>
    <section class="card">
        <h2>۲. اتصال درس به شناسهٔ ثابت کتاب</h2>
        <p>عنوان درس را عین برنامه وارد کن. برای رشته‌ها یا نسخه‌های متفاوت می‌توانی برای یک کلاس اتصال جدا بگذاری یا نمایش خودکار را غیرفعال کنی.</p>
        <form method="post" action="<?= cl_html($action) ?>" class="book-form">
            <input type="hidden" name="csrf" value="<?= cl_html($csrf) ?>"><input type="hidden" name="year" value="<?= cl_html($editYear) ?>">
            <label>پایه <select name="grade"><?php foreach (CL_BOOK_GRADES as $g=>$label): ?><option value="<?= $g ?>"<?= $g === 7 ? ' selected' : '' ?>><?= $label ?></option><?php endforeach; ?></select></label>
            <label>دامنه <select name="class"><option value="">همهٔ کلاس‌های این پایه (برای هر سال)</option><?php foreach ($classes as $c): ?><option value="<?= $c['id'] ?>"><?= cl_html($c['name']) ?> (فقط همین کلاس و سال)</option><?php endforeach; ?></select></label>
            <label>عنوان درس <input name="subject" required maxlength="100" list="book-subjects"></label>
            <datalist id="book-subjects"><?php foreach (array_unique($subjects) as $subject): ?><option value="<?= cl_html($subject) ?>"></option><?php endforeach; ?></datalist>
            <label>روش <select name="mapping"><option value="link">اتصال به شناسهٔ کتاب</option><option value="manual">فقط انتخاب فایل دستی</option><option value="reset">حذف تنظیم سفارشی</option></select></label>
            <label>شناسهٔ ثابت (مثل <bdi>religion</bdi>) <input name="slug" dir="ltr" maxlength="40" pattern="[a-z0-9][a-z0-9\-]{0,39}"></label>
            <button name="op" value="map">ذخیرهٔ اتصال</button>
        </form>
        <?php if ($bindings): ?><details><summary>اتصال‌های موجود (<?= cl_persian_digits((string)count($bindings)) ?>)</summary><ul>
            <?php foreach ($bindings as $bind): ?><li><?= cl_html((CL_BOOK_GRADES[$bind['grade']] ?? '') . ' · ' . $bind['subject'] . (isset($bind['class']) ? ' · ' . $bind['class'] : '')) ?> ← <bdi><?= cl_html($bind['book'] ?: 'انتخاب دستی') ?></bdi></li><?php endforeach; ?>
        </ul></details><?php endif; ?>
    </section>
    <?php if (!empty(cl_context()['portal']) && $editYear === $activeYear):
        $cache = $s->get('portal','book-cache') ?? [];
        $requested = $s->get('portal','book-request')['token'] ?? '';
        $pending = $requested !== ($cache['token'] ?? '') || empty($cache['done']); ?>
    <section class="card">
        <h2>نسخهٔ محلی کتاب‌های سال جاری</h2>
        <?php $locals=cl_local_editions($editions); ?>
        <h3>مدیریت دانلودها · <?= count($locals) ?> فایل · <?= number_format(array_sum(array_column($locals,'size'))/1048576,1) ?> MiB</h3>
        <p>حذف فقط نسخهٔ ذخیره‌شده روی سرور را پاک می‌کند. تنظیمات درس باقی می‌ماند. برای دریافت دوباره، همگام‌سازی کتاب‌ها را بزنید.</p>
        <?php foreach($locals as $digest=>$local): ?>
        <details class="book-download"><summary><?= cl_html($local['title']) ?> · <bdi><?= number_format($local['size']/1048576,2) ?> MiB</bdi> · مدیریت</summary>
            <form method="post" action="<?= cl_html($action) ?>" class="actions">
                <input type="hidden" name="csrf" value="<?= cl_html($csrf) ?>"><input type="hidden" name="year" value="<?= cl_html($editYear) ?>">
                <input type="hidden" name="digest" value="<?= cl_html($digest) ?>">
                <label><input type="checkbox" required name="confirm" value="yes"> حذف این فایل از سرور را تأیید می‌کنم</label>
                <button name="op" value="remove-local" class="danger">حذف نسخهٔ محلی</button>
            </form>
        </details>
        <?php endforeach; ?>

        <p>کتاب‌های موجود نگه داشته می‌شوند. نسخه‌های جدید و ناموفق از پایگاه رسمی در پس‌زمینه، خارج از زمان کلاس، دریافت می‌شوند.</p>
        <form method="post" action="<?= cl_html($action) ?>" class="actions">
            <input type="hidden" name="csrf" value="<?= cl_html($csrf) ?>">
            <input type="hidden" name="year" value="<?= cl_html($editYear) ?>">
            <button name="op" value="sync-local">همگام‌سازی کتاب‌ها</button>
            <a href="<?= cl_html($action) ?>">به‌روزرسانی وضعیت</a>
        </form>
        <?php if (($cache['blocked']??'')==='disk'): ?><p role="alert">فضای آزاد سرور برای دریافت کتاب کافی نیست.</p><?php endif; ?>
        <p role="status"><?= $pending ? 'در صف یا در حال دریافت' : 'بررسی انجام شد' ?> · فایل محلی: <?= count($locals) ?> · دارای خطا: <?= count($cache['failures']??[]) ?></p>
    </section>
    <?php endif; ?>
    <section class="card" id="edition">
        <h2>۳. نسخهٔ رسمی سال <?= cl_persian_digits($editYear) ?></h2>
        <p>عنوان، کد، پایه و سال را در صفحهٔ رسمی بررسی کن؛ سپس لینک مستقیم PDF را ثبت کن. در صورت تغییر لینک یا کد، همین شناسه را نگه دار. ترجیحاً HTTPS و در صورت دسترسی، SHA-256 معتبر را وارد کن؛ HTTP اصالت محتوا را در مسیر تضمین نمی‌کند.</p>
        <?php if ($editions): ?><ul class="book-editions"><?php foreach ($editions as $id=>$row): ?>
            <li><a href="<?= cl_html(cl_href(['view'=>'textbooks','year'=>$editYear,'book'=>$id])) ?>#edition"><bdi><?= cl_html($id) ?></bdi> · <?= cl_html($row['name'] ?? 'غیرفعال') ?><?= isset($row['code']) ? ' · ' . cl_html($row['code']) : '' ?> ← ویرایش</a> <?php if (!empty($row['detail'])): ?><a href="<?= cl_html($row['detail']) ?>" target="_blank" rel="noreferrer">صفحهٔ رسمی ↗</a><?php endif; ?></li>
        <?php endforeach; ?></ul><?php endif; ?>
        <form method="post" action="<?= cl_html($action) ?>#edition" class="book-form">
            <input type="hidden" name="csrf" value="<?= cl_html($csrf) ?>"><input type="hidden" name="year" value="<?= cl_html($editYear) ?>">
            <label>پایه <select name="grade"><?php foreach (CL_BOOK_GRADES as $g=>$label): ?><option value="<?= $g ?>"<?= $g === (int)($entryGrade ?: 7) ? ' selected' : '' ?>><?= $label ?></option><?php endforeach; ?></select></label>
            <label>شناسهٔ ثابت <input name="slug" dir="ltr" required maxlength="40" value="<?= cl_html($entrySlug) ?>" pattern="[a-z0-9][a-z0-9\-]{0,39}"></label>
            <label>عنوان رسمی <input name="name" required maxlength="105" value="<?= cl_html($entry['name'] ?? '') ?>"></label>
            <label>کد چاپ (رقم انگلیسی) <input name="code" dir="ltr" required maxlength="10" value="<?= cl_html($entry['code'] ?? '') ?>"></label>
            <label class="book-wide">صفحهٔ رسمی (اختیاری) <input type="url" name="detail" dir="ltr" maxlength="1200" value="<?= cl_html($entry['detail'] ?? '') ?>"></label>
            <label class="book-wide">لینک مستقیم PDF در chap.sch.ir <input type="url" name="pdf" dir="ltr" required maxlength="1200" value="<?= cl_html($entry['pdf'] ?? '') ?>"></label>
            <label class="book-wide">SHA-256 مورد اعتماد (اختیاری) <input name="sha256" dir="ltr" maxlength="64" value="<?= cl_html($entry['sha256'] ?? '') ?>"></label>
            <div class="actions book-wide"><button name="op" value="edition">ثبت نسخهٔ بررسی‌شده</button><button name="op" value="probe" class="secondary">آزمون دریافت روی هاست (بدون ذخیره)</button>
                <?php if ($entrySlug !== '' && !empty($entry['pdf'])): ?><button name="op" value="disable" class="secondary" formnovalidate>غیرفعال‌کردن نسخهٔ این سال</button><?php endif; ?>
            </div>
        </form>
        <p class="meta">آزمون، دریافت کامل تا ۶۴ مگابایت را روی همین هاست بررسی می‌کند، نه دسترسی مرورگر. اگر لینک پاسخ نداد، از لینک رسمی دیگری برای همین چاپ یا فایل‌های ذخیره‌شدهٔ کلاس استفاده کن.</p>
    </section>
    <?php endif; ?>
</main></body></html>
