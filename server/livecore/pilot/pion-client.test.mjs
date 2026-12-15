import test from 'node:test';
import assert from 'node:assert/strict';
import {ClassroomMedia} from './pion-client.mjs';
const settle=()=>new Promise(resolve=>setImmediate(resolve));
test('weak mode keeps both audio paths, resumes and rebinds without old remote SIDs',async()=>{
 const media=new ClassroomMedia(new EventTarget());media.socket.readyState=1;
 const live=new Set();
 media.open=async source=>{live.add(source);return {pc:{connectionState:'connected'},detach:()=>live.delete(source)}};
 const peer={User:'teacher',SID:'old'};
 for(const source of ['mic','screenAudio','camera','screen']) media.maintain(source,null,peer,()=>{});
 await settle();assert.equal(live.size,4);
 media.setConstrained(true);await settle();assert.deepEqual([...live],['mic','screenAudio']);
 media.setConstrained(false);await settle();assert.equal(live.size,4);
 media.socket.dispatchEvent(new Event('close'));assert.equal(live.size,0);
 const next=Object.assign(new EventTarget(),{readyState:1});media.rebind(next,{},[peer]);await settle();assert.equal(live.size,4);
 media.rebind(next,{},[{...peer,SID:'new'}]);await settle();assert.equal(live.size,0);media.close();
});

import {PionRoom} from './pion-client.mjs';
test('leaving cancels pending admission without opening a socket',async()=>{
 const room=new PionRoom('student',()=>{});
 let finish,signal;
 room.connect(s=>{signal=s;return new Promise(ok=>finish=ok)},'wss://example.invalid/live/ws');
 room.close();finish({ticket:'stale'});await settle();
 assert.ok(signal.aborted);assert.equal(room.ws,undefined);assert.equal(room.recovery,null);
});
test('permanent admission denial does not start a retry loop',async()=>{
 const room=new PionRoom('student',()=>{});
 room.connect(async()=>null,'wss://example.invalid/live/ws');await settle();
 assert.equal(room.recovery,null);
});
