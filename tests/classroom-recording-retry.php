<?php
// Mandatory: the manual "همین حالا بساز" and "تلاش دوباره" buttons must actually reach the film.
//
// A failed film only exists as a row plus its media. If the retry puts the row back to `queued`
// but forgets the `record-pending` index, the recorder's plan never sees it again: it waits for a
// poll by id that only the process which still holds the job can make. After any restart - a deploy,
// an OOM, a reboot - the button says "queued" and nothing ever happens.
require __DIR__ . '/../school-addon/upload/online-classroom/events.php';
$fail = 0;
function must(bool $c, string $what): void { global $fail; if (!$c) { $fail++; fwrite(STDERR, "FAIL $what\n"); } }
function refuses(int $code, callable $fn): void {
    try { $fn(); } catch (ClassroomError $e) { must($e->status === $code, "wrong status {$e->status}"); return; }
    must(false, 'expected a refusal');
}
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
    'api_secret'=>str_repeat('s',40),'room_prefix'=>'test-' . str_repeat('0',20),'recording_delay_minutes'=>180];
$GLOBALS['MTAG_PLUGIN_CONTEXT'] = ['recording_bot'=>static fn(string $p) => ['revision'=>1,'prefix'=>'https://example.invalid/']];
$class = cl_classes($db,'1405/1406')[15];
$teacher = ['role'=>'teacher','id'=>7,'identity'=>'teacher-7','office'=>null];
$admin = cl_school_user($db, ['admin_id'=>1], '1405/1406');
$request = static fn(string $url, array $p) => str_ends_with($url,'/getMe')
    ? ['ok'=>true,'result'=>['id'=>3]] : ['ok'=>true,'result'=>['id'=>(int)$p['chat_id'],'type'=>'group','title'=>'گروه']];
cl_rec_set_link($s,$cfg,$class,'bale:-201',$request);
$rpc = static fn(string $m): array => [];
$workerId = str_repeat('a', 32);
$now = (new DateTimeImmutable('2026-11-19 09:00:00', new DateTimeZone('Asia/Tehran')))->getTimestamp();

// A closed bell whose film reached the queue, then the renderer failed it (raw parts still on VPS).
$id = str_repeat('b', 32);
$close = $now - 60*60*4;
$s->put('recording', $id, ['id'=>$id,'class'=>15,'year'=>$class['year'],'teacher'=>7,'state'=>'failed','reason'=>'capture','live'=>false,'sent'=>0,'total'=>0,
    'worker'=>$workerId,'protocol'=>CL_REC_PROTOCOL,'plan_format'=>CL_REC_PAGED_PLAN,'begin'=>$close-2400,
    'deadline'=>$close,'closed_at'=>$close,'expires'=>$close + CL_REC_RETENTION,'started_at'=>$close-2400,'parts'=>2,
    'caption'=>'فیلم کلاس هفتم ۱ · ریاضی · پنجشنبه ۱۴۰۵/۰۸/۲۹','target'=>cl_rec_link($s,$class),
    'tries'=>5,'retry_at'=>$now - 100]);
$s->put('lesson', $id, ['id'=>$id,'class_id'=>15,'phase'=>'finished','date'=>cl_day($close)->format('Y-m-d'),
    'class_name'=>$class['name'],'subject'=>'ریاضی','teacher'=>7,'room'=>$cfg['room_prefix'].'-v4-c15-'.str_repeat('b',24)]);

must(cl_rec_command($s,$cfg,$s->get('recording',$id),$now)['command']==='retain','retain failed render inputs');
foreach (['۱'=>1,'٧٢٠'=>720,'5'=>5] as $raw=>$minutes) must(cl_rec_parse_delay((string)$raw)===$minutes,'valid delay');
foreach (['0','۷۲۱','',null,[], '1.5','-3','1e2'] as $raw) must(cl_rec_parse_delay($raw)===null,'invalid delay');
// 1) The button "همین حالا بساز" must make the film discoverable by the recorder's plan.
cl_rec_control($s,$cfg,$class,$teacher,['recording'=>$id,'op'=>'retry-render'],$now);
$job = $s->get('recording',$id);
must(cl_rec_command($s,$cfg,$job,$now)['retry_fault']===true,'authorize worker retry');
must($job['state'] === 'queued' && $job['not_before'] === $now, 'retry-render queues the film immediately');
must(($s->get('record-pending',$id)['id'] ?? null) === $id, 'retry-render returns the film to the queue index');
$plan = cl_rec_worker($s,$cfg,['action'=>'plan','protocol'=>2,'worker'=>$workerId,'available'=>true,
    'plan_format'=>CL_REC_PAGED_PLAN],$now,$rpc,$request);
must(($plan['work'] ?? null) === $id, 'the recorder is offered the retried film straight away');

// 2) Same for a rendered film whose send failed: "تلاش دوباره برای ارسال".
$id2 = str_repeat('c', 32);
$s->put('recording', $id2, ['id'=>$id2,'class'=>15,'year'=>$class['year'],'teacher'=>7,'state'=>'failed','reason'=>'provider','live'=>false,'sent'=>0,
    'total'=>2,'rendered_at'=>$close + 60,'worker'=>$workerId,'protocol'=>CL_REC_PROTOCOL,'plan_format'=>CL_REC_PAGED_PLAN,
    'begin'=>$close-2400,'deadline'=>$close,'closed_at'=>$close,'expires'=>$close + CL_REC_RETENTION,
    'started_at'=>$close-2400,'parts'=>2,'tries'=>5,'retry_at'=>$now - 100,
    'caption'=>'فیلم کلاس هفتم ۱ · ریاضی · پنجشنبه ۱۴۰۵/۰۸/۲۹','target'=>cl_rec_link($s,$class)]);
$s->put('lesson', $id2, ['id'=>$id2,'class_id'=>15,'phase'=>'finished','date'=>cl_day($close)->format('Y-m-d'),
    'class_name'=>$class['name'],'subject'=>'ریاضی','teacher'=>7,'room'=>$cfg['room_prefix'].'-v4-c15-'.str_repeat('c',24)]);
cl_rec_control($s,$cfg,$class,$admin,['recording'=>$id2,'op'=>'retry-send'],$now);
must(($s->get('record-pending',$id2)['id'] ?? null) === $id2, 'retry-send returns the film to the queue index');
$plan = cl_rec_worker($s,$cfg,['action'=>'plan','protocol'=>2,'worker'=>$workerId,'available'=>true,
    'plan_format'=>CL_REC_PAGED_PLAN],$now,$rpc,$request);
// One film at a time: the first retried film still owns the slot, so the second is queued
// behind it - but it IS in the plan, which is what the broken version never achieved.
must(in_array($id2, $plan['pending'] ?? [], true), 'the resent film is in the plan');
must(($plan['work'] ?? null) === $id, 'the plan still finishes the earlier film first');

// 3) A finished film sent to a group that was removed must not silently vanish either: the retry
// path that marks it `uncertain` keeps its row discoverable until retention ends.
$id3 = str_repeat('d', 32);
$s->put('recording', $id3, ['id'=>$id3,'class'=>15,'year'=>$class['year'],'teacher'=>7,'state'=>'queued','live'=>false,'sent'=>0,'total'=>1,
    'rendered_at'=>$close + 60,'worker'=>$workerId,'protocol'=>CL_REC_PROTOCOL,'plan_format'=>CL_REC_PAGED_PLAN,
    'begin'=>$close-2400,'deadline'=>$close,'closed_at'=>$close,'expires'=>$close + CL_REC_RETENTION,
    'started_at'=>$close-2400,'parts'=>1,'caption'=>'فیلم','target'=>cl_rec_link($s,$class),
    'flight'=>['part'=>1,'attempt'=>str_repeat('e',32),'until'=>$now - 1]]);
$s->put('recording',$id3, $s->get('recording',$id3));
$poll = cl_rec_worker($s,$cfg,['action'=>'poll','protocol'=>2,'worker'=>$workerId,'id'=>$id3,'available'=>true,
    'plan_format'=>CL_REC_PAGED_PLAN],$now,$rpc,$request);
must($s->get('recording',$id3)['state'] === 'uncertain' && $poll['command'] === 'retain',
    'a lost receipt becomes uncertain and is retained for a person');

if ($fail) { fwrite(STDERR, "$fail check(s) failed\n"); exit(1); }
echo "PASS retry-render and retry-send really hand the film back to the recorder\n";
