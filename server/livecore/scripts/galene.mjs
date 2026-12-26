// Appended to Galène's own static/protocol.js for loopback benchmarks only.
export class PionRoom {
    constructor(user,receive){this.user=user;this.receive=receive;}
    connect(){
        const sc=this.sc=new ServerConnection(), links=new Map();
        sc.onconnected=()=>sc.join(window.benchmarkGroup||'test',this.user,password);
        sc.onjoined=kind=>{
            if(kind!=='join')return;
            this.media={links,maintain:(name,track)=>{
                if(name==='cameraLow')return;
                if(!this.up){this.up=sc.newUpStream();this.up.label='camera';this.up.stream=new MediaStream();}
                this.up.stream.addTrack(track);this.up.pc.addTrack(track,this.up.stream);
            }};
            if(this.user!=='teacher')sc.request({'':['audio','video']});
        };
        sc.ondownstream=c=>{links.set(c.id,c);c.ondowntrack=t=>this.receive({},t.kind==='audio'?'mic':'camera',t);};
        sc.connect('wss://'+location.host+'/ws');
    }
    close(){this.sc.close();}
}
