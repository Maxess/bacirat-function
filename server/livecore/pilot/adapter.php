<?php
declare(strict_types=1);
// Opt-in for one isolated classroom. Never trust a class, role, or SID without
// the normal portal checks in api.php. The socket is not an HTTP route in Caddy.
function pilotClass(int $class): bool
{
    return $class > 0 && (string)$class === trim((string)@file_get_contents('/etc/baci/live-pilot-class'));
}
function pilotControl(string $command, string $room, array $claims,bool $pion=false): ?array
{
    if (!in_array($command,['ticket','leave','retire','credit','report'],true)) return null;
    $ch=curl_init('http://localhost/'.$command);
    curl_setopt_array($ch,[CURLOPT_UNIX_SOCKET_PATH=>'/run/baci-live/control.sock',CURLOPT_PROXY=>'',
        CURLOPT_TIMEOUT_MS=>($command==='credit' ? 80 : 500),CURLOPT_RETURNTRANSFER=>true,CURLOPT_FOLLOWLOCATION=>false,
        CURLOPT_HTTPHEADER=>['Content-Type: application/json'],
        CURLOPT_POSTFIELDS=>json_encode($command==='credit' ? $claims : ['Lesson'=>($pion?'pion:':'chat:').$room,'Epoch'=>substr($room,-24)]+$claims,JSON_THROW_ON_ERROR)]);
    $raw=curl_exec($ch);
    if ($command==='retire' && curl_getinfo($ch,CURLINFO_RESPONSE_CODE)===204 && $raw!==false) return [];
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

// Separate, explicitly scheduled lab. Never infer staff, room or SID from POST.
function pionLab(int $class): ?array
{
    if (!pilotClass($class)) return null;
    $lab=json_decode((string)@file_get_contents('/etc/baci/pion-lab.json'),true);
    if (!is_array($lab) || ($lab['class'] ?? null)!==$class) return null;
    if (($lab['schedule'] ?? false)===true) return $lab;
    if (!is_string($lab['epoch'] ?? null) || !preg_match('/^[a-f0-9]{24}$/D',$lab['epoch'])
        || !is_string($lab['host'] ?? null) || !is_int($lab['start'] ?? null) || !is_int($lab['end'] ?? null)
        || $lab['end']<=$lab['start'] || $lab['end']-$lab['start']>10800) {
        throw new ClassroomError(503,'تنظیمات اتاق آزمایش معتبر نیست.');
    }
    return $lab;
}
function pionAdmission(ClassroomStore $s,array $class,array $actor,array $lab): array
{
    $now=time();
    if ($now<$lab['start'] || $now>=$lab['end'] || $actor['role']==='guest'
        || !cl_access_class($s->db,$class,$actor) || (cl_is_staff($actor) && $actor['identity']!==$lab['host'])) {
        throw new ClassroomError(403,'زمان یا مجوز ورود به کلاس آزمایشی معتبر نیست.');
    }
    if (cl_active($s,$class['id'])) throw new ClassroomError(403,'ابتدا کلاس عادی را ببندید.');
    $room='c'.$class['id'].'-'.$lab['epoch'];
    $reply=pilotControl('ticket',$room,['User'=>$actor['identity'],'SID'=>'PA_'.bin2hex(random_bytes(12)),
        'Staff'=>cl_is_staff($actor),'Deadline'=>$lab['end']],true);
    if (!preg_match('/^[a-f0-9]{64}$/D',$reply['ticket'] ?? '')) throw new ClassroomError(503,'ارتباط با هسته برقرار نشد.');
    return ['ticket'=>$reply['ticket']];
}

// Called inside the portal class lock; no timer or additional school request.
function pionScheduled(ClassroomStore $s,array $cfg,array $class,array $actor,array $body,int $now,callable $control): array
{
    $id=(string)$class['id'];
    $staff=cl_is_staff($actor);
    $action=$body['action'] ?? '';
    if (!in_array($action,['pion-open','pion-ticket','pion-close'],true) || $actor['role']==='guest'
        || !cl_access_class($s->db,$class,$actor) || cl_active($s,$class['id'])) {
        throw new ClassroomError(403,'امکان ورود به این اتاق وجود ندارد.');
    }
    $current=$s->get('pion_active',$id);
    if ($current && $current['end']<=$now) {pionQueue($s,$current);$current=null;}
    if ($current && $current['year']!==$class['year']) throw new ClassroomError(403,'سال تحصیلی تغییر کرده است.');
    $requested=$body['epoch'] ?? null;
    if ($requested!==null && (!$current || $requested!==$current['epoch'])) {
        throw new ClassroomError(410,'این زنگ دیگر فعال نیست.');
    }
    if ($action==='pion-close') {
        if (!$current || !$staff || $requested===null || $current['host']!==$actor['identity']) {
            throw new ClassroomError(403,'فقط برگزارکننده می‌تواند همین زنگ را ببندد.');
        }
        if ($control('retire','bell-'.$id.'-'.$current['epoch'],[],true)===null) {
            throw new ClassroomError(503,'پایان زنگ تأیید نشد؛ دوباره تلاش کنید.');
        }
        $current['ended']=$now;
        pionQueue($s,$current);
        return ['closed'=>true,'reportReady'=>pionImport($s,$current,$control)];
    }
    $new=false;
    if ($action==='pion-open') {
        if (!$staff) throw new ClassroomError(403,'شروع فقط برای دبیر یا مسئول مجاز است.');
        $slotId=cl_id($body['slot'] ?? null);
        if ($current && $current['slot']!==$slotId) throw new ClassroomError(409,'زنگ دیگری باز است.');
        if (!$current) {
            $slot=$slotId ? cl_session_slot($s->db,$class,$slotId,$now,!empty($cfg['weekly_bells'])) : null;
            if (!$slot || !cl_assigned($actor,$slot['teacher'])) throw new ClassroomError(403,'زنگ انتخابی برای شما مجاز نیست.');
            $date=cl_day($now)->format('Y-m-d');
            $key=cl_scheduled_id($class,$slot,$date);
            if ($s->get('lesson',$key) || $s->get('pion_bell',$key)) throw new ClassroomError(410,'این زنگ قبلاً برگزار شده است.');
            $hours=$cfg['bell_hours'] ?? [];
            $end=min(cl_tehran_midnight($now),$now+min(CL_MAX_LESSON_SECONDS,10800));
            if ($hours) {
                $w=cl_bell_open_check($hours,$slot['period'],$now,cl_grace_minutes($cfg));
                if (!$w || $now<$w['start'] || $now>=$w['open_end']) throw new ClassroomError(403,'اکنون زمان شروع این زنگ نیست.');
                $end=min($end,$now<$w['end'] ? $w['end'] : $w['open_end']);
            }
            $current=['epoch'=>bin2hex(random_bytes(12)),'year'=>$class['year'],'host'=>$actor['identity'],
                'slot'=>$slotId,'teacher'=>$slot['teacher'],'subject'=>$slot['subject'],'period'=>$slot['period'],
                'class_name'=>$class['name'],'date'=>$date,'teacher_name'=>$slot['teacher_name'],
                'attendance_min_minutes'=>cl_attendance_minimum($cfg),'roster'=>cl_roster($s->db,$class),
                'class'=>$class['id'],'start'=>$now,'end'=>$end,'key'=>$key];
            $new=true;
        }
    }
    if (!$current) return ['waiting'=>true];
    if ($staff && ($current['host']!==$actor['identity'] || !cl_assigned($actor,$current['teacher']))) {
        throw new ClassroomError(403,'ورود به این زنگ برای شما مجاز نیست.');
    }
    $reply=$control('ticket','bell-'.$id.'-'.$current['epoch'],['User'=>$actor['identity'],'SID'=>'PA_'.bin2hex(random_bytes(12)),
        'Staff'=>$staff,'Deadline'=>$current['end']],true);
    if (!preg_match('/^[a-f0-9]{64}$/D',$reply['ticket'] ?? '')) throw new ClassroomError(503,'مجوز هسته دریافت نشد.');
    if ($new) {
        $s->db->beginTransaction();
        try {
            $s->put('pion_bell',$current['key'],$current);
            $s->put('pion_active',$id,$current);
            $s->db->commit();
        } catch (Throwable $e) {
            if ($s->db->inTransaction()) $s->db->rollBack();
            throw $e;
        }
    }
    return ['ticket'=>$reply['ticket'],'epoch'=>$current['epoch'],'subject'=>$current['subject'],'period'=>$current['period']];
}

// Durable handoff. A failed import cannot reserve the classroom or overwrite
// an existing report. Do not enqueue notifications for lab attendance.
function pionQueue(ClassroomStore $s,array $bell): void
{
    $s->tx(static function()use($s,$bell){
        $s->put('pion_bell',$bell['key'],$bell);
        $s->put('pion_pending',$bell['key'],$bell);
        $s->delete('pion_active',(string)$bell['class']);
    });
}
function pionImport(ClassroomStore $s,array $bell,callable $control): bool
{
    $id=$bell['key'];
    $room='bell-'.$bell['class'].'-'.$bell['epoch'];
    $report=$control('report',$room,['Deadline'=>$bell['end']],true);
    if (($report['Room']['Lesson']??null)!=='pion:'.$room || ($report['Room']['Epoch']??null)!==$bell['epoch']) return false;
    foreach (['Started','Ended','Active'] as $field) if (!is_int($report[$field]??null)) return false;
    $start=$report['Started'];$end=$report['Ended'];$active=$report['Active'];
    if ($end<$bell['start'] || $end>$bell['end'] || $active<0 || ($start===0 && $active!==0)
        || ($start!==0 && ($start<$bell['start'] || $start>$end || $active>$end-$start))) return false;
    if (!is_array($report['Seconds']??null) || !is_array($report['First']??null)) return false;
    $seconds=[];$first=[];
    foreach ($report['First'] as $who=>$at) {
        if (!isset($bell['roster'][$who])) continue;
        if (!$start || !is_int($at) || $at<$start || $at>$end) return false;
        $first[$who]=$at;
    }
    foreach ($report['Seconds'] as $who=>$n) {
        if (!isset($bell['roster'][$who])) continue;
        if (!isset($first[$who]) || !is_int($n) || $n<0 || $n>$active) return false;
        $seconds[$who]=$n;
    }
    return $s->tx(static function()use($s,$bell,$id,$start,$end,$active,$first,$seconds,$report){
        if (($s->get('pion_pending',$id)['epoch']??null)!==$bell['epoch']) return false;
        if ($s->get('lesson',$id)) return false;
        if ($start) {
            $row=['id'=>$id,'class_id'=>$bell['class'],'created'=>$bell['start'],'phase'=>'finished',
                'started'=>$start,'ended'=>$end,'active_seconds'=>$active,'first_seen'=>$first,'seconds'=>$seconds,
                'pion_recovered'=>($report['Recovered']??false)===true,'pion_epoch'=>$bell['epoch']]+array_intersect_key($bell,array_flip(['slot','teacher','teacher_name','date',
                    'class_name','year','subject','period','roster','attendance_min_minutes']));
            $entry=array_intersect_key($row,array_flip(['id','class_id','class_name','year','date','period','subject',
                'teacher_name','active_seconds','started','ended']));
            $key=sprintf('%012d:%s',$row['created'],$id);
            $s->put('lesson',$id,$row);
            $s->put('reports',$key,$entry);
            $s->put('reports:teacher-'.$row['teacher'],$key,$entry);
        }
        $s->delete('pion_pending',$id);
        return true;
    });
}
function pionSweep(ClassroomStore $s,array $cfg): void
{
    foreach ($s->rows('pion_active',64) as $bell) {
        if ($bell['end']>time()) continue;
        cl_class_lock($s,$cfg,$bell['class'],static function()use($s,$bell){
            $current=$s->get('pion_active',(string)$bell['class']);
            if (($current['epoch']??null)===$bell['epoch']) pionQueue($s,$current);
        });
    }
    // Rotate past unavailable/corrupt journals. A failed oldest batch must not
    // permanently block delivery of subsequent bells. No writes when idle.
    $cursor=$s->get('pion_meta','cursor')['after']??'';
    $pending=$s->rows('pion_pending',16,$cursor);
    if (!$pending && $cursor!=='') $pending=$s->rows('pion_pending',16);
    if (!$pending) return;
    $next=$cursor;
    $until=microtime(true)+2;
    foreach ($pending as $bell) {
        $next=$bell['key'];
        try {
            cl_class_lock($s,$cfg,$bell['class'],static fn()=>pionImport($s,$bell,'pilotControl'));
        } catch (Throwable $error) { error_log('Pion: attendance import deferred'); }
        if (microtime(true)>=$until) break;
    }
    if ($next!==$cursor) $s->put('pion_meta','cursor',['after'=>$next]);
}
