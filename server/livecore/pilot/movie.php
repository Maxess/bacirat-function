<?php
declare(strict_types=1);
// CLI only. Called by the local timer as the portal account. Never return a
// token to a browser or put the provider prefix in an argument or job file.
if (PHP_SAPI!=='cli') exit;
require __DIR__.'/bootstrap.php';
function movieCommand(ClassroomStore $s,array $cfg,array $input): array
{
    $action=$input['action']??'';
    if ($action==='list') {
        if ($s->rows('pion_active',1)||!cl_rec_offpeak($s,$cfg,time())) return [];
        $out=[];
        foreach ($s->rows('pion_movies',64) as $job) {
            if ($job['after']<=time() && $job['expires']>time() && ($s->get('movie-progress',$job['epoch'])['retry_at']??0)<=time()) $out[]=$job['epoch'];
            if ($job['expires']<=time()) $s->delete('pion_movies',$job['epoch']);
        }
        return $out;
    }
    $epoch=$input['epoch']??'';
    if (!is_string($epoch)||!preg_match('/^[a-f0-9]{24}$/D',$epoch)) return [];
    $job=$s->get('pion_movies',$epoch);
    if (!$job || $job['expires']<=time() || $job['after']>time()) return [];
    if ($action==='render') {
        if ($s->rows('pion_active',1)||!cl_rec_offpeak($s,$cfg,time())) return [];
        $s->put('movie-progress',$epoch,['label'=>'در حال ساخت فیلم','at'=>time()]);
        $lesson=$s->get('lesson',$job['id']);
        return ['continue'=>true,'provider'=>$job['target']['provider'],'labels'=>[cl_school_name($s->db),$lesson['subject']??'',$lesson['teacher_name']??''],'retry_id'=>$job['retry_id']??''];
    }
    if ($action==='check') {
        if ($s->rows('pion_active',1)||!cl_rec_offpeak($s,$cfg,time())) return [];
        $s->put('movie-progress',$epoch,['label'=>'در حال ساخت فیلم','at'=>time()]);
        return ['continue'=>true];
    }
    if ($action==='defer') {
        $label=match($input['reason']??''){
            'disk'=>'فضای آزاد برای فایل‌های موقت فیلم کافی نیست',
            'pressure'=>'بار پردازنده بالا یا حافظهٔ آزاد کم است',
            'capture'=>'ضبط ناقص یا زمان‌بندی نامعتبر رسانه',
            'ffmpeg'=>'خطای FFmpeg هنگام ساخت فیلم',
            'group'=>'خطا در بررسی دسترسی گروه',
            default=>'خطای اجرای پردازشگر فیلم'};
        $s->put('movie-progress',$epoch,['label'=>$label.' · منتظر تلاش مجدد','at'=>time(),'retry_at'=>time()+120]);
        return ['saved'=>true];
    }
    if ($action==='permit') {
        $s->put('movie-progress',$epoch,['label'=>'در انتظار تأیید گروه','at'=>time()]);
        $lesson=$s->get('lesson',$job['id']);
        if (!cl_rec_enabled($cfg)||empty(pionLab($job['class'])['movies'])||($lesson['pion_epoch']??null)!==$epoch
            || ($lesson['phase']??'')!=='finished'||$s->rows('pion_active',1)||!cl_rec_offpeak($s,$cfg,time())) return [];
        $bot=cl_rec_destination($s,$job);
        if (!$bot) return [];
        $target=$job['target'];
        cl_rec_verify_group($target['provider'],$bot,$target['chat']);
        if (cl_rec_destination($s,$job)!==$bot || $s->get('pion_movies',$epoch)!==$job) return [];
        $s->put('movie-progress',$epoch,['label'=>'در حال ارسال به ربات','at'=>time(),'sending_until'=>time()+600]);
        return ['epoch'=>$epoch,'document'=>!empty($job['document']),'retry_id'=>$job['retry_id']??'','until'=>min(time()+60,$job['expires']),'provider'=>$target['provider'],
            'chat'=>$target['chat'],'prefix'=>$bot['prefix'],'caption'=>cl_rec_caption($lesson)];
    }
    if ($action==='result' && in_array($input['result']??'', ['accepted','rejected','uncertain','retry','size','missing'],true)) {
        $receipt=$input['receipt']??'';
        if (!is_string($receipt)||!preg_match('/^[a-zA-Z0-9_-]{0,96}$/D',$receipt)||($input['result']==='accepted'&&$receipt==='')) return [];
        $detail=$input['diagnostic']??'';
        if (!is_string($detail)||!preg_match('/^[a-zA-Z0-9_:-]{0,100}$/D',$detail)) $detail='';
        $s->tx(static function()use($s,$epoch,$input,$receipt,$detail,$job){
            $s->put('pion_receipts',$epoch,['status'=>$input['result'],'receipt'=>$receipt,'at'=>time(),'diagnostic'=>$detail,'provider'=>$job['target']['provider']]);
            $s->delete('pion_movies',$epoch);
            $s->delete('movie-progress',$epoch);
        });
        return ['saved'=>true];
    }
    return [];
}
try {
    $input=json_decode(stream_get_contents(STDIN,4096),true,8,JSON_THROW_ON_ERROR);
    $call=static fn()=>movieCommand($s,$config,$input);
    $result=isset($input['epoch'])?cl_room_lock($s->db,'movie:'.$input['epoch'],$call):$call();
    echo json_encode($result,JSON_THROW_ON_ERROR);
} catch(Throwable $e){exit(1);}
