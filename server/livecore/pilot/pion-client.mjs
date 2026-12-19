// Hysteresis is local to a viewer. Never lower a publisher's rate because
// the same browser is struggling to receive a different participant.
export class LinkPressure {
    level=0; good=0; stress=0;
    sample(loss,rtt,jitter) {
        const severe=loss>.07||rtt>.45||jitter>.09;
        const busy=loss>.025||rtt>.25||jitter>.045;
        if(busy){
            this.good=0;
            if(severe)this.level=2;
            else if(++this.stress>=2)this.level=Math.max(1,this.level);
        }else{
            this.stress=0;
            if(++this.good>=4){this.level=Math.max(0,this.level-1);this.good=0;}
        }
        return this.level;
    }
}
export function thumbnail(width,wasSmall,expanded){
    return !expanded && (width<=0?wasSmall:width<(wasSmall?420:340));
}

// The caller owns capture tracks and the authenticated classroom WebSocket.
// Create after Snapshot. Closing a media link never stops the capture device.
export class ClassroomMedia {
    constructor(socket, config = {}) {
        this.socket = socket;
        this.config = config;
        this.links = new Map();
        this.intents = new Set();
        this.weak=false;
        this.down=new LinkPressure();this.up=new LinkPressure();
        this.message = ({data}) => {
            const {ID, SDP, error} = JSON.parse(data);
            const entry = this.links.get(ID);
            if (!entry) return;
            if (error) entry.reject(new Error(error));
            else if (SDP) entry.resolve(SDP);
        };
        socket.addEventListener('message', this.message);
        this.disconnect=()=>{
            for(const w of this.intents) w.reset();
            for(const link of this.links.values()) link.detach();
        };
        socket.addEventListener('close',this.disconnect,{once:true});
    }
    rebind(socket,config,people) {
        this.socket.removeEventListener('message',this.message);
        this.socket.removeEventListener('close',this.disconnect);
        this.disconnect();
        this.socket=socket;
        this.config=config;
        socket.addEventListener('message',this.message);
        socket.addEventListener('close',this.disconnect,{once:true});
        for(const w of this.intents) {
            if(w.member&&!people.some(p=>p.User===w.member.User&&p.SID===w.member.SID)) w.stop();
            else w.start();
        }
    }
    // Stable intent across ICE failures. Rebind after a fresh portal admission;
    // never recapture screen or camera and never carry a remote SID across joins.
    maintain(source, track, member, onTrack) {
        const want={source,track,member,onTrack,tries:0,generation:0};
        this.intents.add(want);
        want.reset=()=>{
            ++want.generation;
            clearTimeout(want.retry);
            clearTimeout(want.firstFrame);
            clearTimeout(want.grace);
            want.live?.detach();
            want.live=null;
        };
        want.start=async()=>{
            want.reset();
            const generation=want.generation;
            if (!this.intents.has(want)||this.socket.readyState!==1||track?.readyState==='ended') return;
            if (this.weak && source==='camera' && member) return;
            const retry=()=>{
                if (generation!==want.generation) return;
                want.reset();
                want.retry=setTimeout(want.start,Math.min(15000,500*2**Math.min(want.tries++,5))+Math.random()*400);
            };
            try {
                const live=await this.open(source,track,member,onTrack);
                if (generation!==want.generation) return live.detach();
                want.live=live;want.repair=retry;want.frozen=0;
                if(want.paused)live.video(false);
                const check=()=>{
                    if (generation!==want.generation) return;
                    const state=live.pc.connectionState;
                    if (state==='failed'||state==='closed') return retry();
                    if (state==='connected') {clearTimeout(want.grace);want.tries=0;}
                    else if (state==='disconnected') {clearTimeout(want.grace);want.grace=setTimeout(retry,4500);}
                };
                if(source==='dual'){
                    for(const r of live.pc.getReceivers())r.track.addEventListener('ended',()=>{
                        if(generation===want.generation)member.fallback();
                    },{once:true});
                    want.firstFrame=setTimeout(async()=>{
                        const stats=await live.pc.getStats().catch(()=>null);
                        if(generation!==want.generation||!stats)return;
                        const decoded=new Set();
                        stats.forEach(r=>{if(r.type==='inbound-rtp'&&r.framesDecoded>0)decoded.add(r.ssrc);});
                        if(decoded.size<2)member.fallback();
                    },8000);
                }
                if(['screen','screenLow'].includes(source)&&member){
                    want.recover=retry;want.stalls=0;
                    // A late join can miss the only keyframe of a static slide.
                    // Retry twice at most; never restart a decoded still image.
                    want.firstFrame=setTimeout(async()=>{
                        if(generation!==want.generation||live.pc.connectionState!=='connected')return;
                        const stats=await live.pc.getStats().catch(()=>null);
                        if(!stats||generation!==want.generation)return;
                        let frames=0;
                        stats.forEach(r=>{if(r.type==='inbound-rtp')frames+=r.framesDecoded||0;});
                        if(!frames&&(want.blankRetries||0)<2){want.blankRetries=(want.blankRetries||0)+1;retry();}
                    },8000);
                    // Some browsers keep ICE connected after the remote track ends.
                    for(const receiver of live.pc.getReceivers?.()||[])receiver.track?.addEventListener('ended',retry,{once:true});
                }
                live.pc.onconnectionstatechange=check;
                check();
            } catch (e) {
                if((member?.voiceBundle||source==='dual')&&generation===want.generation&&this.socket.readyState===1){
                    member.fallback();return;
                }
                if (e.message!=='media denied'||['screen','screenLow','screenAudio'].includes(source)) retry();
            }
        };
        const stop=()=>{this.intents.delete(want);want.reset();track?.removeEventListener('ended',stop);};
        if(source==='av'||member?.laneVideo)stop.video=enabled=>{
            if(!!want.paused===!enabled)return;
            want.paused=!enabled;
            // A resumed sender retains its sequence space. The intentional gap
            // must not trigger congestion control and pause it again.
            want.resetVideoStats=true;want.live?.video(enabled);
        };
        if(source==='archive')stop.layoutChanged=()=>{want.changed=true;want.baseline=false;want.stalls=0;};
        want.stop=stop;
        track?.addEventListener('ended',stop,{once:true});
        want.start();
        return stop;
    }
    // Only report bounded aggregate estimates on a negotiated classroom socket.
    monitor() {
        clearInterval(this.monitorTimer);
        let busy=false,unmeasured=0,speaking=null;
        const audioStats=new WeakMap(),streamsByPC=new WeakMap();
        const previous=new WeakMap();
        const sample=async()=>{
            if (busy) return;
            busy=true;
            try {
                let measured=false;
                const media={Audio:0,Video:0,Frames:0,SendKbps:0,ReceiveKbps:0,Retries:0,Flows:0,Stalls:0};
                const readings=[null,null],losses=[null,null];
                for(const w of this.intents){
                    const pc=w.live?.pc;
                    if(!pc||pc.connectionState!=='connected') continue;
                    const stats=await pc.getStats().catch(()=>null);
                    if(!stats||w.live?.pc!==pc)continue;
                    const direction=w.track?1:0;
                    const measure=(loss=null,rtt=0,jitter=0)=>{
                        if(Number.isFinite(loss))losses[direction]=Math.max(losses[direction]??0,Math.min(1000,Math.round(loss*1000)));
                        const v=readings[direction]??=[0,0,0];
                        v[0]=Math.max(v[0],loss);v[1]=Math.max(v[1],rtt);v[2]=Math.max(v[2],jitter);
                    };
                    if(w.source==='archive'&&w.live?.pc===pc){
                        // A healthy ICE connection can still carry a frozen encoder.
                        // Check only after a layout change, never on a static board.
                        stats.forEach(row=>{
                            if(row.type!=='outbound-rtp'||!Number.isFinite(row.framesSent))return;
                            const last=previous.get(pc);
                            previous.set(pc,{frames:row.framesSent});
                            if(!w.changed)return;
                            if(!last||!w.baseline){w.baseline=true;return;}
                            if(row.framesSent>last.frames){w.changed=false;w.stalls=0;return;}
                            w.stalls=(w.stalls||0)+1;
                            if(w.stalls>=2){w.changed=false;w.stalls=0;w.stop.onStall?.();}
                        });
                    }
                    stats.forEach(row=>{
                        if(['inbound-rtp','outbound-rtp'].includes(row.type)&&(!w.paused||row.kind==='audio')){
                            let map=streamsByPC.get(pc);
                            if(!map){map=new Map();streamsByPC.set(pc,map);}
                            const key=row.type+':'+row.ssrc,prev=map.get(key);
                            map.set(key,row);
                            const dt=(row.timestamp-prev?.timestamp)/1000;
                            if(dt>0&&dt<10){
                                measured=true;
                                const rate=k=>Math.max(0,(row[k]-prev[k])/dt)||0;
                                if(row.type==='outbound-rtp'){
                                    media.SendKbps+=rate('bytesSent')*.008;
                                    media.Retries+=rate('retransmittedPacketsSent');
                                }else{
                                    const packets=rate('packetsReceived');
                                    media.ReceiveKbps+=rate('bytesReceived')*.008;
                                    media[row.kind==='audio'?'Audio':'Video']+=packets;
                                    media.Frames+=rate('framesDecoded');
                                    if(packets>0)media.Flows++;
                                    // Never replace bundled audio, silent Opus or a static slide.
                                    if((w.source==='camera'||w.member?.laneVideo)&&w.member&&row.kind==='video'&&!this.weak){
                                        w.frozen=packets>0&&Number.isFinite(row.framesDecoded)&&row.framesDecoded===prev.framesDecoded?(w.frozen||0)+1:0;
                                        if(w.frozen>=3){
                                            media.Stalls++;
                                            if(!w.lastRepair||performance.now()-w.lastRepair>60000){
                                                w.lastRepair=performance.now();w.frozen=0;
                                                if(w.member.laneVideo)w.member.split();else w.repair?.();
                                                return;
                                            }
                                        }
                                    }
                                }
                            }
                        }
                        if(w.track&&w.source==='mic'&&row.type==='media-source'&&row.kind==='audio'){
                            const prev=audioStats.get(pc);audioStats.set(pc,row);
                            const duration=row.totalSamplesDuration-prev?.totalSamplesDuration;
                            const energy=row.totalAudioEnergy-prev?.totalAudioEnergy;
                            if(duration>0&&energy>=0)speaking=!!speaking||energy/duration>0.0001;
                        }
                        if(row.type==='candidate-pair'&&row.nominated&&row.currentRoundTripTime!=null){
                            measure(null,row.currentRoundTripTime);
                        }
                        if(row.type==='remote-inbound-rtp'&&Number.isFinite(row.fractionLost)){
                            measure(row.fractionLost);
                        }
                        if(row.type==='inbound-rtp'&&row.packetsReceived!=null&&row.packetsLost!=null){
                            let streams=previous.get(pc);
                            if(!streams){streams=new Map();previous.set(pc,streams);}
                            if(row.kind==='video'&&w.paused)return;
                            const last=streams.get(row.ssrc);streams.set(row.ssrc,row);
                            if(row.kind==='video'&&w.resetVideoStats){w.resetVideoStats=false;return;}
                            if(!last||last.ssrc!==row.ssrc) return;
                            if(w.source==='dual'&&w.member&&w.live?.pc===pc&&Number.isFinite(row.framesDecoded)){
                                const frozen=row.bytesReceived>last.bytesReceived&&row.framesDecoded===last.framesDecoded;
                                const stalls=w.dualStalls??=new Map();
                                stalls.set(row.ssrc,frozen?(stalls.get(row.ssrc)||0)+1:0);
                                if(stalls.get(row.ssrc)>=2){w.member.fallback();return;}
                            }
                            if(['screen','screenLow'].includes(w.source)&&w.member&&w.live?.pc===pc&&Number.isFinite(row.framesDecoded)){
                                // Static slides can legitimately produce no new RTP. Recover
                                // only if incoming video cannot be decoded for two samples.
                                const stuck=row.bytesReceived>last.bytesReceived&&row.framesDecoded===last.framesDecoded;
                                w.stalls=stuck?w.stalls+1:0;
                                if(w.stalls>=2){w.recover?.();return;}
                            }
                            const lost=row.packetsLost-last.packetsLost;
                            const total=row.packetsReceived-last.packetsReceived+lost;
                            if(total>=20)measure(lost/total,0,row.kind==='audio'?row.jitter||0:0);
                        }
                    });
                }
                const now=performance.now();
                if(this.reportHealth&&readings.some(Boolean)&&now-(this.lastReport||0)>=10000&&this.socket.readyState===1&&this.socket.bufferedAmount<2048){
                    const peak=i=>Math.max(...readings.map(v=>v?.[i]||0));
                    for(const k of Object.keys(media))media[k]=Math.min(1000000,Math.round(media[k]));
                    this.socket.send(JSON.stringify({Op:'quality',Media:measured?media:null,Speaking:speaking,NoLossData:losses.every(x=>x===null),ReceiveLoss:losses[0],SendLoss:losses[1],Enabled:!!this.screenLayers&&this.weak,RTT:Math.min(60000,Math.round(peak(1)*1000)),Loss:Math.min(1000,Math.round(peak(0)*1000))}));
                    this.lastReport=now;speaking=null;
                }
                if(readings[1])this.uplink(this.up.sample(...readings[1]));
                if(readings[0]){
                    unmeasured=0;this.receiveLevel(this.down.sample(...readings[0]));
                }else if(this.down.level&&this.socket.readyState===1&&++unmeasured>=6){
                    this.down=new LinkPressure();this.receiveLevel(0);unmeasured=0;
                }
            } catch { /* A closing peer must not break the next sample. */ } finally {busy=false;}
        };
        this.monitorTimer=setInterval(sample,3000);
    }
    setConstrained(weak) {
        this.uplink(weak?2:0);
        this.receiveLevel(weak?2:0);
    }
    uplink(level){
        if(this.sendLevel===level)return;
        this.sendLevel=level;
        for(const w of this.intents)if(w.track&&w.live&&['camera','cameraLow','screen','screenLow'].includes(w.source))
            this.limit(w.live.pc,w.source).catch(()=>{});
    }
    receiveLevel(level){
        const weak=level===2,changed=this.weak!==weak;
        if(!changed&&this.economy===(level>0))return;
        this.economy=level>0;
        this.weak=weak;
        for(const w of this.intents){
            for(const receiver of w.live?.pc.getReceivers?.()||[]){
                if(receiver.track?.kind==='audio'&&'jitterBufferTarget' in receiver){
                    try{receiver.jitterBufferTarget=[40,65,90][level];}catch{}
                }
            }
        }
        const existing=[...this.intents];
        this.onQuality?.(weak);
        if(!changed)return;
        for (const w of existing) {
            if(!this.intents.has(w))continue;
            if(w.source!=='camera'||!w.member)continue;
            if(weak&&w.live)w.onTrack?.(null);
            w.start();
        }
    }
    async limit(pc,source) {
        const sender=pc.getSenders()[0];
        const params=sender.getParameters();
        if (!params.encodings?.length) return;
        const audio=['mic','screenAudio'].includes(source);
        const encoding=params.encodings[0];
        const level=this.sendLevel||0;
        encoding.maxBitrate=({mic:32000,screenAudio:24000,cameraLow:[96000,64000,32000][level],screenLow:[260000,200000,140000][level],archive:900000,
            camera:[350000,180000,50000][level],screen:[1500000,850000,420000][level]})[source];
        if (!audio) encoding.maxFramerate=source==='screen'?[12,10,8][level]:['cameraLow','screenLow'].includes(source)?8:source==='camera'?[15,12,8][level]:15;
        if(['screen','cameraLow','screenLow'].includes(source)){
            const width=sender.track?.getSettings?.().width||0;
            encoding.scaleResolutionDownBy=Math.max(1,width/(source==='screen'?[960,840,720][level]:source==='screenLow'?640:256));
        }
        if(!audio&&level>0&&['camera','cameraLow','screen','screenLow'].includes(source)&&'priority' in encoding){
            encoding.priority=source.startsWith('screen')?'medium':'very-low';
        }else if(!audio&&'priority' in encoding)encoding.priority='low';
        if(audio){
            // A browser without DSCP/priority support must retain its Opus cap.
            if('priority' in encoding)encoding.priority='high';
            if('networkPriority' in encoding)encoding.networkPriority='high';
        }
        try{await sender.setParameters(params);}catch(e){
            if(!audio){if(!('priority' in encoding))throw e;delete encoding.priority;await sender.setParameters(params);return;}
            const fallback=sender.getParameters();fallback.encodings[0].maxBitrate=encoding.maxBitrate;
            await sender.setParameters(fallback);
        }
    }
    publish(source, track) {
        return this.open(source, track, null);
    }
    subscribe(source, member, onTrack) {
        return this.open(source, null, member, onTrack);
    }
    async open(source, track, member, onTrack) {
        const Rights = member?.laneVideo?3:{dual:6,av:3,mic:1, camera:2, screen:4, screenAudio:16, cameraLow:32, archive:64, screenLow:128}[source];
        const kind = Rights === 3 || Rights === 1 || Rights === 16 ? 'audio' : 'video';
        if (!Rights || ((source==='av'||source==='dual')&&track) || (track ? track.kind !== kind : !member?.SID&&!member?.Slot)) throw Error('invalid media source');
        const ID = crypto.randomUUID();
        const pc = new RTCPeerConnection(this.config);
        const entry = {pc};
        const detach = () => {
            if (!this.links.delete(ID)) return;
            pc.close();
            entry.reject?.(Error('media detached'));
            if (this.socket.readyState === 1) this.socket.send(JSON.stringify({Op:'detach',ID}));
        };
        entry.detach = detach;
        this.links.set(ID,entry);
        const timeout = setTimeout(detach,15000);
        try {
            const routes=[];
            for(const mediaKind of member?.laneVideo?['audio','audio','audio','video']:member?.voiceBundle?['audio','audio','audio']:source==='dual'?['video','video']:source==='av'?['audio','video']:[kind]){
                const tr = pc.addTransceiver(track || mediaKind, {direction:track?'sendonly':'recvonly'});
                const codecs = RTCRtpReceiver.getCapabilities(mediaKind).codecs.filter(c =>
                    c.mimeType.toLowerCase() === (mediaKind==='audio'?'audio/opus':'video/vp8'));
                if (!codecs.length) throw Error('codec unavailable');
                tr.setCodecPreferences(codecs);
                if(member?.voiceBundle||source==='dual')routes.push(tr);
            }
            if (onTrack) pc.ontrack = e => {
                if(e.track.kind==='audio'&&'jitterBufferTarget' in e.receiver){
                    try{e.receiver.jitterBufferTarget=this.weak?90:40;}catch{}
                }
                if(member?.voiceBundle||source==='dual'){
                    const slot=routes.indexOf(e.transceiver)+1;
                    if(slot&&this.links.has(ID))onTrack(e.track,slot);
                }else onTrack(e.track);
            };
            pc.onconnectionstatechange = () => { if (pc.connectionState === 'failed') detach(); };
            await pc.setLocalDescription(await pc.createOffer());
            if (pc.iceGatheringState !== 'complete') await new Promise((resolve,reject) => {
                entry.reject = reject;
                pc.onicegatheringstatechange = () => { if (pc.iceGatheringState==='complete') resolve(); };
            });
            if (!this.links.has(ID)) throw Error('cancelled');
            const sdp = await new Promise((resolve,reject) => {
                Object.assign(entry,{resolve,reject});
                this.socket.send(JSON.stringify({ID,Rights,SDP:pc.localDescription.sdp,
                    ...(track ? {Op:'publish',...(this.composite?{Composite:true}:{})} : member.Slot?{Op:'subscribe',Slot:member.Slot,...(member.laneVideo?{User:member.User,SID:member.SID}:{})}:{Op:'subscribe',User:member.User,SID:member.SID})}));
            });
            await pc.setRemoteDescription({type:'answer',sdp});
            if (track) await this.limit(pc,source).catch(()=>{
                // Unsupported sender parameters must not destroy a working share.
                console.warn('Sender settings unavailable',source);
            });
            return {pc,detach,video:Enabled=>{
                if(this.links.has(ID)&&this.socket.readyState===1)this.socket.send(JSON.stringify({Op:'bundle-video',ID,Enabled}));
            }};
        } catch (error) { detach(); throw error; }
        finally { clearTimeout(timeout); }
    }
    close() {
        clearInterval(this.monitorTimer);
        for(const w of this.intents) w.stop();
        this.socket.removeEventListener('close',this.disconnect);
        this.socket.removeEventListener('message',this.message);
        for (const link of this.links.values()) link.detach();
    }
}

// Reconcile subscriptions from authoritative snapshots and deltas only.
// No roster scans on a timer; a replacement must acquire fresh permissions.
export class PionRoom {
    constructor(identity, onTrack, onEvent=()=>{}) {
        this.identity=identity;
        this.onTrack=onTrack;
        this.onEvent=onEvent;
        this.receivers=new Map();
        this.lanes=new Map();
        this.people=new Map();
        this.small=new Set();
        this.hidden=new Set();
        this.clearReceivers=()=>{
            for(const lane of this.lanes.values()){
                lane.stop();if(lane.member)this.onTrack(lane.member,'mic',null);
            }
            this.lanes.clear();
            if(this.sharedCamera)this.onTrack(this.sharedCamera.member,'camera',null);
            this.sharedCamera=null;
            for (const entry of this.receivers.values()) {
                entry.stop();
                for(const name of entry.name==='dual'?['screen','camera']:entry.name==='av'?['mic','camera']:[entry.name])this.onTrack(entry.member,name,null);
            }
            this.receivers.clear();
        };
        this.receive=({data})=>{
            const packet=JSON.parse(data);
            if (packet.ID) return;
            if(packet.screenDemand===true){this.onScreenDemand?.();return;}
            if (packet.error || packet.Minutes) return this.onEvent(packet);
            if (packet.Snapshot) {
                const s=packet.Snapshot;
                const key=JSON.stringify([s.Room.Lesson,s.Room.Epoch]);
                if ((this.key && this.key!==key)||!s.People?.some(p=>p.User===this.identity)) return this.close();
                this.key=key;
                if (this.recovery) {
                    clearTimeout(this.recovery.deadline);
                    this.recovery.tries=0;
                }
                this.stableAudio=packet.audioSlots>=2;
                this.laneVideo=packet.laneVideo===true;
                this.voiceBundle=packet.voiceBundle===true&&packet.audioSlots===3;
                this.bundleAV=packet.bundleAV===true;
                this.dualVideo=packet.dualVideo===true;
                this.seq=s.Seq;
                this.people=new Map(s.People.map(m=>[m.User,m]));
                this.clearReceivers();
                const cfg={iceServers:packet.iceServers||[],iceTransportPolicy:packet.relayOnly?"relay":"all"};
                if (this.media) this.media.rebind(this.ws,cfg,s.People);
                else {
                    this.media=new ClassroomMedia(this.ws,cfg);
                    this.media.composite=this.composite===true;
                    this.media.onQuality=()=>{
                        for (const user of this.people.keys()) this.sync(user);
                    };
                    this.media.monitor();
                }
                this.media.reportHealth=packet.linkHealth===true;
                this.media.screenLayers=packet.screenLayers===true;
                for (const m of s.People) this.sync(m.User);
                this.onEvent(packet);
                return;
            }
            const e=Array.isArray(packet)?{Seq:packet[0],Kind:4,Member:{User:packet[1]},Text:packet[2]}:packet.Event;
            if(e?.XY){
                const bytes=atob(e.XY);e.Points=[];
                for(let i=0;i<bytes.length;i+=4)e.Points.push({X:bytes.charCodeAt(i)*256+bytes.charCodeAt(i+1),Y:bytes.charCodeAt(i+2)*256+bytes.charCodeAt(i+3)});
                delete e.XY;
                if(e.Kind===0)return this.onEvent({Preview:e});
            }
            if (!e || e.Seq!==this.seq+1) return this.ws.close();
            this.seq=e.Seq;
            if ([1,2,3,12].includes(e.Kind)) {
                if (e.Kind===2) this.people.delete(e.Member.User);
                else this.people.set(e.Member.User,e.Member);
                this.sync(e.Member.User);
            }
            this.onEvent({Event:e});
            if (e.Kind===7) this.close();
        };
    }
    // The portal supplies a fresh, single-use ticket per attempt. A callback
    // returning null explicitly ends admission. Only one attempt can own a socket.
    connect(issue, url=`wss://${location.host}/live/ws`) {
        if (this.recovery || this.ws) throw Error('room already bound');
        const r=this.recovery={tries:0};
        const current=()=>this.recovery===r;
        const retry=()=>{
            if (!current()) return;
            clearTimeout(r.deadline);
            clearTimeout(r.timer);
            const delay=Math.min(15000,500*2**Math.min(r.tries++,5));
            r.timer=setTimeout(attempt,delay+Math.random()*300);
        };
        const attempt=async()=>{
            if (!current()) return;
            let ws;
            const controller=r.controller=new AbortController();
            r.deadline=setTimeout(()=>controller.abort(),12000);
            try {
                const auth=await issue(controller.signal);
                clearTimeout(r.deadline);
                if (!current()) return;
                if (controller.signal.aborted) return retry();
                if (auth===null) return this.close();
                if (!auth?.ticket) return retry();
                ws=new WebSocket(url);
                this.bind(ws);
                r.deadline=setTimeout(()=>ws.close(),12000);
                ws.onopen=()=>{
                    if (!current()||this.ws!==ws) return ws.close();
                    ws.send(JSON.stringify({ticket:auth.ticket,ChatWire:1,MinuteFeed:true,BoardWire:1,ScreenLayers:true}));
                };
                ws.onclose=()=>{if (this.ws===ws) retry();};
            } catch (err) {
                if (ws) ws.close();
                if (err?.permanent) this.close();
                else retry();
            }
        };
        attempt();
    }
    bind(ws) {
        this.ws?.removeEventListener('message',this.receive);
        this.ws?.removeEventListener('close',this.clearReceivers);
        this.ws=ws;
        ws.addEventListener('close',this.clearReceivers);
        ws.addEventListener('message',this.receive);
    }
    setAudioOnly(enabled) {
        this.audioOnly=enabled;
        for(const user of this.people.keys())this.sync(user);
    }
    view(user,visible,small=false) {
        if (visible) this.hidden.delete(user); else this.hidden.add(user);
        if (small) this.small.add(user); else this.small.delete(user);
        this.sync(user);
    }
    syncVoice(user,m){
        const slot=(m?.Sources&1)&&m.MicSlot;
        for(const [k,lane] of this.lanes){
            if(lane.member?.User===user&&(k!==slot||lane.member.SID!==m?.SID)){
                this.onTrack(lane.member,'mic',null);lane.member=null;
            }
        }
        if(!slot)return false;
        // One receiver transport, independent per-slot tracks. Route by transceiver,
        // never by arrival order (the first active speaker may own any slot).
        if(this.voiceBundle&&!this.lanes.size){
            const lanes=[1,2,3].map(k=>{
                const lane={stop:()=>{}};this.lanes.set(k,lane);return lane;
            });
            const attach=this.laneVideo&&(m.Sources&2)&&!(m.Sources&4)&&!this.media.weak&&!this.audioOnly&&!this.hidden.has(user)&&!this.small.has(user)&&!this.receivers.has(JSON.stringify([user,'camera']));
            const shared=attach?{member:m,show:true}:null;
            if(shared)this.sharedCamera=shared;
            const fallback=()=>{
                if(this.lanes.get(1)!==lanes[0])return;
                if(shared){
                    this.laneVideo=false;
                    if(this.sharedCamera===shared){this.sharedCamera=null;this.onTrack(m,'camera',null);}
                }else this.voiceBundle=false;
                lanes[0].stop();
                this.lanes.clear();
                for(const lane of lanes)if(lane.member){
                    this.onTrack(lane.member,'mic',null);
                    this.sync(lane.member.User);
                }
            };
            const split=()=>{
                if(!shared||this.sharedCamera!==shared)return;
                this.sharedCamera=null;lanes[0].stop.video(false);
                this.onTrack(m,'camera',null);this.sync(user);
            };
            lanes[0].stop=this.media.maintain('mic',null,{Slot:1,voiceBundle:true,fallback,...(shared?{laneVideo:true,User:user,SID:m.SID,split}:{})},(t,k)=>{
                if(k===4&&shared&&this.sharedCamera===shared){
                    shared.video=t;t?.addEventListener?.('ended',()=>{if(shared.video===t)split();},{once:true});if(shared.show)this.onTrack(m,'camera',t);return;
                }
                const lane=lanes[k-1];
                if(!lane||this.lanes.get(k)!==lane)return;
                lane.track=t;
                if(lane.member)this.onTrack(lane.member,'mic',t);
            });
        }
        let lane=this.lanes.get(slot);
        if(!lane){
            lane={};this.lanes.set(slot,lane);
            lane.stop=this.media.maintain('mic',null,{Slot:slot},t=>{
                if(this.lanes.get(slot)!==lane)return;
                lane.track=t;
                if(lane.member)this.onTrack(lane.member,'mic',t);
            });
        }
        if(lane.member?.SID!==m.SID){
            if(lane.member)this.onTrack(lane.member,'mic',null);
            lane.member=m;
            if(lane.track)this.onTrack(m,'mic',lane.track);
        }
        return true;
    }
    // Prepare the alternate screen before dropping the working receiver. A
    // failed optional layer never takes down the original share or its audio.
    syncScreen(user,m,mask){
        const key=JSON.stringify([user,'screen']);
        const visible=!!(mask&4)&&!this.audioOnly&&!this.hidden.has(user);
        let entry=this.receivers.get(key);
        if(entry&&(!visible||entry.sid!==m.SID)){
            entry.stop();this.receivers.delete(key);this.onTrack(entry.member,'screen',null);entry=null;
        }
        if(!visible)return;
        const target=this.media.weak&&this.media.screenLayers&&(mask&128)?'screenLow':'screen';
        if(!entry){
            entry={sid:m.SID,member:m,name:'screen',stop:()=>{entry.cancel?.();entry.current?.();}};
            this.receivers.set(key,entry);
        }
        if(entry.target===target)return;
        entry.cancel?.();entry.target=target;
        if(entry.source===target)return;
        let cancelled=false,probe,timer,stop;
        const releaseProbe=()=>{if(probe){probe.onloadeddata=null;probe.srcObject=null;probe=null;}};
        const cleanup=()=>{clearTimeout(timer);releaseProbe();};
        entry.cancel=()=>{cancelled=true;cleanup();stop?.();};
        const show=track=>{
            if(cancelled||this.receivers.get(key)!==entry)return;
            cleanup();
            if(entry.source!==target){
                entry.current?.();entry.source=target;entry.cancel=null;
                entry.current=()=>{cancelled=true;cleanup();stop?.();};
            }
            this.onTrack(m,'screen',track);
        };
        stop=this.media.maintain(target,null,m,track=>{
            if(cancelled||!track)return;
            if(!entry.current||entry.source===target){show(track);return;}
            releaseProbe();
            probe=document.createElement('video');probe.muted=true;probe.playsInline=true;
            probe.onloadeddata=()=>show(track);
            probe.srcObject=new MediaStream([track]);probe.play().catch(()=>{});
        });
        if(target==='screenLow'&&entry.source!==target)timer=setTimeout(()=>{
            if(entry.target===target&&entry.source!==target){
                entry.cancel?.();entry.target='screen';
                if(!entry.current){entry.target=null;this.syncScreen(user,m,mask&~128);}
            }
        },7500);
    }
    sync(user) {
        if (user===this.identity || !this.media) return;
        const m=this.people.get(user);
        const routed=this.stableAudio&&this.syncVoice(user,m);
        let mask=(m?.Sources||0)&(routed?~1:~0);
        const low=(this.small.has(user)||this.media.economy||this.media.weak)&&!!(mask&32);
        const avKey=JSON.stringify([user,'av']);
        let av=this.receivers.get(avKey);
        const show=!this.audioOnly&&!this.hidden.has(user)&&!low&&!this.media.weak;
        const shared=this.sharedCamera;
        if(shared?.member.User===user){
            const valid=!!(mask&2)&&m.SID===shared.member.SID;
            if(shared.show!==(valid&&show)){
                shared.show=valid&&show;this.lanes.get(1)?.stop.video(shared.show);
                if(shared.video)this.onTrack(shared.member,'camera',shared.show?shared.video:null);
            }
            if(valid)mask&=~2;
            else this.sharedCamera=null;
        }
        if(av&&((mask&3)!==3||av.sid!==m.SID)){
            av.stop();this.receivers.delete(avKey);
            this.onTrack(av.member,'mic',null);this.onTrack(av.member,'camera',null);av=null;
        }
        // Never tear down an existing microphone just to consolidate transports.
        if(!av&&this.bundleAV&&show&&(mask&3)===3&&!this.receivers.has(JSON.stringify([user,'mic']))){
            const entry={sid:m.SID,member:m,name:'av',show};
            this.receivers.set(avKey,entry);av=entry;
            entry.stop=this.media.maintain('av',null,m,t=>{
                if(this.receivers.get(avKey)!==entry)return;
                if(t.kind==='audio')this.onTrack(m,'mic',t);
                else {entry.video=t;if(entry.show)this.onTrack(m,'camera',t);}
            });
        }
        if(av&&av.show!==show){
            av.show=show;av.stop.video(show);
            if(av.video)this.onTrack(m,'camera',show?av.video:null);
        }
        // Consolidate only at fresh admission. Never replace an already
        // playing track to save a transport. The screen is transceiver 0.
        const dualKey=JSON.stringify([user,'dual']);
        let dual=this.receivers.get(dualKey);
        const eligible=this.dualVideo&&show&&!av&&(mask&6)===6;
        if(dual&&(!eligible||dual.sid!==m.SID)){
            dual.stop();this.receivers.delete(dualKey);
            for(const name of ['screen','camera'])this.onTrack(dual.member,name,null);
            dual=null;
        }
        if(!dual&&eligible&&!['screen','camera','cameraLow'].some(k=>this.receivers.has(JSON.stringify([user,k])))){
            const entry={sid:m.SID,member:m,name:'dual'};
            this.receivers.set(dualKey,entry);dual=entry;
            const fallback=()=>{
                if(this.receivers.get(dualKey)!==entry)return;
                this.dualVideo=false;this.sync(user);
            };
            entry.stop=this.media.maintain('dual',null,{...m,fallback},(track,slot)=>{
                if(this.receivers.get(dualKey)===entry&&track)this.onTrack(m,slot===1?'screen':'camera',track);
            });
        }
        if(!dual)this.syncScreen(user,m,mask);
        for(const [name,bit] of [['mic',1],['screenAudio',16],['camera',2],['cameraLow',32]]) {
            const key=JSON.stringify([user,name]);
            const old=this.receivers.get(key);
            const enabled=!(dual&&bit===2)&&!(av&&(bit===1||bit===2))&&!!(mask&bit) && (bit===1||bit===16||(!this.audioOnly&&!this.hidden.has(user)&&
                (bit===32?low:!low)));
            if (old && (!enabled||old.sid!==m.SID)) {
                old.stop();this.receivers.delete(key);this.onTrack(m||{User:user},name,null);
            }
            if (!enabled||this.receivers.has(key)) continue;
            const entry={sid:m.SID,member:m,name};
            this.receivers.set(key,entry);
            entry.stop=this.media.maintain(name,null,m,t=>{
                if(this.receivers.get(key)===entry) this.onTrack(m,name,t);
            });
        }
    }
    close() {
        const r=this.recovery;
        this.recovery=null;
        if (r) {
            clearTimeout(r.timer);clearTimeout(r.deadline);r.controller?.abort();
        }
        this.ws?.removeEventListener('message',this.receive);
        this.ws?.removeEventListener('close',this.clearReceivers);
        this.clearReceivers();
        this.media?.close();this.ws?.close();this.people.clear();
    }
}
