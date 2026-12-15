<?php
declare(strict_types=1);

// Recorder credentials are local, independent of the school bridge, and never part of a snapshot.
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
            $iv=random_bytes(12);
            $data=openssl_encrypt($token,'aes-256-gcm',hash_hkdf('sha256',$secret,32,'portal-recordings'),OPENSSL_RAW_DATA,$iv,$tag,$provider);
            if ($data===false) throw new RuntimeException();
            if ($old!==$bot) $s->delete('portal-groups-'.$provider);
            $s->put('portal-bots',$provider,['data'=>base64_encode($iv.$tag.$data)]);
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
