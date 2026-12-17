// Browser-only feasibility probe; never changes the production offer or answer.
const puppeteer=require('puppeteer-core'), chrome=require('@sparticuz/chromium');
(async()=>{
 const browser=await puppeteer.launch({executablePath:await chrome.executablePath(),args:[...chrome.args,'--autoplay-policy=no-user-gesture-required']});
 try{
 const page=await browser.newPage();
 console.log(JSON.stringify(await page.evaluate(async()=>{
    const wait=ms=>new Promise(r=>setTimeout(r,ms));
    async function gather(pc,desc){
        await pc.setLocalDescription(desc);
        for(let i=0;i<50&&pc.iceGatheringState!=='complete';i++)await wait(100);
        return pc.localDescription;
    }
    async function run(dtx){
        const a=new RTCPeerConnection(),b=new RTCPeerConnection(),ctx=new AudioContext();
        b.ontrack=e=>{const el=document.createElement(e.track.kind);el.autoplay=true;el.srcObject=new MediaStream([e.track]);document.body.append(el);};
        await ctx.resume();const osc=ctx.createOscillator(),vol=ctx.createGain(),dst=ctx.createMediaStreamDestination();
        vol.gain.value=0;osc.connect(vol).connect(dst);osc.start();a.addTrack(dst.stream.getAudioTracks()[0],dst.stream);
        const canvas=document.createElement('canvas'),pen=canvas.getContext('2d');
        const timer=setInterval(()=>{pen.fillStyle='hsl('+Date.now()%360+' 70% 60%)';pen.fillRect(0,0,300,150)},80);
        const stream=canvas.captureStream(10),track=stream.getVideoTracks()[0],sender=a.addTrack(track,stream);
        await b.setRemoteDescription(await gather(a,await a.createOffer()));
        const answer=await gather(b,await b.createAnswer());
        const sdp=dtx?answer.sdp.replace(/(a=fmtp:\d+ .*useinbandfec=1)/,'$1;usedtx=1'):answer.sdp;
        if(dtx&&!sdp.includes('usedtx=1'))throw Error('DTX not negotiated');
        await a.setRemoteDescription({type:'answer',sdp});
        async function read(){const v={audio:0,video:0};(await b.getStats()).forEach(s=>{if(s.type==='inbound-rtp')v[s.kind]=s.packetsReceived});return v}
        async function delta(){const x=await read();await wait(3000);const y=await read();return [y.audio-x.audio,y.video-x.video]}
        await wait(1500);const silence=await delta();vol.gain.value=.15;await wait(500);
        await sender.replaceTrack(null);await wait(200);const tone=await delta();await sender.replaceTrack(track);const resumed=await delta();
        const transports=new Set(a.getSenders().map(s=>s.transport)).size;
        if(transports!==1||!(silence[1]>0&&tone[0]>0&&resumed[1]>0&&resumed[0]>0))throw Error(JSON.stringify({transports,silence,tone,resumed,state:a.connectionState}));
        clearInterval(timer);a.close();b.close();track.stop();await ctx.close();return {dtx,transports,silence,tone,resumed};
    }
    return [await run(false),await run(true)];
 }),null,2));
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
