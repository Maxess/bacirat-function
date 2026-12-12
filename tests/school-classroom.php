<?php
declare(strict_types=1);
require __DIR__ . '/../school-addon/upload/online-classroom/activity.php';

function check(bool $condition, string $what): void {
    if (!$condition) throw new RuntimeException($what);
}
function blocked(callable $call, int $status): void {
    try { $call(); } catch (ClassroomError $error) {
        check($error->status === $status, 'incorrect deny status');
        return;
    }
    throw new RuntimeException('expected denial');
}
$room = 'test-example-v3-c10-cccccccccccccccccccccccc';
$cfg = ['api_key'=>str_repeat('x',24),'api_secret'=>str_repeat('y',64),'camera_share'=>true];
$student = ['identity'=>'student-1','name'=>'دانش‌آموز'];
[$header,$payload,$sig]=explode('.',cl_join_ticket($cfg,$room,$student));
$claims=json_decode(base64_decode(strtr($payload,'-_','+/'),true),true,512,JSON_THROW_ON_ERROR);
check($claims['sub']==='student-1' && $claims['exp']-time()<=35 && $claims['video']['room']===$room, 'entry scope and expiry');
check($claims['video']['canPublish']===false && $claims['video']['canPublishData']===false && !isset($claims['video']['roomAdmin']), 'listener-only token');
check($sig===cl_b64url(hash_hmac('sha256', "$header.$payload", $cfg['api_secret'], true)), 'HS256 signature');
$listener = ['canSubscribe'=>true,'canPublish'=>false,'canPublishData'=>false,'canPublishSources'=>[]];
$limit = static fn(array $sources) => array_replace($listener, ['canPublish'=>!!$sources,'canPublishSources'=>$sources]);
$mic = $limit(['MICROPHONE']);
$cam = $limit(['CAMERA']);
$both = $limit(['CAMERA','MICROPHONE']);
$student['role'] = 'student';
$teacher = ['identity'=>'teacher-1','role'=>'teacher'];
$admin = ['identity'=>'admin-1','role'=>'admin'];
$now = time();
$db = new PDO('sqlite::memory:');
$table = 'mtg_plug_store_' . str_repeat('a',32);
$db->exec("CREATE TABLE `$table` (bucket TEXT,item TEXT,payload TEXT,PRIMARY KEY(bucket,item))");
$s = new ClassroomStore($db,$table);
$seen = ['teacher-1'=>'PA_Staff','student-1'=>'PA_Pupil','student-6'=>'PA_Peer','admin-1'=>'PA_Admin'];
$lesson = ['id'=>str_repeat('b',32),'room'=>$room,'camera_codec'=>'vp8','seen'=>$seen,
    'pulses'=>array_map(fn($sid)=>['sid'=>$sid,'at'=>$now],$seen)];
$s->put('lesson',$lesson['id'],$lesson);
$sfuSids = $seen + ['student-999'=>'PA_Wait'];
$permissions = array_fill_keys(array_keys($sfuSids),$listener);
$tracks = $updates = $broken = [];
$codec = fn($value) => cl_camera_codec(['enabled_codecs'=>$value]);
check(!$codec([['mime'=>'audio/opus']]) && $codec([['mime'=>'video/VP8']]) === 'vp8' && $codec([['mime'=>'video/h264']]) === 'h264','actual room capability');

// The room ceiling must admit a 200-participant assembly plus staff while the pilot default stays small.
$_SERVER['HTTPS'] = 'on';
$_SERVER['HTTP_HOST'] = 'school.example.test';
$capacity = static fn(): int => cl_config()['max_participants'];
$capCfg = ['enabled'=>true, 'site_origin'=>'https://school.example.test', 'signal_url'=>'wss://media.example.test',
    'room_prefix'=>'test-' . str_repeat('a',20), 'api_key'=>str_repeat('x',24), 'api_secret'=>str_repeat('y',64)];
foreach ([4=>4, 24=>24, 200=>200, 220=>220, 221=>220, 5000=>220, 0=>4, -5=>4] as $wanted=>$bounded) {
    $GLOBALS['MTAG_PLUGIN_CONTEXT'] = ['store'=>'mtg_plug_store_' . str_repeat('a',32),
        'config'=>$capCfg + ['max_participants'=>$wanted]];
    check($capacity() === $bounded, "room ceiling bounded: $wanted -> $bounded");
}
unset($GLOBALS['MTAG_PLUGIN_CONTEXT']);

$peer = static function ($id) use (&$permissions,&$sfuSids,&$tracks,&$broken): array {
    $wire = [];
    foreach ($permissions[$id] as $key=>$value) {
        $name = $id === 'student-6' ? $key : strtolower(preg_replace('/[A-Z]/','_$0',$key));
        $wire[$name] = $value;
    }
    $reply = ['identity'=>$id,'sid'=>$sfuSids[$id],'state'=>'ACTIVE','permission'=>$wire,
        'tracks'=>array_map(static fn($source)=>['source'=>$source], $tracks[$id] ?? [])];
    if (($broken[$id] ?? '') === 'missing-publish') unset($reply['permission']['can_publish'],$reply['permission']['canPublish']);
    if (($broken[$id] ?? '') === 'missing-tracks') unset($reply['tracks']);
    return $reply;
};
$rpc = static function (string $method, string $target, array $data) use (&$permissions,&$sfuSids,&$tracks,&$updates,&$broken,$peer,$room): array {
    check($target === $room && $data['room'] === $room,'permission RPC scoped to this room');
    if ($method === 'ListParticipants') return ['participants'=>array_map($peer,array_keys($sfuSids))];
    check($method === 'UpdateParticipant', 'only the named RoomService read/write');
    $id = $data['identity'];
    if (!isset($sfuSids[$id])) throw new ClassroomError(409, 'gone');
    if (isset($data['permission'])) {
        $fail = $broken[$id] ?? '';
        $updates[] = [$id,$data['permission']];
        if ($fail === 'reconnect') $sfuSids[$id] = 'PA_New';
        if ($fail !== 'ignored') $permissions[$id] = $data['permission'];
        if ($fail !== 'track') $tracks[$id] = array_values(array_intersect($tracks[$id] ?? [], $permissions[$id]['canPublishSources']));
    }
    return $peer($id);
};
$get = fn()=> $s->get('lesson',$lesson['id']);
$set = static fn($actor,$feature,$enabled,$identity=null)=>cl_set_access($s,$cfg,$get(),$actor,compact('feature','enabled','identity'),$now,$rpc);
blocked(fn()=>$set($student,'board',true,'student-1'),403);
blocked(fn()=>$set($teacher,'screen',true),400);
blocked(fn()=>$set($teacher,'mic','true'),400);
blocked(fn()=>$set($teacher,'board',true,'admin-1'),400);
blocked(fn()=>$set($teacher,'mic',true,'student-999'),409);
blocked(fn()=>$set($teacher,'mic',true,['student-1']),400);
blocked(fn()=>cl_set_access($s,$cfg,array_replace($lesson,['camera_codec'=>null]),$teacher,['feature'=>'camera','enabled'=>true],$now,$rpc),409);
$disabled = array_replace($cfg, ['camera_share'=>false, 'screen_share'=>true]);
blocked(fn()=>cl_set_access($s,$disabled,$lesson,$teacher,['feature'=>'camera','enabled'=>true],$now,$rpc),409);
check(cl_webcam_codec($disabled,$lesson)===null && cl_screen_enabled($disabled,$lesson), 'screen works independently when webcam is turned off');
check($get() === $lesson && !$updates,'invalid writes do not modify policy or permissions');

$set($admin,'mic',true,'student-1');
check($updates === [['student-1',$mic]],'individual grant changes only the specified peer');
$tracks['student-1'] = ['MICROPHONE']; // Publishing is not part of any permission grant.
$set($teacher,'camera',true);
check($permissions['student-1'] === $both && $permissions['student-6'] === $cam && $permissions['teacher-1'] === $cam
    && $permissions['admin-1'] === $cam && $permissions['student-999'] === $listener,'group cameras for admitted people, never screen share or data');
check($tracks['student-1'] === ['MICROPHONE'] && !$tracks['student-6'],'grant does not publish, and video does not replace audio');
$tracks['student-1'][] = 'CAMERA';
check(cl_sync_media($disabled,$get(),cl_live_media_peers($rpc('ListParticipants',$room,['room'=>$room])),$rpc)
    && $permissions['student-1'] === $mic && $tracks['student-1'] === ['MICROPHONE'], 'a global webcam denial removes stale sources without touching mic');
$set($teacher,'camera',true);
$tracks['student-1'][] = 'CAMERA';
$set($teacher,'mic',false,'student-1');
check($permissions['student-1'] === $cam && $tracks['student-1'] === ['CAMERA'],'revoking mic preserves independent camera');
$set($teacher,'mic',true);
$set($teacher,'camera',false,'student-6');
check($permissions['student-6'] === $mic && $permissions['student-1'] === $both,'individual exception can override a group default');
$set($teacher,'camera',false);
check($get()['access']['camera'] === ['all'=>false,'members'=>[]] && $permissions['student-1'] === $mic && !$tracks['student-1'],'group revoke clears exceptions and stops video only');

// A newly sampled SID starts with a listener ticket and is granted only after PHP sees admission.
$pending = $get();
$pending['seen']['student-999'] = $sfuSids['student-999'];
$refresh = fn($l) => cl_sync_media($cfg,$l,cl_live_media_peers($rpc('ListParticipants',$room,['room'=>$room])),$rpc);
check($permissions['student-999'] === $listener && $refresh($pending) && $permissions['student-999'] === $mic,'late admission gets the lesson default');
$broken['student-6'] = 'reconnect';
blocked(fn()=>$set($teacher,'camera',true,'student-6'),502);
check($permissions['student-6'] === $listener && $sfuSids['student-6'] === 'PA_New','racing SID is returned to listener');
unset($broken['student-6']);
$set($teacher,'camera',false,'student-6');

foreach (['ignored', 'missing-publish', 'track', 'missing-tracks'] as $failure) {
    $broken['student-1'] = $failure;
    $permissions['student-1'] = $permissions['teacher-1'] = $mic;
    $tracks['student-1'] = $tracks['teacher-1'] = ['MICROPHONE'];
    blocked(fn()=>$set($teacher,'mic',false),502);
    check(!$permissions['teacher-1']['canPublish'] && !$tracks['teacher-1'],'one failed update does not stop the remaining revocations');
    check(!cl_access_enabled($get(),'mic') && $get()['media_pending'],'intent to revoke saved for retry');
}
$broken = [];
$tracks['student-1'] = [];
check($refresh($get()), 'reconciliation succeeds after a transient mismatch');
$permissions['teacher-1'] = array_replace($both, ['canPublishSources'=>[], 'canPublishData'=>true]);
$tracks['teacher-1'] = [1,2,3,4];
check($refresh($get()) && $permissions['teacher-1'] === $listener && !$tracks['teacher-1'],'wildcard SDK state never passes permission checks');
// A real same-SID pulse opts only the active presenter into lossy board data.
// A class-wide media revocation remains in effect for pupils; admitted staff keep their own
// microphone/camera exactly as fca9d30 and classroom-lessons.php require, so the expectations
// below are staff media without data, pupil listener-only.
$dataLesson = array_replace($get(), ['phase'=>'live','staff'=>['teacher-1'=>'PA_Staff','admin-1'=>'PA_Admin'],'teacher'=>1]);
foreach (['teacher-1','admin-1','student-1'] as $who) $dataLesson['pulses'][$who]['board_wire'] = true;
check($refresh($dataLesson) && $permissions['teacher-1'] === array_replace($both,['canPublishData'=>true])
    && $permissions['admin-1'] === array_replace($both,['canPublishData'=>false]) && $permissions['student-1']['canPublishData'] === false
    && !$permissions['student-1']['canPublish'],
    'only the confirmed presenter may publish data; restricted pupils stay listeners while admitted staff keep media');
$handoff = $dataLesson;
unset($handoff['staff']['teacher-1']);
check($refresh($handoff) && !$permissions['teacher-1']['canPublishData'] && $permissions['admin-1']['canPublishData'],
    'data follows the confirmed presenter on handoff');
$broken['teacher-1'] = 'reconnect';
check(!$refresh($dataLesson) && !$permissions['teacher-1']['canPublishData'] && $sfuSids['teacher-1']==='PA_New',
    'replacement racing a data-only UpdateParticipant is also returned to listeners');
unset($broken['teacher-1']); $sfuSids['teacher-1'] = 'PA_Staff';
check($refresh($get()) && !$permissions['admin-1']['canPublishData'], 'no data remains when no confirmed capability exists');
blocked(fn()=>cl_live_media_peers(['participants'=>null]),502);
blocked(fn()=>cl_media_permission(['identity'=>'student-6','permission'=>['canPublish'=>false,'can_publish'=>true]],'student-6'),502);
check(cl_service_grant('UpdateParticipant', $room) === ['roomAdmin'=>true,'room'=>$room], 'admin RPC cannot escape current room');

$pilot = $cfg + ['screen_share'=>true];
$s->put('lesson',$lesson['id'],$get() + ['staff'=>['teacher-1'=>'PA_Staff','admin-1'=>'PA_Admin']]);
$screen = static fn($actor,$sid,$enabled,$opts=null)=>cl_set_screen($s,$opts??$pilot,$get(),$actor,compact('sid','enabled'),$now,$rpc);
blocked(fn()=>$screen($teacher,'PA_Staff',true,$cfg),409);
blocked(fn()=>cl_set_screen($s,$pilot,array_replace($get(),['camera_codec'=>'h264']),$teacher,['sid'=>'PA_Staff','enabled'=>true],$now,$rpc),409);
blocked(fn()=>$screen($student,'PA_Pupil',true),403);
blocked(fn()=>$screen($teacher,'PA_Wrong',true),409);
$set($teacher,'mic',true,'teacher-1');
$set($teacher,'camera',true,'teacher-1');
$tracks['teacher-1'] = ['MICROPHONE','CAMERA'];
$owned = $screen($teacher,'PA_Staff',true);
check($owned['screen'] === ['identity'=>'teacher-1','sid'=>'PA_Staff'] && $permissions['teacher-1'] === $limit(['CAMERA','MICROPHONE','SCREEN_SHARE']),
    'pilot grants exactly one extra video source to a confirmed moderator');
check($tracks['teacher-1'] === ['MICROPHONE','CAMERA'] && $permissions['admin-1'] === $both,
    'no automatic screen share; the admitted admin keeps only its own microphone/camera grants');
blocked(fn()=>$screen($admin,'PA_Admin',true),409);
$tracks['teacher-1'][] = 'SCREEN_SHARE';
$current = $get();
cl_refresh_screen($current,$pilot,['teacher-1'=>$peer('teacher-1')],$now+CL_SCREEN_LEASE+1);
check($current['screen']['until'] > $now+CL_SCREEN_LEASE+1,'active presentation holds the lease');
$replaced = $current; $replaced['staff']['teacher-1'] = 'PA_Replaced';
cl_refresh_screen($replaced,$pilot,['teacher-1'=>$peer('teacher-1')],$now+1);
check(cl_screen_state($pilot,$replaced) === null, 'a stale staff SID never keeps a presentation lease');
$broken['teacher-1'] = 'ignored';
blocked(fn()=>$screen($teacher,'PA_Staff',false),502);
check(cl_screen_state($pilot,$get()) === null && $get()['media_pending'], 'intent to revoke persists on SFU error');
blocked(fn()=>$screen($admin,'PA_Admin',true),502);
check($permissions['admin-1'] === $both, 'never grant a second stream until the old source is confirmed removed; own staff media stays');
unset($broken['teacher-1']);
$screen($admin,'PA_Admin',true);
check($permissions['teacher-1'] === $both && $tracks['teacher-1'] === ['MICROPHONE','CAMERA'] && $permissions['admin-1'] === $limit(['CAMERA','MICROPHONE','SCREEN_SHARE']),
    'sharing moves without stopping previous independent media');
$current=$get();
cl_refresh_screen($current,$pilot,['admin-1'=>$peer('admin-1')],$now+CL_SCREEN_LEASE+1);
check(cl_screen_state($pilot,$current) === null && $refresh($current) && $permissions['admin-1'] === $both,'unused presentation expires and only its own source is removed');

$s->put('lesson',$lesson['id'],$current);
$screenBody = ['sid'=>'PA_Staff','identity'=>'student-1','targetSid'=>'PA_Pupil','enabled'=>true];
$pupilPilot = $pilot + ['student_screen_share'=>true];
$invite = static fn($body,$opts=null)=>cl_set_screen($s,$opts??$pupilPilot,$get(),$teacher,$body,$now,$rpc);
blocked(fn()=>$invite($screenBody,$pilot),403);
blocked(fn()=>$invite(array_replace($screenBody,['targetSid'=>'PA_Stale'])),409);
blocked(fn()=>$screen($student,'PA_Pupil',true,$pupilPilot),403);
$invite($screenBody);
check(cl_screen_state($pupilPilot,$get()) === ['identity'=>'student-1','sid'=>'PA_Pupil']
    && $permissions['student-1'] === $limit(['SCREEN_SHARE']) && !$tracks['student-1'], 'targeted pupil invitation, no mic, camera, sound or auto capture');
blocked(fn()=>$screen($teacher,'PA_Staff',true,$pupilPilot),409);
blocked(fn()=>cl_set_screen($s,$pupilPilot,$get(),$student,['sid'=>'PA_Pupil','identity'=>'student-6','targetSid'=>'PA_Peer','enabled'=>false],$now,$rpc),403);
$tracks['student-1'] = ['SCREEN_SHARE'];
$screen($student,'PA_Pupil',false,$pupilPilot);
check(cl_screen_state($pupilPilot,$get()) === null && $permissions['student-1'] === $listener && !$tracks['student-1'], 'pupil can release only their own lease');
$invite($screenBody);
$tracks['student-1'] = ['SCREEN_SHARE'];
$invite(array_replace($screenBody,['enabled'=>false]));
check(cl_screen_state($pupilPilot,$get()) === null && !$tracks['student-1'], 'staff can revoke a pupil screen immediately');
$invite($screenBody);
$rejoined = $get(); $rejoined['seen']['student-1'] = $sfuSids['student-1'] = 'PA_Rejoined';
cl_refresh_screen($rejoined,$pupilPilot,['student-1'=>$peer('student-1')],$now+2);
check(cl_screen_state($pupilPilot,$rejoined) === null && $refresh($rejoined) && $permissions['student-1'] === $listener, 'pupil invitations never transfer to a new SID');

echo "PASS listener JWT, media isolation, SFU reconcile, and explicit screen-share grants\n";
