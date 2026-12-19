<?php
// CLI fixture: exercise the real catalogue and admission actions without a school DB.
if (PHP_SAPI!=='cli') exit;
$room=dirname(__DIR__,3).'/school-addon/upload/online-classroom';
require $room.'/textbooks.php';require $room.'/book-import.php';require __DIR__.'/../pilot/adapter.php';
define('TEST_CACHE',sys_get_temp_dir().'/book-'.bin2hex(random_bytes(10)));
if(!mkdir(TEST_CACHE,0700))throw new RuntimeException('cache');
register_shutdown_function(static function(){foreach(glob(TEST_CACHE.'/*') as $f)unlink($f);rmdir(TEST_CACHE);});
class ClassroomError extends Exception{function __construct($n,$m){parent::__construct($m,$n);}}
class ClassroomStore {
 public $db=null,$data=[];
 function get($b,$id){return $this->data[$b][$id]??null;}
 function put($b,$id,$value){$this->data[$b][$id]=$value;}
 function rows($b,$n){return $this->data[$b]??[];}
 function scan($b){yield from $this->data[$b]??[];}
}
function cl_context(){return ['plugin_dir'=>TEST_CACHE];}
function cl_class_key($s){return $s;}
function cl_room_lock($db,$name,$cb){return $cb();}
function cl_access_class(){return true;}
function cl_is_staff($actor){return $actor['role']==='teacher';}
function cl_active(){return false;}
function cl_current_year(){return '1405/1406';}
function cl_classes(){return [];}
function check($v){if(!$v)throw new Exception('failed');}
function denied($cb){try{$cb();}catch(ClassroomError $e){return;}throw new Exception('expected denial');}
$s=new ClassroomStore;$y=cl_current_year();$c=['year'=>$y,'id'=>1,'key'=>'test'];
$s->put('textbook-grades',cl_book_class_key($c),['grade'=>7]);
$s->put('textbook-map',cl_book_mapping_key(7,'test',$c),['book'=>'7:math']);
$s->put('pion_active','1',['subject'=>'test','year'=>$y,'epoch'=>'ok','end'=>time()+500]);
$e=cl_book_seed($y)['7:math'];$s->put('textbook:'.$y,'7:math',$e);
$f=cl_portal_book_path($e);file_put_contents($f,'%PDF-test');$id=substr(basename($f),8,64);
$call=fn($op,$role,$ref='')=>pionScheduled($s,[],$c,['role'=>$role],['epoch'=>'ok','action'=>$op,'book'=>$ref],time(),'strlen');
$l=$call('pion-books','teacher');check(count($l['items'])===1&&$l['linked']===$l['items'][0]['id']);
denied(fn()=>$call('pion-books','student'));denied(fn()=>$call('pion-select','teacher','../'));denied(fn()=>$call('pion-select','student',$l['linked']));
check($call('pion-select','teacher',$l['linked'])['book']===$l['linked']);
check(count(cl_local_editions([$e]))===1);denied(fn()=>cl_remove_local($s,$id));check(is_file($f));unset($s->data['pion_active']);
cl_remove_local($s,$id);check(!file_exists($f));cl_portal_book_warm($s,'v1',fn()=>throw new Exception('redownload'));check($s->get('portal','book-cache')['done']);echo 'PASS mapped book, teacher select, student denial, active deletion block, removed file excluded from cache';
