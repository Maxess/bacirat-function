    // Included only in the isolated pilot build. No polling or silent fallback
    // to the PHP chat: a room must never acquire two divergent histories.
    function stopPilot(link) {
        const pilot=link?.pilot;
        if (!pilot) return;
        link.pilot=null;
        clearTimeout(pilot.retry);
        clearTimeout(pilot.timeout);
        pilot.ws?.close();
    }
    function startPilot(link) {
        if (link.pilot?.sid===scope(link).sid) return;
        stopPilot(link);
        const binding=scope(link), pilot=link.pilot={sid:binding.sid,attempt:0};
        const valid=()=>active===link && link.pilot===pilot && hasAccess() && scope(link).sid===binding.sid;
        const connect=async()=>{
            if (!valid()) return;
            let ws;
            const retry=()=>{
                if (!valid() || pilot.ws!==ws) return;
                clearTimeout(pilot.timeout);
                pilot.ws=undefined;pilot.ready=false;pilot.pending=null;
                pilot.retry=setTimeout(connect,Math.min(15000,600*2**Math.min(5,pilot.attempt++))+Math.random()*500);
            };
            try {
                const {ticket}=await api('live-ticket',binding);
                if (!valid()) return;
                ws=pilot.ws=new window.WebSocket(`wss://${window.location.host}/live/ws`);
                pilot.timeout=setTimeout(()=>ws.close(),9000);
                ws.onopen=()=>valid()?ws.send(JSON.stringify({ticket,ChatWire:1})):ws.close();
                ws.onclose=retry;
                const chat=(user,text,n,recent)=>({author:user,text,n,recent,
                    by:personName(user===link.room.localParticipant.identity?link.room.localParticipant:
                        link.room.remoteParticipants.get(user)||{identity:user})});
                ws.onmessage=({data})=>{
                    if (!valid() || ws!==pilot.ws) return ws.close();
                    try {
                        const packet=JSON.parse(data);
                        const {Snapshot:s,error}=packet;
                        const e=Array.isArray(packet)?{Seq:packet[0],Kind:4,Member:{User:packet[1]},Text:packet[2]}:packet.Event;
                        if (error) {pilot.pending=null;note('پیام پذیرفته نشد؛ متن و فاصلهٔ ارسال را بررسی کنید.');return;}
                        if (s && !pilot.ready && s.Room.Epoch===binding.epoch) {
                            clearTimeout(pilot.timeout);pilot.ready=true;pilot.seq=s.Seq;pilot.attempt=0;
                            el('chat-log').replaceChildren();chatCursor=0;
                            pushChat((s.Chat||[]).map((m,i)=>chat(m.User,m.Text,i+1,false)));
                            el('chat-empty').hidden=chatCursor>0;
                            return;
                        }
                        if (!pilot.ready || e.Seq!==pilot.seq+1 || e.Kind===7) return ws.close();
                        pilot.seq=e.Seq;
                        if (e.Kind===4) {
                            if (e.Member.User===link.room.localParticipant.identity && pilot.pending) {
                                if (el('chat-text').value===pilot.pending) el('chat-text').value='';
                                pilot.pending=null;
                            }
                            const messages=pushChat([chat(e.Member.User,e.Text,e.Seq,true)]);
                            attention.snapshot(state.profiles,messages,false,link.room.localParticipant.identity);
                        }
                    } catch (_) {ws.close();}
                };
            } catch (_) {retry();}
        };
        connect();
    }
