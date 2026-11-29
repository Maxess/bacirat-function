<?php
declare(strict_types=1);
require __DIR__ . '/../school-addon/upload/online-classroom/activity.php';

function check(bool $value, string $why): void { if (!$value) throw new RuntimeException($why); }
function refusal(int $status, callable $work): void
{
    try { $work(); }
    catch (ClassroomError $error) { check($error->status === $status,'Unexpected refusal: ' . $error->status); return; }
    throw new RuntimeException('Expected refusal');
}
$db = new PDO('sqlite::memory:');
$table = 'mtg_plug_store_' . str_repeat('b',32);
$db->exec("CREATE TABLE $table (bucket TEXT,item TEXT,payload TEXT,PRIMARY KEY(bucket,item));
    CREATE TABLE academic_years (year_name TEXT,status INT,is_default INT);
    INSERT INTO academic_years VALUES ('1405/1406',1,1),('1406/1407',1,0);
    CREATE TABLE settings (key_name TEXT,key_value TEXT);
    INSERT INTO settings VALUES ('current_academic_year','1405/1406');");
$s = new ClassroomStore($db,$table);
$root = tempnam(sys_get_temp_dir(),'cl-books-');
unlink($root); mkdir($root,0700); $root = realpath($root);
register_shutdown_function(static function () use ($root) {
    foreach (new RecursiveIteratorIterator(new RecursiveDirectoryIterator($root,FilesystemIterator::SKIP_DOTS),RecursiveIteratorIterator::CHILD_FIRST) as $file) {
        if ($file->isDir() && !$file->isLink()) rmdir($file->getPathname()); else unlink($file->getPathname());
    }
    rmdir($root);
});
$GLOBALS['MTAG_PLUGIN_CONTEXT'] = ['store'=>$table,'plugin_dir'=>$root];
$old = ['id'=>22,'key'=>cl_class_key('هفتم۱'),'name'=>'هفتم ۱','year'=>'1405/1406'];
$next = array_replace($old,['year'=>'1406/1407']);
$custom = array_replace($old,['id'=>23,'key'=>'الف','name'=>'الف']);
$other = array_replace($old,['id'=>24,'key'=>'هفتم2','name'=>'7/2']);
$lessonSubject = 'پیام های آسماني';
$edition = cl_book_for_slot($s,$old,$lessonSubject)['edition'];
check($edition['code'] === '741' && str_contains($edition['name'],'از من تا خدا'),'Required grade and subject correction');
check(cl_book_for_slot($s,$next,$lessonSubject)['status'] === 'unmapped','No previous-year substitution');
check(cl_book_for_slot($s,$custom,$lessonSubject)['status'] === 'unmapped','Never guess a local class grade');
$s->put('textbook-grades',cl_book_class_key($custom),['grade'=>7]);
check(cl_book_for_slot($s,$custom,$lessonSubject)['edition'] === $edition,'Explicit grade assignment');

$approved = cl_book_edition_input($next['year'],cl_book_key(7,'religion'),['code'=>'749','name'=>'چاپ سال بعد',
    'pdf'=>'https://www.chap.sch.ir/sites/default/files/new/1406-1407/changed-location.pdf']);
$s->put('textbook:' . $next['year'],'7:religion',$approved);
check(cl_book_for_slot($s,$next,$lessonSubject)['edition'] === $approved,'Stable timetable mapping with changed edition code and URL');
check(cl_current_year($db) === $old['year'] && cl_book_for_slot($s,$old,$lessonSubject)['edition'] === $edition,'Preparing a year changes neither the active year nor its edition');
$s->put('textbook-map',cl_book_mapping_key(7,$lessonSubject,$custom),['book'=>'']);
check(cl_book_for_slot($s,$custom,$lessonSubject)['status'] === 'unmapped','Explicit manual override for an ambiguous class');
check(cl_book_for_slot($s,$old,$lessonSubject)['status'] === 'queued','The override is class-specific');
$s->put('textbook:' . $next['year'],'7:religion',['year'=>$old['year'],'pdf'=>$edition['pdf']]);
check(cl_book_for_slot($s,$next,$lessonSubject)['status'] === 'unmapped','Ignore inconsistent stored years');
refusal(422,fn()=>cl_book_edition_input($next['year'],'7:religion',$edition));
foreach (['https://other.test/sites/default/files/book.pdf','http://chap.sch.ir@other.test/sites/default/files/a.pdf',
    'http://chap.sch.ir:80/sites/default/files/a.pdf','http://chap.sch.ir/sites/default/files/../foo.pdf',
    'http://chap.sch.ir/sites/default/files/%2E%2E/a.pdf','http://chap.sch.ir/sites/default/files/a.pdf?proxy=1',
    'http://chap.sch.ir\\@other.test/sites/default/files/a.pdf','http://chap.sch.ir/sites/default/files/a.html'] as $url) check(cl_book_url($url) === null,'Only direct official PDF links');
foreach (['127.0.0.1','100.64.1.2','169.254.169.254','192.168.1.2','10.0.0.1','224.0.0.1','203.0.113.15','::1','::ffff:127.0.0.1'] as $ip) {
    check(!cl_book_public_ip($ip),'Only public routing: ' . $ip);
}
check(cl_book_public_ip('1.1.1.1'),'Valid public IP');

$bytes = "%PDF-1.5\n" . str_repeat("% fixture\n",24) . "%%EOF\n";
$write = static function (array $used, $fp) use ($bytes): int {
    fwrite($fp,$bytes);
    cl_book_validate_bytes($fp,strlen($bytes));
    return strlen($bytes);
};
check(cl_book_probe($edition,$write) === strlen($bytes),'Probe validates bounded synthetic response');
check(glob($root . '/textbook-probe-*') === [],'No probe PDF retained');
$fp = fopen('php://memory','w+b');
fwrite($fp,'%PDF-1.5' . str_repeat('x',350));
refusal(422,fn()=>cl_book_validate_bytes($fp,358)); fclose($fp);
// PHP-WASM's filesystem does not enforce advisory file locks.
if (!getenv('MPM_TEST_WASM')) {
    $slot = cl_book_transfer_slot();
    refusal(429,fn()=>cl_book_probe($edition,$write)); fclose($slot);
}

$cfg = ['room_prefix'=>'test-' . str_repeat('a',20)];
$actor = ['role'=>'admin','office'=>'admin','identity'=>'admin-1'];
$teacher = ['role'=>'teacher','office'=>null,'id'=>2,'identity'=>'teacher-2'];
$make = static function (string $char, array $class) use ($s,$cfg,$lessonSubject): array {
    $now = time(); $id = str_repeat($char,32); $who = 'admin-1'; $sid = 'PA_Manager';
    $lesson = ['id'=>$id,'class_id'=>$class['id'],'class_name'=>$class['name'],'year'=>$class['year'],'subject'=>$lessonSubject,'teacher'=>2,
        'phase'=>'live','started'=>null,'board_host'=>$who,'room'=>$cfg['room_prefix'] . '-v4-c' . $class['id'] . '-' . str_repeat($char,24),
        'sample'=>$now,'deadline'=>$now+500,'date'=>cl_day($now)->format('Y-m-d'),'staff'=>[$who=>$sid],
        'seen'=>[$who=>$sid],'pulses'=>[$who=>['sid'=>$sid,'at'=>$now]]];
    $s->put('lesson',$id,$lesson);
    $s->put('active',(string)$class['id'],['id'=>$id]);
    $s->put('activity',$id,cl_activity($s,$id) + ['book'=>cl_book_for_slot($s,$class,$lessonSubject)]);
    return [$lesson,['lesson'=>$id,'epoch'=>cl_epoch($lesson),'sid'=>$sid,'wire'=>1]];
};
[$lesson,$scope] = $make('1',$old);
$id = $lesson['id'];
cl_book_import($s,$cfg,$old,$actor,$scope,static function ($used,$fp,$needed) use ($s,$lesson,$old,$scope,$write): int {
    check($needed(),'Import scoped to the live bell');
    cl_book_action($s,$old,$lesson,$scope,'book-hold',null);
    return $write($used,$fp);
});
$stage = cl_activity($s,$id)['book'];
check($stage['status'] === 'staged' && $stage['hold'] === true,'Manual intent survives download completion');
$ready = cl_book_action($s,$old,$lesson,['book'=>$stage['id'],'pages'=>2] + $scope,'book-accept',['test'=>true]);
check($ready['selected'] === false && $ready['boardRev'] === 1,'Registering the book does not change a manually held board revision');
check(cl_activity($s,$id)['doc'] === null,'The blank board stays blank');
refusal(422,fn()=>cl_resource_action($s,$old,$lesson,$actor,['doc'=>$stage['id']],'resource-save'));

$local = str_repeat('d',32); $dir = cl_lesson_dir($id,false);
file_put_contents($dir . '/' . $local,$bytes);
$state = cl_activity($s,$id);
$state['docs'][$local] = ['id'=>$local,'name'=>'نمونه سؤال','mime'=>'application/pdf','bytes'=>strlen($bytes),'pages'=>2];
$s->put('activity',$id,$state);
cl_resource_action($s,$old,$lesson,$actor,['doc'=>$local],'resource-save');
check(cl_resource_list($s,$other,$actor)['resources'] === [] && cl_resource_list($s,$next,$actor)['resources'] === [],'Resources are isolated by class and academic year');
refusal(403,fn()=>cl_resource_action($s,$old,$lesson,$teacher,['doc'=>$local],'resource-remove'));
cl_close_lesson($s,$cfg,$lesson,time(),static fn()=>[]);
check(!is_dir($dir) && is_file(cl_resource_dir($old,false) . '/' . $local),'Only explicitly saved resources survive close');

[$lesson,$scope] = $make('2',$old);
$use = cl_resource_action($s,$old,$lesson,$actor,['doc'=>$local,'board'=>1] + $scope,'resource-use');
check($use['docId'] !== $local && $use['boardRev'] === 2,'Reuse a saved file in the next bell without another upload');
cl_resource_action($s,$old,$lesson,$actor,['doc'=>$local],'resource-remove');
check(is_file(cl_lesson_dir($lesson['id'],false) . '/' . $use['docId']),'Removing a saved resource leaves the existing bell copy usable');
cl_book_import($s,$cfg,$old,$actor,$scope,static function ($used,$fp) use ($write): int {
    $write($used,$fp);
    throw new ClassroomError(502,'Synthetic remote outage');
});
$failed = cl_activity($s,$lesson['id'])['book'];
check($failed['status'] === 'failed' && !isset($failed['id']) && cl_activity($s,$lesson['id'])['doc'] === $use['docId'],'Failure keeps manual fallback on the board');
check(count(glob(cl_lesson_dir($lesson['id'],false) . '/*')) === 1,'Partial download was removed');
cl_book_action($s,$old,$lesson,$scope,'book-retry',null);
cl_book_import($s,$cfg,$old,$actor,$scope,static function ($used,$fp,$needed) use ($s,$lesson,$cfg,$write): int {
    $size = $write($used,$fp);
    // Closing while the downloader has its Unix handle open must not resurrect the board on return.
    cl_close_lesson($s,$cfg,$lesson,time(),static fn()=>[]);
    check(!$needed(),'The old handle became unreachable at close');
    return $size;
});
check(cl_active($s,22) === null && $s->get('activity',$lesson['id']) === null && cl_lesson_dir($lesson['id'],false) === null,'Late import cannot resurrect a closed bell');

[$lesson,$scope] = $make('3',$old);
cl_book_import($s,$cfg,$old,$actor,$scope,$write);
$stage = cl_activity($s,$lesson['id']);
$path = cl_lesson_dir($lesson['id'],false) . '/' . $stage['book']['id'];
check(is_file($path),'Staged PDF exists only in the private bell directory');
cl_book_tick($s,$lesson,$stage,$stage['book']['until']);
check(!is_file($path) && cl_activity($s,$lesson['id'])['book']['status'] === 'failed','A stage abandoned by its presenter expires');

[$lesson,$scope] = $make('5',$old);
cl_book_import($s,$cfg,$old,$actor,$scope,$write);
$stage = cl_activity($s,$lesson['id'])['book'];
$path = cl_lesson_dir($lesson['id'],false) . '/' . $stage['id'];
refusal(502,fn()=>cl_close_lesson($s,$cfg,$lesson,time(),static fn()=>throw new ClassroomError(502,'Synthetic media outage')));
check(!is_file($path) && cl_active($s,22)['phase'] === 'closing','Temporary book cleanup does not await SFU deletion');

[$lesson,$scope] = $make('4',$old);
cl_book_import($s,$cfg,$old,$actor,$scope,static function ($used,$fp) use ($db,$write): int {
    $db->exec("UPDATE settings SET key_value='1406/1407'");
    return $write($used,$fp);
});
check(cl_activity($s,$lesson['id'])['book']['status'] === 'failed' && glob(cl_lesson_dir($lesson['id'],false) . '/*') === [],'Year rollover during download does not stage an old book');

echo "PASS annual textbook mapping, approval, school-host probe fixture, manual precedence, close and expiry races, rollover and private resources\n";
