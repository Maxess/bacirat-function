// The caller owns capture tracks and the authenticated classroom WebSocket.
// Create after Snapshot. Closing a media link never stops the capture device.
export class ClassroomMedia {
    constructor(socket, config = {}) {
        this.socket = socket;
        this.config = config;
        this.links = new Map();
        this.intents = new Set();
        this.weak=false;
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
                want.live=live;
                if(want.paused)live.video(false);
                const check=()=>{
                    if (generation!==want.generation) return;
                    const state=live.pc.connectionState;
                    if (state==='failed'||state==='closed') return retry();
                    if (state==='connected') {clearTimeout(want.grace);want.tries=0;}
                    else if (state==='disconnected') {clearTimeout(want.grace);want.grace=setTimeout(retry,4500);}
                };
                if(source==='screen'&&member){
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
                if (e.message!=='media denied'||source==='screen'||source==='screenAudio') retry();
            }
        };
        const stop=()=>{this.intents.delete(want);want.reset();track?.removeEventListener('ended',stop);};
        if(source==='av')stop.video=enabled=>{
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
    // Browser-local RTC counters only. No HTTP or signalling traffic.
    monitor() {
        clearInterval(this.monitorTimer);
        let good=0,busy=false,unmeasured=0;
        const previous=new WeakMap();
        const sample=async()=>{
            if (busy) return;
            busy=true;
            try {
                let bad=false, measured=false;
                for(const w of this.intents){
                    const pc=w.live?.pc;
                    if(!pc||pc.connectionState!=='connected') continue;
                    const stats=await pc.getStats();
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
                        if(row.type==='candidate-pair'&&row.nominated&&row.currentRoundTripTime!=null){
                            measured=true;
                            bad ||= row.currentRoundTripTime>0.45;
                        }
                        if(row.type==='remote-inbound-rtp'&&Number.isFinite(row.fractionLost)){
                            measured=true;bad ||= row.fractionLost>0.07;
                        }
                        if(row.type==='inbound-rtp'&&row.packetsReceived!=null&&row.packetsLost!=null){
                            let streams=previous.get(pc);
                            if(!streams){streams=new Map();previous.set(pc,streams);}
                            if(row.kind==='video'&&w.paused)return;
                            const last=streams.get(row.ssrc);streams.set(row.ssrc,row);
                            if(row.kind==='video'&&w.resetVideoStats){w.resetVideoStats=false;return;}
                            if(!last||last.ssrc!==row.ssrc) return;
                            if(w.source==='screen'&&w.member&&w.live?.pc===pc&&Number.isFinite(row.framesDecoded)){
                                // Static slides can legitimately produce no new RTP. Recover
                                // only if incoming video cannot be decoded for two samples.
                                const stuck=row.bytesReceived>last.bytesReceived&&row.framesDecoded===last.framesDecoded;
                                w.stalls=stuck?w.stalls+1:0;
                                if(w.stalls>=2){w.recover?.();return;}
                            }
                            const lost=row.packetsLost-last.packetsLost;
                            const total=row.packetsReceived-last.packetsReceived+lost;
                            if(total>=20){measured=true;bad ||= lost/total>0.07;}
                        }
                    });
                }
                // Video-only viewers lose all stats when video is paused.
                // Allow a bounded retry instead of staying suspended forever.
                if(!measured) {
                    if(this.weak && this.socket.readyState===1 && ++unmeasured>=6){
                        unmeasured=0;this.setConstrained(false);
                    }
                    return;
                }
                unmeasured=0;
                if(bad){good=0;this.setConstrained(true);}
                else if(++good>=5) this.setConstrained(false);
            } catch { good=0; } finally {busy=false;}
        };
        this.monitorTimer=setInterval(sample,3000);
    }
    setConstrained(weak) {
        if (this.weak===weak) return;
        this.weak=weak;
        const existing=[...this.intents];
        this.onQuality?.(weak);
        for (const w of existing) {
            if (!['camera','screen'].includes(w.source)) continue;
            if (w.member) {
                if(w.source==='screen')continue;
                if(weak&&w.live)w.onTrack?.(null);
                w.start();
            }
            else if (w.live) this.limit(w.live.pc,w.source).catch(()=>{});
        }
    }
    async limit(pc,source) {
        const sender=pc.getSenders()[0];
        const params=sender.getParameters();
        if (!params.encodings?.length) return;
        const audio=['mic','screenAudio'].includes(source);
        const encoding=params.encodings[0];
        encoding.maxBitrate=({mic:32000,screenAudio:24000,cameraLow:25000,archive:this.weak?380000:900000,
            camera:this.weak?50000:350000,screen:this.weak?420000:1500000})[source];
        if (!audio) encoding.maxFramerate=source==='screen'?(this.weak?8:12):source==='cameraLow'||this.weak?8:15;
        if (source==='cameraLow') encoding.scaleResolutionDownBy=3;
        if(source==='screen'){
            const width=sender.track?.getSettings?.().width||0;
            encoding.scaleResolutionDownBy=Math.max(1,width/(this.weak?720:960));
        }
        await sender.setParameters(params);
    }
    publish(source, track) {
        return this.open(source, track, null);
    }
    subscribe(source, member, onTrack) {
        return this.open(source, null, member, onTrack);
    }
    async open(source, track, member, onTrack) {
        const Rights = {av:3,mic:1, camera:2, screen:4, screenAudio:16, cameraLow:32, archive:64}[source];
        const kind = Rights === 3 || Rights === 1 || Rights === 16 ? 'audio' : 'video';
        if (!Rights || (source==='av'&&track) || (track ? track.kind !== kind : !member?.SID&&!member?.Slot)) throw Error('invalid media source');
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
            for(const mediaKind of source==='av'?['audio','video']:[kind]){
                const tr = pc.addTransceiver(track || mediaKind, {direction:track?'sendonly':'recvonly'});
                const codecs = RTCRtpReceiver.getCapabilities(mediaKind).codecs.filter(c =>
                    c.mimeType.toLowerCase() === (mediaKind==='audio'?'audio/opus':'video/vp8'));
                if (!codecs.length) throw Error('codec unavailable');
                tr.setCodecPreferences(codecs);
            }
            if (onTrack) pc.ontrack = e => onTrack(e.track);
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
                    ...(track ? {Op:'publish',...(this.composite?{Composite:true}:{})} : member.Slot?{Op:'subscribe',Slot:member.Slot}:{Op:'subscribe',User:member.User,SID:member.SID})}));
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
            for (const entry of this.receivers.values()) {
                entry.stop();
                for(const name of entry.name==='av'?['mic','camera']:[entry.name])this.onTrack(entry.member,name,null);
            }
            this.receivers.clear();
        };
        this.receive=({data})=>{
            const packet=JSON.parse(data);
            if (packet.ID) return;
            if (packet.error) return this.onEvent(packet);
            if (packet.Snapshot) {
                const s=packet.Snapshot;
                const key=JSON.stringify([s.Room.Lesson,s.Room.Epoch]);
                if ((this.key && this.key!==key)||!s.People?.some(p=>p.User===this.identity)) return this.close();
                this.key=key;
                if (this.recovery) {
                    clearTimeout(this.recovery.deadline);
                    this.recovery.tries=0;
                }
                this.stableAudio=packet.audioSlots===2;
                this.bundleAV=packet.bundleAV===true;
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
                    ws.send(JSON.stringify({ticket:auth.ticket,ChatWire:1,BoardWire:1}));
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
    sync(user) {
        if (user===this.identity || !this.media) return;
        const m=this.people.get(user);
        const routed=this.stableAudio&&this.syncVoice(user,m);
        const mask=(m?.Sources||0)&(routed?~1:~0);
        const low=(this.small.has(user)||this.media.weak)&&!!(mask&32);
        const avKey=JSON.stringify([user,'av']);
        let av=this.receivers.get(avKey);
        const show=!this.audioOnly&&!this.hidden.has(user)&&!low&&!this.media.weak;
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
        for(const [name,bit] of [['mic',1],['screenAudio',16],['screen',4],['camera',2],['cameraLow',32]]) {
            const key=JSON.stringify([user,name]);
            const old=this.receivers.get(key);
            const enabled=!(av&&(bit===1||bit===2))&&!!(mask&bit) && (bit===1||bit===16||(!this.audioOnly&&!this.hidden.has(user)&&
                (bit===4||(bit===32?low:!low))));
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
