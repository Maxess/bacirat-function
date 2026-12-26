// One browser process, independent WebSockets and PeerConnections. The
// load generator deliberately shares a page, not a transport or a decoder.
const fs=require('node:fs');
const {execFileSync}=require('node:child_process');
const {setTimeout:wait}=require('node:timers/promises');
module.exports=async function fanout(page,issue,service,count,seconds,barrier){
    if(!Number.isInteger(count)||count<1||count>59||!Number.isInteger(seconds)||seconds<5||seconds>9900) throw Error('expected 1..59 pupils and 5..9900 seconds');
    const hz=Number(execFileSync('getconf',['CLK_TCK']));
    let peakKiB=0,peakFD=0;
    function sample(){
        const dir=`/proc/${service.pid}`;
        const stat=fs.readFileSync(dir+'/stat','utf8').split(' ');
        peakKiB=Math.max(peakKiB,Number(fs.readFileSync(dir+'/status','utf8').match(/VmRSS:\s+(\d+)/)[1]));
        peakFD=Math.max(peakFD,fs.readdirSync(dir+'/fd').length);
        return (+stat[13]+ +stat[14])/hz;
    }
    let admissions=0;
    await page.exposeFunction('pupilTicket',i=>{
        if(!Number.isInteger(i)||i<1||i>=count)throw Error('bad pupil');
        admissions++;
        return issue('student-'+i);
    });
    // Let both tracks reach the SFU before starting the late-join wave.
    await page.waitForFunction(()=>tracks.mic?.currentTime>0&&tracks.camera?.videoWidth===320,{timeout:12000});
    await page.evaluate(async count=>{
        const {PionRoom}=await import('/media.mjs');
        window.pupils=[{room,tracks}];
        for(let i=1;i<count;i++){
            const tracks={};
            const client=new PionRoom('student-'+i,(_,source,track)=>{
                tracks[source]?.remove();delete tracks[source];if(!track)return;
                const el=document.createElement(track.kind);el.autoplay=true;
                el.srcObject=new MediaStream([track]);document.body.append(el);tracks[source]=el;
            });
            pupils.push({room:client,tracks});client.connect(()=>pupilTicket(i));
        }
        window.readPupils=()=>Promise.all(pupils.map(async({room,tracks})=>{
            const result={audio:0,frames:0,bytes:0,lost:0,ids:[]};
            for(const [id,{pc}] of room.media?.links||[]){
                if(pc.connectionState!=='connected')continue;
                result.ids.push(id);
                (await pc.getStats()).forEach(row=>{
                    if(row.type!=='inbound-rtp')return;
                    result.audio+=row.totalSamplesReceived||0;
                    result.frames+=row.framesDecoded||0;
                    result.bytes+=row.bytesReceived||0;
                    result.lost+=row.packetsLost||0;
                });
            }
            result.playback=tracks.mic?.currentTime||0;
            return result;
        }));
    },count);
    await page.waitForFunction(()=>pupils.every(({tracks})=>tracks.mic?.currentTime>0&&tracks.camera?.videoWidth===320),{timeout:90000});
    await barrier();
    const read=()=>page.evaluate(()=>readPupils());
    const before=await read(),start=performance.now(),cpu=sample();
    let last=before;
    for(let i=1;i<=seconds;i++){
        await wait(Math.max(0,start+i*1000-performance.now()));sample();
        if(i%5&&i!==seconds)continue;
        const current=await read();
        current.forEach((p,j)=>{
            const prev=last[j];
            if((![1,2].includes(p.ids.length))||p.ids.join()!==prev.ids.join()||p.playback<=prev.playback||p.audio<=prev.audio||p.frames<=prev.frames)throw Error(`stalled or replaced subscriber ${j} at ${i}s: ${JSON.stringify([prev,p])}`);
        });
        last=current;
        if(i%300===0)console.log('progress',i,peakKiB,peakFD);
    }
    const elapsed=(performance.now()-start)/1000;
    const diff=key=>last.map((p,i)=>p[key]-before[i][key]);
    const sum=key=>diff(key).reduce((a,b)=>a+b,0);
    const result={pupils:count,receiverPCs:last.reduce((n,p)=>n+p.ids.length,0),seconds:elapsed,additionalTicketRequests:admissions,peakKiB,peakFD,
        coreCPUPercent:100*(sample()-cpu)/elapsed,minFPS:Math.min(...diff('frames'))/elapsed,
        minAudioPlayback:Math.min(...diff('playback')),aggregatePayloadMbps:8*sum('bytes')/elapsed/1e6,lost:sum('lost')};console.log(result);
    await page.evaluate(()=>pupils.forEach(({room})=>room.close()));
    return result;
};
