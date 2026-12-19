// PORTAL_FIXTURE points to a disposable overlay's online-classroom directory.
// Render teacher.html and student.html with portal-fixture.php first.
const fs=require('node:fs'),path=require('node:path'),assert=require('node:assert/strict');
module.exports=async function test(browser,origin,ticket,fixture){
    const read=name=>fs.readFileSync(path.join(fixture,name),'utf8');
    const errors=[],requests=[];
    let started=false;
    const selected={};
    const bookBytes={teacher:0,student:0};
    async function enter(role){
        const p=await browser.newPage();
        p.on('pageerror',err=>errors.push(err));
        await p.setRequestInterception(true);
        p.on('request',async req=>{
            const route=new URL(req.url()).pathname;
            const reply=(contentType,body)=>req.respond({contentType,body});
            if(route==='/clip'&&process.env.TEST_WEBM)return reply('video/webm',fs.readFileSync(process.env.TEST_WEBM));
            if(route==='/pdf'&&process.env.PDF_CASE){
                const file=new URL(req.url()).searchParams.get('name');
                if(!['runtime/pdf.min.mjs','runtime/pdf.worker.min.mjs'].includes(file))return req.abort();
                return reply('text/javascript',fs.readFileSync(path.join(process.env.PDF_CASE,file)));
            }
            if(route==='/ticket'){
                const body=JSON.parse(req.postData());
                if(body.action==='pion-document'&&process.env.PDF_CASE){
                    const bytes=fs.readFileSync(path.join(process.env.PDF_CASE,'sample.pdf'));
                    assert.ok(body.length<=1048576&&body.offset>=0);
                    selected[role]=body.book;
                    bookBytes[role]+=bytes.subarray(body.offset,body.offset+body.length).byteLength;
                    return req.respond({contentType:'application/pdf',headers:{'X-Book-Size':String(bytes.length),'X-Book-Edition':'test'},body:bytes.subarray(body.offset,body.offset+body.length)});
                }
                if(body.action==='pion-books')return reply('application/json',JSON.stringify({ok:true,linked:'text-a',subject:'ریاضی',items:[
                    {id:'text-a',name:'ریاضی',grade:7,label:'هفتم',code:'705'},{id:'text-b',name:'علوم',grade:8,label:'هشتم',code:'806'}]}));
                if(body.action==='pion-select')return reply('application/json',JSON.stringify({ok:true,book:body.book}));
                requests.push(body.action);
                if(body.action==='pion-close'){
                    assert.equal(role,'teacher');assert.equal(body.epoch,'test');
                    return reply('application/json',JSON.stringify({ok:true,...await ticket(role,'retire')}));
                }
                if(body.action==='pion-open'&&role==='teacher'&&body.slot==='11')started=true;
                if(!started)return reply('application/json',JSON.stringify({ok:true,waiting:true}));
                return reply('application/json',JSON.stringify({ok:true,recording:!!body.record,epoch:'test',period:'زنگ ۱',subject:'ریاضی',...await ticket(role==='student'?'student-1':role,body.record?'record-ticket':'ticket')}));
            }
            if(route==='/pion-room.js')return reply('application/javascript',read('assets/pion-room.js'));
            if(route==='/classroom.css')return reply('text/css',read('assets/classroom.css'));
            return reply('text/html; charset=utf-8',`<!doctype html><html dir="rtl" lang="fa"><link rel="stylesheet" href="/classroom.css"><script type="module" src="/pion-room.js"></script><main class="school-main room-main">${read(role+'.html')}</main></html>`);
        });
        if(role==='student')await p.evaluateOnNewDocument(()=>Object.defineProperty(navigator.mediaDevices,'getDisplayMedia',{value:undefined}));
        if(process.env.CHECK_SCREEN_LAYERS&&role==='student')await p.evaluateOnNewDocument(()=>{
            const stats=RTCPeerConnection.prototype.getStats;
            RTCPeerConnection.prototype.getStats=async function(...args){
                const rows=new Map(await stats.apply(this,args));
                if(window.forceSlow)rows.set('test',{type:'candidate-pair',nominated:true,currentRoundTripTime:.7});
                return rows;
            };
            window.subscribed=[];
            const send=WebSocket.prototype.send;
            WebSocket.prototype.send=function(data){
                const msg=JSON.parse(data);
                if(msg.Op==='subscribe')subscribed.push(msg.Rights);
                return send.call(this,data);
            };
        });
        if(process.env.SCREEN_SYNC)await p.evaluateOnNewDocument(()=>{
            window.testPCs=[];
            window.RTCPeerConnection=class extends RTCPeerConnection{constructor(...args){super(...args);testPCs.push(this);}};
        });
        let startedAt=performance.now();
        await p.goto(origin);
        if(role==='teacher'){
            await p.waitForSelector('#staff-start:not([hidden])',{timeout:4000});
            await p.select('#slot','11');startedAt=performance.now();await p.click('#open');
        }
        await p.waitForSelector('#live-panel:not([hidden])',{timeout:5000});
        console.log('local admission to live panel ms',role,Math.round(performance.now()-startedAt));
        return p;
    }
    try{
        const a=await enter('teacher');
        assert.equal(await a.$('#join'),null);
        const library='#lesson-library div button';
        await a.waitForSelector(library,{visible:true,timeout:4000});
        assert.match(await a.$eval(library,n=>n.textContent),/705/);
        await a.click(library+':nth-child(2)');await a.click(library+':nth-child(2)');
        assert.match(await a.$eval(library,n=>n.textContent),/806/);
        await a.click('#lesson-library > button');
        for(const width of [360,1366,800]){
            await a.setViewport({width,height:width===800?600:820});
            await a.evaluate(()=>new Promise(done=>requestAnimationFrame(()=>requestAnimationFrame(done))));
            const shape=await a.evaluate(()=>{
                const r=id=>document.getElementById(id).getBoundingClientRect();
                const frame=r("classroom"),scroll=r("board-scroll");
                if(innerWidth>=1024){
                    if(Math.abs(frame.width-innerWidth*.95)>1||Math.abs(frame.height-innerHeight*.95)>1||document.documentElement.scrollHeight>innerHeight+1||document.documentElement.scrollWidth>innerWidth+1)throw Error("desktop frame overflow");
                }else if(Math.abs(scroll.height-scroll.width*1067.8/1200)>1)throw Error("mobile board height");
                const bar=document.querySelector('.board-toolbar');if(bar.scrollWidth>bar.clientWidth+1)throw Error('toolbar overflow');
                return [r('board-ink').width/r('board-ink').height,r('people-panel').x,r('board').x,r('chat-panel').x,r('board-footer').top>=r('board-ink').bottom-1];
            });
            console.log('layout',width,shape);assert.ok(Math.abs(shape[0]-1200/1124)<.01&&shape[4]);
            if(width===1366)assert.ok(shape[1]<shape[2]&&shape[2]<shape[3]);
        }
        await a.click('#board-expand');
        const b=await enter('student');
        await a.waitForSelector('#board-join-toast',{visible:true,timeout:4000});
        assert.ok(await b.$eval('#screen-toggle',n=>n.hidden));
        await b.evaluate(()=>{document.querySelector('#chat-text').value='سلام '.repeat(40);document.querySelector('#chat-form').requestSubmit();});
        await a.waitForSelector('#board-chat-preview',{visible:true,timeout:3000});
        await a.click('#board-chat-preview');
        assert.ok(await a.$eval('#board-chat-full',n=>n.textContent.length>100));
        await a.waitForSelector('#board-join-toast',{hidden:true,timeout:2600});
        await a.click('#board-chat-close');
        await b.evaluate(()=>{document.querySelector('#chat-text').value='پیام دوم';document.querySelector('#chat-form').requestSubmit();});
        await a.waitForSelector('#board-chat-preview',{visible:true,timeout:2000});
        const shown=Date.now();await a.waitForSelector('#board-chat-toast',{hidden:true,timeout:3600});
        assert.ok(Date.now()-shown>2700);await a.click('#board-expand');
        console.log('PASS fullscreen join and message preview, unsupported sharing hidden');
        await a.waitForFunction(()=>document.querySelectorAll('#people li').length===2);
        await a.evaluate(()=>{document.querySelector('#chat-text').value='سلام';document.querySelector('#chat-form').requestSubmit();});
        await b.waitForFunction(()=>document.querySelector('#chat-log').textContent.includes('سلام'));
        async function jump(value){
            await a.$eval('#board-page-number',(n,v)=>{n.value=v;n.form.requestSubmit();},value);
        }
        await jump('۱۰۰');
        await b.waitForFunction(()=>document.querySelector('#board-footer').textContent.includes('۱۰۰'));
        await jump('2');
        await b.waitForFunction(()=>document.querySelector('#board-footer').textContent.includes('۲'));
        await a.evaluate(()=>document.querySelector('#board-ink').scrollIntoView({block:'center'}));
        await a.evaluate(()=>new Promise(done=>requestAnimationFrame(()=>requestAnimationFrame(done))));
        const box=await a.$eval('#board-ink',e=>e.getBoundingClientRect().toJSON());
        assert.ok(box.width>100&&box.height>60);
        const touch=await a.createCDPSession();
        await touch.send('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:5});
        const gesture=async(type,d=0,offset=0)=>touch.send('Input.dispatchTouchEvent',{type,touchPoints:d?[-1,1].map((sign,id)=>({id:id+1,x:box.left+box.width/2+sign*d+offset,y:box.top+box.height/2})):[]});
        await gesture('touchStart',25);await gesture('touchMove',50,10);await gesture('touchEnd');
        await b.waitForFunction(()=>document.querySelector('#board-stage').style.transform==='scale(2)',{timeout:3000});
        await gesture('touchStart',50);await gesture('touchMove',20);await gesture('touchEnd');
        await b.waitForFunction(()=>document.querySelector('#board-stage').style.transform==='scale(1)',{timeout:3000});
        await touch.send('Emulation.setTouchEmulationEnabled',{enabled:false});
        console.log('PASS two-finger zoom + pan and reset');
        await a.evaluate(()=>{document.querySelector('#board-laser').click();document.querySelector('#pen-width').value=12;});
        await a.mouse.move(box.left+35,box.top+325);
        assert.equal(await a.$('#laser-trail'),null);
        await a.mouse.down();
        await b.waitForSelector('.laser-name',{visible:true,timeout:3000});
        assert.equal(await b.$eval('.ink-tip.laser-dot',n=>getComputedStyle(n).display),'none');
        assert.equal(await b.$eval('.laser-name',e=>e.textContent),'مدرس');
        await a.mouse.move(box.left+145,box.top+355,{steps:12});await a.mouse.up();
        await b.waitForSelector('#laser-trail');
        await b.waitForFunction(()=>document.querySelector('#laser-trail').getContext('2d').lineWidth===12,{timeout:2000});
        const trail=()=>document.querySelector('#laser-trail').getContext('2d').getImageData(0,0,1200,1124).data.some(v=>v);
        await b.waitForFunction(trail,{timeout:1500});
        const traceTime=await b.evaluate(async()=>{
            const c=document.querySelector('#laser-trail').getContext('2d'),start=performance.now();
            do{
                await new Promise(ok=>setTimeout(ok,150));
                const data=new Uint32Array(c.getImageData(0,0,1200,1124).data.buffer);
                if(!data.some(v=>v))break;
            }while(performance.now()-start<4500);
            return performance.now()-start;
        });
        console.log('remaining trail ms',traceTime);assert.ok(traceTime>900&&traceTime<2700);
        console.log('PASS two-second transient laser');
        await a.evaluate(()=>{document.querySelector('#board-pen').click();document.querySelector('#pen-width').value=12;});
        await a.mouse.move(box.left+20,box.top+320);
        await b.waitForSelector('.ink-tip',{timeout:3000});
        assert.ok(!await b.$eval('#board-ink',c=>c.getContext('2d').getImageData(0,0,1200,1124).data.some(v=>v)));
        await a.mouse.down();
        await new Promise(resolve=>setTimeout(resolve,130));
        await a.mouse.move(box.left+80,box.top+350,{steps:5});
        await b.waitForFunction(()=>document.querySelector(".ink-writer")?.textContent==="مدرس",{polling:30,timeout:2500});
        await b.waitForFunction(()=>document.querySelector("#board-ink + canvas")?.getContext("2d").getImageData(0,0,1200,1124).data.some(v=>v),{polling:30,timeout:2500});
        assert.equal(await a.$$eval('.board-toolbar button[data-ink]',nodes=>nodes.length),5);
        console.log('PASS live preview with author and swatches before pointer up');
        await a.mouse.up();
        await b.waitForFunction(()=>document.querySelector('#board-ink').getContext('2d').getImageData(0,0,1200,1124).data.some(v=>v),{timeout:3000});
        await a.evaluate(()=>document.querySelector('#board-eraser').click());
        await a.mouse.move(box.left+50,box.top+335);await a.mouse.down();await a.mouse.move(box.left+150,box.top+390,{steps:6});await a.mouse.up();
        const hasInk=()=>document.querySelector('#board-ink').getContext('2d').getImageData(0,0,1200,1124).data.some(v=>v);
        await b.waitForFunction(()=>!document.querySelector('#board-ink').getContext('2d').getImageData(0,0,1200,1124).data.some(v=>v),{timeout:3000});
        await a.evaluate(()=>document.querySelector('[title="بازگشت قلم"]').click());
        await b.waitForFunction(hasInk,{timeout:3000});
        await a.$eval('.board-toolbar',n=>n.scrollIntoView({block:'center'}));
        await a.click('#board-colors');await a.click('button[data-ink="2"]');
        assert.equal(await a.$eval('#board-colors',n=>n.getAttribute('aria-expanded')),'false');
        await a.evaluate(()=>[...document.querySelectorAll('.board-toolbar button')].find(b=>b.textContent==='بازگشت قلم').click());
        await b.waitForFunction(()=>!document.querySelector('#board-ink').getContext('2d').getImageData(0,0,1200,1124).data.some(v=>v),{timeout:3000});
        console.log('PASS real pointer stroke and remote undo');
        await a.click("#board-zoom-in");
        await b.waitForFunction(()=>document.querySelector("#board-stage").style.transform==="scale(1.25)",{timeout:3000});
        assert.ok(await a.$eval("#people",n=>n.textContent.includes("مینا امینی")&&!!n.querySelector("button svg")));
        await a.click("#board-zoom");
        assert.equal(await b.$$("#screen-panel video").then(x=>x.length),0);
        assert.ok(await a.$("#people [data-minutes]"));
        await a.evaluate(()=>document.querySelector('#screen-toggle').click());
        await b.waitForFunction(()=>document.querySelector('#screen-panel video')?.videoWidth>0,{timeout:8000});
        assert.equal(await b.$$eval('#screen-panel video',nodes=>nodes.length),1);
        if(process.env.CHECK_SCREEN_LAYERS){
            await b.evaluate(()=>{window.high=document.querySelector('#screen-panel video');window.forceSlow=true;});
            await b.waitForFunction(()=>{
                const v=document.querySelector('#screen-panel video');
                return subscribed.includes(128)&&v!==high&&v?.videoWidth>0&&v.videoWidth<=640;
            },{timeout:32000});
            await b.evaluate(()=>{window.small=document.querySelector('#screen-panel video');window.forceSlow=false;});
            await b.waitForFunction(()=>{
                const v=document.querySelector('#screen-panel video');
                return subscribed.at(-1)===4&&v!==small&&v?.videoWidth>0;
            },{timeout:24000});
            console.log('PASS linked screens with injected RTT: high, low, high',await b.evaluate(()=>subscribed));
        }
        await a.evaluate(()=>document.querySelector('#screen-toggle').click());
        await b.waitForSelector('#screen-panel[hidden]',{timeout:5000});
        async function presentImage(){
            await a.evaluate(async()=>{
                const c=document.createElement('canvas');c.width=c.height=48;
                const g=c.getContext('2d');g.fillStyle='red';g.fillRect(0,0,48,48);
                const file=new File([await new Promise(ok=>c.toBlob(ok))],'sample.png',{type:'image/png'});
                const click=HTMLInputElement.prototype.click;
                HTMLInputElement.prototype.click=function(){const dt=new DataTransfer();dt.items.add(file);this.files=dt.files;this.dispatchEvent(new Event('change'));};
                document.querySelector('#present-file').click();HTMLInputElement.prototype.click=click;
            });
            await b.waitForFunction(()=>{const p=document.querySelector('#board-paper').getContext('2d').getImageData(640,400,1,1).data;return p[0]>180&&p[1]<80;},{timeout:8000});
        }
        await presentImage();
        await b.click('#full-file');
        await b.waitForSelector('#board.expanded',{timeout:3000});
        await a.click('#full-file');await a.waitForSelector('#board.expanded');
        await a.click('#focus-file');await a.waitForSelector('.board-toolbar',{hidden:true,timeout:2000});await a.click('#focus-file');
        await a.click('#close-file');
        await b.waitForSelector('#board:not(.expanded)',{timeout:3000});
        if(process.env.TEST_WEBM){
            await a.evaluate(async()=>{
                const file=new File([await (await fetch('/clip')).blob()],'sample.webm',{type:'video/webm'});
                const click=HTMLInputElement.prototype.click;
                HTMLInputElement.prototype.click=function(){const dt=new DataTransfer();dt.items.add(file);this.files=dt.files;this.dispatchEvent(new Event('change'));};
                document.querySelector('#present-file').click();HTMLInputElement.prototype.click=click;
            });
            await a.waitForSelector('#movie-timeline input',{visible:true,timeout:5000});
            await a.evaluate(()=>{const n=document.querySelector('#movie-timeline input');n.value=12;n.dispatchEvent(new Event('input'));});
            await a.waitForFunction(()=>document.querySelector('#movie-timeline bdi').textContent.startsWith('0:12'),{timeout:3000});
            await a.click('#close-file');
            console.log('PASS movie seek and pupil fullscreen');
        }
        console.log('PASS remote file presentation');
        if(process.env.PDF_CASE){
            await a.evaluate(()=>document.querySelector('[title="کتاب درس"]').click());
            await a.waitForSelector(library);await a.click(library);
            await b.waitForFunction(()=>document.querySelector('#board-stage.has-document')&&document.querySelector('#board-footer'),{timeout:6000});
            if(process.env.LONG_BOOK){
                console.log('book first page bytes',bookBytes,fs.statSync(path.join(process.env.PDF_CASE,'sample.pdf')).size);
                await jump('۱۰۰');
                await b.waitForFunction(()=>document.querySelector('#board-stage.has-document')&&document.querySelector('#board-footer').textContent.includes('۱۰۰'),{timeout:6000});
            }
            await a.evaluate(()=>document.querySelector('[title="بستن کتاب"]').click());
            await b.waitForSelector('#board-stage:not(.has-document)',{timeout:4000});
            assert.deepEqual(selected,{teacher:'text-a',student:'text-a'});
            await a.evaluate(()=>document.querySelector('[title="کتاب درس"]').click());
            await a.waitForSelector(library);await a.click(library+':nth-child(2)');await a.click(library+':nth-child(2)');await a.click(library);
            await b.waitForSelector('#board-stage.has-document',{timeout:6000});
            assert.deepEqual(selected,{teacher:'text-b',student:'text-b'});
            await a.evaluate(()=>document.querySelector('[title="بستن کتاب"]').click());
            await b.waitForSelector('#board-stage:not(.has-document)',{timeout:4000});
            if(process.env.LONG_BOOK){
                const [file]=await Promise.all([a.waitForFileChooser(),a.click("#present-file")]);
                await file.accept([path.join(process.env.PDF_CASE,"sample.pdf")]);
                await a.waitForFunction(()=>document.querySelector('#close-file:not([hidden])'),{timeout:7000});
                await jump('100');
                await b.waitForFunction(()=>document.querySelector('#board-footer').textContent.includes('فایل • ۱۰۰'),{timeout:7000});
                await a.click('#close-file');
            }
            console.log('PASS PDF.js textbook and navigation');
        }
        await a.click('#toggle-access');
        await a.waitForSelector('#all-mic-give',{visible:true,timeout:3000});
        assert.equal(await a.$('#all-mic-cut'),null);
        for(const on of [true,false,true]){
            await a.waitForSelector('#all-mic-give:enabled');await a.click('#all-mic-give');
            await b.waitForFunction(on=>document.querySelector('#microphone').disabled!==on,{timeout:3000},on);
            assert.ok(await a.$eval('#microphone',n=>!n.disabled));
        }
        for(const key of ['camera','board'])for(const state of ['true','false']){
            const selector='#all-'+key+'-give';
            await a.waitForSelector(selector+':enabled');await a.click(selector);
            await a.waitForSelector(selector+'[aria-checked="'+state+'"]',{timeout:3000});
        }
        console.log('PASS group access on/off/on, teacher exempt');
        await b.waitForFunction(()=>!document.querySelector('#microphone').disabled);
        await a.evaluate(()=>document.querySelector('#microphone').click());
        await b.waitForFunction(()=>document.querySelector('#audio-tracks audio')?.currentTime>0,{timeout:8000});
        if(process.env.SCREEN_SYNC){
            await b.waitForFunction(()=>testPCs.filter(pc=>pc.connectionState==='connected'&&
                pc.getReceivers().filter(r=>r.track.kind==='audio').length===3&&
                pc.getReceivers().some(r=>r.track===document.querySelector('#audio-tracks audio').srcObject.getAudioTracks()[0])).length===1,{timeout:8000});
            console.log('PASS active microphone on one three-track Opus transport');
        }
        if(process.env.MOVIE_TEST){
            assert.equal(await a.$eval('[data-movie-view=board]',n=>{n.click();return n.getAttribute('aria-pressed')}),'true');
            a.once('dialog',d=>d.accept());
            await a.evaluate(()=>document.querySelector('#record-start').click());
            await b.waitForFunction(()=>document.querySelector('#status-dot[data-recording=yes]'),{timeout:8000});
            await b.waitForFunction(()=>document.querySelector('#audio-tracks audio')?.currentTime>0,{timeout:8000});
        }
        if(process.env.MOVIE_TEST){
            await a.waitForSelector('[data-movie-view=board]:enabled');
            await presentImage();
            await a.waitForSelector('[data-movie-view=screen][aria-pressed=false]',{timeout:4000});
            const rect=await a.$eval('#board-ink',c=>{c.scrollIntoView({block:'center'});return c.getBoundingClientRect().toJSON()});
            await a.evaluate(()=>document.querySelector('#board-pen').click());
            await a.mouse.move(rect.left+rect.width*.4,rect.top+rect.height*.5);await a.mouse.down();
            await a.mouse.move(rect.left+rect.width*.6,rect.top+rect.height*.5,{steps:8});await a.mouse.up();
            await b.waitForFunction(hasInk,{timeout:3000});
            await a.evaluate(()=>{document.querySelector('#board-laser').click();document.querySelector('#pen-width').value=12;});
            await a.mouse.move(rect.left+rect.width*.04,rect.top+rect.height*.32);await a.mouse.down();
            await a.mouse.move(rect.left+rect.width*.04,rect.top+rect.height*.68,{steps:24});await a.mouse.up();
            await new Promise(ok=>setTimeout(ok,3800));await a.click('#close-file');
            console.log('PASS live file ink with separate share excluded');
        }
        await a.evaluate(()=>document.querySelector('#camera').click());
        await b.waitForFunction(()=>document.querySelector('#camera-strip video')?.videoWidth>0,{timeout:8000});
        if(process.env.CHECK_LAYERS){
            await b.evaluate(()=>{window.originalAudio=document.querySelector('#audio-tracks audio').srcObject.getAudioTracks()[0];});
            for(const width of [240,640,240,640]){
                await b.addStyleTag({content:`#camera-strip figure{width:${width}px!important;min-width:${width}px!important;max-width:${width}px!important}`});
                await b.waitForFunction(width=>{
                    const decoded=document.querySelector('#camera-strip video')?.videoWidth;
                    return decoded>0&&(width<340?decoded<=320:decoded>320);
                },{timeout:10000},width);
                assert.ok(await b.evaluate(()=>originalAudio===document.querySelector('#audio-tracks audio').srcObject.getAudioTracks()[0]));
                console.log('camera tile / decoded width',width,await b.$eval('#camera-strip video',v=>v.videoWidth));
            }
        }
        if(process.env.MOVIE_TEST){
            assert.equal(await b.$('[data-movie-view]'),null);
            assert.ok(await a.$eval('#camera-strip figure',n=>n.querySelector('button').getBoundingClientRect().top>=n.querySelector('video').getBoundingClientRect().bottom));
            for(const key of ['camera','board']){
                const selector=`[data-movie-view=${key}]`;
                for(const state of ['false','true']){
                    await a.$eval(selector,n=>n.click());
                    await a.waitForFunction((selector,state)=>document.querySelector(selector)?.getAttribute('aria-pressed')===state,{},selector,state);
                }
            }
        }
        if(process.env.SCREEN_SYNC){
            await a.evaluate(async()=>{
                document.querySelector('#microphone').click();
                const c=document.createElement('canvas');c.width=960;c.height=540;
                const ctx=c.getContext('2d',{willReadFrequently:true}),audio=new AudioContext();await audio.resume();
                const dest=audio.createMediaStreamDestination(),osc=audio.createOscillator(),gain=audio.createGain();
                gain.gain.value=0;osc.connect(gain).connect(dest);osc.start();
                const stream=c.captureStream(0);stream.addTrack(dest.stream.getAudioTracks()[0]);
                const start=performance.now();
                setInterval(()=>{
                    const elapsed=performance.now()-start,on=Math.floor(elapsed/2000)%2;
                    ctx.fillStyle=on?'white':'black';ctx.fillRect(0,0,1280,720);
                    ctx.fillStyle='red';ctx.fillRect(elapsed%1200,0,60,80);stream.getVideoTracks()[0].requestFrame();gain.gain.value=on*.3;
                },83);
                navigator.mediaDevices.getDisplayMedia=async()=>stream;
                document.querySelector('#screen-toggle').click();
            });
            await b.waitForFunction(()=>document.querySelector('#screen-panel video')?.videoWidth>0,{timeout:8000});
            const count=await b.evaluate(async()=>{
                const video=document.querySelector('#screen-panel video');video.scrollIntoView();let count=0;
                const tick=()=>{count++;video.requestVideoFrameCallback(tick);};tick();
                await new Promise(resolve=>setTimeout(resolve,24200));return {painted:count,decoded:video.webkitDecodedFrameCount,total:video.getVideoPlaybackQuality().totalVideoFrames};
            });
            console.log('screen frames',count);assert.ok(count.total>200);
            for(const page of [a,b])console.log(await page.evaluate(async()=>{
                const rows=[];
                for(const pc of testPCs)if(pc.connectionState==='connected')(await pc.getStats()).forEach(r=>{
                    if(r.kind==='video'&&['inbound-rtp','outbound-rtp'].includes(r.type))rows.push([r.type,r.frameWidth,r.framesSent,r.framesDecoded,r.framesDropped,r.qualityLimitationReason,r.packetsLost,r.totalPacketSendDelay,r.packetsSent]);
                });return rows;
            }));
        }
        await b.evaluate(()=>document.querySelector('#audio-only').click());
        await b.waitForFunction(()=>!document.querySelector('#camera-strip video')&&!!document.querySelector('#audio-tracks audio'));
        assert.deepEqual(requests,['pion-ticket','pion-open','pion-ticket',...(process.env.MOVIE_TEST?['pion-ticket']:[])]);assert.deepEqual(errors,[]);
        await new Promise(ok=>setTimeout(ok,1200));
        a.once('dialog',d=>d.accept());
        await a.evaluate(()=>document.querySelector('#close').click());
        await b.waitForFunction(()=>document.querySelector('#notice').textContent.includes('پایان'),{timeout:5000});
        for(const p of [a,b]){await p.waitForSelector("#class-ended[open] a",{visible:true});await p.keyboard.press("Escape");assert.ok(await p.$("#class-ended[open] svg"));}
        const summary=await ticket('teacher','report');
        assert.ok(summary.Active>=1&&summary.Seconds['student-1']>=1&&summary.First['student-1']>0);
        console.log('PASS portal close and Go attendance summary');
        console.log('PASS portal template: chat, page, grant, microphone, camera, audio only; bell start + two admissions, no status polling');
    }finally{errors.forEach(e=>console.error(e));}
};
