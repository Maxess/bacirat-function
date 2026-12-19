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
$sfus = []; $snapshots = []; $removed = []; $outage = false;
$rpc = static function ($method,$room,$payload) use (&$runtime,&$sfus,&$snapshots,&$s,&$cfg,&$removed,&$outage): array {
    if ($method === 'CreateRoom') { $sfus[$room] = []; }
    elseif ($method === 'DeleteRoom') { unset($sfus[$room]); }
    elseif ($method === 'ListParticipants') {
        if ($outage) throw new ClassroomError(500, 'media unreachable');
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


$sign = static function (string $raw, int $exp, string $iss) use ($cfg): string {
    $token = cl_b64url('{"alg":"HS256","typ":"JWT"}') . '.' . cl_b64url(json_encode(['iss'=>$iss,'exp'=>$exp,'sha256'=>base64_encode(hash('sha256',$raw,true))]));
    return $token . '.' . cl_b64url(hash_hmac('sha256',$token,$cfg['api_secret'],true));
};


// A flaky line is the normal case here, not an edge: a media lookup that times out must not be
// read as "the class is over". It used to pause the bell, which wiped every admission and told the
// pupils the teacher had put the class on hold.
$lesson = cl_open_lesson($s, $ctx, $cfg, $class, $teacher, ['slot'=>11], $t0, $rpc);
$room = $lesson['room'];
$bind = fn(array $l, string $sid) => ['lesson'=>$l['id'], 'epoch'=>cl_epoch($l), 'sid'=>$sid];
$tSid = 'PA_' . str_repeat('t', 20); $pSid = 'PA_' . str_repeat('p', 20);
$sfus[$room] = [
    'teacher-1' => ['sid'=>$tSid, 'identity'=>'teacher-1', 'state'=>'ACTIVE'],
    'student-1' => ['sid'=>$pSid, 'identity'=>'student-1', 'state'=>'ACTIVE'],
];
$l = cl_active($s,10); cl_touch($s,$l,$teacher,$bind($l,$tSid),$t0+1);
$l = cl_active($s,10); cl_touch($s,$l,$student,$bind($l,$pSid),$t0+1);
$raw = json_encode(['event'=>'room_started','room'=>['name'=>$room]]);
cl_event_apply($s,$cfg,cl_event_verify($cfg,$raw,$sign($raw,$t0+300,$cfg['api_key']),$t0+2),$t0+2,$rpc);
$l = cl_active($s,10); cl_touch($s,$l,$teacher,$bind($l,$tSid),$t0+4);
$l = cl_active($s,10); cl_touch($s,$l,$student,$bind($l,$pSid),$t0+4);
cl_reconcile($s,$cfg,$class,cl_active($s,10),$t0+5,$rpc);
must(cl_active($s,10)['phase'] === 'live', 'the bell is live before the wobble');

// The line hiccups three times in a row; each failure is a plain 5xx from the media server.
for ($i = 1; $i <= 3; $i++) {
    $at = $t0 + 5 + $i*6;
    $outage = true;
    $l = cl_active($s,10); cl_touch($s,$l,$teacher,$bind($l,$tSid),$at);
    $l = cl_active($s,10); cl_touch($s,$l,$student,$bind($l,$pSid),$at);
    try { cl_reconcile($s,$cfg,$class,cl_active($s,10),$at+1,$rpc); }
    catch (ClassroomError $error) { must($error->status >= 500, 'a transient failure surfaces as a server error'); }
    $after = cl_active($s,10);
    must($after['phase'] === 'live', "a failed media lookup leaves the bell live (round {$i})");
    must(isset($sfus[$room]), 'the room is kept through a failed media lookup');
    must(cl_entered($after,$student,$pSid,$at+1), 'the pupil stays admitted through a failed lookup');
    must(cl_lesson_live($after,$at+1), 'the bell still reports live to the pupils');
}
$outage = false;
// A room the media server really has lost is a different thing and is still retired.
$l = cl_active($s,10); cl_touch($s,$l,$teacher,$bind($l,$tSid),$t0+30);
unset($sfus[$room]);
try { cl_reconcile($s,$cfg,$class,cl_active($s,10),$t0+31,$rpc); } catch (ClassroomError $error) {}
$gone = cl_active($s,10);
must($gone === null || $gone['room'] === null || $gone['phase'] !== 'live',
    'a genuinely lost room is still retired, so access cannot outlive the transport');

echo "\nPASS a flaky media lookup never empties a running class\n";
