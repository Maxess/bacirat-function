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
$table = 'mtg_plug_store_' . str_repeat('c', 32);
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
    "INSERT INTO students VALUES (1,'اول','هفتمی','هفتم1','1405/1406','active')",
    "INSERT INTO teachers VALUES (1,'دبیر ریاضی',NULL,1,0)",
    "INSERT INTO admins VALUES (1,'مدیر','super_admin','[]',1)",
    "INSERT INTO class_schedules VALUES (11,1,'هفتم1','1405/1406','چهارشنبه','زنگ ۱','ریاضی')",
] as $statement) $db->exec($statement);
$s = new ClassroomStore($db, $table);
$year = cl_current_year($db);
$t = (new DateTimeImmutable('2026-11-18 08:30:00', new DateTimeZone('Asia/Tehran')))->getTimestamp();
$teacher = cl_school_user($db, ['teacher_id'=>1], $year);
$student = cl_school_user($db, ['student_id'=>1], $year);
$classes = cl_classes($db, $year);
$first = $classes[10];

$GLOBALS['MTAG_PLUGIN_CONTEXT'] = ['pdo'=>$db, 'store'=>$table,
    'base'=>'https://school.example.test/school-plugins.php?plugin=school-classroom', 'csrf'=>'fixture-csrf'];

$ctx = ['write_runtime'=>static function (): void {}];
$runtime = null; $sfus = [];
$rpc = static function ($method,$room,$payload) use (&$sfus): array {
    if ($method === 'CreateRoom') { $sfus[$room] = []; return []; }
    if ($method === 'DeleteRoom') { unset($sfus[$room]); return []; }
    if ($method === 'ListParticipants') return ['participants'=>array_values($sfus[$room] ?? [])];
    if ($method === 'UpdateParticipant') {
        $peer = $sfus[$room][$payload['identity']] ?? throw new ClassroomError(409, 'gone');
        if (isset($payload['permission'])) {
            $p = $payload['permission'];
            $peer['permission'] = ['can_subscribe'=>$p['canSubscribe'], 'can_publish'=>$p['canPublish'],
                'can_publish_data'=>$p['canPublishData'], 'can_publish_sources'=>$p['canPublishSources'],
                'can_update_metadata'=>false, 'hidden'=>false, 'recorder'=>false, 'agent'=>false,
                'can_subscribe_metrics'=>false, 'can_manage_agent_session'=>false];
            $peer['tracks'] = [];
            $sfus[$room][$payload['identity']] = $peer;
        }
        return $peer;
    }
    return [];
};
$wire = function (string $room, array $participants) use (&$sfus): void {
    $sfus[$room] = [];
    foreach ($participants as $id=>$sid) $sfus[$room][$id] = ['sid'=>$sid,'identity'=>$id,'state'=>'ACTIVE'];
};
$bind = fn($l,$sid) => ['lesson'=>$l['id'],'epoch'=>cl_epoch($l),'sid'=>$sid];

$lesson = cl_open_lesson($s, $ctx, $cfg = ['room_prefix'=>'test-' . str_repeat('c', 20), 'site_origin'=>'https://school.example.test',
    'signal_url'=>'wss://media.example.test', 'api_key'=>str_repeat('a',24), 'api_secret'=>str_repeat('b',64), 'max_participants'=>4,
    'camera_share'=>true]
    , $first, $teacher, ['slot'=>11], $t, $rpc);
$room = $lesson['room'];
must(is_string($room) && $room !== '', 'the bell has a room');

// The guest toggle lives in the class menu and only staff may move it.
denied(403, fn()=>cl_set_guest_access($s, $cfg, $lesson, $first, $student, ['enabled'=>true], $t));
denied(400, fn()=>cl_set_guest_access($s, $cfg, $lesson, $first, $teacher, ['enabled'=>'yes'], $t));
$state = cl_set_guest_access($s, $cfg, $lesson, $first, $teacher, ['enabled'=>true], $t)['guest'];
must($state['enabled'] === true && is_string($state['url']) && preg_match('/[?&]guest=([a-f0-9]{32})\b/', $state['url'], $m) === 1,
    'enabling guest access shows a copyable link carrying one random token');
must(str_contains($state['url'], 'class=10'), 'the link names its class');
$lesson = cl_active($s, 10);
must(($lesson['guest']['token'] ?? null) === $m[1], 'the live bell holds the token');

// Direct entry: the token is the only key, and it is checked against this live bell.
$_SESSION = [];
denied(403, fn()=>cl_guest_login($s, $cfg, 10, str_repeat('0', 32)));
denied(403, fn()=>cl_guest_login($s, $cfg, 10, 'not-a-token'));
denied(403, fn()=>cl_guest_login($s, $cfg, 20, $m[1]));
$guest = cl_guest_login($s, $cfg, 10, $m[1]);
must(cl_guest_identity($guest['identity']) && $guest['identity'] === 'guest-1' && $guest['name'] === 'کاربر مهمان'
    && $guest['role'] === 'guest' && $guest['guest_class'] === 10, 'the guest enters directly as one anonymous named identity');
$again = cl_guest_login($s, $cfg, 10, $m[1]);
must($again['identity'] === $guest['identity'], 'the same session keeps the same guest identity');
must(cl_guest_identity('guest-1') && !cl_guest_identity('guest-0') && !cl_guest_identity('student-1') && !cl_guest_identity('guest-1x'),
    'guest identity grammar is strict');

// Session actor resolution: guests bind to their class, school accounts still win.
$resolved = cl_request_actor($s, $_SESSION, $year, 10);
must($resolved['identity'] === $guest['identity'], 'the guest session resolves for its own class');
denied(401, fn()=>cl_request_actor($s, $_SESSION, $year, 20));
must(cl_request_actor($s, ['student_id'=>1], $year, 10)['identity'] === 'student-1', 'a school login ignores the guest marker');
$guest = $resolved;
must(!cl_is_staff($guest), 'a guest is never staff');
must(cl_access_class($db, $first, $guest) && !cl_access_class($db, $classes[20], $guest), 'a guest reaches exactly its own class');

// The guest joins like a pupil: pulse, room sample, entered — while staff verification is unaffected.
$pulse = function ($actor, $sid, $n) use ($s, $bind) { $l = cl_active($s, 10); cl_touch($s, $l, $actor, $bind($l, $sid), $n); };
$pulse($teacher, 'PA_T', $t);
$pulse($guest, 'PA_G', $t);
$wire($room, ['teacher-1'=>'PA_T', 'guest-1'=>'PA_G']);
cl_event_apply($s, $cfg, ['event'=>'participant_joined', 'room'=>['name'=>$room],
    'participant'=>['identity'=>'teacher-1', 'sid'=>'PA_T']], $t + 1, $rpc);
$lesson = cl_reconcile($s, $cfg, $first, cl_active($s, 10), $t + 2, $rpc);
$lesson = cl_touch($s, $lesson, $guest, $bind($lesson, 'PA_G'), $t + 2);
must(cl_entered($lesson, ['identity'=>'guest-1'], 'PA_G', $t + 2), 'the guest becomes admitted on its own pulse and room presence');
must(!isset($lesson['seconds']['guest-1']), 'guests never earn attendance time');

// The class menu grants mic and camera to the guest identity, never the board pen.
$wire($room, ['teacher-1'=>'PA_T', 'guest-1'=>'PA_G']);
$lesson = cl_touch($s, cl_active($s, 10), $teacher, $bind(cl_active($s, 10), 'PA_T'), $t + 2);
$lesson['camera_codec'] = 'vp8';
$s->put('lesson', $lesson['id'], $lesson);
$access = cl_set_access($s, $cfg, cl_active($s, 10), $teacher, ['feature'=>'mic','enabled'=>true,'identity'=>'guest-1'], $t + 2, $rpc)['access'];
must($access['mic']['members']['guest-1'] === true, 'the guest receives the microphone like any pupil');
$access = cl_set_access($s, $cfg, cl_active($s, 10), $teacher, ['feature'=>'camera','enabled'=>true,'identity'=>'guest-1'], $t + 2, $rpc)['access'];
must($access['camera']['members']['guest-1'] === true, 'the guest receives the camera like any pupil');
denied(400, fn()=>cl_set_access($s, $cfg, cl_active($s, 10), $teacher, ['feature'=>'board','enabled'=>true,'identity'=>'guest-1'], $t + 3, $rpc));
denied(409, fn()=>cl_set_access($s, $cfg, cl_active($s, 10), $teacher, ['feature'=>'mic','enabled'=>true,'identity'=>'guest-9'], $t + 3, $rpc));

// The people list names the guest «کاربر مهمان» with no photo.
must(cl_class_profiles($db, $first, ['guest-1'=>'PA_G', 'student-1'=>'PA_S'])
    === ['student-1'=>['name'=>'هفتمی','photo'=>false], 'guest-1'=>['name'=>'کاربر مهمان','photo'=>false]],
    'a guest card shows the fixed guest name beside ordinary pupil cards');

// Room presence: guests count like pupils on the cheap path; only staff identities are re-verified.
$snapshot = [
    ['sid'=>'PA_T','identity'=>'teacher-1','state'=>'ACTIVE'],
    ['sid'=>'PA_G','identity'=>'guest-1','state'=>'ACTIVE'],
    ['sid'=>'PA_S','identity'=>'student-1','state'=>'ACTIVE'],
];
$strictFail = static function ($method, $room, $payload) use (&$snapshot): array {
    if ($method === 'ListParticipants') return ['participants'=>$snapshot];
    throw new ClassroomError(409, 'gone'); // Re-verification is unavailable for everyone.
};
$peers = [];
$people = cl_room_presence(cl_active($s, 10), $t + 2, $strictFail, $peers);
must($people === ['guest-1'=>'PA_G', 'student-1'=>'PA_S'],
    'a guest is counted like a pupil without staff-grade re-verification, while an unverified staff snapshot is dropped');

// Turning the toggle off removes the token; the old link stops working.
$state = cl_set_guest_access($s, $cfg, cl_active($s, 10), $first, $teacher, ['enabled'=>false], $t + 3)['guest'];
must($state['enabled'] === false && $state['url'] === null, 'the class menu hides the link once guest entry is off');
$_SESSION = [];
denied(403, fn()=>cl_guest_login($s, $cfg, 10, $m[1]));

echo "PASS guest entry: staff toggle with copyable link, direct token login, named anonymous attendee, mic/camera but never board, no attendance time\n";
