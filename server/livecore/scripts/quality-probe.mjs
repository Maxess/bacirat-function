// Run with puppeteer-core and @sparticuz/chromium. Two parallel encoders
// on one synthetic source, same content and time window. No public signalling.
import chromium from '@sparticuz/chromium';
import puppeteer from 'puppeteer-core';
import {readFileSync} from 'node:fs';
import assert from 'node:assert/strict';
const browser=await puppeteer.launch({executablePath:await chromium.executablePath(),args:chromium.args,headless:true});
try{
 const page=await browser.newPage();
 const code=readFileSync(new URL('../pilot/pion-client.mjs',import.meta.url),'utf8');
 const report=await page.evaluate(async code=>{
    const {ClassroomMedia}=await import(URL.createObjectURL(new Blob([code],{type:'text/javascript'})));
    const canvas=document.createElement('canvas');canvas.width=640;canvas.height=360;
    const g=canvas.getContext('2d');let n=0;
    const timer=setInterval(()=>{
        n++;
        for(let i=0;i<150;i++){
            g.fillStyle=`hsl(${i*17} 70% 50%)`;g.fillRect((i*123+n*(1+i%7))%640,(i*37+n)%360,42,42);
        }
    },66);
    const track=canvas.captureStream(15).getVideoTracks()[0];
    const media=new ClassroomMedia(new EventTarget());
    const wait=n=>new Promise(r=>setTimeout(r,n));
    async function connect(source){
        const a=new RTCPeerConnection(),b=new RTCPeerConnection();
        a.onicecandidate=e=>{if(e.candidate)b.addIceCandidate(e.candidate);};
        b.onicecandidate=e=>{if(e.candidate)a.addIceCandidate(e.candidate);};
        const tr=a.addTransceiver(track,{direction:'sendonly'});
        tr.setCodecPreferences(RTCRtpReceiver.getCapabilities('video').codecs.filter(c=>c.mimeType==='video/VP8'));
        await a.setLocalDescription(await a.createOffer());await b.setRemoteDescription(a.localDescription);
        await b.setLocalDescription(await b.createAnswer());await a.setRemoteDescription(b.localDescription);
        await media.limit(a,source);
        return async()=>[...(await b.getStats()).values()].find(r=>r.type==='inbound-rtp');
    }
    const peers=await Promise.all(['camera','cameraLow'].map(connect));
    await wait(3000);
    const start=await Promise.all(peers.map(f=>f()));await wait(15000);
    const end=await Promise.all(peers.map(f=>f()));clearInterval(timer);
    return end.map((r,i)=>({width:r.frameWidth,height:r.frameHeight,frames:r.framesDecoded-start[i].framesDecoded,
        kbps:8*(r.bytesReceived-start[i].bytesReceived)/(r.timestamp-start[i].timestamp)}));
 },code);
 console.log(JSON.stringify(report));assert.ok(report.every(r=>r.frames>0));assert.ok(report[1].width<=320&&report[1].kbps<report[0].kbps);
}finally{await browser.close();}
