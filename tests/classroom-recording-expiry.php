<?php
// A settled film must outlive its own render window.
//
// The render delay is measured from the bell's real close (closed_at). Settlement, however, can
// run hours later - a recorder that could not report parts, a VPS reboot, a media outage. If the
// expiry was only "now + 24h" and the render window is "closed_at + 24h" (delay 1440), the film
// expired *before it was ever allowed to render*. That is precisely the after-class render this
// school depends on, so it must be impossible.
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
    'recording_delay_minutes'=>720];   // the maximum the settings page allows
$GLOBALS['MTAG_PLUGIN_CONTEXT'] = ['recording_bot'=>static fn(string $p) => ['revision'=>1,'prefix'=>'https://example.invalid/']];
$class = cl_classes($db,'1405/1406')[15];
$teacher = ['role'=>'teacher','id'=>7,'identity'=>'teacher-7','office'=>null];
$request = static fn(string $url, array $p) => str_ends_with($url,'/getMe')
    ? ['ok'=>true,'result'=>['id'=>3]] : ['ok'=>true,'result'=>['id'=>(int)$p['chat_id'],'type'=>'group','title'=>'گروه']];
cl_rec_set_link($s,$cfg,$class,'bale:-201',$request);
$rpc = static fn(string $m): array => [];

// Thursday 2026-11-19, bell 1 closes at 07:40 Tehran.
$close = (new DateTimeImmutable('2026-11-19 07:40:00', new DateTimeZone('Asia/Tehran')))->getTimestamp();
$id = str_repeat('1', 32);
$room = $cfg['room_prefix'].'-v4-c15-'.str_repeat('1',24);
$live = ['id'=>$id,'class_id'=>15,'class_name'=>$class['name'],'year'=>$class['year'],'teacher'=>7,'slot'=>1,
    'subject'=>'ریاضی','period'=>'زنگ ۱','date'=>cl_day($close)->format('Y-m-d'),'phase'=>'live','sample'=>$close,'room'=>$room,
    'started'=>$close-2400,'created'=>$close-2401,'deadline'=>$close,'staff'=>['teacher-7'=>'PA_s'],'active_seconds'=>10,
    'pulses'=>['teacher-7'=>['sid'=>'PA_s','at'=>$close]],'seen'=>['teacher-7'=>'PA_s']];
$s->put('lesson',$id,$live); $s->put('active','15',['id'=>$id]);
$s->put('record-worker','heartbeat',['at'=>$close,'protocol'=>2,'plan_format'=>CL_REC_PAGED_PLAN,'available'=>true,
    'worker'=>str_repeat('a',32),'capture_space'=>true]);
cl_rec_start($s,$cfg,$class,$live,$teacher,$close-2400);
$job = $s->get('recording',$id);
must($job['state'] === 'recording', 'the bell records');

// The recorder died before ever reporting a part. The server settles the hour itself - as the
// run-over tick does - long after the class, at 23:30 the same day.
$settledAt = (new DateTimeImmutable('2026-11-19 23:30:00', new DateTimeZone('Asia/Tehran')))->getTimestamp();
$lesson = $s->get('lesson',$id);
must(cl_rec_settle($s,$cfg,$s->get('recording',$id),$lesson,$settledAt), 'the run-over hour is settled, not deleted');
$job = $s->get('recording',$id);
must($job['state'] === 'queued', 'the settled hour is queued');
// `closed_at` records when the bell actually ended, which here is the moment the server settled
// it: nothing had told the site earlier. The window therefore starts at that settled close.
must($job['not_before'] === $job['closed_at'] + 720*60, 'the render window starts 12h after the recorded close');

// 12 hours after a 07:40 close is 19:40 - already past when the server settled it at 23:30.
// The film is due at once. It must NOT have expired on the way in.
must($job['expires'] > $settledAt, 'a settled film has not already expired');
must($job['expires'] > $job['not_before'], 'the film outlives its own render window');
must(cl_rec_work($s, str_repeat('a',32), $job['not_before'], null) === $job, 'the settled film is offered at its own window');

// The worst case the architecture allows: settled at the last possible second, delay at its max.
// The retention floor must still cover the whole window from the real close.
$late = $close + CL_REC_SETTLE - 1;     // the very edge of the settle window
$id2 = str_repeat('2', 32);
$job2 = ['id'=>$id2,'state'=>'discarded','class'=>15,'live'=>false,'sent'=>0,'total'=>0,
    'worker'=>str_repeat('a',32),'protocol'=>CL_REC_PROTOCOL,'plan_format'=>CL_REC_PAGED_PLAN,
    'begin'=>$close-2400,'deadline'=>$close,'expires'=>$close + CL_REC_RETENTION,'closed_at'=>$close,
    'started_at'=>$close-2400,'parts'=>0,'title'=>['school'=>'مدرسه','subject'=>'ریاضی']];
$s->put('recording',$id2,$job2);
$lesson2 = $live + ['id'=>$id2,'phase'=>'finished','recorder'=>'recorder-'.$id2,'recording_consent'=>true];
$s->put('lesson',$id2,$lesson2);
must(cl_rec_settle($s,$cfg,$s->get('recording',$id2),$s->get('lesson',$id2),$late), 'a film settled at the last second is kept');
$job2 = $s->get('recording',$id2);
must($job2['expires'] > $job2['not_before'], 'even at the settle edge the film outlives its render window (' .
    ($job2['expires'] - $job2['not_before']) . 's of margin)');

if ($fail) { fwrite(STDERR, "$fail check(s) failed\n"); exit(1); }
echo "PASS settlement keeps the film alive past its own render window (delay 720, settled hours later)\n";
