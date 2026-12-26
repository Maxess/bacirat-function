// Linux loopback signalling benchmark only; neither endpoint publishes media.
const fs=require('node:fs'),path=require('node:path'),os=require('node:os'),http=require('node:http');
const {spawn,execFileSync}=require('node:child_process'),{setTimeout:wait}=require('node:timers/promises');
const WS=require('ws'),{randomBytes}=require('node:crypto');
const [baci,galene,duration='60']=process.argv.slice(2),seconds=Number(duration);
const hz=Number(execFileSync('getconf',['CLK_TCK'])),origin='https://lab.example.test';
async function run(gal,wire=0){
 const dir=fs.mkdtempSync(path.join(os.tmpdir(),'compare-')),socketPath=path.join(dir,'control.sock');
 const password=randomBytes(16).toString('hex'),port=gal?18967:18966;
 for(const d of ['data','groups','static']) fs.mkdirSync(path.join(dir,d));
 fs.writeFileSync(path.join(dir,'groups/test.json'),JSON.stringify({'wildcard-user':{password,permissions:'message'}}));
 const child=spawn(path.resolve(gal?galene:baci),gal?['-insecure','-turn','','-http',`127.0.0.1:${port}`]:['-port',String(port),'-origin',origin,'-socket',socketPath],{cwd:dir,stdio:['ignore','ignore','inherit']});
 const exit=new Promise(resolve=>{child.once('exit',resolve);child.once('error',resolve)});
 let source;const sockets=[],sent=[],latency=[];let bytes=0,peak=0,broken=false;
 function sample(){const base=`/proc/${child.pid}/`;const stats=fs.readFileSync(base+'stat','utf8').split(' ');peak=Math.max(peak,+fs.readFileSync(base+'status','utf8').match(/VmRSS:\s+(\d+)/)[1]);return +stats[13]+ +stats[14]}
 const Deadline=Math.floor(Date.now()/1000)+seconds+120;
 function ticket(id){return new Promise((resolve,reject)=>{const req=http.request({socketPath,path:'/ticket',method:'POST'},res=>{let data='';res.on('data',d=>data+=d);res.on('end',()=>res.statusCode===200?resolve(data):reject(Error('ticket')))});req.on('error',reject);req.end(JSON.stringify({Lesson:'test',Epoch:'one',User:id,SID:'PA_'+id,Staff:!sockets.length,Deadline}))})}
 try{
 await wait(400);
 for(let i=0;i<31;i++){
 const id=randomBytes(16).toString('hex'),auth=gal?null:JSON.stringify({...JSON.parse(await ticket(id)),ChatWire:wire});if(!i)source=id;
 await new Promise((ok,fail)=>{
 const ws=new WS(`ws://127.0.0.1:${port}/${gal?'ws':'live/ws'}`,gal?{}:{origin});sockets.push(ws);
 const timer=setTimeout(()=>fail(Error('join timeout')),4000);timer.unref();
 ws.on('error',fail);ws.on('close',()=>{broken=true;fail(Error('closed'))});
 ws.on('open',()=>ws.send(auth||JSON.stringify({type:'handshake',version:['2'],id})));
 let count=0;
 ws.on('message',data=>{
 const m=JSON.parse(data);
 if(m.type==='handshake')ws.send(JSON.stringify({type:'join',kind:'join',group:'test',username:id,password}));
 if(m.type==='ping')ws.send('{"type":"pong"}');
 if(m.type==='joined'&&m.kind!=='join')return fail(Error(m.error||m.kind));
 if(m.Snapshot||m.type==='joined'){clearTimeout(timer);ok()}
 if(m.type==='chat'||m.Event?.Kind===4||Array.isArray(m)){if((m.source??m[1]??m.Event.Member.User)!==source)broken=true;if((m.value??m[2]??m.Event.Text)!=='درس '+count)broken=true;bytes+=data.length;latency.push(performance.now()-sent[count++]);}
 });});}
 await wait(300);const start=performance.now(),cpu=sample();
 for(let i=0;i<seconds;i++){
 const text='درس '+i;sent.push(performance.now());sockets[0].send(JSON.stringify(gal?{type:'chat',source,value:text}:{op:'post',text}));
 await wait(Math.max(0,start+1000*(i+1)-performance.now()));sample();if(broken||latency.length!==31*(i+1))throw Error('delivery failure '+latency.length);
 }
 latency.sort((a,b)=>a-b);console.log({server:gal?'Galène':'Baci-'+wire,seconds,delivered:latency.length,bytes,peakKiB:peak,cpuSeconds:(sample()-cpu)/hz,p95ms:latency[Math.floor(.95*latency.length)]});
 }finally{sockets.forEach(ws=>ws.terminate());child.kill();await exit;fs.rmSync(dir,{recursive:true,force:true})}
}
(async()=>{await run(true);await run(false);await run(false,1)})().catch(e=>{console.error(e);process.exitCode=1});
