<?php
// User scenario: three 40-minute bells 07:00-07:40, 07:50-08:30, 08:40-09:20 (breaks of 10 min),
// lessons end 10:00 -> "بعد از تایم کلاس‌ها". delay setting = 180 minutes.
// Assertion of the promise: no render may be offered during class hours; each film is offered
// after its own bell + 180 min, and only when no other class is open.
require __DIR__ . '/../school-addon/upload/online-classroom/events.php';
$fail = 0;
function must(bool $c, string $what): void { global $fail; if (!$c) { $fail++; fwrite(STDERR, "FAIL $what\n"); } }
$db = new PDO('sqlite::memory:', null, null, [PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION]);
$tbl = 'mtg_plug_store_' . str_repeat('a', 32);
$db->exec("CREATE TABLE `$tbl` (bucket TEXT,item TEXT,payload TEXT,PRIMARY KEY(bucket,item));
 CREATE TABLE academic_years (year_name TEXT,status INT,is_default INT); INSERT INTO academic_years VALUES ('1405/1406',1,1);
 CREATE TABLE settings (key_name TEXT PRIMARY KEY,key_value TEXT); INSERT INTO settings VALUES ('current_academic_year','1405/1406'),('school_name','مدرسه');
 CREATE TABLE classes (id INT PRIMARY KEY,name TEXT,academic_year TEXT); INSERT INTO classes VALUES (15,'هفتم ۱','1405/1406'),(16,'هفتم ۲','1405/1406');
 CREATE TABLE bot_chats (platform TEXT,chat_id TEXT,title TEXT,chat_type TEXT,status TEXT);
 INSERT INTO bot_chats VALUES ('bale','-201','گروه','group','member'),('bale','-202','گروه دو','group','member');
 CREATE TABLE teachers (id INT PRIMARY KEY,full_name TEXT,academic_year TEXT,status INT,is_deputy INT);
 INSERT INTO teachers VALUES (7,'دبیر',NULL,1,0);
 CREATE TABLE admins (id INT PRIMARY KEY,name TEXT,role TEXT,permissions TEXT,status INT);
 INSERT INTO admins VALUES (1,'مدیر کل','super_admin','[]',1)");
$s = new ClassroomStore($db, $tbl);
$cfg = ['record_lessons'=>true,'recording_secret'=>str_repeat('a',48),'api_key'=>str_repeat('k',16),
    'api_secret'=>str_repeat('s',40),'room_prefix'=>'test-' . str_repeat('0',20),
    'recording_delay_minutes'=>180];  // <- the setting the user asked about
$GLOBALS['MTAG_PLUGIN_CONTEXT'] = ['recording_bot'=>static fn(string $p) => ['revision'=>1,'prefix'=>'https://example.invalid/']];
$class = cl_classes($db,'1405/1406')[15];
$other = cl_classes($db,'1405/1406')[16];
$teacher = ['role'=>'teacher','id'=>7,'identity'=>'teacher-7','office'=>null];
$request = static fn(string $url, array $p) => str_ends_with($url,'/getMe')
    ? ['ok'=>true,'result'=>['id'=>3]] : ['ok'=>true,'result'=>['id'=>(int)$p['chat_id'],'type'=>'group','title'=>'گروه']];
cl_rec_set_link($s,$cfg,$class,'bale:-201',$request);
cl_rec_set_link($s,$cfg,$other,'bale:-202',$request);

// 06:55 Tehran, the first bell starts at 07:00
$day = new DateTimeImmutable('2026-11-18 06:55:00', new DateTimeZone('Asia/Tehran'));
$base = $day->getTimestamp();
$workerId = str_repeat('a',32);
$rpc = static fn(string $m): array => [];

// helper: make a live bell, start recording, close it "yes" at closeAt
function bell(ClassroomStore $s, array $cfg, array $class, array $teacher, int $start, int $closeAt, int $n, string $room, callable $request, callable $rpc): string {
    $id = str_pad(dechex(900+$n), 32, '0', STR_PAD_LEFT);
    $live = ['id'=>$id,'class_id'=>$class['id'],'class_name'=>$class['name'],'year'=>$class['year'],'teacher'=>7,'slot'=>$n,
        'subject'=>'ریاضی','period'=>'زنگ '.$n,'date'=>cl_day($start)->format('Y-m-d'),'phase'=>'live','sample'=>$start,'room'=>$room,
        'started'=>$start,'created'=>$start-1,'deadline'=>$start+2400,'staff'=>['teacher-7'=>'PA_s'],'active_seconds'=>10,
        'pulses'=>['teacher-7'=>['sid'=>'PA_s','at'=>$start]],'seen'=>['teacher-7'=>'PA_s']];
    $s->put('lesson',$id,$live);
    $s->put('active',(string)$class['id'],['id'=>$id]);
    $s->put('record-worker','heartbeat',['at'=>$start,'protocol'=>2,'plan_format'=>CL_REC_PAGED_PLAN,'available'=>true,
        'worker'=>str_repeat('a',32),'capture_space'=>true]);
    cl_rec_start($s,$cfg,$class,$live,$teacher,$start);
    // the recorder polls once: capture starts, and it reports one part on disk
    cl_rec_worker($s,$cfg,['action'=>'poll','protocol'=>2,'worker'=>str_repeat('a',32),'id'=>$id,'available'=>true,
        'plan_format'=>CL_REC_PAGED_PLAN],$start+1,$rpc,$request);
    cl_rec_worker($s,$cfg,['action'=>'parts','protocol'=>2,'worker'=>str_repeat('a',32),'id'=>$id,'available'=>true,
        'parts'=>1,'plan_format'=>CL_REC_PAGED_PLAN],$start+2,$rpc,$request);
    // close with consent
    $lesson = $s->get('lesson',$id);
    $job = $s->get('recording',$id);
    $lesson['recording_consent'] = cl_rec_close_choice($s,$cfg,$lesson,$teacher,['recording'=>$job['id'],'sendRecording'=>true],$closeAt) === 'queued';
    cl_close_lesson($s,$cfg,$lesson,$closeAt,$rpc);
    // the recorder finishes its capture and settles
    $s->put('recording',$id, array_replace($s->get('recording',$id), ['state'=>'discarded','live'=>false]));
    cl_rec_settle($s,$cfg,$s->get('recording',$id),$s->get('lesson',$id),$closeAt+5);
    return $id;
}

$r1 = $cfg['room_prefix'].'-v4-c15-'.str_repeat('1',24);
$r2 = $cfg['room_prefix'].'-v4-c15-'.str_repeat('2',24);
$r3 = $cfg['room_prefix'].'-v4-c15-'.str_repeat('3',24);

// bell 1: 07:00 -> 07:40
$id1 = bell($s,$cfg,$class,$teacher,$base+300,$base+300+2400,1,$r1,$request,$rpc);
// bell 2: 07:50 -> 08:30
$id2 = bell($s,$cfg,$class,$teacher,$base+300+3000,$base+300+3000+2400,2,$r2,$request,$rpc);
// bell 3: 08:40 -> 09:20 (the user said lessons end 10:00; a 4th bell 09:30-10:10 would be the same test)
$id3 = bell($s,$cfg,$class,$teacher,$base+300+6000,$base+300+6000+2400,3,$r3,$request,$rpc);

$job1 = $s->get('recording',$id1);
must($job1['state'] === 'queued', 'bell 1 is queued for render after its close');
must($job1['not_before'] === ($base+300+2400) + 180*60, 'not_before = close + 180 minutes exactly');

// the crucial window: during the school hours (07:00-09:20) NO bell may be offered for render
foreach ([$base+60, $base+1800, $base+300+1200, $base+300+3000+1200, $base+300+6000+1200] as $during) {
    $work = cl_rec_work($s, $workerId, $during, null);
    must($work === null, 'no render work is offered during class hours at +' . ($during-$base) . 's');
}

// break at 07:45: still no render of bell 1 (only 5 minutes since its close)
must(cl_rec_work($s,$workerId,$base+300+2400+300,null) === null, 'five minutes after bell 1 close: no render (delay is 180)');

// 10:40 = bell 1 close (07:40) + 180 min -> bell 1 becomes eligible (subject to off-peak)
$due1 = ($base+300+2400) + 180*60;
must(cl_rec_work($s,$workerId,$due1,null)['id'] === $id1, 'at close+180m bell 1 is the first render');
must(cl_rec_work($s,$workerId,$due1-1,null) === null, 'one second earlier it is still not offered');

// bell 2 closes 08:30; +180 = 11:30. At 10:40 bell 2 must NOT be offered (its own delay is not over)
$job2 = $s->get('recording',$id2);
must($job2['state'] === 'queued', 'bell 2 is queued');
must($job2['not_before'] === ($base+300+3000+2400) + 180*60, 'bell 2 not_before = its own close + 180m');
$work = cl_rec_work($s,$workerId,$due1,null); must($work !== null && $work['id'] === $id1, 'at 10:40 only bell 1 is due; bell 2 is not');

// bell 3 closes 09:20; +180 = 12:20
$job3 = $s->get('recording',$id3);
must($job3['not_before'] === ($base+300+6000+2400) + 180*60, 'bell 3 not_before = its own close + 180m');

// At 11:30 bell 2 due; if bell 1 still queued, the oldest (bell 1) wins -> rotation by close time
$w2=cl_rec_work($s,$workerId,($base+300+3000+2400)+180*60,null); must(($w2['id']??null) === $id1, 'oldest closed film renders first (نوبتی)');

// An open class during the evening must block render even after the delay: off-peak rule
$late = ($base+300+2400) + 180*60 + 600;
$s->put('lesson', str_repeat('f',32), ['id'=>str_repeat('f',32),'class_id'=>16,'phase'=>'live','room'=>$cfg['room_prefix'].'-v4-c16-'.str_repeat('9',24),
    'date'=>cl_day($late)->format('Y-m-d'),'deadline'=>$late+3600,'started'=>$late-60,'sample'=>$late,'teacher'=>7,'staff'=>[],'pulses'=>[],'seen'=>[]]);
$s->put('active','16',['id'=>str_repeat('f',32)]);
// The plan only consults the queue when the school is off-peak; that gate is what keeps the
// processor free during bells. An open bell must make off-peak false, and the plan must then
// hand the worker no work at all.
must(cl_rec_offpeak($s,$cfg,$late) === false, 'an open class means off-peak is false');
$plan = cl_rec_worker($s,$cfg,['action'=>'plan','protocol'=>2,'worker'=>$workerId,'available'=>true,
    'plan_format'=>CL_REC_PAGED_PLAN],$late,$rpc,$request);
must(($plan['work'] ?? null) === null, 'the plan hands no render work while a class is open');
$s->put('active','15',['id'=>$id3]); $s->delete('active','16'); $s->delete('lesson',str_repeat('f',32));

// The worker must never receive a render command from poll while off-peak is false
$poll = cl_rec_worker($s,$cfg,['action'=>'poll','protocol'=>2,'worker'=>$workerId,'id'=>$id1,'available'=>true,
    'plan_format'=>CL_REC_PAGED_PLAN],$base+300+6000+1200,$rpc,$request);
must(($poll['command'] ?? null) !== 'render', 'poll during class hours never answers render');

// The admin's «همین حالا بساز» is an override of the *delay*, never of the *class hours*. A film
// queued by the button at 08:00 - in the middle of bell 3 - must still wait for the bell.
$during = $base+300+1200; // 07:20, bell 1 is live
$s->put('lesson', $id1, array_replace($s->get('lesson',$id1), ['phase'=>'finished','deadline'=>$during+1800,'date'=>cl_day($during)->format('Y-m-d')]));
$s->put('active','15',['id'=>$id1]);
$s->put('recording',$id1, array_replace($s->get('recording',$id1), ['not_before'=>$during,'state'=>'queued','closed_at'=>$during-60,
    'rendered_at'=>$during-30,'total'=>10,'sent'=>0]));
$s->put('record-pending',$id1,['id'=>$id1]);
must(cl_rec_offpeak($s,$cfg,$during) === false, 'a live bell still means on-peak at the moment of the button press');
$plan = cl_rec_worker($s,$cfg,['action'=>'plan','protocol'=>2,'worker'=>$workerId,'available'=>true,
    'plan_format'=>CL_REC_PAGED_PLAN],$during,$rpc,$request);
must(($plan['work'] ?? null) === null, 'the button does not put the film ahead of a live bell');
$hold = cl_rec_worker($s,$cfg,['action'=>'poll','protocol'=>2,'worker'=>$workerId,'id'=>$id1,'available'=>true,
    'plan_format'=>CL_REC_PAGED_PLAN],$during,$rpc,$request);
must(($hold['command'] ?? null) === 'hold', 'poll answers hold (never render) to a button press during class');
// Even a rendered, fully eligible film may not be handed a send permit while a bell is open.
$refused = false;
try {
    cl_rec_worker($s,$cfg,['action'=>'claim','protocol'=>2,'worker'=>$workerId,'id'=>$id1,'available'=>true,
        'part'=>1,'total'=>10,'plan_format'=>CL_REC_PAGED_PLAN],$during,$rpc,$request);
} catch (ClassroomError $e) { $refused = $e->status === 409; }
must($refused, 'not even a send permit is issued during a bell');
// After the last bell the same film is the first one offered.
$after = $base+300+6000+2400+60;
$s->delete('active','15'); $s->delete('lesson',$id1);
must(cl_rec_offpeak($s,$cfg,$after) === true, 'the school is off peak after the last bell');
must((cl_rec_work($s,$workerId,$after,null)['id'] ?? null) === $id1, 'the button-queued film is offered first once the bells are over');

if ($fail) { fwrite(STDERR, "$fail check(s) failed\n"); exit(1); }
echo "PASS delay window: 3 bells 07:00-09:20, delay 180 -> first render exactly at each close+180m, none during class, oldest first\n";
