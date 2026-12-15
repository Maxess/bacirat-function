<?php
declare(strict_types=1);

function cl_bridge_exchange(ClassroomStore $s,array $cfg,string $body,string $mac,int $now): array
{
    $key = $cfg['bridge_key'] ?? '';
    if (strlen($body)>2097152 || strlen($key)!==64 || !hash_equals(bridgeMac($key,$body),$mac)) {
        throw new ClassroomError(403,'');
    }
    $req = json_decode($body,true,32,JSON_THROW_ON_ERROR);
    $nonce = $req['nonce'] ?? '';
    if (!is_int($req['at'] ?? null) || abs($now-$req['at'])>120 || !preg_match('/^[a-f0-9]{48}$/D',$nonce)) {
        throw new ClassroomError(403,'');
    }
    // Reuse the existing plugin ledger; no second database or installation SQL.
    cl_room_lock($s->db,$cfg['room_prefix'].':bridge',static function () use ($s,$nonce,$now) {
        $seen = array_filter($s->get('bridge','nonces') ?? [],static fn($until)=>$until >= $now);
        if (isset($seen[$nonce])) throw new ClassroomError(409,'');
        $seen[$nonce]=$now+300;
        $s->put('bridge','nonces',$seen);
    });
    if ($req['action']==='snapshot') {
        if (empty($cfg['bridge_sync'])) throw new ClassroomError(403,'');
        $result = exportSchool($s->db,$cfg['bridge_mapping'],$cfg['bell_hours'] ?? []);
        foreach (['students','teachers','admins'] as $table) {
            foreach ($result[$table] as $row) {
                if (!password_get_info((string)$row['login_hash'])['algo']) throw new ClassroomError(422,'');
            }
        }
        $result['books']=[];
        foreach (['textbook-map','textbook-grades',...array_map(fn($r)=>'textbook:'.$r['year_name'],$result['academic_years'])] as $bucket) {
            $result['books'][$bucket]=iterator_to_array($s->scan($bucket));
        }
        $s->put('bridge','last-snapshot',['at'=>$now]);
    } elseif ($req['action']==='attendance') {
        $lesson = $req['data'];
        $id = $lesson['id'] ?? '';
        if (!preg_match('/^[a-f0-9]{32}$/D',$id) || ($lesson['phase'] ?? '')!=='finished'
            || !is_array($lesson['roster'] ?? null) || !is_array($lesson['seconds'] ?? null)
            || !is_int($lesson['ended'] ?? null)) throw new ClassroomError(422,'');
        foreach ($lesson['roster'] as $identity=>$name) {
            if (!preg_match('/^student-[1-9][0-9]*$/D',(string)$identity) || !is_string($name)) throw new ClassroomError(422,'');
        }
        $lesson=array_intersect_key($lesson,array_flip(['id','phase','year','class_id','class_name','subject','date','period',
            'started','ended','active_seconds','repeat_of','attendance_min_minutes','first_seen','seconds','roster']));
        $lesson['year'] ??= cl_current_year($s->db); // portal releases up to 0.5.4
        $lesson['portal_received']=$now;
        $providers=array_values(array_filter(CL_PROVIDERS,fn($p)=>($cfg['notify_school_'.$p] ?? false)===true));
        cl_room_lock($s->db,$cfg['room_prefix'].':bridge',static function () use ($s,$lesson,$id,$providers,$now) {
            $s->tx(static function () use ($s,$lesson,$id,$providers,$now) {
                if ($s->get('bridge-received',$id)) return;
                if ($s->get('lesson',$id)) throw new ClassroomError(409,'');
                $s->put('lesson',$id,$lesson);
                if ($providers) $s->put('host-pending',$id,['providers'=>$providers]);
                $s->put('bridge-received',$id,['at'=>$now]);
                $s->put('bridge','last-attendance',['at'=>$now]);
            });
        });
        $result=['accepted'=>$id];
    } else throw new ClassroomError(400,'');
    $json=json_encode($result,JSON_THROW_ON_ERROR);
    return ['body'=>$json,'mac'=>bridgeMac($key,$nonce.$json)];
}
