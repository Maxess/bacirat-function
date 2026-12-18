// Appended to the ES module in the isolated overlay only.
const el=id=>document.getElementById(id), root=el('classroom');
// Overlap authenticated admission with construction of controls and canvases.
let initialTicket=root.dataset.scheduled==='yes'?request('pion-ticket',{},AbortSignal.timeout(10000)):null;
initialTicket?.catch(()=>{});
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
    tools:'M3 6h18M3 12h18M3 18h18M7 4v4m9 2v4m-7 2v4',
    eraser:'M3 13 13 3a2 2 0 0 1 3 0l5 5a2 2 0 0 1 0 3L11 21H8l-5-5a2 2 0 0 1 0-3ZM7 9l8 8M10 21h11',
    laser:'M2 12h5m10 0h5M12 2v5m0 10v5M9 12a3 3 0 1 0 6 0 3 3 0 1 0-6 0',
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
    if(['قبلی','بعدی','بستن کتاب'].includes(text))b.replaceChildren(glyph(text));
    else b.replaceChildren(glyph(text),name);
    b.title=text;b.setAttribute('aria-label',text);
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
const attendance=new Map();
function showMinutes(){
    for(const n of el('people').querySelectorAll('[data-minutes]')){
        const value=(attendance.get(n.dataset.minutes)??0).toLocaleString('fa-IR')+' دقیقه';
        if(n.textContent!==value)n.textContent=value;
    }
}
const speakerTimer=setInterval(detectSpeech,140);
function display(m,name,track) {
    if(name==='mic')level(m.User,track);
    const key=JSON.stringify([m.User,name]);
    const previous=tiles.get(key);
    previous?.disposeSize?.();previous?.remove();tiles.delete(key);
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
        if(tile!==node){
            tile.style.position='relative';
            viewButton(name==='screen'?'screen':'camera',tile,m.User,true);
        }
        tiles.set(key,tile);box.append(tile);
        if(m.User!==identity&&['camera','cameraLow'].includes(name)&&typeof ResizeObserver==='function'){
            let timer;
            const size=new ResizeObserver(()=>{
                clearTimeout(timer);
                timer=setTimeout(()=>{
                    if(tiles.get(key)!==tile||!tile.isConnected)return;
                    const old=room.small.has(m.User);
                    const small=thumbnail(tile.clientWidth,old,tile.contains(document.fullscreenElement)&&!!document.fullscreenElement);
                    if(old!==small)room.view(m.User,!room.hidden.has(m.User),small);
                },450);
            });
            size.observe(tile);
            tile.disposeSize=()=>{clearTimeout(timer);size.disconnect();};
        }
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
        const stream=source==='screen'?await navigator.mediaDevices.getDisplayMedia({video:{width:{ideal:960,max:1280},height:{ideal:540,max:720},frameRate:{ideal:12,max:12}},audio:true}):
            await navigator.mediaDevices.getUserMedia(source==='mic'?{audio:true}:{video:{width:{ideal:480},frameRate:{ideal:15}}});
        if(closed||local.get(source)!==entry||!(rights&bit)){stream.getTracks().forEach(t=>t.stop());return;}
        entry.stream=stream;
        if(source==='mic'){level(identity,stream.getAudioTracks()[0]);unlockSound();}
        for(const t of stream.getTracks()){
            const kind=source==='screen'&&t.kind==='audio'?'screenAudio':source;
            if(kind==='screen'&&'contentHint' in t)t.contentHint='detail';
            entry.stops.push(room.media.maintain(kind,t));
            if(kind==='camera'&&!navigator.connection?.saveData&&t.getSettings().width>=480)
                entry.stops.push(room.media.maintain('cameraLow',t));
            if(kind!=='screenAudio')t.onended=()=>{if(local.get(source)===entry)stop(source);};
            if(t.kind==='video')display({User:identity},source,t);
        }
        el(id).setAttribute('aria-pressed','true');
    }catch{if(local.get(source)===entry){stop(source);info('دسترسی به دستگاه فراهم نشد.');}}
}
let groupRights=0;
function refreshGrants(){
    if(!staff)return;
    const pupils=[...room.people.values()].filter(m=>!m.Staff);
    for(const [key,bit] of [['mic',1],['camera',2],['board',8]]){
        const b=el(`all-${key}-give`),count=pupils.filter(m=>m.Rights&bit).length;
        const on=!!(groupRights&bit);
        b.setAttribute('aria-checked',String(on));b.disabled=!!menu.dataset.busy;
        b.dataset.partial=String(on?count<pupils.length:count>0);
        b.title=`${count} از ${pupils.length} نفر مجاز`;
    }
}
function roster(){
    refreshGrants();

    rights=room.people.get(identity)?.Rights||0;
    el('board-scroll').dataset.ink=rights&8?'yes':'no';penBox.hidden=!(rights&8);penBox.style.display=rights&8?'inline-flex':'none';
    if(!(rights&8)){hideWriter(identity);closePalette();}
    if(!(rights&8)&&points.length){points=[];paint();}
    for(const [name,id,bit] of controls){
        if(!(rights&bit))stop(name);
        el(id).hidden=name==='screen'&&typeof navigator.mediaDevices?.getDisplayMedia!=='function';el(id).disabled=!(rights&bit);
    }
    el('people-count').textContent=room.people.size.toLocaleString('fa-IR');
    el('people').replaceChildren();
    const rank=m=>m.Staff?0:m.User===identity?1:2;
    for(const m of [...room.people.values()].sort((a,b)=>rank(a)-rank(b))){
        const item=document.createElement('li');if(m.Name)names.set(m.User,m.Name);
        const name=document.createElement('bdi');name.textContent=displayName(m.User);item.append(name);
        if(m.Staff||m.User===identity){
            const role=document.createElement('small');role.className='seat-label';
            role.textContent=[m.Staff?'کادر آموزشی':'',m.User===identity?'شما':''].filter(Boolean).join(' · ');
            item.append(role);
        }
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
        if(staff){
            if(m.Sources&2)viewButton('camera',actions,m.User);
            if(m.Sources&4)viewButton('screen',actions,m.User);
        }
        if(actions.childElementCount)item.append(actions);
        el('people').append(item);
    }
    showMinutes();
}
function chat(user,text){
    const li=document.createElement('li'),author=document.createElement('bdi'),message=document.createElement('p');
    author.textContent=displayName(user);message.dir='auto';message.textContent=text;
    if(user===identity)li.className='own-message';
    li.append(author,message);
    const log=el('chat-log');log.prepend(li);if(log.children.length>120)log.lastChild.remove();el('chat-empty').hidden=true;
}
const canvas=el('board-ink'),ctx=canvas.getContext('2d');canvas.width=1200;canvas.height=1124;
const expand=el('board-expand');
const zoom=el('board-zoom'),minus=el('board-zoom-out'),plus=el('board-zoom-in'),shared=el('board-zoom-shared');
const pan=button('',()=>{laser=false;moving=!moving;points=[];drag=null;renderView();});
pan.append(glyph('move'));pan.title='جابه‌جایی بخش بزرگ‌شده';pan.setAttribute('aria-label',pan.title);
let view={Zoom:100,X:500,Y:500},moving=false,drag=null,lastPan=0;
function renderView(){
    const {Zoom,X,Y}=view,stage=el('board-stage');
    stage.style.transformOrigin=`${X/10}% ${Y/10}%`;stage.style.transform=`scale(${Zoom/100})`;
    (staff?zoom:shared).textContent=Zoom.toLocaleString('fa-IR')+'٪';
    if(Zoom===100)moving=false;
    if(staff){plus.disabled=Zoom>=400;minus.disabled=pan.disabled=Zoom<=100;}
    laserButton.setAttribute('aria-pressed',String(laser));
    erase.setAttribute('aria-pressed',String(!moving&&!laser&&ink===5));
    thickness.disabled=moving||(!laser&&ink>=4);
    penButton.setAttribute('aria-pressed',String(!laser&&!moving&&ink!==5));pan.setAttribute('aria-pressed',String(moving));canvas.style.cursor=moving?'grab':'crosshair';
}
function publishView(v){if(!staff||!owner){view=v;renderView();return;}send({Op:'view',Page:currentPage(),View:v});}
function shiftView(e){
    const r=el('board-bed').getBoundingClientRect(),k=view.Zoom/100-1;
    if(!k)return;
    const unit=x=>Math.max(0,Math.min(1000,Math.round(x)));
    publishView({Zoom:view.Zoom,X:unit(drag.X+(drag.x-e.clientX)*1000/r.width/k),Y:unit(drag.Y+(drag.y-e.clientY)*1000/r.height/k)});
}
const bar=root.querySelector('.board-toolbar'),label=document.createElement('span');bar.replaceChildren();
const dock=el('board-footer');dock.hidden=false;dock.replaceChildren(label);
dock.setAttribute('aria-label','صفحه و ارائه');bar.setAttribute('aria-label','ابزارهای تدریس');
const studio=document.createElement('div');studio.id='lesson-workspace';
el('board').before(studio);studio.append(el('board'),root.querySelector('.room-side'));
let book='',ink=0,pdfTask,serial=0,teaching=false;
const pageKey=(b,n)=>`${b}:${n}`;
const currentPage=()=>({Book:book,Number:page});
const paper=el('board-paper');paper.getContext('2d',{willReadFrequently:true});paper.width=canvas.width;paper.height=canvas.height;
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
closeFile.style.cssText='background:#a42344;color:white;border-radius:50%;width:34px;height:34px;padding:0;font-size:22px';
closeFile.hidden=fullFile.hidden=true;
const focusFile=button('',()=>{
    const focused=el('board').classList.toggle('file-focus');
    focusFile.setAttribute('aria-pressed',String(focused));
    focusFile.title=focused?'نمایش ابزارها':'پنهان کردن ابزارها';
    focusFile.setAttribute('aria-label',focusFile.title);
});
focusFile.id='focus-file';focusFile.title='پنهان کردن ابزارها';focusFile.setAttribute('aria-label',focusFile.title);
focusFile.append(glyph('tools'));el('board').append(focusFile);dock.prepend(fullFile);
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
if(staff)dock.after(timeline);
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
    const g=paper.getContext('2d'),scale=Math.min(1200/w,1124/h);
    g.fillStyle='white';g.fillRect(0,0,1200,1124);g.drawImage(source,(1200-w*scale)/2,(1124-h*scale)/2,w*scale,h*scale);
}
function routeDeck(){
    fullFile.hidden=!isDeck();
    if(!isDeck()&&el('board').classList.contains('file-focus'))focusFile.click();
    if(!isDeck()&&fileFullscreen)document.exitFullscreen().catch(()=>{});
    else if(!isDeck()&&fullFile.textContent==='بازگشت')expand.click();
    clearInterval(deckTimer);
    for(const [key,tile] of tiles){
        const [user,source]=JSON.parse(key);
        if(source!=='screen'||!(user===identity?staff:room.people.get(user)?.Staff))continue;
        tile.hidden=isDeck();
        if(isDeck()&&!deck){
            const v=tile.querySelector('video');
            let lastFrame=-1;
            const drawFrame=()=>{
                if(v.readyState<2)return;
                // Do not redraw the same static slide eleven times a second.
                const frame=v.getVideoPlaybackQuality?.().totalVideoFrames;
                if(frame>0&&frame===lastFrame)return;
                lastFrame=frame;fitMedia(v,v.videoWidth,v.videoHeight);
                if(!rendered){rendered=true;watch();}
            };
            drawFrame();deckTimer=setInterval(drawFrame,90);
        }
    }
    el('screen-panel').hidden=!el('screen-panel').querySelector('figure:not([hidden])');
}
function closeDeck(reset=true){
    const d=deck;if(!d)return;deck=null;timeline.hidden=closeFile.hidden=true;
    clearInterval(d.timer);d.video?.pause();d.image?.close();disposePDF(d.pdf);
    if(d.url)URL.revokeObjectURL(d.url);
    if(local.get('screen')?.deck)stop('screen');
    syncFileRecording();
    chooseFile.textContent='ارائه فایل';playFile.hidden=true;
    if(reset&&ready)flip(0,'');
}
async function paintDeck(d,n){
    if(d.pdf){
        const temp=await pageRaster(d.pdf,n);
        if(deck!==d)return;
        fitMedia(temp,temp.width,temp.height);d.imageTrack?.requestFrame?.();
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
            const [pdf,first]=await Promise.all([pdfRuntime(),file.slice(0,chunk).arrayBuffer()]);
            const read=async(offset,length)=>({bytes:new Uint8Array(await file.slice(offset,offset+length).arrayBuffer()),size:file.size});
            d.pdf=await openDocument(pdf,{bytes:new Uint8Array(first),size:file.size},read,()=>{if(deck===d)closeDeck();});
            if(deck!==d){disposePDF(d.pdf);return;}
        }else if(['image/jpeg','image/png','image/webp'].includes(file.type))d.image=await createImageBitmap(file);
        else if(['video/mp4','video/webm'].includes(file.type)){
            const v=d.video=document.createElement('video');v.playsInline=true;v.src=d.url=URL.createObjectURL(file);
            v.onpause=()=>playFile.textContent='پخش';v.onplay=()=>playFile.textContent='مکث';
            await v.play();playFile.hidden=false;videoControls(v);
        }else throw Error();
        if(closed||deck!==d||local.has('screen'))throw Error();
        await paintDeck(d,1);
        if(closed||deck!==d)throw Error();
        // Sample only after painting. Independent capture and draw timers
        // can queue old frames under encoder load.
        const manual=typeof globalThis.CanvasCaptureMediaStreamTrack?.prototype?.requestFrame==='function';
        const stream=paper.captureStream(manual?0:(d.video?12:2));
        const imageTrack=d.imageTrack=stream.getVideoTracks()[0];
        imageTrack.requestFrame?.();
        if(d.video){
            const audio=d.video.captureStream?.().getAudioTracks()[0];
            if(audio)stream.addTrack(audio);else info('مرورگر صدای فیلم را به کلاس نمی‌فرستد.');
        }
        d.timer=setInterval(()=>{
            if(d.video&&!d.video.paused)fitMedia(d.video,d.video.videoWidth,d.video.videoHeight);
            else paper.getContext('2d').drawImage(paper,0,0,1,1,0,0,1,1);
            imageTrack.requestFrame?.();
        },d.video?83:600);
        syncFileRecording();
        const entry={id:'screen-toggle',deck:true,stream,stops:[]};local.set('screen',entry);
        for(const t of stream.getTracks())entry.stops.push(room.media.maintain(t.kind==='audio'?'screenAudio':'screen',t));
        closeFile.hidden=false;chooseFile.textContent='بستن فایل';send({Op:'page',Page:{Book:d.id,Number:1}});
    }catch{if(deck===d)closeDeck(false);info('ارائه فایل ممکن نشد؛ نوع فایل و مرورگر را بررسی کنید.');}
};
async function pdfRuntime(){
    const pdf=await import(new URL(root.dataset.pdf,document.baseURI).href);
    pdf.GlobalWorkerOptions.workerSrc=new URL(root.dataset.pdfWorker,document.baseURI).href;return pdf;
}
const chunk=256*1024;
let textbookPages=0;
// Per-document only: no persistence or sharing across admissions. PDF.js
// transfers buffers, so the range assembler copies into a fresh array.
function bookReader(fetchPart){
    const pending=new Map(),cache=new Map(),queue=[];
    let active=0;
    function pump(){
        const weak=room.media?.economy||navigator.connection?.saveData;
        while(active<(weak?1:2)&&queue.length){
            active++;
            const {args,key,resolve,reject}=queue.shift();
            fetchPart(...args).then(part=>{
                if(args[2]&&part.edition===args[2]&&part.bytes.length<=1048576){
                    if(cache.size>=4)cache.delete(cache.keys().next().value);
                    cache.set(key,part);
                }
                resolve(part);
            },reject).finally(()=>{active--;pending.delete(key);pump();});
        }
    }
    return (...args)=>{
        const key=JSON.stringify(args);
        if(cache.has(key))return Promise.resolve(cache.get(key));
        if(!pending.has(key)){
            pending.set(key,new Promise((resolve,reject)=>queue.push({args,key,resolve,reject})));
            pump();
        }
        return pending.get(key);
    };
}
const isText=id=>id==='official'||id.startsWith('text-');
let pdfId;
async function loadPDF(id=book){
    if(id!==pdfId){
        pdfTask?.then(disposePDF).catch(()=>{});
        pdfTask=null;pdfId=id;textbookPages=0;previousBookPage=undefined;
    }
    if(!pdfTask)pdfTask=(async()=>{
        const runtime=pdfRuntime();
        const read=bookReader(async(offset,length,edition)=>{
            const response=await fetch(root.dataset.api,{method:'POST',priority:'low',headers:{'Content-Type':'application/json','X-Classroom-CSRF':root.dataset.csrf},
                body:JSON.stringify({action:'pion-document',class:Number(root.dataset.class),epoch,book:id,offset,length,edition}),signal:AbortSignal.timeout(30000)});
            if(!response.ok||!response.headers.get('content-type')?.startsWith('application/pdf'))throw Error('unavailable');
            const bytes=new Uint8Array(await response.arrayBuffer()),size=Number(response.headers.get('X-Book-Size'));
            if(size&&bytes.length!==Math.min(length,size-offset))throw Error('incomplete');
            return {bytes,size,edition:response.headers.get('X-Book-Edition')};
        });
        const [pdf,first]=await Promise.all([runtime,read(0,chunk)]);
        const doc=await openDocument(pdf,first,read,()=>{if(pdfId===id)pdfTask=null;});
        if(pdfId!==id){disposePDF(doc);throw Error('superseded');}
        textbookPages=doc.numPages;return doc;
    })().catch(e=>{if(pdfId===id)pdfTask=null;throw e;});
    return pdfTask;
}
async function openDocument(pdf,first,read,onFailure){
    const prefix=new URL(root.dataset.pdfData,document.baseURI).href;
    const opts={cMapUrl:prefix+'cmaps/',cMapPacked:true,standardFontDataUrl:prefix+'standard_fonts/',wasmUrl:prefix+'wasm/',iccUrl:prefix+'iccs/',useWorkerFetch:true,
        enableXfa:false,isEvalSupported:false,maxImageSize:24000000,canvasMaxAreaInBytes:24000000};
    let task;
    if(first.size>first.bytes.length){
        const range=new pdf.PDFDataRangeTransport(first.size,first.bytes);
        let aborted=false;
        range.abort=()=>{aborted=true;};
        range.requestDataRange=async(begin,end)=>{
            try{
                const bytes=new Uint8Array(end-begin);
                for(let i=begin;i<end&&!aborted;i+=1048576){
                    const part=await read(i,Math.min(1048576,end-i),first.edition);
                    if(part.edition!==first.edition||part.size!==first.size)throw Error('edition');
                    bytes.set(part.bytes,i-begin);
                }
                if(!aborted)range.onDataRange(begin,bytes);
            }catch{if(!aborted){onFailure();await task.destroy();info('دریافت صفحه کامل نشد؛ دوباره تلاش کنید.');}}
        };
        task=pdf.getDocument({...opts,range,length:first.size,rangeChunkSize:chunk,disableAutoFetch:true,disableStream:true});
    }else task=pdf.getDocument({...opts,data:first.bytes});
    const doc=await task.promise;
    pdfJobs.set(doc,task);return doc;
}
// The bundled PDF.js exposes destroy() on the loading task, not the proxy.
const pdfJobs=new WeakMap();
function disposePDF(doc){
    const job=pdfJobs.get(doc);if(!job)return;
    pdfJobs.delete(doc);job.destroy().catch(()=>{});
}
// Keep only the two most recent rasterized pages per document.
const rasterCache=new WeakMap();
async function pageRaster(doc,n){
    let cache=rasterCache.get(doc);if(!cache){cache=new Map();rasterCache.set(doc,cache);}
    if(cache.has(n)){
        const hit=cache.get(n);cache.delete(n);cache.set(n,hit);return hit;
    }
    if(cache.size>=2)cache.delete(cache.keys().next().value);
    const task=renderRaster(doc,n);
    cache.set(n,task);
    try{return await task;}catch(e){if(cache.get(n)===task)cache.delete(n);throw e;}
}
async function renderRaster(doc,n){
    const p=await doc.getPage(n),v=p.getViewport({scale:1});
    const temp=document.createElement('canvas'),scale=Math.min(1200/v.width,1124/v.height);
    temp.width=Math.ceil(v.width*scale);temp.height=Math.ceil(v.height*scale);
    try{await p.render({canvasContext:temp.getContext('2d'),viewport:p.getViewport({scale})}).promise;}
    finally{p.cleanup();}
    return temp;
}
let previousBookPage,bookIdle;
async function background(){
    clearTimeout(bookIdle);
    bookSwitch.setAttribute('aria-pressed',String(isText(book)));chooseFile.setAttribute('aria-pressed',String(isDeck()));
    caption(bookSwitch,isText(book)?'بستن کتاب':'کتاب درس');
    arrange();
    const turn=++serial;
    updatePageControl();
    if(deck&&book!==deck.id)closeDeck(false);
    routeDeck();
    if(isDeck()){
        el('board-stage').classList.add('has-document');rendered=!!deck;
        if(!deck)paper.getContext('2d').clearRect(0,0,1200,1124);
        watch();return;
    }
    el('board-stage').classList.remove('has-document');
    rendered=!isText(book);watch();
    if(rendered)return;
    try{
        const pdf=await loadPDF();if(turn!==serial)return;
        const raster=await pageRaster(pdf,page);if(turn!==serial)return;
        fitMedia(raster,raster.width,raster.height);updatePageControl();
        const step=page-previousBookPage;previousBookPage=page;
        const next=page+step;
        if(Math.abs(step)===1&&next>0&&next<=pdf.numPages){
            bookIdle=setTimeout(()=>{
                if(turn!==serial||!ready||document.hidden||room.media?.economy||room.media?.sendLevel||
                    navigator.connection?.saveData||navigator.connection?.effectiveType?.includes('2g')||room.ws?.bufferedAmount>1024)return;
                // Resolve adjacent page metadata only; never rasterize off-screen.
                pdf.getPage(next).catch(()=>{});
            },1800+Math.random()*1800);
        }
        if(turn===serial){el('board-stage').classList.add('has-document');rendered=true;watch();}
    }catch{if(turn===serial){pdfTask=null;label.hidden=false;info('دریافت کتاب ممکن نشد. برای تلاش دوباره روی شماره صفحه بزنید.');}}
}
label.onclick=()=>{if(!rendered&&isText(book))background();};
async function flip(n,b=book){
    if(isDeck()&&b===book){
        const d=deck;if(!d?.pdf||n<1||n>Math.min(d.pdf.numPages,4096)||d.busy)return;
        d.busy=true;
        try{await paintDeck(d,n);if(deck===d)send({Op:'page',Page:{Book:d.id,Number:n}});}
        catch{info('صفحه بارگذاری نشد.');}finally{d.busy=false;}
        return;
    }
    if(isText(b)){
        try{const pdf=await loadPDF(b);if(n<1||n>pdf.numPages)return info('شماره صفحه خارج از کتاب است.');}catch{info('کتاب این درس در حافظهٔ محلی نیست.');return;}
    }else b=n?'notes':'';
    if(deck)closeDeck(false);
    if(n>=0&&n<=4096)send({Op:'page',Page:{Book:b,Number:n}});
}
const teach=document.createElement('input');teach.type='checkbox';
teach.onchange=()=>{teach.checked=teaching;send({Op:'teach',Enabled:!teaching});};
function boardState(on){teaching=!!on;teach.checked=teaching;}
let offerBook=false;
async function chooseTextbook(){
    if(!ready||!staff||document.getElementById('lesson-library'))return;
    const dialog=document.createElement('dialog');dialog.id='lesson-library';
    dialog.style.cssText='width:min(92vw,420px);max-height:82dvh;overflow:auto;background:#101d30;color:#eff6ff;border:1px solid #41546e;border-radius:22px;padding:20px;box-shadow:0 0 0 100vmax #02081799';
    dialog.setAttribute('aria-label','کتاب این زنگ');
    const title=document.createElement('h3'),list=document.createElement('div');
    title.textContent='کتاب این زنگ';title.style.margin='0 0 14px';
    list.style.cssText='display:grid;gap:10px';
    const cancel=button('ادامه بدون تغییر',()=>dialog.close());
    cancel.style.cssText='margin-top:14px;min-height:42px;background:transparent;color:#bfd3ed';
    dialog.append(title,list,cancel);dialog.onclose=()=>dialog.remove();
    el('board').append(dialog);dialog.showModal();list.textContent='در حال دریافت فهرست…';
    function option(text,click,primary=false){
        const b=button(text,click);list.append(b);
        b.style.cssText='display:block;width:100%;text-align:start;white-space:normal;min-height:50px;padding:12px;border-radius:14px;border:1px solid #41546e;background:'+(primary?'#aadd76;color:#10260b':'#20344d;color:white');
        return b;
    }
    try{
        const {items,linked,subject}=await request('pion-books',{epoch},AbortSignal.timeout(8000));
        const current=items.find(i=>i.id===linked);
        async function select(item){
            list.inert=true;title.textContent='در حال باز کردن کتاب…';
            try{
                const result=await request('pion-select',{epoch,book:item.id},AbortSignal.timeout(8000));
                if(!dialog.open||!ready)return;
                dialog.close();await flip(1,result.book);
            }catch(e){list.inert=false;title.textContent=e.message;}
        }
        function home(){
            title.textContent='کتاب این زنگ · '+subject;list.replaceChildren();
            option(current?`کتاب درس · ${current.name} · ${current.code}`:'کتاب درس · تنظیم یا همگام نشده',()=>select(current),true).disabled=!current;
            option('انتخاب سایر کتب',grades);
        }
        function grades(){
            title.textContent='پایه تحصیلی';list.replaceChildren();
            const groups=new Map(items.map(i=>[i.grade,i.label]));
            if(!groups.size)list.textContent='هنوز کتابی روی سرور همگام نشده است.';
            for(const [grade,label] of [...groups].sort(([a],[b])=>a-b))option('پایه '+label,()=>{
                title.textContent='کتاب‌های پایه '+label;list.replaceChildren();
                for(const item of items.filter(i=>i.grade===grade))option(item.name+' · '+item.code,()=>select(item));
                option('بازگشت به پایه‌ها',grades);
            });
            option('بازگشت',home);
        }
        home();
    }catch{list.textContent='فهرست آماده نیست. از نوار تخته دوباره تلاش کنید.';}
}
const bookSwitch=button('کتاب درس',async()=>{
    if(isText(book))return flip(0,'');
    if(scheduled)return chooseTextbook();
    bookSwitch.disabled=true;bookSwitch.textContent='در حال باز کردن…';
    try{await flip(1,'official');}finally{bookSwitch.disabled=false;caption(bookSwitch,isText(book)?'بستن کتاب':'کتاب درس');arrange();}
});
bookSwitch.onpointerenter=()=>pdfRuntime().catch(()=>{});
bar.style.cssText='display:flex;gap:6px;padding:8px;align-items:center;flex-wrap:wrap;background:var(--panel);border:1px solid #94a3b84d;border-radius:15px;box-shadow:0 3px 14px #12364c0c';
label.style.cssText='font-weight:700;font-variant-numeric:tabular-nums;padding:0 6px';
const prevPage=button('قبلی',()=>flip(page-1)),nextPage=button('بعدی',()=>flip(page+1));
if(staff)dock.append(prevPage,nextPage,bookSwitch);
if(staff)bar.append(
    button('بازگشت قلم',()=>send({Op:'undo'})),button('پاک‌کردن',()=>{if(confirm('این صفحه پاک شود؟'))send({Op:'clear'});}));
const jump=document.createElement('form'),pageInput=document.createElement('input'),totalPages=document.createElement('small');
pageInput.inputMode='numeric';pageInput.maxLength=4;pageInput.id='board-page-number';pageInput.autocomplete='off';
pageInput.setAttribute('aria-label','شماره صفحه');pageInput.onfocus=()=>pageInput.select();
pageInput.style.cssText='width:48px;min-width:0;text-align:center;border-radius:8px;padding:5px;border:1px solid #94a3b8;font:inherit;color:inherit;background:var(--panel)';
const goPage=button('برو',()=>{});goPage.type='submit';goPage.title='رفتن به صفحه';
jump.style.cssText='align-items:center;gap:5px;padding:3px 5px;border-radius:11px;background:#148e8512';
jump.append(pageInput,totalPages,goPage);if(staff)prevPage.after(jump);
function updatePageControl(){
    prevPage.hidden=nextPage.hidden=isDeck()&&!deck?.pdf;
    prevPage.disabled=page<=(isText(book)||isDeck()?1:0);
    label.hidden=staff||isDeck();
    jump.style.display=isDeck()&&!deck?.pdf?'none':'inline-flex';
    pageInput.value=String(isDeck()||isText(book)?page:page+1);
    const count=isDeck()?deck?.pdf?.numPages:isText(book)?textbookPages:0;
    nextPage.disabled=count?page>=count:page>=4096;
    totalPages.textContent=count?'از '+count.toLocaleString('fa-IR'):'';
}
jump.onsubmit=e=>{
    e.preventDefault();const raw=pageInput.value.trim().replace(/[۰-۹٠-٩]/g,d=>String(d.charCodeAt(0)&15));
    const n=Number(raw),max=isDeck()?deck?.pdf?.numPages:isText(book)?textbookPages:4097;
    if(!/^\d+$/.test(raw)||n<1||n>Math.min(max||4096,isText(book)||isDeck()?4096:4097)){
        info('شماره صفحه معتبر نیست.');updatePageControl();return;
    }
    pageInput.blur();flip(isDeck()||isText(book)?n:n-1);
};
const compact=matchMedia('(max-width: 680px)');
function arrange(){
    for(const item of bar.querySelectorAll('button[title] > span'))if(item.parentElement!==expand&&item.parentElement.id!=='board-colors')item.hidden=compact.matches;
}
compact.addEventListener('change',arrange);arrange();
const colors=['#168e85','#2272dc','#db3b52','#25283a','#f5be21','#ffffff'];
const penBox=document.createElement('span'),nib=glyph('pen');
penBox.style.cssText='align-items:center;gap:5px;flex-wrap:wrap';
const penButton=button('',()=>chooseInk(ink>=4?0:ink));
penButton.id='board-pen';penButton.title='بازگشت به قلم و نوشتن';
penButton.setAttribute('aria-label',penButton.title);penButton.append(nib);
penButton.style.cssText='padding:6px;border-radius:9px;cursor:pointer';
penBox.append(penButton);
const thickness=document.createElement('input'),weight=document.createElement('output');
thickness.type='range';thickness.min=1;thickness.max=16;thickness.value=4;thickness.id='pen-width';
thickness.setAttribute('aria-label','ضخامت قلم و لیزر');weight.htmlFor=thickness.id;
thickness.oninput=()=>{weight.textContent=Number(thickness.value).toLocaleString('fa-IR');thickness.title='ضخامت قلم: '+weight.textContent;};
thickness.oninput();
let laser=false,laserStart=false,lineWidth=4;
const laserButton=button('',()=>{
    if(laser)return chooseInk(ink);
    chooseInk(ink===5?0:ink);laser=true;renderView();
});
laserButton.id='board-laser';laserButton.title='نشانگر لیزری';laserButton.setAttribute('aria-label',laserButton.title);laserButton.append(glyph('laser'));
penBox.append(thickness,weight,laserButton);
// A cursor-only preview never enters the page journal or undo stack.
// Batch pen samples inside the existing preview budget. A repeated prefix
// and a reserved delta distinguish transient paths from ordinary red ink.
function laserPacket(samples,phase,width){
    const path=previewPoints(samples),p=path[0];
    return sizedPath([p,p,p,{X:p.X^phase,Y:p.Y^38},...path],2,width);
}
function laserBatch(path){
    if(path.length<5)return;
    const [p,b,c,flag,d]=path,phase=p.X^flag.X;
    if((p.Y^flag.Y)!==38||phase>2||![b,c,d].every(q=>q.X===p.X&&q.Y===p.Y))return;
    return {phase,points:path.slice(4)};
}
let laserPulse,laserRelease,laserSamples=[];
function finishLaser(){
    clearInterval(laserPulse);laserPulse=null;
    const tag=writers.get(identity);
    if(!tag?.classList.contains('laser-name'))return;
    traceLaser(identity,tag.point,Number(thickness.value));
    clearTimeout(tag.timer);tag.timer=setTimeout(()=>hideWriter(identity),500);
    // Flush unsent samples after the 80ms preview gate.
    const page=currentPage(),p=tag.point,width=Number(thickness.value);
    const tail=laserSamples.splice(0);tail.push(p);
    laserRelease=setTimeout(()=>{
        if(ready&&(rights&8)){lastHover=performance.now();send({Op:'preview',Points:laserPacket(tail,2,width),Ink:2,Page:page});}
    },Math.max(0,95-performance.now()+lastHover));
}
function pointLaser(e){
    const r=canvas.getBoundingClientRect(),unit=x=>Math.round(Math.max(0,Math.min(1,x))*65535);
    if(!r.width||!r.height)return;
    if(laserStart){
        laserSamples=[];
        clearTimeout(laserRelease);clearInterval(laserPulse);breakTrail(identity);
        laserPulse=setInterval(()=>{
            if(!laser||!ready||!(rights&8)||activePointer==null)return finishLaser();
            const tag=writers.get(identity);
            if(tag&&performance.now()-lastHover>=250){
                lastHover=performance.now();writer(identity,tag.point,6,Number(thickness.value));
                laserSamples.push(tag.point);send({Op:'preview',Points:laserPacket(laserSamples.splice(0),0,Number(thickness.value)),Ink:2,Page:currentPage()});
            }
        },250);
    }
    const width=Number(thickness.value);
    const samples=e.getCoalescedEvents?.()||[];
    for(const sample of samples.length?samples:[e]){
        const p={X:unit((sample.clientX-r.left)/r.width),Y:unit((sample.clientY-r.top)/r.height)};
        laserSamples.push(p);
        if(laserSamples.length>128)laserSamples=previewPoints(laserSamples);
        if(sample!==samples.at(-1)&&samples.length)traceLaser(identity,p,width);
        else writer(identity,p,6,width);
    }
    const now=performance.now();
    if(laserStart||now-lastHover>=Math.max(85,previewDelay())){
        lastHover=now;send({Op:'preview',Points:laserPacket(laserSamples.splice(0),laserStart?1:0,width),Ink:2,Page:currentPage()});laserStart=false;
    }
}

const palette=document.createElement('div'),picker=button('',()=>{
    palette.hidden=!palette.hidden;picker.setAttribute('aria-expanded',String(!palette.hidden));
    if(!palette.hidden){
        const rect=picker.getBoundingClientRect();
        palette.style.left=Math.max(6,Math.min(innerWidth-palette.offsetWidth-6,rect.right-palette.offsetWidth))+'px';
        palette.style.top=(rect.bottom+palette.offsetHeight+6<innerHeight?rect.bottom+5:rect.top-palette.offsetHeight-5)+'px';
    }
});
picker.id='board-colors';picker.title='رنگ قلم';picker.setAttribute('aria-label',picker.title);picker.setAttribute('aria-expanded','false');
const sample=document.createElement('span');sample.style.cssText='width:19px;height:19px;border-radius:5px;display:inline-block';picker.append(sample,' ▾');
palette.hidden=true;palette.style.cssText='position:fixed;z-index:1000;background:var(--panel);border:1px solid #94a3b866;padding:12px;border-radius:14px;box-shadow:0 8px 28px #10243b33;white-space:nowrap';
function closePalette(){palette.hidden=true;picker.setAttribute('aria-expanded','false');}
document.addEventListener('pointerdown',e=>{if(!palette.contains(e.target)&&!picker.contains(e.target))closePalette();});
document.addEventListener('keydown',e=>{if(e.key==='Escape'&&!palette.hidden){closePalette();picker.focus();}});
window.addEventListener('resize',closePalette);
const erase=button('پاک‌کن',()=>{chooseInk(5);info('روی خط بزنید یا از روی آن بکشید؛ هر حرکت یک خط را کامل پاک می‌کند.');});
erase.replaceChildren(glyph('eraser'));erase.setAttribute('aria-label','پاک‌کن');
erase.id='board-eraser';erase.title='پاک‌کن • حذف یک خط در هر لمس';
penBox.append(picker,erase,palette);
const swatches=['سبز','آبی','قرمز','مشکی','برجسته‌ساز'].map((name,i)=>{
    const b=document.createElement('button');b.type='button';b.title=name;b.dataset.ink=i;
    b.setAttribute('aria-label',name);b.onclick=()=>chooseInk(i);
    b.style.cssText=`background:${colors[i]};border:1px solid #64748b66;border-radius:50%;min-width:36px;width:36px;height:36px;min-height:36px;padding:0;cursor:pointer;color:#334155`;
    b.style.margin='4px';palette.append(b);return b;
});
function chooseInk(i){
    laser=false;closePalette();erase.setAttribute('aria-pressed',String(i===5));
    if(i!==5)sample.style.background=colors[i];
    moving=false;drag=null;ink=i;renderView();nib.style.color=i===5?'#64748b':colors[i];
    swatches.forEach((b,j)=>{b.setAttribute('aria-pressed',String(j===i));b.style.outline=j===i?'2px solid var(--ink)':'none';b.style.outlineOffset='2px';});
}
chooseInk(0);penBox.className='pen-tools';bar.prepend(penBox);
for(const b of bar.querySelectorAll('button:not([data-ink])')){
    b.style.borderRadius='10px';b.style.minHeight=matchMedia('(pointer:coarse)').matches?'42px':'34px';b.style.cursor='pointer';
    b.style.fontSize='12px';b.style.fontWeight='600';
}
picker.style.cssText+=';display:inline-flex;align-items:center;gap:4px;padding:5px 8px';

if(staff){
    for(const b of [minus,zoom,plus,pan]){b.hidden=false;bar.append(b);}
    minus.onclick=()=>publishView({...view,Zoom:Math.max(100,view.Zoom-25)});
    plus.onclick=()=>publishView({...view,Zoom:Math.min(400,view.Zoom+25)});
    zoom.onclick=()=>publishView({Zoom:100,X:500,Y:500});
}else bar.append(shared);
function toolGroup(title,...nodes){
    const group=document.createElement('span');group.className='tool-cluster';
    group.setAttribute('role','group');group.setAttribute('aria-label',title);group.append(...nodes);return group;
}
penBox.replaceChildren(toolGroup('ابزار نوشتن',penButton,laserButton,erase),toolGroup('رنگ و ضخامت',picker,thickness,weight),palette);
const edits=Array.from(bar.children).filter(n=>![penBox,minus,zoom,plus,pan,shared].includes(n));
bar.replaceChildren(penBox);
if(staff)bar.append(toolGroup('ویرایش',...edits));
bar.append(toolGroup('نمای تخته',...(staff?[minus,zoom,plus,pan]:[shared]),expand));
if(staff)dock.replaceChildren(label,toolGroup('صفحه',prevPage,jump,nextPage),toolGroup('منبع تدریس',bookSwitch,chooseFile,playFile,closeFile),fullFile);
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
        joinTimeout=setTimeout(()=>joinToast.hidden=true,2000);return;
    }
    if(!detail.hidden){pendingChat=e;return;}
    const chars=Array.from(e.Text);
    el('board-chat-snippet').textContent=name+' • '+chars.slice(0,100).join('')+(chars.length>100?'…':'');
    el('board-chat-sender').textContent=name;el('board-chat-full').textContent=e.Text;
    toast.hidden=false;clearTimeout(chatTimeout);chatTimeout=setTimeout(dismissMessage,3000);
}
preview.onclick=()=>{
    clearTimeout(chatTimeout);preview.hidden=true;preview.setAttribute('aria-expanded','true');detail.hidden=false;
    el('board-chat-full').scrollTop=0;el('board-chat-close').focus();
};
el('board-chat-close').onclick=dismissMessage;
expand.onclick=()=>{
    const open=el('board').classList.toggle('expanded');expand.setAttribute('aria-pressed',String(open));
    if(!open&&el('board').classList.contains('file-focus'))focusFile.click();
    if(!open){pendingChat=null;dismissMessage();joinToast.hidden=true;fullFile.textContent='تمام‌صفحه';if(fileFullscreen)document.exitFullscreen().catch(()=>{});}
};
document.addEventListener('keydown',e=>{if(e.key==='Escape'&&el('board').classList.contains('expanded')){if(!detail.hidden)dismissMessage();else expand.click();}});
const fitBoard=new ResizeObserver(([{contentRect:r}])=>{
    const w=Math.min(r.width,r.height*1200/1124);
    if(w>0){
        el('board-bed').style.width=w+'px';el('board-bed').style.height=(w*1124/1200)+'px';
        el('board-stage').style.width='100%';
    }
});
fitBoard.observe(el('board-scroll'));
const previews=new Map(),writers=new Map();
let lastHover=-Infinity,pathSplit=false;
function mayWrite(user){return !!(room.people.get(user)?.Rights&8);}
function hideWriter(user){
    const tag=writers.get(user);if(!tag)return;
    clearTimeout(tag.timer);tag.tip.remove();tag.remove();writers.delete(user);
}
// A transient layer shared by the live board and archive. No journal writes.
const trails=new Map();let trailLayer,trailTimer,fadeTimer;
function breakTrail(user){
    const last=trails.get(user)?.at(-1);if(last)last.end=true;
}
function traceLaser(user,p,width){
    const now=performance.now(),path=trails.get(user)||[],prev=path.at(-1);
    const point={x:p.X*1200/65535,y:p.Y*1124/65535,t:now,width};
    if(prev&&!prev.end&&now-prev.t<180){
        const k=inkBlend(point.x-prev.x,point.y-prev.y);
        point.x=prev.x+(point.x-prev.x)*k;point.y=prev.y+(point.y-prev.y)*k;
    }
    if(prev&&!prev.end&&now-prev.t<12&&Math.hypot(point.x-prev.x,point.y-prev.y)<.35)path[path.length-1]=point;
    else path.push(point);
    trails.set(user,path);
    if(!trailLayer){
        trailLayer=document.createElement('canvas');trailLayer.width=1200;trailLayer.height=1124;
        trailLayer.id='laser-trail';trailLayer.style.pointerEvents='none';el('board-stage').append(trailLayer);
    }
    if(!trailTimer){clearTimeout(fadeTimer);trailTimer=requestAnimationFrame(renderTrail);}
}
function renderTrail(){
    const now=performance.now(),g=trailLayer.getContext('2d');
    g.clearRect(0,0,1200,1124);g.lineCap='round';g.strokeStyle='#ff2349';
    // One canvas stroke per continuous width/opacity run, not per sample.
    // Sleep until fading starts; new input wakes the layer on the next frame.
    let wait=Infinity;
    for(const [user,path] of trails){
        let expired=0;
        while(expired<path.length&&now-path[expired].t>=2000)expired++;
        if(expired)path.splice(0,expired);
        if(!path.length){trails.delete(user);continue;}
        wait=Math.min(wait,Math.max(40,1300-now+path[0].t));
        let alpha=0,width=0;
        for(let i=0;i<path.length;i++){
            const p=path[i],prev=path[i-1];
            const next=Math.min(1,Math.ceil((2000-now+p.t)/40)/18);
            const join=prev&&!prev.end&&p.t-prev.t<340;
            if(!join||alpha!==next||width!==p.width){
                if(i)g.stroke();
                g.lineWidth=width=p.width;g.globalAlpha=alpha=next;
                const start=join?prev:p;
                g.beginPath();g.moveTo(start.x,start.y);
            }
            g.lineTo(p.x+.01,p.y);
        }
        g.stroke();
    }
    trailTimer=null;
    if(trails.size)fadeTimer=setTimeout(()=>{trailTimer=requestAnimationFrame(renderTrail);},wait);
}
function resetTrail(){
    clearTimeout(fadeTimer);
    trails.clear();cancelAnimationFrame(trailTimer);trailTimer=null;
    trailLayer?.getContext('2d').clearRect(0,0,1200,1124);
}
function writer(user,p,style=ink,width=4){
    if(!p||!mayWrite(user))return;
    if(style===6)traceLaser(user,p,width);
    let tag=writers.get(user);
    if(!tag){
        tag=document.createElement('span');tag.className='ink-writer';tag.textContent=displayName(user);
        tag.style.cssText='position:absolute;z-index:6;pointer-events:none;padding:2px 6px;color:white;background:#12364ce6;border-radius:6px;max-width:40%;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;line-height:1.6;direction:rtl';
        tag.tip=document.createElement('i');tag.tip.className='ink-tip';
        tag.tip.style.cssText='pointer-events:none;position:absolute;z-index:5;border-radius:50%;border:2px solid white;box-shadow:0 0 0 1px #18384e77,0 2px 5px #0003;transform:translate(-50%,-50%);box-sizing:border-box';
        el('board-stage').append(tag.tip,tag);writers.set(user,tag);
    }
    tag.classList.toggle('laser-name',style===6);if(tag.textContent!==displayName(user))tag.textContent=displayName(user);
    tag.tip.hidden=style===6;tag.tip.classList.toggle('laser-dot',style===6);tag.point=p;
    tag.style.left=(100*p.X/65535)+'%';tag.style.top=(100*p.Y/65535)+'%';
    Object.assign(tag.tip.style,{left:tag.style.left,top:tag.style.top,background:style===6?'#ff284e':style===5?'#ffffff44':colors[style],width:style===5?'4.375%':(1000/view.Zoom)+'px',aspectRatio:'1'});
    tag.style.fontSize='11px';tag.style.transformOrigin=(p.X>32767?'right':'left')+' '+(p.Y>32767?'bottom':'top');
    tag.style.transform=`translate(${p.X>32767?'-100%':'0'},${p.Y>32767?'-100%':'0'}) scale(${100/view.Zoom}) translate(${p.X>32767?-7:7}px,${p.Y>32767?-7:7}px)`;
    clearTimeout(tag.timer);tag.timer=setTimeout(()=>hideWriter(user),style===6?850:950);
}
// Drop only transient ink, never the durable stroke or undo history.
function previewDelay(){
    const queued=room.ws?.bufferedAmount??Infinity;
    if(queued>=8192||document.hidden)return Infinity;
    return queued>=2048||room.media?.sendLevel?240:100;
}
function previewPoints(path){
    const limit=previewDelay()>100?12:32;
    if(path.length<=limit)return path;
    return Array.from({length:limit},(_,i)=>path[Math.round(i*(path.length-1)/(limit-1))]);
}
let overlay,previewFrame,activePointer,lastPreview=0;
function refreshPreview(){
    if(previewFrame)return;
    previewFrame=requestAnimationFrame(()=>{
        previewFrame=0;
        if(!overlay&&previews.size){
            overlay=document.createElement('canvas');overlay.width=1200;overlay.height=1124;
            overlay.style.pointerEvents='none';overlay.setAttribute('aria-hidden','true');canvas.after(overlay);
        }
        if(!overlay)return;
        const g=overlay.getContext('2d');g.clearRect(0,0,1200,1124);
        for(const {Points,Ink} of previews.values())stroke(Points,Ink,g);
    });
}
function dropPreview(user){
    const old=previews.get(user);if(!old)return;
    clearTimeout(old.timer);previews.delete(user);refreshPreview();
}
// Preserve the six existing ink IDs. A tiny backtracking prefix encodes
// non-default widths within the existing 96-point journal/preview format.
// Smooth hand tremor in board pixels, preserving fast strokes and the final endpoint.
function inkBlend(dx,dy){return Math.min(1,.55+.045*Math.hypot(dx,dy));}
function sizedPath(path,style,width){
    if(style>=4||width===4)return path;
    const p=path[0];return [p,{X:p.X^width,Y:p.Y^17},...path];
}
function pathWidth(path,style){
    const [a,b,c]=path;
    if(style>=4||path.length<4||a.X!==c.X||a.Y!==c.Y||(a.Y^b.Y)!==17)return 4;
    const w=a.X^b.X;return w>=1&&w<=16?w:4;
}
function stroke(line,style=0,ctx=canvas.getContext('2d'),width=pathWidth(line,style)){
    if(width!==4&&pathWidth(line,style)!==4)line=line.slice(2);
    ctx.lineJoin='round';
    ctx.save();ctx.strokeStyle=colors[style];ctx.lineWidth=style===5?56:style===4?18:width;ctx.lineCap='round';
    if(style===5)ctx.globalCompositeOperation='destination-out';if(style===4)ctx.globalAlpha=0.3;
    ctx.beginPath();for(const p of line)ctx.lineTo(p.X*1200/65535,p.Y*1124/65535);ctx.stroke();ctx.restore();
}
// A single-point eraser command removes the topmost matching path.
// Keep older area erasures replayable, but create only single-step erasures.
const erasedTargets=new WeakMap();
function visibleLines(lines){
    // Mark continuation packets by a repeated starting point. Group by
    // author so interleaved pens do not split one gesture into many erases.
    const visible=new Set(),last=new Map(),groups=new Map();
    for(const line of lines){
        if(line.Ink!==5||line.Points.length!==1){
            const user=line.User??line.Member?.User,prior=last.get(user);
            const offset=pathWidth(line.Points,line.Ink)===4?0:2;
            const [a,b]=line.Points.slice(offset,offset+2),end=prior?.Points.at(-1);
            const more=line.Points.length>offset+2&&prior?.Ink===line.Ink&&prior.Points.length===96&&
                a.X===b.X&&a.Y===b.Y&&a.X===end.X&&a.Y===end.Y;
            const group=more?groups.get(prior):[];
            group.push(line);groups.set(line,group);last.set(user,line);visible.add(line);continue;
        }
        if(!erasedTargets.has(line)){
            const p=line.Points[0],x=p.X*1200/65535,y=p.Y*1124/65535;
            let target=null;ctx.save();ctx.lineCap='round';ctx.lineJoin='round';
            for(const candidate of Array.from(visible).reverse()){
                if(candidate.Ink===5)continue;
                ctx.lineWidth=candidate.Ink===4?40:28;ctx.beginPath();
                for(const q of candidate.Points)ctx.lineTo(q.X*1200/65535,q.Y*1124/65535);
                if(ctx.isPointInStroke(x,y)){target=candidate;break;}
            }
            ctx.restore();erasedTargets.set(line,target);
        }
        for(const packet of groups.get(erasedTargets.get(line))||[])visible.delete(packet);
    }
    return visible;
}
// Never snapshot the presentation canvas while the local pen is moving.
// Cache only fully replayed pages. Tail identity invalidates undo + redraw
// of the same length, including after reconnect. At most two 1200x1124 canvases.
const boardFrames=new Map();
function paint(){
    for(const user of previews.keys())dropPreview(user);
    for(const user of writers.keys())hideWriter(user);
    label.textContent=(isText(book)||isDeck()?page:page+1).toLocaleString('fa-IR');ctx.clearRect(0,0,1200,1124);
    const key=pageKey(book,page),lines=pages.get(key)||[],tail=lines.at(-1);
    const cached=boardFrames.get(key);
    boardFrames.delete(key);
    if(cached&&cached.tail===tail&&cached.length===lines.length){
        ctx.drawImage(cached.bitmap,0,0);boardFrames.set(key,cached);return;
    }
    for(const line of visibleLines(lines))stroke(line.Points,line.Ink);
    if(lines.length>=32){
        if(boardFrames.size>=2)boardFrames.delete(boardFrames.keys().next().value);
        const bitmap=cached?.bitmap||document.createElement('canvas');
        bitmap.width=canvas.width;bitmap.height=canvas.height;
        bitmap.getContext('2d').drawImage(canvas,0,0);
        boardFrames.set(key,{tail,length:lines.length,bitmap});
    }
}
// Snap a sweep to actual ink in screen-space, then send the existing
// one-point erase command. Empty gestures must not consume undo history.
function snapErase(lines,samples,radius){
    const paths=[];
    for(const line of visibleLines(lines)){
        if(line.Ink===5)continue;
        let left=65535,right=0,top=65535,bottom=0;
        for(const {X,Y} of line.Points){
            left=Math.min(left,X);right=Math.max(right,X);top=Math.min(top,Y);bottom=Math.max(bottom,Y);
        }
        const pad=radius*65535/1124;
        paths.push({pts:line.Points,left:left-pad,right:right+pad,top:top-pad,bottom:bottom+pad});
    }
    paths.reverse();
    for(const p of samples){
        let best=radius*radius,target=null;
        for(const {pts,left,right,top,bottom} of paths){
            if(p.X<left||p.X>right||p.Y<top||p.Y>bottom)continue;
            for(let i=1;i<pts.length;i++){
                const a=pts[i-1],b=pts[i];
                const dx=(b.X-a.X)*1200/65535,dy=(b.Y-a.Y)*1124/65535;
                const x=(p.X-a.X)*1200/65535,y=(p.Y-a.Y)*1124/65535;
                const t=Math.max(0,Math.min(1,(x*dx+y*dy)/(dx*dx+dy*dy||1)));
                const d=(x-t*dx)**2+(y-t*dy)**2;
                if(d<best){best=d;target={X:Math.round(a.X+t*(b.X-a.X)),Y:Math.round(a.Y+t*(b.Y-a.Y))};}
            }
        }
        if(target)return target;
    }
    return null;
}
function strokePacket(){
    return sizedPath(pathSplit?[points[0],...points]:points,ink,lineWidth);
}
function draw(e,final=false){
    const r=canvas.getBoundingClientRect(),unit=n=>Math.round(65535*Math.max(0,Math.min(n,1)));
    if(!r.width||!r.height)return;
    if(ink===5){
        const p={X:unit((e.clientX-r.left)/r.width),Y:unit((e.clientY-r.top)/r.height)};
        const a=points.at(-1)??p;
        const distance=Math.hypot((p.X-a.X)*r.width,(p.Y-a.Y)*r.height)/65535;
        if(!points.length||distance>=4||final)points.push(p);
        writer(identity,p,5);
        if(final){
            const radius=e.pointerType==='touch'?24:15;
            const samples=[points[0]];
            for(let i=1;i<points.length;i++){
                const a=points[i-1],b=points[i];
                const n=Math.ceil(Math.hypot((b.X-a.X)*r.width,(b.Y-a.Y)*r.height)/65535/radius);
                for(let j=1;j<=n;j++)samples.push({X:a.X+(b.X-a.X)*j/n,Y:a.Y+(b.Y-a.Y)*j/n});
            }
            const hit=snapErase(pages.get(pageKey(book,page))||[],samples,radius*1200/r.width);
            points=hit?[hit]:[];hideWriter(identity);
        }
        return;
    }
    const samples=e.getCoalescedEvents?.()||[];
    let path=points.slice(-1);
    for(const sample of samples.length?samples:[e]){
        const p={X:unit((sample.clientX-r.left)/r.width),Y:unit((sample.clientY-r.top)/r.height)},prev=points.at(-1);
        if(prev){
            const dx=(p.X-prev.X)*r.width/65535,dy=(p.Y-prev.Y)*r.height/65535;
            if(dx*dx+dy*dy<(final?0.000001:e.pointerType==='pen'?0.09:0.36))continue;
        }
        if(prev&&!final&&ink<4){
            const k=inkBlend((p.X-prev.X)*1200/65535,(p.Y-prev.Y)*1124/65535);
            p.X=Math.round(prev.X+(p.X-prev.X)*k);p.Y=Math.round(prev.Y+(p.Y-prev.Y)*k);
        }
        path.push(p);points.push(p);
        if(points.length===(ink<4&&lineWidth!==4?94:96)-Number(pathSplit)){send({Op:'draw',Points:strokePacket(),Ink:ink,Page:currentPage()});pathSplit=true;points=[p];}
    }
    if(path.length>1)stroke(path,ink,ctx,lineWidth);
    writer(identity,points.at(-1));
    const now=performance.now();
    if(!final&&points.length>1&&now-lastPreview>=previewDelay()){
        send({Op:'preview',Points:sizedPath(previewPoints(points),ink,lineWidth),Ink:ink,Page:currentPage()});lastPreview=now;
    }
}
// Anchor the document coordinate under the original midpoint to the moving midpoint.
const fingers=new Map();let pinch=null,penId=null,lastPen=-Infinity;
canvas.style.touchAction='none';
function pair(){
    const [a,b]=fingers.values();
    return {x:(a.clientX+b.clientX)/2,y:(a.clientY+b.clientY)/2,d:Math.max(1,Math.hypot(a.clientX-b.clientX,a.clientY-b.clientY))};
}
function abandonStroke(){activePointer=null;if(laserPulse)return finishLaser();drag=null;points=[];paint();}
function updatePinch(final=false){
    const p=pinch;if(!p||!ready||!(rights&8))return;
    const m=pair(),r=p.rect,z=Math.max(100,Math.min(400,Math.round(p.zoom*m.d/p.d))),k=z/100;
    const origin=(pos,size,anchor)=>k===1?500:Math.max(0,Math.min(1000,Math.round(1000*(k*anchor-pos/size)/(k-1))));
    view={Zoom:z,X:origin(m.x-r.left,r.width,p.u),Y:origin(m.y-r.top,r.height,p.v)};renderView();
    const now=performance.now();
    if(final||now-lastPan>=100){lastPan=now;publishView(view);}
}
function contact(e){
    if(e.pointerType==='pen'){
        lastPen=performance.now();
        if(e.type==='pointerdown'&&e.button===0){
            if(fingers.size){fingers.clear();pinch=null;abandonStroke();}
            penId=e.pointerId;
        }else if(e.type!=='pointermove'&&penId===e.pointerId)penId=null;
        return;
    }
    if(e.pointerType!=='touch')return;
    if(e.type==='lostpointercapture'&&e.pointerId===activePointer){fingers.delete(e.pointerId);return;}
    const id=e.pointerId;
    if(e.type==='pointerdown'&&ready&&(rights&8)&&penId===null&&performance.now()-lastPen>450&&fingers.size<2){
        fingers.set(id,e);canvas.setPointerCapture(id);
        if(fingers.size===1)return;
        abandonStroke();
        const rect=el('board-bed').getBoundingClientRect(),m=pair(),k=view.Zoom/100;
        pinch={...m,rect,zoom:view.Zoom,u:((m.x-rect.left)/rect.width+(k-1)*view.X/1000)/k,v:((m.y-rect.top)/rect.height+(k-1)*view.Y/1000)/k};
    }else if(fingers.has(id)){
        if(e.type==='pointermove'){
            fingers.set(id,e);if(!pinch)return;updatePinch();
        }else{
            if(pinch){updatePinch(true);pinch=null;fingers.clear();}
            else{fingers.delete(id);return;}
        }
    }
    e.stopImmediatePropagation();
}
for(const type of ['pointerdown','pointermove','pointerup','pointercancel','lostpointercapture'])canvas.addEventListener(type,contact,true);
canvas.onpointerdown=e=>{
    if(!ready||!(rights&8)||activePointer!=null||e.button!==0)return;
    activePointer=e.pointerId;canvas.setPointerCapture(e.pointerId);
    if(laser){points=[];laserStart=true;return pointLaser(e);}
    lineWidth=Number(thickness.value);
    if(moving){drag={...view,x:e.clientX,y:e.clientY};return;}
    points=[];pathSplit=false;lastPreview=performance.now();draw(e);
};
canvas.onpointermove=e=>{
    if(laser){if(ready&&(rights&8)&&activePointer===e.pointerId&&e.buttons)pointLaser(e);return;}
    if(activePointer===null||activePointer===undefined){
        if(!ready||!(rights&8)||moving||e.pointerType==='touch')return;
        const r=canvas.getBoundingClientRect();if(!r.width||!r.height)return;
        const unit=n=>Math.round(65535*Math.max(0,Math.min(1,n)));
        const p={X:unit((e.clientX-r.left)/r.width),Y:unit((e.clientY-r.top)/r.height)};
        writer(identity,p);
        const now=performance.now();
        // Duplicate coordinates denote a cursor-only preview. No durable event.
        if(now-lastHover>=Math.max(125,previewDelay())){
            lastHover=now;send({Op:'preview',Points:[p,p],Ink:ink,Page:currentPage()});
        }
        return;
    }
    if(e.pointerId!==activePointer)return;
    if(drag){if(performance.now()-lastPan>100){lastPan=performance.now();shiftView(e);}return;}
    if(points.length)draw(e);
};
canvas.onpointerleave=()=>{if(activePointer==null&&!laser)hideWriter(identity);};
canvas.onpointerup=e=>{
    if(e.pointerId!==activePointer)return;
    activePointer=null;
    if(laserPulse)return finishLaser();
    if(drag){shiftView(e);drag=null;return;}
    if(!points.length)return;
    draw(e,true);
    if(!points.length)return;
    if(points.length===1&&pathSplit){points=[];return;}
    if(points.length===1&&ink!==5){points.push(points[0]);stroke(points,ink,ctx,lineWidth);}
    send({Op:'draw',Points:strokePacket(),Ink:ink,Page:currentPage()});points=[];
};
canvas.onlostpointercapture=canvas.onpointercancel=e=>{
    if(e.pointerId!==activePointer)return;
    activePointer=null;drag=null;points=[];if(laserPulse)return finishLaser();paint();
};
function event({Snapshot:s,Event:e,error,Preview,Minutes}){
    if(Minutes){
        for(const [id,value] of Object.entries(Minutes))attendance.set(id,value);
        showMinutes();return;
    }
    if(Preview){
        const user=Preview.Member.User;if(!mayWrite(user))return;
        dropPreview(user);
        if(Preview.Ink===2){
            const width=pathWidth(Preview.Points,2),path=width===4?Preview.Points:Preview.Points.slice(2);
            const batch=laserBatch(path);
            if(batch){
                if(batch.phase===1)breakTrail(user);
                for(const p of batch.points.slice(0,-1))traceLaser(user,p,width);
                writer(user,batch.points.at(-1),6,width);
                if(batch.phase===2){
                    const tag=writers.get(user);
                    clearTimeout(tag.timer);tag.timer=setTimeout(()=>hideWriter(user),500);
                }
                return;
            }
            if([3,4,5].includes(path.length)&&path.every(p=>p.X===path[0].X&&p.Y===path[0].Y)){
                if(path.length===5){
                    writer(user,path[0],6,width);
                    const tag=writers.get(user);
                    clearTimeout(tag.timer);tag.timer=setTimeout(()=>hideWriter(user),500);return;
                }
                if(path.length===4)breakTrail(user);
                return writer(user,path[0],6,width);
            }
        }
        writer(user,Preview.Points.at(-1),Preview.Ink||0);
        const [a,b]=Preview.Points;
        if(Preview.Points.length===2&&a.X===b.X&&a.Y===b.Y)return;
        Preview.timer=setTimeout(()=>dropPreview(user),900);previews.set(user,Preview);refreshPreview();return;
    }
    if(e?.Kind===5||e?.Kind===2)dropPreview(e.Member.User);
    if(e?.Kind===2||e?.Kind===3&&!mayWrite(e.Member.User)){hideWriter(e.Member.User);dropPreview(e.Member.User);}
    if(e?.Kind===5&&e.Member.User!==identity)writer(e.Member.User,e.Points.at(-1),e.Ink||0);
    if(error){points=[];paint();info(error==='record-view denied'?'تغییر نمای ضبط مجاز نیست؛ حداقل یک تصویر باید در ضبط بماند.':'فرمان اجرا نشد؛ مجوز و ظرفیت را بررسی کنید.');return;}
    if(s){
        groupRights=s.GroupRights||0;resetTrail();attendance.clear();for(const [id,p] of Object.entries(s.Presence||{}))attendance.set(id,Math.floor(p.Millis/60000));
        recordingState(s.Recording||recordSession);archiveBoard();
        lastWatch=undefined;ready=true;root.dataset.live='yes';el('waiting').hidden=true;el('live-panel').hidden=false;
        info(scheduled?'حضور در کلاس به‌صورت خودکار ثبت می‌شود.':'کلاس آزمایشی Pion • حضور رسمی ثبت نمی‌شود');roster();
        boardFrames.clear();pages.clear();for(const p of s.Pages||[])pages.set(pageKey(p.Page.Book,p.Page.Number),p.Board||[]);
        fingers.clear();pinch=null;activePointer=penId=null;drag=null;view=s.View?.Zoom?s.View:{Zoom:100,X:500,Y:500};renderView();boardState(s.Teaching);book=s.Page.Book;page=s.Page.Number;pages.set(pageKey(book,page),s.Board||[]);points=[];paint();background();watch();refreshViews();
        if(offerBook){offerBook=false;chooseTextbook();}
        el('chat-log').replaceChildren();el('chat-empty').hidden=true;
        for(const m of s.Chat||[])chat(m.User,m.Text);
        room.setAudioOnly(el('audio-only').checked);
        room.ws.addEventListener('close',()=>{ready=false;if(!closed)info('در حال بازیابی ارتباط…');},{once:true});
        return;
    }
    if(e.Kind===1&&e.Presence)attendance.set(e.Member.User,Math.floor(e.Presence.Millis/60000));
    if(e.Kind===2)attendance.delete(e.Member.User);
    if(e.Kind===17){
        const bit=e.Member.Rights;
        groupRights=e.Enabled?groupRights|bit:groupRights&~bit;
        for(const m of room.people.values())if(!m.Staff){
            m.Rights=e.Enabled?m.Rights|bit:m.Rights&~bit;
            if(bit===8&&!e.Enabled){hideWriter(m.User);dropPreview(m.User);}
        }
        roster();
    }
    if([1,2,3].includes(e.Kind))roster();
    if(e.Kind===16){recordingState(true);info('ضبط کلاس آغاز شد؛ میکروفون‌ها، صدای اشتراک و تصاویر انتخاب‌شده ضبط می‌شوند.');}
    if(e.Kind===12&&staff){roster();refreshViews();}
    if((e.Kind===2||e.Kind===3)&&staff)refreshViews();
    if(e.Kind===1||e.Kind===4)boardNotice(e);
    if(e.Kind===2&&e.Member.Staff)boardState(e.Enabled);
    if(e.Kind===4){chat(e.Member.User,e.Text);if(e.Member.User===identity&&el('chat-text').value===e.Text)el('chat-text').value='';}
    const key=pageKey(book,page);
    if(e.Kind===5){if(!pages.has(key))pages.set(key,[]);pages.get(key).push(e);if(e.Ink===5&&e.Points.length===1)paint();else if(e.Member.User!==identity)stroke(e.Points,e.Ink);}
    if(e.Kind===6){resetTrail();points=[];pages.delete(key);paint();}
    if(e.Kind===11){resetTrail();pinch=null;fingers.clear();activePointer=null;drag=null;book=e.Page.Book;page=e.Page.Number;points=[];paint();background();}
    if(e.Kind===13)boardState(e.Enabled);
    if(e.Kind===15&&!pinch){view=e.View;renderView();}
    if(e.Kind===14){pages.get(key)?.pop();paint();}
    if([5,6,11,14,15].includes(e.Kind))refreshArchive?.();
    if(e.Kind===7)finish(bellEnd&&Date.now()>=bellEnd-1000?'زمان زنگ به پایان رسید.':'کلاس پایان یافت.');
}
function watch(){
    if(!ready||!scheduled)return;
    const enabled=rendered&&visible&&!document.hidden&&canvas.isConnected;
    if(enabled===lastWatch)return;
    lastWatch=enabled;send({Op:'watch',Enabled:enabled});
}
document.addEventListener('visibilitychange',watch);
const room=new PionRoom(identity,display,event);
// Never start capture, switch devices or change the recording on a demand
// message. Only reuse an already shared track, with a bounded renewable lease.
room.onScreenDemand=()=>{
    const entry=local.get('screen'),track=entry?.stream?.getVideoTracks()[0];
    if(!track||track.readyState!=='live'||!room.media?.screenLayers||room.media.sendLevel||
        navigator.connection?.saveData||!(rights&4))return;
    if(!entry.releaseLayer){
        const stop=room.media.maintain('screenLow',track);
        entry.releaseLayer=()=>{
            clearTimeout(entry.lease);stop();entry.releaseLayer=null;
        };
        if(!entry.layerCleanup){
            entry.layerCleanup=()=>entry.releaseLayer?.();entry.stops.push(entry.layerCleanup);
        }
    }
    clearTimeout(entry.lease);
    entry.lease=setTimeout(()=>entry.releaseLayer?.(),35000);
};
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
    closed=true;ready=false;clearInterval(signalTimer);clearInterval(speakerTimer);clearInterval(deckTimer);
    archiveStop?.();closeDeck(false);audioContext?.close();
    const cover=document.createElement('dialog'),card=document.createElement('section');
    cover.id='class-ended';cover.dir='rtl';cover.setAttribute('aria-labelledby','ended-title');
    cover.style.cssText='position:fixed;inset:0;margin:0;border:0;width:100%;height:100%;max-width:none;max-height:none;box-sizing:border-box;display:grid;place-items:center;background:#071d32ed;backdrop-filter:blur(8px);padding:16px';
    card.style.cssText='text-align:center;background:var(--enamel);color:var(--accent);border-radius:24px;padding:36px 22px;width:min(360px,100%);box-sizing:border-box;box-shadow:0 24px 72px #0004';
    const title=document.createElement('h2'),back=document.createElement('a');
    title.id='ended-title';title.textContent=text;title.style.cssText='color:var(--ink);margin:14px 0 26px';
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
const wideRoom=matchMedia('(min-width: 1024px)');
function layoutPanels(){
    if(staff)return;
    el('people-panel').hidden=!wideRoom.matches;el('toggle-people').setAttribute('aria-expanded',String(wideRoom.matches));
}
wideRoom.addEventListener('change',layoutPanels);layoutPanels();
for(const panel of ['chat','people']){
    const b=el('toggle-'+panel),box=el(panel+'-panel');b.disabled=false;
    b.onclick=()=>{box.hidden=!box.hidden;b.setAttribute('aria-expanded',String(!box.hidden));};
}
el('chat-form').onsubmit=e=>{e.preventDefault();const text=el('chat-text').value;if(text.trim())send({Op:'post',Text:text});};
el('audio-only').onchange=()=>room.setAudioOnly(el('audio-only').checked);
room.setAudioOnly(el('audio-only').checked);
const scheduled=root.dataset.scheduled==='yes';
let epoch=null,opening=false,bellEnd=0;
async function request(action,extra={},signal){
    const response=await fetch(root.dataset.api,{method:'POST',signal,priority:'high',cache:'no-store',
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
// File transport is a screen track for live delivery only. While the
// board is recorded, keep the composited board as the single movie source.
let suppressedShare=false;
function syncFileRecording(){
    if(!staff||!ready||root.dataset.movies!=='yes')return;
    const m=room.people.get(identity);if(!m)return;
    const merge=!!deck&&recordSession&&[...room.people.values()].some(p=>(p.Sources&64)&&!(p.Excluded&64));
    if(merge&&!suppressedShare&&!(m.Excluded&4)){
        suppressedShare=true;send({Op:'record-view',User:identity,SID:m.SID,Rights:4,Enabled:false});
    }else if(!merge&&suppressedShare){
        suppressedShare=false;send({Op:'record-view',User:identity,SID:m.SID,Rights:4,Enabled:true});
    }
}
function refreshViews(){
    syncFileRecording();
    for(const b of document.querySelectorAll('[data-movie-view]'))b.updateView?.();
}
function viewButton(key,host,user=identity,belowVideo=false){
    if(!staff||root.dataset.movies!=='yes'||!host)return;
    const bit={board:64,camera:2,screen:4}[key];
    const label={board:'تخته',camera:'وب‌کم',screen:'اشتراک صفحه'}[key];
    const b=document.createElement('button');b.type='button';b.dataset.movieView=key;b.dataset.user=user;
    b.style.cssText='font:inherit;font-size:11px;white-space:nowrap;border-radius:12px;padding:4px 9px;cursor:pointer;z-index:auto;max-width:100%';
    if(belowVideo)Object.assign(b.style,{position:'static',display:'block',margin:'3px auto',fontSize:'10px',lineHeight:'16px',minHeight:'20px',padding:'1px 4px',borderRadius:'6px',whiteSpace:'normal'});
    b.updateView=()=>{
        const m=room.people.get(user),on=!(m?.Excluded&bit);
        b.hidden=key==='board'&&!owner||key==='screen'&&user===identity&&suppressedShare;
        b.disabled=!m||(key==='board'&&!(m.Sources&64));
        b.setAttribute('aria-pressed',String(on));
        b.style.background=on?'#115e59':'#334155';b.style.color='white';b.style.border='1px solid '+(on?'#2dd4bf':'#94a3b8');
        b.textContent=(on?'✓ ':'○ ')+'نمایش در ضبط';
        b.title=label+' '+displayName(user)+' • فقط تصویر؛ صدا تغییر نمی‌کند';b.setAttribute('aria-label',b.title);
    };
    b.onclick=e=>{
        e.stopPropagation();const m=room.people.get(user);if(!m)return;
        send({Op:'record-view',User:user,SID:m.SID,Rights:bit,Enabled:!!(m.Excluded&bit)});
    };
    b.updateView();host.append(b);
}
if(staff&&root.dataset.movies==='yes'){
    el('record-board-display')?.remove();el('record-screen-display')?.remove();
    viewButton('board',dock);
}
function archiveBoard(){
    if(!staff||!owner||!recordSession||archiveStop)return;
    // Only board pixels travel here. Camera and share recording never depends
    // on the teacher's local subscriptions, DOM visibility or bandwidth mode.
    let target=document.createElement('canvas');
    const stage=document.createElement('canvas');
    target.width=stage.width=1200;target.height=stage.height=1124;
    let output=target.getContext('2d',{alpha:false,willReadFrequently:true});
    const g=stage.getContext('2d',{alpha:false});
    function frame(){
        const z=view.Zoom/100;
        g.save();try{
            g.fillStyle='white';g.fillRect(0,0,1200,1124);
            g.translate((1-z)*view.X*1.2,(1-z)*view.Y*1.124);g.scale(z,z);
            if(rendered&&(isText(book)||isDeck()))g.drawImage(paper,0,0,1200,1124);
            g.drawImage(canvas,0,0);
            if(trailLayer&&trails.size)g.drawImage(trailLayer,0,0);
            for(const tag of writers.values())if(tag.tip.classList.contains('laser-dot')){
                const x=tag.point.X*1200/65535,y=tag.point.Y*1124/65535;
                g.font='bold 18px sans-serif';g.direction='rtl';g.textAlign='center';
                const w=Math.min(210,g.measureText(tag.textContent).width+20);
                const left=x>600?x-w-12:x+12,top=Math.max(0,Math.min(1092,y-16));
                g.fillStyle='#8c1833';g.fillRect(left,top,w,32);
                g.fillStyle='white';g.fillText(tag.textContent,left+w/2,top+22,w-12);
            }
        }finally{g.restore();}
    }
    let timer,track,stopped=false,failures=0,beat=false;
    function tick(){
        if(stopped)return;
        clearTimeout(timer);
        let wait=100;
        try{
            frame();wait=120;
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
            target=document.createElement('canvas');target.width=1200;target.height=1124;
            output=target.getContext('2d',{alpha:false,willReadFrequently:true});output.drawImage(stage,0,0);
        }
        const manual=typeof globalThis.CanvasCaptureMediaStreamTrack?.prototype?.requestFrame==='function';
        const next=target.captureStream(manual?0:12).getVideoTracks()[0];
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
    const dismiss=button('×',()=>{showMenu(false);trigger.focus();});dismiss.setAttribute('aria-label','بستن منو');
    el('access-title').replaceChildren(glyph('tools'),' مدیریت کلاس',dismiss);
    el('access-features').hidden=false;el('guest-entry').hidden=true;
    el('access-features').prepend('دسترسی دانش‌آموزان حاضر و تازه‌وارد');
    for(const [key,bit] of [['mic',1],['camera',2],['board',8]]){
        el(`all-${key}-cut`).remove();
        const toggle=el(`all-${key}-give`);
        toggle.setAttribute('role','switch');toggle.setAttribute('aria-checked','false');
        toggle.setAttribute('aria-label','اجازه به همه: '+el('access-'+key).querySelector('.access-name').textContent.trim());
        toggle.onclick=()=>{
            if(ready)send({Op:'group-grant',Rights:bit,Enabled:toggle.getAttribute('aria-checked')!=='true'});
        };
    }
    const settings=document.createElement('details'),heading=document.createElement('summary'),attendance=document.createElement('label');
    heading.textContent='تنظیمات کلاس';heading.style.cssText='cursor:pointer;font-weight:bold;padding:10px 0';
    if(scheduled)attendance.textContent='حضور دانش‌آموزان متصل به کلاس به‌صورت خودکار ثبت می‌شود.';
    else attendance.append(teach,' ثبت حضور بینندگان تخته هنگام تدریس بدون رسانه');
    attendance.style.display='block';settings.append(heading,el('audio-only-label'),attendance);
    el('access-features').after(settings);
    recordButton.hidden=!scheduled;recordButton.disabled=true;recordButton.title='ضبط سروری در نصب پرتال فعال نیست';recordButton.removeAttribute('aria-haspopup');recordButton.removeAttribute('aria-controls');

    el('close').hidden=false;el('close').onclick=endBell;
}
window.addEventListener('pagehide',()=>finish('خروج از کلاس'));
function connect(first){
    epoch=first?.epoch||null;
    if(first?.endsAt)bellEnd=first.endsAt*1000;
    owner=first?.owner!==false;
    if(staff&&!owner){
        el('close').hidden=recordButton.hidden=true;
        if(inviteButton)inviteButton.hidden=true;
        refreshViews();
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
        if(!ready||recordSession||!confirm('آیا رضایت حاضران و مجوز ضبط را دارید؟ میکروفون و صدای اشتراک همهٔ کاربران فعلی و بعدی، تخته و همهٔ وب‌کم‌ها و صفحه‌ها مگر موارد غیرفعال‌شده ضبط می‌شوند. فیلم پس از تأخیر به گروه کلاس ارسال می‌شود.'))return;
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
let waitRetry,waitCount=0;
async function enter(slot){
    if(opening||closed||room.recovery||epoch)return;
    opening=true;
    try{
        const pending=initialTicket;initialTicket=null;
        const result=await (pending||request(slot?'pion-open':'pion-ticket',slot?{slot}:{},AbortSignal.timeout(10000)));
        if(closed)return;
        if(result.ticket&&result.epoch){
            if(staff)el('staff-start').hidden=true;
            el('wait-message').textContent=result.period+' • '+result.subject;
            offerBook=!!slot&&staff;connect(result);return;
        }
        el('wait-message').textContent=staff?'زنگ مجاز را انتخاب کنید.':'منتظر آغاز زنگ هستید؛ ورود خودکار است.';
        if(staff)el('staff-start').hidden=false;
    }catch(e){el('wait-message').textContent=e.message;if(staff)el('staff-start').hidden=false;if(e.permanent)return;}
    finally{opening=false;}
    clearTimeout(waitRetry);
    if(!closed&&!ready&&!staff&&!document.hidden)waitRetry=setTimeout(()=>{if(!document.hidden&&!ready&&!closed&&!epoch)enter();},Math.min(6000,1800+waitCount++*500)+Math.random()*750);
}
if(scheduled){
    if(staff)recordButton.before(inviteButton=button('دعوت مهمان',async()=>{
        try{const data=await request('pion-invite',{epoch});prompt('لینک یک‌بارمصرف مهمان، معتبر تا پنج دقیقه',new URL(data.invite,location.href).href);}
        catch{info('دعوت ساخته نشد.');}
    }));
    el('join').remove();
    document.addEventListener('visibilitychange',()=>{if(!staff&&!document.hidden&&!epoch&&!closed)enter();});
    if(staff){
        const select=el('slot');
        for(const opt of [...select.options])if(opt.value&&!/^(?:[1-9][0-9]*|virtual|repeat-[a-f0-9]{32})$/.test(opt.value))opt.remove();
        select.onchange=()=>el('open').disabled=!select.value;
        el('open').onclick=()=>enter(select.value);
    }
    enter();
}else connect();
