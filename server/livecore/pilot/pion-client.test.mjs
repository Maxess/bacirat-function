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
 media.setConstrained(true);await settle();assert.deepEqual([...live],['mic','screenAudio','screen']);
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

test('audio only applies to late publishers and preserves individual visibility',()=>{
 const room=new PionRoom('student',()=>{}), live=new Set();
 room.media={maintain(name){live.add(name);return ()=>live.delete(name)}};
 room.setAudioOnly(true);
 room.people.set('teacher',{User:'teacher',SID:'a',Sources:55});room.sync('teacher');
 assert.deepEqual([...live],['mic','screenAudio']);
 room.view('teacher',false);room.setAudioOnly(false);
 assert.equal(live.size,2);
 room.view('teacher',true,true);assert.ok(live.has('cameraLow')&&!live.has('camera'));
 room.setAudioOnly(true);assert.deepEqual([...live],['mic','screenAudio']);
});

test('bundle pauses video only, restores camera and falls back on revocation',()=>{
 const room=new PionRoom('student',()=>{}), calls=[];
 room.bundleAV=true;
 room.media={maintain(name){calls.push(name);const stop=()=>calls.push('stop '+name);stop.video=on=>calls.push(on);return stop;}};
 const m={User:'teacher',SID:'a',Sources:3};room.people.set(m.User,m);room.sync(m.User);
 room.setAudioOnly(true);room.setAudioOnly(false);
 assert.deepEqual(calls,['av',false,true]);
 m.Sources=1;room.sync(m.User);
 assert.deepEqual(calls,['av',false,true,'stop av','mic']);
 m.Sources=3;room.sync(m.User);assert.equal(calls.at(-1),'camera');
});

test('speaker changes reuse one Opus receiver; idle and self never play',()=>{
 const live=[],seen=[];
 const room=new PionRoom('me',(m,k,t)=>seen.push([m.User,!!t]));
 room.stableAudio=true;
 room.media={maintain(name,track,m,cb){assert.equal(m.Slot,1);live.push(cb);return ()=>live.pop()}};
 for(const user of ['a','b','me','a']){
    const m={User:user,SID:user,Sources:1,MicSlot:1};room.people.set(user,m);room.sync(user);
    if(!seen.length)live[0]({kind:'audio'});
    room.people.delete(user);room.sync(user);
 }
 assert.equal(live.length,1);assert.deepEqual(seen,[['a',true],['a',false],['b',true],['b',false],['a',true],['a',false]]);
 room.clearReceivers();assert.equal(live.length,0);
});

test('screen remains available when joining under pressure and adapts sender resolution',async()=>{
 const media=new ClassroomMedia(Object.assign(new EventTarget(),{readyState:1}));
 media.setConstrained(true);
 let starts=0,limits;
 media.open=async()=>{starts++;return {pc:{connectionState:'connected'},detach(){}}};
 media.maintain('screen',null,{User:'teacher',SID:'a'},()=>{});
 await settle();assert.equal(starts,1);
 const pc={getSenders:()=>[{track:{getSettings:()=>({width:1920})},getParameters:()=>({encodings:[{}]}),setParameters:p=>{limits=p.encodings[0]}}]};
 await media.limit(pc,'screen');assert.equal(limits.maxBitrate,420000);
 assert.equal(1920/limits.scaleResolutionDownBy,720);
 media.setConstrained(false);await settle();assert.equal(starts,1);
 await media.limit(pc,'screen');assert.equal(limits.maxBitrate,1500000);
 assert.equal(1920/limits.scaleResolutionDownBy,960);media.close();
});
