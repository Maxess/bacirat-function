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
    if (!in_array($command,['ticket','leave','retire'],true)) return null;
    $ch=curl_init('http://localhost/'.$command);
    curl_setopt_array($ch,[CURLOPT_UNIX_SOCKET_PATH=>'/run/baci-live/control.sock',CURLOPT_PROXY=>'',
        CURLOPT_TIMEOUT_MS=>500,CURLOPT_RETURNTRANSFER=>true,CURLOPT_FOLLOWLOCATION=>false,
        CURLOPT_HTTPHEADER=>['Content-Type: application/json'],
        CURLOPT_POSTFIELDS=>json_encode(['Lesson'=>'chat:'.$room,'Epoch'=>substr($room,-24)]+$claims,JSON_THROW_ON_ERROR)]);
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
