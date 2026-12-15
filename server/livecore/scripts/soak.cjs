// Isolated loopback load test of the compiled service; no production credentials.
const {spawn}=require('node:child_process'), fs=require('node:fs'),os=require('node:os'),path=require('node:path'),net=require('node:http'),WebSocket=require('ws');
const {setTimeout:wait}=require('node:timers/promises');
const dir=fs.mkdtempSync(path.join(os.tmpdir(),'baci-')),sock=path.join(dir,'control.sock');
const origin='https://lab.example.test', seconds=Number(process.argv[3]||300);
const child=spawn(process.argv[2],['-origin',origin,'-socket',sock],{stdio:'inherit'});
const sockets=[],deadline=Math.floor(Date.now()/1000)+seconds+90;
function ticket(i){return new Promise((resolve,reject)=>{const r=net.request({socketPath:sock,path:'/ticket',method:'POST'},res=>{let body='';res.on('data',b=>body+=b);res.on('end',()=>{if(res.statusCode!==200)return reject(new Error('ticket'));resolve(JSON.parse(body))})});r.on('error',reject);r.end(JSON.stringify({Lesson:'soak',Epoch:'one',User:String(i),SID:`PA_${i}`,Staff:i===0,Deadline:deadline}))})}
let broken=false,received=0;const memory=[];
function sample(){const status=fs.readFileSync(`/proc/${child.pid}/status`,'utf8');memory.push(Number(status.match(/VmRSS:\s+(\d+)/)[1]));const ticks=fs.readFileSync(`/proc/${child.pid}/stat`,'utf8').split(' ');return Number(ticks[13])+Number(ticks[14])}
async function run(){for(let i=0;!fs.existsSync(sock)&&i<100;i++)await wait(30);if(!fs.existsSync(sock))throw Error('no socket');
for(let i=0;i<31;i++){const auth=await ticket(i);await new Promise((ok,fail)=>{const ws=new WebSocket('ws://127.0.0.1:7896/live/ws',{origin});sockets.push(ws);let seq=0;ws.on('open',()=>ws.send(JSON.stringify(auth)));ws.on('error',fail);ws.on('close',()=>{broken=true;fail(Error('socket closed'))});ws.on('message',data=>{const p=JSON.parse(data);if(p.Snapshot){seq=p.Snapshot.Seq;ok();return}if(!p.Event||p.Event.Seq!==++seq)broken=true;if(p.Event?.Kind===4)received++})})}
const start=Date.now(),cpu=sample();for(let i=1;i<=seconds;i++){sockets[0].send(JSON.stringify({op:'post',text:'درس '+i}));await wait(Math.max(0,start+1000*i-Date.now()));sample();if(broken)throw Error('disconnect or sequence gap')}
const hz=Number(require('node:child_process').execFileSync('getconf',['CLK_TCK']));console.log({seconds,received,expected:seconds*31,peakSampledRSSKiB:Math.max(...memory),cpuSeconds:(sample()-cpu)/hz});if(received!==seconds*31)throw Error('missing deliveries')}
run().catch(err=>{console.error(err);process.exitCode=1}).finally(()=>{sockets.forEach(ws=>ws.terminate());child.kill();child.once('exit',()=>fs.rmSync(dir,{recursive:true,force:true}))});
