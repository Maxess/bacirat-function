<?php
declare(strict_types=1);
require __DIR__.'/../plugin-manager/plugins/school-plugins.php';
function ok(bool $value):void { if (!$value) throw new RuntimeException('bridge assertion failed'); }
[$manifest,$raw,$files]=mpm_read_package(__DIR__.'/../artifacts/school-classroom-plugin-v0.5.3.zip');
ok($manifest['id']==='school-classroom' && isset($manifest['routes']['bridge']) && !isset($manifest['routes']['api']));
$dir=sys_get_temp_dir().'/school-'.bin2hex(random_bytes(6));
mkdir($dir,0700);
foreach ($files as $file=>$bytes) {
    token_get_all($bytes,TOKEN_PARSE);
    file_put_contents($dir.'/'.$file,$bytes);
}
require $dir.'/notifications.php';
require $dir.'/data.php';
require $dir.'/transport.php';
require $dir.'/exchange.php';
$db=new PDO('sqlite::memory:');
foreach (SCHOOL_FIELDS as $table=>$columns) {
    $names=str_replace(['login_name','login_hash'],[$table==='admins'?'username':'national_id','password'],fields($table));
    if ($table==='teachers') $names=array_diff($names,['last_name','is_deputy']);
    $db->exec("CREATE TABLE $table (".implode(' TEXT,',$names).' TEXT)');
}
$db->exec("CREATE TABLE subjects (id INT,name TEXT,code TEXT,grade_level TEXT)");
$db->exec("INSERT INTO subjects VALUES (7,'ریاضی','DRS-7','هفتم')");
$db->exec("INSERT INTO teachers VALUES (1,'دبیر',1,'۰۰۱۲',NULL)");
$db->exec("INSERT INTO students VALUES (3,'قدیمی','امینی','هفتم','1404-1405','active','00123','legacy')");
$db->exec("INSERT INTO students VALUES (1,'تکراری','امینی','هفتم','1405/1406','active','00123','legacy')");
$db->prepare("INSERT INTO admins VALUES (1,'مدیر','super_admin','[]',1,'admin',?)")->execute([password_hash('test',PASSWORD_BCRYPT,['cost'=>4])]);
$db->exec('CREATE TABLE '.LOCAL_STORE.' (bucket,item,payload,PRIMARY KEY(bucket,item))');
$s=new ClassroomStore($db,LOCAL_STORE);
$db->exec("INSERT INTO academic_years VALUES ('1405-1406',1,1)");
$db->prepare("INSERT INTO students VALUES (2,'مینا','امینی','هفتم','1405-1406','active','۰۰۱۲۳',?)")->execute([password_hash('test',PASSWORD_BCRYPT,['cost'=>4])]);
$db->exec("ALTER TABLE students ADD serial_number TEXT");
$db->exec("UPDATE students SET serial_number='ب/۲۶/۲۶۵۴۸۶' WHERE id=2");
$post=['portal_origin'=>'https://class.example.org','bridge_sync'=>'yes','bridge_groups'=>'yes','bot'=>['bale'=>'yes']];
foreach (MPM_BRIDGE_TABLES as $table=>$label) $post['mapping'][$table]=['login_name'=>'login_name','login_hash'=>'login_hash'];
$cfg=mpm_bridge_values($db,['room_prefix'=>'test','bell_hours'=>[1=>['start'=>'08:00']]],$post,'https://school.example.org');
$key=$cfg['bridge_key'];
ok(strlen($key)===64 && $cfg['notify_school_bale'] && !$cfg['notify_school_telegram']);
ok(mpm_bridge_values($db,$cfg,$post,'https://school.example.org')['bridge_key']===$key);
ok(mpm_bridge_values($db,$cfg,$post+['rotate'=>'yes'],'https://school.example.org')['bridge_key']!==$key);
$db->exec("INSERT INTO settings VALUES ('bale_bot_token','dummy-token-school')");
$db->exec("CREATE TABLE bot_chats (platform TEXT,chat_id TEXT,title TEXT,status TEXT,chat_type TEXT)");
$db->exec("INSERT INTO bot_chats VALUES ('bale','-100','گروه','member','group'),('bale','123','private','member','private')");
ok($cfg['bridge_groups']===true);
$time=time();
$request=static function(string $action,array $data=[],string $nonce='') use ($s,$cfg,$key,$time) {
    $nonce=$nonce ?: bin2hex(random_bytes(24));
    $body=json_encode(compact('nonce','action','data')+['at'=>$time]);
    $reply=cl_bridge_exchange($s,$cfg,$body,bridgeMac($key,$body),$time);
    ok(hash_equals(bridgeMac($key,$nonce.$reply['body']),$reply['mac']));
    return json_decode($reply['body'],true);
};
try { cl_bridge_exchange($s,$cfg,'{}','invalid',$time); ok(false); } catch (ClassroomError $e) {ok($e->status===403);}
$nonce=bin2hex(random_bytes(24));
$snap=$request('snapshot',[],$nonce);
ok(!isset($snap['groupBox']));
$botSnap=$request('snapshot',['groupSync'=>1]);
ok(isset($botSnap['groupBox']) && !str_contains(json_encode($botSnap),'dummy-token-school'));
ok(!isset($snap["students"][0]["serial_number"]) && in_array(baciSerialProof($key,2,"۰۲۶۵۴۸۶"),$snap["students"][0]["serial_proofs"],true));
ok(baciSerialProof($key,2,"۰۰۱۲۳")===null);
ok(count($snap['students'])===1 && $snap['students'][0]['id']==2 && $snap['students'][0]['login_name']==='00123' && $snap['bells']===$cfg['bell_hours']);
ok($snap['teachers'][0]['login_name']==='0012' && $snap['admins'][0]['login_name']==='admin' && $snap['subjects'][0]['id']===7);
ok($s->get('bridge','last-snapshot')['locked']===1);
try { $request('snapshot',[],$nonce); ok(false); } catch (ClassroomError $e) {ok($e->status===409);}
$id=bin2hex(random_bytes(16));
$lesson=['id'=>$id,'phase'=>'finished','roster'=>['student-2'=>'مینا'],'seconds'=>['student-2'=>180],'started'=>$time-240,'ended'=>$time,'active_seconds'=>240,'class_name'=>'هفتم','period'=>'1','date'=>'2026-12-14','subject'=>'ریاضی'];
ok($request('attendance',$lesson)['accepted']===$id);
$sent=[];
$bot=static function ($provider) use (&$sent) {
    ok($provider==='bale');
    return ['revision'=>'test','active'=>fn()=>true,'links'=>fn($student)=>['777'],'private'=>fn()=>true,
        'send'=>static function ($student,$chat,$text) use (&$sent) { $sent[]=$text; return true; }];
};
cl_delivery_job($s,$cfg,$bot);
$request('attendance',$lesson);
cl_delivery_job($s,$cfg,$bot);
ok(count($sent)===1 && str_contains($sent[0],'۳ دقیقه حضور'));
foreach (array_keys($files) as $file) unlink($dir.'/'.$file);
rmdir($dir);
echo "PASS packaged plugin, settings, signed sync, replay rejection, legacy report, one Bale delivery\n";
