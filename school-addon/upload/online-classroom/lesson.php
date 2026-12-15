<?php
declare(strict_types=1);
require_once __DIR__ . '/school.php';
require_once __DIR__ . '/store.php';
require_once __DIR__ . '/quality.php';
require_once __DIR__ . '/recording.php';
require_once __DIR__ . '/notifications.php';
require_once __DIR__ . '/textbooks.php';

const CL_SAMPLE_TTL = 11;
const CL_SAMPLE_INTERVAL = 3;
const CL_START_SAMPLE_INTERVAL = 1;
const CL_PULSE_TTL = 12;
const CL_LISTENER_CEILING = 30;
const CL_PULSE_WRITE = 3;
const CL_START_SECONDS = 32;
const CL_MAX_LESSON_SECONDS = 7200;
const CL_REPEAT_PREFIX = 'repeat-';
// A brief teacher outage (metered, mobile CGNAT) must not drop the whole class. The bell stays
// open for pupils, the board and its ink stay readable, and recording keeps running.
const CL_TEACHER_GRACE = 300;      // 5 min: pupils are put out and the film is cut here, only here.
const CL_TEACHER_ABANDON = 900;    // 15 min: the bell ends and the film is handed to the bot.
const CL_TEACHER_BOARD_KEEP = 1200; // 20 min: board, book and class scratch data are purged.

function cl_board_wire(array $input): bool
{
    return in_array($input['wire'] ?? null, [1, '1'], true); // JSON and multipart, respectively.
}

function cl_room_class(array $cfg, string $room): int
{
    return preg_match('/^' . preg_quote($cfg['room_prefix'], '/') . '-v[34]-c([1-9][0-9]{0,9})-[a-f0-9]{24}$/D', $room, $m) ? cl_id($m[1]) : 0;
}

function cl_class_lock(ClassroomStore $s, array $cfg, int $id, callable $work): mixed
{
    return cl_room_lock($s->db, $cfg['room_prefix'] . ':class:' . $id, $work);
}

function cl_lesson_id(array $class, string $period, string $date): string
{
    // A weekly reimport can replace row IDs; it cannot create a second occurrence of today's same bell.
    return substr(hash('sha256', $class['id'] . ':' . $class['year'] . ':' . $date . ':' . cl_period_key($period)), 0, 32);
}

function cl_active(ClassroomStore $s, int $id): ?array
{
    $index = $s->get('active', (string)$id);
    if (!$index) return null;
    return $s->get('lesson', $index['id']) ?? throw new LogicException('Missing active lesson');
}

function cl_epoch(array $lesson): ?string
{
    return $lesson['room'] === null ? null : substr($lesson['room'], -24);
}

function cl_match_transport(array $lesson, array $input): bool
{
    return $lesson['room'] !== null && ($input['lesson'] ?? null) === $lesson['id'] && ($input['epoch'] ?? null) === cl_epoch($lesson);
}

function cl_is_friday_test(array $lesson): bool
{
    return isset($lesson['test']);
}

function cl_lesson_expired(array $cfg, array $lesson, int $now): bool
{
    if ($now >= $lesson['deadline'] || $lesson['date'] !== cl_day($now)->format('Y-m-d')) return true;
    if (!cl_is_friday_test($lesson)) return false;
    $grant = cl_friday_window($cfg, $now);
    return ($grant['id'] ?? null) !== $lesson['test'] || $grant['students'] !== (($lesson['test_students'] ?? false) === true);
}

function cl_lesson_teacher(array $lesson, array $actor): bool
{
    return $actor['role'] === 'teacher' && ($actor['id'] ?? null) === ($lesson['teacher'] ?? 0);
}

function cl_can_lesson(array $lesson, array $actor): bool
{
    if (cl_is_friday_test($lesson)) {
        return cl_is_staff($actor) || (($lesson['test_students'] ?? false) === true
            && $actor['year'] === $lesson['year'] && $actor['class'] === cl_class_key($lesson['class_name']));
    }
    return !cl_is_staff($actor) || cl_assigned($actor, $lesson['teacher']);
}

function cl_has_staff(array $lesson, int $now): bool
{
    return (bool)array_filter($lesson['staff'], static fn($sid, $who) => ($lesson['pulses'][$who]['sid'] ?? null) === $sid
        && $lesson['pulses'][$who]['at'] >= $now - CL_PULSE_TTL, ARRAY_FILTER_USE_BOTH);
}

/** True while a verified supervisor is still connected; the outage clock is stamped on the way out. */
function cl_teacher_outage(array $lesson, int $now): ?int
{
    return isset($lesson['outage_since']) && is_int($lesson['outage_since']) ? $lesson['outage_since'] : null;
}

/** Seconds the room has been without its teacher, or null when someone is present. */
function cl_outage_age(array $lesson, int $now): ?int
{
    $since = cl_teacher_outage($lesson, $now);
    return $since === null ? null : max(0, $now - $since);
}

/** The bell is still open for pupils while the outage is shorter than the grace. */
function cl_teacher_grace_open(array $lesson, int $now): bool
{
    $age = cl_outage_age($lesson, $now);
    return $age === null || $age < CL_TEACHER_GRACE;
}

/** Pupils may only be admitted while a supervisor is present or still inside the grace. */
function cl_pupils_allowed(array $lesson, int $now): bool
{
    return cl_has_staff($lesson, $now) || cl_teacher_grace_open($lesson, $now);
}

function cl_lesson_live(array $lesson, int $now): bool
{
    // A teacher outage inside the grace keeps the bell live: pupils stay, the board stays
    // readable and the film keeps running. Past the grace the bell is no longer live to them.
    // The sample clock is deliberately not part of this test. It only marks when attendance was
    // last credited, and a pupil tab in the background polls every twelve seconds - longer than the
    // sample TTL - so requiring a fresh sample threw whole classes to the waiting page whenever a
    // tab slept or a teacher's link dropped and nobody happened to be sampling. A pulsing
    // supervisor, or the outage grace, is what makes a bell live.
    return $lesson['phase'] === 'live' && $now < $lesson['deadline']
        && $lesson['date'] === cl_day($now)->format('Y-m-d')
        && (cl_has_staff($lesson, $now) || cl_teacher_grace_open($lesson, $now));
}

function cl_sid(mixed $sid): bool
{
    return is_string($sid) && preg_match('/^[A-Za-z0-9_-]{4,72}$/D', $sid) === 1;
}

// The portal may delegate listener liveness to the single room sample. This
// never creates a session, extends a supervisor pulse or invents browser activity.
function cl_room_listener(array $lesson, string $id): bool
{
    return str_starts_with($id, 'student-') && $lesson['phase'] === 'live'
        && !isset($lesson['outage_since']) && empty($lesson['media_pending'])
        && ($lesson['screen']['identity'] ?? null) !== $id
        && !cl_access_enabled($lesson,'mic',$id) && !cl_access_enabled($lesson,'camera',$id)
        && !cl_access_enabled($lesson,'board',$id);
}

function cl_sampled_listener(array $lesson, string $id, int $now): bool
{
    $pulse = $lesson['pulses'][$id] ?? null;
    return isset($pulse['room_epoch']) && $pulse['room_epoch'] === cl_epoch($lesson)
        && $pulse['at'] >= $now - CL_LISTENER_CEILING && $lesson['sample'] >= $now - CL_SAMPLE_TTL
        && $lesson['sample'] >= $pulse['at'] && ($lesson['seen'][$id] ?? null) === $pulse['sid']
        && cl_room_listener($lesson,$id) && cl_has_staff($lesson,$now);
}

function cl_entered(array $lesson, array $actor, mixed $sid, int $now): bool
{
    $id = $actor['identity'];
    return cl_sid($sid) && ($lesson['seen'][$id] ?? null) === $sid && ($lesson['pulses'][$id]['sid'] ?? null) === $sid
        && (($lesson['pulses'][$id]['at'] ?? 0) >= $now - CL_PULSE_TTL || cl_sampled_listener($lesson,$id,$now));
}

/** One presenter per live transport. The timetable teacher has priority over the opener. */
function cl_board_presenter(array $lesson, int $now): ?string
{
    if (($lesson['phase'] ?? null) !== 'live') return null;
    $staff = $lesson['staff']; // Reconciled with eligible school accounts and the SFU, not supplied by the browser.
    $present = static fn(string $who): bool => isset($staff[$who]) && cl_staff_identity($who)
        && cl_entered($lesson, ['identity'=>$who], $staff[$who], $now);
    foreach (['teacher-' . ($lesson['teacher'] ?? 0), $lesson['board_host'] ?? ''] as $preferred) {
        if ($present($preferred)) return $preferred;
    }
    // A host can leave while other authorized supervisors keep the room live. Stable
    // ordering also covers old rooms without an opener, regardless of the SFU list order.
    ksort($staff, SORT_STRING);
    foreach ($staff as $who => $sid) if ($present($who)) return $who;
    return null;
}

function cl_controls_board(array $lesson, array $actor, int $now): bool
{
    return cl_is_staff($actor) && cl_can_lesson($lesson, $actor) && cl_board_presenter($lesson, $now) === $actor['identity'];
}

/** Only the current, confirmed presenter may publish board cues. Tickets remain listener-only. */
function cl_board_data_owner(array $lesson, int $now): ?array
{
    $identity = cl_board_presenter($lesson, $now);
    return $identity !== null && ($lesson['pulses'][$identity]['board_wire'] ?? false) === true
        ? ['identity'=>$identity, 'sid'=>$lesson['staff'][$identity]] : null;
}

function cl_check_live(array $cfg, ?array $lesson, array $actor, array $input, int $now): array
{
    if (!$lesson || !cl_can_lesson($lesson, $actor) || cl_lesson_expired($cfg, $lesson, $now)
        || !cl_lesson_live($lesson, $now) || !cl_match_transport($lesson, $input)
        || !cl_entered($lesson, $actor, $input['sid'] ?? null, $now)) {
        throw new ClassroomError(409, 'کلاس در حالت انتظار است یا ورودت هنوز تأیید نشده است.');
    }
    return $lesson;
}

function cl_touch(ClassroomStore $s, array $lesson, array $actor, array $input, int $now, bool $portal = false): array
{
    $sid = $input['sid'] ?? null;
    // A returning teacher must be able to pulse while the bell is waiting for them, otherwise the
    // resume path could never clear the outage clock.
    if (cl_match_transport($lesson, $input) && cl_sid($sid) && in_array($lesson['phase'], ['starting','live','waiting-teacher'], true)) {
        $id = $actor['identity'];
        $existing = $lesson['pulses'][$id] ?? null;
        $flags = cl_board_wire($input)
            ? ['board_wire'=>true] + (cl_is_staff($actor) && ($input['boardNotice'] ?? null) === true ? ['board_notice'=>true] : [])
            : [];
        if ($portal && ($input['roomWire'] ?? null) === 1 && cl_room_listener($lesson,$id)
            && ($lesson['seen'][$id] ?? null) === $sid && cl_has_staff($lesson,$now)) {
            $flags['room_epoch'] = cl_epoch($lesson);
        }
        // Pulse writes are coalesced per actor: at most one lesson-blob write per CL_PULSE_WRITE
        // seconds, unless the transport SID or the board-wire capability flags change - those
        // must be visible to the next board-sync at once. Worst staleness stays far inside
        // CL_PULSE_TTL, so admission and supervision never notice.
        if (!$existing || $existing['sid'] !== $sid || $existing['at'] <= $now - CL_PULSE_WRITE
            || ($existing['room_epoch'] ?? null) !== ($flags['room_epoch'] ?? null)
            || (bool)($existing['board_wire'] ?? false) !== (bool)($flags['board_wire'] ?? false)
            || (bool)($existing['board_notice'] ?? false) !== (bool)($flags['board_notice'] ?? false)) {
            $structural = false;
            if ($existing && ($existing['sid'] !== $sid || ($existing['at'] < $now - CL_PULSE_TTL && !cl_sampled_listener($lesson,$id,$now)))) {
                unset($lesson['pulses'][$id], $lesson['staff'][$id], $lesson['seen'][$id]);
                $structural = true;
            }
            // Stamp the start of a teacher outage instead of closing the bell at once. Pupils keep
            // the room and the board for the grace window; the decision is made in cl_reconcile.
            // A supervisor's own pulse is never swallowed: that pulse is exactly how they come back.
            // Every pulse is recorded, whoever sent it. A pupil's pulse is not a claim to supervise:
            // cl_observe only ever counts staff it has verified itself. Dropping it while the teacher
            // was away meant cl_entered stopped matching, admission read false, and the pupil's page
            // went back to "connecting to the class" - the exact symptom of a teacher link drop.
            $lesson['pulses'][$id] = ['sid'=>$sid, 'at'=>$now] + $flags;
            if ($lesson['phase'] === 'live' && !cl_has_staff($lesson, $now) && !cl_is_staff($actor)) {
                if (!isset($lesson['outage_since'])) {
                    $lesson['outage_since'] = $now;
                    $structural = true;
                }
            } elseif (cl_has_staff($lesson, $now)) {
                // A returning supervisor clears every outage marker; the bell continues, no cut, no new film.
                foreach (['outage_since', 'outage_students_out', 'outage_evicted',
                          'outage_film_cut', 'outage_notice'] as $marker) {
                    if (array_key_exists($marker, $lesson)) {
                        unset($lesson[$marker]);
                        $structural = true;
                    }
                }
            }
            // The heartbeat's common path only moves this actor's pulse timestamp, and that lives
            // in its own tiny row: a whole class no longer rewrites and row-locks the shared lesson
            // blob on every status. Structural changes (stale-SID cleanup, outage bookkeeping)
            // still save the lesson row itself.
            $s->put('pulse:' . $lesson['id'], $id, $lesson['pulses'][$id]);
            if ($structural) $s->put('lesson', $lesson['id'], $lesson);
        }
    }
    return $lesson;
}

function cl_lesson_choice(array $lesson): int|string
{
    return isset($lesson['repeat_of']) ? CL_REPEAT_PREFIX . $lesson['repeat_of'] : $lesson['slot'];
}

/** Repeat only the actual, still-assigned, original bell, never an ordinary empty or demo room. */
function cl_repeatable(array $cfg, ?array $prior, array $slot, int $now): bool
{
    return ($cfg['repeat_bells'] ?? false) === true && ($prior['phase'] ?? null) === 'finished'
        && !isset($prior['repeat_of']) && !cl_is_friday_test($prior) && isset($prior['started'], $prior['ended'])
        && $prior['ended'] <= $now && cl_matches_slot($prior, $slot);
}

function cl_scheduled_id(array $class, array $slot, string $date): string
{
    // Monday's first period must not consume today's first period.
    if (isset($slot['source_day'])) $date .= ':' . $slot['source_day'];
    return cl_lesson_id($class, $slot['period'], $date);
}

// Group once by Tehran weekday, preserving the normal shared-period validation.
function cl_portal_slots(PDO $db, array $class, int $now, bool $weekly, ?string &$reason=null): array
{
    $days = $slots = [];
    $today = (int)cl_day($now)->format('w');
    $reason = 'برنامهٔ هفتگی در پورتال خالی است. مدیر همگام‌سازی را انجام دهد.';
    $rows = cl_schedule_rows($db);
    $matched = false;
    while ($row = $rows->fetch(PDO::FETCH_ASSOC)) {
        if (!cl_slot_class($row, $class)) {
            if (!$matched) $reason = 'برای این کلاس و سال تحصیلی برنامه‌ای دریافت نشده است.';
            continue;
        }
        $matched = true;
        $day = cl_schedule_day($row['day_of_week']);
        if ($day !== null) $days[$day][] = $row;
    }
    if (!$matched) return [];
    $reason = !$days ? 'نام روزهای برنامهٔ این کلاس شناخته نشد.' :
        (!isset($days[$today]) && !$weekly ? 'امروز برای این کلاس برنامه‌ای نیست. مدیر می‌تواند شروع از کل هفته را فعال کند.' :
        'شمارهٔ زنگ، تداخل برنامه، نام درس و فعال بودن دبیر را بررسی کنید.');
    for ($i=0; $i<($weekly ? 7 : 1); ++$i) {
        $day = ($today+$i)%7;
        if (!isset($days[$day])) continue;
        $stamp = cl_day($now)->modify("+$i days")->getTimestamp();
        foreach (cl_slots_for_date($db,$class,$stamp,$days[$day]) as $id=>$slot) {
            if ($i) $slot['source_day'] = CL_DAYS[$day];
            $slots[$id] = $slot;
        }
    }
    if ($slots) $reason = $weekly ? 'در برنامهٔ هفته درسی برای این حساب ثبت نشده است.' : 'امروز درسی برای این حساب نیست. مدیر می‌تواند شروع از کل هفته را فعال کند.';
    return $slots;
}

function cl_session_slot(PDO $db, array $class, int $id, int $now, bool $weekly): ?array
{
    return $weekly ? (cl_portal_slots($db,$class,$now,true)[$id] ?? null) : cl_get_slot($db,$class,$id,$now);
}

/** Server-clock choices for an idle class; a time alone never grants an assignment. */
function cl_staff_schedule(ClassroomStore $s, array $cfg, array $class, array $actor, int $now): array
{
    $hours = $cfg['bell_hours'] ?? [];
    $choices = [];
    $next = null;
    $unavailable = [];
    $soonest = PHP_INT_MAX;
    $date = cl_day($now)->format('Y-m-d');
    // Grade/general virtual classes have no timetable and no subject: one explicit start is enough.
    if (($class['kind'] ?? '') !== '') {
        return ['date'=>$date, 'timed'=>false, 'next'=>null, 'choices'=>[[
            'id'=>'virtual',
            'label'=>$class['kind'] === 'general' ? 'شروع کلاس کلی' : 'شروع کلاس پایه‌ای',
            'manual'=>true,
        ]]];
    }
    if (cl_is_staff($actor) && cl_friday_window($cfg, $now) !== null) {
        $choices[] = ['id'=>CL_FRIDAY_SLOT, 'label'=>CL_FRIDAY_TITLE . ' · ' . CL_FRIDAY_HOURS];
    }
    $reason = null;
    $slots = !empty($GLOBALS['MTAG_PLUGIN_CONTEXT']['portal'])
        ? cl_portal_slots($s->db,$class,$now,!empty($cfg['weekly_bells']),$reason)
        : cl_slots_for_date($s->db,$class,$now);
    $slots = array_filter($slots, static fn($slot) => cl_assigned($actor,$slot['teacher']));
    $ids = array_map(static fn($slot) => cl_scheduled_id($class,$slot,$date), $slots);
    $prior = $s->scheduledLessons(array_unique($ids));
    foreach ($slots as $key=>$slot) {
        $label = $slot['period'] . ' · ' . $slot['subject'];
        if (isset($slot['source_day'])) $label = $slot['source_day'] . ' · ' . $label;
        if ($slot['shared']) {
            $teacher = cl_school_account($s->db, 'teacher', $slot['teacher'], $class['year']);
            $label .= ' · ' . ($teacher['room_name'] ?? 'دبیر') . ' · تک‌زنگ';
        }
        $base = $ids[$key];
        $previous = $prior[$base] ?? null;
        if (($previous['phase'] ?? null) === 'finished') {
            $reason = 'زنگ‌های مجاز امروز قبلاً پایان یافته‌اند.';
            if (cl_repeatable($cfg, $previous, $slot, $now)) {
                $choices[] = ['id'=>CL_REPEAT_PREFIX . $base, 'label'=>'برگزاری مجدد · ' . $label, 'manual'=>true];
            }
            continue;
        }
        $window = cl_bell_open_check($hours, $slot['period'], $now, cl_grace_minutes($cfg));
        // Inside the grace window the class is still offered as a normal start, not skipped.
        if ($hours && (!$window || $now >= $window['open_end'])) {
            $unavailable[] = $label . ' · ' . ($window ? $window['label'] . ' · گذشته' : 'ساعت ثبت نشده');
            continue;
        }
        $when = $window ? ' · ' . $window['label'] . ($now >= $window['end'] ? cl_bell_grace_label(cl_grace_minutes($cfg)) : '') : '';
        $label .= $when;
        if ($window && $now < $window['start']) {
            $unavailable[] = $label . ' · هنوز شروع نشده';
            if ($window['start'] < $soonest) {
                $soonest = $window['start'];
                $next = $slot['shared'] ? $slot['period'] . ' · تک‌زنگ (انتخاب دستی)' . $when : $label;
            }
        } else $choices[] = ['id'=>$slot['id'], 'label'=>$label, 'manual'=>$slot['shared'] || !empty($cfg['manual_bells'])];
    }
    return ['date'=>$date, 'timed'=>$hours !== [], 'choices'=>$choices, 'next'=>$next] + ($unavailable ? ['unavailable'=>$unavailable] : [])
        + (!$choices && $reason ? ['reason'=>$reason] : []);
}

function cl_matches_slot(array $lesson, ?array $slot): bool
{
    return $slot !== null && $lesson['slot'] === $slot['id'] && $lesson['teacher'] === $slot['teacher']
        && $lesson['subject'] === $slot['subject'] && cl_period_key($lesson['period']) === cl_period_key($slot['period']);
}

function cl_open_lesson(ClassroomStore $s, array $ctx, array $cfg, array $class, array $actor, array $input, int $now, callable $rpc): array
{
    if (!cl_is_staff($actor)) throw new ClassroomError(403, 'شروع کلاس فقط برای دبیر یا مسئول مجاز است.');
    $lesson = cl_active($s, $class['id']);
    $date = cl_day($now)->format('Y-m-d');
    $test = $window = $repeatOf = null;
    $choice = $input['slot'] ?? null;
    if ($choice === CL_FRIDAY_SLOT) {
        $test = $window = cl_friday_window($cfg, $now);
        if (!$test) throw new ClassroomError(403, 'آزمایش کلاس مجازی فقط در جمعهٔ تعیین‌شده باز است.');
        $id = ($lesson['test'] ?? null) === $test['id'] ? $lesson['id'] : bin2hex(random_bytes(16));
        $slot = ['id'=>CL_FRIDAY_SLOT,'period'=>'آزمایشی','subject'=>CL_FRIDAY_TITLE,'teacher'=>$actor['role'] === 'teacher' ? $actor['id'] : 0];
        $teacherName = $actor['name'];
    } elseif (($class['kind'] ?? '') !== '') {
        // Grade/general virtual classes have no timetable and no subject choice: the bell itself
        // carries «کلاس پایه‌ای» or «کلاس کلی», which is also what the attendance message shows.
        $slot = ['id'=>0, 'period'=>'زنگ کلاس', 'subject'=>$class['kind'] === 'general' ? 'کلاس کلی' : 'کلاس پایه‌ای',
            'teacher'=>0, 'teacher_name'=>$actor['name']];
        $teacherName = $actor['name'];
        $id = cl_scheduled_id($class, $slot, $date);
    } else {
        $original = null;
        if (is_string($choice) && preg_match('/\A' . CL_REPEAT_PREFIX . '([a-f0-9]{32})\z/', $choice, $m)) {
            $repeatOf = $m[1];
            $original = $s->get('lesson', $repeatOf);
            if (($original['class_id'] ?? null) !== $class['id'] || $original['year'] !== $class['year'] || $original['date'] !== $date) {
                throw new ClassroomError(409, 'فقط زنگ پایان‌یافتهٔ همین کلاس در همین روز به وقت تهران قابل بازبرگزاری است.');
            }
        }
        $slotId = cl_id($repeatOf === null ? $choice : $original['slot']);
        $slot = $slotId ? cl_session_slot($s->db, $class, $slotId, $now, !empty($cfg['weekly_bells']) || !empty($lesson['source_day'])) : null;
        if (!$slot || !cl_assigned($actor, $slot['teacher'])) {
            throw new ClassroomError(403, 'برای شروع، زنگ همین کلاس از برنامهٔ امروز با دبیر فعال و مجاز انتخاب کن.');
        }
        $teacherName = $slot['teacher_name'];
        $id = cl_scheduled_id($class, $slot, $date);
        if ($repeatOf !== null) {
            if ($id !== $repeatOf || !cl_repeatable($cfg, $original, $slot, $now)) {
                throw new ClassroomError(409, 'برگزاری مجدد این زنگ در تنظیمات یا برنامهٔ امروز مجاز نیست.');
            }
            // Keep the original report and bell key. Resume only the active repetition of this exact bell.
            $id = ($lesson['repeat_of'] ?? null) === $repeatOf ? $lesson['id'] : bin2hex(random_bytes(16));
        }
    }
    if ($lesson && ($lesson['id'] !== $id || $lesson['year'] !== $class['year'] || (!$test && !cl_matches_slot($lesson, $slot))
        || $lesson['phase'] === 'closing' || cl_lesson_expired($cfg, $lesson, $now))) {
        throw new ClassroomError(409, 'جلسهٔ دیگری برای این کلاس باز یا در حال بسته‌شدن است.');
    }
    if ($lesson && $lesson['room'] !== null) {
        // Re-opening a bell that is waiting for its teacher returns the very same record: the room,
        // the board and the film are all still there, so the teacher drops back into the class.
        if (in_array($lesson['phase'], ['starting','live','waiting-teacher'], true)) return $lesson;
        throw new ClassroomError(409, 'در حال بستن اتصال قبلی کلاس؛ چند لحظه صبر کن.');
    }
    if (!$lesson) {
        if ($repeatOf !== null) {
            $regular = cl_bell_window($cfg['bell_hours'] ?? [], $slot['period'], $now);
            $length = $regular ? min(CL_MAX_LESSON_SECONDS, $regular['end'] - $regular['start']) : CL_MAX_LESSON_SECONDS;
            $end = min($now + $length, cl_tehran_midnight($now));
            $window = ['end'=>$end, 'label'=>'بازبرگزاری · ' . cl_tehran_clock($now) . ' تا ' . cl_tehran_clock($end)];
        } elseif (!$test) {
            if ($s->get('lesson', $id)) throw new ClassroomError(409, 'این زنگ امروز پایان یافته است.');
            $hours = $cfg['bell_hours'] ?? [];
            if ($hours) {
                $grace = cl_grace_minutes($cfg);
                $window = cl_bell_open_check($hours, $slot['period'], $now, $grace);
                if (!$window) throw new ClassroomError(409, 'برای این زنگ در تنظیمات کلاس مجازی ساعتی ثبت نشده است.');
                if ($now < $window['start'] || $now >= $window['open_end']) {
                    throw new ClassroomError(409, 'این زنگ فقط از ' . $window['label'] . ' به وقت تهران قابل شروع است'
                        . ($grace > 0 ? ' (حداکثر ' . $grace . ' دقیقه پس از پایان ساعت زنگ)' : '') . '.');
                }
                if ($now >= $window['end']) {
                    // A late start inside the grace keeps the bell open only to the grace end,
                    // never into the next Tehran day; an on-time start keeps the original cutoff.
                    $window['end'] = min($window['open_end'], cl_tehran_midnight($now));
                }
            }
        }
        // Save the cutoff on creation. Editing ordinary bell hours cannot change it later.
        $lesson = ['id'=>$id,'class_id'=>$class['id'],'class_name'=>$class['name'],'year'=>$class['year'],'date'=>$date,
            'slot'=>$slot['id'],'period'=>$slot['period'],'subject'=>$slot['subject'],'teacher'=>$slot['teacher'],'teacher_name'=>$teacherName,
            'created'=>$now,'deadline'=>$window['end'] ?? min($now + CL_MAX_LESSON_SECONDS, cl_tehran_midnight($now)), 'bell'=>$window['label'] ?? null,
            'active_seconds'=>0,'started'=>null,'roster'=>$test ? [] : cl_roster($s->db, $class),'seconds'=>[], 'pulses'=>[], 'seen'=>[], 'staff'=>[], 'sample'=>0];
        if (isset($slot['source_day'])) $lesson['source_day']=$slot['source_day'];
        $lesson['media_mode'] = $test ? 'standard' : cl_class_media_mode($cfg, $class);
        if ($repeatOf !== null) $lesson['repeat_of'] = $repeatOf;
        if ($test) {
            $lesson['test'] = $test['id'];
            $lesson['test_students'] = $test['students'];
        }
    }
    $lesson['room'] = $cfg['room_prefix'] . '-v4-c' . $class['id'] . '-' . bin2hex(random_bytes(12));
    $lesson['phase'] = 'starting';
    $lesson['board_host'] = $actor['identity'];
    $lesson['transport_at'] = $now;
    if (!empty($ctx['portal'])) $lesson['startup_seconds'] = 90;
    $lesson['seen'] = $lesson['staff'] = $lesson['pulses'] = [];
    $lesson['sample'] = 0;
    $lesson['last_attempt'] = 0;
    $lesson['event_received'] = false;
    unset($lesson['camera_codec'], $lesson['media_pending'], $lesson['screen'], $lesson['screen_used'], $lesson['start_probe'], $lesson['start_failure']);
    // Record this generation before asking the SFU; a failed reply must not orphan it.
    // Only managed host plugins need the manager lifecycle marker. The portal owns its local ledger.
    if (empty($ctx['portal'])) ($ctx['write_runtime'])('scheduled-v2');
    $s->tx(static function () use ($s, $class, $lesson, $id) {
        if (!cl_is_friday_test($lesson) && $s->get('activity',$id) === null) {
            $state = cl_activity($s,$id);
            $state['book'] = cl_book_for_slot($s,$class,$lesson['subject']);
            $s->put('activity',$id,$state);
        }
        $s->put('lesson', $id, $lesson);
        $s->put('active', (string)$class['id'], ['id'=>$id]);
    });
    try {
        $lesson['camera_codec'] = cl_camera_codec(cl_create_room($lesson['room'], $cfg['max_participants'], $rpc));
        $s->put('lesson', $id, $lesson);
    } catch (ClassroomError $error) {
        $lesson['start_failure'] = 'media';
        cl_pause($lesson);
        $s->put('lesson', $id, $lesson);
        throw $error;
    }
    return $lesson;
}

function cl_pause(array &$lesson, string $phase = 'paused'): void
{
    $lesson['phase'] = $phase;
    $lesson['seen'] = $lesson['staff'] = $lesson['pulses'] = $lesson['profiles'] = [];
    unset($lesson['screen']);
}

function cl_leave_lesson(ClassroomStore $s, array $lesson, array $actor, array $input, int $now): void
{
    $id = $actor['identity'];
    if (!cl_match_transport($lesson, $input) || !cl_sid($input['sid'] ?? null) || ($lesson['pulses'][$id]['sid'] ?? null) !== $input['sid']) return;
    unset($lesson['pulses'][$id], $lesson['seen'][$id], $lesson['staff'][$id]);
    // Leaving - by the button or by a dying connection - is not a decision to end the class.
    // The bell keeps its room, its board and its film and waits for the teacher to come back;
    // cl_reconcile applies the 5/15/20-minute timeline from here.
    if ($lesson['phase'] === 'live' && !cl_has_staff($lesson, $now)) {
        $lesson['outage_since'] ??= $now;
    }
    $s->put('lesson', $lesson['id'], $lesson);
}

function cl_starting(array $lesson, int $now): bool
{
    return $lesson['phase'] === 'starting' && $lesson['room'] !== null
        && $now < min($lesson['transport_at'] + ($lesson['startup_seconds'] ?? CL_START_SECONDS), $lesson['deadline'])
        && $lesson['date'] === cl_day($now)->format('Y-m-d');
}

function cl_joinable(array $lesson, array $actor, int $now): bool
{
    return cl_lesson_live($lesson, $now) || (cl_is_staff($actor) && cl_starting($lesson, $now));
}

function cl_ticket(array $cfg, ?array $lesson, array $actor, array $input, int $now): array
{
    if (!$lesson || !cl_can_lesson($lesson, $actor) || cl_lesson_expired($cfg, $lesson, $now)
        || !cl_match_transport($lesson, $input) || !cl_joinable($lesson, $actor, $now)) {
        throw new ClassroomError(409, 'در انتظار اتصال دبیر یا مسئول مجاز هستیم.');
    }
    $token = cl_join_ticket($cfg, $lesson['room'], $actor, min(35, $lesson['deadline'] - $now), $now);
    return ['url'=>$cfg['signal_url'], 'token'=>$token, 'lesson'=>$lesson['id'], 'epoch'=>cl_epoch($lesson)];
}

/** Only for an admitted status response. A validator is a compression hint, never proof of admission. */
function cl_status_people(array $lesson, array $input): array
{
    $profiles = array_intersect_key($lesson['profiles'] ?? [], $lesson['seen']);
    if (($input['compact'] ?? null) !== true) return ['profiles'=>$profiles,'seconds'=>$lesson['seconds']];
    $rev = substr(hash('sha256', json_encode($profiles, JSON_THROW_ON_ERROR | JSON_UNESCAPED_UNICODE)), 0, 24);
    $result = ['profilesRev'=>$rev];
    if (($input['profilesRev'] ?? null) !== $rev) $result['profiles'] = $profiles;
    if (($input['people'] ?? null) === true) $result['seconds'] = array_intersect_key($lesson['seconds'], $lesson['seen']);
    return $result;
}

// Account only intervals bracketed by independent, fresh SFU samples and session pulses.
// Room rotation, an unobserved gap, a changed connection SID or a staff-free interval earns no time.
function cl_observe(array $lesson, array $observed, array $staff, int $at, int $now): array
{
    if ($at <= $lesson['sample'] || $at < $lesson['transport_at']) return $lesson;
    // Require consecutive matching SFU observations and a verified supervisor.
    // Stale SIDs and gaps must take the ordinary readmission path.
    $supervised = array_intersect_assoc(array_intersect_key($observed,$staff),$lesson['staff']);
    $lesson['pulses'] = array_filter($lesson['pulses'], static fn($pulse,$id) => $pulse['at'] >= $now - CL_PULSE_TTL
        || ($supervised && ($observed[$id] ?? null) === $pulse['sid'] && cl_sampled_listener($lesson,$id,$now)), ARRAY_FILTER_USE_BOTH);
    $seen = [];
    foreach ($observed as $who=>$sid) if (($lesson['pulses'][$who]['sid'] ?? null) === $sid) $seen[$who] = $sid;
    $presentStaff = array_intersect_key($seen, $staff);
    if (!$presentStaff) {
        $since = $lesson['outage_since'] ?? null;
        $quick = $at >= $lesson['transport_at'] + CL_START_SECONDS;
        // The outage clock only starts once the bell was genuinely live; a bell that never got a
        // teacher is still governed by the original startup cutoff.
        if ($lesson['phase'] === 'live') {
            $lesson['outage_since'] ??= $at;
            $lesson['sample'] = $at;
            $age = $at - $lesson['outage_since'];
            if ($age >= CL_TEACHER_GRACE) {
                // Grace over: put the pupils out exactly once. The bell itself, the board, the
                // book and the film stay until the abandon deadline, so a returning teacher resumes.
                if (($lesson['outage_students_out'] ?? false) !== true) $lesson['outage_students_out'] = true;
                $lesson['phase'] = 'waiting-teacher';
            }
            return $lesson;
        }
        if ($lesson['phase'] === 'waiting-teacher') {
            $lesson['sample'] = $at;
            return $lesson;
        }
        // No supervisor is visible yet. While the bell is still starting the only thing that may
        // end it is the startup cutoff in cl_reconcile, which is measured from the first lookup and
        // gives the teacher a fixed window. Pausing here ended the class for a teacher who was
        // simply slow to publish - the common case on a thin ADSL line - and the pupils then saw
        // "the teacher put the class on hold" when nothing of the sort had happened.
        if ($quick && $lesson['phase'] !== 'starting') cl_pause($lesson);
        $lesson['sample'] = $at;
        return $lesson;
    }
    // A verified supervisor is back: resume the same bell, same film, nothing is cut.
    unset($lesson['outage_since'], $lesson['outage_students_out'], $lesson['outage_evicted'],
        $lesson['outage_film_cut'], $lesson['outage_notice']);
    if ($lesson['phase'] === 'waiting-teacher') $lesson['phase'] = 'live';
    $elapsed = $at - $lesson['sample'];
    if ($lesson['phase'] === 'live' && $elapsed <= CL_SAMPLE_TTL && array_intersect_assoc($presentStaff, $lesson['staff'])) {
        $lesson['active_seconds'] += $elapsed;
        foreach (array_intersect_assoc($seen, $lesson['seen']) as $who=>$sid) {
            if (isset($lesson['roster'][$who])) $lesson['seconds'][$who] = ($lesson['seconds'][$who] ?? 0) + $elapsed;
        }
    }
    // Timestamp the first verified sighting, not the ticket, wait, or the first credited interval.
    if (!cl_is_friday_test($lesson)) {
        foreach (array_intersect_key($seen, $lesson['roster']) as $who=>$sid) {
            $lesson['first_seen'][$who] ??= $at;
        }
    }
    $lesson['phase'] = 'live';
    $lesson['started'] ??= $at;
    $lesson['sample'] = $at;
    $lesson['staff'] = $presentStaff;
    $lesson['seen'] = $seen;
    return $lesson;
}

/** Sample the existing LiveKit service from the school request; never trust a browser's participant list. */
function cl_room_presence(array $lesson, int $now, callable $rpc, array &$peers): array
{
    $room = $lesson['room'];
    $peers = cl_live_media_peers($rpc('ListParticipants', $room, ['room'=>$room]), $lesson['recorder'] ?? null);
    $people = [];
    foreach ($peers as $id=>$p) {
        $sid = $p['sid'];
        // Pupils and guests are ordinary attendees: their session pulse plus the SFU sample is
        // enough. The stricter check below is only about who may supervise.
        if (!str_starts_with($id, 'student-') && !cl_guest_identity($id)) {
            // Snapshots may lag behind a disconnected or replaced teacher. Only a matching active SID can supervise.
            $pulse = $lesson['pulses'][$id] ?? null;
            if (!$pulse || $pulse['sid'] !== $sid || $pulse['at'] < $now - CL_PULSE_TTL) continue;
            try { $real = $rpc('UpdateParticipant', $room, ['room'=>$room,'identity'=>$id]); }
            catch (ClassroomError $error) { if ($error->status === 409) continue; throw $error; }
            if (($real['sid'] ?? null) !== $sid || ($real['identity'] ?? null) !== $id || !in_array($real['state'] ?? null, ['ACTIVE',2], true)) continue;
            $peers[$id] = $real;
        }
        $people[$id] = $sid;
    }
    return $people;
}

function cl_retire_transport(ClassroomStore $s, array $cfg, array $lesson, int $now, callable $rpc, bool $gone = false): ?array
{
    $lesson['last_attempt'] = $now;
    $s->put('lesson', $lesson['id'], $lesson); // Keep access closed even if the RPC is not reachable.
    $bookCleanupError = null;
    if ($lesson['phase'] === 'closing') {
        try { cl_book_close($s,$lesson); }
        catch (ClassroomError $error) { $bookCleanupError = $error; }
    }
    if ($lesson['room'] !== null && !$gone) {
        if (cl_room_class($cfg, $lesson['room']) !== $lesson['class_id']) throw new LogicException('Invalid owned room record');
        cl_delete_room($lesson['room'], $rpc);
    }
    if ($lesson['phase'] === 'closing') {
        // Revoke media even when storage is unavailable; retain the cleanup journal for cron.
        if ($bookCleanupError !== null) throw $bookCleanupError;
        cl_finish_lesson($s, $cfg, $lesson, $now);
        return null;
    }
    $lesson['room'] = null;
    $s->put('lesson', $lesson['id'], $lesson);
    return $lesson;
}

function cl_room_sample_due(array $lesson, int $now): bool
{
    $interval = $lesson['phase'] === 'starting' && !empty($lesson['event_received'])
        ? CL_START_SAMPLE_INTERVAL : CL_SAMPLE_INTERVAL;
    return $now - ($lesson['last_attempt'] ?? 0) >= $interval;
}

/**
 * Claim the sample under the class lock, release it before the network call, then reconcile
 * under the same lock as webhooks and attendance. The claim stamps last_attempt exactly
 * like the inline path, which keeps the sampling cadence at one lookup per class per interval
 * while the fetch itself runs lock-free. Best-effort by design: a busy lock, a changed bell or a
 * throttled window returns null and cl_reconcile falls back to its inline RPC. Callers that never
 * consume the snapshot (board-sync) must not prime: the claim alone would stall sampling.
 */
function cl_prime_presence(ClassroomStore $s, array $class, callable $rpc, int $now, array $cfg): ?array
{
    try {
        // A claim writes the lesson blob and pulse index. Serialize it with join/leave,
        // webhook and close, not a separate lock that can resurrect stale participants.
        $claimed = cl_class_lock($s, $cfg, $class['id'], static function () use ($s, $class, $now): ?array {
            $live = cl_active($s, $class['id']);
            if (!$live) return null;
            // Mirror the throttle and the sampling preconditions of cl_reconcile so a claim is
            // never spent on a bell that would not have reached the media server under the lock.
            $starting = $live['phase'] === 'starting';
            if (!cl_room_sample_due($live, $now)) return null;
            if ($live['room'] === null || $live['phase'] === 'closing' || $live['phase'] === 'paused') return null;
            if ($starting ? !array_filter($live['pulses'] ?? [], static fn($pulse, $who) => cl_staff_identity($who)
                && $pulse['at'] >= $now - CL_PULSE_TTL, ARRAY_FILTER_USE_BOTH) : empty($live['event_received'])) return null;
            $live['last_attempt'] = $now;
            $s->put('lesson', $live['id'], $live);
            return $live;
        });
        if ($claimed === null) return null;
        $snapshot = ['at'=>$now, 'lesson'=>$claimed['id'], 'epoch'=>cl_epoch($claimed)];
        try {
            $peers = [];
            $observed = cl_room_presence($claimed, $now, $rpc, $peers);
            return $snapshot + ['observed'=>$observed, 'peers'=>$peers];
        } catch (ClassroomError $error) {
            return $snapshot + ['error'=>[$error->status, $error->getMessage()]];
        }
    } catch (Throwable $error) {
        return null; // Priming must never fail a status request; the inline sample remains.
    }
}

// Called under the per-class lock. A single sample serves all polling tabs in that room.
// A snapshot from cl_prime_presence() replaces the inline RPC while it still matches.
function cl_reconcile(ClassroomStore $s, array $cfg, ?array $class, array $lesson, int $now, callable $rpc, ?array $presence = null): ?array
{
    $test = cl_is_friday_test($lesson);
    $valid = $class !== null && $class['year'] === $lesson['year'] && !cl_lesson_expired($cfg, $lesson, $now);
    // A virtual grade/general bell has no timetable row to revalidate against; its class is its slot.
    if ($valid && !$test && ($class['kind'] ?? '') === '') $valid = cl_matches_slot($lesson, cl_session_slot($s->db, $class, $lesson['slot'], $now, !empty($lesson['source_day'])));
    $closingNow = false;
    if (!$valid) {
        $closingNow = $lesson['phase'] !== 'closing';
        cl_pause($lesson, 'closing');
    }
    $priorPhase = $lesson['phase'];
    // Stage 2 of the outage timeline: past the abandon deadline the bell ends by itself, which
    // closes the film and hands it to the bot. Before it, a waiting bell is left untouched so a
    // returning teacher finds the same room, the same board and the same recording.
    $outage = cl_outage_age($lesson, $now);
    if ($outage !== null && $outage >= CL_TEACHER_ABANDON && in_array($lesson['phase'], ['waiting-teacher','live'], true)) {
        $lesson['phase'] = 'closing';
        $lesson['outage_notice'] = 'abandoned';
        $closingNow = true;
    }
    if ($lesson['phase'] === 'live' && !cl_lesson_live($lesson, $now)) cl_pause($lesson);
    $startTimedOut = $lesson['phase'] === 'starting' && !cl_starting($lesson, $now);
    if ($startTimedOut) {
        $probe = $lesson['start_probe'] ?? 'presence';
        $lesson['start_failure'] = $probe === 'callback' && !empty($lesson['event_received']) ? 'presence' : $probe;
        cl_pause($lesson);
    }
    $starting = $lesson['phase'] === 'starting';
    // A signed, not-yet-admitted start is the only fast path. Steady classes still share one sample per three seconds.
    // A sample primed outside the lock applies only to the lesson and transport epoch it was
    // taken for; anything else falls back to the inline RPC below.
    $primed = $presence !== null && ($presence['lesson'] ?? null) === $lesson['id']
        && ($presence['epoch'] ?? null) === cl_epoch($lesson)
        && ($presence['at'] ?? -1) >= ($lesson['last_attempt'] ?? 0) ? $presence : null;
    // Don't throttle the first retirement at a bell deadline or an expired startup, and never
    // throttle away a sample this request already fetched outside the lock.
    if ($primed === null && !$closingNow && !$startTimedOut && !cl_room_sample_due($lesson, $now)) {
        if ($priorPhase !== $lesson['phase']) $s->put('lesson', $lesson['id'], $lesson); // cl_touch already saved the pulse.
        return $lesson;
    }
    if ($lesson['phase'] === 'closing' || ($lesson['phase'] === 'paused' && $lesson['room'] !== null)) {
        return cl_retire_transport($s, $cfg, $lesson, $now, $rpc);
    }
    if ($lesson['room'] === null || (!$starting && empty($lesson['event_received']))) return $lesson;
    // A waiting tab alone shouldn't hit the SFU or contend with the native callback for the class lock.
    if ($starting && !array_filter($lesson['pulses'], static fn($pulse, $id) => cl_media_identity($id) && !cl_media_identity($id, true)
        && $pulse['at'] >= $now - CL_PULSE_TTL, ARRAY_FILTER_USE_BOTH)) return $lesson;
    if (cl_room_class($cfg, $lesson['room']) !== $lesson['class_id']) throw new LogicException('Invalid owned room record');
    $lesson['last_attempt'] = $now;
    $peers = [];
    try {
        if ($primed !== null && isset($primed['error'])) throw new ClassroomError((int)$primed['error'][0], (string)$primed['error'][1]);
        if ($primed !== null) [$observed, $peers] = [$primed['observed'], $primed['peers']];
        else $observed = cl_room_presence($lesson, $now, $rpc, $peers);
    }
    catch (ClassroomError $error) {
        if ($starting) {
            // Keep the journaled room during a transient first lookup. No one has been admitted yet.
            // The normal startup cutoff still retires it; a definitively absent room can retire now.
            $lesson['start_probe'] = 'media';
            if ($error->status !== 409) {
                $s->put('lesson', $lesson['id'], $lesson);
                throw $error;
            }
            $lesson['start_failure'] = 'media';
        }
        // A room the media server no longer knows is genuinely over, and a bell that never got
        // going may stop. Anything else - a timeout, a refused connection, a 5xx, which is what a
        // shaky ADSL line produces - says nothing at all about the class. Pausing there emptied the
        // room, reset every pupil's admission and left them on "the teacher put the class on hold",
        // which was untrue. Surface the failure and let the next tick try again.
        if ($error->status === 409) {
            cl_pause($lesson);
            return cl_retire_transport($s, $cfg, $lesson, $now, $rpc, true);
        }
        if ($starting) {
            cl_pause($lesson);
            $s->put('lesson', $lesson['id'], $lesson);
            throw $error;
        }
        $lesson['presence_error'] = $error->status;
        $s->put('lesson', $lesson['id'], $lesson);
        throw $error;
    }
    $students = $staff = [];
    $guestSeats = 0;
    foreach ($observed as $identity=>$sid) {
        [$role, $pk] = explode('-', $identity, 2);
        // A guest occupies a seat without a school account and never supervises.
        if ($role === 'guest') { $guestSeats++; continue; }
        if ($role === 'student') { $students[] = (int)$pk; continue; }
        $account = cl_school_account($s->db, $role, cl_id($pk), $lesson['year']);
        if ($account && cl_can_lesson($lesson, $account)) $staff[$identity] = true;
    }
    if ($starting && empty($lesson['event_received'])) {
        // Use actual staff presence only to diagnose missing delivery. It is not a substitute for a signed event.
        $lesson['start_probe'] = $staff ? 'callback' : 'presence';
        $s->put('lesson', $lesson['id'], $lesson);
        return $lesson;
    }
    if ($starting) unset($lesson['start_probe']);
    // Only observed, active classmates count in pupil practice; never copy a school's roster into a demo.
    $roster = $test && ($lesson['test_students'] ?? false) !== true ? [] : cl_roster($s->db, $class, $students);
    // A room holding more people than this bell can account for is a stale or foreign room, and the
    // bell is paused. Fewer people is normal: the teacher's link dropped, a pupil closed the tab, or
    // a device lost its media. Ending the class for everyone on a drop is exactly what must not
    // happen, so only the excess case retires the bell.
    if (count($observed) > count($staff) + count($roster) + $guestSeats) cl_pause($lesson);
    else {
        $lesson['roster'] += $roster;
        $previous = $lesson['seen'];
        $lesson = cl_observe($lesson, $observed, $staff, $now, $now);
    // The grace just expired: put the pupils out of the LiveKit room once. The room, the board
    // and the recording stay alive so a returning teacher resumes where the class stopped.
    if (($lesson['phase'] ?? null) === 'waiting-teacher' && ($lesson['outage_students_out'] ?? false) === true
        && ($lesson['outage_evicted'] ?? false) !== true) {
        if (cl_evict_pupils($lesson, $now, $rpc)) $lesson['outage_evicted'] = true;
    }
        if ($lesson['phase'] === 'live') {
            if ($previous !== $lesson['seen'] || ($lesson['profiles_at'] ?? 0) + 60 <= $now) {
                $lesson['profiles'] = cl_class_profiles($s->db, $class, $lesson['seen']);
                $lesson['profiles_at'] = $now;
            }
            // Do not stop attendance because an individual device's media policy is still catching up.
            cl_refresh_screen($lesson, $cfg, $peers, $now);
            $lesson['media_pending'] = !cl_sync_media($cfg, $lesson, $peers, $rpc, at:$now);
        }
    }
    if ($lesson['phase'] === 'paused') return cl_retire_transport($s, $cfg, $lesson, $now, $rpc);
    $s->put('lesson', $lesson['id'], $lesson);
    return $lesson;
}

/** Under the same class lock as presence, page changes and ink writes. */
function cl_set_access(ClassroomStore $s, array $cfg, array $lesson, array $actor, array $body, int $now, callable $rpc): array
{
    if (!cl_is_staff($actor)) throw new ClassroomError(403, 'تغییر دسترسی فقط برای دبیر یا مسئول مجاز است.');
    $feature = $body['feature'] ?? null;
    $enabled = $body['enabled'] ?? null;
    $identity = $body['identity'] ?? null; // null/omitted is the whole class in this lesson only.
    // Guests may receive mic and camera like any pupil, but never the board pen.
    $known = $identity === null || cl_media_identity($identity, $feature === 'board')
        || ($feature !== 'board' && cl_guest_identity($identity));
    if (!in_array($feature, ['mic','camera','board'], true) || !is_bool($enabled) || !$known) {
        throw new ClassroomError(400, 'نوع دسترسی یا شرکت‌کننده معتبر نیست.');
    }
    // The presenter can grant ink, not navigation. Supervisors can still withdraw an existing grant.
    if ($feature === 'board' && $enabled && !cl_controls_board($lesson, $actor, $now)) {
        throw new ClassroomError(403, 'دادن اجازهٔ نوشتن با ارائه‌دهندهٔ فعال تخته است.');
    }
    $sid = $identity === null ? null : ($lesson['seen'][$identity] ?? null);
    if ($identity !== null && !cl_entered($lesson, ['identity'=>$identity], $sid, $now)) {
        throw new ClassroomError(409, 'ورود این شرکت‌کننده هنوز تأیید نشده است.');
    }
    if ($feature === 'camera' && $enabled && cl_webcam_codec($cfg, $lesson, $identity) === null) {
        if (cl_media_mode($lesson) === 'audio') throw new ClassroomError(409, 'این کلاس فقط صوتی است.');
        if ($identity !== null && cl_webcam_codec($cfg, $lesson) !== null) throw new ClassroomError(409, 'در این کلاس فقط دوربین دبیر همین زنگ مجاز است.');
        throw new ClassroomError(409, ($cfg['camera_share'] ?? false) === true
            ? 'سرور رسانهٔ این اتاق از تصویر دوربین پشتیبانی نمی‌کند.' : 'وبکم در تنظیمات افزونه فعال نیست.');
    }
    if ($identity === null) $lesson['access'][$feature] = ['all'=>$enabled, 'members'=>[]];
    else {
        $rule = $lesson['access'][$feature] ?? ['all'=>false, 'members'=>[]];
        if ($enabled === $rule['all']) unset($rule['members'][$identity]);
        else $rule['members'][$identity] = $enabled;
        $lesson['access'][$feature] = $rule;
    }
    // Commit the intended revocation before touching the SFU so a retry cannot restore the old grant.
    $s->put('lesson', $lesson['id'], $lesson);
    if ($feature !== 'board') {
        try {
            $room = $lesson['room'];
            if ($identity === null) $peers = cl_live_media_peers($rpc('ListParticipants', $room, ['room'=>$room]), $lesson['recorder'] ?? null);
            else {
                // Confirm that the live SFU identity has not already reconnected with a different SID.
                $peer = $rpc('UpdateParticipant', $room, ['room'=>$room,'identity'=>$identity]);
                $peers = cl_live_media_peers(['participants'=>[$peer]]);
                if (($peers[$identity]['sid'] ?? null) !== $sid) $peers = [];
            }
            $verified = cl_sync_media($cfg, $lesson, $peers, $rpc, at:$now);
        } catch (ClassroomError $error) { $verified = false; }
        if (!$verified) {
            $lesson['media_pending'] = true;
            $s->put('lesson', $lesson['id'], $lesson);
            throw cl_media_bad_reply();
        }
    }
    return ['access'=>$lesson['access']];
}

/** Guest entry state for the class menu: the toggle plus the ready-to-copy link. */
function cl_guest_state(array $lesson, array $class): array
{
    $token = $lesson['guest']['token'] ?? null;
    $enabled = is_string($token) && preg_match('/^[a-f0-9]{32}$/D', $token) === 1;
    return ['enabled'=>$enabled, 'url'=>$enabled ? cl_href(['class'=>$class['id'], 'guest'=>$token]) : null];
}

function cl_set_guest_access(ClassroomStore $s, array $cfg, array $lesson, array $class, array $actor, array $body, int $now): array
{
    if (!cl_is_staff($actor)) throw new ClassroomError(403, 'تغییر دسترسی فقط برای دبیر یا مسئول مجاز است.');
    $enabled = $body['enabled'] ?? null;
    if (!is_bool($enabled)) throw new ClassroomError(400, 'نوع دسترسی معتبر نیست.');
    if ($enabled) $lesson['guest'] = ['token'=>bin2hex(random_bytes(16)), 'by'=>(int)($actor['id'] ?? 0), 'at'=>$now];
    else unset($lesson['guest']);
    $s->put('lesson', $lesson['id'], $lesson);
    return ['guest'=>cl_guest_state($lesson, $class)];
}

const CL_WAKE_MODES = ['live', 'idle', 'system'];

function cl_wake_mode(array $lesson): string
{
    $mode = $lesson['wake_mode'] ?? null;
    return in_array($mode, CL_WAKE_MODES, true) ? $mode : 'live';
}

function cl_wake_control(array $lesson, array $actor): bool
{
    // This is a teaching choice for this bell, not a per-device preference or a global admin setting.
    return cl_lesson_teacher($lesson, $actor);
}

function cl_set_wake(ClassroomStore $s, array $lesson, array $actor, array $body): array
{
    if (!cl_wake_control($lesson, $actor)) throw new ClassroomError(403, 'این تنظیم فقط در اختیار دبیر همین زنگ است.');
    $mode = $body['mode'] ?? null;
    if (!in_array($mode, CL_WAKE_MODES, true)) throw new ClassroomError(400, 'حالت روشن‌ماندن صفحه معتبر نیست.');
    $sid = $body['sid'] ?? null;
    if (!cl_match_transport($lesson, $body) || !cl_sid($sid) || ($lesson['staff'][$actor['identity']] ?? null) !== $sid) {
        throw new ClassroomError(409, 'اتصال دبیر عوض شده است؛ دوباره وارد کلاس شو.');
    }
    if ($mode !== cl_wake_mode($lesson)) {
        $lesson['wake_mode'] = $mode;
        $s->put('lesson', $lesson['id'], $lesson);
    }
    return ['wakeMode'=>$mode];
}

const CL_SCREEN_LEASE = 40;

function cl_screen_state(array $cfg, array $lesson): ?array
{
    $owner = $lesson['screen'] ?? null;
    return $owner && cl_screen_eligible($cfg, $lesson, $owner['identity'], $owner['sid'])
        ? ['identity'=>$owner['identity'],'sid'=>$owner['sid']] : null;
}

function cl_refresh_screen(array &$lesson, array $cfg, array $peers, int $now): void
{
    $owner = $lesson['screen'] ?? null;
    if (!$owner) return;
    $id = $owner['identity'];
    $peer = $peers[$id] ?? [];
    if (!cl_screen_eligible($cfg, $lesson, $id, $owner['sid']) || ($peer['sid'] ?? null) !== $owner['sid']) {
        unset($lesson['screen']);
        return;
    }
    $tracks = $peer['tracks'] ?? [];
    foreach (is_array($tracks) ? $tracks : [] as $track) {
        if (is_array($track) && cl_track_source($track['source'] ?? null) === 'SCREEN_SHARE') {
            $lesson['screen']['until'] = $now + CL_SCREEN_LEASE;
            return;
        }
    }
    if ($owner['until'] <= $now) unset($lesson['screen']);
}

/** One presenter per transport. Revoke an old source before assigning a new one. */
function cl_set_screen(ClassroomStore $s, array $cfg, array $lesson, array $actor, array $body, int $now, callable $rpc): array
{
    $enable = $body['enabled'] ?? null;
    $target = $body['identity'] ?? null;
    if (!is_bool($enable) || ($target !== null && !cl_media_identity($target, true))) {
        throw new ClassroomError(400, 'وضعیت یا شرکت‌کنندهٔ اشتراک صفحه معتبر نیست.');
    }
    $staff = cl_is_staff($actor);
    if (!$staff && ($enable || $target !== null || !cl_pupil_screen_enabled($cfg))) {
        throw new ClassroomError(403, 'فقط دبیر یا مسئول می‌تواند اجازهٔ اشتراک صفحه بدهد.');
    }
    if ($target !== null && !cl_pupil_screen_enabled($cfg)) throw new ClassroomError(403, 'اشتراک صفحهٔ دانش‌آموز در تنظیمات فعال نیست.');
    if ($enable && !cl_screen_enabled($cfg, $lesson)) throw new ClassroomError(409, 'اشتراک صفحه در این اتاق فعال نیست.');
    $sid = $body['sid'] ?? null;
    if (!cl_entered($lesson, $actor, $sid, $now) || ($staff && ($lesson['staff'][$actor['identity']] ?? null) !== $sid)) {
        throw new ClassroomError(409, 'ورود حساب هنوز تأیید نشده است.');
    }
    $id = $target ?? $actor['identity'];
    if ($target !== null) {
        $sid = $body['targetSid'] ?? null;
        if (!cl_entered($lesson, ['identity'=>$id], $sid, $now)) throw new ClassroomError(409, 'اتصال دانش‌آموز عوض شده یا هنوز تأیید نشده است.');
    }
    $room = $lesson['room'];
    $owner = cl_screen_state($cfg, $lesson);
    $mine = ['identity'=>$id,'sid'=>$sid];
    if ($owner && $owner !== $mine) throw new ClassroomError(409, 'اشتراک صفحه در اختیار ارائه‌دهندهٔ دیگری است.');
    if (!$enable && !$owner) return ['screen'=>null];
    if (!$owner) unset($lesson['screen']);
    $lesson['screen_used'] = true;
    if (!$enable) {
        unset($lesson['screen']);
        // Persist denial before calling the SFU; its next presence sample can retry a failed release.
        $s->put('lesson', $lesson['id'], $lesson);
    }
    $peers = cl_live_media_peers($rpc('ListParticipants', $room, ['room'=>$room]), $lesson['recorder'] ?? null);
    if ($enable) {
        if (($peers[$id]['sid'] ?? null) !== $sid) throw new ClassroomError(409, 'اتصال ارائه‌دهنده عوض شده است.');
        if (!$owner && !cl_sync_media($cfg, $lesson, $peers, $rpc, true, $now)) throw cl_media_bad_reply();
        $lesson['screen'] = $mine + ['until'=>$now + CL_SCREEN_LEASE];
        $s->put('lesson', $lesson['id'], $lesson);
        $confirmed = cl_sync_media($cfg, $lesson, [$id=>$peers[$id]], $rpc, true, $now);
        if (!$confirmed) unset($lesson['screen']);
    } else $confirmed = cl_sync_media($cfg, $lesson, $peers, $rpc, true, $now);
    if (!$confirmed) $lesson['media_pending'] = true;
    $s->put('lesson', $lesson['id'], $lesson);
    if (!$confirmed) throw cl_media_bad_reply();
    return ['screen'=>cl_screen_state($cfg, $lesson)];
}

function cl_finish_lesson(ClassroomStore $s, array $cfg, array $lesson, int $now): void
{
    $s->tx(static function () use ($s, $cfg, $lesson, $now) {
        $id = $lesson['id'];
        cl_rec_finish($s, $cfg, $lesson, $now);
        $s->delete('active', (string)$lesson['class_id']);
        if (cl_is_friday_test($lesson) || $lesson['started'] === null) {
            $s->delete('lesson', $id);
        } else {
            $lesson['ended'] = min($now, $lesson['deadline']);
            foreach (['sample','transport_at','room','pulses','seen','staff','deadline','last_attempt','event_received','profiles','profiles_at','access','camera_codec','media_pending','screen','screen_used','wake_mode','recorder','recording_consent'] as $key) unset($lesson[$key]);
            $lesson['phase'] = 'finished';
            // This bell's recipients get the same rule even if settings change while notices are queued.
            $lesson['attendance_min_minutes'] = cl_attendance_minimum($cfg);
            $s->put('lesson', $id, $lesson);
            $key = sprintf('%012d:%s', $lesson['created'], $id);
            $entry = array_intersect_key($lesson, array_flip(['id','class_id','class_name','year','date','period','subject','teacher_name','active_seconds','started','ended','repeat_of']));
            $s->put('reports', $key, $entry);
            $s->put('reports:teacher-' . $lesson['teacher'], $key, $entry);
            $providers = array_values(array_filter(['bale','rubika','telegram'], static fn($p) => ($cfg['notify_school_' . $p] ?? false) === true));
            if (!empty(cl_manager_context()['portal']) && $lesson['active_seconds'] > 0) {
                $s->put('portal-outbox', $id, array_intersect_key($lesson, array_flip([
                    'id','phase','year','class_id','class_name','subject','date','period','started','ended','active_seconds',
                    'repeat_of','attendance_min_minutes','first_seen','seconds','roster',
                ])));
            } elseif ($providers && $lesson['active_seconds'] > 0) $s->put('host-pending', $id, ['providers'=>$providers]);
            // A finished bell keeps its board and book readable for a while: the teacher who was
            // disconnected can still open the class and see what was written. The purge itself is
            // driven by cl_purge_finished() on the next sample (see below).
            $s->put('lesson', $id, $lesson + ['board_keep_until'=>$now + CL_TEACHER_BOARD_KEEP]);
        }
        // Only a bell that never started has nothing to keep. A real finished bell is purged later.
        if (cl_is_friday_test($lesson) || $lesson['started'] === null) cl_clear_activity($s, $id);
    });
    cl_clear_files($lesson['id']);
}

function cl_close_lesson(ClassroomStore $s, array $cfg, array $lesson, int $now, callable $rpc): void
{
    cl_pause($lesson, 'closing');
    cl_retire_transport($s, $cfg, $lesson, $now, $rpc);
}

/** Put every pupil out of the room once, keeping the room open for a returning teacher. */
function cl_evict_pupils(array $lesson, int $now, callable $rpc): bool
{
    if (($lesson['room'] ?? null) === null) return true;
    try { $observed = cl_room_presence($lesson, $now, $rpc, $peers); }
    catch (ClassroomError $error) { return false; }
    $ok = true;
    foreach ($observed as $identity=>$sid) {
        // Pupils and guests leave together when the teacher-outage grace expires.
        if (!cl_media_identity($identity, true) && !cl_guest_identity($identity)) continue;
        try { $rpc('RemoveParticipant', $lesson['room'], ['room'=>$lesson['room'], 'identity'=>$identity]); }
        catch (ClassroomError $error) { if ($error->status !== 409) $ok = false; }
    }
    return $ok;
}

/** Purge the finished bells of one class whose keep window elapsed (called on the idle path). */
function cl_purge_finished_for(ClassroomStore $s, int $classId, int $now): int
{
    $purged = 0;
    foreach ($s->scan('lesson') as $row) {
        if (($row['class_id'] ?? null) !== $classId || ($row['phase'] ?? null) !== 'finished') continue;
        if (cl_purge_finished($s, $row, $now)) $purged++;
    }
    return $purged;
}

/** Final cleanup of a finished bell: its board, book, ink and scratch files are released. */
function cl_purge_finished(ClassroomStore $s, array $lesson, int $now): bool
{
    $until = $lesson['board_keep_until'] ?? null;
    if ($lesson['phase'] !== 'finished' || !is_int($until) || $now < $until) return false;
    cl_clear_activity($s, $lesson['id']);
    cl_clear_files($lesson['id']);
    unset($lesson['board_keep_until']);
    $s->put('lesson', $lesson['id'], $lesson);
    return true;
}
