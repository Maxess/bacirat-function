<?php
declare(strict_types=1);
require_once __DIR__ . '/activity.php';

/**
 * Capacity estimator for the plugin manager.
 *
 * It measures the live classes and the people in them (store pulses + one
 * ListParticipants sample per live room) and asks the media server for its real
 * RAM/CPU through the authenticated /capacity endpoint. The remaining-capacity
 * number is an estimate from the published 180-pupil load test (2 vCPU / 4 GiB:
 * 40.7% CPU and a 946.8 MiB peak with 189 humans + 25 microphones), never a
 * guarantee. Disconnecting users is the last resort of resource pressure, so
 * the estimate always keeps a safety margin.
 */

const CL_CAP_CPU_BASE = 0.12;        // cores: system + LiveKit + edge, idle
const CL_CAP_CPU_USER = 0.0022;      // cores per listening participant
const CL_CAP_CPU_MIC = 0.010;        // cores per open microphone
const CL_CAP_CPU_CAMERA = 0.008;     // cores per webcam stream
const CL_CAP_CPU_SCREEN = 0.006;     // cores per screen share
const CL_CAP_CPU_BOARD = 0.002;      // cores per actively synced board
const CL_CAP_RAM_BASE = 380.0;       // MiB: system + services
const CL_CAP_RAM_USER = 2.4;         // MiB per participant
const CL_CAP_RAM_PUBLISH = 3.0;      // MiB per publishing stream
const CL_CAP_RAM_RECORDER = 40.0;    // MiB while the recorder renders
const CL_CAP_CPU_CEILING = 0.70;     // never plan past 70% of the cores
const CL_CAP_RAM_CEILING = 0.80;     // never plan past 80% of available RAM

function cl_capacity_lessons(ClassroomStore $s, int $now): array
{
    $live = [];
    foreach ($s->rows('lesson', 400) as $id => $row) {
        if (!is_array($row) || !is_string($row['id'] ?? null)) continue;
        $phase = $row['phase'] ?? '';
        $running = in_array($phase, ['reserved', 'starting', 'live', 'waiting-teacher', 'paused'], true);
        if (!$running || (int)($row['deadline'] ?? 0) <= $now) continue;
        // Raw lesson rows keep only pulse placeholders beside them; read the merged view.
        $row = $s->get('lesson', (string)$id) ?? $row;
        $pulses = [];
        foreach (($row['pulses'] ?? []) as $who => $pulse) {
            if (is_array($pulse) && (int)($pulse['at'] ?? 0) >= $now - 30 && cl_media_identity((string)$who)) {
                $pulses[(string)$who] = $pulse;
            }
        }
        $staff = array_filter(array_keys($row['staff'] ?? []), 'is_string');
        $live[] = [
            'id' => $row['id'], 'phase' => $phase, 'room' => $row['room'] ?? null,
            'class_id' => (int)($row['class_id'] ?? 0), 'year' => $row['year'] ?? null,
            'deadline' => (int)($row['deadline'] ?? 0), 'sample' => (int)($row['sample'] ?? 0),
            'present' => count($pulses), 'present_staff' => count(array_intersect(array_keys($pulses), $staff)),
            'roster' => count($row['roster'] ?? []), 'pulses' => $pulses,
        ];
    }
    return $live;
}

/** Parse one ListParticipants reply without the classroom flow's strict peer caps. */
function cl_capacity_peers(array $reply): array
{
    $people = $reply['participants'] ?? [];
    if (!is_array($people)) return [];
    $count = ['humans' => 0, 'mic' => 0, 'camera' => 0, 'screen' => 0, 'recording' => false];
    foreach ($people as $person) {
        if (!is_array($person)) continue;
        $id = (string)($person['identity'] ?? '');
        if (preg_match('/^recorder-[a-f0-9]{32}$/D', $id)) { $count['recording'] = true; continue; }
        if (!cl_media_identity($id)) continue;
        if (!in_array($person['state'] ?? null, ['ACTIVE', 2], true)) continue;
        $count['humans']++;
        foreach ((array)($person['tracks'] ?? []) as $track) {
            $source = cl_track_source(is_array($track) ? ($track['source'] ?? null) : null);
            if ($source === 'MICROPHONE') $count['mic']++;
            elseif ($source === 'CAMERA') $count['camera']++;
            elseif ($source === 'SCREEN_SHARE') $count['screen']++;
        }
    }
    return $count;
}

/** One ListRooms call plus one ListParticipants per live room; partial failure stays visible. */
function cl_capacity_server(array $cfg, array $lessons): array
{
    $rooms = [];
    $warnings = [];
    $totals = ['humans' => 0, 'mic' => 0, 'camera' => 0, 'screen' => 0, 'recording' => false];
    try {
        $list = cl_rpc($cfg, '', 'ListRooms', []);
    } catch (ClassroomError $error) {
        return ['rooms' => [], 'totals' => $totals, 'known' => false,
            'warnings' => ['سرور رسانه به فهرست اتاق‌ها پاسخ نداد؛ شمارش فقط از دفتر کلاس است.']];
    }
    $known = [];
    foreach ((array)($list['rooms'] ?? []) as $room) {
        if (is_array($room) && is_string($room['name'] ?? null)) {
            $known[$room['name']] = (int)($room['numParticipants'] ?? $room['num_participants'] ?? 0);
        }
    }
    foreach ($lessons as $lesson) {
        $room = $lesson['room'];
        if (!is_string($room) || $room === '') continue;
        if (!array_key_exists($room, $known)) continue;
        try {
            $count = cl_capacity_peers(cl_rpc($cfg, $room, 'ListParticipants', ['room' => $room]));
        } catch (ClassroomError $error) {
            $warnings[] = 'شمارش زندهٔ اتاق ' . $room . ' در دسترس نبود؛ از دفتر کلاس شمرده شد.';
            continue;
        }
        $rooms[$room] = $count;
        foreach (['humans', 'mic', 'camera', 'screen'] as $key) $totals[$key] += $count[$key];
        $totals['recording'] = $totals['recording'] || $count['recording'];
    }
    $liveRooms = array_column($lessons, 'room');
    foreach ($known as $room => $people) {
        if ($people > 0 && !in_array($room, $liveRooms, true)) {
            $warnings[] = 'اتاق ' . $room . ' روی سرور باز است اما زنگِ بازی در دفتر ندارد (احتمالاً بازمانده).';
        }
    }
    return ['rooms' => $rooms, 'totals' => $totals, 'known' => true, 'warnings' => $warnings];
}

function cl_capacity_metrics(array $cfg): ?array
{
    $ch = curl_init($cfg['api_url'] . '/capacity');
    curl_setopt_array($ch, [
        CURLOPT_HTTPHEADER => ['Authorization: Bearer ' . cl_jwt($cfg, ['capacity' => true], 45)],
        CURLOPT_RETURNTRANSFER => true, CURLOPT_FOLLOWLOCATION => false,
        CURLOPT_CONNECTTIMEOUT_MS => 2500, CURLOPT_TIMEOUT_MS => 6000,
    ]);
    $response = curl_exec($ch);
    $status = (int)curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    unset($ch);
    $body = is_string($response) ? json_decode($response, true) : null;
    return $status === 200 && is_array($body) && ($body['ok'] ?? null) === true ? $body : null;
}

function cl_capacity_estimate(array $live, ?array $server, ?array $metrics, array $cfg): array
{
    $humans = $mic = $camera = $screen = 0;
    $boards = 0;
    foreach ($live as $lesson) {
        $counted = $server['known'] && is_string($lesson['room'] ?? null) && isset($server['rooms'][$lesson['room']]);
        $humans += $counted ? $server['rooms'][$lesson['room']]['humans'] : $lesson['present'];
        if ($lesson['sample'] > 0) $boards++;
    }
    if ($server['known']) {
        $mic = $server['totals']['mic'];
        $camera = $server['totals']['camera'];
        $screen = $server['totals']['screen'];
    }
    $classes = count($live);
    $recording = $server['totals']['recording'] ?? false;
    $cores = CL_CAP_CPU_BASE + CL_CAP_CPU_USER * $humans + CL_CAP_CPU_MIC * $mic
        + CL_CAP_CPU_CAMERA * $camera + CL_CAP_CPU_SCREEN * $screen + CL_CAP_CPU_BOARD * $boards;
    $ramMib = CL_CAP_RAM_BASE + CL_CAP_RAM_USER * $humans + CL_CAP_RAM_PUBLISH * ($mic + $camera + $screen)
        + ($recording ? CL_CAP_RAM_RECORDER : 0.0);
    $warnings = $server['warnings'] ?? [];
    $perUser = CL_CAP_CPU_USER + ($humans > 0 ? CL_CAP_CPU_MIC * ($mic / $humans) : 0.0)
        + CL_CAP_CPU_CAMERA * ($humans > 0 ? $camera / $humans : 0.0);
    $perUserRam = CL_CAP_RAM_USER + ($humans > 0 ? CL_CAP_RAM_PUBLISH * (($mic + $camera + $screen) / $humans) : 0.0);
    $byCpu = $byRam = null;
    if (is_array($metrics)) {
        $count = max(1, (int)$metrics['cpu']['count']);
        $freeCores = CL_CAP_CPU_CEILING * $count - min($cores, $count * 2);
        $byCpu = $freeCores > 0 ? (int)floor($freeCores / max(0.0005, $perUser)) : 0;
        $availableMib = ($metrics['mem']['available'] ?? 0) / 1048576;
        $swapUsed = ($metrics['mem']['swap_total'] ?? 0) - ($metrics['mem']['swap_free'] ?? 0);
        if ($swapUsed > 0) {
            $warnings[] = 'بخشی از swap در حال استفاده است؛ سرور زیر فشار حافظه است و تخمین نصف شد.';
        }
        $usableMib = CL_CAP_RAM_CEILING * $availableMib * ($swapUsed > 0 ? 0.5 : 1.0);
        $byRam = (int)floor($usableMib / max(0.5, $perUserRam));
        if (($metrics['disk']['free'] ?? 0) < 2 * 1024 * 1024 * 1024 && $recording) {
            $warnings[] = 'فضای دیسک برای ضبط کم است (کمتر از ۲ گیگابایت).';
        }
    } else {
        $warnings[] = 'معیارهای RAM/CPU سرور در دسترس نیست؛ سرور رسانه را با install.py capacity به‌روز کن.';
    }
    $roomLeft = 0;
    $max = (int)($cfg['max_participants'] ?? 0);
    foreach ($live as $lesson) {
        $left = $server['known'] && isset($server['rooms'][$lesson['room'] ?? ''])
            ? max(0, $max - $server['rooms'][$lesson['room']]['humans']) : max(0, $max - $lesson['present']);
        $roomLeft += $left;
    }
    $more = $roomLeft;
    foreach ([$byCpu, $byRam] as $bound) if ($bound !== null) $more = min($more, max(0, $bound));
    $avg = $classes > 0 ? max(1, (int)ceil($humans / $classes)) : 1;
    return [
        'humans' => $humans, 'mic' => $mic, 'camera' => $camera, 'screen' => $screen,
        'classes' => $classes, 'boards' => $boards, 'recording' => $recording,
        'model_cores' => round($cores, 3), 'model_ram_mib' => (int)round($ramMib),
        'by_cpu' => $byCpu, 'by_ram' => $byRam, 'by_rooms' => $roomLeft,
        'more_users' => $more, 'more_classes' => (int)floor($more / $avg), 'avg_class' => $avg,
        'warnings' => $warnings,
    ];
}

function cl_capacity_meter(string $label, float $used, float $total, string $unit): string
{
    $percent = $total > 0 ? min(100, max(0, 100 * $used / $total)) : 0;
    $number = $unit === 'GiB'
        ? number_format($used / 1073741824, 1) . ' / ' . number_format($total / 1073741824, 1) . ' گیگ'
        : number_format($used, 0) . ' / ' . number_format($total, 0) . ' ' . $unit;
    return '<div class="mb-2"><strong>' . htmlspecialchars($label, ENT_QUOTES) . '</strong> '
        . '<span dir="ltr">' . htmlspecialchars($number, ENT_QUOTES) . '</span>'
        . '<div style="background:#e5e7eb;border-radius:6px;height:10px"><div style="background:'
        . ($percent > 85 ? '#b91c1c' : ($percent > 70 ? '#d97706' : '#15803d'))
        . ';height:10px;border-radius:6px;width:' . htmlspecialchars((string)(int)$percent, ENT_QUOTES) . '%"></div></div></div>';
}

function cl_capacity_html(array $live, ?array $metrics, array $estimate, array $classes, array $cfg): string
{
    $html = '<section class="card mb-3" id="classroom-capacity"><h3>تخمین ظرفیت کلاس‌های مجازی</h3>';
    $html .= '<p>کلاس‌های فعال: <strong>' . (int)$estimate['classes'] . '</strong> · حاضرین: <strong>'
        . (int)$estimate['humans'] . '</strong> نفر · میکروفون باز: <strong>' . (int)$estimate['mic']
        . '</strong> · دوربین: <strong>' . (int)$estimate['camera'] . '</strong> · اشتراک صفحه: <strong>'
        . (int)$estimate['screen'] . '</strong>'
        . ($estimate['recording'] ? ' · <span style="color:#b45309">ضبط در حال اجرا</span>' : '') . '</p>';
    if (is_array($metrics)) {
        $mem = $metrics['mem'];
        $cpu = $metrics['cpu'];
        $html .= cl_capacity_meter('حافظهٔ سرور', $mem['total'] - $mem['available'], $mem['total'], 'GiB');
        $html .= cl_capacity_meter('پردازندهٔ سرور', (float)$cpu['used'] * $cpu['count'], (float)$cpu['count'], 'هسته');
        $html .= '<p class="text-muted">سنجش زندهٔ سرور: بار یک‌دقیقه‌ای '
            . htmlspecialchars((string)$cpu['load1'], ENT_QUOTES) . ' روی ' . (int)$cpu['count'] . ' هسته'
            . (($mem['swap_total'] ?? 0) > 0 ? ' · swap: ' . (int)round(($mem['swap_total'] - $mem['swap_free']) / 1048576) . ' مگابایت در حال استفاده' : '')
            . '</p>';
    } else {
        $html .= '<p class="text-muted">معیارهای زندهٔ سرور در دسترس نیست (مسیر /capacity روی سرور رسانه).</p>';
    }
    $html .= '<p><strong>تخمین جای خالی:</strong> تا حدود <strong>' . (int)$estimate['more_users']
        . ' کاربر دیگر</strong> (ترکیب فعلی صدا/تصویر) و تا حدود <strong>' . (int)$estimate['more_classes']
        . ' کلاس دیگر</strong> با میانگین ' . (int)$estimate['avg_class'] . ' نفر.'
        . ' محدودیت‌ها: اتاق‌ها ' . (int)$estimate['by_rooms']
        . ($estimate['by_cpu'] !== null ? ' · پردازنده ' . (int)$estimate['by_cpu'] : '')
        . ($estimate['by_ram'] !== null ? ' · حافظه ' . (int)$estimate['by_ram'] : '')
        . ' (تخمین مدل ' . htmlspecialchars((string)$estimate['model_cores'], ENT_QUOTES) . ' هسته و '
        . (int)$estimate['model_ram_mib'] . ' مگابایت برای بار فعلی؛ بر اساس آزمون بار ۱۸۰نفره و با حاشیهٔ ایمن ۳۰٪ — عدد تضمینی نیست).</p>';
    foreach ($estimate['warnings'] as $warning) {
        $html .= '<p style="color:#b45309">' . htmlspecialchars($warning, ENT_QUOTES) . '</p>';
    }
    $html .= '<table style="width:100%;border-collapse:collapse"><thead><tr>'
        . '<th style="text-align:right">کلاس</th><th style="text-align:right">حاضرین</th><th style="text-align:right">سقف اتاق</th><th style="text-align:right">جای خالی</th></tr></thead><tbody>';
    $max = (int)($cfg['max_participants'] ?? 0);
    foreach ($live as $lesson) {
        $name = $classes[$lesson['class_id']]['name'] ?? ('کلاس ' . $lesson['class_id']);
        $humans = $lesson['present'];
        $html .= '<tr><td>' . htmlspecialchars((string)$name, ENT_QUOTES) . ' <small>['
            . htmlspecialchars((string)$lesson['phase'], ENT_QUOTES) . ']</small></td><td>'
            . (int)$humans . '</td><td>' . (int)$max . '</td><td>' . max(0, $max - $humans) . '</td></tr>';
    }
    if (!$live) $html .= '<tr><td colspan="4">اکنون کلاس فعالی نیست.</td></tr>';
    $html .= '</tbody></table></section>';
    return $html;
}

function cl_capacity_page(bool $embed = false): void
{
    $s = cl_store();
    $now = time();
    $year = cl_current_year($s->db);
    $admin = cl_school_user($s->db, $_SESSION ?? [], $year);
    if ($admin['role'] !== 'admin' && ($admin['office'] ?? null) === null) {
        throw new ClassroomError(403, 'تخمین ظرفیت فقط برای مدیران مدرسه است.');
    }
    if (session_status() === PHP_SESSION_ACTIVE) session_write_close();
    $cfg = cl_config();
    $live = cl_capacity_lessons($s, $now);
    $server = cl_capacity_server($cfg, $live);
    $metrics = cl_capacity_metrics($cfg);
    $estimate = cl_capacity_estimate($live, $server, $metrics, $cfg);
    $classes = cl_classes($s->db, $year);
    $section = cl_capacity_html($live, $metrics, $estimate, $classes, $cfg);
    if ($embed) { echo $section; return; }
    echo '<!doctype html><html lang="fa" dir="rtl"><head><meta charset="utf-8">'
        . '<meta name="viewport" content="width=device-width,initial-scale=1">'
        . '<meta name="robots" content="noindex,nofollow"><title>تخمین ظرفیت کلاس مجازی</title>'
        . '<style>body{font-family:Tahoma,system-ui,sans-serif;background:#f3f4f6;margin:0;padding:24px}'
        . '.card{background:#fff;border:1px solid #e5e7eb;border-radius:12px;padding:16px;max-width:860px;margin:auto}'
        . 'table td,table th{border-bottom:1px solid #e5e7eb;padding:6px}.text-muted{color:#6b7280}</style></head><body>';
    echo '<div class="card"><p><a href="' . htmlspecialchars(cl_context()['base'], ENT_QUOTES) . '">بازگشت به مدیریت پلاگین</a></p></div>';
    echo '<div class="card">' . $section . '</div></body></html>';
}

// Entry point: runs only under the plugin manager context (route or embed);
// tests may include this file to reach the pure measurement/model functions.
if (isset($GLOBALS['MTAG_PLUGIN_CONTEXT'])) cl_capacity_page(($_GET['embed'] ?? '') === '1');
