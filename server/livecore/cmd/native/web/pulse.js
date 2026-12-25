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
            if(dt<4||dt>7||key!==a.X.join()||ticks<=0||b.Idle<a.Idle||b.CPU<a.CPU||b.TX<a.TX||b.UDP<a.UDP||(a.UDPSendErrors>=0&&b.UDPSendErrors>=0&&b.UDPSendErrors<a.UDPSendErrors)||(a.SocketDrops>=0&&b.SocketDrops>=0&&b.SocketDrops<a.SocketDrops)||d.at-b.At>1800){recent.length=0;continue;}
            const core=(b.CPU-a.CPU)/1e6/dt,tx=(b.TX-a.TX)*8e-6/dt;
            if(!a.Degraded&&!b.Degraded&&a.UDP===b.UDP&&a.UDPSendErrors===b.UDPSendErrors&&a.SocketDrops===b.SocketDrops){
                if(!groups.has(key))groups.set(key,{x:b.X,n:0,sum:[0,0,0]});
                const g=groups.get(key);g.n++;g.sum[0]+=core;g.sum[1]+=b.Memory/2**20;g.sum[2]+=tx;
            }
            if(key!==x.join()||d.at-b.At>61){recent.length=0;continue;}
            const users=x[1]||1;
            recent.push({core:core/users,ram:b.Memory/users,traffic:tx/users,tx,udp:b.UDP-a.UDP,
                socketUdp:a.SocketDrops>=0&&b.SocketDrops>=0?b.SocketDrops-a.SocketDrops:0,
                udpSend:a.UDPSendErrors>=0&&b.UDPSendErrors>=0?b.UDPSendErrors-a.UDPSendErrors:NaN,
                cpuFree:Math.min(.8*d.cpuLimit-core,d.cores*(((b.Idle-a.Idle)-(b.Steal-a.Steal))/ticks-.2)),memFree:d.memFree});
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
    function scenarios(d,model,cap,known,mbps,available,tx,drops){
        const panel=document.getElementById('forecast');if(!panel)return;
        const {base,costs,x}=model;
        const line=text=>{const p=document.createElement('p');p.textContent=text;panel.append(p);};
        const measured=costs.every(c=>c&&c[0]>0&&c[1]>0)&&base;
        const fair=!model.warning&&!model.weak&&!model.telemetryMissing&&measured&&history.length>=10&&x[1]>=10&&known&&!drops;
        const margin=fair ? .2 : .5;
        if(model.weak&&!model.reference){line('به علت کیفیت نامناسب یا گزارش ناقص و نبود مرجع سالم، پیش‌بینی کلاس و بازهٔ ظرفیت فعلاً معتبر نیست.');return;}
        line('بازهٔ برنامه‌ریزی: '+fmt(Math.floor(cap*(1-margin)))+' تا '+fmt(cap,'نفر')+' · اطمینان '+(fair?'متوسط':'کم')+' · حاشیهٔ احتیاط '+fmt(margin*100,'%')+'، نه فاصلهٔ اطمینان آماری');
        const show=c=>c?[(c[0]>0?fmt(c[0]*100,'% هسته'):'نامشخص'),(c[1]>0?fmt(c[1],'MiB'):'نامشخص')].join(' · '):'کالیبره‌نشده';
        line('پایهٔ موتور بدون کلاس: '+show(base));
        ['اتاق','شنونده','میکروفون','دوربین','اشتراک صفحه','ضبط زنده'].forEach((label,i)=>line(label+': '+show(costs[i])));
        const budget=[available('cpuFree'),available('memFree')/2**20,known?mbps*.8-tx:Infinity];
        function count(weights){
            // Until matched activity samples exist, retain observed full-load
            // per-person expense as a floor for the entire room.
            const floor=weights[1],unit=[Math.max(.0025,...history.map(h=>h.core)),Math.max(3,...history.map(h=>h.ram/2**20)),Math.max(.45,...history.map(h=>h.traffic))];
            const limits=budget.map((v,k)=>{
                const load=weights.reduce((n,w,i)=>n+w*Math.max(0,costs[i]?.[k]||0),0);
                return v/Math.max(unit[k]*floor,load);
            });
            return drops?0:Math.max(0,Math.floor(Math.min(cap/floor,...limits)));
        }
        line('کلاس جدید با ۲۹ دانش‌آموز، یک مدرس، یک میکروفون، یک دوربین و یک صفحه:');
        for(const rec of [0,1]){
            const weights=[1,30,1,1,1,rec];
            if(rec&&!(costs[5]?.[0]>0&&costs[5]?.[1]>0)){
                line('با ضبط: نامعلوم؛ هزینهٔ ضبط هنوز مستقل اندازه‌گیری نشده است.');continue;
            }
            const ready=weights.every((w,i)=>!w||costs[i]?.[0]>0&&costs[i]?.[1]>0);
            line((rec?'با ضبط: ':'بدون ضبط: ')+fmt(count(weights),'کلاس')+(ready?'':' · تقریبی بر پایهٔ بار فعلی؛ هزینه‌های نامعلوم ممکن است ظرفیت را کاهش دهند'));
        }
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
        model.weak=warnings>1||d.rooms.some(r=>r.Poor||r.Stalls);
        model.telemetryMissing=d.rooms.some(r=>r.Samples<(r.QualityExpected??r.Online)||r.LossSamples<(r.QualityExpected??r.Online)||r.MediaReports<(r.MediaExpected??r.Online));
        const ref=model.reference?.n>=6?model.reference:null;
        const mean=k=>history.reduce((a,v)=>a+v[k],0)/history.length;
        const latest=history.at(-1);
        const available=(k)=>Math.min(latest[k],mean(k));
        const limits=[];
        function limit(label,n,resource=true){
            const item=document.createElement('div'),number=document.createElement('bdi');
            item.textContent=label;
            if(Number.isFinite(n)){
                n=Math.max(0,Math.floor(n+1e-9));if(resource)limits.push({label,n});
                number.textContent=fmt(n,'نفر');
            }else number.textContent='نامشخص';
            item.append(number);list.append(item);
        }
        // Keep the observed per-user floor until attribution has been validated at scale.
        const marginal=k=>model.costs.reduce((n,c,i)=>n+Math.max(0,c?.[k]||0)*model.x[i]/users,0);
        limit('پردازنده',available('cpuFree')/Math.max(.0025,mean('core'),marginal(0)));
        limit('حافظه',available('memFree')/Math.max(3*2**20,mean('ram'),marginal(1)*2**20));
        const mbps=Number(speed.value);
        const known=mbps>0&&Number.isFinite(mbps)&&Number.isFinite(mean('traffic'));
        limit('خروجی شبکه',known?(mbps*.8-Math.max(latest.tx,mean('tx')))/Math.max(.45,mean('traffic'),marginal(2)):NaN);
        limit('جای خالی کلاس‌های باز (اطلاعاتی)',d.rooms.reduce((a,r)=>a+Math.max(0,d.seatLimit-r.Online),0),false);
        if(limits.length<(known?3:2)){note.textContent='دادهٔ کافی از پردازنده یا حافظهٔ سرور در دسترس نیست.';return;}
        const lowest=limits.sort((a,b)=>a.n-b.n)[0];
        const drops=history.some(v=>v.udp>0||v.socketUdp>0||v.udpSend>0);
        const instant=drops?0:lowest.n;
        // Reserve what current participants would consume again after recovery.
        const restored=k=>ref.sum[k]/ref.n;
        // Charge only upward deviations from measured healthy media per
        // identical mix. A broken stream must never make users cheaper.
        const current=d.rooms.reduce((v,r)=>[v[0]+r.Audio+r.Video,v[1]+r.Frames,v[2]+r.Subscriptions],[0,0,0]);
        const pressure=!model.telemetryMissing?(ref?.traffic?.reduce((sum,v,i)=>sum+(v>0&&Number.isFinite(current[i])?Math.max(0,current[i]/v-1):0),0)/3||0):0;
        const cpuCost=ref?restored(0)*(1+pressure):0;
        const normal=ref?Math.max(0,Math.floor(Math.min(
            (available('cpuFree')-Math.max(0,cpuCost-mean('core')*users))/Math.max(.0025,cpuCost/users),
            (available('memFree')/2**20-Math.max(0,restored(1)-mean('ram')*users/2**20))/Math.max(3,restored(1)/users),
            known?(mbps*.8-Math.max(latest.tx,mean('tx'),restored(2)))/Math.max(.45,restored(2)/users):Infinity
        ))):NaN;
        const planned=ref?Math.min(instant,normal):instant;
        limit('لحظه‌ای (منابع)',instant,false);
        limit('کیفیت عادی'+(ref?.at?' · '+fmt(Math.floor((d.at-ref.at)/60),'دقیقه قبل'):''),normal,false);
        if(!model.weak||ref)limit('محافظه‌کارانه',Math.floor(planned*.5),false);
        value.textContent=fmt(planned);
        scenarios(d,model,planned,known,mbps,available,Math.max(latest.tx,mean('tx')),drops);
        note.textContent=(model.warning&&!model.weak?'هشدار منفرد؛ برآورد اولیه با اطمینان کم. ':'')+(model.telemetryMissing?'گزارش رسانهٔ برخی مرورگرها ناقص است؛ سلامت مسیر کاربران جداگانه نامشخص است. ':'')+(pressure>0?'ذخیرهٔ اضافه برای نرخ بسته، فریم و اشتراک: '+fmt(pressure*100,'%')+' · ':'')+(model.weak?(ref?'کیفیت ارتباط ضعیف؛ برآورد با احتیاط. ':'کیفیت ارتباط ضعیف؛ فقط برآورد لحظه‌ای، نه مجوز پذیرش. '):'')+(drops?'افت UDP دیده شد؛ فعلاً ورود بیشتر توصیه نمی‌شود.':'عامل محدودکننده: '+lowest.label+' · میانگین '+fmt(history.length)+' نمونه از '+fmt(users)+' کاربر متصل.')+
            (known?'':' سقف شبکه محاسبه نشده است.')+' این برآورد برای کل سرور با الگوی مصرف فعلی است.'+(users<5?' نمونهٔ کم؛ هزینهٔ ثابت کلاس و ضبط بین تعداد کمی تقسیم شده است.':'');
    }
    async function poll(){
        try{
            if(document.hidden)return;
            const res=await fetch('/admin/pulse',{cache:'no-store',signal:AbortSignal.timeout(4000)});
            if(res.redirected||res.status===401||res.status===403){location.replace('/');return;}if(!res.ok)throw Error();
            const d=await res.json();
            if(!d.connected)throw Error('partial');
            const stuck=d.stuck||{};
            document.querySelector('#queues').textContent=`${fmt(Object.keys(d.active).length)} زنگ باز · ${fmt(Object.keys(stuck).length)} کلاس مهلت‌گذشته نیاز به توقف · ${fmt(d.movies)} فیلم در صف یا ضبط · ${fmt(d.failed)} ساخت ناموفق · ${fmt(d.review)} ارسال نیازمند بررسی · ${fmt(d.notices)} گزارش ارسال‌نشده`;
            const sessions=document.querySelector('#sessions');
            const frame=JSON.stringify([d.active,stuck]);
            if(sessions.dataset.ids!==frame){
                sessions.dataset.ids=frame; sessions.replaceChildren();
                for(const [epoch,name] of Object.entries(d.active)){
                    const form=document.getElementById('close-form').content.cloneNode(true);
                    form.querySelector('bdi').textContent=name;
                    form.querySelector('[name=epoch]').value=epoch;
                    sessions.append(form);
                }
                for(const [epoch,name] of Object.entries(stuck)){
                    const form=document.getElementById('close-form').content.cloneNode(true);
                    form.querySelector('bdi').textContent=name+' · مهلت گذشته';
                    form.querySelector('[name=epoch]').value=epoch;
                    sessions.append(form);
                }
            }
            let dt=d.at-last?.at;
            const prior=d.series?.findLast(p=>d.at-p.At>=4&&d.at-p.At<=10);
            const fallback=(!(dt>0&&dt<20)||d.cpu<last?.cpu)&&prior;
            const before=fallback?{cpu:prior.CPU,total:prior.Total,idle:prior.Idle,iowait:prior.IOWait,tx:prior.TX,udp:prior.UDP,udpSendErrors:prior.UDPSendErrors,socketDrops:prior.SocketDrops,rx:prior.RX,steal:prior.Steal}:last;
            if(fallback)dt=d.at-prior.At;
            const delta=k=>dt>0&&dt<20&&before[k]!=null&&d[k]!=null&&d[k]>=before[k]&&(k!=='socketDrops'||before[k]>=0&&d[k]>=0)&&(k!=='udpSendErrors'||before[k]>=0&&d[k]>=0)?d[k]-before[k]:NaN;
            const cpu=delta('cpu')/dt/10000,udp=delta('udp'),udpSend=delta('udpSendErrors'),socketUdp=delta('socketDrops');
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
            if(udp>0||udpSend>0||socketUdp>0)alerts.push('خطای ارسال/دریافت UDP');
            if(d.disk!=null&&d.disk<5*2**30)alerts.push('کمبود فضای ضبط');
            if(d.rooms.some(r=>r.Warning))alerts.push('هشدار کیفیت ارتباط');
            if(d.rooms.some(r=>r.Poor))alerts.push('ارتباط ضعیف در کلاس');
            status.textContent=new Date().toLocaleTimeString('fa-IR',{hour:'2-digit',minute:'2-digit'})+' · '+(alerts.join(' · ')||'دریافت آمار');
            status.style.color=alerts.length?'#9c3540':'';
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
            card('شبکهٔ میزبان','ورودی: '+fmt(delta('rx')*8e-6/dt,'Mbps')+' · خروجی: '+fmt(delta('tx')*8e-6/dt,'Mbps'),'خطای دریافت UDP: '+fmt(udp)+' · خطای ارسال UDP: '+fmt(udpSend)+' · افت صف سوکت: '+fmt(socketUdp),'سقف بافر کرنل: ارسال '+fmt(d.wmemMax/1024,'KiB')+' · دریافت '+fmt(d.rmemMax/1024,'KiB'));
            card('فضای آزاد ضبط: '+fmt((d.disk??NaN)/2**30,'GiB'),'فیلم در صف: '+fmt(d.movies),'در حال ساخت: '+fmt(d.encoding),'ساخت ناموفق: '+fmt(d.failed),'گزارش در انتظار مدرسه: '+fmt(d.notices));
            for(const r of d.rooms){
                const lines=[
                    'متصل: '+fmt(r.Online)+' · میکروفون: '+fmt(r.Mics)+' · دوربین: '+fmt(r.Cameras)+' · صفحه: '+fmt(r.Screens),
                    'گزارش کیفیت: '+fmt(r.Samples)+'/'+fmt(r.QualityExpected??r.Online)+' · گزارش رسانه: '+fmt(r.MediaReports)+'/'+fmt(r.MediaExpected??r.Online),
                    'هشدار: '+fmt(r.Warning)+' · ضعیف: '+fmt(r.Poor),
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
            const hostBusy=100*(1-(delta('idle')+delta('steal'))/host);
            const ioWait=100*delta('iowait')/host;
            card('پردازندهٔ میزبان','CPU مشغول: '+fmt(hostBusy,'%')+' · انتظار دیسک (I/O wait): '+fmt(ioWait,'%'),
                'زمان ربوده‌شده (Steal): '+fmt(steal,'%')+' · خارج از موتور: '+fmt(Math.max(0,hostBusy-cpu/d.cores),'% کل VPS'),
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
                        const row=document.createElement('tr');row.style.color='#9c3540';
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
                        row.style.color=bad?'#9c3540':warn?'#89510d':'#126356';rows.append(row);
                    }
                }
                people.replaceChildren(rows);
            }
            if(speed){
                const users=total('Online'),tx=delta('tx')*8e-6/dt;
                if(!d.connected||!last?.connected||shape(d)!==shape(last)||!users||!(dt>0&&dt<20)||!Number.isFinite(cpu)||!Number.isFinite(d.memory)||
                    !Number.isFinite(d.memFree)||!(delta('total')>0)||!Number.isFinite(delta('idle'))||!d.cores) history.length=0;
                else{
                    const cpuFree=Math.min(.8*d.cpuLimit-cpu/100,d.cores*((delta('idle')-delta('steal'))/delta('total')-.2));
                    history.push({core:cpu/100/users,ram:d.memory/users,traffic:tx/users,tx,udp,udpSend,socketUdp,cpuFree,memFree:d.memFree});
                    if(history.length>12)history.shift();
                }
                if(d.connected&&users&&d.cores&&Number.isFinite(d.memFree)&&d.series?.length){
                    const {recent}=profile(d);
                    if(recent.length>history.length&&recent.length>=3&&Number.isFinite(d.memory)&&!history.some(h=>h.udp>0||h.udpSend>0||h.socketUdp>0))history.splice(0,history.length,...recent);
                }
                estimate(d);
            }
            box.replaceChildren(fragment);last=d;
        }catch{status.textContent='آمار زنده در دسترس نیست؛ صفحه را تازه کنید.';box.replaceChildren();document.getElementById('people-health')?.replaceChildren();trend.length=0;last=null;history.length=0;if(speed)estimate({connected:false});}
        finally{setTimeout(poll,5000);}
    }
    poll();
})();
