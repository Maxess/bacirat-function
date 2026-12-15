// PORTAL_FIXTURE points to a disposable overlay's online-classroom directory.
// Render teacher.html and student.html with portal-fixture.php first.
const fs=require('node:fs'),path=require('node:path'),assert=require('node:assert/strict');
module.exports=async function test(browser,origin,ticket,fixture){
    const read=name=>fs.readFileSync(path.join(fixture,name),'utf8');
    const errors=[],requests=[];
    let started=false;
    async function enter(role){
        const p=await browser.newPage();
        p.on('pageerror',err=>errors.push(err));
        await p.setRequestInterception(true);
        p.on('request',async req=>{
            const route=new URL(req.url()).pathname;
            const reply=(contentType,body)=>req.respond({contentType,body});
            if(route==='/ticket'){
                const body=JSON.parse(req.postData());requests.push(body.action);
                if(body.action==='pion-close'){
                    assert.equal(role,'teacher');assert.equal(body.epoch,'test');
                    return reply('application/json',JSON.stringify({ok:true,...await ticket(role,'retire')}));
                }
                if(body.action==='pion-open'&&role==='teacher'&&body.slot==='11')started=true;
                if(!started)return reply('application/json',JSON.stringify({ok:true,waiting:true}));
                return reply('application/json',JSON.stringify({ok:true,epoch:'test',period:'زنگ ۱',subject:'ریاضی',...await ticket(role==='student'?'student-1':role)}));
            }
            if(route==='/pion-room.js')return reply('application/javascript',read('assets/pion-room.js'));
            if(route==='/classroom.css')return reply('text/css',read('assets/classroom.css'));
            return reply('text/html; charset=utf-8',`<!doctype html><html dir="rtl" lang="fa"><link rel="stylesheet" href="/classroom.css"><script type="module" src="/pion-room.js"></script><main class="school-main room-main">${read(role+'.html')}</main></html>`);
        });
        await p.goto(origin);
        if(role==='teacher'){
            await p.waitForSelector('#staff-start:not([hidden])',{timeout:4000});
            await p.select('#slot','11');await p.click('#open');
        }
        await p.waitForSelector('#live-panel:not([hidden])',{timeout:5000});
        return p;
    }
    try{
        const a=await enter('teacher'), b=await enter('student');
        await a.waitForFunction(()=>document.querySelectorAll('#people li').length===2);
        await a.evaluate(()=>{document.querySelector('#chat-text').value='سلام';document.querySelector('#chat-form').requestSubmit();});
        await b.waitForFunction(()=>document.querySelector('#chat-log').textContent.includes('سلام'));
        await a.evaluate(()=>document.querySelectorAll('.board-toolbar button')[1].click());
        await b.waitForFunction(()=>document.querySelector('.board-toolbar').textContent.includes('۲'));
        await a.evaluate(()=>document.querySelector('#board-ink').scrollIntoView({block:'center'}));
        const box=await a.$eval('#board-ink',e=>e.getBoundingClientRect().toJSON());
        assert.ok(box.width>100&&box.height>60);
        await a.mouse.move(box.left+20,box.top+20);await a.mouse.down();
        await a.mouse.move(box.left+80,box.top+50,{steps:5});await a.mouse.up();
        await b.waitForFunction(()=>document.querySelector('#board-ink').getContext('2d').getImageData(0,0,1280,800).data.some(v=>v),{timeout:3000});
        await a.evaluate(()=>[...document.querySelectorAll('.board-toolbar button')].find(b=>b.textContent==='بازگشت قلم').click());
        await b.waitForFunction(()=>!document.querySelector('#board-ink').getContext('2d').getImageData(0,0,1280,800).data.some(v=>v),{timeout:3000});
        console.log('PASS real pointer stroke and remote undo');
        await a.click("#board-zoom-in");
        await b.waitForFunction(()=>document.querySelector("#board-stage").style.transform==="scale(1.25)",{timeout:3000});
        assert.ok(await a.$eval("#people",n=>n.textContent.includes("مینا امینی")&&!!n.querySelector("button svg")));
        await a.click("#board-zoom");
        await a.click('#toggle-access');
        await a.waitForSelector('#all-mic-give',{visible:true,timeout:3000});
        await a.click('#all-mic-give');
        await b.waitForFunction(()=>!document.querySelector('#microphone').disabled);
        await a.evaluate(()=>document.querySelector('#microphone').click());
        await b.waitForFunction(()=>document.querySelector('#audio-tracks audio')?.currentTime>0,{timeout:8000});
        a.once('dialog',d=>d.accept());
        await a.evaluate(()=>document.querySelector('#record-start').click());
        await a.waitForFunction(()=>document.querySelector('#record-start').textContent.includes('توقف'),{timeout:3000});
        await a.evaluate(()=>document.querySelector('#camera').click());
        await b.waitForFunction(()=>document.querySelector('#camera-strip video')?.videoWidth>0,{timeout:8000});
        await b.evaluate(()=>document.querySelector('#audio-only').click());
        await b.waitForFunction(()=>!document.querySelector('#camera-strip video')&&!!document.querySelector('#audio-tracks audio'));
        assert.deepEqual(requests,['pion-ticket','pion-open','pion-ticket']);assert.deepEqual(errors,[]);
        await new Promise(ok=>setTimeout(ok,1200));
        a.once('dialog',d=>d.accept());
        await a.evaluate(()=>document.querySelector('#close').click());
        await b.waitForFunction(()=>document.querySelector('#notice').textContent.includes('پایان'),{timeout:5000});
        for(const p of [a,b]){await p.waitForSelector("#class-ended[open] a",{visible:true});await p.keyboard.press("Escape");assert.ok(await p.$("#class-ended[open] svg"));}
        await a.waitForSelector('#class-ended a[download]',{timeout:5000});
        const summary=await ticket('teacher','report');
        assert.ok(summary.Active>=1&&summary.Seconds['student-1']>=1&&summary.First['student-1']>0);
        console.log('PASS portal close and Go attendance summary');
        console.log('PASS portal template: chat, page, grant, microphone, camera, audio only; bell start + two admissions, no status polling');
    }finally{errors.forEach(e=>console.error(e));}
};
