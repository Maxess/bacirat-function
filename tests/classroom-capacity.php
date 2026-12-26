<?php
// The capacity estimator measures live classes honestly and always keeps a safety margin:
// disconnecting users is the last resort of RAM or CPU pressure.
require __DIR__ . '/../school-addon/upload/online-classroom/capacity.php';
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
] as $q) $db->exec($q);
$s = new ClassroomStore($db, $table);
$now = 1_800_000_000;
$tId = 'teacher-1'; $tSid = 'PA_' . str_repeat('t',20);
$cfg = ['max_participants'=>24];

// 1) Only fresh heartbeats count as present; stale pulses and finished bells do not.
$s->put('lesson', 'L1', ['id'=>'L1','phase'=>'live','room'=>'test-room-1','class_id'=>10,'year'=>'1405/1406',
    'deadline'=>$now+1800,'sample'=>$now-3,'staff'=>[$tId=>$tSid],'roster'=>['student-1'=>1,'student-2'=>1],
    'pulses'=>['student-1'=>['sid'=>'PA_a','at'=>$now-5], 'student-2'=>['sid'=>'PA_b','at'=>$now-90],
        $tId=>['sid'=>$tSid,'at'=>$now-4]]]);
$s->put('lesson', 'L2', ['id'=>'L2','phase'=>'finished','room'=>'test-room-2','class_id'=>10,'year'=>'1405/1406',
    'deadline'=>$now-60,'sample'=>$now-30,'staff'=>[],'pulses'=>[],'roster'=>[]]);
$live = cl_capacity_lessons($s, $now);
must(count($live) === 1, 'only running bells are measured');
must($live[0]['present'] === 2 && $live[0]['present_staff'] === 1, 'fresh pulses count as present people');
$later = cl_capacity_lessons($s, $now + 31);
must(count($later) === 1 && $later[0]['present'] === 0, 'a silent heartbeat drops the present count to zero');
$s->put('lesson', 'L1', array_replace($s->get('lesson','L1'), ['deadline'=>$now-5]));
must(cl_capacity_lessons($s, $now) === [], 'a bell past its deadline leaves the measurement');

// 2) The room sample counts publishing tracks and never the hidden recorder.
$peers = cl_capacity_peers(['participants'=>[
    ['identity'=>'student-1','state'=>'ACTIVE','tracks'=>[['source'=>'MICROPHONE']]],
    ['identity'=>'student-2','state'=>'ACTIVE','tracks'=>[['source'=>'MICROPHONE'],['source'=>'CAMERA']]],
    ['identity'=>($tId),'state'=>'ACTIVE','tracks'=>[['source'=>'SCREEN_SHARE']]],
    ['identity'=>'recorder-' . str_repeat('a',32),'state'=>'ACTIVE','tracks'=>[]],
    ['identity'=>'student-3','state'=>'DISCONNECTED','tracks'=>[['source'=>'MICROPHONE']]],
    'junk']]);
must($peers === ['humans'=>3,'mic'=>2,'camera'=>1,'screen'=>1,'recording'=>true], 'room sample counts humans and live tracks only');

// 3) The model reproduces the published load test point: 189 humans, 25 mics, 7 boards,
//    1 camera and 1 screen on 2 vCPU measured 40.7% of two cores (~0.814 cores).
$rooms = []; $lessons = [];
for ($i = 0; $i < 7; $i++) {
    $room = 'test-room-' . $i;
    $mics = (int)floor(25 / 7) + ($i < 25 % 7 ? 1 : 0);
    $humans = 27;
    $rooms[$room] = ['humans'=>$humans,'mic'=>$mics,'camera'=>$i===0?1:0,'screen'=>$i===1?1:0,'recording'=>false];
    $lessons[] = ['room'=>$room,'present'=>$humans,'sample'=>$now-3];
}
$server = ['known'=>true,'rooms'=>$rooms,'totals'=>['humans'=>189,'mic'=>25,'camera'=>1,'screen'=>1,'recording'=>false],'warnings'=>[]];
$est = cl_capacity_estimate($lessons, $server, null, ['max_participants'=>220]);
must($est['humans'] === 189 && $est['mic'] === 25, 'server samples are the measured truth');
must(abs($est['model_cores'] - 0.814) < 0.002, 'the model matches the 180-pupil load test anchor');
must($est['model_ram_mib'] > 850 && $est['model_ram_mib'] < 1050, 'the RAM model stays near the measured 946.8 MiB peak');

// 4) Estimates respect every bound: room caps, CPU ceiling and RAM ceiling with margins.
$metrics = ['ok'=>true,'cpu'=>['count'=>2,'load1'=>0.8,'load5'=>0.8,'load15'=>0.8,'used'=>0.407],
    'mem'=>['total'=>4*1073741824,'available'=>3*1073741824,'swap_total'=>0,'swap_free'=>0],
    'disk'=>['total'=>80*1073741824,'free'=>50*1073741824]];
$est = cl_capacity_estimate($lessons, $server, $metrics, ['max_participants'=>220]);
$perUser = CL_CAP_CPU_USER + CL_CAP_CPU_MIC * (25 / 189) + CL_CAP_CPU_CAMERA * (1 / 189);
must($est['by_cpu'] === (int)floor((CL_CAP_CPU_CEILING * 2 - $est['model_cores']) / $perUser), 'CPU headroom keeps a 30% safety margin');
must($est['more_users'] <= $est['by_cpu'] && $est['more_users'] <= $est['by_ram'] && $est['more_users'] <= $est['by_rooms'],
    'the final estimate is the tightest of rooms, CPU and RAM');
$est = cl_capacity_estimate($lessons, $server, $metrics, ['max_participants'=>30]);
must($est['more_users'] === $est['by_rooms'] && $est['by_rooms'] === 7 * (30 - 27), 'room caps dominate when they are tight');

// 5) Swap in use means pressure: warn and plan with half the RAM headroom.
$swap = ['ok'=>true,'cpu'=>$metrics['cpu'],
    'mem'=>['total'=>4*1073741824,'available'=>3*1073741824,'swap_total'=>512*1048576,'swap_free'=>256*1048576],
    'disk'=>$metrics['disk']];
$est = cl_capacity_estimate($lessons, $server, $swap, ['max_participants'=>220]);
$free = cl_capacity_estimate($lessons, $server, $metrics, ['max_participants'=>220]);
must((bool)array_filter($est['warnings'], fn($w) => str_contains($w, 'swap')), 'swap pressure is reported');
must($est['by_ram'] === (int)floor($free['by_ram'] / 2), 'swap pressure halves the RAM plan');

// 6) Without server metrics the report says so instead of pretending.
$est = cl_capacity_estimate($lessons, $server, null, ['max_participants'=>220]);
must((bool)array_filter($est['warnings'], fn($w) => str_contains($w, 'install.py capacity')), 'missing metrics are announced');

exit($fail === 0 ? 0 : 1);
