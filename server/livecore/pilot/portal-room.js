// Appended to the ES module in the isolated overlay only.
const el=id=>document.getElementById(id), root=el('classroom');
const identity=root.dataset.identity, staff=root.dataset.moderator==='yes';
const controls=[['mic','microphone',1],['camera','camera',2],['screen','screen-toggle',4]];
const local=new Map(), tiles=new Map(), pages=new Map();
let ready=false,page=0,points=[],rights=0,closed=false;
const info=text=>{el('notice').hidden=!text;el('notice').textContent=text;};
const send=cmd=>{if(ready&&room.ws?.readyState===1)room.ws.send(JSON.stringify(cmd));};
const button=(text,click)=>{const b=document.createElement('button');b.type='button';b.textContent=text;b.onclick=click;return b;};
function display(m,name,track) {
    const key=JSON.stringify([m.User,name]);
    tiles.get(key)?.remove();tiles.delete(key);
    if(track){
        const node=document.createElement(track.kind);
        node.autoplay=true;node.playsInline=true;node.muted=track.kind==='video';
        node.srcObject=new MediaStream([track]);
        const box=track.kind==='audio'?el('audio-tracks'):name==='screen'?el('screen-panel'):el('camera-strip');
        const tile=track.kind==='audio'?node:document.createElement('figure');
        if(tile!==node){tile.append(node);tile.title=m.User;}
        tiles.set(key,tile);box.append(tile);
        node.play().catch(()=>{el('play-class-audio').hidden=false;});
    }
    el('camera-strip').hidden=!el('camera-strip').children.length;
    el('screen-panel').hidden=!el('screen-panel').querySelector('figure');
}
function stop(source){
    const entry=local.get(source);if(!entry)return;
    local.delete(source);for(const cancel of entry.stops)cancel();
    entry.stream?.getTracks().forEach(t=>t.stop());
    display({User:identity},source,null);
    el(entry.id).setAttribute('aria-pressed','false');
}
async function toggle(source,id,bit){
    if(local.has(source))return stop(source);
    if(!ready||!(rights&bit))return;
    const entry={id,stops:[]};local.set(source,entry);
    try{
        const stream=source==='screen'?await navigator.mediaDevices.getDisplayMedia({video:true,audio:true}):
            await navigator.mediaDevices.getUserMedia(source==='mic'?{audio:true}:{video:{width:{ideal:480},frameRate:{ideal:15}}});
        if(closed||local.get(source)!==entry||!(rights&bit)){stream.getTracks().forEach(t=>t.stop());return;}
        entry.stream=stream;
        for(const t of stream.getTracks()){
            const kind=source==='screen'&&t.kind==='audio'?'screenAudio':source;
            entry.stops.push(room.media.maintain(kind,t));
            if(kind==='camera'&&staff&&!navigator.connection?.saveData&&t.getSettings().width>=360)
                entry.stops.push(room.media.maintain('cameraLow',t));
            if(kind!=='screenAudio')t.onended=()=>{if(local.get(source)===entry)stop(source);};
            if(t.kind==='video')display({User:identity},source,t);
        }
        el(id).setAttribute('aria-pressed','true');
    }catch{if(local.get(source)===entry){stop(source);info('دسترسی به دستگاه فراهم نشد.');}}
}
function roster(){
    rights=room.people.get(identity)?.Rights||0;
    el('board-scroll').dataset.ink=rights&8?'yes':'no';pens.hidden=!(rights&8);
    if(!(rights&8)&&points.length){points=[];paint();}
    for(const [name,id,bit] of controls){
        if(!(rights&bit))stop(name);
        el(id).hidden=false;el(id).disabled=!(rights&bit);
    }
    el('people-count').textContent=room.people.size.toLocaleString('fa-IR');
    el('people').replaceChildren();
    for(const m of room.people.values()){
        const item=document.createElement('li');item.textContent=m.User;
        if(staff&&!m.Staff)for(const [label,bit] of [['صدا',1],['تصویر',2],['صفحه',4],['قلم',8]]){
            const b=button((m.Rights&bit?'قطع ':'اجازهٔ ')+label,()=>send({Op:'grant',User:m.User,SID:m.SID,Rights:m.Rights^bit}));
            item.append(b);
        }
        el('people').append(item);
    }
}
function chat(user,text){
    const li=document.createElement('li');li.textContent=`${user}: ${text}`;
    const log=el('chat-log');log.prepend(li);if(log.children.length>120)log.lastChild.remove();el('chat-empty').hidden=true;
}
const canvas=el('board-ink'),ctx=canvas.getContext('2d');canvas.width=1280;canvas.height=800;
const expand=el('board-expand');
const bar=root.querySelector('.board-toolbar'),label=document.createElement('span');bar.replaceChildren(label);
let book='',ink=0,pdfTask,rendering,serial=0,teaching=false;
const pageKey=(b,n)=>`${b}:${n}`;
const currentPage=()=>({Book:book,Number:page});
const paper=el('board-paper');paper.width=canvas.width;paper.height=canvas.height;
let visible=false,rendered=false,lastWatch;
const viewportObserver=new IntersectionObserver(([entry])=>{
    visible=entry.isIntersecting&&entry.intersectionRatio>0;watch();
},{threshold:[0,0.01]});
viewportObserver.observe(canvas);
async function loadPDF(){
    if(!pdfTask) pdfTask=(async()=>{
        const response=await fetch(root.dataset.api,{method:'POST',headers:{'Content-Type':'application/json','X-Classroom-CSRF':root.dataset.csrf},
            body:JSON.stringify({action:'pion-document',class:Number(root.dataset.class),epoch}),signal:AbortSignal.timeout(30000)});
        if(!response.ok||!response.headers.get('content-type')?.startsWith('application/pdf'))throw Error('unavailable');
        const url=p=>new URL(p,document.baseURI).href;
        const pdf=await import(url(root.dataset.pdf));pdf.GlobalWorkerOptions.workerSrc=url(root.dataset.pdfWorker);
        const prefix=url(root.dataset.pdfData);
        return pdf.getDocument({data:new Uint8Array(await response.arrayBuffer()),cMapUrl:prefix+'cmaps/',cMapPacked:true,
            standardFontDataUrl:prefix+'standard_fonts/',wasmUrl:prefix+'wasm/',iccUrl:prefix+'iccs/',useWorkerFetch:true,
            enableXfa:false,isEvalSupported:false,maxImageSize:24000000,canvasMaxAreaInBytes:24000000}).promise;
    })().catch(e=>{pdfTask=null;throw e;});
    return pdfTask;
}
async function background(){
    const turn=++serial;rendering?.cancel();el('board-stage').classList.remove('has-document');
    rendered=book!=='official';watch();
    if(rendered)return;
    try{
        const pdf=await loadPDF();if(turn!==serial)return;
        const p=await pdf.getPage(page);if(turn!==serial)return;
        const size=p.getViewport({scale:1});const scale=Math.min(1280/size.width,800/size.height);
        const viewport=p.getViewport({scale,offsetX:(1280-size.width*scale)/2,offsetY:(800-size.height*scale)/2});
        rendering=p.render({canvasContext:paper.getContext('2d'),viewport});await rendering.promise;
        if(turn===serial){el('board-stage').classList.add('has-document');rendered=true;watch();}
    }catch{if(turn===serial)info('کتاب محلی این درس در دسترس نیست.');}
}
async function flip(n,b=book){
    if(b==='official'){
        try{const pdf=await loadPDF();if(n<1||n>pdf.numPages)return;}catch{info('کتاب این درس در حافظهٔ محلی نیست.');return;}
    }else b=n?'notes':'';
    if(n>=0&&n<=4096)send({Op:'page',Page:{Book:b,Number:n}});
}
const teach=button('تدریس روی تخته',()=>send({Op:'teach',Enabled:!teaching}));
function boardState(on){teaching=!!on;teach.textContent=teaching?'پایان تدریس تخته':'تدریس روی تخته';teach.setAttribute('aria-pressed',String(teaching));}
if(staff)bar.append(button('قبلی',()=>flip(page-1)),button('بعدی',()=>flip(page+1)),button('پاک‌کردن',()=>send({Op:'clear'})),
    button('بازگشت قلم',()=>send({Op:'undo'})),button('کتاب درس',()=>flip(1,'official')),button('تخته',()=>flip(0,'')),teach);
const colors=['#168e85','#2272dc','#db3b52','#25283a','#f5be21','#ffffff'];
const pens=document.createElement('select');pens.setAttribute('aria-label','نوع قلم');
['سبز','آبی','قرمز','مشکی','برجسته‌ساز','پاک‌کن'].forEach((name,i)=>pens.add(new Option(name,i)));
pens.onchange=()=>ink=Number(pens.value);bar.append(pens,expand);
expand.onclick=()=>expand.setAttribute('aria-pressed',String(el('board').classList.toggle('expanded')));
document.addEventListener('keydown',e=>{if(e.key==='Escape'&&el('board').classList.contains('expanded'))expand.click();});
const fitBoard=new ResizeObserver(([{contentRect:r}])=>{
    const w=Math.min(r.width,r.height*1.6);
    if(w>0){
        el('board-bed').style.width=w+'px';el('board-bed').style.height=(w/1.6)+'px';
        el('board-stage').style.width='100%';
    }
});
fitBoard.observe(el('board-scroll'));
function stroke(line,style=0){
    ctx.save();ctx.strokeStyle=colors[style];ctx.lineWidth=style===5?30:style===4?18:4;ctx.lineCap='round';
    if(style===5)ctx.globalCompositeOperation='destination-out';if(style===4)ctx.globalAlpha=0.3;
    ctx.beginPath();for(const p of line)ctx.lineTo(p.X*1280/65535,p.Y*800/65535);ctx.stroke();ctx.restore();
}
function paint(){
    label.textContent=(book==='official'?'کتاب • ':'تخته • ')+(book==='official'?page:page+1).toLocaleString('fa-IR');ctx.clearRect(0,0,1280,800);
    for(const line of pages.get(pageKey(book,page))||[])stroke(line.Points,line.Ink);
}
function draw(e){
    const r=canvas.getBoundingClientRect(),unit=n=>Math.round(65535*Math.max(0,Math.min(n,1)));
    points.push({X:unit((e.clientX-r.left)/r.width),Y:unit((e.clientY-r.top)/r.height)});
    if(points.length>1)stroke(points.slice(-2),ink);
    if(points.length===96){send({Op:'draw',Points:points,Ink:ink,Page:currentPage()});points=points.slice(-1);}
}
canvas.onpointerdown=e=>{if(ready&&rights&8){canvas.setPointerCapture(e.pointerId);points=[];draw(e);}};
canvas.onpointermove=e=>{if(points.length&&canvas.hasPointerCapture(e.pointerId))draw(e);};
canvas.onpointerup=()=>{if(points.length>1)send({Op:'draw',Points:points,Ink:ink,Page:currentPage()});points=[];};
canvas.onpointercancel=()=>{points=[];paint();};
function event({Snapshot:s,Event:e,error}){
    if(error){points=[];paint();info('فرمان اجرا نشد؛ مجوز یا ظرفیت کلاس را بررسی کنید.');return;}
    if(s){
        lastWatch=undefined;ready=true;root.dataset.live='yes';el('waiting').hidden=true;el('live-panel').hidden=false;
        info(scheduled?'کلاس آزمایشی • گزارش محلی بر اساس اتصال رسانه یا مشاهدهٔ تخته در زمان تدریس':'کلاس آزمایشی Pion • حضور رسمی ثبت نمی‌شود');roster();
        pages.clear();for(const p of s.Pages||[])pages.set(pageKey(p.Page.Book,p.Page.Number),p.Board||[]);
        boardState(s.Teaching);book=s.Page.Book;page=s.Page.Number;pages.set(pageKey(book,page),s.Board||[]);points=[];paint();background();watch();
        el('chat-log').replaceChildren();el('chat-empty').hidden=true;
        for(const m of s.Chat||[])chat(m.User,m.Text);
        room.setAudioOnly(el('audio-only').checked);
        room.ws.addEventListener('close',()=>{ready=false;if(!closed)info('در حال بازیابی ارتباط…');},{once:true});
        return;
    }
    if([1,2,3].includes(e.Kind))roster();
    if(e.Kind===2&&e.Member.Staff)boardState(false);
    if(e.Kind===4){chat(e.Member.User,e.Text);if(e.Member.User===identity&&el('chat-text').value===e.Text)el('chat-text').value='';}
    const key=pageKey(book,page);
    if(e.Kind===5){if(!pages.has(key))pages.set(key,[]);pages.get(key).push(e);if(e.Member.User!==identity)stroke(e.Points,e.Ink);}
    if(e.Kind===6){pages.delete(key);paint();}
    if(e.Kind===11){book=e.Page.Book;page=e.Page.Number;points=[];paint();background();}
    if(e.Kind===13)boardState(e.Enabled);
    if(e.Kind===14){pages.get(key)?.pop();paint();}
    if(e.Kind===7)finish('کلاس پایان یافت.');
}
function watch(){
    if(!ready||!scheduled)return;
    const enabled=rendered&&visible&&!document.hidden&&canvas.isConnected;
    if(enabled===lastWatch)return;
    lastWatch=enabled;send({Op:'watch',Enabled:enabled});
}
document.addEventListener('visibilitychange',watch);
const room=new PionRoom(identity,display,event);
bar.append(button('بررسی اتصال',async()=>{
    let relay=0,direct=0,waiting=0,worst=0;
    for(const {pc} of room.media?.links.values()||[]){
        try{
            const stats=await pc.getStats();
            const transport=[...stats.values()].find(row=>row.type==='transport');
            const pair=stats.get(transport?.selectedCandidatePairId);
            if(!pair||pair.state!=='succeeded'){waiting++;continue;}
            const type=stats.get(pair.localCandidateId)?.candidateType;
            if(type==='relay')relay++;else if(type)direct++;else waiting++;
            worst=Math.max(worst,Math.round((pair.currentRoundTripTime||0)*1000));
        }catch{waiting++;}
    }
    info(`مستقیم: ${direct} • TURN: ${relay} • نامشخص: ${waiting} • بیشترین تأخیر رفت‌وبرگشت: ${worst||'—'} میلی‌ثانیه`);
}));
function finish(text){closed=true;ready=false;for(const name of local.keys())stop(name);room.close();info(text);}
for(const [name,id,bit] of controls)el(id).onclick=()=>toggle(name,id,bit);
for(const panel of ['chat','people']){
    const b=el('toggle-'+panel),box=el(panel+'-panel');b.disabled=false;
    b.onclick=()=>{box.hidden=!box.hidden;b.setAttribute('aria-expanded',String(!box.hidden));};
}
el('chat-form').onsubmit=e=>{e.preventDefault();const text=el('chat-text').value;if(text.trim())send({Op:'post',Text:text});};
el('audio-only').onchange=()=>room.setAudioOnly(el('audio-only').checked);
room.setAudioOnly(el('audio-only').checked);
el('play-class-audio').onclick=()=>Promise.all([...root.querySelectorAll('audio,video')].map(n=>n.play())).then(()=>el('play-class-audio').hidden=true).catch(()=>info('پخش صدا را دوباره فعال کنید.'));
const scheduled=root.dataset.scheduled==='yes';
let epoch=null,opening=false;
async function request(action,extra={},signal){
    const response=await fetch(root.dataset.api,{method:'POST',signal,cache:'no-store',
        headers:{'Content-Type':'application/json','X-Classroom-CSRF':root.dataset.csrf},
        body:JSON.stringify({action,class:Number(root.dataset.class),...extra})});
    const data=await response.json();
    if(!response.ok||!data.ok)throw Object.assign(Error(data.message||'پاسخ پرتال کامل نشد.'),
        {permanent:[401,403,410].includes(response.status)});
    return data;
}
async function endBell(){
    if(!ready||!confirm('کلاس برای همه پایان یابد؟'))return;
    if(!scheduled)return send({Op:'end'});
    try{await request('pion-close',{epoch},AbortSignal.timeout(8000));finish('کلاس پایان یافت.');}
    catch{info('پایان زنگ تأیید نشد؛ دوباره تلاش کنید.');}
}
if(staff){
    el('staff-start').hidden=true;el('room-permissions').replaceWith(el('leave'));
    bar.append(button('پایان کلاس',endBell));
}
window.addEventListener('pagehide',()=>finish('خروج از کلاس'));
function connect(first){
    epoch=first?.epoch||null;
    room.connect(async signal=>{
        if(first){const auth=first;first=null;return auth;}
        try{
            const auth=await request('pion-ticket',epoch?{epoch}:{},signal);
            if(auth.waiting||epoch&&auth.epoch!==epoch){finish('این زنگ پایان یافته است.');return null;}
            if(!auth.ticket)throw Error('ticket');return auth;
        }catch(e){
            if(e.permanent){finish(e.message);return null;}
            info('در حال تلاش مجدد برای ورود…');throw e;
        }
    });
}
const recording=document.createElement('input');recording.type='checkbox';
if(staff&&scheduled&&root.dataset.movies==='yes'){
    const consent=document.createElement('label');
    consent.append(recording,' با رضایت لازم، رسانهٔ من ضبط و فیلم به گروه همین کلاس فرستاده شود.');
    el('open').before(consent);
}
async function enter(slot){
    if(opening||closed||room.recovery)return;
    opening=true;
    try{
        const result=await request(slot?'pion-open':'pion-ticket',slot?{slot,record:recording.checked}:{},AbortSignal.timeout(10000));
        if(closed)return;
        if(result.ticket&&result.epoch){
            if(staff)el('staff-start').hidden=true;
            el('join').hidden=true;el('wait-message').textContent=result.period+' • '+result.subject;
            if(result.recording){const notice=document.createElement('strong');notice.textContent='ضبط رسانهٔ دبیر فعال است';bar.prepend(notice);}
            connect(result);return;
        }
        el('wait-message').textContent=staff?'زنگ مجاز را انتخاب کنید.':'پس از شروع زنگ، ورود را بزنید.';
        if(staff)el('staff-start').hidden=false;
    }catch(e){el('wait-message').textContent=e.message;}
    finally{opening=false;}
    el('join').hidden=false;
}
if(scheduled){
    if(staff)bar.lastElementChild.before(button('دعوت مهمان',async()=>{
        try{const data=await request('pion-invite',{epoch});prompt('لینک یک‌بارمصرف مهمان، معتبر تا پنج دقیقه',new URL(data.invite,location.href).href);}
        catch{info('دعوت ساخته نشد.');}
    }));
    el('join').textContent='ورود به زنگ فعال';el('join').onclick=()=>enter();
    if(staff){
        const select=el('slot');
        for(const opt of [...select.options])if(opt.value&&!/^(?:[1-9][0-9]*|virtual|repeat-[a-f0-9]{32})$/.test(opt.value))opt.remove();
        select.onchange=()=>el('open').disabled=!select.value;
        el('open').onclick=()=>enter(select.value);
    }
    enter();
}else connect();
