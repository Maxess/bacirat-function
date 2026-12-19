// Real WebSocket and Unix ticket service, two simulated portal browsers.
const {fixture}=require('../../../tests/fixtures/classroom-ui.cjs');
const assert=require('node:assert/strict'),WS=require('ws'),fs=require('node:fs'),path=require('node:path'),http=require('node:http');
const {spawn}=require('node:child_process'),{setTimeout:wait}=require('node:timers/promises');
const dir=fs.mkdtempSync(path.join(require('node:os').tmpdir(),'live-ui-')),socketPath=path.join(dir,'control.sock');
const classroomScript=fs.readFileSync(process.argv[3],'utf8'),origin='https://school.fixture.test';
const service=spawn(process.argv[2],['-origin',origin,'-socket',socketPath,'-port','17896'],{stdio:'inherit'});
const sockets=[],Deadline=Math.floor(Date.now()/1000)+300;
class Socket extends WS {
    constructor(url){assert.equal(url,'wss://school.fixture.test/live/ws');super('ws://127.0.0.1:17896/live/ws',{origin});sockets.push(this);}
}
async function until(fn){for(let i=0;i<150;i++){if(fn())return;await wait(20);}throw Error('timeout: '+fn);}
async function browser(staff){
    const issue=({epoch,sid})=>new Promise((ok,fail)=>{
        const req=http.request({socketPath,path:'/ticket',method:'POST'},res=>{
            let body='';res.on('data',b=>body+=b);res.on('end',()=>ok(JSON.parse(body)));
        });
        req.on('error',fail);req.end(JSON.stringify({Lesson:'chat:demo',Epoch:epoch,User:staff?'teacher-1':'student-1',SID:sid,Staff:staff,Deadline}));
    });
    const f=fixture(staff,0,{classroomScript,socket:Socket,issue});
    Object.assign(f.elements.classroom.dataset,{api:'/?app=room&route=api',pilot:'yes'});
    f.srv.phase='live';await f.advance(2500);await until(()=>sockets.some(ws=>ws.readyState===1));return f;
}
async function run(){
    await until(()=>fs.existsSync(socketPath));
    const a=await browser(true),b=await browser(false);
    await until(()=>sockets.length===2&&sockets.every(ws=>ws.readyState===1));
    await wait(80);
    a.elements['chat-text'].value='درس آزمایشی';
    await a.elements['chat-form'].handlers.submit({preventDefault(){}});
    await until(()=>b.elements['chat-log'].children.length===1);
    assert.equal(b.elements['chat-log'].children[0].children[1].textContent,'درس آزمایشی');
    assert.ok(!a.requests.some(r=>r.action==='chat'));
    console.log('PASS portal browser → Go → pupil (no PHP chat request)');
}
run().catch(e=>{console.error(e);process.exitCode=1}).finally(()=>{sockets.forEach(s=>s.terminate());service.kill();service.once('exit',()=>fs.rmSync(dir,{recursive:true,force:true}))});
