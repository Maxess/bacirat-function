<?php
declare(strict_types=1);
// Included only after portal authentication; the CLI fixture exercises the same actions.
const MONITOR_QUEUES=['pion_active'=>'کلاس‌های Pion','active'=>'کلاس‌های موتور قبلی','pion_pending'=>'گزارش حضور در انتظار ثبت','pion_movies'=>'صف تهیه و ارسال فیلم','record-pending'=>'ضبط و فیلم موتور قبلی','portal-outbox'=>'ارسال حضور به مدرسه','host-pending'=>'اعلان‌های کلاس'];
function monitorRow(ClassroomStore $s,string $bucket,string $key): ?array
{
    if ($bucket==='pion_receipts' && preg_match('/^[a-f0-9]{24}$/D',$key)) return $s->get($bucket,$key);
    if (!isset(MONITOR_QUEUES[$bucket]) || $key==='') return null;
    $row=$s->get($bucket,$key);
    if ($row===null) return null;
    if ($bucket==='active') return $s->get('lesson',$row['id'])??($row+['orphan'=>true]);
    if ($bucket==='record-pending') return $s->get('recording',$key)??($row+['orphan'=>true]);
    return $row;
}
function monitorStamp(string $bucket,string $key,array $row): string
{
    // Old lessons receive frequent pulses. Bind the action to their generation instead.
    if ($bucket==='active') $row=array_intersect_key($row,array_flip(['id','room','created','orphan']));
    return hash('sha256',serialize([$bucket,$key,$row]));
}
function monitorActions(string $bucket,array $row): array
{
    return match($bucket){
        'pion_receipts'=>in_array($row['status']??'', ['uncertain','retry','rejected'],true)?['resend'=>'ارسال مجدد فیلم']:[],
        'active'=>!empty($row['orphan'])||($row['phase']??'')==='finished'?['remove'=>'پاک‌سازی نشانگر مانده']:['close'=>'پایان کلاس'],
        'pion_active'=>['close'=>'پایان کلاس و ثبت گزارش'],
        'pion_pending'=>['retry'=>'تلاش دوباره برای ثبت','remove'=>'خارج کردن از صف گزارش'],
        'pion_movies'=>['remove'=>'توقف ساخت و لغو ارسال فیلم'],
        'record-pending'=>($row['state']??'')==='recording'?['stop'=>'پایان ضبط و کلاس']:['remove'=>'حذف از صف فیلم'],
        'portal-outbox','host-pending'=>['remove'=>'لغو ارسال از صف'],
        default=>[]
    };
}
function monitorRun(ClassroomStore $s,array $cfg,array $actor,array $input): string
{
    if (($input['op']??'')==='probe') {
        $provider=$input['provider']??'';$chat=$input['chat']??'';
        if (!is_string($provider)||!is_string($chat)||!cl_rec_chat($provider,$chat)||!($bot=cl_rec_bot($provider))||!cl_rec_inventory($s->db,$provider,$chat)) throw new RuntimeException();
        try {return CL_REC_PROVIDERS[$provider].' • دسترسی به گروه تأیید شد: '.cl_rec_verify_group($provider,$bot,$chat).'؛ پیام آزمایشی ارسال نشد.';}
        catch(Throwable $e){return CL_REC_PROVIDERS[$provider].' • تأیید گروه ناموفق بود. ارتباط سرور، توکن و عضویت ربات را بررسی کنید.';}
    }
    foreach (['bucket','item','stamp','op'] as $field) if(!is_string($input[$field]??null)) throw new RuntimeException();
    ['bucket'=>$bucket,'item'=>$id,'stamp'=>$stamp,'op'=>$op]=$input;
    $row=monitorRow($s,$bucket,$id);
    if (!$row || !isset(monitorActions($bucket,$row)[$op]) || ($input['confirm']??'')!=='yes') throw new RuntimeException();
    $class=(int)($row['class']??$row['class_id']??$id);
    $document=($input["document"]??null)==="yes";
    $work=static function()use($s,$cfg,$actor,$bucket,$id,$op,$stamp,$class,$document){
        $r=monitorRow($s,$bucket,$id);
        if (!$r || !hash_equals(monitorStamp($bucket,$id,$r),$stamp) || !isset(monitorActions($bucket,$r)[$op])) throw new RuntimeException();
        $now=time();
        if ($bucket==='pion_receipts') {
            if ($s->get('pion_movies',$id)) throw new RuntimeException();
            foreach ($s->scan('pion_bell') as $key=>$bell) {
                if (($bell['epoch']??null)!==$id || !isset($bell['movie']['target'])) continue;
                $lesson=$s->get('lesson',(string)$key);
                $job=['epoch'=>$id,'class'=>$bell['class'],'year'=>$bell['year'],'id'=>(string)$key,
                    'target'=>$bell['movie']['target'],'document'=>$document,'after'=>$now,'expires'=>$now+86400,'retry_id'=>bin2hex(random_bytes(12))];
                if (($lesson['pion_epoch']??null)!==$id || ($lesson['phase']??null)!=='finished' || !cl_rec_enabled($cfg)
                    || empty(pionLab($job['class'])['movies']) || !cl_rec_destination($s,$job)) break;
                $s->tx(static function()use($s,$job,$r,$id,$actor,$now){
                    $s->put('monitor-removed',$job['retry_id'],['at'=>$now,'by'=>$actor['identity'],'bucket'=>'pion_receipts','item'=>$id,'row'=>$r]);
                    $s->put('pion_movies',$id,$job);
                    $s->put('pion_receipts',$id,['status'=>'queued','at'=>$now]);
                });
                return 'ارسال دوباره به همان گروه در صف قرار گرفت.';
            }
            return 'جلسه یا گروه اصلی در دسترس نیست. تنظیمات ضبط و تخصیص گروه را بررسی کنید.';
        }
        if ($bucket==='pion_active') {
            if ((string)$class!==$id || pilotControl('retire','bell-'.$id.'-'.$r['epoch'],[],true)===null) throw new RuntimeException();
            $r['ended']=min($now,$r['end']);
            pionQueue($s,$r);
            $r=$s->get('pion_pending',$r['key']);
            return pionImport($s,$r,'pilotControl')?'کلاس بسته و گزارش ثبت شد.':'کلاس بسته شد؛ گزارش در انتظار ثبت است.';
        }
        if ($bucket==='pion_pending' && $op==='retry') {
            return pionImport($s,$r,'pilotControl')?'گزارش ثبت شد.':'گزارش هنوز قابل ثبت نیست. اطلاعات در صف باقی ماند.';
        }
        if ($bucket==='active' && $op==='close') {
            cl_close_lesson($s,$cfg,$r,$now,static fn($method,$room,$data)=>cl_rpc($cfg,$room,$method,$data));
            return $s->get('active',$id)?'درخواست پایان ثبت شد؛ بستن ارتباط هنوز کامل نشده است.':'کلاس بسته شد.';
        }
        if ($bucket==='record-pending' && empty($r['orphan'])) {
            if (!empty($r['flight'])) throw new RuntimeException();
            $c=cl_all_classes($s,$cfg,$s->db,cl_current_year($s->db))[$class]??null;
            if (!$c) throw new RuntimeException();
            cl_rec_control($s,$cfg,$c,$actor,['recording'=>$id,'op'=>$op==='stop'?'stop-capture':'drop-film','confirm'=>'yes'],$now);
            return 'عملیات ضبط انجام شد.';
        }
        if ($bucket==='pion_movies' && ($s->get('movie-progress',$id)['sending_until']??0)>$now) return 'ارسال به ربات در جریان است؛ توقف در این مرحله امن نیست.';
        $s->tx(static function()use($s,$bucket,$id,$actor,$now,$r){
            $s->put('monitor-removed',bin2hex(random_bytes(16)),['at'=>$now,'by'=>$actor['identity'],'bucket'=>$bucket,'item'=>$id,'row'=>$bucket==='active'?$s->get($bucket,$id):$r]);
            $s->delete($bucket,$id);
            if ($bucket==='pion_movies') $s->delete('movie-progress',$id);
        });
        return 'از صف خارج شد؛ نسخهٔ داخلی برای بررسی نگه داشته شد. ارسال انجام‌شده قابل بازگرداندن نیست.';
    };
    if ($bucket==='record-pending') return cl_class_lock($s,$cfg,$class,static fn()=>cl_room_lock($s->db,$cfg['room_prefix'].':recorder',$work));
    if (in_array($bucket,['pion_movies','pion_receipts'],true)) return cl_room_lock($s->db,'movie:'.$id,$work);
    if ($bucket==='host-pending') return cl_room_lock($s->db,$cfg['room_prefix'].':delivery',$work);
    if ($bucket==='portal-outbox') return $work();
    return cl_class_lock($s,$cfg,$class,$work);
}
if (empty($admin)||!cl_is_super_admin($db,$actor)) {http_response_code(403);exit;}
if ($_SERVER['REQUEST_METHOD']==='POST') {
    if (!is_string($_POST['csrf']??null)||!hash_equals($csrf,$_POST['csrf'])) {http_response_code(403);exit;}
    try {$_SESSION['monitorNotice']=monitorRun($s,$config,$actor,$_POST);}
    catch(Throwable $e){$_SESSION['monitorNotice']='عملیات تأیید نشد. وضعیت ممکن است تغییر کرده باشد؛ فهرست تازه را بررسی کنید.';}
    header('Location: /?monitor=1',true,303);exit;
}
// The endpoint is served behind the same active super-admin check as actions.
function monitorHealth(ClassroomStore $s,array $config=[]): array
{
    $read=static fn($file)=>(string)@file_get_contents($file);
    $root='/sys/fs/cgroup/system.slice/baci-live.service/';
    $cpu=preg_match('/^usage_usec (\d+)/m',$read($root.'cpu.stat'),$m)?(int)$m[1]:null;
    // Read only named system units; never collect command lines or credentials.
    $services=[];
    foreach(['baci-movies','php8.3-fpm','nginx','mariadb','mysql','apache2','coturn','baci-portal'] as $unit){
        $counter=$read('/sys/fs/cgroup/system.slice/'.$unit.'.service/cpu.stat');
        if(preg_match('/^usage_usec (\d+)/m',$counter,$m))$services[$unit]=(int)$m[1];
    }
    $memory=trim($read($root.'memory.current'));
    $stat=$read('/proc/stat');
    $cores=preg_match_all('/^cpu\d+ /m',$stat);
    $ticks=preg_split('/\s+/',trim(explode("\n",$stat)[0]));
    $total=count($ticks)>=9?array_sum(array_slice($ticks,1,8)):null;
    $steal=isset($ticks[8])?(int)$ticks[8]:null;
    $idle=isset($ticks[4])?(int)$ticks[4]:null;
    $mem=$read('/proc/meminfo');
    $ram=preg_match('/^MemTotal:\s+(\d+)/m',$mem,$m)?1024*(int)$m[1]:null;
    $free=preg_match('/^MemAvailable:\s+(\d+)/m',$mem,$m)?1024*(int)$m[1]:null;
    $max=trim($read($root.'memory.max'));
    $quota=preg_split('/\s+/',trim($read($root.'cpu.max')));
    $cpuLimit=is_numeric($quota[0])&&($quota[1]??0)>0?min($cores,$quota[0]/$quota[1]):$cores;
    $seatLimit=max(4,min(220,(int)($config['max_participants']??40)));
    $bytes=is_numeric($memory)?(int)$memory:null;
    $memFree=$ram&&$free!==null?$free-.2*$ram:null;
    if(is_numeric($max)&&$bytes!==null&&$memFree!==null)$memFree=min($memFree,.8*$max-$bytes);
    $net=[];
    foreach(explode("\n",$read('/proc/net/dev')) as $line){
        if(!str_contains($line,':'))continue;
        [$name,$values]=explode(':',$line,2);
        $fields=preg_split('/\s+/',trim($values));
        if(trim($name)!=='lo'&&isset($fields[8]))$net[]=[(int)$fields[0],(int)$fields[8]];
    }
    $errors=null;
    if(preg_match('/^Udp: (.+)\nUdp: (.+)$/m',$read('/proc/net/snmp'),$m)){
        $i=array_search('RcvbufErrors',explode(' ',$m[1]),true);
        if($i!==false)$errors=(int)(explode(' ',$m[2])[$i]??0);
    }
    $ch=curl_init('http://localhost/health?details=1&capacity=1');
    curl_setopt_array($ch,[CURLOPT_UNIX_SOCKET_PATH=>'/run/baci-live/control.sock',CURLOPT_PROXY=>'',
        CURLOPT_POSTFIELDS=>'{}',CURLOPT_TIMEOUT_MS=>750,CURLOPT_RETURNTRANSFER=>true]);
    $raw=curl_exec($ch);
    $live=is_string($raw)&&curl_getinfo($ch,CURLINFO_RESPONSE_CODE)===200?json_decode($raw,true):null;
    $series=$live['series']??[];
    $models=$live['models']??[];
    if(isset($live['live']))$live=$live['live'];
    $rooms=[];
    foreach($s->scan('pion_active') as $row){
        $h=$live[$row['epoch']??'']??[];
        $rooms[]=['name'=>(string)($row['class_name']??'—'),'recording'=>isset($row['movie'])]+$h;
    }
    $disk=@disk_free_space('/var/lib/baci-live');
    return compact('services','models','series','ram','free','total','steal','idle','cpuLimit','cores','seatLimit','memFree')+['at'=>microtime(true),'cpu'=>$cpu,'memory'=>is_numeric($memory)?(int)$memory:null,
        'disk'=>$disk===false?null:$disk,'udp'=>$errors,'connected'=>is_array($live),'rooms'=>$rooms,
        'rx'=>$net?array_sum(array_column($net,0)):null,'tx'=>$net?array_sum(array_column($net,1)):null,
        'movies'=>iterator_count($s->scan('pion_movies')),'notices'=>iterator_count($s->scan('portal-outbox'))];
}
if(($_GET['pulse']??'')==='1'){
    header('Cache-Control: private, no-store');header('Content-Type: application/json');
    echo json_encode(monitorHealth($s,$config),JSON_THROW_ON_ERROR);exit;
}
if(($_GET['pulse']??'')==='js'){
    header('Cache-Control: private, no-store');header('Content-Type: application/javascript'); ?>
(()=>{
    const box=document.getElementById('health'),status=document.getElementById('pulse');
    let last;
    const fmt=(n,u='')=>Number.isFinite(n)?n.toLocaleString('fa-IR',{maximumFractionDigits:1})+' '+u:'—';
    const history=[],trend=[];
    const shape=d=>JSON.stringify(d.rooms.map(r=>JSON.stringify([r.name,r.Online,r.Mics,r.Cameras,r.Screens,r.recording])).sort());
    const percent=x=>fmt(Number.isFinite(x)?x/10:NaN,'%');
    const speed=document.getElementById('port-speed');
    const storageKey='baci.capacity.mbps';
    if(speed){
        try{speed.value=localStorage.getItem(storageKey)||'';}catch{}
        speed.oninput=()=>{
            try{localStorage.setItem(storageKey,speed.value);}catch{}
            if(last)estimate(last);
        };
    }
    // Compare stable periods differing in exactly one activity. Never attribute
    // a simultaneous camera + microphone change to either one independently.
    function profile(d){
        const groups=new Map(),recent=[];
        const x=[d.rooms.length,...['Online','Mics','Cameras','Screens'].map(k=>d.rooms.reduce((n,r)=>n+(r[k]||0),0)),d.rooms.filter(r=>r.recording).length];
        const series=d.series||[];
        for(let i=1;i<series.length;i++){
            const a=series[i-1],b=series[i],dt=b.At-a.At,key=b.X.join(),ticks=b.Total-a.Total;
            if(dt<4||dt>7||key!==a.X.join()||ticks<=0||b.Idle<a.Idle||b.CPU<a.CPU||b.TX<a.TX||b.UDP<a.UDP||d.at-b.At>1800){recent.length=0;continue;}
            const core=(b.CPU-a.CPU)/1e6/dt,tx=(b.TX-a.TX)*8e-6/dt;
            if(!a.Degraded&&!b.Degraded&&a.UDP===b.UDP){
                if(!groups.has(key))groups.set(key,{x:b.X,n:0,sum:[0,0,0]});
                const g=groups.get(key);g.n++;g.sum[0]+=core;g.sum[1]+=b.Memory/2**20;g.sum[2]+=tx;
            }
            if(key!==x.join()||d.at-b.At>61){recent.length=0;continue;}
            const users=x[1]||1;
            const hostUsed=d.cores>0?Math.max(0,Math.min(d.cores,d.cores*(1-(b.Idle-a.Idle)/ticks))):NaN;
            const hostFree=Number.isFinite(hostUsed)?Math.max(0,.8*d.cores-hostUsed):NaN;
            recent.push({core:core/users,hostCore:hostUsed/users,hostUsed,ram:b.Memory/users,traffic:tx/users,tx,udp:b.UDP-a.UDP,
                // Total server capacity uses whole-VPS CPU, not the class
                // engine quota or class seat limits.
                cpuFree:hostFree,memFree:d.memFree});
        }
        if(!(d.at-series.at(-1)?.At<8))recent.length=0;
        // The engine already includes this window: never count it twice.
        if(Array.isArray(d.models))groups.clear();
        for(const b of d.models||[]){
            if(b.N>=6&&d.at-b.At<604800&&b.At<=d.at)groups.set(b.X.join(),{x:b.X,n:b.N,sum:b.Mean.map(v=>v*b.N),traffic:b.TrafficN>=6?b.Traffic:null,at:b.At});
        }
        const valid=[...groups.values()].filter(g=>g.n>=6);
        // Residualize one activity against all others. A collinear activity
        // cannot be priced independently (even with many repeated samples).
        function partial(j){
            if(valid.length<8)return null;
            const dot=(a,b)=>a.reduce((sum,v,i)=>sum+v*b[i],0);
            const basis=[];
            const residual=col=>{
                for(const u of basis){const gain=dot(u,col);col=col.map((v,i)=>v-gain*u[i]);}
                return col;
            };
            for(const k of [-1,...x.keys()]){
                if(k===j)continue;
                const v=residual(valid.map(g=>k<0?1:g.x[k]));
                const norm=Math.sqrt(dot(v,v));if(norm>1e-6)basis.push(v.map(n=>n/norm));
            }
            const z=residual(valid.map(g=>g.x[j])),power=dot(z,z);
            if(power<.5||valid.length-basis.length<3)return null;
            return [0,1,2].map(k=>dot(z,valid.map(g=>g.sum[k]/g.n))/power);
        }
        const costs=x.map((_,j)=>{
            const pairs=[];
            for(const a of valid){
                for(const b of valid){
                    const diff=b.x[j]-a.x[j];
                    if(diff<=0||a.x.some((v,k)=>j!==k&&v!==b.x[k]))continue;
                    pairs.push(b.sum.map((v,k)=>(v/b.n-a.sum[k]/a.n)/diff));
                }
            }
            if(!pairs.length)return partial(j);
            return [0,1,2].map(k=>{
                const vals=pairs.map(p=>p[k]).sort((a,b)=>a-b);
                return vals[Math.floor(vals.length/2)];
            });
        });
        const idle=groups.get('0,0,0,0,0,0');
        return {reference:groups.get(x.join()),costs,recent:recent.slice(-12),base:idle?.n>=6?idle.sum.map(v=>v/idle.n):null,x};
    }
    function scenarios(model,cap,known,drops){
        const panel=document.getElementById('forecast');if(!panel)return;
        const {base,costs,x}=model;
        const line=text=>{const p=document.createElement('p');p.textContent=text;panel.append(p);};
        const measured=costs.every(c=>c&&c[0]>0&&c[1]>0)&&base;
        const fair=!model.warning&&!model.weak&&measured&&history.length>=10&&x[1]>=10&&known&&!drops;
        const margin=fair ? .2 : .5;
        if(model.weak&&!model.reference){line('به علت کیفیت نامناسب یا گزارش ناقص و نبود مرجع سالم، بازهٔ ظرفیت کل سرور فعلاً معتبر نیست.');return;}
        line('بازهٔ جای خالی بر اساس مصرف کاربران متصل: '+fmt(Math.floor(cap*(1-margin)))+' تا '+fmt(cap,'نفر دیگر')+' · اطمینان '+(fair?'متوسط':'کم')+' · حاشیهٔ احتیاط '+fmt(margin*100,'%')+'، نه فاصلهٔ اطمینان آماری');
        line('سقف هر کلاس به عنوان محدودیت ظرفیت کل سرور لحاظ نشده است.');
        const show=c=>c?[(c[0]>0?fmt(c[0]*100,'% هسته'):'نامشخص'),(c[1]>0?fmt(c[1],'MiB'):'نامشخص')].join(' · '):'کالیبره‌نشده';
        line('پایهٔ موتور بدون کلاس: '+show(base));
        ['اتاق','شنونده','میکروفون','دوربین','اشتراک صفحه','ضبط زنده'].forEach((label,i)=>line(label+': '+show(costs[i])));
        line('تاریخچهٔ زنده: ۳۰ دقیقه؛ خلاصهٔ بار سالم: تا ۷ روز از آخرین مشاهده. هزینه‌ها از دوره‌های همسان یا برازش چندمتغیره با تغییر مستقل با حداقل ۶ نمونه در هر حالت برآورد می‌شوند. تبدیل نهایی فیلم و فضای دیسک لحاظ نشده‌اند.');
    }
    function estimate(d){
        document.getElementById('forecast')?.replaceChildren();
        const value=document.getElementById('extra'),note=document.getElementById('estimate-note');
        const list=document.getElementById('limits');
        list.replaceChildren();value.textContent='—';
        if(!d.connected||d.rooms.some(r=>!Number.isInteger(r.Online))){note.textContent='آمار زندهٔ کلاس‌ها کامل نیست.';return;}
        const users=d.rooms.reduce((sum,r)=>sum+r.Online,0);
        if(!users){note.textContent='برای محاسبهٔ میانگین، منتظر اتصال کاربران هستیم.';return;}
        if(history.length<3){note.textContent='در حال نمونه‌گیری از مصرف کاربران؛ نمونهٔ '+fmt(history.length)+' از ۳ ثبت شده است.';return;}
        const model=profile(d);
        const warnings=d.rooms.reduce((n,r)=>n+(r.Warning||0),0);
        model.warning=warnings>0;
        model.weak=warnings>1||d.rooms.some(r=>r.Poor||r.Stalls||r.Samples<r.Online||r.LossSamples<r.Online||r.MediaReports<r.Online);
        const ref=model.reference?.n>=6?model.reference:null;
        const mean=k=>history.reduce((a,v)=>a+v[k],0)/history.length;
        // Use whole-host samples when available; the fallback only keeps old
        // in-memory samples from producing NaN during an upgrade.
        const cpuMean=()=>{
            const values=history.map(h=>h.hostCore).filter(Number.isFinite);
            return values.length?values.reduce((a,v)=>a+v,0)/values.length:mean('core');
        };
        const latest=history.at(-1);
        const available=(k)=>Math.min(latest[k],mean(k));
        const limits=[];
        function limit(label,n,resource=true){
            const item=document.createElement('div'),number=document.createElement('bdi');
            item.textContent=label;
            if(Number.isFinite(n)){
                n=Math.max(0,Math.floor(n+1e-9));if(resource)limits.push({label,n});
                // Keep the internal value additional; display total server
                // capacity while the remaining-capacity rows stay additional.
                number.textContent=fmt(resource?n+users:n,'نفر');
            }else number.textContent='نامشخص';
            item.append(number);list.append(item);
        }
        // Keep the observed per-user floor until attribution has been validated at scale.
        const marginal=k=>model.costs.reduce((n,c,i)=>n+Math.max(0,c?.[k]||0)*model.x[i]/users,0);
        limit('پردازندهٔ کل VPS',available('cpuFree')/Math.max(.0025,cpuMean(),marginal(0)));
        limit('حافظه',available('memFree')/Math.max(3*2**20,mean('ram'),marginal(1)*2**20));
        const mbps=Number(speed.value);
        const known=mbps>0&&Number.isFinite(mbps)&&Number.isFinite(mean('traffic'));
        limit('خروجی شبکه',known?(mbps*.8-Math.max(latest.tx,mean('tx')))/Math.max(.45,mean('traffic'),marginal(2)):NaN);
        // Class seat limits are deliberately not a server-capacity constraint.
        if(limits.length<(known?3:2)){note.textContent='دادهٔ کافی از پردازنده یا حافظهٔ سرور در دسترس نیست.';return;}
        const lowest=limits.sort((a,b)=>a.n-b.n)[0];
        const drops=history.some(v=>v.udp>0);
        const instant=drops?0:lowest.n;
        // Reserve what current participants would consume again after recovery.
        const restored=k=>ref.sum[k]/ref.n;
        // Charge only upward deviations from measured healthy media per
        // identical mix. A broken stream must never make users cheaper.
        const current=d.rooms.reduce((v,r)=>[v[0]+r.Audio+r.Video,v[1]+r.Frames,v[2]+r.Subscriptions],[0,0,0]);
        const pressure=ref?.traffic?.reduce((sum,v,i)=>sum+(v>0&&Number.isFinite(current[i])?Math.max(0,current[i]/v-1):0),0)/3||0;
        const cpuCost=ref?restored(0)*(1+pressure):0;
        // Apply the healthy-engine adjustment to the whole-host measurement,
        // never letting a weaker current stream make capacity look better.
        const hostUsed=Number.isFinite(latest.hostUsed)?latest.hostUsed:mean('core')*users;
        const hostCost=Number.isFinite(latest.hostUsed)?Math.max(hostUsed,hostUsed+cpuCost-mean('core')*users):cpuCost;
        const normalCpu=(available('cpuFree')-Math.max(0,hostCost-hostUsed))/Math.max(.0025,hostCost/users);
        const normal=ref?Math.max(0,Math.floor(Math.min(
            normalCpu,
            (available('memFree')/2**20-Math.max(0,restored(1)-mean('ram')*users/2**20))/Math.max(3,restored(1)/users),
            known?(mbps*.8-Math.max(latest.tx,mean('tx'),restored(2)))/Math.max(.45,restored(2)/users):Infinity
        ))):NaN;
        const planned=ref?Math.min(instant,normal):instant;
        limit('جای خالی لحظه‌ای (منابع)',instant,false);
        limit('جای خالی با کیفیت عادی'+(ref?.at?' · '+fmt(Math.floor((d.at-ref.at)/60),'دقیقه قبل'):''),normal,false);
        if(!model.weak||ref)limit('جای خالی محافظه‌کارانه',Math.floor(planned*.5),false);
        value.textContent=model.weak&&!ref&&!drops?'نامعتبر':fmt(planned+users);
        scenarios(model,planned,known,drops);
        note.textContent=(model.warning&&!model.weak?'هشدار منفرد؛ برآورد اولیه با اطمینان کم. ':'')+(pressure>0?'ذخیرهٔ اضافه برای نرخ بسته، فریم و اشتراک: '+fmt(pressure*100,'%')+' · ':'')+(model.weak?(ref?'ارتباط نامناسب؛ محدود به مرجع سالم. ':'فقط لحظه‌ای؛ برای پذیرش معتبر نیست. '):'')+(drops?'افت UDP دیده شد؛ فعلاً ورود بیشتر توصیه نمی‌شود.':'عامل محدودکننده: '+lowest.label+' · میانگین '+fmt(history.length)+' نمونه از '+fmt(users)+' کاربر متصل.')+
            (known?'':' سقف شبکه محاسبه نشده است.')+' عدد اصلی ظرفیت کل سرور و شامل حاضرین فعلی است؛ ردیف‌های «جای خالی» فقط ظرفیت اضافی را نشان می‌دهند.'+(users<5?' نمونهٔ کم؛ هزینهٔ ثابت کلاس و ضبط بین تعداد کمی تقسیم شده است.':'');
    }
    async function poll(){
        try{
            if(document.hidden)return;
            const res=await fetch('/?monitor=1&pulse=1',{cache:'no-store',signal:AbortSignal.timeout(4000)});
            if(!res.ok)throw Error();
            const d=await res.json();
            let dt=d.at-last?.at;
            const prior=d.series?.findLast(p=>d.at-p.At>=4&&d.at-p.At<=10);
            const fallback=(!(dt>0&&dt<20)||d.cpu<last?.cpu)&&prior;
            const before=fallback?{cpu:prior.CPU,total:prior.Total,idle:prior.Idle,tx:prior.TX,udp:prior.UDP,rx:prior.RX,steal:prior.Steal}:last;
            if(fallback)dt=d.at-prior.At;
            const delta=k=>dt>0&&dt<20&&before[k]!=null&&d[k]!=null&&d[k]>=before[k]?d[k]-before[k]:NaN;
            const cpu=delta('cpu')/dt/10000,udp=delta('udp');
            const alerts=[];
            if(fallback)alerts.push('از تاریخچهٔ '+fmt(dt,'ثانیهٔ اخیر'));
            const host=delta('total'),steal=100*delta('steal')/host;
            if(fallback||!Number.isFinite(cpu)){
                trend.length=0;
                const samples=d.series||[];
                for(let i=1;i<samples.length;i++){
                    const a=samples[i-1],b=samples[i],dt=b.At-a.At;
                    if(b.At>d.at-300&&b.At<=d.at&&dt>=4&&dt<=7&&b.CPU>=a.CPU)trend.push({at:b.At,dt,cpu:(b.CPU-a.CPU)/dt/10000});
                }
            }
            else trend.push({at:d.at,dt,cpu});
            while(trend.length&&trend[0].at<=d.at-300)trend.shift();
            function windowCPU(seconds){
                let sum=0,duration=0,min=Infinity,max=-Infinity;
                for(const t of trend){
                    const weight=Math.min(t.dt,t.at-d.at+seconds);
                    if(weight<=0)continue;
                    min=Math.min(min,t.cpu);max=Math.max(max,t.cpu);sum+=weight*t.cpu;duration+=weight;
                }
                return [sum/duration,min,max,duration];
            }
            const [avg,min,max,span]=windowCPU(60),[long,,,elapsed]=windowCPU(300);
            if(steal>=5)alerts.push('زمان پردازندهٔ واگذارنشده به VPS');
            if(!d.connected)alerts.push('ارتباط با موتور قطع است');
            if(udp>0)alerts.push('افت بستهٔ UDP');
            if(d.disk!=null&&d.disk<5*2**30)alerts.push('کمبود فضای ضبط');
            if(d.rooms.some(r=>r.Warning))alerts.push('هشدار کیفیت ارتباط');
            if(d.rooms.some(r=>r.Poor))alerts.push('ارتباط ضعیف در کلاس');
            status.textContent=new Date().toLocaleTimeString('fa-IR')+' · '+(alerts.join(' · ')||'دریافت آمار');
            status.style.color=alerts.length?'#ffadb7':'';
            const fragment=document.createDocumentFragment();
            function card(label,...lines){
                const item=document.createElement('section'),title=document.createElement('strong');
                title.textContent=label;item.append(title);
                for(const text of lines){const p=document.createElement('p');p.textContent=text;item.append(p);}
                fragment.append(item);
            }
            const total=k=>d.connected&&d.rooms.every(r=>r[k]!=null)?d.rooms.reduce((a,r)=>a+r[k],0):NaN;
            card('کلاس‌ها: '+fmt(d.rooms.length),'متصل: '+fmt(total('Online')),'میکروفون: '+fmt(total('Mics'))+' · دوربین: '+fmt(total('Cameras'))+' · صفحه: '+fmt(total('Screens')));
            card('منابع سرور','رم کل: '+fmt(d.ram/2**30,'GiB')+' · در دسترس: '+fmt(d.free/2**30,'GiB'),'هسته‌ها: '+fmt(d.cores)+' · سقف موتور: '+fmt(d.cpuLimit));
            card('فعالیت صوتی اخیر','صدای فعال: '+fmt(total('Speaking'))+' · میکروفون‌های دارای سنجش: '+fmt(total('VoiceReports')),'بر اساس انرژی صوتی مرورگر در دورهٔ گزارش؛ نویز هم ممکن است شمرده شود.');
            card('سرویس کلاس','پردازنده: '+fmt(cpu,'%')+' (هر هسته ۱۰۰٪)','حافظه: '+fmt((d.memory??NaN)/2**20,'MiB'));
            card('شبکهٔ میزبان','ورودی: '+fmt(delta('rx')*8e-6/dt,'Mbps')+' · خروجی: '+fmt(delta('tx')*8e-6/dt,'Mbps'),'خطای بافر UDP از نمونهٔ قبل: '+fmt(udp));
            card('فضای آزاد ضبط: '+fmt((d.disk??NaN)/2**30,'GiB'),'فیلم در صف: '+fmt(d.movies),'گزارش در انتظار مدرسه: '+fmt(d.notices));
            for(const r of d.rooms){
                const lines=[
                    'متصل: '+fmt(r.Online)+' · میکروفون: '+fmt(r.Mics)+' · دوربین: '+fmt(r.Cameras)+' · صفحه: '+fmt(r.Screens),
                    'گزارش: '+fmt(r.Samples)+' · هشدار: '+fmt(r.Warning)+' · ضعیف: '+fmt(r.Poor),
                    'بیشترین رفت‌وبرگشت: '+fmt(r.Samples?r.MaxRTT:NaN,'ms'),
                    'افت گزارش‌شده · بیشینه: '+percent((r.LossSamples??r.Samples)?r.MaxLoss:null)+' · میانگین: '+percent((r.LossSamples??r.Samples)?r.LossSum/(r.LossSamples??r.Samples):null),
                    'ناشر رسانه: '+fmt(r.Publishers)+' · بدون انتشار: '+fmt(r.Online-r.Publishers),
                    'اتصال WebRTC: '+fmt(r.Connections)+' · تجمیع صوت: '+fmt(r.VoiceBundles)+' · دو تصویر: '+fmt(r.VideoBundles)
                ];
                for(const stream of r.Audience||[]){
                    const source=({1:'صدا',2:'دوربین',4:'صفحه',16:'صدای صفحه',32:'دوربین کوچک',128:'پیش‌نمایش'})[stream.Source];
                    if(source)lines.push(stream.Name+' · '+source+' · '+fmt(stream.Count,'اشتراک متصل'));
                }
                card(r.name+(r.recording?' · ضبط':''),...lines);
            }
            card('رسانهٔ مرورگرها · '+fmt(total('MediaReports'),'گزارش'),
                'دریافت صدا / تصویر: '+fmt(total('Audio'))+' / '+fmt(total('Video'),'بسته در ثانیه'),
                'ارسال / دریافت: '+fmt(total('SendKbps'))+' / '+fmt(total('ReceiveKbps'),'kbps'),
                'جریان‌های دریافتی فعال: '+fmt(total('Flows'))+' · مجموع فریم رمزگشایی‌شده در ثانیه: '+fmt(total('Frames')),
                'ارسال مجدد در ثانیه: '+fmt(total('Retries'))+' · توقف تشخیص داده‌شده: '+fmt(total('Stalls')));
            card('پردازندهٔ میزبان','کل VPS: '+fmt(100*(1-delta('idle')/host),'%')+' · زمان ربوده‌شده (Steal): '+fmt(steal,'%'),
                'خارج از موتور (سایر فرایندها و زمان غیرآزاد سیستم): '+fmt(Math.max(0,100*(1-delta('idle')/host)-cpu/d.cores),'% کل VPS'),
                'هستهٔ مجازی: '+fmt(d.cores)+' · سقف موتور برحسب هسته: '+fmt(d.cpuLimit));
            if(!fallback&&dt>0&&dt<20&&d.cores>0){
                const units=Object.entries(d.services||{}).map(([unit,n])=>[unit,(n-last?.services?.[unit])/dt/10000/d.cores])
                    .filter(([,pct])=>Number.isFinite(pct)&&pct>=0).sort((a,b)=>b[1]-a[1]);
                if(units.length)card('سهم سرویس‌های قابل سنجش از کل VPS',...units.map(([unit,pct])=>unit+' · '+fmt(pct,'%')));
            }
            card('روند پردازندهٔ موتور','تا ۱ دقیقه ('+fmt(span)+' ثانیه) · میانگین: '+fmt(avg,'%'),
                'کمینه: '+fmt(min,'%')+' · بیشینه: '+fmt(max,'%'),
                'تا ۵ دقیقه ('+fmt(elapsed)+' ثانیه) · میانگین: '+fmt(long,'%'));
            const people=document.getElementById('people-health');
            if(people){
                const rows=document.createDocumentFragment();
                for(const r of d.rooms){
                    for(const q of r.Missing||[]){
                        const row=document.createElement('tr');row.style.color='#ffadb7';
                        for(const text of [r.name,q.Name,'—','—','—','—','بدون گزارش تازه']){
                            const cell=document.createElement('td');cell.textContent=text;row.append(cell);
                        }
                        rows.append(row);
                    }
                    for(const q of (r.Details||[]).sort((a,b)=>b.Loss-a.Loss||a.Name.localeCompare(b.Name,'fa'))){
                        const row=document.createElement('tr');
                        const bad=q.Loss>70||q.RTT>450,warn=q.Loss>=25||q.RTT>=250;
                        for(const text of [r.name,(q.Name||'بدون نام')+' · '+(q.Staff?'کادر':'دانش‌آموز'),fmt(q.RTT,'ms'),percent(q.ReceiveLoss),percent(q.SendLoss),percent(q.NoLossData?null:q.Loss),bad?'ضعیف':warn?'هشدار':q.NoLossData?'ناقص':'عادی']){
                            const cell=document.createElement('td');cell.textContent=text;row.append(cell);
                        }
                        row.style.color=bad?'#ffadb7':warn?'#ffcf78':'#b5ec63';rows.append(row);
                    }
                }
                people.replaceChildren(rows);
            }
            if(speed){
                const users=total('Online'),tx=delta('tx')*8e-6/dt;
                if(!d.connected||!last?.connected||shape(d)!==shape(last)||!users||!(dt>0&&dt<20)||!Number.isFinite(cpu)||!Number.isFinite(d.memory)||
                    !Number.isFinite(d.memFree)||!(delta('total')>0)||!Number.isFinite(delta('idle'))||!d.cores) history.length=0;
                else{
                    const hostUsed=Math.max(0,Math.min(d.cores,d.cores*(1-delta('idle')/delta('total'))));
                    const hostFree=Math.max(0,.8*d.cores-hostUsed);
                    // The engine quota is diagnostic only for total VPS capacity.
                    const cpuFree=hostFree;
                    history.push({core:cpu/100/users,hostCore:hostUsed/users,hostUsed,ram:d.memory/users,traffic:tx/users,tx,udp,cpuFree,memFree:d.memFree});
                    if(history.length>12)history.shift();
                }
                if(d.connected&&users&&d.cores&&Number.isFinite(d.memFree)&&d.series?.length){
                    const {recent}=profile(d);
                    if(recent.length>history.length&&recent.length>=3&&Number.isFinite(d.memory)&&!history.some(h=>h.udp>0))history.splice(0,history.length,...recent);
                }
                estimate(d);
            }
            box.replaceChildren(fragment);last=d;
        }catch{status.textContent='آمار زنده در دسترس نیست؛ صفحه را تازه کنید.';box.replaceChildren();document.getElementById('people-health')?.replaceChildren();trend.length=0;last=null;history.length=0;if(speed)estimate({connected:false});}
        finally{setTimeout(poll,5000);}
    }
    poll();
})();
<?php exit; }
$queues=[];$blockers=0;
foreach(MONITOR_QUEUES as $bucket=>$label){
    $queues[$bucket]=iterator_to_array($s->scan($bucket));
    if(in_array($bucket,['active','pion_active','pion_pending','pion_movies'],true))$blockers+=count($queues[$bucket]);
}
$timeLabel=static fn($v)=>$v?cl_day((int)$v)->format('Y/m/d H:i'):'—';
?>
<!doctype html><html lang="fa" dir="rtl"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>مانیتور کلاس‌ها</title><link rel="stylesheet" href="/portal.css?v=542">
<main class="panel"><header><strong><b>ب</b> مانیتور</strong><input class="rail-switch" id="rail-switch" type="checkbox" aria-label="منوی پرتال"><label class="rail-handle" for="rail-switch">☰ منوی پرتال</label><nav class="portal-rail"><a href="/">پنل مدیر</a><a href="/?app=room&amp;view=classes">کلاس‌ها</a><a href="/?app=room&amp;view=reports">حضور و غیاب</a><a href="/?app=room&amp;view=textbooks">کتاب‌های درسی</a><a href="/?app=room&amp;view=recordings">گروه‌ها و ضبط</a><a href="/?monitor=1">تازه‌سازی</a></nav></header>
<?php if(isset($_SESSION['monitorNotice'])): ?><p role="status"><?=cl_html($_SESSION['monitorNotice'])?></p><?php unset($_SESSION['monitorNotice']);endif ?>
<h2>وضعیت زندهٔ کلاس‌ها</h2><p id="pulse" role="status">در حال دریافت آمار…</p>
<section class="capacity" aria-labelledby="estimate-title">
<div><h2 id="estimate-title">تخمین ظرفیت</h2>
<div class="big-count"><bdi id="extra">—</bdi> دانش‌آموز در ظرفیت کل سرور</div>
<p id="estimate-note">منتظر دریافت آمار زنده…</p></div>
<div><div id="limits"></div>
<label for="port-speed">سرعت تضمینی خروجی سرور (مگابیت‌ بر ثانیه)</label>
<input type="number" min="0.1" step="any" id="port-speed" dir="ltr" placeholder="مثلاً 500">
<small>فقط در همین مرورگر ذخیره می‌شود. بدون این عدد، تخمین شبکه لحاظ نمی‌شود.</small></div>
<small>حداکثر ۱۲ نمونهٔ اخیر، با ۲۰٪ ذخیرهٔ منابع. عدد اصلی شامل حاضرین فعلی و برآورد ظرفیت کل سرور است؛ ردیف‌های «جای خالی» فقط ظرفیت اضافی را نشان می‌دهند. پردازنده از بار کل VPS، از جمله worker و سایر فرایندها، سنجیده می‌شود. ظرفیت بر اساس مصرف کاربران متصل تخمین زده می‌شود و سقف هر کلاس به عنوان محدودیت لحاظ نمی‌شود. تخمین منابع مجوز ورود نیست و با تغییر تعداد دوربین‌ها یا اشتراک صفحه تغییر می‌کند.</small>
</section>
<details open><summary>هزینهٔ فعالیت کاربران متصل</summary><div id="forecast"></div></details>
<div class="grid" id="health"></div>
<details><summary>کیفیت ارتباط هر کاربر · ۳۰ ثانیهٔ اخیر</summary>
<p>دریافت و ارسال از دید مرورگر کاربر است. افت هر نفر بیشترین افت مسیرهای اوست؛ میانگین کلاس بر اساس همین مقادیر است. خط تیره یعنی جهت مورد نظر اندازه‌گیری نشده است.</p>
<div style="overflow-x:auto"><table><thead><tr><th>کلاس</th><th>نام و نقش</th><th>رفت‌وبرگشت</th><th>افت دریافت</th><th>افت ارسال</th><th>بیشینه</th><th>وضعیت</th></tr></thead><tbody id="people-health"></tbody></table></div>
<small>هشدار از ۲٫۵٪ افت یا ۲۵۰ میلی‌ثانیه؛ ضعیف بالاتر از ۷٪ یا ۴۵۰ میلی‌ثانیه. نبود گزارش تازه به معنی خروج کاربر نیست. تاریخچهٔ پردازنده در حافظهٔ موتور نگهداری می‌شود.</small></details>
<small>هر ۵ ثانیه · تعداد میکروفون‌ها و تصویرها نشان‌دهندهٔ منابع متصل است، نه تعداد گویندگان. کیفیت از گزارش مرورگرها در ۳۰ ثانیهٔ اخیر است، نه معیار حضور. خط تیره یعنی داده در دسترس نیست. وضعیت ارسال نهایی پیام در پنل مدرسه است.</small>
<script defer src="/?monitor=1&amp;pulse=js"></script>
<h2>اتصال ربات‌ها</h2><a href="/?app=room&view=recordings">ثبت ربات و گروه یا تغییر تخصیص کلاس</a>
<div class="grid"><?php foreach(CL_REC_PROVIDERS as $provider=>$label):
$bot=cl_rec_bot($provider);$groups=$bot?cl_rec_inventory($s->db,$provider):[]; ?>
<section><strong><?=$label?></strong><p><?=$bot?'ربات ثبت شده · '.count($groups).' گروه':'ربات ثبت نشده'?></p>
<?php if($groups): ?><form method="post" action="/?monitor=1"><?=$token?><input type="hidden" name="provider" value="<?=$provider?>"><select name="chat" aria-label="گروه <?=$label?>">
<?php foreach($groups as $g): ?><option value="<?=cl_html((string)$g['chat_id'])?>"><?=cl_html($g['title'])?></option><?php endforeach ?></select><button name="op" value="probe">بررسی دسترسی بدون ارسال</button></form><?php endif ?></section>
<?php endforeach ?></div>
<h1><?=$blockers?'موانع به‌روزرسانی: '.$blockers:'صف‌های مانع به‌روزرسانی خالی‌اند'?></h1>
<small>آخرین بررسی: <?=$timeLabel(time())?> تهران · کلاس باز به معنی حضور قطعی کاربر نیست.</small>
<?php foreach(MONITOR_QUEUES as $bucket=>$label): $rows=$queues[$bucket]; ?>
<h2><?=cl_html($label)?> · <?=count($rows)?></h2>
<?php if(!$rows)continue; ?><div class="grid">
<?php foreach($rows as $key=>$raw): $key=(string)$key;$r=monitorRow($s,$bucket,$key);if(!$r)continue;
$lesson=isset($r['id'])?$s->get('lesson',$r['id']):null;
$progress=$bucket==='pion_movies'?$s->get('movie-progress',$key):null;
if (($progress['label']??'')==='در حال ساخت فیلم' && ($progress['at']??0)<time()-45) $progress['label']='پردازشگر بیش از ۴۵ ثانیه وضعیت ساخت را گزارش نکرده است';
$status=match($bucket){
'pion_active'=>($r['end']<=time()?'زمان پایان گذشته':'باز').(isset($r['movie'])?' · ضبط فعال':''),
'active'=>!empty($r['orphan'])?'نشانگر بدون جلسه':($r['phase']??'باز'),
'pion_pending'=>'گزارش ثبت نشده',
'pion_movies'=>($r['expires']<=time()?'منقضی':($r['after']>time()?'در انتظار زمان مجاز':($progress['label']??'منتظر پردازش'))),
default=>$r['state']??'در انتظار'}; ?>
<section class="card"><strong><?=cl_html(($r['class_name']??$lesson['class_name']??('کلاس '.($r['class']??$r['class_id']??$key))).' · '.($r['subject']??$lesson['subject']??''))?></strong>
<p><?=cl_html($status)?> · <?=cl_html($r['teacher_name']??$lesson['teacher_name']??'')?></p>
<?php foreach(['start'=>'شروع','end'=>'پایان برنامه','ended'=>'پایان','after'=>'زودترین زمان مجاز ساخت','not_before'=>'ساخت از','expires'=>'انقضا'] as $field=>$caption)if(isset($r[$field])): ?><p><?=$caption?>: <bdi><?=$timeLabel($r[$field])?></bdi></p><?php endif ?>
<?php if(isset($progress['at'])): ?><p>آخرین وضعیت: <bdi><?=$timeLabel($progress['at'])?></bdi> · <bdi><?=cl_html((string)$key)?></bdi></p><?php endif ?>
<?php if(isset($r['target']['title'])): ?><p>گروه: <?=cl_html($r['target']['title'])?></p><?php endif ?>
<small><?=cl_html($bucket)?> · <?=cl_html($key)?></small>
<?php foreach(monitorActions($bucket,$r) as $op=>$text): ?>
<details><summary><?=cl_html($text)?></summary><form method="post" action="/?monitor=1"><?=$token?>
<?php foreach(['bucket'=>$bucket,'item'=>$key,'op'=>$op,'stamp'=>monitorStamp($bucket,$key,$r)] as $k=>$v): ?><input type="hidden" name="<?=$k?>" value="<?=cl_html($v)?>"><?php endforeach ?>
<p><?=$op==='remove'?'این کار خودکار ادامه نمی‌یابد. حذف گزارش ثبت‌نشده می‌تواند مانع ثبت حضور و ساخت فیلم شود. فایل‌های دیسک پاک نمی‌شوند.':'عملیات روی همین جلسه اعمال می‌شود.'?></p>
<button name="confirm" value="yes">تأیید: <?=cl_html($text)?></button></form></details><?php endforeach ?></section><?php endforeach ?></div><?php endforeach ?>
<h2 id="movie-results">آخرین نتایج فیلم</h2>
<?php
// Sort only timestamps; retain diagnostics and destination details for this page only.
$receipts=[];
foreach($s->scan('pion_receipts') as $epoch=>$row) $receipts[$epoch]=$row['at'];
arsort($receipts,SORT_NUMERIC);
$total=count($receipts);
$perPage=5;
$pageCount=max(1,(int)ceil($total/$perPage));
$moviePage=min($pageCount,max(1,(int)($_GET['moviePage']??1)));
$offset=($moviePage-1)*$perPage;
$pageUrl=static fn(int $n)=>cl_html('/?monitor=1&moviePage='.$n.'#movie-results');
if(!$total) echo '<p>هنوز نتیجه‌ای ثبت نشده است.</p>';
$visibleReceipts=array_slice($receipts,$offset,$perPage,true);
$destinations=[];
if ($visibleReceipts) foreach($s->scan('pion_bell') as $bell) {
    if(isset($bell['movie']['target'],$visibleReceipts[$bell['epoch']])) $destinations[$bell['epoch']]=$bell['movie']['target'];
}
foreach($visibleReceipts as $epoch=>$at):
$epoch=(string)$epoch;
$result=$s->get('pion_receipts',$epoch);
if(!$result) continue;
$labels=['accepted'=>'ارسال تأیید شد','uncertain'=>'رسید ارسال دریافت نشد','queued'=>'در صف ارسال مجدد','retry'=>'خطای موقت','rejected'=>'رد درخواست','size'=>'حجم نامعتبر','missing'=>'فایل فیلم پیدا نشد']; ?>
<?php $dest=$destinations[$epoch]??[]; ?>
<section class="movie-result"><strong><?=cl_html(CL_REC_PROVIDERS[$dest['provider']??'']??'—')?> · <?=cl_html($dest['title']??'')?></strong>
<bdi><?=cl_html($result['diagnostic']??'')?></bdi><p><?=$timeLabel($result['at'])?> · <?=cl_html($labels[$result['status']]??$result['status'])?> · <?=cl_html($epoch)?></p>
<?php if(monitorActions('pion_receipts',$result)): ?>
<details><summary>ارسال مجدد فیلم</summary><form method="post" action="/?monitor=1"><?=$token?>
<input type="hidden" name="bucket" value="pion_receipts"><input type="hidden" name="item" value="<?=cl_html($epoch)?>">
<input type="hidden" name="op" value="resend"><input type="hidden" name="stamp" value="<?=monitorStamp('pion_receipts',$epoch,$result)?>">
<p>گروه را بررسی کنید. اگر پیام قبلاً رسیده باشد، ارسال دوباره آن را تکرار می‌کند.</p>
<?php if(in_array($dest['provider']??'', ['telegram','bale','rubika'],true)): ?><label><input type="checkbox" name="document" value="yes"> ارسال MP4 به صورت فایل به جای ویدیو</label><?php endif ?>
<button name="confirm" value="yes">بررسی کردم؛ دوباره به همان گروه بفرست</button></form></details>
<?php endif ?></section><?php endforeach ?>
<?php if ($total): ?>
<footer class="report-pages">
<span>نمایش <?=$offset+1?> تا <?=min($offset+$perPage,$total)?> از <?=$total?> مورد</span>
<?php if ($pageCount>1): ?><div role="navigation" aria-label="صفحه‌های گزارش ضبط">
<?php if ($moviePage>1): ?><a rel="prev" href="<?=$pageUrl($moviePage-1)?>">قبلی</a><?php endif ?>
<?php for($n=1;$n<=$pageCount;$n++):
    if($n!==1 && $n!==$pageCount && abs($n-$moviePage)>1){
        if(abs($n-$moviePage)===2) echo '<span>…</span>';
        continue;
    } ?>
<a href="<?=$pageUrl($n)?>" <?=$n===$moviePage?'aria-current="page"':''?>><?=$n?></a>
<?php endfor ?>
<?php if ($moviePage<$pageCount): ?><a rel="next" href="<?=$pageUrl($moviePage+1)?>">بعدی</a><?php endif ?>
</div><?php endif ?></footer><?php endif ?>
</main></html>
