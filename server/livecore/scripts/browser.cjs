// Real Chromium WebRTC endpoints. No portal credentials or real capture devices.
const fs=require('node:fs'), os=require('node:os'), path=require('node:path');
const {spawn,execFileSync}=require('node:child_process'), http=require('node:http'),https=require('node:https');
const puppeteer=require('puppeteer-core'), chromiumModule=require('@sparticuz/chromium'),chromium=chromiumModule.default||chromiumModule;
const dir=fs.mkdtempSync(path.join(os.tmpdir(),'pion-browser-')),socketPath=path.join(dir,'control');
const sleep=require('node:timers/promises').setTimeout;
const movieEpoch='a'.repeat(24);
const Deadline=Math.floor(Date.now()/1000)+180+Number(process.argv[4]||30);

function ticket(User,action='ticket',Lesson=process.env.PORTAL_FIXTURE?'pion:bell-browser':'pion:browser'){return new Promise((resolve,reject)=>{
 if(process.env.MOVIE_TEST){Lesson='pion:bell-1-'+movieEpoch;if(!process.env.PORTAL_FIXTURE&&action==='ticket'&&User==='teacher')action='record-ticket';}
 const req=http.request({socketPath,path:'/'+action,method:'POST'},res=>{let text='';res.on('data',b=>text+=b);res.on('end',()=>{if(res.statusCode===204)return resolve({closed:true});if(res.statusCode!==200)return reject(Error('control '+res.statusCode));resolve(JSON.parse(text))})});
 req.on('error',reject);req.end(JSON.stringify({Lesson,Timeline:!!process.env.PORTAL_FIXTURE,Epoch:process.env.MOVIE_TEST?movieEpoch:'test',User,Name:User==='teacher'?'مدرس':'مینا امینی',SID:'PA_'+User,Staff:User==='teacher',Deadline}));
})}
let browser,service,server,turn;
const drivers=[];
const port=Number(process.env.TEST_PORT||18968),clip=process.env.TEST_WEBM;
if(!Number.isInteger(port)||port<1024||port>65535)throw Error('invalid port');
const gal=process.env.GALENE_PROTOCOL,password=require('node:crypto').randomBytes(16).toString('hex');
function moduleSource(){return gal?fs.readFileSync(gal,'utf8')+'\nconst password='+JSON.stringify(password)+';\n'+fs.readFileSync(path.join(__dirname,'galene.mjs'),'utf8'):fs.readFileSync(path.join(__dirname,'../pilot/pion-client.mjs'));}
async function run(){
 execFileSync('openssl',['req','-x509','-newkey','rsa:2048','-nodes','-subj','/CN=localhost','-keyout','key','-out','cert','-days','1'],{cwd:dir,stdio:'ignore'});
 server=https.createServer({key:fs.readFileSync(dir+'/key'),cert:fs.readFileSync(dir+'/cert')},(req,res)=>{
 if(clip&&req.url==='/sample.webm'){res.setHeader('Content-Type','video/webm');fs.createReadStream(clip).pipe(res);return;}
 if(req.url==='/media.mjs'){res.setHeader('Content-Type','text/javascript');res.end(moduleSource())}else res.end('<!doctype html><body></body>');
 });
 server.on('upgrade',(req,client,head)=>{
 const upstream=require('node:net').connect(port,'127.0.0.1');
 upstream.on('error',()=>client.destroy());client.on('error',()=>upstream.destroy());
 upstream.write('GET '+(gal?'/ws':'/live/ws')+' HTTP/1.1\r\n'+Object.entries(req.headers).map(([k,v])=>k+': '+v).join('\r\n')+'\r\n\r\n');upstream.write(head);client.pipe(upstream).pipe(client);
 });
 await new Promise(ok=>server.listen(0,'127.0.0.1',ok));const origin='https://127.0.0.1:'+server.address().port;
 const root=path.join(dir,'capture');fs.mkdirSync(root,{mode:0o700});const store=process.env.MOVIE_TEST?path.join(root,movieEpoch):root;
 const network={SharedUDP:Number(process.env.SHARED_UDP||0)};
 if(process.env.TEST_TURN){
    const ip=Object.values(os.networkInterfaces()).flat().find(i=>!i.internal&&i.family==='IPv4')?.address;
    network.RelayOnly=true;
    network.Secret=require('node:crypto').randomBytes(32).toString('hex');
    turn=spawn(process.env.TEST_TURN,[],{env:{PROBE_SECRET:network.Secret,PROBE_IP:ip},stdio:['pipe','pipe','inherit']});
    network.TURN='turn:'+await new Promise((resolve,reject)=>{
        turn.once('error',reject);turn.once('exit',()=>reject(Error('relay exited')));
        turn.stdout.once('data',s=>resolve(s.toString().trim()));
    });
 }
 const cfg=path.join(dir,'settings.json');fs.writeFileSync(cfg,JSON.stringify({Network:network,Movies:process.env.MOVIE_TEST?root:undefined,Capture:process.env.COMPARE||process.env.MOVIE_TEST?null:{Room:{Lesson:'pion:browser',Epoch:'test'},Directory:store}}),{mode:0o600});
 if(gal){
    if(!process.argv[3])throw Error('Galène requires pupil count');
    for(const d of ['groups','data','static'])fs.mkdirSync(dir+'/'+d);
    for(let j=0;j<Number(process.env.CLASSES||1);j++)fs.writeFileSync(dir+'/groups/test'+j+'.json',JSON.stringify({'wildcard-user':{password,permissions:'present'},codecs:['opus','vp8']}));
    service=spawn(path.resolve(process.argv[2]),['-insecure','-turn','','-http','127.0.0.1:'+port],{cwd:dir,stdio:'inherit'});
 }else service=spawn(process.argv[2],[...(process.env.PORTAL_FIXTURE?['-journal',dir]:[]),'-pion-config',cfg,'-port',String(port),'-socket',socketPath,'-origin',origin],{stdio:'inherit'});
 browser=await puppeteer.launch({executablePath:await chromium.executablePath(),args:[...chromium.args,'--use-fake-device-for-media-stream','--use-fake-ui-for-media-stream','--ignore-certificate-errors','--autoplay-policy=no-user-gesture-required','--disable-background-timer-throttling'],headless:true});
 if(process.env.PORTAL_FIXTURE){
    await require('./portal-browser.cjs')(browser,origin,ticket,process.env.PORTAL_FIXTURE);
    if(process.env.MOVIE_TEST){
        await sleep(500);
        const files=fs.readdirSync(store);
        if(!files.some(f=>f.includes('-64-')&&f.endsWith('.ivf')))throw Error('missing server board capture: '+files.join(','));
        execFileSync('python3',[path.join(__dirname,'render.py'),store,path.join(dir,'class.mp4')],{timeout:60000});
        if(process.env.SCREEN_SYNC){
            if(!files.some(f=>f.includes('-4-')&&f.endsWith('.ivf'))||!files.some(f=>f.includes('-16-')&&f.endsWith('.ogg')))throw Error('missing screen video/audio');
            const result=execFileSync('python3',[path.join(__dirname,'rotation/check_sync.py'),dir,'screen'],{encoding:'utf8'});
            console.log(result);
        }
        console.log('PASS deferred class MP4',files.length,'segments');
    }
    return;
 }
 async function page(user,lesson){const p=await browser.newPage();if(gal)await p.evaluateOnNewDocument(group=>window.benchmarkGroup=group,'test'+(lesson.split('-')[1]||0));p.on('pageerror',e=>console.error(e));p.on('console',m=>console.log(user,m.text()));await p.exposeFunction("issue",()=>ticket(user,'ticket',lesson));await p.goto(origin);
 await p.evaluate(async user=>{
 const {PionRoom}=await import('/media.mjs');window.tracks={};window.received=[];
 window.room=new PionRoom(user,(member,name,track)=>{
 tracks[name]?.remove();delete tracks[name];if(!track)return;
 const el=document.createElement(track.kind);el.autoplay=true;el.srcObject=new MediaStream([track]);document.body.append(el);tracks[name]=el;
 },p=>{if(p.Event)received.push(p.Event.Kind)});
 room.connect(()=>issue());
 },user);await p.waitForFunction(()=>!!room.media,{timeout:5000});return p;}
 const classes=Number(process.env.CLASSES||1);
 if(!Number.isInteger(classes)||classes<1||classes>8||classes>1&&(!process.argv[3]||!process.env.COMPARE))throw Error('CLASSES needs COMPARE=1 and fanout');

 let ready=0,release;
 const together=new Promise(ok=>release=ok);
 function barrier(){if(++ready===classes)release();return together;}
 async function exercise(index){
 const lesson=classes===1?'pion:browser':'pion:class-'+index;
 const teacher=process.env.REPLAY?null:await page('teacher',lesson),pupil=await page('student',lesson);
 if(process.env.REPLAY){
    if(!process.env.RTP_DRIVER||!process.argv[3])throw Error('REPLAY needs RTP_DRIVER and fanout');
    const publisher=spawn(process.env.RTP_DRIVER,['publish'],{stdio:['pipe','inherit','inherit']});drivers.push(publisher);
    publisher.stdin.end(JSON.stringify({port,origin,tickets:[await ticket('teacher','ticket',lesson)]}));
 }else if(clip){
    await teacher.evaluate(async()=>{
        const player=document.createElement('video');player.loop=true;player.src='/sample.webm';document.body.append(player);
        await player.play();
        const audio=new AudioContext(),out=audio.createMediaStreamDestination();
        audio.createMediaElementSource(player).connect(out);window.audio=audio;
        const canvas=document.createElement('canvas');canvas.width=320;canvas.height=180;document.body.append(canvas);
        const ctx=canvas.getContext('2d');setInterval(()=>ctx.drawImage(player,0,0,320,180),70);
        room.media.maintain('mic',out.stream.getAudioTracks()[0]);
        room.media.maintain('camera',canvas.captureStream(12).getVideoTracks()[0]);
    });
 }else await teacher.evaluate(compare=>{
 const audio=new AudioContext(),osc=audio.createOscillator(),out=audio.createMediaStreamDestination();osc.connect(out);osc.start();window.audio=audio;
 const canvas=document.createElement('canvas');canvas.width=320;canvas.height=180;document.body.append(canvas);const ctx=canvas.getContext('2d');
 setInterval(()=>{ctx.fillStyle=`hsl(${Date.now()%360} 80% 50%)`;ctx.fillRect(0,0,320,180)},60);
 const video=canvas.captureStream(12).getVideoTracks()[0];room.media.maintain('mic',out.stream.getAudioTracks()[0]);room.media.maintain('camera',video);if(!compare)room.media.maintain('cameraLow',video);
 },!!process.env.COMPARE);
 if(gal)await teacher.waitForFunction(()=>room.up?.pc.connectionState==="connected",{timeout:5000});
 if(process.env.RTP_DRIVER){
    const count=Number(process.argv[3]),seconds=Number(process.argv[4]||30);
    if(!process.env.COMPARE||!Number.isInteger(count)||count<2||count>59)throw Error('invalid RTP test');
    await pupil.waitForFunction(()=>tracks.camera?.videoWidth===320&&tracks.mic?.currentTime>0,{timeout:15000});
    const driver=spawn(process.env.RTP_DRIVER,[],{stdio:['pipe','pipe','inherit']});drivers.push(driver);
    const lines=require('node:readline').createInterface({input:driver.stdout})[Symbol.asyncIterator]();
    const tickets=gal?Array(count-1).fill({}):await Promise.all(Array.from({length:count-1},(_,i)=>ticket('peer-'+i,'ticket',lesson)));
    driver.stdin.write(JSON.stringify({port,origin,tickets,lanes:true,...(gal?{group:'test'+index,password}:{})})+'\n');
    if((await lines.next()).value!=='ready')throw Error('RTP setup failed');
    const result=await require('./fanout.cjs')(pupil,null,service,1,seconds,async()=>{
        await barrier();driver.stdin.end(seconds+'\n');
    });
    const rate=Number((await lines.next()).value);if(!(rate>0))throw Error('RTP test failed');
    result.aggregatePayloadMbps+=rate;return result;
 }
 if(process.argv[3])return require("./fanout.cjs")(pupil,user=>ticket(user,'ticket',lesson),service,Number(process.argv[3]),Number(process.argv[4]||30),barrier);
 async function playable(){await pupil.waitForFunction(()=>tracks.camera?.videoWidth===320&&tracks.camera.currentTime>0&&tracks.mic?.currentTime>0,{timeout:12000});}
 try{await playable();console.log('PASS browser Opus + VP8 playback');
 if(turn){
    for(const p of [teacher,pupil])await p.evaluate(async()=>{
        for(const {pc} of room.media.links.values()){
            const stats=await pc.getStats();const t=[...stats.values()].find(v=>v.type==='transport');
            if(stats.get(stats.get(t?.selectedCandidatePairId)?.localCandidateId)?.candidateType!=='relay')throw Error('not relayed');
        }
    });console.log('PASS authenticated TURN relay selected on publisher and subscriber');return;
 }
 if(process.env.LOSS_TEST){
    await pupil.evaluate(()=>room.ws.close());
    await pupil.waitForFunction(()=>room.sharedCamera||[...room.receivers.values()].some(r=>r.name==='av'),{timeout:3000});
    await playable();
    await pupil.evaluate(()=>{window.originalMic=tracks.mic;window.startAudio=tracks.mic.currentTime;});
    await pupil.waitForFunction(()=>room.media.weak,{timeout:15000});
    await pupil.waitForFunction(()=>!tracks.camera,{timeout:3000});
    await pupil.waitForFunction(()=>!room.media.weak,{timeout:30000});await playable();
    const elapsed=await pupil.evaluate(()=>tracks.mic===originalMic?tracks.mic.currentTime-startAudio:0);
    if(elapsed<15)throw Error('audio stalled or replaced');
    console.log('PASS simulated 20% mic packet gaps, video paused and restored, same audio element advanced',elapsed);return;
 }
 await pupil.evaluate(()=>room.view('teacher',true,true));
 await pupil.waitForFunction(()=>tracks.cameraLow?.videoWidth>0&&tracks.cameraLow.videoWidth<320&&!tracks.camera&&tracks.mic?.currentTime>0,{timeout:8000});
 console.log('PASS thumbnail received low resolution only');
 await pupil.evaluate(()=>room.view('teacher',false));await pupil.waitForFunction(()=>!tracks.camera&&!tracks.cameraLow&&!!tracks.mic,{timeout:3000});
 await pupil.evaluate(()=>room.view('teacher',true));await playable();console.log('PASS hide and resume video');
 await pupil.evaluate(()=>room.ws.close());await pupil.waitForFunction(()=>Object.keys(tracks).length===0,{timeout:3000});await pupil.waitForFunction(()=>room.ws.readyState===1&&(room.receivers.size>=1||room.sharedCamera),{timeout:4000});await playable();console.log('PASS automatic receiver reconnect');
 await pupil.evaluate(()=>{
    if(!room.sharedCamera||room.media.links.size!==1)throw Error('expected camera and 3 lanes on one PC');
    if(!room.lanes.size&&![...room.receivers.values()].some(r=>r.name==='av'))throw Error('no audio route');
    window.savedMic=tracks.mic;room.setAudioOnly(true);
 });
 await pupil.waitForFunction(()=>!tracks.camera&&tracks.mic===savedMic);
 await sleep(500);
 await pupil.evaluate(()=>room.setAudioOnly(false));await playable();
 if(!await pupil.evaluate(()=>tracks.mic===savedMic))throw Error('bundle replaced microphone');
 console.log('PASS camera pause/resume without replacing audio');
 await teacher.evaluate(()=>{
 const video=document.querySelector('canvas').captureStream(10).getVideoTracks()[0];
 const osc=audio.createOscillator(),out=audio.createMediaStreamDestination();osc.frequency.value=660;osc.connect(out);osc.start();
 room.media.maintain('screenAudio',out.stream.getAudioTracks()[0]);room.media.maintain('screen',video);
 for(const cmd of [{Op:'page',Page:{Book:'algebra',Number:3}},{Op:'draw',Page:{Book:'algebra',Number:3},Points:[{X:10,Y:20}]},{Op:'post',Text:'درس'}])room.ws.send(JSON.stringify(cmd));
 });
 await pupil.waitForFunction(()=>tracks.screen?.videoWidth===320&&tracks.screen.currentTime>0&&tracks.screenAudio?.currentTime>0&&tracks.mic.currentTime>0&&[4,5,11].every(k=>received.includes(k)),{timeout:12000});
 console.log('PASS screen + separate sound + chat, page and draw events');
 if(process.env.CHECK_DUAL){
    const late=await page('late',lesson);
    await late.waitForFunction(()=>tracks.screen?.videoWidth&&tracks.camera?.videoWidth&&tracks.mic?.currentTime>0,{timeout:12000});
    await sleep(8500);
    const reports=await late.evaluate(async()=>{
        const pair=[...room.media.links.values()].find(({pc})=>pc.getReceivers().filter(r=>r.track.kind==='video').length===2);
        if(!pair||pair.pc.getReceivers()[0].track!==tracks.screen.srcObject.getVideoTracks()[0]||pair.pc.getReceivers()[1].track!==tracks.camera.srcObject.getVideoTracks()[0])throw Error('wrong video routes');
        const rows=[...(await pair.pc.getStats()).values()].filter(r=>r.type==='remote-outbound-rtp');
        window.originalMic=tracks.mic;room.view('teacher',true,true);
        return rows.map(r=>r.reportsSent);
    });
    console.log('RTCP reports observed on video tracks',reports);
    if(reports.length!==2||reports.some(n=>!Number.isFinite(n)||n<2||n>6))throw Error('unexpected RTCP cadence');
    await late.waitForFunction(()=>tracks.cameraLow?.videoWidth&&tracks.screen?.videoWidth&&tracks.mic===originalMic,{timeout:12000});
    await late.evaluate(()=>room.close());await late.close();
    console.log('PASS dual screen and camera on one transport; thumbnail fallback keeps audio');
 }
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
 const results=await Promise.all(Array.from({length:classes},(_,i)=>exercise(i)));
 if(process.argv[3])console.log('TOTAL',JSON.stringify({classes,browserReceivers:process.env.RTP_DRIVER?classes:classes*Number(process.argv[3]),users:classes*(1+Number(process.argv[3])),
    peakKiB:Math.max(...results.map(r=>r.peakKiB)),cpu:Math.max(...results.map(r=>r.coreCPUPercent)),
    minFPS:Math.min(...results.map(r=>r.minFPS)),minPlayback:Math.min(...results.map(r=>r.minAudioPlayback)),
    Mbps:results.reduce((a,r)=>a+r.aggregatePayloadMbps,0),lost:results.reduce((a,r)=>a+r.lost,0)}));
}
run().catch(e=>{console.error(e);process.exitCode=1}).finally(async()=>{await browser?.close();service?.kill();turn?.stdin.end();drivers.forEach(d=>d.kill());server?.close();fs.rmSync(dir,{recursive:true,force:true})});
