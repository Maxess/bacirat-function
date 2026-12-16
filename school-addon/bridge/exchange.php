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
        // Baci e0f3f686: never trust stale administrator-defined column aliases.
        $mapping=[];
        foreach (['students','teachers','admins'] as $table) {
            $mapping[$table]=['login_name'=>$table==='admins'?'username':'national_id','login_hash'=>'password'];
        }
        $mapping['students']['serial_number']=true;
        $result = exportSchool($s->db,$mapping,$cfg['bell_hours'] ?? []);
        $year=cl_current_year($s->db);
        $result['subjects']=$s->db->query('SELECT id,name,code,grade_level FROM subjects ORDER BY id')->fetchAll(PDO::FETCH_ASSOC);
        $locked=0;
        $hasRoot=false;
        foreach (array_keys($mapping) as $table) {
            $users=[];
            foreach ($result[$table] as $row) {
                $student=$table==='students';
                if ($student ? ($row['status']!=='active' || cl_year($row['academic_year'])!==$year) : (int)$row['status']!==1) continue;
                $login=trim((string)$row['login_name']);
                if ($table!=='admins') $login=baciDigits($login);
                if ($login==='') throw new ClassroomError(422,'');
                $row['login_name']=$login;
                if (isset($users[$login])) {
                    if (!$student) throw new ClassroomError(422,'');
                    if ((int)$users[$login]['id'] >= (int)$row['id']) continue;
                }
                $users[$login]=$row;
            }
            $result[$table]=[];
            foreach ($users as $row) {
                if ($table==='students') {
                    $raw=(string)$row['serial_number'];
                    unset($row['serial_number']);
                    $values=[$raw];
                    if (function_exists('student_serial_parts')) {
                        $parts=student_serial_parts($raw);
                        if ($parts['recognized'] && $parts['letter']!=='' && $parts['suffix']!=='') $values[]=$parts['number'];
                    } elseif (preg_match('~^\s*\p{L}\s*/\s*[0-9]{2}\s*/\s*([0-9]{6})\s*$~u',baciDigits($raw),$m)) {
                        $values[]=$m[1];
                    }
                    $row['serial_proofs']=[];
                    foreach ($values as $value) {
                        $proof=baciSerialProof($key,(int)$row['id'],$value);
                        if ($proof!==null) $row['serial_proofs'][]=$proof;
                    }
                }
                if (!password_get_info((string)$row['login_hash'])['algo']) {
                    // Keep roster membership without transferring plaintext or using IDs as passwords.
                    $disabledHash ??= password_hash(bin2hex(random_bytes(32)), PASSWORD_DEFAULT);
                    $row['login_hash']=$disabledHash;
                    if (empty($row['serial_proofs'])) $locked++;
                } elseif ($table==='admins' && $row['role']==='super_admin') $hasRoot=true;
                $result[$table][]=$row;
            }
        }
        if (!$hasRoot) throw new ClassroomError(422,'');
        if (!empty($cfg['bridge_groups']) && ($req['data']['groupSync']??null)===1) $result['groupBox']=cl_bridge_groups($s->db,$key);
        $result['books']=[];
        foreach (['textbook-map','textbook-grades',...array_map(fn($r)=>'textbook:'.$r['year_name'],$result['academic_years'])] as $bucket) {
            $result['books'][$bucket]=iterator_to_array($s->scan($bucket));
        }
        $s->put('bridge','last-snapshot',['at'=>$now,'locked'=>$locked]);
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
                $s->put('bridge','last-attendance',['at'=>$now,'lesson'=>$id,'providers'=>$providers]);
            });
        });
        $result=['accepted'=>$id];
        // Schedule only after authentication and commit. A replay with a new
        // nonce may wake an existing queue, but never recreate consumed work.
        if ($s->get('host-pending',$id) && function_exists('mpm_classroom_delivery_after_response')) {
            mpm_classroom_delivery_after_response();
        }
    } else throw new ClassroomError(400,'');
    $json=json_encode($result,JSON_THROW_ON_ERROR);
    return ['body'=>$json,'mac'=>bridgeMac($key,$nonce.$json)];
}

// Only the authenticated, explicitly enabled snapshot may carry bot inventory.
// Never include raw secrets in the outer JSON or in the bridge ledger.
function cl_bridge_groups(PDO $db, string $key): string
{
    $bots = [];
    foreach (['bale','rubika','telegram'] as $provider) {
        $token = cl_query($db,'SELECT key_value FROM settings WHERE key_name=?',[$provider.'_bot_token'])->fetchColumn();
        if (!is_string($token) || !preg_match('/^[A-Za-z0-9_:\-]{12,180}$/D',$token)) continue;
        $groups = [];
        try {
            $groups = cl_query($db,"SELECT chat_id,title FROM bot_chats WHERE platform=? AND status='member'
                AND (chat_type IN ('group','supergroup') OR (platform='rubika' AND chat_id LIKE 'g0%'))",[$provider])->fetchAll(PDO::FETCH_ASSOC);
        } catch (PDOException $e) {
            if ($e->getCode()!=='42S02' && !str_contains($e->getMessage(),'no such table')) throw $e;
        }
        $bots[$provider] = compact('token','groups');
    }
    $iv=random_bytes(12);
    $cipher=openssl_encrypt(json_encode($bots,JSON_THROW_ON_ERROR),'aes-256-gcm',
        hash_hkdf('sha256',$key,32,'school-bot-sync-v1'),OPENSSL_RAW_DATA,$iv,$tag);
    if ($cipher===false) throw new RuntimeException();
    return base64_encode($iv.$tag.$cipher);
}
