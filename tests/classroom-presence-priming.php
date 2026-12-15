<?php
declare(strict_types=1);
// R1: the media sample is fetched outside the per-class lock. A primed snapshot is consumed
// exactly once per matching lesson and epoch, the claim keeps the sampling cadence at one
// lookup per interval, and a primed media failure surfaces with the inline semantics
// (409 retires the room, anything else marks presence_error and rethrows).
require __DIR__ . '/../school-addon/upload/online-classroom/events.php';
require __DIR__ . '/../school-addon/upload/online-classroom/reports.php';

function must(bool $ok, string $why): void { if (!$ok) throw new RuntimeException($why); }
function denied(int $status, callable $call): void {
    try { $call(); } catch (ClassroomError $error) { must($error->status === $status, 'incorrect denial: ' . $error->status . ' ' . $error->getMessage()); return; }
    throw new RuntimeException('expected refusal');
}

$dsn = getenv('MPM_TEST_DSN') ?: 'sqlite::memory:';
$db = new PDO($dsn, getenv('MPM_TEST_USER') ?: null, getenv('MPM_TEST_PASSWORD') ?: null,
    [PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION, PDO::ATTR_EMULATE_PREPARES=>false]);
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
    "INSERT INTO academic_years VALUES (1,'۱۴۰۵-۱۴۰۶',1,1)",
    "INSERT INTO settings VALUES ('current_academic_year','1405/1406'),('school_name','دبیرستان آزمون')",
    "INSERT INTO classes VALUES (10,'هفتم ۱','1405/1406')",
    "INSERT INTO students VALUES (1,'اول','دانش','هفتم1','1405/1406','active')",
    "INSERT INTO teachers VALUES (1,'دبیر آزمون',NULL,1,0)",
    "INSERT INTO admins VALUES (1,'مدیر','super_admin','[]',1)",
    "INSERT INTO class_schedules VALUES (11,1,'هفتم1','1405/1406','چهارشنبه','زنگ ۱','ریاضی')",
] as $statement) $db->exec($statement);

$s = new ClassroomStore($db, $table);
$cfg = ['room_prefix'=>'test-' . str_repeat('a', 20), 'site_origin'=>'https://school.example.test',
    'signal_url'=>'wss://media.example.test', 'api_key'=>str_repeat('a',24), 'api_secret'=>str_repeat('b',64),
    'max_participants'=>4];
$year = cl_current_year($db);
$class = cl_classes($db, $year)[10];
$teacher = cl_school_user($db, ['teacher_id'=>1], $year);
$t0 = (new DateTimeImmutable('2026-11-18 08:30:00', new DateTimeZone('Asia/Tehran')))->getTimestamp();

$runtime = 'scheduled-v2';
$ctx = ['write_runtime'=>static function ($value) use (&$runtime) { $runtime = $value; }];
$sfus = []; $lookups = 0; $deleted = 0;
$rpc = static function ($method,$room,$payload) use (&$sfus,&$lookups,&$deleted): array {
    if ($method === 'CreateRoom') { $sfus[$room] = []; }
    elseif ($method === 'DeleteRoom') { $deleted++; unset($sfus[$room]); }
    elseif ($method === 'ListParticipants') {
        $lookups++;
        if (!isset($sfus[$room])) throw new ClassroomError(409, 'gone');
        return ['participants'=>array_values($sfus[$room])];
    } elseif ($method === 'UpdateParticipant') {
        return $sfus[$room][$payload['identity']] ?? throw new ClassroomError(409, 'gone');
    }
    return [];
};

must(cl_prime_presence($s, $class, $rpc, $t0, $cfg) === null, 'no active bell, nothing to prime');

$lesson = cl_open_lesson($s, $ctx, $cfg, $class, $teacher, ['slot'=>11], $t0, $rpc);
$room = $lesson['room'];
must(is_string($room), 'the bell opens a real room');
$bind = fn(array $l, string $sid) => ['lesson'=>$l['id'], 'epoch'=>cl_epoch($l), 'sid'=>$sid];
$tSid = 'PA_' . str_repeat('t', 20);
$sfus[$room] = ['teacher-1' => ['sid'=>$tSid, 'identity'=>'teacher-1', 'state'=>'ACTIVE']];
cl_touch($s, $lesson, $teacher, $bind($lesson, $tSid), $t0 + 1);
$sign = static function (string $raw, int $exp, string $iss) use ($cfg): string {
    $token = cl_b64url('{"alg":"HS256","typ":"JWT"}') . '.' . cl_b64url(json_encode(['iss'=>$iss,'exp'=>$exp,'sha256'=>base64_encode(hash('sha256',$raw,true))]));
    return $token . '.' . cl_b64url(hash_hmac('sha256', $token, $cfg['api_secret'], true));
};
$raw = json_encode(['event'=>'room_started','room'=>['name'=>$room]]);
cl_event_apply($s, $cfg, cl_event_verify($cfg, $raw, $sign($raw, $t0 + 300, $cfg['api_key']), $t0 + 2), $t0 + 2, $rpc);
$lesson = cl_active($s, 10);

echo "== 1) the claim fetches one sample outside the lock and stamps last_attempt ==\n";
$snap = cl_prime_presence($s, $class, $rpc, $t0 + 3, $cfg);
must(is_array($snap) && $snap['lesson'] === $lesson['id'] && $snap['epoch'] === cl_epoch($lesson),
    'the primed sample names its lesson and transport epoch');
must(($snap['observed']['teacher-1'] ?? null) === $tSid, 'the primed sample carries the verified staff presence');
must($lookups === 1, 'priming is exactly one media lookup');
must(($s->get('lesson', $lesson['id'])['last_attempt'] ?? null) === $t0 + 3, 'the claim stamps last_attempt like the inline path');

echo "== 2) the claimed interval is never sampled twice ==\n";
must(cl_prime_presence($s, $class, $rpc, $t0 + 3, $cfg) === null && $lookups === 1,
    'a second prime inside the interval fetches nothing');

echo "== 3) the locked section consumes the snapshot without another RPC ==\n";
// The claim already made the interval look throttled; the throttle must not discard the sample.
$live = cl_reconcile($s, $cfg, $class, cl_active($s, 10), $t0 + 3, $rpc, $snap);
must($lookups === 1, 'the primed snapshot replaces the inline RPC entirely');
must($live !== null && $live['phase'] === 'live' && ($live['seen']['teacher-1'] ?? null) === $tSid,
    'the reconciled sample admits the pulsing teacher');

echo "== 4) a snapshot for another epoch falls back to the inline RPC ==\n";
$stale = array_merge($snap, ['epoch'=>'PA_not-this-room']);
$live = cl_reconcile($s, $cfg, $class, cl_active($s, 10), $t0 + 3 + CL_SAMPLE_INTERVAL, $rpc, $stale);
must($lookups === 2, 'a mismatched epoch is sampled inline exactly as before');
must($live !== null && $live['phase'] === 'live', 'the fallback still applies the fresh sample');

echo "== 5) a primed media failure rethrows with the inline semantics ==\n";
$late = ['at'=>$t0+3, 'lesson'=>$lesson['id'], 'epoch'=>cl_epoch($lesson), 'error'=>[409,'gone']];
$stillLive = cl_reconcile($s, $cfg, $class, cl_active($s,10), $t0+3+CL_SAMPLE_INTERVAL, $rpc, $late);
must($stillLive['phase']==='live' && $lookups===2, 'late response cannot retire a more recently sampled live room');
$broken = ['at'=>$t0 + 10, 'lesson'=>$lesson['id'], 'epoch'=>cl_epoch($lesson), 'error'=>[502,'simulated RPC failure']];
denied(502, fn() => cl_reconcile($s, $cfg, $class, cl_active($s, 10), $t0 + 10, $rpc, $broken));
must((cl_active($s, 10)['presence_error'] ?? null) === 502, 'a primed failure marks presence_error for the next tick');
$gone = ['at'=>$t0 + 14, 'lesson'=>$lesson['id'], 'epoch'=>cl_epoch($lesson), 'error'=>[409,'gone']];
$paused = cl_reconcile($s, $cfg, $class, cl_active($s, 10), $t0 + 14, $rpc, $gone);
must($paused !== null && $paused['phase'] === 'paused' && $paused['room'] === null, 'a room the media server forgot retires the transport');
must($deleted === 0, 'a room reported gone is not deleted again');

echo "== 6) a retired bell has nothing left to prime ==\n";
must(cl_prime_presence($s, $class, $rpc, $t0 + 20, $cfg) === null && $lookups === 2, 'no room, no claim, no lookup');

echo "PASS presence priming keeps the class lock off the media latency path\n";
