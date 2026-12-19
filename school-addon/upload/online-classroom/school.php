<?php
declare(strict_types=1);

use BaciClassroom\Calendar;

if (!class_exists(Calendar::class, false)) require_once __DIR__ . '/calendar.php';
require_once __DIR__ . '/core.php';

// The school owns these records. The plugin only reads them and never repairs the host's schema.
function cl_current_year(PDO $db): string
{
    $years = $defaults = [];
    $rows = cl_query($db, 'SELECT year_name,status,is_default FROM academic_years', []);
    while ($row = $rows->fetch(PDO::FETCH_ASSOC)) {
        $key = cl_year($row['year_name']);
        if ($key !== '') $years[$key][] = (int)$row['status'];
        if ((int)$row['is_default'] === 1) $defaults[] = $key;
    }
    if (count($defaults) <= 1) {
        // Baci's classes.php opens the school's current year first, not necessarily the default flag.
        // Never open a different year if that selection is inactive or ambiguous.
        $selected = cl_year((string)cl_query($db, 'SELECT key_value FROM settings WHERE key_name=?', ['current_academic_year'])->fetchColumn());
        if (!isset($years[$selected])) $selected = $defaults[0] ?? '';
        if (($years[$selected] ?? []) === [1]) return $selected;
    }
    throw new ClassroomError(409, 'در مدیریت دروس، یک سال تحصیلیِ فعال را به‌عنوان سال جاری مدرسه انتخاب کن.');
}

function cl_class_key(?string $s): string
{
    $s = strtr((string)$s, ['ي'=>'ی', 'ك'=>'ک','۰'=>'0','۱'=>'1','۲'=>'2','۳'=>'3','۴'=>'4','۵'=>'5','۶'=>'6','۷'=>'7','۸'=>'8','۹'=>'9',
        '٠'=>'0','١'=>'1','٢'=>'2','٣'=>'3','٤'=>'4','٥'=>'5','٦'=>'6','٧'=>'7','٨'=>'8','٩'=>'9']);
    return preg_replace('~[\s\p{Z}\x{200C}_/\-]+~u', '', trim($s)) ?? '';
}

function cl_classes(PDO $db, string $year): array
{
    $classes = $keys = [];
    $rows = cl_query($db, 'SELECT id,name,academic_year FROM classes ORDER BY id', []);
    while ($row = $rows->fetch(PDO::FETCH_ASSOC)) {
        $id = cl_id($row['id']);
        $key = cl_class_key($row['name']);
        if (!$id || $key === '' || cl_year($row['academic_year']) !== $year) continue;
        if (array_key_exists($key, $keys)) {
            unset($classes[$keys[$key]]);
            $keys[$key] = 0; // Refuse all ambiguous mappings; other classes remain usable.
            continue;
        }
        $keys[$key] = $id;
        $classes[$id] = ['id'=>$id, 'name'=>trim($row['name']), 'key'=>$key, 'year'=>$year];
    }
    return $classes;
}

/** These are labels only; keep the original school class key for access and reports. */
function cl_class_label(string $name): string
{
    $name = cl_safe_label($name, 100);
    $grades = ['اول'=>1, 'دوم'=>2, 'سوم'=>3, 'چهارم'=>4, 'پنجم'=>5, 'ششم'=>6,
        'هفتم'=>7, 'هشتم'=>8, 'نهم'=>9, 'دهم'=>10, 'یازدهم'=>11, 'دوازدهم'=>12];
    if (preg_match('~^([\p{L}]+)[\s\p{Z}\x{200C}_-]*([0-9۰-۹٠-٩]+)$~uD', $name, $m)) {
        $grade = $grades[cl_class_key($m[1])] ?? null;
        if ($grade !== null) return $grade . '/' . cl_class_key($m[2]);
    }
    if (preg_match('~^([0-9۰-۹٠-٩]{1,2})\s*/\s*([0-9۰-۹٠-٩]+)$~uD', $name, $m)) {
        return cl_class_key($m[1]) . '/' . cl_class_key($m[2]);
    }
    return $name;
}

function cl_school_name(PDO $db): string
{
    return cl_safe_label((string)cl_query($db, 'SELECT key_value FROM settings WHERE key_name=? LIMIT 1', ['school_name'])->fetchColumn(), 150);
}

function cl_day(int $now): DateTimeImmutable
{
    return Calendar::tehran($now);
}

function cl_tehran_clock(int $stamp, bool $withSeconds = false): string
{
    return Calendar::clock($stamp, $withSeconds);
}

function cl_tehran_midnight(int $now): int
{
    return cl_day($now)->modify('tomorrow')->getTimestamp();
}

/** Wall-clock labels, never elapsed time or the host/browser's default timezone. */
function cl_lesson_times(array $lesson): string
{
    $start = $lesson['started'] ?? null;
    $end = $lesson['ended'] ?? null;
    if (!is_int($start) || $start <= 0) return '';
    $label = cl_tehran_clock($start);
    if (is_int($end) && $end >= $start) {
        $label .= ' تا ' . cl_tehran_clock($end);
        if (cl_day($end)->format('Y-m-d') !== cl_day($start)->format('Y-m-d')) $label .= ' (روز بعد)';
    }
    return cl_persian_digits($label);
}

function cl_display_day(string $iso): string
{
    return Calendar::label($iso);
}

function cl_persian_digits(string $value): string
{
    return Calendar::digits($value);
}

const CL_DAYS = Calendar::WEEKDAYS;
const CL_FRIDAY_SLOT = 'friday-test';
const CL_FRIDAY_TITLE = 'آزمایش کلاس مجازی جمعه';
const CL_FRIDAY_HOURS = '۰۰:۰۰ تا پایان جمعه · وقت تهران';

/** A single opt-in civil Friday; settings never create weekly timetable rows. */
function cl_friday_window(array $cfg, int $now): ?array
{
    $plan = $cfg['friday_test'] ?? null;
    if (!is_array($plan) || !is_string($plan['id'] ?? null) || !preg_match('/^[a-f0-9]{32}$/D', $plan['id'])) return null;
    $day = cl_day($now);
    if ($day->format('w') !== '5' || $day->format('Y-m-d') !== ($plan['date'] ?? null)) return null;
    return ['id'=>$plan['id'], 'end'=>cl_tehran_midnight($now), 'label'=>CL_FRIDAY_HOURS,
        'students'=>($plan['students'] ?? false) === true];
}

function cl_schedule_day(string $value): ?int
{
    foreach (CL_DAYS as $n => $day) if (cl_class_key($value) === cl_class_key($day)) return $n;
    return null;
}

function cl_school_account(PDO $db, string $role, int $id, string $year): ?array
{
    if (!$id) return null;
    if ($role === 'student') {
        $row = cl_query($db, 'SELECT first_name,last_name,class_name,academic_year,status FROM students WHERE id=?', [$id])->fetch(PDO::FETCH_ASSOC);
        if (!$row || $row['status'] !== 'active' || cl_year($row['academic_year']) !== $year) return null;
        $name = trim($row['first_name'] . ' ' . $row['last_name']);
        $class = cl_class_key($row['class_name']);
    } elseif ($role === 'teacher') {
        $row = cl_query($db, 'SELECT * FROM teachers WHERE id=?', [$id])->fetch(PDO::FETCH_ASSOC);
        if (!$row || (int)$row['status'] !== 1) return null;
        $name = (string)$row['full_name'];
        // Native school_roles.php adds last_name to older schema snapshots. Do not infer it from full_name.
        $surname = cl_safe_label((string)($row['last_name'] ?? ''), 90);
        $roomName = $surname !== '' ? 'آقای ' . $surname : 'دبیر';
        // Baci v4.40+: teachers and their roles are global. class_schedules owns the year of each allocation.
        if ((int)($row['is_deputy'] ?? 0) === 1) $office = 'deputy';
    } elseif ($role === 'admin') {
        $row = cl_query($db, 'SELECT name,role,permissions,status FROM admins WHERE id=?', [$id])->fetch(PDO::FETCH_ASSOC);
        if (!$row || (int)$row['status'] !== 1) return null;
        $permissions = json_decode((string)($row['permissions'] ?? ''), true);
        if ($row['role'] !== 'super_admin' && (!is_array($permissions) || (!in_array('all', $permissions, true) && !in_array('manage_classes', $permissions, true)))) return null;
        $name = (string)$row['name'];
        $office = 'admin';
    } else {
        return null;
    }
    return ['id'=>$id, 'identity'=>$role . '-' . $id, 'name'=>cl_safe_label($name ?: $role, 90), 'role'=>$role,
        'class'=>$class ?? null, 'office'=>$office ?? null, 'year'=>$year] + (isset($roomName) ? ['room_name'=>$roomName] : []);
}

function cl_safe_label(string $name, int $limit): string
{
    $name = preg_replace('/[\x00-\x1f\x7f\x{202A}-\x{202E}\x{2066}-\x{2069}]+/u', ' ', $name) ?? '';
    preg_match('/^.{0,' . $limit . '}/us', trim($name), $m);
    return $m[0] ?? '';
}

function cl_school_user(PDO $db, array $session, string $year): array
{
    [$role, $id] = cl_session_identity($session);
    return cl_school_account($db, $role, $id, $year)
        ?? throw new ClassroomError(403, 'این حساب برای کلاس آنلاین مجوز فعال ندارد.');
}

/** A visitor with no school account may hold exactly one guest session for one class. */
function cl_request_actor(ClassroomStore $s, array $session, string $year, int $classId): array
{
    try {
        cl_session_identity($session);
    } catch (ClassroomError $error) {
        if ($error->status !== 401) throw $error; // Conflicting school identities stay an error.
        $guest = $session['cl_guest'] ?? null;
        if (is_array($guest) && cl_guest_identity($guest['identity'] ?? '') && (int)($guest['class'] ?? 0) === $classId) {
            return cl_guest_actor($guest);
        }
    }
    return cl_school_user($s->db, $session, $year);
}

function cl_is_super_admin(PDO $db, ?array $actor): bool
{
    return ($actor['role'] ?? null) === 'admin'
        && cl_query($db,'SELECT role FROM admins WHERE id=? AND status=1',[$actor['id']])->fetchColumn() === 'super_admin';
}

function cl_is_staff(array $actor): bool
{
    return ($actor['role'] ?? '') !== 'student' && ($actor['role'] ?? '') !== 'guest';
}

function cl_assigned(array $actor, int $teacher): bool
{
    // teacher 0 marks a bell with no timetable owner (grade/general virtual classes): any teacher may hold it.
    return $actor['office'] !== null || ($actor['role'] === 'teacher' && ($teacher === 0 || $actor['id'] === $teacher));
}

function cl_class_for(PDO $db, array $classes, int $classId, array $actor, bool $friday = false): array
{
    $class = $classes[$classId] ?? null;
    if (!$class || !cl_access_class($db, $class, $actor, $friday)) throw new ClassroomError(403, 'این کلاس برای حساب تو در سال جاری مدرسه در دسترس نیست.');
    return $class;
}

function cl_access_class(PDO $db, array $class, array $actor, bool $friday = false): bool
{
    if (($actor['role'] ?? '') === 'guest') return (int)($actor['guest_class'] ?? 0) === (int)$class['id'];
    if (($class['kind'] ?? '') !== '') {
        // Virtual classes: staff hold them; pupils enter grade-by-grade or as one general school class.
        if ($actor['role'] !== 'student') return cl_is_staff($actor);
        if ($actor['year'] !== $class['year']) return false;
        return $class['kind'] === 'general'
            || ($actor['class'] !== null && cl_grade_number((string)$actor['class']) === $class['grade']);
    }
    if ($actor['role'] === 'student') return $actor['class'] === $class['key'] && $actor['year'] === $class['year'];
    if ($friday || $actor['office']) return true; // The demo only widens visibility for authenticated staff.
    $rows = cl_query($db, 'SELECT class_name,academic_year FROM class_schedules WHERE teacher_id=?', [$actor['id']]);
    while ($slot = $rows->fetch(PDO::FETCH_ASSOC)) if (cl_slot_class($slot, $class)) return true;
    return false;
}

function cl_slot_class(array $slot, array $class): bool
{
    if (cl_year($slot['academic_year']) !== $class['year']) return false;
    // Grade classes gather every pupil of one grade; the general class gathers the whole school.
    if (($class['kind'] ?? '') === 'grade') return cl_grade_number((string)$slot['class_name']) === $class['grade'];
    if (($class['kind'] ?? '') === 'general') return true;
    return cl_class_key($slot['class_name']) === $class['key'];
}

/** Grade number (1..12) inferred from a school class name; null when the name names no grade. */
function cl_grade_number(string $name): ?int
{
    // Longest words first: «یازدهم» contains «دهم», «دوازدهم» contains it too.
    static $grades = ['دوازدهم'=>12, 'یازدهم'=>11, 'دهم'=>10, 'نهم'=>9, 'هشتم'=>8, 'هفتم'=>7,
        'ششم'=>6, 'پنجم'=>5, 'چهارم'=>4, 'سوم'=>3, 'دوم'=>2, 'اول'=>1];
    $flat = cl_class_key($name);
    foreach ($grades as $word => $grade) if (str_contains($flat, $word)) return $grade;
    // Numeric forms keep their separators («7/1» is grade 7, not the ambiguous key «71»).
    $ascii = strtr($name, ['۰'=>'0', '۱'=>'1', '۲'=>'2', '۳'=>'3', '۴'=>'4', '۵'=>'5', '۶'=>'6', '۷'=>'7', '۸'=>'8', '۹'=>'9',
        '٠'=>'0', '١'=>'1', '٢'=>'2', '٣'=>'3', '٤'=>'4', '٥'=>'5', '٦'=>'6', '٧'=>'7', '٨'=>'8', '٩'=>'9']);
    return preg_match('~(?:^|[^0-9])(1[0-2]|[1-9])(?:[^0-9]|$)~', $ascii, $parts) ? (int)$parts[1] : null;
}

/** Grade words for virtual class labels, matching cl_class_label's vocabulary. */
function cl_grade_word(int $grade): string
{
    static $words = [1=>'اول', 2=>'دوم', 3=>'سوم', 4=>'چهارم', 5=>'پنجم', 6=>'ششم',
        7=>'هفتم', 8=>'هشتم', 9=>'نهم', 10=>'دهم', 11=>'یازدهم', 12=>'دوازدهم'];
    return $words[$grade] ?? '';
}

/** Virtual class ids sit in a reserved band: never collide with school classes, always valid for
 *  cl_id()/cl_room_class() (positive, ≤ 2147483647). Grade 1..12 → base+grade; general → base+20. */
const CL_XCLASS_BASE = 2000000000;

function cl_xclass_id(string $kind, int $grade = 0): int
{
    return CL_XCLASS_BASE + ($kind === 'general' ? 20 : $grade);
}

function cl_xclass_label(string $kind, int $grade = 0): string
{
    return $kind === 'general' ? 'کلاس کلی' : 'کلاس پایه‌ای ' . cl_grade_word($grade);
}

function cl_virtual_class_row(array $record): array
{
    $id = cl_id($record['id'] ?? 0);
    $kind = ($record['kind'] ?? '') === 'general' ? 'general' : (($record['kind'] ?? '') === 'grade' ? 'grade' : '');
    if (!$id || $kind === '') return [];
    return ['id'=>$id, 'name'=>cl_safe_label((string)($record['name'] ?? ''), 100), 'key'=>(string)($record['key'] ?? ''),
        'year'=>cl_year((string)($record['year'] ?? '')), 'kind'=>$kind,
        'grade'=>$kind === 'grade' ? cl_id($record['grade'] ?? 0) : null];
}

/** Virtual classes live only in the plugin store; the host schema is never altered. */
function cl_virtual_classes(ClassroomStore $s, array $cfg, string $year): array
{
    $out = [];
    foreach ($s->scan('xclass') as $record) {
        if (!is_array($record) || cl_year((string)($record['year'] ?? '')) !== $year) continue;
        $kind = $record['kind'] ?? '';
        if ($kind === 'grade' && ($cfg['grade_classes'] ?? false) !== true) continue;
        if ($kind === 'general' && ($cfg['general_class'] ?? false) !== true) continue;
        $row = cl_virtual_class_row($record);
        if ($row) $out[$row['id']] = $row;
    }
    return $out;
}

function cl_all_classes(ClassroomStore $s, array $cfg, PDO $db, string $year): array
{
    return cl_classes($db, $year) + cl_virtual_classes($s, $cfg, $year);
}

/** Idempotent creation: one class per (kind, grade) and year; repeated creates refresh the record. */
function cl_create_xclass(ClassroomStore $s, array $cfg, string $year, string $kind, int $grade, array $actor): array
{
    if (!cl_is_staff($actor)) throw new ClassroomError(403, 'ایجاد کلاس پایه‌ای یا کلی فقط برای دبیر یا مسئول مجاز است.');
    if ($kind === 'general' && ($cfg['general_class'] ?? false) !== true)
        throw new ClassroomError(409, '«ورود به صورت کلی» در تنظیمات افزونه فعال نیست.');
    if ($kind === 'grade' && ($cfg['grade_classes'] ?? false) !== true)
        throw new ClassroomError(409, '«فعالسازی برگزاری کلاس پایه ای» در تنظیمات افزونه فعال نیست.');
    if ($kind === 'grade' && ($grade < 1 || $grade > 12)) throw new ClassroomError(400, 'پایهٔ تحصیلی کلاس پایه‌ای معتبر نیست.');
    if ($kind !== 'grade' && $kind !== 'general') throw new ClassroomError(400, 'نوع کلاس مجاز نیست.');
    $id = cl_xclass_id($kind, $grade);
    $record = ['id'=>$id, 'name'=>cl_xclass_label($kind, $grade), 'key'=>$kind === 'general' ? 'general' : 'grade-' . $grade,
        'year'=>$year, 'kind'=>$kind, 'grade'=>$kind === 'grade' ? $grade : null,
        'created_by'=>(int)($actor['id'] ?? 0), 'created_at'=>time()];
    $s->put('xclass', (string)$id, $record);
    return cl_virtual_class_row($record);
}

function cl_guest_identity(mixed $value): bool
{
    return is_string($value) && preg_match('/^guest-[1-9][0-9]{0,5}$/D', $value) === 1;
}

function cl_guest_actor(array $guest): array
{
    return ['id'=>(int)substr((string)$guest['identity'], 6), 'identity'=>(string)$guest['identity'], 'name'=>'کاربر مهمان',
        'role'=>'guest', 'class'=>null, 'office'=>null, 'guest_class'=>(int)($guest['class'] ?? 0), 'year'=>''];
}

/** A guest link token opens exactly one live class, directly and without any school account. */
function cl_guest_login(ClassroomStore $s, array $cfg, int $classId, string $token): array
{
    if (!is_string($token) || !preg_match('/^[a-f0-9]{32}$/D', $token))
        throw new ClassroomError(403, 'لینک ورود کاربر مهمان معتبر نیست.');
    $lesson = cl_active($s, $classId);
    if (!$lesson || !hash_equals((string)($lesson['guest']['token'] ?? ''), $token))
        throw new ClassroomError(403, 'لینک ورود کاربر مهمان معتبر نیست.');
    if (!in_array($lesson['phase'], ['starting', 'live', 'waiting-teacher'], true))
        throw new ClassroomError(409, 'کلاس هم‌اکنون برقرار نیست.');
    $guest = $_SESSION['cl_guest'] ?? null;
    if (!is_array($guest) || (int)($guest['class'] ?? 0) !== $classId || !cl_guest_identity($guest['identity'] ?? '')) {
        $guest = ['class'=>$classId, 'identity'=>'guest-' . cl_class_lock($s, $cfg, $classId, static function () use ($s): int {
            $n = (int)(($s->get('meta', 'guest_seq') ?? [])['seq'] ?? 0) + 1;
            if ($n > 999999) $n = 1;
            $s->put('meta', 'guest_seq', ['seq'=>$n]);
            return $n;
        })];
        $_SESSION['cl_guest'] = $guest;
    }
    return cl_guest_actor($guest);
}

function cl_period_key(string $label): string
{
    if (empty($GLOBALS['MTAG_PLUGIN_CONTEXT']['portal'])) {
        return preg_match('/\A(?:زنگ)?0*([1-4])\z/u', cl_class_key($label), $parts) ? $parts[1] : '';
    }
    $key = preg_replace('/^(?:زنگ|ساعت)/u', '', cl_class_key($label));
    $words = ['اول','دوم','سوم','چهارم','پنجم','ششم','هفتم','هشتم','نهم','دهم','یازدهم','دوازدهم'];
    $index = array_search($key, $words, true);
    if ($index !== false) return (string)($index + 1);
    return preg_match('/\A0*([1-9]|1[0-2])\z/u', $key, $parts) ? $parts[1] : '';
}

/** The weekly timetable maps the numbered bell to a class; its hours come from the plugin. */
// Fixed reviewable choices; anything else falls back to the documented default.
const CL_GRACE_OPTIONS = [0, 5, 15, 20];
const CL_GRACE_DEFAULT = 5;

function cl_grace_minutes(array $cfg): int
{
    $value = $cfg['bell_grace_minutes'] ?? CL_GRACE_DEFAULT;
    // No ext-ctype dependency: school hosts are not guaranteed to ship every extension.
    $minutes = is_int($value) || (is_string($value) && preg_match('/^[0-9]{1,3}$/D', $value)) ? (int)$value : -1;
    return in_array($minutes, CL_GRACE_OPTIONS, true) ? $minutes : CL_GRACE_DEFAULT;
}

function cl_bell_window(array $hours, string $period, int $now): ?array
{
    $pair = $hours[cl_period_key($period)] ?? null;
    if ($pair === null) return null;
    $day = cl_day($now);
    $stamp = static fn(string $time): int => $day->setTime((int)substr($time, 0, 2), (int)substr($time, 3, 2))->getTimestamp();
    return ['start'=>$stamp($pair['start']), 'end'=>$stamp($pair['end']), 'label'=>$pair['start'] . ' تا ' . $pair['end']];
}

/** The verdict for opening a live (or repeat) bell, including the configured grace minutes. */
function cl_bell_open_check(array $hours, string $period, int $now, int $grace): ?array
{
    $window = cl_bell_window($hours, $period, $now);
    if ($window === null) return null;
    // A live start may run past the timetable end only by the grace the school chose.
    // Deadline-based expiries stay untouched; this only widens the start gate.
    $window['open_end'] = $window['end'] + max(0, $grace) * 60;
    return $window;
}

function cl_bell_grace_label(int $grace): string
{
    return $grace > 0 ? ' (یا تا ' . $grace . ' دقیقه پس از پایان)' : '';
}

function cl_schedule_rows(PDO $db): PDOStatement
{
    return cl_query($db, 'SELECT cs.id,cs.academic_year,cs.class_name,cs.day_of_week,cs.period_num,cs.subject_name,cs.teacher_id,
        t.id AS assigned_id,t.full_name AS assigned_name FROM class_schedules cs
        LEFT JOIN teachers t ON t.id=cs.teacher_id AND t.status=1 ORDER BY cs.id', []);
}

function cl_slots_for_date(PDO $db, array $class, int $now, ?array $prefetched=null): array
{
    $rows = $prefetched ?? cl_schedule_rows($db);
    $day = (int)cl_day($now)->format('w');
    $periods = [];
    if ($rows instanceof PDOStatement) $rows->setFetchMode(PDO::FETCH_ASSOC);
    foreach ($rows as $slot) {
        if (!cl_slot_class($slot, $class) || cl_schedule_day($slot['day_of_week']) !== $day) continue;
        $number = cl_period_key($slot['period_num']);
        if ($number !== '' && cl_id($slot['id'])) $periods[$number][] = $slot;
    }
    ksort($periods, SORT_NUMERIC);
    $slots = [];
    // classes.php groups its cells by the native class key and the stored year/day/period.
    $cell = static fn($row) => [$row['academic_year'], preg_replace('/[\s\-\/_]+/', '', trim($row['class_name'])), $row['day_of_week'], $row['period_num']];
    foreach ($periods as $group) {
        $shared = count($group) === 2;
        if (count($group) > 2 || ($shared && ($cell($group[0]) !== $cell($group[1])
            || [$group[0]['teacher_id'], trim($group[0]['subject_name'])] === [$group[1]['teacher_id'], trim($group[1]['subject_name'])]))) continue;
        // Baci stores both alternatives but no week parity. Keep both rows in the same bell;
        // require manual selection even if only one teacher is active/eligible for this viewer.
        foreach ($group as $row) {
            $id = cl_id($row['id']);
            $teacher = cl_id($row['assigned_id']);
            $subject = cl_safe_label($row['subject_name'], 100);
            if ($teacher && $subject !== '') $slots[$id] = ['id'=>$id, 'teacher'=>$teacher, 'subject'=>$subject,
                'teacher_name'=>cl_safe_label((string)$row['assigned_name'], 90), 'period'=>cl_safe_label($row['period_num'], 50), 'shared'=>$shared];
        }
    }
    return $slots;
}

function cl_today_slots(PDO $db, array $class, array $actor, int $now): array
{
    return array_filter(cl_slots_for_date($db, $class, $now), static fn($info) => cl_assigned($actor, $info['teacher']));
}

function cl_get_slot(PDO $db, array $class, int $slotId, int $now): ?array
{
    return cl_slots_for_date($db, $class, $now)[$slotId] ?? null;
}

function cl_roster_rows(PDO $db, array $class, ?array $studentIds = null): Generator
{
    if ($studentIds === []) return;
    $params = $studentIds ?? [];
    $where = $params ? ' AND id IN (' . implode(',', array_fill(0, count($params), '?')) . ')' : '';
    $rows = cl_query($db, 'SELECT id,first_name,last_name,class_name,academic_year FROM students WHERE status=?' . $where . ' ORDER BY last_name,first_name,id', ['active', ...$params]);
    while ($row = $rows->fetch(PDO::FETCH_ASSOC)) {
        if (cl_slot_class($row, $class) && ($id = cl_id($row['id']))) yield $id => $row;
    }
}

function cl_roster(PDO $db, array $class, ?array $studentIds = null): array
{
    $roster = [];
    foreach (cl_roster_rows($db, $class, $studentIds) as $id=>$row) {
        $roster['student-' . $id] = cl_safe_label($row['first_name'] . ' ' . $row['last_name'], 90);
    }
    return $roster;
}

function cl_photo_relative(mixed $value): ?string
{
    if (!is_string($value) || !preg_match('~^/?uploads/photos/([^/\\\\]{1,235}\.(?:jpe?g|png|webp))$~iuD', trim($value), $m)
        || preg_match('~[\p{C}?#%:]~u', $m[1])) return null;
    return 'uploads/photos/' . $m[1];
}

function cl_photo_paths(PDO $db, array $ids): array
{
    if (!$ids) return [];
    try {
        $params = implode(',', array_fill(0, count($ids), '?'));
        return cl_query($db, "SELECT id,photo_url FROM students WHERE id IN ($params)", $ids)->fetchAll(PDO::FETCH_KEY_PAIR);
    } catch (PDOException $error) { return []; } // Optional native photo field; its absence cannot interrupt a lesson.
}

/** Count alike surnames across the class, including absent pupils. Return only admitted pupils' cards. */
function cl_class_profiles(PDO $db, array $class, array $seen): array
{
    $counts = $present = [];
    $guests = array_filter(array_keys($seen), static fn($id) => cl_guest_identity($id));
    if (!array_filter(array_keys($seen), static fn($id) => cl_media_identity($id, true)) && !$guests) return [];
    foreach (cl_roster_rows($db, $class) as $id=>$row) {
        $surname = cl_safe_label((string)$row['last_name'], 90);
        $key = strtolower(cl_class_key($surname));
        if ($key !== '') $counts[$key] = ($counts[$key] ?? 0) + 1;
        if (!isset($seen['student-' . $id])) continue;
        $given = cl_safe_label((string)$row['first_name'], 90);
        preg_match('/\p{L}\p{M}*/u', $given, $initial);
        $present[$id] = [$key, $surname, $initial[0] ?? ''];
    }
    $photos = cl_photo_paths($db, array_keys($present));
    $cards = [];
    foreach ($present as $id=>[$key,$surname,$initial]) {
        $name = ($counts[$key] ?? 0) > 1 && $initial !== '' ? $initial . "\u{200C}" . $surname : $surname;
        $cards['student-' . $id] = ['name'=>$name !== '' ? $name : 'دانش‌آموز', 'photo'=>cl_photo_relative($photos[$id] ?? null) !== null];
    }
    foreach ($guests as $id) $cards[$id] = ['name'=>'کاربر مهمان', 'photo'=>false];
    return $cards;
}

/** Use the school's local photo only; do not return its path (which may contain a national ID). */
function cl_read_photo(string $root, mixed $source): ?array
{
    $relative = cl_photo_relative($source);
    if ($relative === null || $root === '' || ($base = realpath($root)) === false) return null;
    $path = $base . '/' . $relative;
    if (realpath($path) !== $path || !is_file($path)) return null;
    $raw = @file_get_contents($path, false, null, 0, 2 * 1024 * 1024 + 1);
    if ($raw === false || strlen($raw) > 2 * 1024 * 1024) return null;
    $image = @getimagesizefromstring($raw);
    if (!$image || !in_array($image['mime'], ['image/jpeg','image/png','image/webp'], true) || $image[0] * $image[1] > 12_000_000) return null;
    return ['mime'=>$image['mime'], 'raw'=>$raw];
}
