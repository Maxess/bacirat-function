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
            // The class engine is only one part of VPS load. Price the current
            // load from every process on the host (including the worker and
            // unrelated services); the engine quota remains diagnostic only.
            const hostUsed=d.cores>0?Math.max(0,Math.min(d.cores,d.cores*(1-(b.Idle-a.Idle)/ticks))):NaN;
            const hostFree=Number.isFinite(hostUsed)?Math.max(0,.8*d.cores-hostUsed):NaN;
            recent.push({core:core/users,hostCore:hostUsed/users,hostUsed,ram:b.Memory/users,traffic:tx/users,tx,udp:b.UDP-a.UDP,
                // Total server capacity is bounded by whole-VPS CPU, not by
                // the class engine's cgroup quota or by class seat limits.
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
        // Older in-memory samples may predate the host measurement. Use the
        // available host samples, falling back to the engine-only baseline
        // rather than turning the estimate into NaN during an upgrade.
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
                // Resource rows show total supported students; the internal
                // value stays additional so the existing scenario math and
                // limiting-resource ordering remain unchanged.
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
            if(d.adaptive&&d.adaptive.state==='RED')alerts.push('کنترلر ظرفیت: قرمز — فشار بحرانی');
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
            if(d.adaptive){
                const a=d.adaptive;
                const zh={GREEN:'سبز',YELLOW:'زرد',RED:'قرمز'};
                const md={off:'خاموش',shadow:'سایه',enforce:'اجرا'};
                const lines=['حالت: '+(zh[a.state]||a.state)+' · مدت در این حالت: '+fmt(a.duration,'ثانیه')+' · کنترلر: '+(md[a.mode]||a.mode)];
                if(a.reasons&&a.reasons.length)lines.push('علت: '+a.reasons.join(' · '));
                lines.push('اقدام فعال: '+(a.gates?'محدودیت ویدیوی دانش‌آموز (ماسک '+a.gates+')':'بدون محدودیت'));
                if(a.backlog)lines.push('صف ساخت فیلم: '+fmt(a.backlog.working)+' در حال ساخت · '+fmt(a.backlog.queued)+' در انتظار');
                if(a.history&&a.history.length){const t=a.history[a.history.length-1];
                    lines.push('آخرین تغییر حالت: '+(zh[t.From]||t.From)+' → '+(zh[t.To]||t.To));}
                if(a.decisions&&a.decisions.length){const d2=a.decisions[a.decisions.length-1];
                    lines.push('آخرین تصمیم: '+d2.kind+' · '+d2.verdict+' — '+d2.reason);}
                lines.push('ظرفیت‌های نمایش‌داده‌شده پیش‌بینی‌شده‌اند، نه سقف اثبات‌شده.');
                card('کنترلر ظرفیت · '+(zh[a.state]||a.state),...lines);
            }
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
                    const hostUsed=Math.max(0,Math.min(d.cores,d.cores*(1-delta('idle')/delta('total'))));
                    const hostFree=Math.max(0,.8*d.cores-hostUsed);
                    // The headline is total VPS capacity. The engine quota is
                    // diagnostic only; it must not cap the whole server.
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
