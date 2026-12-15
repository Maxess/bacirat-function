<?php
// A recording must survive a glitch, and every stage of it must be recoverable by hand.
require __DIR__ . '/../school-addon/upload/online-classroom/events.php';
$fail = 0;
function must(bool $c, string $what): void { global $fail; if (!$c) { $fail++; fwrite(STDERR, "FAIL $what\n"); } }
function refuse(int $code, callable $fn): void {
    try { $fn(); } catch (ClassroomError $e) { must($e->status === $code, "wrong status {$e->status}"); return; }
    must(false, 'expected a refusal');
}
$db = new PDO('sqlite::memory:', null, null, [PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION]);
$t = 'mtg_plug_store_' . str_repeat('a', 32);
$db->exec("CREATE TABLE `$t` (bucket TEXT,item TEXT,payload TEXT,PRIMARY KEY(bucket,item));
 CREATE TABLE academic_years (year_name TEXT,status INT,is_default INT); INSERT INTO academic_years VALUES ('1405/1406',1,1);
 CREATE TABLE settings (key_name TEXT PRIMARY KEY,key_value TEXT); INSERT INTO settings VALUES ('current_academic_year','1405/1406'),('school_name','مدرسه');
 CREATE TABLE classes (id INT PRIMARY KEY,name TEXT,academic_year TEXT); INSERT INTO classes VALUES (15,'هفتم ۱','1405/1406'),(16,'هفتم ۲','1405/1406');
 CREATE TABLE bot_chats (platform TEXT,chat_id TEXT,title TEXT,chat_type TEXT,status TEXT);
 INSERT INTO bot_chats VALUES ('bale','-201','گروه','group','member'),('bale','-202','گروه دو','group','member');
 CREATE TABLE teachers (id INT PRIMARY KEY,full_name TEXT,academic_year TEXT,status INT,is_deputy INT);
 INSERT INTO teachers VALUES (7,'دبیر',NULL,1,0),(8,'دبیر دو',NULL,1,0);
 CREATE TABLE admins (id INT PRIMARY KEY,name TEXT,role TEXT,permissions TEXT,status INT);
 INSERT INTO admins VALUES (1,'مدیر کل','super_admin','[]',1)");
$s = new ClassroomStore($db, $t);
$cfg = ['record_lessons'=>true,'recording_secret'=>str_repeat('a',48),'api_key'=>str_repeat('k',16),
    'api_secret'=>str_repeat('s',40),'room_prefix'=>'test-' . str_repeat('0',20)];
$GLOBALS['MTAG_PLUGIN_CONTEXT'] = ['recording_bot'=>static fn(string $p) => ['revision'=>1,'prefix'=>'https://example.invalid/']];
$class = cl_classes($db,'1405/1406')[15];
$other = cl_classes($db,'1405/1406')[16];
$teacher = ['role'=>'teacher','id'=>7,'identity'=>'teacher-7','office'=>null];
$stranger = ['role'=>'teacher','id'=>8,'identity'=>'teacher-8','office'=>null];
$admin = cl_school_user($db, ['admin_id'=>1], '1405/1406');
$t0 = 1_800_000_000;
$request = static fn(string $url, array $p) => str_ends_with($url,'/getMe')
    ? ['ok'=>true,'result'=>['id'=>3]] : ['ok'=>true,'result'=>['id'=>(int)$p['chat_id'],'type'=>'group','title'=>'گروه']];
cl_rec_set_link($s,$cfg,$class,'bale:-201',$request);
cl_rec_set_link($s,$cfg,$other,'bale:-202',$request);
$room = $cfg['room_prefix'].'-v4-c15-'.str_pad('1',24,'0',STR_PAD_LEFT);
$id = str_pad('1',32,'0',STR_PAD_LEFT);
$live = ['id'=>$id,'class_id'=>15,'class_name'=>$class['name'],'year'=>$class['year'],'teacher'=>7,'slot'=>1,
    'subject'=>'ریاضی','period'=>'زنگ ۱','date'=>cl_day($t0)->format('Y-m-d'),'phase'=>'live','sample'=>$t0,'room'=>$room,
    'started'=>$t0-10,'created'=>$t0-11,'deadline'=>$t0+2000,'staff'=>['teacher-7'=>'PA_s'],'active_seconds'=>10,
    'pulses'=>['teacher-7'=>['sid'=>'PA_s','at'=>$t0]],'seen'=>['teacher-7'=>'PA_s']];
$s->put('lesson',$id,$live); $s->put('active','15',['id'=>$id]);
$s->put('record-worker','heartbeat',['at'=>$t0,'protocol'=>2,'plan_format'=>CL_REC_PAGED_PLAN,'available'=>true,
    'worker'=>str_repeat('a',32),'capture_space'=>true]);
$worker = static fn(string $action, int $at, array $extra = []) => cl_rec_worker($s,$cfg,
    ['action'=>$action,'protocol'=>2,'worker'=>str_repeat('a',32),'id'=>$id,'available'=>true] + $extra + ['plan_format'=>CL_REC_PAGED_PLAN],
    $at, static fn()=>[], $request);
cl_rec_start($s,$cfg,$class,$live,$teacher,$t0);
must($s->get('recording',$id)['state'] === 'recording', 'the recording starts');

// 1) A fault mid-class is a gap, not the end. The film keeps its parts and keeps recording.
$worker('fault',$t0+6,['reason'=>'capture']);
$job = $s->get('recording',$id);
must($job['state'] === 'recording', 'a mid-class fault does not end the recording');
must((int)$job['faults'] === 1, 'the gap is counted');
must(($job['fault_reason'] ?? null) === 'capture', 'the gap remembers why');

// 2) Running out of disk really does end a capture: there is nowhere to write.
$worker('fault',$t0+7,['reason'=>'space']);
must($s->get('recording',$id)['state'] === 'discarded', 'a full disk still stops the capture');
must(($s->get('recording',$id)['reason'] ?? null) === 'space', 'and says so');

// 3) The teacher continues the same film. The parts already written stay.
$r = cl_rec_control($s,$cfg,$class,$teacher,['recording'=>$id,'op'=>'retry-capture'],$t0+8);
$job = $s->get('recording',$id);
must($r['state'] === 'recording' && $job['state'] === 'recording', 'the teacher can continue the same film');
must(!isset($job['reason']) && (int)($job['faults'] ?? 0) === 0, 'continuing clears the fault it is recovering from');
must(($s->get('lesson',$id)['recorder'] ?? null) === 'recorder-' . $id, 'the bell is pointed back at the recording');
must($s->get('record-pending',$id) !== null, 'the worker is asked for this film again');

// 4) Other people cannot touch it, and neither can another class.
refuse(403, fn()=>cl_rec_control($s,$cfg,$class,$stranger,['recording'=>$id,'op'=>'drop-film'],$t0+9));
refuse(404, fn()=>cl_rec_control($s,$cfg,$other,$admin,['recording'=>$id,'op'=>'drop-film'],$t0+9));
refuse(400, fn()=>cl_rec_control($s,$cfg,$class,$teacher,['recording'=>$id,'op'=>'nonsense'],$t0+9));
refuse(400, fn()=>cl_rec_control($s,$cfg,$class,$teacher,['recording'=>'bad','op'=>'drop-film'],$t0+9));

// 5) Stop the capture: what was recorded is kept, the bell is closed, and the film is queued.
cl_rec_control($s,$cfg,$class,$teacher,['recording'=>$id,'op'=>'stop-capture'],$t0+20);
$job = $s->get('recording',$id);
must($job['state'] === 'queued' && $job['not_before'] === $t0+20, 'stopping keeps what was captured and queues the film');
// The film stays discoverable while it is queued: the queue is how the recorder finds work
// after a restart, and it is what the after-class render window scans.
must(($s->get('record-pending',$id)['id'] ?? null) === $id, 'a queued film stays discoverable in the queue');
must(($s->get('lesson',$id)['phase'] ?? null) === 'closing', 'stopping also ends the bell it belongs to');
must(isset($job['caption']), 'the film is captioned before its lesson row can disappear');
must(cl_rec_closed_caption($s,$job) !== null, 'the caption makes it renderable and sendable');

// 6) Re-render on demand, without waiting for the delay window.
cl_rec_control($s,$cfg,$class,$teacher,['recording'=>$id,'op'=>'retry-render'],$t0+21);
must($s->get('recording',$id)['not_before'] === $t0+21, 'rendering can be pulled forward by hand');

// 7) The render fails a few times: still recoverable, then it settles.
for ($i=1; $i<=CL_REC_FAULT_TRIES; $i++) $worker('fault',$t0+22+$i);
must($s->get('recording',$id)['state'] !== 'recording', 'a closed film never goes back to recording on a fault');
cl_rec_control($s,$cfg,$class,$teacher,['recording'=>$id,'op'=>'retry-render'],$t0+40);
must($s->get('recording',$id)['state'] === 'queued', 'the teacher can start the render again by hand');

// 8) The film is made. A send failure is retryable by hand, and dropping it is explicit.
$s->put('recording',$id, array_replace($s->get('recording',$id), ['rendered_at'=>$t0+50,'total'=>2,'sent'=>1]));
cl_rec_control($s,$cfg,$class,$teacher,['recording'=>$id,'op'=>'retry-send'],$t0+60);
$job = $s->get('recording',$id);
must($job['state'] === 'queued' && !isset($job['flight']), 'a manual re-send clears the old attempt');

// 9) Dropping the film keeps the row and says who did it. It takes two deliberate clicks.
refuse(409, fn()=>cl_rec_control($s,$cfg,$class,$admin,['recording'=>$id,'op'=>'drop-film'],$t0+70));
cl_rec_control($s,$cfg,$class,$admin,['recording'=>$id,'op'=>'drop-film','confirm'=>'yes'],$t0+70);
$job = $s->get('recording',$id);
must($job['state'] === 'discarded' && $job['reason'] === 'dropped', 'dropping is recorded as a deliberate act');
must(($job['control_by'] ?? null) === $admin['identity'], 'the row names who acted');
refuse(409, fn()=>cl_rec_control($s,$cfg,$class,$teacher,['recording'=>$id,'op'=>'retry-send'],$t0+80));

echo $fail ? "FAILED $fail\n" : "PASS a recording survives a glitch and every stage can be recovered by hand\n";
exit($fail ? 1 : 0);
