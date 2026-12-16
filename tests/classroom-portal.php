<?php
declare(strict_types=1);
require __DIR__.'/../server/portal/data.php';
require __DIR__.'/../school-addon/upload/online-classroom/activity.php';
function checkPortal(bool $ok): void { if (!$ok) throw new RuntimeException('portal assertion failed'); }
$db=new PDO('sqlite::memory:');
foreach (SCHOOL_FIELDS as $table=>$columns) {
    $db->exec("CREATE TABLE $table (".implode(' TEXT,',fields($table)).' TEXT)');
}
$db->exec('CREATE TABLE '.LOCAL_STORE.' (bucket,item,payload,PRIMARY KEY(bucket,item))');
$s=new ClassroomStore($db,LOCAL_STORE);
$db->exec("INSERT INTO settings VALUES ('secret','private'),('school_name','مدرسه')");
$db->exec("INSERT INTO academic_years VALUES ('1405-1406',1,1)");
$db->exec("INSERT INTO classes VALUES (1,'هفتم','1405-1406')");
$hash=password_hash('test',PASSWORD_BCRYPT,['cost'=>4]);
$db->prepare("INSERT INTO admins VALUES (1,'مدیر','super_admin','[]',1,'root',?)")->execute([$hash]);
$db->prepare("INSERT INTO students VALUES (2,'مینا','امینی','هفتم','1405-1406','active','mina',?)")->execute([$hash]);
$data=exportSchool($db,[],[]);
checkPortal(count($data['settings'])===1);
$data['books']=['textbook-map'=>['test'=>['id'=>1]]];
importSchool($s,$data,null);
checkPortal($s->get('textbook-map','test')['id']===1);
$version=$s->get('portal','snapshot')['version'];
$year=cl_current_year($db);
$actor=cl_school_user($db,['student_id'=>2],$year);
checkPortal(cl_access_class($db,cl_classes($db,$year)[1],$actor));
checkPortal(password_verify('test',$db->query('SELECT login_hash FROM students')->fetchColumn()));
$data['students'][0]['login_hash']='not-a-hash';
try { importSchool($s,$data,1); checkPortal(false); } catch (UnexpectedValueException $e) {}
checkPortal($version===$s->get('portal','snapshot')['version']);
checkPortal($hash===$db->query('SELECT login_hash FROM students')->fetchColumn());
foreach (array_merge(glob(__DIR__.'/../server/portal/*.php'),glob(__DIR__.'/../server/portal/public/*.php')) as $file) token_get_all(file_get_contents($file),TOKEN_PARSE);
echo "PASS portal: filtered snapshot, local identity, books and rollback\n";
// Use only the portal schema and a simulated media service, no manager callbacks or school transport.
$db->exec("INSERT INTO teachers VALUES (1,'دبیر','تست',1,0,'teacher','unused')");
$db->exec("INSERT INTO class_schedules VALUES (1,'1405-1406','هفتم','چهارشنبه','زنگ ۱','ریاضی',1)");
$now=strtotime('2026-12-16 10:00:00 Asia/Tehran');
$class=cl_classes($db,$year)[1];
$teacher=cl_school_user($db,['teacher_id'=>1],$year);
$cfg=['room_prefix'=>'test-'.str_repeat('a',20),'max_participants'=>40,'api_key'=>'test-local-key','api_secret'=>str_repeat('b',40),'signal_url'=>'wss://media.example.org'];
$ctx=['portal'=>true,'pdo'=>$db,'store'=>LOCAL_STORE,'config'=>$cfg];
$GLOBALS['MTAG_PLUGIN_CONTEXT']=$ctx;
$rpc=static function ($method,$room,$payload) use ($s) {
    checkPortal($method==='CreateRoom' && cl_active($s,1)['room']===$room);
    return [];
};
$admin=cl_school_user($db,['admin_id'=>1],$year);
$db->exec("INSERT INTO class_schedules VALUES (5,'1405-1406','هفتم','چهارشنبه','زنگ پنجم','علوم',1)");
foreach ([$admin,$teacher] as $staff) {
    $timed=cl_staff_schedule($s,$cfg+['bell_hours'=>[1=>['start'=>'11:00','end'=>'11:40']]],$class,$staff,$now);
    checkPortal(!$timed['choices'] && count($timed['unavailable'])===2);
    $manual=cl_staff_schedule($s,$cfg+['manual_bells'=>true],$class,$staff,$now);
    checkPortal(array_column($manual['choices'],'id')===[1,5] && $manual['choices'][0]['manual']);
}
checkPortal(!cl_today_slots($db,$class,$actor,$now));
echo "PASS local teacher/admin timetable and off-hours visibility\n";
$db->exec("INSERT INTO class_schedules VALUES (8,'1405-1406','هفتم','شنبه','زنگ ۱','علوم',1)");
$weekly=$cfg+['manual_bells'=>true,'weekly_bells'=>true];
foreach ([$teacher,$admin] as $staff) {
    $choices=cl_staff_schedule($s,$weekly,$class,$staff,$now)['choices'];
    checkPortal(array_column($choices,'id')===[1,5,8] && str_contains($choices[2]['label'],'شنبه'));
}
checkPortal(!cl_session_slot($db,$class,8,$now,false));
checkPortal(isset(cl_staff_schedule($s,$cfg,$class,$teacher,$now+86400)['reason']));
$makeup=cl_open_lesson($s,$ctx,$weekly,$class,$teacher,['slot'=>8],$now,$rpc);
checkPortal($makeup['source_day']==='شنبه' && $makeup['date']==='2026-12-16');
checkPortal($makeup['id']!==cl_lesson_id($class,'زنگ ۱',$makeup['date']));
checkPortal(cl_matches_slot($makeup,cl_session_slot($db,$class,8,$now,true)));
$s->delete("active");
echo "PASS weekly teacher/admin selection and local makeup session\n";
$lesson=cl_open_lesson($s,$ctx,$cfg,$class,$teacher,['slot'=>1],$now,$rpc);
checkPortal(cl_starting($lesson,$now+65) && !cl_starting($lesson,$now+90));
checkPortal(!cl_starting(array_replace($lesson,['deadline'=>$now+40]),$now+40));
try { cl_ticket($cfg,$lesson,$teacher,['lesson'=>$lesson['id'],'epoch'=>'old'],$now+45); checkPortal(false); }
catch (ClassroomError $e) { checkPortal($e->status===409); }
$ticket=cl_ticket($cfg,$lesson,$teacher,['lesson'=>$lesson['id'],'epoch'=>cl_epoch($lesson)],$now);
checkPortal($ticket['url']===$cfg['signal_url'] && substr_count($ticket['token'],'.')===2);
echo "PASS offline portal starts a scheduled lesson and signs teacher ticket locally\n";
$dir=sys_get_temp_dir().'/portal-'.bin2hex(random_bytes(8));
mkdir($dir,0700);
$GLOBALS['MTAG_PLUGIN_CONTEXT']['plugin_dir']=$dir;
$edition=cl_book_seed($year)['7:math'];
$bytes="%PDF-1.7\n".str_repeat('A',160)."\n%%EOF";
$fp=tmpfile();
try { cl_portal_book_copy($edition,$fp,fn()=>true); checkPortal(false); }
catch (ClassroomError $e) { checkPortal($e->status===409); }
file_put_contents(cl_portal_book_path($edition),$bytes);
checkPortal(cl_portal_book_copy($edition,$fp,fn()=>true)===strlen($bytes));
rewind($fp); checkPortal(stream_get_contents($fp)===$bytes); fclose($fp);
cl_portal_book_warm($s,$version,static function(){throw new RuntimeException('active lesson must not download');});
unlink(cl_portal_book_path($edition)); rmdir($dir);
echo "PASS local-only classroom PDF read, missing file and live download guard\n";
require __DIR__.'/../server/portal/groups.php';
$secret=$cfg['api_secret'];
$GLOBALS['MTAG_PLUGIN_CONTEXT']['recording_bot']=static fn($provider)=>portalBotRead($s,$provider,$secret);
$request=static fn($url,$payload)=>['ok'=>true,'result'=>['type'=>'group','id'=>'-123','title'=>'هفتم']];
portalRegisterGroup($s,$secret,'bale','-123','abc-test-token-value',$request);
checkPortal(!str_contains(json_encode($s->get('portal-bots','bale')),'abc-test-token-value'));
checkPortal(portalBotRead($s,'bale','different')===null);
checkPortal(cl_rec_inventory($db,'bale')[0]['chat_id']==='-123');
cl_rec_set_link($s,$cfg,$class,'bale:-123',$request);
checkPortal(cl_rec_link($s,$class)['title']==='هفتم');
cl_rec_set_link($s,$cfg,$class,'');
checkPortal(cl_rec_link($s,$class)===null);
$rows=cl_schedule_rows($db)->fetchAll(PDO::FETCH_ASSOC);
checkPortal(cl_slots_for_date($db,$class,$now,$rows)===cl_slots_for_date($db,$class,$now));
echo "PASS portal group registration, encryption, mapping, unlink and batched timetable\n";
$s->delete('active');
mkdir($dir,0700);
$s->put('portal','book-cache',['done'=>true,'token'=>'prior','version'=>$version]);
$s->put('portal','book-request',['token'=>'fresh']);
$s->put('pion_active','1',['end'=>time()+900]);
$downloads=0;
$fake=static function(array $edition,$out)use(&$downloads,$bytes): int {++$downloads;return fwrite($out,$bytes);};
cl_portal_book_warm($s,$version,$fake);
checkPortal($downloads===0);
$s->delete('pion_active','1');
for($i=0;$i<5;$i++) cl_portal_book_warm($s,$version,$fake);
$cache=$s->get('portal','book-cache');
checkPortal($downloads===3 && $cache['done'] && $cache['ready']===3 && $cache['token']==='fresh');
$s->put('portal','book-request',['token'=>'again']);
cl_portal_book_warm($s,$version,$fake);
checkPortal($downloads===3 && $s->get('portal','book-cache')['done']);
foreach(glob($dir.'/edition-*.pdf') as $pdf)unlink($pdf);
rmdir($dir);
echo "PASS book sync skips active Pion sessions and reuses cached editions\n";
$s->put('lesson',$lesson['id'],array_replace($lesson,['phase'=>'finished','started'=>$now,'ended'=>$now+60]));
$repeatCfg=$cfg+['repeat_bells'=>true];
$choice=CL_REPEAT_PREFIX.$lesson['id'];
foreach ([$admin,$teacher] as $staff) {
    checkPortal(in_array($choice,array_column(cl_staff_schedule($s,$repeatCfg,$class,$staff,$now+90)['choices'],'id'),true));
}
$again=cl_open_lesson($s,$ctx,$repeatCfg,$class,$teacher,['slot'=>$choice],$now+90,$rpc);
checkPortal($again['id']!==$lesson['id'] && $again['repeat_of']===$lesson['id'] && $s->get('lesson',$lesson['id'])['phase']==='finished');
echo "PASS portal repeat preserves original session\n";
require_once __DIR__.'/../school-addon/bridge/exchange.php';
$db->exec("CREATE TABLE bot_chats (platform TEXT,chat_id TEXT,title TEXT,status TEXT,chat_type TEXT)");
$db->exec("INSERT INTO settings VALUES ('telegram_bot_token','test-token-telegram')");
$db->exec("INSERT INTO bot_chats VALUES ('telegram','-321','هفتم','member','supergroup'),('telegram','-123','قدیم','left','group'),('telegram','123','خصوصی','member','private')");
$key=bin2hex(random_bytes(32));
$box=cl_bridge_groups($db,$key);
portalImportGroups($s,$box,$key,$secret);
checkPortal(portalBotRead($s,'telegram',$secret)===portalBot('telegram','test-token-telegram'));
checkPortal(!str_contains(json_encode($s->get('portal-bots','telegram')),'test-token-telegram'));
checkPortal(array_column(cl_rec_inventory($db,'telegram'),'chat_id')===['-321']);
try {portalImportGroups($s,$box,'wrong-key',$secret);checkPortal(false);} catch (UnexpectedValueException $e) {}
$db->exec("DELETE FROM settings WHERE key_name='telegram_bot_token'");
portalImportGroups($s,cl_bridge_groups($db,$key),$key,$secret);
checkPortal(!portalBotRead($s,'telegram',$secret) && portalBotRead($s,'bale',$secret)!==null);
echo "PASS encrypted group transfer, filtering, revocation and manual fallback\n";
$lesson['camera_codec']='vp8';
$lesson['seen']=$lesson['staff']=['teacher-1'=>'PA_abc'];
$lesson['screen']=['identity'=>'teacher-1','sid'=>'PA_abc'];
$peers=['teacher-1'=>['identity'=>'teacher-1','sid'=>'PA_abc','tracks'=>[]]];
$grant=static function ($method,$room,$data) use (&$sources) {
    $sources=$data['permission']['canPublishSources'];
    return ['sid'=>'PA_abc','identity'=>'teacher-1','permission'=>$data['permission'],'tracks'=>[]];
};
$shareCfg=$cfg+['screen_share'=>true,'screen_audio'=>true];
checkPortal(cl_sync_media($shareCfg,$lesson,$peers,$grant) && in_array('SCREEN_SHARE_AUDIO',$sources,true));
unset($lesson['screen']);
checkPortal(cl_sync_media($shareCfg,$lesson,$peers,$grant) && !in_array('SCREEN_SHARE_AUDIO',$sources,true));
echo "PASS screen sound permission bounded to presentation\n";
require_once __DIR__.'/../server/livecore/pilot/adapter.php';
$s->delete('active');
$data['students'][0]['login_hash']=$hash;
$data['classes'][]=['id'=>3,'name'=>'هشتم','academic_year'=>'1405-1406'];
$data['students'][0]['class_name']='هشتم';
$s->put('pion_active','1',['epoch'=>'busy']);
try {pionSchoolImport($s,$data,null,null,$version);checkPortal(false);} catch(RuntimeException $e){checkPortal($e->getMessage()==='School sync deferred');}
$s->delete('pion_active');
pionSchoolImport($s,$data,null,null,$version);
$next=$s->get('portal','snapshot')['version'];
$actor=cl_school_user($db,['student_id'=>2],$year);
checkPortal($next!==$version && cl_access_class($db,cl_classes($db,$year)[3],$actor) && !cl_access_class($db,cl_classes($db,$year)[1],$actor));
pionSchoolImport($s,$data+['groupBox'=>'nonce'],null,static fn()=>$s->put('test','groups',['synced'=>true]),$next);
checkPortal($next===$s->get('portal','snapshot')['version'] && $s->get('test','groups')['synced']);
echo "PASS Pion school sync, active guard, student transfer and unchanged session\n";
