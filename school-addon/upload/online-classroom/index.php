<?php
declare(strict_types=1);
require_once __DIR__ . '/activity.php';
require_once __DIR__ . '/reports.php';

cl_headers();
header('Content-Type: text/html; charset=UTF-8');
$actor = $errorMessage = $class = $reports = $friday = null;
$classes = $choices = [];
$connect = $year = $schoolName = $classLabel = '';
$now = time();
$view = $_GET['view'] ?? 'classes';
$liteRoute = $view === 'lite';
if ($liteRoute) $view = 'classes'; // Old lesson links now return to the standard classroom path.
$bellDate = cl_day($now)->format('Y-m-d');
try {
    $cfg = cl_config();
    $s = cl_store();
    if ($view === 'textbooks') {
        require __DIR__ . '/textbooks-view.php';
        return;
    }
    if ($view === 'recordings') {
        require __DIR__ . '/recordings-view.php';
        return;
    }
    if ($view === 'reports') {
        try { $year = cl_current_year($s->db); } catch (ClassroomError $ignored) {} // Historical reports remain readable by authorized staff.
        $actor = cl_school_user($s->db, $_SESSION ?? [], $year);
        $reports = cl_reports($s, $actor);
    } else {
        $year = cl_current_year($s->db);
        if (($_SERVER['REQUEST_METHOD'] ?? '') === 'POST' && ($_POST['action'] ?? '') === 'create-xclass') {
            // Plain POST form: the page's CSP is script-src 'self', so class creation is server-side.
            if (!hash_equals(cl_context()['csrf'], (string)($_POST['csrf'] ?? ''))) {
                throw new ClassroomError(403, 'نشست صفحه معتبر نیست؛ صفحه را دوباره باز کن.');
            }
            $creator = cl_school_user($s->db, $_SESSION ?? [], $year);
            $created = cl_create_xclass($s, $cfg, $year, ($_POST['kind'] ?? '') === 'general' ? 'general' : 'grade',
                cl_id($_POST['grade'] ?? 0), $creator);
            header('Location: ' . cl_href(['class'=>$created['id']]), true, 303);
            return;
        }
        if (isset($_GET['guest'], $_GET['class'])) {
            // A guest link opens the room directly: no login and no intermediate page.
            $actor = cl_guest_login($s, $cfg, cl_id($_GET['class']), (string)$_GET['guest']);
        } else {
            $actor = cl_request_actor($s, $_SESSION ?? [], $year, cl_id($_GET['class'] ?? 0));
        }
        $friday = cl_is_staff($actor) && cl_friday_window($cfg, $now) !== null;
        $classes = array_filter(cl_all_classes($s, $cfg, $s->db, $year), static fn($c) => cl_access_class($s->db, $c, $actor, $friday));
        if (isset($_GET['class'])) $class = $classes[cl_id($_GET['class'])] ?? throw new ClassroomError(403, 'این کلاس برای حساب تو در دسترس نیست.');
        if ($liteRoute) {
            // Retire old lesson URLs to the canonical room (or ordinary class list), never a snapshot page.
            if ($class === null && count($classes) === 1) $class = reset($classes);
            $target = $class !== null ? ['class'=>$class['id']] : ['view'=>'classes'];
            header('Location: ' . cl_href($target), true, 303);
            return;
        }
        if (!isset($_GET['view']) && $class === null && count($classes) === 1) {
            // Use the real class URL as the canonical address of the waiting page.
            header('Location: ' . cl_href(['class'=>array_key_first($classes)]), true, 303);
            return;
        }
        if ($class !== null && cl_is_staff($actor)) {
            $choices = cl_staff_schedule($s, $cfg, $class, $actor, $now)['choices'];
        }
    }
    if ($class !== null) {
        $schoolName = cl_school_name($s->db);
        $classLabel = cl_class_label($class['name']);
        $connect = $cfg['api_url'] . ' ' . $cfg['signal_url'];
    }
} catch (ClassroomError $error) {
    http_response_code($error->status);
    $errorMessage = $error->getMessage();
} catch (Throwable $error) {
    http_response_code(503);
    error_log('School classroom: page failed (' . get_class($error) . ')');
    $errorMessage = 'ساختار سال تحصیلی، برنامهٔ هفتگی یا تنظیمات هاست در دسترس نیست.';
} finally {
    if (session_status() === PHP_SESSION_ACTIVE) session_write_close();
}
header("Content-Security-Policy: default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; img-src 'self' blob: data:; font-src 'self' blob: data:; worker-src 'self'; media-src 'self' blob:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; connect-src 'self' " . $connect);
$staff = $actor !== null && cl_is_staff($actor);
$bookAdmin = $staff && $errorMessage === null && cl_is_super_admin($s->db,$actor);
$actorLabel = match ($actor['office'] ?? $actor['role'] ?? '') {
    'student'=>'دانش‌آموز', 'teacher'=>'دبیر', 'deputy'=>'معاون / ناظم', 'admin'=>'مدیر', default=>'',
};
$panel = match ($actor['office'] ?? $actor['role'] ?? '') {
    'student'=>'student-panel.php', 'teacher'=>'teacher-panel.php', 'deputy'=>'deputy-panel.php', 'admin'=>'index.php?view=dashboard', default=>'index.php?view=login',
};
$roomPage = $class !== null && $errorMessage === null;
if ($roomPage) cl_headers(true, ($staff && ($cfg['screen_share'] ?? false) === true) || cl_pupil_screen_enabled($cfg), ($cfg['camera_share'] ?? false) === true);
$pageTitle = $roomPage ? trim($schoolName . ' ' . $classLabel)
    : ($reports !== null ? 'حضور و غیاب کلاس مجازی' : 'کلاس مجازی');
?>
<!doctype html>
<html lang="fa" dir="rtl">
<head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title><?= cl_html($pageTitle) ?><?= $roomPage ? '' : ' | مدرسه' ?></title>
    <link rel="stylesheet" href="<?= cl_html(cl_asset('classroom.css')) ?>">
    <?php if ($roomPage): ?>
    <?php if ($staff && !empty(cl_context()['portal'])): ?>
    <link rel="preload" as="script" href="<?= cl_html(cl_asset('livekit-client.umd.js')) ?>">
    <?php endif; ?>
    <script defer src="<?= cl_html(cl_asset('classroom-entry.js')) ?>"></script>
    <script defer src="<?= cl_html(cl_asset('board.js')) ?>"></script>
    <script defer src="<?= cl_html(cl_asset('room-attention.js')) ?>"></script>
    <script defer src="<?= cl_html(cl_asset('classroom.js')) ?>"></script>
    <?php endif; ?>
</head>
<body>
<main class="school-main<?= $roomPage ? ' room-main' : '' ?>">
    <?php if (!$roomPage): ?>
    <header class="banner">
        <nav aria-label="مسیرهای مدرسه">
            <a href="<?= cl_html(cl_site_href($panel)) ?>">بازگشت به پنل</a>
            <?php if ($actor): ?><a href="<?= cl_html(cl_href(['view'=>'classes'])) ?>">کلاس مجازی</a><?php endif; ?>
            <?php if ($staff): ?><a href="<?= cl_html(cl_href(['view'=>'reports'])) ?>">حضور و غیاب کلاس مجازی</a><?php endif; ?>
            <?php if ($bookAdmin): ?><a href="<?= cl_html(cl_href(['view'=>'textbooks'])) ?>">کتاب‌های درسی</a><?php endif; ?>
        </nav>
        <p class="eyebrow">مدرسه · یادگیری آنلاین</p>
        <h1><?= cl_html($pageTitle) ?></h1>
        <?php if ($actor): ?><p class="byline"><?= cl_html($actor['name'] . ' · ' . $actorLabel . ($year !== '' ? ' · سال ' . cl_persian_digits($year) : '')) ?></p><?php endif; ?>
    </header>
    <?php endif; ?>
    <?php if ($errorMessage !== null): ?>
        <section class="card"><p role="alert"><?= cl_html($errorMessage) ?></p>
        <?php if ($actor === null): ?><a href="<?= cl_html(cl_site_href('admin-login.php?tab=teacher')) ?>">ورود دبیر یا مدیر</a><?php endif; ?></section>
    <?php elseif ($reports !== null): cl_render_reports($reports); ?>
    <?php elseif ($class === null): ?>
        <section class="card">
            <h2>کلاس‌های سال جاری مدرسه</h2>
            <p class="meta"><time datetime="<?= cl_html($bellDate) ?>"><?= cl_html(cl_display_day($bellDate)) ?></time> · وقت تهران</p>
            <?php if ($friday): ?><p role="status">آزمایش جمعه تا نیمه‌شب تهران فعال است. کلاس را انتخاب کن؛ <?= (cl_friday_window($cfg, $now)['students'] ?? false) ? 'دانش‌آموزانِ همان کلاس پس از اتصال دبیر اجازهٔ ورود دارند.' : 'جلسه فقط برای دبیران و مسئولان مجاز است.' ?> آزمایش گزارش رسمی یا اعلان ندارد.</p><?php endif; ?>
            <?php if (!$classes): ?><p>برای این حساب در سال جاری کلاس قابل دسترسی نیست. عضویت یا برنامهٔ هفتگی را بررسی کن.</p><?php endif; ?>
            <?php if ($staff && (($cfg['grade_classes'] ?? false) === true || ($cfg['general_class'] ?? false) === true)): ?>
            <form class="class-create" method="post" action="<?= cl_html(cl_href(['view'=>'classes'])) ?>">
                <input type="hidden" name="action" value="create-xclass">
                <input type="hidden" name="csrf" value="<?= cl_html(cl_context()['csrf']) ?>">
                <?php if (($cfg['grade_classes'] ?? false) === true): ?>
                <label>کلاس پایه‌ای (هر پایه جداگانه)
                    <select name="grade">
                        <option value="1">اول</option><option value="2">دوم</option><option value="3">سوم</option>
                        <option value="4">چهارم</option><option value="5">پنجم</option><option value="6">ششم</option>
                        <option value="7">هفتم</option><option value="8">هشتم</option><option value="9">نهم</option>
                        <option value="10">دهم</option><option value="11">یازدهم</option><option value="12">دوازدهم</option>
                    </select>
                </label>
                <button type="submit" name="kind" value="grade">ایجاد کلاس پایه‌ای</button>
                <?php endif; ?>
                <?php if (($cfg['general_class'] ?? false) === true): ?>
                <button type="submit" name="kind" value="general">ایجاد کلاس کلی</button>
                <?php endif; ?>
            </form>
            <?php endif; ?>
            <div class="class-grid">
            <?php foreach ($classes as $c): ?><a class="class-link" href="<?= cl_html(cl_href(['class'=>$c['id']])) ?>"><strong><?= cl_html($c['name']) ?></strong><small><?= $staff ? 'برنامه و اتاق کلاس' : 'ورود به اتاق انتظار' ?></small></a><?php endforeach; ?>
            </div>
        </section>
    <?php else: ?>
        <?php require __DIR__ . '/room-view.php'; ?>
    <?php endif; ?>
</main>
</body>
</html>
