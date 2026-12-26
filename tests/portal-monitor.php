<?php
declare(strict_types=1);
require __DIR__.'/../school-addon/upload/online-classroom/activity.php';
$db=new PDO('sqlite::memory:');
$table='mtg_plug_store_'.str_repeat('b',32);
$db->exec("CREATE TABLE `$table` (bucket TEXT,item TEXT,payload TEXT,PRIMARY KEY(bucket,item))");
$s=new ClassroomStore($db,$table);
$db->exec("CREATE TABLE admins(id INTEGER,role TEXT,status INTEGER);INSERT INTO admins VALUES(1,'super_admin',1)");
$admin=true;$actor=['role'=>'admin','id'=>1];$token='';$_SERVER['REQUEST_METHOD']='GET';
$s->put('pion_active','7',['class'=>7,'subject'=>'<test>','class_name'=>'کلاس','start'=>time(),'end'=>time()+60]);
ob_start();require __DIR__.'/../server/livecore/pilot/monitor.php';$html=ob_get_clean();
verifyMonitor(str_contains($html,'&lt;test&gt;') && str_contains($html,'موانع به‌روزرسانی: 1'));
$s->delete('pion_active','7');
$cfg=['room_prefix'=>'test'];$actor=['identity'=>'admin-1'];
function verifyMonitor(bool $v):void{if(!$v)throw new RuntimeException('monitor assertion');}
foreach(['pion_pending','pion_movies'] as $bucket){
 $item=str_repeat('a',24);$row=['class'=>5,'epoch'=>$item];$s->put($bucket,$item,$row);
 $request=compact('bucket','item')+['op'=>'remove','stamp'=>monitorStamp($bucket,$item,$row)];
 try{monitorRun($s,$cfg,$actor,$request);verifyMonitor(false);}catch(RuntimeException $e){verifyMonitor($e->getMessage()==='');}
 $request['confirm']='yes';$s->put($bucket,$item,$row+['after'=>34]);
 try{monitorRun($s,$cfg,$actor,$request);verifyMonitor(false);}catch(RuntimeException $e){verifyMonitor($e->getMessage()==='');}
 $s->put($bucket,$item,$row);
 if($bucket==='pion_movies'){
  $s->put('movie-progress',$item,['sending_until'=>time()+60]);monitorRun($s,$cfg,$actor,$request);
  verifyMonitor($s->get($bucket,$item)===$row);$s->delete('movie-progress',$item);
 }
 monitorRun($s,$cfg,$actor,$request);verifyMonitor($s->get($bucket,$item)===null);
}
verifyMonitor(count($s->rows('monitor-removed',10))===2);
verifyMonitor(monitorRow($s,'portal','settings')===null);
echo "PASS portal monitor\n";
