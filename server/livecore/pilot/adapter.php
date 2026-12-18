<?php
declare(strict_types=1);
// Opt-in for one isolated classroom. Never trust a class, role, or SID without
// the normal portal checks in api.php. The socket is not an HTTP route in Caddy.
function pilotClass(int $class): bool
{
    $selected=trim((string)@file_get_contents('/etc/baci/live-pilot-class'));
    return $class>0 && ($selected==='all'||in_array((string)$class,explode(',',$selected),true));
}
function pilotControl(string $command, string $room, array $claims,bool $pion=false): ?array
{
    if (!in_array($command,['ticket','record-ticket','leave','retire','credit','report'],true)) return null;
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
    if (is_array($lab) && ($lab['schedule']??false)===true && isset($lab['classes'])) {
        if ($lab['classes']==='all') return ['class'=>$class]+$lab;
        if (!is_array($lab['classes']) || !in_array($class,$lab['classes'],true)) throw new ClassroomError(503,'کلاس در فهرست هسته نیست.');
        $lab['class']=$class;
    }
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
        'Limit'=>cl_config()['max_participants'],'Staff'=>cl_is_staff($actor),'Deadline'=>$lab['end']],true);
    if (!preg_match('/^[a-f0-9]{64}$/D',$reply['ticket'] ?? '')) throw new ClassroomError(503,'ارتباط با هسته برقرار نشد.');
    return ['ticket'=>$reply['ticket']];
}

// Called inside the portal class lock; no timer or additional school request.
function pionNoticeBatch(array $row,array $bell): ?array
{
    // Keep the local report complete. Only send selected pupils to the school.
    if ($row['active_seconds']<=0 || $row['pion_recovered'] || (empty($bell['notice_present']) && empty($bell['notice_absent']))) return null;
    $batch=array_intersect_key($row,array_flip(['id','phase','year','class_id','class_name','subject','date','period',
        'started','ended','active_seconds','repeat_of','attendance_min_minutes','first_seen','seconds','roster']));
    $minimum=60*cl_attendance_minimum($row);
    foreach ($row['roster'] as $who=>$name) {
        $duration=$row['seconds'][$who]??0;
        $present=($duration>0 || isset($row['first_seen'][$who])) && $duration>=$minimum;
        if (empty($bell[$present?'notice_present':'notice_absent'])) {
            unset($batch['roster'][$who],$batch['seconds'][$who],$batch['first_seen'][$who]);
        }
    }
    return $batch['roster'] ? $batch : null;
}

// Only widen the schedule on Friday; assignment and roster checks still apply.
function pionDayConfig(array $cfg,int $now,bool $student=false): ?array
{
    if (cl_day($now)->format('N')!=='5') return $cfg;
    if (empty($cfg['friday_classes']) || ($student && empty($cfg['friday_students']))) return null;
    return ['weekly_bells'=>true,'manual_bells'=>true,'bell_hours'=>[]]+$cfg;
}

function pionScheduled(ClassroomStore $s,array $cfg,array $class,array $actor,array $body,int $now,callable $control): array
{
    $id=(string)$class['id'];
    $staff=cl_is_staff($actor);
    $action=$body['action'] ?? '';
    if (!in_array($action,['pion-open','pion-ticket','pion-close','pion-invite','pion-books','pion-select'],true)
        || !cl_access_class($s->db,$class,$actor) || cl_active($s,$class['id'])) {
        throw new ClassroomError(403,'امکان ورود به این اتاق وجود ندارد.');
    }
    if ($action==='pion-open'||$action==='pion-ticket') {
        $cfg=pionDayConfig($cfg,$now,!$staff);
        if ($cfg===null) throw new ClassroomError(403,'دسترسی به کلاس در روز جمعه برای شما فعال نیست.');
    }
    $current=$s->get('pion_active',$id);
    if ($current && $current['end']<=$now) {pionQueue($s,$current);$current=null;}
    if ($current && $current['year']!==$class['year']) throw new ClassroomError(403,'سال تحصیلی تغییر کرده است.');
    if ($actor['role']==='guest' && (!$current || $action!=='pion-ticket' || ($actor['pion_epoch']??null)!==$current['epoch'])) throw new ClassroomError(403,'دسترسی مهمان پایان یافته است.');
    $requested=$body['epoch'] ?? null;
    if ($requested!==null && (!$current || $requested!==$current['epoch'])) {
        throw new ClassroomError(410,'این زنگ دیگر فعال نیست.');
    }
    if (in_array($action,['pion-books','pion-select'],true)) {
        if (!$staff||!$requested||!$current) throw new ClassroomError(403,'فقط کادر کلاس می‌تواند کتاب انتخاب کند.');
        $library=pionLibrary($s,$class,$current);
        if ($action==='pion-books') return $library;
        foreach ($library['items'] as $item) if($item['id']===($body['book']??null)){
            $current['allowed_books'][$item['id']]=$item['key'];
            $s->put('pion_active',$id,$current);
            return ['book'=>$item['id']];
        }
        throw new ClassroomError(404,'کتاب همگام‌شده در دسترس نیست.');
    }
    if ($action==='pion-invite') {
        if (!$staff || !$requested || $current['host']!==$actor['identity']) throw new ClassroomError(403,'فقط برگزارکننده مجاز است.');
        $token=bin2hex(random_bytes(24));$current['invite']=hash('sha256',$token);$current['invite_until']=$now+300;
        $s->put('pion_active',$id,$current);
        return ['invite'=>cl_href(['class'=>$class['id'],'pion_invite'=>$token])];
    }
    if ($action==='pion-close') {
        if (!$current || !$staff || $requested===null || $current['host']!==$actor['identity']) {
            throw new ClassroomError(403,'فقط برگزارکننده می‌تواند همین زنگ را ببندد.');
        }
        if ($control('retire','bell-'.$id.'-'.$current['epoch'],[],true)===null) {
            throw new ClassroomError(503,'پایان زنگ تأیید نشد؛ دوباره تلاش کنید.');
        }
        $current['ended']=$now;
        $current=pionQueue($s,$current);
        return ['closed'=>true,'reportReady'=>pionImport($s,$current,$control)];
    }
    $new=false;
    if ($action==='pion-open') {
        if (!$staff) throw new ClassroomError(403,'شروع فقط برای دبیر یا مسئول مجاز است.');
        $choice=$body['slot']??null;
        $virtual=($class['kind']??'')!=='';
        $repeat=is_string($choice)&&preg_match('/^repeat-([0-9a-f]{32})$/D',$choice,$match) ? $match[1] : null;
        $original=$repeat ? $s->get('lesson',$repeat) : null;
        $date=cl_day($now)->format('Y-m-d');
        if ($repeat && (!$original || $original['date']!==$date || $original['class_id']!==$class['id'] || $original['year']!==$class['year'])) {
            throw new ClassroomError(403,'مرجع بازبرگزاری معتبر نیست.');
        }
        $slotId=$virtual?0:cl_id($repeat?$original['slot']:$choice);
        if ($current && ($current['slot']!==$slotId || ($current['repeat_of']??null)!==$repeat)) throw new ClassroomError(409,'زنگ دیگری باز است.');
        if (!$current) {
            if ($virtual) {
                if ($choice!=='virtual') throw new ClassroomError(403,'نوع کلاس معتبر نیست.');
                $slot=['teacher'=>0,'teacher_name'=>$actor['name'],'period'=>'زنگ کلاس',
                    'subject'=>$class['kind']==='general'?'کلاس کلی':'کلاس پایه‌ای'];
            } else {
                $slot=$slotId ? cl_session_slot($s->db,$class,$slotId,$now,!empty($cfg['weekly_bells'])) : null;
                if (!$slot || !cl_assigned($actor,$slot['teacher'])) throw new ClassroomError(403,'زنگ انتخابی برای شما مجاز نیست.');
            }
            $key=cl_scheduled_id($class,$slot,$date);
            $hours=$cfg['bell_hours'] ?? [];
            $end=min(cl_tehran_midnight($now),$now+CL_MAX_LESSON_SECONDS);
            if ($repeat) {
                if ($key!==$repeat || !cl_repeatable($cfg,$original,$slot,$now)) throw new ClassroomError(403,'بازبرگزاری مجاز نیست.');
                $key=bin2hex(random_bytes(16));
                $w=cl_bell_window($hours,$slot['period'],$now);
                if ($w) $end=min($end,$now+$w['end']-$w['start']);
            } elseif ($virtual) {
                $key=bin2hex(random_bytes(16));
            } elseif ($s->get('lesson',$key) || $s->get('pion_bell',$key)) {
                throw new ClassroomError(410,'این زنگ قبلاً برگزار شده است.');
            } elseif ($hours) {
                $w=cl_bell_open_check($hours,$slot['period'],$now,cl_grace_minutes($cfg));
                if (!$w || $now<$w['start'] || $now>=$w['open_end']) throw new ClassroomError(403,'اکنون زمان شروع این زنگ نیست.');
                $end=min($end,$now<$w['end'] ? $w['end'] : $w['open_end']);
            }
            $current=['epoch'=>bin2hex(random_bytes(12)),'year'=>$class['year'],'host'=>$actor['identity'],
                'slot'=>$slotId,'teacher'=>$slot['teacher'],'subject'=>$slot['subject'],'period'=>$slot['period'],
                'class_name'=>$class['name'],'date'=>$date,'teacher_name'=>$slot['teacher_name'],
                'notice_present'=>!empty($cfg['notice_present']),'notice_absent'=>!empty($cfg['notice_absent']),
                'attendance_min_minutes'=>cl_attendance_minimum($cfg),'roster'=>cl_roster($s->db,$class),
                'class'=>$class['id'],'start'=>$now,'end'=>$end,'key'=>$key];
            if ($repeat) $current['repeat_of']=$repeat;
            $new=true;
        }
    }
    if (!$current) return ['waiting'=>true];
    // Class access was checked above. Joining never transfers bell ownership.
    $owner=$staff && $current['host']===$actor['identity'];
    $startRecording=($body['record']??false)===true;
    if ($startRecording) {
        if ($action!=='pion-ticket'||!$requested||!$owner||isset($current['movie'])) throw new ClassroomError(403,'شروع ضبط مجاز نیست.');
        $slotId=$current['slot'];
        if (empty(pionLab($class['id'])['movies']) || !cl_rec_enabled($cfg) || !$slotId || !($target=cl_rec_link($s,$class))
            || (cl_rec_bot($target['provider'])['revision']??null)!==$target['bot']
            || !cl_rec_inventory($s->db,$target['provider'],$target['chat'])) {
            throw new ClassroomError(403,'ضبط یا گروه مقصد تنظیم نشده است.');
        }
        $current['movie']=['target'=>$target,'delay'=>cl_rec_delay($cfg)];
    }
    $reply=$control($owner&&isset($current['movie'])?'record-ticket':'ticket','bell-'.$id.'-'.$current['epoch'],['User'=>$actor['identity'],'SID'=>'PA_'.bin2hex(random_bytes(12)),
        'Limit'=>max(4,min(220,(int)($cfg['max_participants']??40))),'Timeline'=>$owner&&isset($current['movie']),'Name'=>cl_room_actor_name($actor+['name'=>'']),'Staff'=>$staff,'Deadline'=>$current['end']],true);
    if (!preg_match('/^[a-f0-9]{64}$/D',$reply['ticket'] ?? '')) throw new ClassroomError(503,'مجوز هسته دریافت نشد.');
    if ($new || $startRecording) {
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
    return ['ticket'=>$reply['ticket'],'owner'=>$owner,'endsAt'=>$current['end'],'recording'=>isset($current['movie']),'epoch'=>$current['epoch'],'subject'=>$current['subject'],'period'=>$current['period']];
}

// Durable handoff. A failed import cannot reserve the classroom or overwrite
// an existing report. Do not enqueue notifications for lab attendance.
function pionQueue(ClassroomStore $s,array $bell): array
{
    // Freeze the administrator's latest delay at closure, not at admission or retry.
    if (isset($bell['movie'])) {
        $settings=$s->get('portal','settings') ?? [];
        $bell['movie']['delay']=cl_rec_delay($settings+['recording_delay_minutes'=>$bell['movie']['delay']]);
    }
    $s->tx(static function()use($s,$bell){
        $s->put('pion_bell',$bell['key'],$bell);
        $s->put('pion_pending',$bell['key'],$bell);
        $s->delete('pion_active',(string)$bell['class']);
    });
    return $bell;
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
                'pion_recovered'=>($report['Recovered']??false)===true,'pion_epoch'=>$bell['epoch']]+array_intersect_key($bell,array_flip(['repeat_of','slot','teacher','teacher_name','date',
                    'class_name','year','subject','period','roster','attendance_min_minutes']));
            $entry=array_intersect_key($row,array_flip(['id','repeat_of','class_id','class_name','year','date','period','subject',
                'teacher_name','active_seconds','started','ended']));
            $key=sprintf('%012d:%s',$row['created'],$id);
            $s->put('lesson',$id,$row);
            $batch=pionNoticeBatch($row,$bell);
            if ($batch!==null) $s->put('portal-outbox',$id,$batch);
            if (isset($bell['movie']) && empty($report['Recovered'])) {
                $after=$end+60*$bell['movie']['delay'];
                $s->put('pion_movies',$bell['epoch'],['epoch'=>$bell['epoch'],'class'=>$bell['class'],'year'=>$bell['year'],
                    'id'=>$id,'after'=>$after,'expires'=>$after+86400,'target'=>$bell['movie']['target']]);
            }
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

// A separate, single-use invitation, scoped to one generation. No guest
// permissions in the dashboard or any other room/API.
function pionGuestEntry(ClassroomStore $s,array $cfg,int $class,string $token): array
{
    if (!preg_match('/^[a-f0-9]{48}$/D',$token) || empty(pionLab($class)['schedule'])) throw new ClassroomError(403,'دعوت معتبر نیست.');
    return cl_class_lock($s,$cfg,$class,static function()use($s,$class,$token){
        $bell=$s->get('pion_active',(string)$class);
        if (!$bell || $bell['end']<=time() || ($bell['invite_until']??0)<=time() || !hash_equals($bell['invite']??'',hash('sha256',$token))) {
            throw new ClassroomError(403,'دعوت منقضی شده است.');
        }
        unset($bell['invite'],$bell['invite_until']);
        $bell['guest_seq']=($bell['guest_seq']??0)+1;
        if ($bell['guest_seq']>100) throw new ClassroomError(403,'سقف دعوت تکمیل است.');
        $s->put('pion_active',(string)$class,$bell);
        return ['identity'=>'guest-'.$bell['guest_seq'],'class'=>$class,'epoch'=>$bell['epoch'],'until'=>$bell['end']];
    });
}

// The public page id is opaque. Only editions approved by a teacher for
// this particular bell may be fetched by class members.
function pionLibrary(ClassroomStore $s,array $class,array $bell): array
{
    $year=$class['year'];
    $linked=cl_book_for_slot($s,$class,$bell['subject'])['edition']['book']??null;
    $items=[];$default=null;
    foreach(array_replace(cl_book_seed($year),iterator_to_array($s->scan('textbook:'.$year))) as $key=>$edition){
        $grade=(int)explode(':',(string)$key)[0];
        if(!isset(CL_BOOK_GRADES[$grade])||($edition['year']??null)!==$year||empty($edition['pdf']))continue;
        $path=cl_portal_book_path($edition);
        if(is_link($path)||!is_file($path)||!filesize($path)||filesize($path)>CL_BOOK_LIMIT)continue;
        $id='text-'.hash('sha256',$key.'|'.basename($path));
        $items[$id]=['id'=>$id,'grade'=>$grade,'label'=>CL_BOOK_GRADES[$grade],'name'=>$edition['name'],'code'=>$edition['code'],'key'=>$key];
        if($key===$linked)$default=$id;
    }
    return ['linked'=>$default,'subject'=>$bell['subject'],'items'=>array_values($items)];
}

// Authenticated same-origin POST only. No URL, filename or edition from the client.
function pionBook(ClassroomStore $s,array $class,array $actor,array $body): never
{
    $bell=$s->get('pion_active',(string)$class['id']);
    if (!$bell || $bell['end']<=time() || $bell['epoch']!==($body['epoch']??null) || $bell['year']!==$class['year']
        || $actor['role']==='guest' || !cl_access_class($s->db,$class,$actor)) throw new ClassroomError(403,'دسترسی به کتاب مجاز نیست.');
    $ref=$body['book']??'official';
    if ($ref==='official') $book=cl_book_for_slot($s,$class,$bell['subject']);
    else {
        $key=is_string($ref)?($bell['allowed_books'][$ref]??null):null;
        $edition=$key?cl_book_edition($s,$class['year'],$key):null;
        if(!$edition||$ref!=='text-'.hash('sha256',$key.'|'.basename(cl_portal_book_path($edition))))throw new ClassroomError(403,'کتاب این زنگ نیست.');
        $book=['edition'=>$edition];
    }
    if (!isset($book['edition'])) throw new ClassroomError(404,'برای درس کتاب محلی تعیین نشده است.');
    $path=cl_portal_book_path($book['edition']);
    if (is_link($path) || !is_file($path) || filesize($path)>CL_BOOK_LIMIT) throw new ClassroomError(404,'نسخهٔ محلی در دسترس نیست.');
    header('Content-Type: application/pdf');header('Cache-Control: private, no-store');header('X-Content-Type-Options: nosniff');
    if (!isset($body['offset'])) {readfile($path);exit;}
    $size=filesize($path);
    $offset=$body['offset'];$length=$body['length']??null;
    $edition=hash('sha256',basename($path));
    if (($body['edition']??$edition)!==$edition || !is_int($offset) || !is_int($length)
        || $offset<0 || $offset>=$size || $length<1 || $length>1048576) {http_response_code(416);exit;}
    $length=min($length,$size-$offset);
    $fp=fopen($path,'rb');
    if (!$fp || fseek($fp,$offset)!==0) {http_response_code(503);exit;}
    header('X-Book-Size: '.$size);header('X-Book-Edition: '.$edition);
    header('Content-Length: '.$length);
    stream_copy_to_stream($fp,fopen('php://output','wb'),$length);fclose($fp);exit;
}

// School is the source of truth. Never wait for the remote bridge under the
// admissions lock. Reject stale downloads and imports while a class is open.
function pionSchoolImport(ClassroomStore $s,array $data,?int $admin,?callable $groups,?string $version): void
{
    cl_room_lock($s->db,'pion-school-import',static function()use($s,$data,$admin,$groups,$version){
        $current=$s->get('portal','snapshot');
        if (($current['version']??null)!==$version || $s->rows('active',1) || $s->rows('pion_active',1) || $s->rows('pion_pending',1)) {
            throw new RuntimeException('School sync deferred');
        }
        // The encrypted group envelope has a fresh nonce even when unchanged.
        $school=$data;unset($school['groupBox']);
        $digest=hash('sha256',json_encode($school,JSON_THROW_ON_ERROR));
        $stamp=$s->get('pion_meta','school');
        $save=static function()use($s,$groups,$digest){
            if ($groups) $groups();
            $s->put('pion_meta','school',['digest'=>$digest,'at'=>time(),'groups'=>$groups!==null]);
        };
        if ($current && $admin===null && ($stamp['digest']??null)===$digest) {
            $s->tx($save);return;
        }
        importSchool($s,$data,$admin,$save);
    });
}
