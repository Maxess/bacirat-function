// Real Chromium WebRTC endpoints. No portal credentials or real capture devices.
const fs=require('node:fs'), os=require('node:os'), path=require('node:path');
const {spawn,execFileSync}=require('node:child_process'), http=require('node:http'),https=require('node:https');
const puppeteer=require('puppeteer-core'), chromium=require('@sparticuz/chromium');
const dir=fs.mkdtempSync(path.join(os.tmpdir(),'pion-browser-')),socketPath=path.join(dir,'control');
const sleep=require('node:timers/promises').setTimeout;
const Deadline=Math.floor(Date.now()/1000)+180;
const Lesson=process.env.PORTAL_FIXTURE?'pion:bell-browser':'pion:browser';
function ticket(User,action='ticket'){return new Promise((resolve,reject)=>{
 const req=http.request({socketPath,path:'/'+action,method:'POST'},res=>{let text='';res.on('data',b=>text+=b);res.on('end',()=>{if(res.statusCode===204)return resolve({closed:true});if(res.statusCode!==200)return reject(Error('control '+res.statusCode));resolve(JSON.parse(text))})});
 req.on('error',reject);req.end(JSON.stringify({Lesson,Epoch:'test',User,SID:'PA_'+User,Staff:User==='teacher',Deadline}));
})}
let browser,service,server;
async function run(){
 execFileSync('openssl',['req','-x509','-newkey','rsa:2048','-nodes','-subj','/CN=localhost','-keyout','key','-out','cert','-days','1'],{cwd:dir,stdio:'ignore'});
 server=https.createServer({key:fs.readFileSync(dir+'/key'),cert:fs.readFileSync(dir+'/cert')},(req,res)=>{
 if(req.url==='/media.mjs'){res.setHeader('Content-Type','text/javascript');res.end(fs.readFileSync(path.join(__dirname,'../pilot/pion-client.mjs')))}else res.end('<!doctype html><body></body>');
 });
 server.on('upgrade',(req,client,head)=>{
 const upstream=require('node:net').connect(18968,'127.0.0.1');
 upstream.on('error',()=>client.destroy());client.on('error',()=>upstream.destroy());
 upstream.write('GET /live/ws HTTP/1.1\r\n'+Object.entries(req.headers).map(([k,v])=>k+': '+v).join('\r\n')+'\r\n\r\n');upstream.write(head);client.pipe(upstream).pipe(client);
 });
 await new Promise(ok=>server.listen(0,'127.0.0.1',ok));const origin='https://127.0.0.1:'+server.address().port;
 const store=path.join(dir,'capture');fs.mkdirSync(store,{mode:0o700});
 const cfg=path.join(dir,'settings.json');fs.writeFileSync(cfg,JSON.stringify({Network:{SharedUDP:Number(process.env.SHARED_UDP||0)},Capture:{Room:{Lesson:'pion:browser',Epoch:'test'},Directory:store}}),{mode:0o600});
 service=spawn(process.argv[2],[...(process.env.PORTAL_FIXTURE?['-journal',dir]:[]),'-pion-config',cfg,'-port','18968','-socket',socketPath,'-origin',origin],{stdio:'inherit'});
 browser=await puppeteer.launch({executablePath:await chromium.executablePath(),args:[...chromium.args,'--use-fake-device-for-media-stream','--use-fake-ui-for-media-stream','--ignore-certificate-errors','--autoplay-policy=no-user-gesture-required','--disable-background-timer-throttling'],headless:true});
 if(process.env.PORTAL_FIXTURE)return require('./portal-browser.cjs')(browser,origin,ticket,process.env.PORTAL_FIXTURE);
 async function page(user){const p=await browser.newPage();p.on('pageerror',e=>console.error(e));p.on('console',m=>console.log(user,m.text()));await p.exposeFunction("issue",()=>ticket(user));await p.goto(origin);
 await p.evaluate(async user=>{
 const {PionRoom}=await import('/media.mjs');window.tracks={};window.received=[];
 window.room=new PionRoom(user,(member,name,track)=>{
 tracks[name]?.remove();delete tracks[name];if(!track)return;
 const el=document.createElement(track.kind);el.autoplay=true;el.srcObject=new MediaStream([track]);document.body.append(el);tracks[name]=el;
 },p=>{if(p.Event)received.push(p.Event.Kind)});
 room.connect(()=>issue());
 },user);await p.waitForFunction(()=>!!room.media,{timeout:5000});return p;}
 const teacher=await page('teacher'),pupil=await page('student');
 await teacher.evaluate(()=>{
 const audio=new AudioContext(),osc=audio.createOscillator(),out=audio.createMediaStreamDestination();osc.connect(out);osc.start();window.audio=audio;
 const canvas=document.createElement('canvas');canvas.width=320;canvas.height=180;document.body.append(canvas);const ctx=canvas.getContext('2d');
 setInterval(()=>{ctx.fillStyle=`hsl(${Date.now()%360} 80% 50%)`;ctx.fillRect(0,0,320,180)},60);
 const video=canvas.captureStream(12).getVideoTracks()[0];room.media.maintain('mic',out.stream.getAudioTracks()[0]);room.media.maintain('camera',video);room.media.maintain('cameraLow',video);
 });
 if(process.argv[3])return require("./fanout.cjs")(pupil,ticket,service,Number(process.argv[3]),Number(process.argv[4]||30));
 async function playable(){await pupil.waitForFunction(()=>tracks.camera?.videoWidth===320&&tracks.camera.currentTime>0&&tracks.mic?.currentTime>0,{timeout:12000});}
 try{await playable();console.log('PASS browser Opus + VP8 playback');
 await pupil.evaluate(()=>room.view('teacher',true,true));
 await pupil.waitForFunction(()=>tracks.cameraLow?.videoWidth>0&&tracks.cameraLow.videoWidth<320&&!tracks.camera&&tracks.mic?.currentTime>0,{timeout:8000});
 console.log('PASS thumbnail received low resolution only');
 await pupil.evaluate(()=>room.view('teacher',false));await pupil.waitForFunction(()=>!tracks.camera&&!tracks.cameraLow&&!!tracks.mic,{timeout:3000});
 await pupil.evaluate(()=>room.view('teacher',true));await playable();console.log('PASS hide and resume video');
 await pupil.evaluate(()=>room.ws.close());await pupil.waitForFunction(()=>Object.keys(tracks).length===0,{timeout:3000});await pupil.waitForFunction(()=>room.ws.readyState===1&&room.receivers.size===2,{timeout:4000});await playable();console.log('PASS automatic receiver reconnect');
 await teacher.evaluate(()=>{
 const video=document.querySelector('canvas').captureStream(10).getVideoTracks()[0];
 const osc=audio.createOscillator(),out=audio.createMediaStreamDestination();osc.frequency.value=660;osc.connect(out);osc.start();
 room.media.maintain('screenAudio',out.stream.getAudioTracks()[0]);room.media.maintain('screen',video);
 for(const cmd of [{Op:'page',Page:{Book:'algebra',Number:3}},{Op:'draw',Points:[{X:10,Y:20}]},{Op:'post',Text:'درس'}])room.ws.send(JSON.stringify(cmd));
 });
 await pupil.waitForFunction(()=>tracks.screen?.videoWidth===320&&tracks.screen.currentTime>0&&tracks.screenAudio?.currentTime>0&&tracks.mic.currentTime>0&&[4,5,11].every(k=>received.includes(k)),{timeout:12000});
 console.log('PASS screen + separate sound + chat, page and draw events');
 await teacher.evaluate(()=>room.ws.close());await pupil.waitForFunction(()=>!tracks.mic&&!tracks.screenAudio&&!tracks.screen&&!tracks.camera,{timeout:3000});
 await playable();
 await pupil.waitForFunction(()=>tracks.screen?.videoWidth===320&&tracks.screenAudio?.currentTime>0,{timeout:12000});console.log('PASS publisher reconnect with all four sources');
 await sleep(900);await teacher.evaluate(()=>room.close());
 for(let i=0;i<100&&fs.readdirSync(store).filter(f=>/\.(ogg|ivf)$/.test(f)).length<8;i++)await sleep(40);
 const files=fs.readdirSync(store).filter(f=>/\.(ogg|ivf)$/.test(f));
 for(const source of [1,2,4,16]){
 const segments=files.filter(f=>f.split('-')[1]===String(source));
 if(segments.length<2)throw Error('missing capture '+source);
 for(const file of segments){const raw=execFileSync(process.env.FFMPEG||'ffmpeg',['-v','error','-xerror','-i',path.join(store,file),'-f','framemd5','-'],{maxBuffer:8e6});
 if(!/^0,/m.test(raw.toString()))throw Error('no decoded frames: '+file);}
 }
 console.log('PASS FFmpeg decoded '+files.length+' captured segments');
 const film=path.join(dir,'film.mp4');
 execFileSync('python3',[path.join(__dirname,'render.py'),store,film],{timeout:30000});
 execFileSync(process.env.FFMPEG||'ffmpeg',['-v','error','-xerror','-i',film,'-map','0:v','-map','0:a','-f','null','-']);
 console.log('PASS MP4 video and audio decode');
 }catch(e){for(const p of [teacher,pupil])console.log(await p.evaluate(()=>({events:received,tracks:Object.keys(tracks),people:[...room.people.values()],links:[...room.media.links.values()].map(l=>l.pc.connectionState)})));throw e}
}
run().catch(e=>{console.error(e);process.exitCode=1}).finally(async()=>{await browser?.close();service?.kill();server?.close();fs.rmSync(dir,{recursive:true,force:true})});
