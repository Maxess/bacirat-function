<?php
// A pupil's pulse must keep matching while the teacher is away. cl_entered is what the page reads
// as admission, and dropping the pulse there sent a running class back to "connecting".
require __DIR__ . '/../school-addon/upload/online-classroom/events.php';
$fail = 0;
function must(bool $ok, string $what): void { global $fail; if (!$ok) { $fail++; fwrite(STDERR, "FAIL $what\n"); } }

$db = new PDO('sqlite::memory:', null, null, [PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION]);
$table = 'mtg_plug_store_' . str_repeat('a', 32);
foreach ([
    "CREATE TABLE `$table` (bucket VARCHAR(80), item VARCHAR(120), payload MEDIUMTEXT, PRIMARY KEY(bucket,item))",
    "CREATE TABLE academic_years (id INT PRIMARY KEY,year_name VARCHAR(32),is_default INT,status INT)",
    "CREATE TABLE settings (key_name VARCHAR(100),key_value VARCHAR(100))",
    "CREATE TABLE classes (id INT PRIMARY KEY,name VARCHAR(100),academic_year VARCHAR(32))",
    "CREATE TABLE students (id INT PRIMARY KEY,first_name VARCHAR(100),last_name VARCHAR(100),class_name VARCHAR(100),academic_year VARCHAR(32),status VARCHAR(15))",
    "CREATE TABLE teachers (id INT PRIMARY KEY,full_name VARCHAR(100),academic_year VARCHAR(32),status INT,is_deputy INT)",
    "CREATE TABLE admins (id INT PRIMARY KEY,name VARCHAR(100),role VARCHAR(100),permissions VARCHAR(100),status INT)",
    "INSERT INTO academic_years VALUES (1,'۱۴۰۵-۱۴۰۶',1,1)",
    "INSERT INTO settings VALUES ('current_academic_year','1405/1406')",
    "INSERT INTO classes VALUES (10,'هفتم ۱','1405/1406')",
    "INSERT INTO students VALUES (1,'اول','دانش','هفتم1','1405/1406','active')",
    "INSERT INTO teachers VALUES (1,'دبیر آزمون',NULL,1,0)",
    "INSERT INTO admins VALUES (1,'مدیر','super_admin','[]',1)",
] as $q) $db->exec($q);
$s = new ClassroomStore($db, $table);
$cfg = ['room_prefix'=>'test-'.str_repeat('a',20), 'site_origin'=>'https://school.example.test',
    'signal_url'=>'wss://media.example.test', 'api_key'=>str_repeat('a',24), 'api_secret'=>str_repeat('b',64)];
$year = cl_current_year($db);
$class = cl_classes($db, $year)[10];
$teacher = cl_school_user($db, ['teacher_id'=>1], $year);
$student = cl_school_user($db, ['student_id'=>1], $year);

$now = 1_800_000_000;
$room = 'test-' . str_repeat('a',20) . '-v4-c10-' . str_repeat('b', 24);
$tSid = 'PA_' . str_repeat('t',20); $pSid = 'PA_' . str_repeat('p',20);
$bind = fn(array $l, string $sid) => ['lesson'=>$l['id'], 'epoch'=>cl_epoch($l), 'sid'=>$sid];
// A live bell whose teacher has already gone quiet: the pulse is old enough to be treated as absent.
$lesson = ['id'=>'L','phase'=>'live', 'room'=>$room, 'class_id'=>10, 'year'=>$class['year'],
    'class_name'=>$class['name'], 'deadline'=>$now + 3600, 'date'=>cl_day($now)->format('Y-m-d'),
    'staff'=>['teacher-1'=>$tSid], 'pulses'=>['teacher-1'=>['sid'=>$tSid,'at'=>$now-60]],
    'seen'=>['teacher-1'=>$tSid,'student-1'=>$pSid], 'sample'=>$now-5, 'transport_at'=>$now-600,
    'roster'=>['student-1'=>'اول دانش'], 'seconds'=>[], 'active_seconds'=>0, 'started'=>$now-900];
$s->put('lesson','L',$lesson);
$s->put('active','10',['id'=>'L']);

must(!cl_has_staff($lesson, $now), 'the teacher pulse has expired');
// 1) The pupil pulses while no supervisor is present.
$after = cl_touch($s, $lesson, $student, $bind($lesson, $pSid), $now);
$stored = $s->get('lesson','L');
must(($stored['pulses']['student-1']['sid'] ?? null) === $pSid, 'the pupil pulse is recorded even with no teacher');
must(($stored['pulses']['student-1']['at'] ?? 0) === $now, 'the pupil pulse carries the current time');
// 2) That pulse is what admission reads.
must(cl_entered($stored, $student, $pSid, $now), 'the pupil stays admitted while the teacher is away');
// 3) It is still not a claim to supervise: staff is untouched.
must($stored['staff'] === ['teacher-1'=>$tSid], 'a pupil pulse never adds the pupil to staff');
must(!cl_has_staff($stored, $now), 'a pupil pulse does not make the class staffed');
// 4) The outage clock is running, so the grace and the five-minute rule still apply.
must(($stored['outage_since'] ?? null) === $now, 'the outage clock starts on the pupil pulse');

// 5) The pupil pulse lets time be credited no more than a staff-free interval deserves.
$observed = ['student-1'=>$pSid];
$sampled = cl_observe($stored, $observed, [], $now+6, $now+6);
must(($sampled['active_seconds'] ?? 0) === 0, 'no active time is credited without a supervisor');

// 6) Pulse writes are coalesced per actor: beats inside the window do not rewrite the blob,
//    but a SID or board-wire capability change is written at once.
$beat = cl_touch($s, $stored, $student, $bind($stored, $pSid), $now + 1);
must(($s->get('lesson','L')['pulses']['student-1']['at'] ?? 0) === $now, 'a beat inside the write window is coalesced');
$beat = cl_touch($s, $beat, $student, $bind($beat, $pSid) + ['wire'=>1], $now + 2);
must(($s->get('lesson','L')['pulses']['student-1']['at'] ?? 0) === $now + 2
    && ($s->get('lesson','L')['pulses']['student-1']['board_wire'] ?? false) === true,
    'a board-wire capability change bypasses the window');
$beat = cl_touch($s, $beat, $student, $bind($beat, 'PA_' . str_repeat('q',20)), $now + 3);
must(($s->get('lesson','L')['pulses']['student-1']['at'] ?? 0) === $now + 3
    && ($s->get('lesson','L')['pulses']['student-1']['sid'] ?? null) === 'PA_' . str_repeat('q',20),
    'a SID change bypasses the window too');
$beat = cl_touch($s, $beat, $student, $bind($beat, 'PA_' . str_repeat('q',20)) + ['wire'=>1], $now + 6);
must(($s->get('lesson','L')['pulses']['student-1']['at'] ?? 0) === $now + 6, 'a stale pulse is rewritten after the window');

// 7) The common heartbeat path only touches the actor's own tiny pulse row, never the shared
//    lesson row: a concurrent structural change survives the next beat, and the storage keeps
//    the live pulses beside the lesson instead of inside it.
$beat = cl_touch($s, $beat, $student, $bind($beat, 'PA_' . str_repeat('q',20)) + ['wire'=>1], $now + 10);
$concurrent = $s->get('lesson','L');
$concurrent['deadline'] = 42;
$s->put('lesson','L',$concurrent);
cl_touch($s, $beat, $student, $bind($beat, 'PA_' . str_repeat('q',20)) + ['wire'=>1], $now + 15);
$stored = $s->get('lesson','L');
must(($stored['deadline'] ?? null) === 42, 'a plain heartbeat never rewrites the shared lesson row');
must(($stored['pulses']['student-1']['at'] ?? 0) === $now + 15, 'the beat still lands in its own pulse row');
must(($s->rows('pulse:L', 10)['student-1']['at'] ?? 0) === $now + 15, 'the pulse row carries the live beat');
must($s->rows('lesson', 1, 'K')['L']['pulses']['student-1'] === null, 'the lesson row keeps only placeholders');

// Room sampling can sustain only a previously matched passive pupil. It never
// changes the actual browser timestamp, and cannot keep a stopped tab forever.
$base = $lesson;
$base['pulses']['teacher-1']['at'] = $now;
$base['pulses']['student-1'] = ['sid'=>$pSid,'at'=>$now-4];
$body = $bind($base,$pSid) + ['roomWire'=>1];
$legacy = cl_touch($s,$base,$student,$body,$now);
must(!isset($legacy['pulses']['student-1']['room_epoch']), 'not negotiated outside the portal');
$shared = cl_touch($s,$base,$student,$body,$now,true);
$observed = ['teacher-1'=>$tSid,'student-1'=>$pSid];
foreach ([3,7,11,15,19] as $dt) {
    $shared['pulses']['teacher-1']['at'] = $now+$dt;
    $shared = cl_observe($shared,$observed,['teacher-1'=>true],$now+$dt,$now+$dt);
}
must(cl_entered($shared,$student,$pSid,$now+19), 'consecutive observations sustain the admitted pupil');
must($shared['pulses']['student-1']['at'] === $now, 'room samples never forge a client pulse');
foreach (['missing','replacement','expired','gap','epoch','permission','teacher'] as $case) {
    $copy=$shared; $peers=$observed; $at=$now+22;
    if ($case==='missing') unset($peers['student-1']);
    if ($case==='replacement') $peers['student-1']='PA_other';
    if ($case==='expired') { $at=$now+31; $copy['sample']=$at-3; }
    if ($case==='gap') $copy['sample']=$at-12;
    if ($case==='epoch') $copy['room'].='x';
    if ($case==='permission') $copy['access']['mic']['all']=true;
    if ($case==='teacher') unset($peers['teacher-1']);
    $copy['pulses']['teacher-1']['at']=$at;
    $copy=cl_observe($copy,$peers,['teacher-1'=>true],$at,$at);
    must(!cl_entered($copy,$student,$pSid,$at), 'shared listener invalidated: '.$case);
}

echo $fail ? "FAILED $fail\n" : "PASS a pupil pulse survives a teacher outage and keeps the pupil admitted\n";
exit($fail ? 1 : 0);
