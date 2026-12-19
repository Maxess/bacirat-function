<?php
declare(strict_types=1);
require __DIR__ . '/../school-addon/upload/online-classroom/events.php';
require __DIR__ . '/../school-addon/upload/online-classroom/reports.php';

function must(bool $ok, string $why): void { if (!$ok) throw new RuntimeException($why); }
function denied(int $status, callable $call): void {
    try { $call(); } catch (ClassroomError $error) { must($error->status === $status, 'incorrect denial: ' . $error->status . ' ' . $error->getMessage()); return; }
    throw new RuntimeException('expected refusal');
}
$dsn = getenv('MPM_TEST_DSN') ?: 'sqlite::memory:';
$mysql = $dsn !== 'sqlite::memory:';
if ($mysql && !preg_match('/^mysql:host=127\.0\.0\.1;port=[0-9]+;dbname=mpm_fixture_[a-z0-9_]+;charset=utf8mb4$/D', $dsn)) throw new RuntimeException('Disposable database required');
$db = new PDO($dsn, getenv('MPM_TEST_USER') ?: null, getenv('MPM_TEST_PASSWORD') ?: null, [PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION,PDO::ATTR_EMULATE_PREPARES=>false]);
if ($mysql && $db->query('SHOW TABLES')->fetchColumn()) throw new RuntimeException('Use an empty disposable database');
$table = 'mtg_plug_store_' . str_repeat('b', 32);
$db->exec("CREATE TABLE `$table` (bucket VARCHAR(80), item VARCHAR(120), payload MEDIUMTEXT, PRIMARY KEY(bucket,item))");
foreach ([
    "CREATE TABLE academic_years (id INT PRIMARY KEY,year_name VARCHAR(32),is_default INT,status INT)",
    "CREATE TABLE settings (key_name VARCHAR(100),key_value VARCHAR(100))",
    "CREATE TABLE classes (id INT PRIMARY KEY,name VARCHAR(100),academic_year VARCHAR(32))",
    "CREATE TABLE students (id INT PRIMARY KEY,first_name VARCHAR(100),last_name VARCHAR(100),class_name VARCHAR(100),academic_year VARCHAR(32),status VARCHAR(15))",
    "CREATE TABLE teachers (id INT PRIMARY KEY,full_name VARCHAR(100),academic_year VARCHAR(32),status INT,is_deputy INT)",
    "CREATE TABLE admins (id INT PRIMARY KEY,name VARCHAR(100),role VARCHAR(100),permissions VARCHAR(100),status INT)",
    "CREATE TABLE class_schedules (id INT PRIMARY KEY,teacher_id INT,class_name VARCHAR(100),academic_year VARCHAR(32),day_of_week VARCHAR(32),period_num VARCHAR(32),subject_name VARCHAR(100))",
    "CREATE TABLE bale_bot_users (bale_chat_id VARCHAR(80),student_id INT)",
    "CREATE TABLE telegram_bot_users (telegram_chat_id VARCHAR(80),student_id INT)",
    "INSERT INTO academic_years VALUES (1,'۱۴۰۵-۱۴۰۶',1,1)",
    "INSERT INTO settings VALUES ('current_academic_year','1405/1406')",
    "INSERT INTO classes VALUES (10,'هفتم ۱','1405/1406'),(20,'هشتم ۱','1405/1406')",
    "INSERT INTO students VALUES (1,'اول','هفتمی','هفتم1','1405/1406','active'),(2,'دوم','هفتمی','هفتم2','1405/1406','active'),\n       (3,'سوم','هشتمی','هشتم1','1405/1406','active'),(4,'چهارم','قدیمی','هفتم1','1404/1405','active'),\n       (5,'پنجم','غیرفعال','هفتم1','1405/1406','inactive'),(6,'ششم','نهمی','نهم','1405/1406','active')",
    "INSERT INTO teachers VALUES (1,'دبیر ریاضی',NULL,1,0)",
    "INSERT INTO admins VALUES (1,'مدیر','super_admin','[]',1)",
] as $statement) $db->exec($statement);
$s = new ClassroomStore($db, $table);
$year = cl_current_year($db);
$t = (new DateTimeImmutable('2026-11-18 08:30:00', new DateTimeZone('Asia/Tehran')))->getTimestamp();
$teacher = cl_school_user($db, ['teacher_id'=>1], $year);
$manager = cl_school_user($db, ['admin_id'=>1], $year);
$student7a = cl_school_user($db, ['student_id'=>1], $year);
$student7b = cl_school_user($db, ['student_id'=>2], $year);
$student8 = cl_school_user($db, ['student_id'=>3], $year);

// Grade parsing drives both roster and access for virtual classes.
must(cl_grade_number('هفتم1') === 7 && cl_grade_number('هفتم ۲') === 7 && cl_grade_number('پایه یازدهم-۳') === 11
    && cl_grade_number('دوازدهم') === 12 && cl_grade_number('دهم ریاضی') === 10 && cl_grade_number('7/1') === 7
    && cl_grade_number('۹ / ۲') === 9 && cl_grade_number('پژوهش الف') === null && cl_grade_number('71') === null,
    'grade numbers resolve from words and numeric names; unknown names stay unknown');
must(cl_grade_number('یازدهم') === 11 && cl_grade_number('دوازدهم') === 12, 'longest grade words win over «دهم»');

$cfg = ['room_prefix'=>'test-' . str_repeat('b', 20), 'site_origin'=>'https://school.example.test',
    'signal_url'=>'wss://media.example.test', 'api_key'=>str_repeat('a',24), 'api_secret'=>str_repeat('b',64),
    'max_participants'=>4];

// Settings-gated creation: nothing works while both activators are off.
denied(409, fn()=>cl_create_xclass($s, $cfg, $year, 'grade', 7, $teacher));
denied(409, fn()=>cl_create_xclass($s, $cfg, $year, 'general', 0, $teacher));
denied(403, fn()=>cl_create_xclass($s, ['grade_classes'=>true,'general_class'=>true] + $cfg, $year, 'grade', 7, $student7a));

$cfg['grade_classes'] = true;
$g7 = cl_create_xclass($s, $cfg, $year, 'grade', 7, $teacher);
must($g7['id'] === 2000000007 && $g7['name'] === 'کلاس پایه‌ای هفتم' && $g7['kind'] === 'grade'
    && $g7['grade'] === 7 && $g7['year'] === $year, 'created grade class reserves its band id and carries its grade');
denied(400, fn()=>cl_create_xclass($s, $cfg, $year, 'grade', 13, $teacher));
denied(409, fn()=>cl_create_xclass($s, $cfg, $year, 'general', 0, $teacher));
$again = cl_create_xclass($s, $cfg, $year, 'grade', 7, $manager);
must($again === $g7, 'repeated creation refreshes the same class instead of duplicating it');

$cfg['general_class'] = true;
$general = cl_create_xclass($s, $cfg, $year, 'general', 0, $teacher);
must($general['id'] === 2000000020 && $general['name'] === 'کلاس کلی' && $general['kind'] === 'general' && $general['grade'] === null,
    'the general class is one school-wide room');

// Virtual classes join the school list only while their activator is on and their year matches.
$all = cl_all_classes($s, $cfg, $db, $year);
must(array_keys($all) === [10, 20, 2000000007, 2000000020], 'virtual classes sit beside school classes');
must(array_keys(cl_all_classes($s, ['grade_classes'=>true, 'general_class'=>false] + $cfg, $db, $year)) === [10, 20, 2000000007], 'each activator gates its own kind');
must(cl_all_classes($s, $cfg, $db, '1404/1405') === cl_classes($db, '1404/1405'), 'virtual classes never leak into another year');

// Access rules: grade-by-grade, and the general class for everyone.
must(cl_access_class($db, $g7, $student7a) && cl_access_class($db, $g7, $student7b), 'grade-matched pupils enter their grade class');
must(!cl_access_class($db, $g7, $student8), 'a pupil of another grade does not enter this grade class');
must(cl_access_class($db, $general, $student7a), 'every pupil enters the general class');
must(cl_access_class($db, $general, $student8), 'every grade reaches the general class');
must(cl_access_class($db, $g7, $teacher) && cl_access_class($db, $general, $manager), 'staff hold both kinds');
must(!cl_access_class($db, $all[10], $student8) && cl_access_class($db, $all[10], $student7a), 'school classes keep their own rules');

// Rosters: the grade class gathers the whole grade across class names; the general class gathers all.
must(array_keys(cl_roster($db, $g7)) === ['student-1', 'student-2'], 'grade roster matches every active pupil of that grade');
$generalRoster = array_keys(cl_roster($db, $general)); sort($generalRoster);
must($generalRoster === ['student-1', 'student-2', 'student-3', 'student-6'], 'the general roster is every active pupil of the year');
must(!isset(cl_roster($db, $g7)['student-4']) && !isset(cl_roster($db, $g7)['student-5']),
    'old-year and inactive pupils stay out of virtual rosters');

// The bell: one explicit start choice, no subject selection, and the attendance title.
$schedule = cl_staff_schedule($s, $cfg, $g7, $teacher, $t);
must(count($schedule['choices']) === 1 && $schedule['choices'][0]['id'] === 'virtual' && !$schedule['timed'],
    'a virtual class offers exactly one start and never a timetable slot');
$ctx = ['write_runtime'=>static function (): void {}];
$live = $sfu = [];
$rpc = static function ($method,$room,$payload) use (&$sfu): array {
    if ($method === 'CreateRoom') { $sfu[$room] = []; return []; }
    if ($method === 'DeleteRoom') { unset($sfu[$room]); return []; }
    if ($method === 'ListParticipants') return ['participants'=>array_values($sfu[$room] ?? [])];
    if ($method === 'UpdateParticipant') return $sfu[$room][$payload['identity']] ?? throw new ClassroomError(409, 'gone');
    return [];
};
denied(403, fn()=>cl_open_lesson($s, $ctx, $cfg, $g7, $student7a, ['slot'=>'virtual'], $t, $rpc));
$lesson = cl_open_lesson($s, $ctx, $cfg, $g7, $teacher, ['slot'=>'virtual'], $t, $rpc);
must($lesson['subject'] === 'کلاس پایه‌ای' && $lesson['period'] === 'زنگ کلاس' && $lesson['slot'] === 0,
    'the grade bell carries «کلاس پایه‌ای» and no subject choice');
must(array_keys($lesson['roster']) === ['student-1', 'student-2'], 'the open bell records the grade roster');
must(str_contains(cl_attendance_text($lesson, 1), 'کلاس پایه‌ای هفتم · کلاس پایه‌ای · زنگ کلاس'),
    'the attendance message titles the grade class and reads «کلاس پایه‌ای» as its subject');
$generalLesson = cl_open_lesson($s, $ctx, $cfg, $general, $teacher, ['slot'=>'virtual'], $t, $rpc);
$generalBellRoster = array_keys($generalLesson['roster']); sort($generalBellRoster);
must($generalLesson['subject'] === 'کلاس کلی' && $generalBellRoster === ['student-1', 'student-2', 'student-3', 'student-6'],
    'the general bell carries «کلاس کلی» and the whole-school roster');
must(str_contains(cl_attendance_text($generalLesson, 1), 'کلاس کلی'), 'attendance subject reads «کلاس کلی»');
must($lesson['id'] !== $generalLesson['id'], 'grade and general bells are distinct lessons');

// Presence reconciles like any other bell: with no timetable owner, any holding teacher supervises.
$sfu[$lesson['room']] = ['teacher-1'=>['sid'=>'PA_T', 'identity'=>'teacher-1', 'state'=>'ACTIVE']];
cl_touch($s, cl_active($s, $g7['id']), $teacher, ['lesson'=>$lesson['id'], 'epoch'=>cl_epoch($lesson), 'sid'=>'PA_T'], $t + 1);
cl_event_apply($s, $cfg, ['event'=>'participant_joined', 'room'=>['name'=>$lesson['room']],
    'participant'=>['identity'=>'teacher-1', 'sid'=>'PA_T']], $t + 1, $rpc);
$running = cl_reconcile($s, $cfg, $g7, cl_active($s, $g7['id']), $t + 2, $rpc);
must(($running['phase'] ?? null) === 'live' && ($running['staff']['teacher-1'] ?? null) === 'PA_T',
    'the holding teacher supervises a virtual bell without any timetable assignment');

// Disabling an activator hides the class but keeps its record and lessons untouched.
$hidden = cl_all_classes($s, ['general_class'=>false] + $cfg, $db, $year);
must(!isset($hidden[2000000020]) && isset($hidden[2000000007]), 'a switched-off kind disappears from the class list');

echo "PASS virtual grade/general classes: settings-gated creation, grade-by-grade and school-wide access, rosters without subject choice, attendance titles\n";
