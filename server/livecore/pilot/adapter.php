<?php
declare(strict_types=1);
// Opt-in for one isolated classroom. Never trust a class, role, or SID without
// the normal portal checks in api.php. The socket is not an HTTP route in Caddy.
function pilotClass(int $class): bool
{
    return $class > 0 && (string)$class === trim((string)@file_get_contents('/etc/baci/live-pilot-class'));
}
function pilotControl(string $command, string $room, array $claims): ?array
{
    if (!in_array($command,['ticket','leave','retire','credit'],true)) return null;
    $ch=curl_init('http://localhost/'.$command);
    curl_setopt_array($ch,[CURLOPT_UNIX_SOCKET_PATH=>'/run/baci-live/control.sock',CURLOPT_PROXY=>'',
        CURLOPT_TIMEOUT_MS=>($command==='credit' ? 80 : 500),CURLOPT_RETURNTRANSFER=>true,CURLOPT_FOLLOWLOCATION=>false,
        CURLOPT_HTTPHEADER=>['Content-Type: application/json'],
        CURLOPT_POSTFIELDS=>json_encode($command==='credit' ? $claims : ['Lesson'=>'chat:'.$room,'Epoch'=>substr($room,-24)]+$claims,JSON_THROW_ON_ERROR)]);
    $raw=curl_exec($ch);
    if (!is_string($raw) || curl_getinfo($ch,CURLINFO_RESPONSE_CODE)!==200) return null;
    $body=json_decode($raw,true);
    return is_array($body) ? $body : null;
}
function pilotTicket(array $lesson,array $actor,string $sid): array
{
    $reply=pilotControl('ticket',$lesson['room'],['User'=>$actor['identity'],'SID'=>$sid,
        'Staff'=>cl_is_staff($actor),'Deadline'=>$lesson['deadline']]);
    if (!preg_match('/^[a-f0-9]{64}$/D',$reply['ticket'] ?? '')) throw new ClassroomError(503,'اتصال گفت‌وگو در دسترس نیست.');
    return ['ticket'=>$reply['ticket']];
}
function pilotMediaEvent(array $cfg,array $event): void
{
    $room=$event['room']['name'] ?? null;
    if (!is_string($room)||!pilotClass(cl_room_class($cfg,$room))) return;
    $kind=$event['event'] ?? '';
    if ($kind==='room_finished') pilotControl('retire',$room,[]);
    elseif (in_array($kind,['participant_left','participant_connection_aborted'],true)) {
        $who=$event['participant']['identity'] ?? null; $sid=$event['participant']['sid'] ?? null;
        if (cl_media_identity($who) && cl_sid($sid)) pilotControl('leave',$room,['User'=>$who,'SID'=>$sid]);
    }
}
// Transitional adapter: no new timer. The existing verified media sample is
// reduced under the class lock, then persisted with its cursor in one lesson.
function pilotCredit(array $lesson,array $seen,array $staff,int $at,bool $wasOut): ?array
{
    if (cl_is_friday_test($lesson) || !is_string($lesson['room'] ?? null)) return null;
    $frame=static fn(int $time,array $members,array $teachers)=>[
        'At'=>$time,'Staff'=>(object)$teachers,'Pupils'=>(object)array_intersect_key($members,$lesson['roster'])];
    $reply=pilotControl('credit',$lesson['room'],[
        'Epoch'=>cl_epoch($lesson),'Start'=>$lesson['transport_at'],'Deadline'=>$lesson['deadline'],
        'Before'=>$frame($lesson['sample'],$lesson['seen'],
            !$wasOut && $lesson['phase']==='live' ? $lesson['staff'] : []),
        'After'=>$frame($at,$seen,$staff)]);
    if (($reply['At'] ?? null)!==$at || !is_int($reply['Active'] ?? null)
        || $reply['Active']<0 || $reply['Active']>min(CL_SAMPLE_TTL,$at-$lesson['sample'])
        || !is_array($reply['Seconds'] ?? null) || !is_array($reply['FirstSeen'] ?? null)) return null;
    foreach ($reply['Seconds'] as $id=>$seconds) {
        if (!isset($lesson['roster'][$id],$seen[$id]) || $seconds!==$reply['Active']
            || ($lesson['seen'][$id] ?? null)!==$seen[$id]) return null;
    }
    foreach ($reply['FirstSeen'] as $id=>$first) if (!isset($lesson['roster'][$id],$seen[$id]) || $first!==$at) return null;
    return $reply;
}
