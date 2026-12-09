<?php
declare(strict_types=1);
// Teacher-outage timeline: 5-minute pupil grace, 15-minute abandon, 20-minute board purge.
// Every assertion goes through the shipped production functions, not a copy of the logic.
require __DIR__ . '/../school-addon/upload/online-classroom/events.php';
require __DIR__ . '/../school-addon/upload/online-classroom/reports.php';

function must(bool $ok, string $why): void { if (!$ok) throw new RuntimeException($why); }

$dsn = getenv('MPM_TEST_DSN') ?: 'sqlite::memory:';
$db = new PDO($dsn, getenv('MPM_TEST_USER') ?: null, getenv('MPM_TEST_PASSWORD') ?: null,
    [PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION, PDO::ATTR_EMULATE_PREPARES=>false]);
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
    "INSERT INTO academic_years VALUES (1,'۱۴۰۵-۱۴۰۶',1,1)",
    "INSERT INTO settings VALUES ('current_academic_year','1405/1406'),('school_name','دبیرستان آزمون')",
    "INSERT INTO classes VALUES (10,'هفتم ۱','1405/1406')",
    "INSERT INTO students VALUES (1,'اول','دانش','هفتم1','1405/1406','active'),(2,'دوم','دانش','هفتم1','1405/1406','active')",
    "INSERT INTO teachers VALUES (1,'دبیر آزمون',NULL,1,0)",
    "INSERT INTO admins VALUES (1,'مدیر','super_admin','[]',1)",
    "INSERT INTO class_schedules VALUES (11,1,'هفتم1','1405/1406','چهارشنبه','زنگ ۱','ریاضی'),(12,1,'هفتم1','1405/1406','پنجشنبه','زنگ ۱','ریاضی'),(13,1,'هفتم1','1405/1406','چهارشنبه','زنگ ۴','ریاضی')",
] as $statement) $db->exec($statement);

$s = new ClassroomStore($db, $table);
$cfg = ['room_prefix'=>'test-' . str_repeat('a', 20), 'site_origin'=>'https://school.example.test',
    'signal_url'=>'wss://media.example.test', 'api_key'=>str_repeat('a',24), 'api_secret'=>str_repeat('b',64),
    'max_participants'=>4];
$year = cl_current_year($db);
$class = cl_classes($db, $year)[10];
$teacher = cl_school_user($db, ['teacher_id'=>1], $year);
$student = cl_school_user($db, ['student_id'=>1], $year);
$t0 = (new DateTimeImmutable('2026-11-18 08:30:00', new DateTimeZone('Asia/Tehran')))->getTimestamp();

$runtime = 'scheduled-v2';
$ctx = ['write_runtime'=>static function ($value) use (&$runtime) { $runtime = $value; }];
$sfus = []; $snapshots = []; $removed = [];
$rpc = static function ($method,$room,$payload) use (&$runtime,&$sfus,&$snapshots,&$s,&$cfg,&$removed): array {
    if ($method === 'CreateRoom') { $sfus[$room] = []; }
    elseif ($method === 'DeleteRoom') { unset($sfus[$room]); }
    elseif ($method === 'ListParticipants') {
        if (!isset($sfus[$room])) throw new ClassroomError(409, 'gone');
        return ['participants'=>array_values($snapshots[$room] ?? $sfus[$room])];
    } elseif ($method === 'RemoveParticipant') {
        $removed[] = $payload['identity'];
        unset($sfus[$room][$payload['identity']]);
        return [];
    } elseif ($method === 'UpdateParticipant') {
        return $sfus[$room][$payload['identity']] ?? throw new ClassroomError(409, 'gone');
    }
    return [];
};

$lesson = cl_open_lesson($s, $ctx, $cfg, $class, $teacher, ['slot'=>11], $t0, $rpc);
$room = $lesson['room'];
must(is_string($room), 'the bell opens a real room');
$bind = fn(array $l, string $sid) => ['lesson'=>$l['id'], 'epoch'=>cl_epoch($l), 'sid'=>$sid];

// Both the teacher and one pupil are connected and pulsing, with a signed LiveKit callback.
$tSid = 'PA_' . str_repeat('t', 20); $pSid = 'PA_' . str_repeat('p', 20);
$sign = static function (string $raw, int $exp, string $iss) use ($cfg): string {
    $token = cl_b64url('{"alg":"HS256","typ":"JWT"}') . '.' . cl_b64url(json_encode(['iss'=>$iss,'exp'=>$exp,'sha256'=>base64_encode(hash('sha256',$raw,true))]));
    return $token . '.' . cl_b64url(hash_hmac('sha256',$token,$cfg['api_secret'],true));
};
$sfus[$room] = [
    'teacher-1' => ['sid'=>$tSid, 'identity'=>'teacher-1', 'state'=>'ACTIVE'],
    'student-1' => ['sid'=>$pSid, 'identity'=>'student-1', 'state'=>'ACTIVE'],
];
cl_touch($s, $lesson, $teacher, $bind($lesson, $tSid), $t0 + 1);
$raw = json_encode(['event'=>'room_started','room'=>['name'=>$room]]);
cl_event_apply($s, $cfg, cl_event_verify($cfg, $raw, $sign($raw, $t0 + 300, $cfg['api_key']), $t0 + 2), $t0 + 2, $rpc);
$lesson = cl_active($s, 10);
cl_reconcile($s, $cfg, $class, $lesson, $t0 + 3, $rpc);
$lesson = cl_active($s, 10);
must($lesson['phase'] === 'live', 'the bell is live once the callback and staff are verified');

echo "== 1) a short outage (2 minutes) must not close the class ==\n";
unset($sfus[$room]['teacher-1']);            // the ISP drops the teacher
$drop = $t0 + 60;
$live2 = fn(int $at) => cl_active($s, 10);
$lesson = $live2($drop);
$lesson = cl_observe($lesson, ['student-1'=>$pSid], array_intersect_key($lesson['staff'], ['teacher-1'=>1]), $drop, $drop);
$s->put('lesson', $lesson['id'], $lesson);
must(isset($lesson['outage_since']) && $lesson['outage_since'] === $drop, 'the outage clock starts at the drop');
must($lesson['phase'] === 'live', 'the bell is still live two minutes into the outage');
// The page keeps polling, so the sample stays fresh while the teacher is away.
$lesson['sample'] = $drop + 120;
must(cl_lesson_live($lesson, $drop + 120), 'pupils are still admitted inside the five-minute grace');
must(cl_teacher_grace_open($lesson, $drop + 120), 'grace reports open at 2 minutes');

echo "== 2) at five minutes the pupils leave, the bell survives ==\n";
$five = $drop + CL_TEACHER_GRACE;
$lesson = cl_observe($lesson, [], [], $five, $five);
$s->put('lesson', $lesson['id'], $lesson);
must($lesson['phase'] === 'waiting-teacher', 'the bell moves to waiting-teacher at the grace edge');
must(($lesson['outage_students_out'] ?? false) === true, 'pupils are marked out exactly once');
must(!cl_teacher_grace_open($lesson, $five), 'grace is closed at exactly five minutes');
must(!cl_lesson_live($lesson, $five), 'a pupil is no longer admitted after the grace');
must(cl_lesson_expired($cfg, $lesson, $five) === false, 'the bell itself has not expired at five minutes');

echo "== 3) the room and the film survive the grace ==\n";
must($lesson['room'] === $room, 'the same room is kept for a returning teacher');
$job = ['id'=>$lesson['id'], 'class'=>10, 'state'=>'recording', 'begin'=>$t0, 'deadline'=>$lesson['deadline']];
must(cl_rec_capture_room($cfg, $job, $lesson, $five + 60) === true,
    'recording keeps running after the grace, so the film is not cut on a drop');
must(cl_rec_capture_room($cfg, $job, $lesson, $drop + CL_TEACHER_ABANDON) === false,
    'recording stops at the abandon deadline');

echo "== 4) a returning teacher resumes the same bell and the same film ==\n";
$back = $drop + 7 * 60;
$sfus[$room]['teacher-1'] = ['sid'=>$tSid, 'identity'=>'teacher-1', 'state'=>'ACTIVE'];
cl_touch($s, $lesson, $teacher, $bind($lesson, $tSid), $back);
$lesson = cl_active($s, 10);
must($lesson['phase'] === 'waiting-teacher', 'still waiting before the next reconcile sample');
// The page resumes polling; the sample must move forward for the observation to count.
$lesson['sample'] = $back - 5;
$lesson = cl_observe($lesson, ['teacher-1'=>$tSid, 'student-1'=>$pSid], $lesson['staff'], $back, $back);
must($lesson['phase'] === 'live', 'the same bell returns to live when the teacher is back');
must(!isset($lesson['outage_since']), 'the outage clock is cleared on return');
must(!isset($lesson['outage_students_out']), 'the pupils-out flag is cleared on return');
must(cl_pupils_allowed($lesson, $back), 'pupils may join again after the teacher returns');

// The film is one continuous generation: the server tells the recorder to resume, never to cut.
must(cl_rec_resume(['parts'=>1]) === true, 'a job with an existing part is a resume, not a new film');
must(cl_rec_resume(['live'=>true]) === true, 'a job whose recorder is already live is a resume');
must(cl_rec_resume(['parts'=>0, 'live'=>false]) === false, 'a brand-new job starts a fresh film');
must(cl_rec_resume([]) === false, 'a job with no film history starts a fresh film');

echo "== 5) nobody returns: the bell ends at fifteen minutes, the film goes to the bot ==\n";
unset($sfus[$room]['teacher-1']);
$second = $back + 30;
$lesson = cl_observe($lesson, ['student-1'=>$pSid], $lesson['staff'], $second, $second);
$s->put('lesson', $lesson['id'], $lesson);
must(($lesson['outage_since'] ?? null) === $second, 'a new outage clock starts at the second drop');
$abandon = $second + CL_TEACHER_ABANDON;
$before = cl_active($s, 10);
must($before['phase'] === 'waiting-teacher' || $before['phase'] === 'live', 'the bell is still open one minute before abandon');
$lesson = cl_active($s, 10);
$lesson = cl_observe($lesson, [], [], $abandon, $abandon);
$s->put('lesson', $lesson['id'], $lesson);
// cl_reconcile is what promotes an abandoned bell to closing.
$result = cl_reconcile($s, $cfg, $class, cl_active($s, 10), $abandon, $rpc);
must($result === null, 'the abandoned bell is retired by the reconciler');
$after = $s->get('lesson', $lesson['id']);
must($after['phase'] === 'finished', 'the bell is finished after the abandon deadline');
must(($after['outage_notice'] ?? null) === 'abandoned', 'the finish reason is recorded as abandoned');

echo "== 6) the board stays readable, then is purged at twenty minutes ==\n";
must(isset($after['board_keep_until']), 'a finished bell keeps its board for a while');
must($after['board_keep_until'] === $abandon + CL_TEACHER_BOARD_KEEP,
    'the keep window is exactly twenty minutes of outage');
$state = ['doc'=>null, 'docs'=>[], 'ops'=>[]];
$s->put('activity', $after['id'], $state + ['chat'=>[], 'view'=>['zoom'=>100]]);
$s->put('layers:' . $after['id'], 'main', ['a' => [[1,2],[3,4]]]);
$s->put('ink:' . $after['id'] . ':main', 'page-1', ['ops'=>1]);
must(cl_purge_finished($s, $after, $abandon + 60 * 19) === false, 'the board is not purged before twenty minutes');
must($s->get('activity', $after['id']) !== null, 'the board is still there at minute nineteen');
must(cl_purge_finished($s, $after, $abandon + CL_TEACHER_BOARD_KEEP) === true, 'the board is purged at twenty minutes');
must($s->get('activity', $after['id']) === null, 'the board data is gone after the purge');
must($s->get('layers:' . $after['id'], 'main') === null, 'the ink layers are gone after the purge');
must($s->get('ink:' . $after['id'] . ':main', 'page-1') === null, 'the raw ink pages are gone after the purge');
$kept = $s->get('lesson', $after['id']);
must(!isset($kept['board_keep_until']), 'the purge marker is removed so it is not repeated');
must(cl_purge_finished($s, $kept, $abandon + CL_TEACHER_BOARD_KEEP + 1) === false, 'a second purge is a no-op');
echo "== 6a) a teacher drop keeps the pupils in a live class ==\n";
// A fresh bell on its own timeline: teacher plus two pupils, then the teacher vanishes from the
// SFU the way a dropped ISP does. The pupils keep polling, as their page really does.
$dropAt = $t0 + 3600; // same Wednesday morning, fourth period
$dLesson = cl_open_lesson($s, $ctx, $cfg, $class, $teacher, ['slot'=>13], $dropAt, $rpc);
$dRoom = $dLesson['room'];
$dSids = ['teacher-1'=>'PA_'.str_repeat('T',20), 'student-1'=>'PA_'.str_repeat('U',20), 'student-2'=>'PA_'.str_repeat('V',20)];
$dPupils = [['identity'=>'student-1','role'=>'student','id'=>1], ['identity'=>'student-2','role'=>'student','id'=>2]];
$dCls = ['teacher-1'=>['sid'=>$dSids['teacher-1'],'identity'=>'teacher-1','state'=>'ACTIVE']];
foreach ($dPupils as $p) $dCls[$p['identity']] = ['sid'=>$dSids[$p['identity']], 'identity'=>$p['identity'], 'state'=>'ACTIVE'];
$sfus[$dRoom] = $dCls;
$l = cl_active($s,10); cl_touch($s,$l,$teacher,$bind($l,$dSids['teacher-1']),$dropAt+1);
foreach ($dPupils as $p) { $l = cl_active($s,10); cl_touch($s,$l,$p,$bind($l,$dSids[$p['identity']]),$dropAt+1); }
// The media server's signed room_started is what admits the bell; without it the start times out.
$draw = json_encode(['event'=>'room_started','room'=>['name'=>$dRoom]]);
cl_event_apply($s, $cfg, cl_event_verify($cfg, $draw, $sign($draw, $dropAt + 300, $cfg['api_key']), $dropAt + 2), $dropAt + 2, $rpc);
// Pulses go stale after CL_PULSE_TTL, so everyone keeps beating as their page does.
foreach ($dPupils as $p) { $l = cl_active($s,10); cl_touch($s,$l,$p,$bind($l,$dSids[$p['identity']]),$dropAt+5); }
$l = cl_active($s,10); cl_touch($s,$l,$teacher,$bind($l,$dSids['teacher-1']),$dropAt+5);
cl_reconcile($s,$cfg,$class,cl_active($s,10),$dropAt+8,$rpc);
must(cl_active($s,10)['phase'] === 'live', 'the drop bell starts live with all three present');

unset($sfus[$dRoom]['teacher-1']);
for ($i = 1; $i <= 8; $i++) {
    $at = $dropAt + 8 + $i*7;
    foreach ($dPupils as $p) { $l = cl_active($s,10); cl_touch($s,$l,$p,$bind($l,$dSids[$p['identity']]),$at); }
    cl_reconcile($s,$cfg,$class,cl_active($s,10),$at,$rpc);
    $now = cl_active($s,10);
    must($now['phase'] !== 'paused', 'the pupils must not be thrown to the waiting page');
    must($now['phase'] === 'live', "the class stays live for the pupils at t+{$i}7s");
    must(isset($sfus[$dRoom]), 'the room stays so the pupils keep their video');
    // The page reads admission, not phase. A pupil pulse must keep matching while the teacher is
    // away, or the tab falls back to "connecting to the class" with the class plainly running.
    foreach ($dPupils as $p) {
        must(cl_entered($now, $p, $dSids[$p['identity']], $at),
            "the pupil {$p['identity']} stays admitted while the teacher is away");
    }
    must((int)($now['outage_since'] ?? 0) >= $dropAt, 'the outage clock is running');
}
$age = cl_outage_age(cl_active($s,10), $dropAt + 64);
must($age !== null && $age < CL_TEACHER_GRACE, 'the bell is still inside the grace');
echo "\n  outage age: {$age}s   grace left: ", CL_TEACHER_GRACE - $age, "s\n";
// Clear the way for the later stages: retire this bell's transport and its active pointer.
$dEnd = cl_active($s,10);
cl_pause($dEnd, 'closing');
cl_retire_transport($s, $cfg, $dEnd, $dropAt + 65, $rpc);
must(cl_active($s,10) === null, 'the drop bell is put to bed for the later stages');


echo "== 6b) the leave button must not close the class either ==\n";
$now = 1000;
$teacher = ['identity'=>'teacher-1', 'role'=>'teacher', 'id'=>1, 'office'=>null];
// A live bell with one pulsing supervisor.
$room = 'test-' . str_repeat('a',20) . '-v4-c10-' . str_repeat('b',24);
$input = ['lesson'=>'L1', 'epoch'=>substr($room,-24), 'sid'=>'PA_s'];
$lesson = ['id'=>'L1','phase'=>'live','room'=>$room,'staff'=>['teacher-1'=>'PA_s'],
    'pulses'=>['teacher-1'=>['sid'=>'PA_s','at'=>$now]],'seen'=>['teacher-1'=>'PA_s'],'transport_at'=>900];
$s->put('lesson','L1',$lesson);

must(cl_has_staff($lesson, $now), 'staff is present before the leave');

echo "== the teacher leaves ==\n";
cl_leave_lesson($s, $lesson, $teacher, $input, $now);

$after = $s->get('lesson','L1');
echo "  phase        : ", $after['phase'], "\n";
echo "  room         : ", var_export($after['room'], true), "\n";
echo "  outage_since : ", var_export($after['outage_since'] ?? null, true), "\n";
echo "  staff left   : ", count($after['staff']), "\n";

must($after['phase'] === 'live', 'THE CLASS MUST NOT CLOSE: leaving is not a decision to end it');
must($after['room'] === $room, 'the room is kept so the teacher can return');
must(($after['outage_since'] ?? null) === $now, 'the outage clock starts exactly at the leave');
must($after['staff'] === [], 'the leaving teacher is no longer staff');

echo "\n== a pupil leaving must not start an outage ==\n";
$room2 = 'test-' . str_repeat('a',20) . '-v4-c10-' . str_repeat('c',24);
$s->put('lesson','L2', ['id'=>'L2','phase'=>'live','room'=>$room2,'staff'=>['teacher-1'=>'PA_t'],
    'pulses'=>['teacher-1'=>['sid'=>'PA_t','at'=>$now],'student-1'=>['sid'=>'PA_p','at'=>$now]],
    'seen'=>['teacher-1'=>'PA_t','student-1'=>'PA_p'],'transport_at'=>900]);
$pupil = ['identity'=>'student-1','role'=>'student','id'=>1];
cl_leave_lesson($s, $s->get('lesson','L2'), $pupil, ['lesson'=>'L2','epoch'=>substr($room2,-24),'sid'=>'PA_p'], $now);
$l2 = $s->get('lesson','L2');
must($l2['phase'] === 'live' && !isset($l2['outage_since']), 'a pupil leaving while the teacher is present changes nothing');

echo "== 7) an explicit close still closes everyone at once ==\n";
// The next day's identical bell is a different lesson id, so it can be opened again.
$t1 = $t0 + 86400;
$lesson2 = cl_open_lesson($s, $ctx, $cfg, $class, $teacher, ['slot'=>12], $t1, $rpc);
$room2 = $lesson2['room'];
$sid2 = 'PA_' . str_repeat('u', 20);
$sfus[$room2] = ['teacher-1'=>['sid'=>$sid2, 'identity'=>'teacher-1', 'state'=>'ACTIVE']];
cl_touch($s, $lesson2, $teacher, $bind($lesson2, $sid2), $t1 + 1);
$lesson2 = cl_active($s, 10);
cl_reconcile($s, $cfg, $class, $lesson2, $t1 + 2, $rpc);
cl_close_lesson($s, $cfg, cl_active($s, 10), $t1 + 60, $rpc);
must(cl_active($s, 10) === null, 'a teacher close ends the class for everyone immediately');
must(!isset($sfus[$room2]), 'the room is deleted on an explicit close');

echo "\nPASS teacher-outage timeline: 5-minute pupil grace, resumable bell, 15-minute abandon, 20-minute board purge\n";
