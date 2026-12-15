<?php
declare(strict_types=1);

// Recorder credentials are local, encrypted separately from the authenticated school snapshot.
function portalBot(string $provider,string $token): array
{
    if (!isset(CL_REC_PROVIDERS[$provider]) || !preg_match('/^[A-Za-z0-9_:\-]{12,180}$/D',$token)) {
        throw new ClassroomError(400,'مشخصات ربات معتبر نیست.');
    }
    $prefix=match($provider) {
        'bale'=>"https://tapi.bale.ai/bot$token/",
        'telegram'=>"https://api.telegram.org/bot$token/",
        'rubika'=>"https://botapi.rubika.ir/v3/$token/",
    };
    return ['prefix'=>$prefix,'revision'=>hash('sha256',$prefix)];
}
function portalBotRead(ClassroomStore $s,string $provider,string $secret): ?array
{
    $record=$s->get('portal-bots',$provider);
    if (!$record) return null;
    $raw=base64_decode($record['data'],true);
    if (!$raw || strlen($raw)<29) return null;
    $token=openssl_decrypt(substr($raw,28),'aes-256-gcm',hash_hkdf('sha256',$secret,32,'portal-recordings'),OPENSSL_RAW_DATA,substr($raw,0,12),substr($raw,12,16),$provider);
    return $token===false ? null : portalBot($provider,$token);
}
function portalRegisterGroup(ClassroomStore $s,string $secret,string $provider,string $chat,string $token,?callable $request=null): void
{
    if (!cl_rec_chat($provider,$chat)) throw new ClassroomError(400,'شناسه گروه معتبر نیست.');
    $old=portalBotRead($s,$provider,$secret);
    $bot=$token!=='' ? portalBot($provider,$token) : $old;
    if (!$bot) throw new ClassroomError(400,'برای نخستین گروه، توکن ربات را وارد کنید.');
    if ($old && $old!==$bot && empty($_POST['replaceBot'])) throw new ClassroomError(409,'تعویض ربات نیاز به تأیید دارد.');
    $title=cl_rec_verify_group($provider,$bot,$chat,$request);
    $s->tx(static function () use ($s,$provider,$secret,$bot,$token,$chat,$title,$old) {
        if ($token!=='') {
            if ($old!==$bot) $s->delete('portal-groups-'.$provider);
            portalSaveBot($s,$provider,$secret,$token,false);
        }
        $s->put('portal-groups-'.$provider,$chat,['chat_id'=>$chat,'title'=>$title,'revision'=>$bot['revision']]);
    });
}
function portalInventory(ClassroomStore $s,string $provider,?string $chat): array
{
    $bot=cl_rec_bot($provider);
    if (!$bot) return [];
    $bucket='portal-groups-'.$provider;
    $rows=$chat===null ? $s->scan($bucket) : [$s->get($bucket,$chat)];
    $result=[];
    foreach ($rows as $row) if (($row['revision']??null)===$bot['revision']) $result[]=$row;
    return $result;
}

function portalSaveBot(ClassroomStore $s,string $provider,string $secret,string $token,bool $synced): void
{
    $iv=random_bytes(12);
    $data=openssl_encrypt($token,'aes-256-gcm',hash_hkdf('sha256',$secret,32,'portal-recordings'),OPENSSL_RAW_DATA,$iv,$tag,$provider);
    if ($data===false) throw new RuntimeException();
    $s->put('portal-bots',$provider,['data'=>base64_encode($iv.$tag.$data),'synced'=>$synced]);
}

// Runs in the snapshot transaction. Only school-managed rows disappear on removal;
// manually registered groups survive if the bot identity is unchanged.
function portalImportGroups(ClassroomStore $s,string $box,string $key,string $secret): void
{
    $raw=base64_decode($box,true);
    if (!$raw || strlen($raw)<30) throw new UnexpectedValueException();
    $plain=openssl_decrypt(substr($raw,28),'aes-256-gcm',hash_hkdf('sha256',$key,32,'school-bot-sync-v1'),
        OPENSSL_RAW_DATA,substr($raw,0,12),substr($raw,12,16));
    if ($plain===false) throw new UnexpectedValueException();
    $bots=json_decode($plain,true,16,JSON_THROW_ON_ERROR);
    if (!is_array($bots)) throw new UnexpectedValueException();
    foreach (array_keys(CL_REC_PROVIDERS) as $provider) {
        $bucket='portal-groups-'.$provider;
        if (!isset($bots[$provider])) {
            if (!empty($s->get('portal-bots',$provider)['synced'])) {
                $s->delete('portal-bots',$provider);
                $s->delete($bucket);
            }
            continue;
        }
        $token=$bots[$provider]['token'];
        $bot=portalBot($provider,$token);
        if (portalBotRead($s,$provider,$secret)!==$bot) $s->delete($bucket);
        else foreach ($s->scan($bucket) as $id=>$row) if (!empty($row['synced'])) $s->delete($bucket,(string)$id);
        portalSaveBot($s,$provider,$secret,$token,true);
        foreach ($bots[$provider]['groups'] as $group) {
            $chat=(string)$group['chat_id'];
            if (!cl_rec_chat($provider,$chat)) continue;
            $s->put($bucket,$chat,['chat_id'=>$chat,'title'=>cl_safe_label((string)$group['title'],120) ?: $chat,
                'revision'=>$bot['revision'],'synced'=>true]);
        }
    }
    $s->put('portal','group-sync',['at'=>time(),'providers'=>count($bots)]);
}
