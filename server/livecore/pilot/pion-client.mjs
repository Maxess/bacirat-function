// The caller owns capture tracks and the authenticated classroom WebSocket.
// Create after Snapshot. Closing a media link never stops the capture device.
export class ClassroomMedia {
    constructor(socket, config = {}) {
        this.socket = socket;
        this.config = config;
        this.links = new Map();
        this.message = ({data}) => {
            const {ID, SDP, error} = JSON.parse(data);
            const entry = this.links.get(ID);
            if (!entry) return;
            if (error) entry.reject(new Error(error));
            else if (SDP) entry.resolve(SDP);
        };
        socket.addEventListener('message', this.message);
        socket.addEventListener('close', () => this.close(), {once:true});
    }
    publish(source, track) {
        return this.open(source, track, null);
    }
    subscribe(source, member, onTrack) {
        return this.open(source, null, member, onTrack);
    }
    async open(source, track, member, onTrack) {
        const Rights = {mic:1, camera:2, screen:4}[source];
        const kind = Rights === 1 ? 'audio' : 'video';
        if (!Rights || (track ? track.kind !== kind : !member?.SID)) throw Error('invalid media source');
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
            const tr = pc.addTransceiver(track || kind, {direction:track?'sendonly':'recvonly'});
            const codecs = RTCRtpReceiver.getCapabilities(kind).codecs.filter(c =>
                c.mimeType.toLowerCase() === (kind==='audio'?'audio/opus':'video/vp8'));
            if (!codecs.length) throw Error('codec unavailable');
            tr.setCodecPreferences(codecs);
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
                    ...(track ? {Op:'publish'} : {Op:'subscribe',User:member.User,SID:member.SID})}));
            });
            await pc.setRemoteDescription({type:'answer',sdp});
            return {pc,detach};
        } catch (error) { detach(); throw error; }
        finally { clearTimeout(timeout); }
    }
    close() {
        this.socket.removeEventListener('message',this.message);
        for (const link of this.links.values()) link.detach();
    }
}
