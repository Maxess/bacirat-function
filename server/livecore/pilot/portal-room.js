// Appended to the ES module in the isolated overlay only.
const el=id=>document.getElementById(id), root=el('classroom');
const identity=root.dataset.identity, staff=root.dataset.moderator==='yes';
const controls=[['mic','microphone',1],['camera','camera',2],['screen','screen-toggle',4]];
const local=new Map(), tiles=new Map(), pages=new Map();
let ready=false,page=0,points=[],rights=0,closed=false;
let toastTimer;
const info=text=>{
    clearTimeout(toastTimer);const n=el('notice');n.hidden=!text;n.textContent=text;
    if(text)toastTimer=setTimeout(()=>{n.hidden=true;n.textContent='';},2600);
};
el('screen-action')?.remove();
const names=new Map();
const displayName=user=>names.get(user)|| (user.startsWith('student-')?'دانش‌آموز':user.startsWith('guest-')?'مهمان':'مدرس');
const send=cmd=>{if(ready&&room.ws?.readyState===1)room.ws.send(JSON.stringify(cmd));};
const symbols={
    move:'M12 2v20M2 12h20M8 6l4-4 4 4M8 18l4 4 4-4M6 8l-4 4 4 4M18 8l4 4-4 4',
    mic:'M9 5a3 3 0 0 1 6 0v7a3 3 0 0 1-6 0zM5 10v2a7 7 0 0 0 14 0v-2M12 19v3',
    camera:'M3 6h12v12H3zM15 10l6-3v10l-6-3z',
    screen:'M2 4h20v14H2zM8 21h8M12 15V7m-4 4 4-4 4 4',
    'قبلی':'M9 5l7 7-7 7','بعدی':'M15 5l-7 7 7 7',
    'پاک‌کردن':'M3 6h18M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7m4-7v7',
    'بازگشت قلم':'M9 5l-6 6 6 6M3 11h11q7 0 7 8',
    'کتاب درس':'M12 6Q7 3 2 5v14q5-2 10 1 5-3 10-1V5q-5-2-10 1v14',
    'بستن کتاب':'M3 4h18v13H3zM8 21l4-4 4 4M6 13h4',
    'دعوت مهمان':'M14 8a5 5 0 1 1-10 0 5 5 0 0 1 10 0M2 21a7 6 0 0 1 14 0M19 8v6m-3-3h6',
    'پایان کلاس':'M12 2v9M6 5a9 9 0 1 0 12 0',
    done:'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M7 12l3 3 7-7',
    pen:'M4 16L16 4q2-2 4 0t0 4L8 20l-5 1zM14 6l4 4'
};
function glyph(key,size=19){
    const ns='http://www.w3.org/2000/svg',svg=document.createElementNS(ns,'svg'),path=document.createElementNS(ns,'path');
    for(const [name,value] of Object.entries({viewBox:'0 0 24 24',width:size,height:size,fill:'none',stroke:'currentColor','stroke-width':1.8,'stroke-linecap':'round','stroke-linejoin':'round','aria-hidden':true}))svg.setAttribute(name,value);
    path.setAttribute('d',symbols[key]);svg.append(path);return svg;
}
function caption(b,text){
    b.textContent=text;
    if(!symbols[text])return;
    const name=document.createElement('span');name.textContent=text;
    b.replaceChildren(glyph(text),name);b.title=text;b.setAttribute('aria-label',text);
    b.style.cssText='display:inline-flex;align-items:center;gap:5px;border-radius:11px;min-height:33px;padding:4px 7px;font-size:12px';
    if(text==='پایان کلاس'||text==='پاک‌کردن')b.style.cssText+=';background:#fff1f2;color:#b42342;border-color:#fecdd3';
}
const button=(text,click)=>{const b=document.createElement('button');b.type='button';caption(b,text);b.onclick=click;return b;};
// The old template contains an empty player. Attach controls to real tracks only.
el('screen-video')?.remove();
if(!staff)el('leave').querySelector('span')?.remove();
for(const b of root.querySelectorAll('.room-top .icon-button')){
    b.style.cssText='min-inline-size:34px;min-block-size:34px;padding:5px;border-radius:10px';
    for(const icon of b.querySelectorAll('svg'))icon.style.cssText='inline-size:17px;block-size:17px';
}
const speakers=document.createElement('div'),levels=new Map();
speakers.id='speakers';speakers.style.cssText='display:flex;align-items:center;gap:12px;height:23px;min-height:23px;flex:none;overflow:auto hidden;white-space:nowrap;padding:0 9px;font-size:11px;color:var(--accent);border-top:1px solid var(--edge)';
el('board').append(speakers);
let audioContext,lastSpeakers='';
function level(user,track){
    levels.get(user)?.source.disconnect();levels.delete(user);
    if(!track||!window.AudioContext)return;
    try{
        audioContext??=new AudioContext();
        const source=audioContext.createMediaStreamSource(new MediaStream([track])),meter=audioContext.createAnalyser();
        meter.fftSize=512;source.connect(meter);
        levels.set(user,{source,meter,track,data:new Float32Array(512),until:0});
    }catch{/* Playback remains independent of metering. */}
}
function detectSpeech(){
    const live=[],now=performance.now();
    for(const [user,m] of levels){
        if(m.track.readyState==='ended'){level(user,null);continue;}
        m.meter.getFloatTimeDomainData(m.data);
        let energy=0;for(const sample of m.data)energy+=sample*sample;
        if(energy/m.data.length>0.00035&&!m.track.muted)m.until=now+450;
        if(m.until>now)live.push(user);
    }
    const key=live.join('|');if(key===lastSpeakers)return;lastSpeakers=key;
    speakers.replaceChildren();
    for(const user of live){const tag=document.createElement('span');tag.style.cssText='display:flex;align-items:center;gap:4px';tag.append(glyph('mic',13),displayName(user));speakers.append(tag);}
}
function unlockSound(){
    if(audioContext?.state==='suspended')audioContext.resume().catch(()=>{});
    for(const audio of el('audio-tracks').querySelectorAll('audio'))if(audio.paused)audio.play().catch(()=>{});
}
for(const key of ['click','keydown','touchend'])document.addEventListener(key,unlockSound,{passive:true});
el('play-class-audio').remove();
const attendance=new Map();let supervised=false,clockAt=0;
function advanceClock(){
    const now=performance.now();
    if(supervised&&ready)for(const p of attendance.values())if(p.Online)p.Millis+=now-clockAt;
    clockAt=now;
}
function showMinutes(){
    advanceClock();
    for(const n of el('people').querySelectorAll('[data-minutes]')){
        const value=Math.floor((attendance.get(n.dataset.minutes)?.Millis||0)/60000).toLocaleString('fa-IR')+' دقیقه';
        if(n.textContent!==value)n.textContent=value;
    }
}
const speakerTimer=setInterval(detectSpeech,140),minutesTimer=setInterval(showMinutes,5000);
function display(m,name,track) {
    if(name==='mic')level(m.User,track);
    const key=JSON.stringify([m.User,name]);
    tiles.get(key)?.remove();tiles.delete(key);
    if(track){
        const node=document.createElement(track.kind);
        node.autoplay=true;node.playsInline=true;node.muted=track.kind==='video';
        node.srcObject=new MediaStream([track]);
        const box=track.kind==='audio'?el('audio-tracks'):name==='screen'?el('screen-panel'):el('camera-strip');
        const tile=track.kind==='audio'?node:document.createElement('figure');
        if(tile!==node){tile.append(node);tile.title=displayName(m.User);}
        if(name==='screen'){
            tile.style.margin='0';node.controls=true;node.disablePictureInPicture=true;
            el('screen-label').textContent='اشتراک صفحه • '+displayName(m.User);
        }
        if(['camera','cameraLow'].includes(name)&&(m.User===identity||m.User.startsWith('student-'))){
            viewButton(m.User===identity?'camera':'students',tile);
            if(tile.firstElementChild?.tagName==='BUTTON'){
                tile.style.position='relative';Object.assign(tile.firstElementChild.style,{position:'absolute',top:'3px',right:'3px'});
            }
        }
        tiles.set(key,tile);box.append(tile);
        node.play().catch(()=>{if(track.kind==='audio'&&node.isConnected)info('برای شنیدن صدا یک بار صفحه را لمس کنید.');});
    }
    el('camera-strip').hidden=!el('camera-strip').children.length;
    if(name==='screen')routeDeck();
}
function stop(source){
    const entry=local.get(source);if(!entry)return;
    if(source==='mic')level(identity,null);
    local.delete(source);for(const cancel of entry.stops)cancel();
    entry.stream?.getTracks().forEach(t=>t.stop());
    display({User:identity},source,null);
    el(entry.id).setAttribute('aria-pressed','false');
}
async function toggle(source,id,bit){
    if(source==='screen'&&deck)return closeDeck();
    if(local.has(source))return stop(source);
    if(!ready||!(rights&bit))return;
    const entry={id,stops:[]};local.set(source,entry);
    try{
        const stream=source==='screen'?await navigator.mediaDevices.getDisplayMedia({video:true,audio:true}):
            await navigator.mediaDevices.getUserMedia(source==='mic'?{audio:true}:{video:{width:{ideal:480},frameRate:{ideal:15}}});
        if(closed||local.get(source)!==entry||!(rights&bit)){stream.getTracks().forEach(t=>t.stop());return;}
        entry.stream=stream;
        if(source==='mic'){level(identity,stream.getAudioTracks()[0]);unlockSound();}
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
    if(!staff||!owner)recordingState([...room.people.values()].some(m=>m.Staff&&(m.Sources&64)));
    rights=room.people.get(identity)?.Rights||0;
    el('board-scroll').dataset.ink=rights&8?'yes':'no';penBox.hidden=!(rights&8);
    if(!(rights&8)&&points.length){points=[];paint();}
    for(const [name,id,bit] of controls){
        if(!(rights&bit))stop(name);
        el(id).hidden=name==='screen'&&typeof navigator.mediaDevices?.getDisplayMedia!=='function';el(id).disabled=!(rights&bit);
    }
    el('people-count').textContent=room.people.size.toLocaleString('fa-IR');
    el('people').replaceChildren();
    for(const m of room.people.values()){
        const item=document.createElement('li');if(m.Name)names.set(m.User,m.Name);
        item.textContent=displayName(m.User);
        if(m.User.startsWith('student-')){
            const minutes=document.createElement('small');minutes.dataset.minutes=m.User;minutes.style.cssText='margin-inline-start:8px;color:var(--muted);font-size:11px';item.append(minutes);
        }
        const actions=document.createElement('div');actions.style.cssText='display:flex;flex-wrap:wrap;gap:5px;margin-top:5px';
        if(staff&&!m.Staff)for(const [label,bit] of [['صدا',1],['تصویر',2],['صفحه',4],['قلم',8]]){
            const b=button((m.Rights&bit?'قطع ':'اجازهٔ ')+label,()=>send({Op:'grant',User:m.User,SID:m.SID,Rights:m.Rights^bit}));
            const active=!!(m.Rights&bit);
            b.title=b.textContent+' • '+displayName(m.User);b.setAttribute('aria-label',b.title);
            b.setAttribute('aria-pressed',String(active));b.replaceChildren(glyph(({1:'mic',2:'camera',4:'screen',8:'pen'})[bit]));
            b.style.cssText=`display:grid;place-items:center;width:32px;height:32px;padding:0;border-radius:11px;background:${active?'#08776d':'var(--panel)'};color:${active?'white':'var(--ink)'}`;
            actions.append(b);
        }
        if(actions.childElementCount)item.append(actions);
        el('people').append(item);
    }
    showMinutes();
}
function chat(user,text){
    const li=document.createElement('li');li.textContent=`${displayName(user)}: ${text}`;
    const log=el('chat-log');log.prepend(li);if(log.children.length>120)log.lastChild.remove();el('chat-empty').hidden=true;
}
const canvas=el('board-ink'),ctx=canvas.getContext('2d');canvas.width=1280;canvas.height=800;
const expand=el('board-expand');
const zoom=el('board-zoom'),minus=el('board-zoom-out'),plus=el('board-zoom-in'),shared=el('board-zoom-shared');
const pan=button('',()=>{moving=!moving;renderView();});
pan.append(glyph('move'));pan.title='جابه‌جایی بخش بزرگ‌شده';pan.setAttribute('aria-label',pan.title);
let view={Zoom:100,X:500,Y:500},moving=false,drag=null,lastPan=0;
function renderView(){
    const {Zoom,X,Y}=view,stage=el('board-stage');
    stage.style.transformOrigin=`${X/10}% ${Y/10}%`;stage.style.transform=`scale(${Zoom/100})`;
    (staff?zoom:shared).textContent=Zoom.toLocaleString('fa-IR')+'٪';
    if(!staff)return;
    if(Zoom===100)moving=false;
    plus.disabled=Zoom>=400;minus.disabled=pan.disabled=Zoom<=100;
    pan.setAttribute('aria-pressed',String(moving));canvas.style.cursor=moving?'grab':'crosshair';
}
function publishView(v){send({Op:'view',Page:currentPage(),View:v});}
function shiftView(e){
    const r=el('board-bed').getBoundingClientRect(),k=view.Zoom/100-1;
    if(!k)return;
    const unit=x=>Math.max(0,Math.min(1000,Math.round(x)));
    publishView({Zoom:view.Zoom,X:unit(drag.X+(drag.x-e.clientX)*1000/r.width/k),Y:unit(drag.Y+(drag.y-e.clientY)*1000/r.height/k)});
}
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
// Rasterize files only on the presenter. No original upload or per-pupil PDF parsing.
let deck=null,deckTimer;
const isDeck=()=>book.startsWith('file-');
const fileInput=document.createElement('input');fileInput.type='file';fileInput.accept='application/pdf,image/png,image/jpeg,image/webp,video/mp4,video/webm';
const chooseFile=button('ارائه فایل',()=>deck?closeDeck():fileInput.click());
chooseFile.id='present-file';
const playFile=button('مکث',()=>{if(deck?.video){if(deck.video.paused)deck.video.play().catch(()=>info('پخش ممکن نشد.'));else deck.video.pause();}});
playFile.hidden=true;
const closeFile=button('×',()=>closeDeck()),fullFile=button('تمام‌صفحه',async()=>{
    const board=el('board');
    if(fullFile.textContent==='بازگشت'&&!document.fullscreenElement){expand.click();return;}
    if(document.fullscreenElement===board){await document.exitFullscreen();return;}
    if(!board.classList.contains('expanded'))expand.click();
    try{await board.requestFullscreen();}catch{fullFile.textContent='بازگشت';}
});
fullFile.id='full-file';closeFile.id='close-file';closeFile.title='بستن فایل';closeFile.setAttribute('aria-label',closeFile.title);
closeFile.style.cssText='position:absolute;inset-inline-end:10px;top:8px;z-index:3;background:#a42344;color:white;border-radius:50%;width:34px;height:34px;padding:0;font-size:22px';
closeFile.hidden=fullFile.hidden=true;
if(staff)el('board-scroll').after(closeFile);else bar.append(fullFile);
let fileFullscreen=false;
document.addEventListener('fullscreenchange',()=>{
    if(document.fullscreenElement===el('board')){fileFullscreen=true;fullFile.textContent='بازگشت';}
    else if(fileFullscreen){fileFullscreen=false;fullFile.textContent='تمام‌صفحه';if(el('board').classList.contains('expanded'))expand.click();}
});
const timeline=document.createElement('div'),seek=document.createElement('input'),elapsed=document.createElement('bdi');
timeline.id='movie-timeline';timeline.hidden=true;timeline.dir='ltr';
timeline.style.cssText='display:flex;align-items:center;gap:8px;padding:5px 10px;font-size:12px;font-variant-numeric:tabular-nums';
seek.type='range';seek.min=0;seek.step=0.1;seek.style.cssText='flex:1;min-width:40px';seek.setAttribute('aria-label','زمان پخش فیلم');
const clock=t=>`${Math.floor(t/60)}:${String(Math.floor(t%60)).padStart(2,'0')}`;
function navigate(seconds){const v=deck?.video;if(v&&Number.isFinite(v.duration))v.currentTime=Math.max(0,Math.min(v.duration,seconds));}
seek.oninput=()=>navigate(Number(seek.value));
timeline.append(button('−۱۰',()=>navigate(deck.video.currentTime-10)),seek,elapsed,button('+۱۰',()=>navigate(deck.video.currentTime+10)));
if(staff)el('board').prepend(timeline);
function videoControls(v){
    timeline.hidden=false;
    const sync=()=>{
        if(deck?.video!==v||!Number.isFinite(v.duration))return;
        seek.max=v.duration;seek.value=v.currentTime;elapsed.textContent=clock(v.currentTime)+' / '+clock(v.duration);
    };
    v.ontimeupdate=v.ondurationchange=sync;
    v.onseeked=()=>{if(deck?.video===v)fitMedia(v,v.videoWidth,v.videoHeight);};sync();
}
function fitMedia(source,w,h){
    if(!w||!h)return;
    const g=paper.getContext('2d'),scale=Math.min(1280/w,800/h);
    g.fillStyle='white';g.fillRect(0,0,1280,800);g.drawImage(source,(1280-w*scale)/2,(800-h*scale)/2,w*scale,h*scale);
}
function routeDeck(){
    fullFile.hidden=!isDeck();
    if(!isDeck()&&fileFullscreen)document.exitFullscreen().catch(()=>{});
    else if(!isDeck()&&fullFile.textContent==='بازگشت')expand.click();
    clearInterval(deckTimer);
    for(const [key,tile] of tiles){
        const [user,source]=JSON.parse(key);
        if(source!=='screen'||!(user===identity?staff:room.people.get(user)?.Staff))continue;
        tile.hidden=isDeck();
        if(isDeck()&&!staff){
            const v=tile.querySelector('video');
            const drawFrame=()=>{if(v.readyState>=2){fitMedia(v,v.videoWidth,v.videoHeight);if(!rendered){rendered=true;watch();}}};
            drawFrame();deckTimer=setInterval(drawFrame,90);
        }
    }
    el('screen-panel').hidden=!el('screen-panel').querySelector('figure:not([hidden])');
}
function closeDeck(reset=true){
    const d=deck;if(!d)return;deck=null;timeline.hidden=closeFile.hidden=true;
    clearInterval(d.timer);d.video?.pause();d.image?.close();d.pdf?.destroy();
    if(d.url)URL.revokeObjectURL(d.url);
    if(local.get('screen')?.deck)stop('screen');
    chooseFile.textContent='ارائه فایل';playFile.hidden=true;
    if(reset&&ready)flip(0,'');
}
async function paintDeck(d,n){
    if(d.pdf){
        const p=await d.pdf.getPage(n),v=p.getViewport({scale:1});
        const temp=document.createElement('canvas'),scale=Math.min(1280/v.width,800/v.height);
        temp.width=Math.ceil(v.width*scale);temp.height=Math.ceil(v.height*scale);
        await p.render({canvasContext:temp.getContext('2d'),viewport:p.getViewport({scale})}).promise;
        p.cleanup();if(deck!==d)return;fitMedia(temp,temp.width,temp.height);
    }else if(d.image)fitMedia(d.image,d.image.width,d.image.height);
    else fitMedia(d.video,d.video.videoWidth,d.video.videoHeight);
}
fileInput.onchange=async()=>{
    const file=fileInput.files[0];fileInput.value='';if(!file||!ready)return;
    if(local.has('screen')||deck)return info('ابتدا اشتراک فعلی را ببندید.');
    if(file.size>(file.type.startsWith('video/')?512:32)*1048576)return info('حجم فایل بیش از حد مجاز است.');
    const d=deck={id:'file-'+crypto.randomUUID()};
    try{
        if(file.type==='application/pdf'){
            const pdf=await pdfRuntime();d.pdf=await pdf.getDocument({data:await file.arrayBuffer(),isEvalSupported:false,enableXfa:false,maxImageSize:24000000}).promise;
        }else if(['image/jpeg','image/png','image/webp'].includes(file.type))d.image=await createImageBitmap(file);
        else if(['video/mp4','video/webm'].includes(file.type)){
            const v=d.video=document.createElement('video');v.playsInline=true;v.src=d.url=URL.createObjectURL(file);
            v.onpause=()=>playFile.textContent='پخش';v.onplay=()=>playFile.textContent='مکث';
            await v.play();playFile.hidden=false;videoControls(v);
        }else throw Error();
        if(closed||deck!==d||local.has('screen'))throw Error();
        await paintDeck(d,1);
        if(closed||deck!==d)throw Error();
        const stream=paper.captureStream(d.video?12:2);
        if(d.video){
            const audio=d.video.captureStream?.().getAudioTracks()[0];
            if(audio)stream.addTrack(audio);else info('مرورگر صدای فیلم را به کلاس نمی‌فرستد.');
        }
        d.timer=setInterval(()=>{
            if(d.video&&!d.video.paused)fitMedia(d.video,d.video.videoWidth,d.video.videoHeight);
            else paper.getContext('2d').drawImage(paper,0,0,1,1,0,0,1,1);
        },d.video?83:600);
        const entry={id:'screen-toggle',deck:true,stream,stops:[]};local.set('screen',entry);
        for(const t of stream.getTracks())entry.stops.push(room.media.maintain(t.kind==='audio'?'screenAudio':'screen',t));
        closeFile.hidden=false;chooseFile.textContent='بستن فایل';send({Op:'page',Page:{Book:d.id,Number:1}});
    }catch{if(deck===d)closeDeck(false);info('ارائه فایل ممکن نشد؛ نوع فایل و مرورگر را بررسی کنید.');}
};
async function pdfRuntime(){
    const pdf=await import(new URL(root.dataset.pdf,document.baseURI).href);
    pdf.GlobalWorkerOptions.workerSrc=new URL(root.dataset.pdfWorker,document.baseURI).href;return pdf;
}
async function loadPDF(){
    if(!pdfTask) pdfTask=(async()=>{
        const fetchBook=()=>fetch(root.dataset.api,{method:'POST',headers:{'Content-Type':'application/json','X-Classroom-CSRF':root.dataset.csrf},
            body:JSON.stringify({action:'pion-document',class:Number(root.dataset.class),epoch}),signal:AbortSignal.timeout(60000)});
        let response;
        try{response=await fetchBook();}catch{response=await fetchBook();}
        if(response.status>=500)response=await fetchBook();
        if(!response.ok||!response.headers.get('content-type')?.startsWith('application/pdf'))throw Error('unavailable');
        const url=p=>new URL(p,document.baseURI).href;
        const pdf=await pdfRuntime();
        const prefix=url(root.dataset.pdfData);
        return pdf.getDocument({data:new Uint8Array(await response.arrayBuffer()),cMapUrl:prefix+'cmaps/',cMapPacked:true,
            standardFontDataUrl:prefix+'standard_fonts/',wasmUrl:prefix+'wasm/',iccUrl:prefix+'iccs/',useWorkerFetch:true,
            enableXfa:false,isEvalSupported:false,maxImageSize:24000000,canvasMaxAreaInBytes:24000000}).promise;
    })().catch(e=>{pdfTask=null;throw e;});
    return pdfTask;
}
async function background(){
    caption(bookSwitch,book==='official'?'بستن کتاب':'کتاب درس');
    arrange();
    const turn=++serial;
    if(rendering){rendering.cancel();await rendering.promise.catch(()=>{});if(turn!==serial)return;rendering=null;}
    if(deck&&book!==deck.id)closeDeck(false);
    routeDeck();
    if(isDeck()){
        el('board-stage').classList.add('has-document');rendered=!!deck;
        if(!deck)paper.getContext('2d').clearRect(0,0,1280,800);
        watch();return;
    }
    el('board-stage').classList.remove('has-document');
    rendered=book!=='official';watch();
    if(rendered)return;
    try{
        const pdf=await loadPDF();if(turn!==serial)return;
        const p=await pdf.getPage(page);if(turn!==serial)return;
        const size=p.getViewport({scale:1});const scale=Math.min(1280/size.width,800/size.height);
        const viewport=p.getViewport({scale,offsetX:(1280-size.width*scale)/2,offsetY:(800-size.height*scale)/2});
        rendering=p.render({canvasContext:paper.getContext('2d'),viewport});await rendering.promise;
        if(turn===serial){el('board-stage').classList.add('has-document');rendered=true;watch();}
    }catch{if(turn===serial){pdfTask=null;info('دریافت کتاب ممکن نشد. برای تلاش دوباره روی شماره صفحه بزنید.');}}
}
label.onclick=()=>{if(!rendered&&book==='official')background();};
async function flip(n,b=book){
    if(isDeck()&&b===book){
        const d=deck;if(!d?.pdf||n<1||n>Math.min(d.pdf.numPages,4096)||d.busy)return;
        d.busy=true;
        try{await paintDeck(d,n);if(deck===d)send({Op:'page',Page:{Book:d.id,Number:n}});}
        catch{info('صفحه بارگذاری نشد.');}finally{d.busy=false;}
        return;
    }
    if(deck)closeDeck();
    if(b==='official'){
        try{const pdf=await loadPDF();if(n<1||n>pdf.numPages)return;}catch{info('کتاب این درس در حافظهٔ محلی نیست.');return;}
    }else b=n?'notes':'';
    if(n>=0&&n<=4096)send({Op:'page',Page:{Book:b,Number:n}});
}
const teach=document.createElement('input');teach.type='checkbox';
teach.onchange=()=>{teach.checked=teaching;send({Op:'teach',Enabled:!teaching});};
function boardState(on){teaching=!!on;teach.checked=teaching;}
const bookSwitch=button('کتاب درس',()=>book==='official'?flip(0,''):flip(1,'official'));
bar.style.cssText='gap:5px;padding:6px;align-items:center;flex-wrap:wrap';
label.style.cssText='font-weight:700;font-variant-numeric:tabular-nums;padding:0 6px';
if(staff)bar.append(button('قبلی',()=>flip(page-1)),button('بعدی',()=>flip(page+1)),bookSwitch,
    button('بازگشت قلم',()=>send({Op:'undo'})),button('پاک‌کردن',()=>{if(confirm('این صفحه پاک شود؟'))send({Op:'clear'});}));
const compact=matchMedia('(max-width: 680px)');
function arrange(){
    for(const item of bar.querySelectorAll('button[title] > span'))if(item.parentElement!==expand)item.hidden=compact.matches;
}
compact.addEventListener('change',arrange);arrange();
const colors=['#168e85','#2272dc','#db3b52','#25283a','#f5be21','#ffffff'];
const pens=document.createElement('select');pens.setAttribute('aria-label','نوع قلم');
['سبز','آبی','قرمز','مشکی','برجسته‌ساز','پاک‌کن'].forEach((name,i)=>pens.add(new Option(name,i)));
const penBox=document.createElement('label'),nib=glyph('pen');
penBox.append(nib,pens);nib.style.verticalAlign='middle';
pens.onchange=()=>{ink=Number(pens.value);nib.style.color=ink===5?'#64748b':colors[ink];};
pens.onchange();bar.append(penBox);
if(staff){
    for(const b of [minus,zoom,plus,pan]){b.hidden=false;bar.append(b);}
    minus.onclick=()=>publishView({...view,Zoom:Math.max(100,view.Zoom-25)});
    plus.onclick=()=>publishView({...view,Zoom:Math.min(400,view.Zoom+25)});
    zoom.onclick=()=>publishView({Zoom:100,X:500,Y:500});
}else bar.append(shared);
if(staff)bar.append(chooseFile,playFile);
bar.append(expand);
const toast=el('board-chat-toast'),preview=el('board-chat-preview'),detail=el('board-chat-detail'),joinToast=el('board-join-toast');
let chatTimeout,joinTimeout,pendingChat;
function dismissMessage(){
    clearTimeout(chatTimeout);toast.hidden=true;detail.hidden=true;preview.hidden=false;
    preview.setAttribute('aria-expanded','false');
    if(pendingChat){const next=pendingChat;pendingChat=null;boardNotice(next);}
}
function boardNotice(e){
    if(!staff||!el('board').classList.contains('expanded')||!e.Member.User.startsWith('student-'))return;
    const name=displayName(e.Member.User);
    if(e.Kind===1){
        clearTimeout(joinTimeout);joinToast.textContent=name+' وارد کلاس شد';joinToast.hidden=false;
        joinTimeout=setTimeout(()=>joinToast.hidden=true,4000);return;
    }
    if(!detail.hidden){pendingChat=e;return;}
    const chars=Array.from(e.Text);
    el('board-chat-snippet').textContent=name+' • '+chars.slice(0,100).join('')+(chars.length>100?'…':'');
    el('board-chat-sender').textContent=name;el('board-chat-full').textContent=e.Text;
    toast.hidden=false;clearTimeout(chatTimeout);chatTimeout=setTimeout(dismissMessage,4000);
}
preview.onclick=()=>{
    clearTimeout(chatTimeout);preview.hidden=true;preview.setAttribute('aria-expanded','true');detail.hidden=false;
    el('board-chat-full').scrollTop=0;el('board-chat-close').focus();
};
el('board-chat-close').onclick=dismissMessage;
expand.onclick=()=>{
    const open=el('board').classList.toggle('expanded');expand.setAttribute('aria-pressed',String(open));
    if(!open){pendingChat=null;dismissMessage();joinToast.hidden=true;fullFile.textContent='تمام‌صفحه';if(fileFullscreen)document.exitFullscreen().catch(()=>{});}
};
document.addEventListener('keydown',e=>{if(e.key==='Escape'&&el('board').classList.contains('expanded')){if(!detail.hidden)dismissMessage();else expand.click();}});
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
    label.textContent=(isDeck()?'فایل • ':book==='official'?'کتاب • ':'تخته • ')+(book==='official'||isDeck()?page:page+1).toLocaleString('fa-IR');ctx.clearRect(0,0,1280,800);
    for(const line of pages.get(pageKey(book,page))||[])stroke(line.Points,line.Ink);
}
function draw(e){
    const r=canvas.getBoundingClientRect(),unit=n=>Math.round(65535*Math.max(0,Math.min(n,1)));
    points.push({X:unit((e.clientX-r.left)/r.width),Y:unit((e.clientY-r.top)/r.height)});
    if(points.length>1)stroke(points.slice(-2),ink);
    if(points.length===96){send({Op:'draw',Points:points,Ink:ink,Page:currentPage()});points=points.slice(-1);}
}
canvas.onpointerdown=e=>{if(ready&&rights&8){canvas.setPointerCapture(e.pointerId);if(moving){drag={...view,x:e.clientX,y:e.clientY};return;}points=[];draw(e);}};
canvas.onpointermove=e=>{if(drag&&performance.now()-lastPan>100){lastPan=performance.now();shiftView(e);return;}if(points.length&&canvas.hasPointerCapture(e.pointerId))draw(e);};
canvas.onpointerup=e=>{if(drag){shiftView(e);drag=null;return;}if(points.length>1)send({Op:'draw',Points:points,Ink:ink,Page:currentPage()});points=[];};
canvas.onpointercancel=()=>{drag=null;points=[];paint();};
function event({Snapshot:s,Event:e,error}){
    if(error){points=[];paint();info('فرمان اجرا نشد؛ مجوز یا ظرفیت کلاس را بررسی کنید.');return;}
    if(s){
        attendance.clear();for(const [id,p] of Object.entries(s.Presence||{}))attendance.set(id,p);
        supervised=!!s.Supervised;clockAt=performance.now();archiveBoard();
        lastWatch=undefined;ready=true;root.dataset.live='yes';el('waiting').hidden=true;el('live-panel').hidden=false;
        info(scheduled?'کلاس آزمایشی • گزارش محلی بر اساس اتصال رسانه یا مشاهدهٔ تخته در زمان تدریس':'کلاس آزمایشی Pion • حضور رسمی ثبت نمی‌شود');roster();
        pages.clear();for(const p of s.Pages||[])pages.set(pageKey(p.Page.Book,p.Page.Number),p.Board||[]);
        drag=null;view=s.View?.Zoom?s.View:{Zoom:100,X:500,Y:500};renderView();boardState(s.Teaching);book=s.Page.Book;page=s.Page.Number;pages.set(pageKey(book,page),s.Board||[]);points=[];paint();background();watch();
        el('chat-log').replaceChildren();el('chat-empty').hidden=true;
        for(const m of s.Chat||[])chat(m.User,m.Text);
        room.setAudioOnly(el('audio-only').checked);
        room.ws.addEventListener('close',()=>{ready=false;if(!closed)info('در حال بازیابی ارتباط…');},{once:true});
        return;
    }
    if([2,9,10].includes(e.Kind)){
        advanceClock();if(e.Member.Staff)supervised=e.Supervised??(e.Kind===9);
        else if(e.Presence)attendance.set(e.Member.User,e.Presence);
        showMinutes();
    }
    if([1,2,3].includes(e.Kind))roster();
    if(e.Kind===12&&e.Member.Staff&&(!staff||!owner))recordingState([...room.people.values()].some(m=>m.Staff&&(m.Sources&64)));
    if(e.Kind===1||e.Kind===4)boardNotice(e);
    if(e.Kind===2&&e.Member.Staff)boardState(e.Enabled);
    if(e.Kind===4){chat(e.Member.User,e.Text);if(e.Member.User===identity&&el('chat-text').value===e.Text)el('chat-text').value='';}
    const key=pageKey(book,page);
    if(e.Kind===5){if(!pages.has(key))pages.set(key,[]);pages.get(key).push(e);if(e.Member.User!==identity)stroke(e.Points,e.Ink);}
    if(e.Kind===6){pages.delete(key);paint();}
    if(e.Kind===11){book=e.Page.Book;page=e.Page.Number;points=[];paint();background();}
    if(e.Kind===13)boardState(e.Enabled);
    if(e.Kind===15){view=e.View;renderView();}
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
const dot=el('status-dot');dot.classList.remove('status-dot');
dot.style.cssText='display:block;width:11px;height:11px;border-radius:50%;margin:7px';
function connection(){
    const states=Array.from(room.media?.links.values()||[],x=>x.pc.connectionState);
    const down=!ready||room.ws?.readyState!==1;
    const weak=states.some(x=>x!=='connected');
    dot.dataset.recording=recordSession?'yes':'no';
    const color=recordSession?'#ff354d':down?'#94a3b8':weak?'#f5ad35':'#13bc91';
    dot.style.background=color;dot.style.boxShadow=`0 0 0 5px ${color}25`;
    dot.title=down?'ارتباط کلاس برقرار نیست':weak?'رسانه در حال اتصال یا بازیابی':states.length?'کلاس و رسانه متصل‌اند':'کلاس متصل است';
    if(recordSession)dot.title='ضبط فعال • '+dot.title;
    if(el('status').textContent!==dot.title)el('status').textContent=dot.title;
}
const signalTimer=setInterval(connection,1500);
function finish(text){
    if(closed)return;
    closed=true;ready=false;clearInterval(signalTimer);clearInterval(minutesTimer);clearInterval(speakerTimer);clearInterval(deckTimer);
    archiveStop?.();closeDeck(false);audioContext?.close();
    const cover=document.createElement('dialog'),card=document.createElement('section');
    cover.id='class-ended';cover.dir='rtl';cover.setAttribute('aria-labelledby','ended-title');
    cover.style.cssText='position:fixed;inset:0;margin:0;border:0;width:100%;height:100%;max-width:none;max-height:none;box-sizing:border-box;display:grid;place-items:center;background:#071d32ed;backdrop-filter:blur(8px);padding:16px';
    card.style.cssText='text-align:center;background:white;color:#087f75;border-radius:24px;padding:36px 22px;width:min(360px,100%);box-sizing:border-box;box-shadow:0 24px 72px #0004';
    const title=document.createElement('h2'),back=document.createElement('a');
    title.id='ended-title';title.textContent=text;title.style.cssText='color:#142e42;margin:14px 0 26px';
    back.href=el('leave')?.href||'/';back.textContent='بازگشت به پنل';
    back.style.cssText='display:block;background:#08766e;color:white;border-radius:13px;padding:13px;font-weight:bold;text-decoration:none';
    card.append(glyph('done',60),title,back);cover.append(card);document.body.append(cover);
    cover.oncancel=e=>e.preventDefault();
    if(cover.showModal)cover.showModal();else {root.inert=true;cover.style.zIndex='2147483647';}
    back.focus();
    for(const name of local.keys())stop(name);
    room.close();info(text);
}
for(const [name,id,bit] of controls)el(id).onclick=()=>toggle(name,id,bit);
for(const panel of ['chat','people']){
    const b=el('toggle-'+panel),box=el(panel+'-panel');b.disabled=false;
    b.onclick=()=>{box.hidden=!box.hidden;b.setAttribute('aria-expanded',String(!box.hidden));};
}
el('chat-form').onsubmit=e=>{e.preventDefault();const text=el('chat-text').value;if(text.trim())send({Op:'post',Text:text});};
el('audio-only').onchange=()=>room.setAudioOnly(el('audio-only').checked);
room.setAudioOnly(el('audio-only').checked);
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
// One low-rate private board track; the server writes compressed RTP, not a browser download.
let archiveStop,recordSession=false,owner=true,inviteButton;
room.composite=true;
let refreshArchive;
function movieSources(){
    const cams=[];let screen;
    for(const [id,tile] of tiles){
        const [user,kind]=JSON.parse(id),v=tile.querySelector('video');
        if(!v||tile.hidden||v.readyState<2||!v.videoWidth||!v.videoHeight||!v.srcObject?.active||v.srcObject.getVideoTracks()[0]?.muted)continue;
        if(kind==='screen'&&user===identity&&movieViews.screen)screen=v;
        if(['camera','cameraLow'].includes(kind)&&(user===identity?movieViews.camera:user.startsWith('student-')&&movieViews.students))cams.push(v);
    }
    return {cams,screen};
}
const movieViews={board:true,screen:true,camera:true,students:false};
function viewButton(key,host){
    if(!staff||!owner||root.dataset.movies!=='yes'||!host)return;
    const b=document.createElement('button');b.type='button';
    const label=({board:'تخته',screen:'اشتراک صفحه',camera:'وب‌کم دبیر',students:'وب‌کم دانش‌آموزان'})[key];
    b.dataset.movieView=key;b.title=`نمایش ${label} در ضبط؛ فقط تصویر`;
    b.setAttribute('aria-label',b.title);
    b.style.cssText='font:inherit;font-size:11px;white-space:nowrap;border-radius:12px;padding:3px 8px;line-height:1.6;cursor:pointer;position:relative;z-index:2;max-width:100%';
    function refresh(){
        const on=movieViews[key];b.setAttribute('aria-pressed',String(on));
        b.style.background=on?'#115e59':'#334155';b.style.color='white';b.style.border='1px solid '+(on?'#2dd4bf':'#94a3b8');
        b.textContent=(on?'✓ ':'○ ')+'نمایش در ضبط';
    }
    b.onclick=e=>{
        e.stopPropagation();
        if(key==='students'&&!movieViews.students&&!confirm('رضایت لازم برای ضبط و ارسال تصویر دانش‌آموزان حاضر و بعدی به گروه کلاس را دارید؟'))return;
        const previous=movieViews[key];
        movieViews[key]=!previous;
        if(!movieViews.board){
            const {screen,cams}=movieSources();
            if(!screen&&!cams.length){
                movieViews[key]=previous;
                return info('حداقل یک تصویر لازم است؛ ابتدا نمایش بخش دیگری را فعال کنید.');
            }
        }
        document.querySelectorAll(`[data-movie-view=${key}]`).forEach(n=>n.updateView());
        refreshArchive?.();
        info(`${label} ${movieViews[key]?'در فیلم نمایش داده می‌شود':'از تصویر فیلم حذف شد'}؛ صدا تغییر نکرد.`);
    };
    b.updateView=refresh;refresh();host.append(b);
}
if(staff&&root.dataset.movies==='yes'){
    el('record-board-display')?.remove();el('record-screen-display')?.remove();
    viewButton('board',bar);
    viewButton('screen',document.querySelector('#screen-panel header'));
}
function archiveBoard(){
    if(!staff||!owner||!recordSession||archiveStop)return;
    // Publish only complete compositions. An ending video can become
    // unavailable between checking readyState and calling drawImage.
    let target=document.createElement('canvas');
    const stage=document.createElement('canvas');
    target.width=stage.width=1280;target.height=stage.height=660;
    let output=target.getContext('2d',{alpha:false});
    const g=stage.getContext('2d',{alpha:false});
    const panel=(name,x,y,w,h)=>{
        g.fillStyle='#192941';g.fillRect(x,y,w,h);g.strokeStyle='#344966';g.strokeRect(x+.5,y+.5,w-1,h-1);
        g.fillStyle='#59d8cd';g.beginPath();g.arc(x+w-16,y+16,4,0,7);g.fill();
        g.fillStyle='#e5efff';g.fillText(name,x+w-29,y+22,w-40);
        g.fillStyle='#091426';g.fillRect(x+8,y+32,w-16,h-40);
        return [x+8,y+32,w-16,h-40];
    };
    function fit(v,x,y,w,h){
        const scale=Math.min(w/v.videoWidth,h/v.videoHeight),a=v.videoWidth*scale,b=v.videoHeight*scale;
        try{g.drawImage(v,x+(w-a)/2,y+(h-b)/2,a,b);return true;}
        catch{return false;}
    }
    function board(x,y,w,h){
        const s=Math.min(w/1280,h/800),z=view.Zoom/100;
        g.save();try{g.translate(x+(w-1280*s)/2,y+(h-800*s)/2);g.scale(s,s);
        g.beginPath();g.rect(0,0,1280,800);g.clip();g.fillStyle='white';g.fillRect(0,0,1280,800);
        g.translate((1-z)*view.X*1.28,(1-z)*view.Y*.8);g.scale(z,z);
        if(rendered&&(book==='official'||isDeck())){try{g.drawImage(paper,0,0,1280,800);}catch{/* keep ink */}}
        g.drawImage(canvas,0,0,1280,800);}finally{g.restore();}
    }
    function frame(){
        g.fillStyle='#101c30';g.fillRect(0,0,1280,660);g.font='bold 17px sans-serif';g.textAlign='right';g.direction='rtl';
        const {screen,cams}=movieSources();
        let visible=0;
        if(!movieViews.board&&!screen&&!cams.length){
            movieViews.board=true;
            document.querySelector('[data-movie-view=board]')?.updateView();
            info('آخرین تصویر قطع شد؛ تخته دوباره در ضبط فعال شد.');
        }
        const show=movieViews.board;
        const main=show||screen,h=cams.length?468:660,w=show&&screen?634:1280;
        if(show)board(...panel('تختهٔ کلاس',1280-w,0,w,h));
        if(screen&&fit(screen,...panel('صفحهٔ مشترک',0,0,w,h)))visible++;
        if(cams.length){
            const [x,y,a,b]=panel('وب‌کم‌ها',0,main?480:0,1280,main?180:660);
            const cols=Math.min(cams.length,Math.ceil(Math.sqrt(cams.length*a/b*.65))),rows=Math.ceil(cams.length/cols);
            cams.forEach((v,i)=>{if(fit(v,x+i%cols*a/cols,y+Math.floor(i/cols)*b/rows,a/cols,b/rows))visible++;});
        }
        if(!show&&!visible)throw Error('video unavailable');
        return !!(cams.length||screen||deck?.video);
    }
    let timer,track,stopped=false,failures=0,beat=false;
    function tick(){
        if(stopped)return;
        clearTimeout(timer);
        let wait=100;
        try{
            wait=frame()?90:250;
            output.drawImage(stage,0,0);
            // Keep sending fresh frames on a static board, even after a switch.
            beat=!beat;output.fillStyle=beat?'#344966':'#192941';output.fillRect(0,0,8,2);
            if(track?.readyState!=='ended')track?.requestFrame?.();
            failures=0;
        }catch{
            if(++failures===10)info('تصویر ضبط به‌روز نشد؛ اتصال یا منبع تصویر را بررسی کنید.');
        }finally{
            if(!stopped)timer=setTimeout(tick,wait);
        }
    }
    let stop;
    function publish(){
        if(track){
            target=document.createElement('canvas');target.width=1280;target.height=660;
            output=target.getContext('2d',{alpha:false});output.drawImage(stage,0,0);
        }
        const next=target.captureStream(12).getVideoTracks()[0];
        if(!next)throw Error('capture unavailable');
        track=next;
        stop=room.media.maintain('archive',track);
        let recovering=false;
        next.onended=stop.onStall=()=>{
            if(stopped||track!==next||recovering)return;
            recovering=true;stop();next.stop();
            try{publish();tick();}catch{info('اتصال تصویر ضبط برقرار نشد.');}
        };
    }
    try{
        tick();publish();
        refreshArchive=()=>{stop.layoutChanged?.();tick();};
        document.addEventListener('visibilitychange',tick);
        archiveStop=()=>{
            stopped=true;refreshArchive=null;clearTimeout(timer);
            document.removeEventListener('visibilitychange',tick);
            stop();track.stop();
        };
    }catch{stopped=true;clearTimeout(timer);track?.stop();info('ثبت تصویر کلاس ممکن نیست.');}
}
const menu=el('access-menu'),recordButton=el('record-start');
function showMenu(open){menu.hidden=!open;el('toggle-access').setAttribute('aria-expanded',String(open));}
if(staff){
    el('staff-start').hidden=true;
    const trigger=el('toggle-access');trigger.onclick=()=>showMenu(menu.hidden);
    document.addEventListener('click',e=>{if(!el('room-permissions').contains(e.target))showMenu(false);});
    document.addEventListener('keydown',e=>{if(e.key==='Escape'&&!menu.hidden){showMenu(false);trigger.focus();}});
    menu.style.cssText='border-radius:18px;padding:14px;max-block-size:70dvh;box-shadow:0 16px 48px #071d3240';
    el('access-title').textContent='مدیریت کلاس';
    el('access-features').hidden=false;el('guest-entry').hidden=true;
    el('access-features').prepend('دسترسی دانش‌آموزان حاضر');
    for(const [key,bit] of [['mic',1],['camera',2],['board',8]]){
        for(const give of [true,false])el(`all-${key}-${give?'give':'cut'}`).onclick=async()=>{
            if(!ready||menu.dataset.busy)return;
            menu.dataset.busy='yes';
            const ws=room.ws;
            try{
                for(const {User,SID} of [...room.people.values()]){
                    if(!ready||ws!==room.ws)break;
                    const m=room.people.get(User);
                    if(!m||m.Staff||m.SID!==SID||Boolean(m.Rights&bit)===give)continue;
                    send({Op:'grant',User,SID,Rights:give?m.Rights|bit:m.Rights&~bit});
                    await new Promise(resolve=>setTimeout(resolve,90));
                }
            }finally{delete menu.dataset.busy;}
        };
    }
    const settings=document.createElement('details'),heading=document.createElement('summary'),attendance=document.createElement('label');
    heading.textContent='تنظیمات کلاس';heading.style.cssText='cursor:pointer;font-weight:bold;padding:10px 0';
    attendance.append(teach,' ثبت حضور بینندگان تخته هنگام تدریس بدون رسانه');
    attendance.style.display='block';settings.append(heading,el('audio-only-label'),attendance);
    el('access-features').after(settings);
    recordButton.hidden=!scheduled;recordButton.disabled=true;recordButton.title='ضبط سروری در نصب پرتال فعال نیست';recordButton.removeAttribute('aria-haspopup');recordButton.removeAttribute('aria-controls');

    el('close').hidden=false;el('close').onclick=endBell;
}
window.addEventListener('pagehide',()=>finish('خروج از کلاس'));
function connect(first){
    epoch=first?.epoch||null;
    owner=first?.owner!==false;
    if(staff&&!owner){
        el('close').hidden=recordButton.hidden=true;
        if(inviteButton)inviteButton.hidden=true;
        for(const b of document.querySelectorAll('[data-movie-view]'))b.hidden=true;
    }
    room.connect(async signal=>{
        if(first||recordingTicket){const auth=first||recordingTicket;first=recordingTicket=null;recordingState(auth.recording);return auth;}
        try{
            const auth=await request('pion-ticket',epoch?{epoch}:{},signal);
            if(auth.waiting||epoch&&auth.epoch!==epoch){finish('این زنگ پایان یافته است.');return null;}
            if(!auth.ticket)throw Error('ticket');recordingState(auth.recording);return auth;
        }catch(e){
            if(e.permanent){finish(e.message);return null;}
            info('در حال تلاش مجدد برای ورود…');throw e;
        }
    });
}
let recordingTicket;
function recordingState(on){
    recordSession=!!on;connection();
    if(staff){recordButton.disabled=recordSession||root.dataset.movies!=='yes';recordButton.lastElementChild.textContent=recordSession?'ضبط تا پایان کلاس فعال است':'شروع ضبط کلاس';}
}
if(staff&&scheduled&&root.dataset.movies==='yes'){
    recordButton.hidden=false;recordButton.title='ضبط سروری کلاس';recordingState(false);
    recordButton.onclick=async()=>{
        if(!ready||recordSession||!confirm('با رضایت حاضران، صدای شما و اشتراک، و تصاویر انتخاب‌شده با «نمایش در ضبط» از اکنون تا پایان کلاس ضبط و فیلم پس از تأخیر تنظیم‌شده به گروه کلاس فرستاده شود؟'))return;
        recordButton.disabled=true;showMenu(false);
        try{
            const ticket=await request('pion-ticket',{epoch,record:true},AbortSignal.timeout(10000));
            if(closed)return;
            if(!ticket.recording||!ticket.ticket||ticket.epoch!==epoch)throw Error('مجوز ضبط دریافت نشد.');
            recordingTicket=ticket;
            // Re-admit the presenter with a capture-scoped ticket. Media intents survive rebind.
            room.ws.close();
        }catch(e){recordButton.disabled=false;info(e.message||'ضبط آغاز نشد.');}
    };
}
async function enter(slot){
    if(opening||closed||room.recovery)return;
    opening=true;
    try{
        const result=await request(slot?'pion-open':'pion-ticket',slot?{slot}:{},AbortSignal.timeout(10000));
        if(closed)return;
        if(result.ticket&&result.epoch){
            if(staff)el('staff-start').hidden=true;
            el('join').hidden=true;el('wait-message').textContent=result.period+' • '+result.subject;
            connect(result);return;
        }
        el('wait-message').textContent=staff?'زنگ مجاز را انتخاب کنید.':'پس از شروع زنگ، ورود را بزنید.';
        if(staff)el('staff-start').hidden=false;
    }catch(e){el('wait-message').textContent=e.message;}
    finally{opening=false;}
    el('join').hidden=false;
}
if(scheduled){
    if(staff)recordButton.before(inviteButton=button('دعوت مهمان',async()=>{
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
