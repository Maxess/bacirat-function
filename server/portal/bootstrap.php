<?php
declare(strict_types=1);
require __DIR__.'/data.php';
// Classroom requests cannot use the school client. CLI sync/delivery and explicit
// dashboard refresh are the only callers; even the dashboard loads it lazily.
if (PHP_SAPI==='cli' && ($argv[1] ?? '')!=='tick') require_once __DIR__.'/transport.php';
$room = dirname(__DIR__,2).'/school-addon/upload/online-classroom';
require_once $room.'/activity.php';
$portal = require '/etc/baci/portal.php';
$db = new PDO($portal['dsn'],$portal['user'],$portal['password'],[PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION,PDO::ATTR_EMULATE_PREPARES=>false]);
if (!str_starts_with($portal['dsn'],'mysql:unix_socket=') || !preg_match('/;dbname=baci_classroom(?:;|$)/D',$portal['dsn']) || (PHP_SAPI==='cli' && $db->query('SELECT DATABASE()')->fetchColumn()!=='baci_classroom')) {
    throw new RuntimeException('Use the dedicated local baci_classroom database');
}
if (PHP_SAPI==='cli' && ($argv[1] ?? '')==='install') { installPortal($db); exit; }
$s = new ClassroomStore($db,LOCAL_STORE);
$snapshot = $s->get('portal','snapshot');
require_once __DIR__.'/groups.php';
$config = array_replace(['screen_share'=>true,'screen_audio'=>true,'repeat_bells'=>true,'camera_share'=>true,'room_video_quality'=>true],$portal['config'],$s->get('portal','settings') ?? [],['bell_hours'=>$snapshot['bells'] ?? []]);
if (!empty($config['weekly_bells'])) $config['manual_bells']=true;
if (!empty($config['manual_bells'])) $config['bell_hours']=[];
$GLOBALS['MTAG_PLUGIN_CONTEXT'] = ['portal'=>true,'pdo'=>$db,'store'=>LOCAL_STORE,'base'=>'/?app=room','site_base'=>'/?back=',
    'recording_bot'=>static fn(string $provider)=>portalBotRead($s,$provider,$portal['config']['api_secret']),
    'config'=>$config,'plugin_dir'=>$portal['private'],'site_root'=>$portal['private']];
function syncPortal(array $portal,ClassroomStore $s,?int $admin): void
{
    require_once __DIR__.'/transport.php';
    $data = exchangeSchool($portal,'snapshot',['groupSync'=>1]);
    if ($s->rows('active',1)) throw new RuntimeException('Active classes');
    importSchool($s,$data,$admin,isset($data['groupBox'])
        ? static fn()=>portalImportGroups($s,$data['groupBox'],$portal['key'],$portal['config']['api_secret']) : null);
}
