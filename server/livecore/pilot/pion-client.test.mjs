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

import {LinkPressure,thumbnail} from './pion-client.mjs';
test('receiver quality has separate pressure and recovery windows',()=>{
 const a=new LinkPressure(),b=new LinkPressure();
 assert.equal(a.sample(.03,.05,0),0);assert.equal(a.sample(.03,.05,0),1);
 assert.equal(a.sample(0,.1,.1),2);assert.equal(b.level,0);
 for(const level of [2,2,2,1,1,1,1,0])assert.equal(a.sample(0,.1,0),level);
 assert.equal(thumbnail(300,false,false),true);assert.equal(thumbnail(400,true,false),true);
 assert.equal(thumbnail(400,false,false),false);assert.equal(thumbnail(300,true,true),false);
});
test('third stable mic survives layer switches; downlink does not cap publisher',()=>{
 const room=new PionRoom('me',()=>{}),active=new Set(),media=new ClassroomMedia(new EventTarget());
 room.media=media;room.stableAudio=true;let mics=0;
 media.maintain=(name,t,member)=>{if(name==='mic'){assert.equal(member.Slot,3);mics++;}active.add(name);return ()=>active.delete(name)};
 room.people.set('a',{User:'a',SID:'b',MicSlot:3,Sources:55});media.onQuality=()=>room.sync('a');room.sync('a');
 for(let i=0;i<100;i++){
    media.receiveLevel(1);assert.ok(active.has('cameraLow')&&!active.has('camera'));
    media.receiveLevel(2);assert.ok(active.has('screen')&&active.has('screenAudio'));
    media.receiveLevel(0);assert.ok(active.has('camera')&&!active.has('cameraLow'));
 }
 assert.equal(mics,1);assert.ok(!media.sendLevel);
});

test('failed screen layer leaves the working high stream intact; cancellation releases both',()=>{
 const seen=[],links=new Map();const room=new PionRoom('me',(m,k,t)=>seen.push([k,t]));
 room.media={screenLayers:true,maintain(k,t,m,cb){links.set(k,cb);return ()=>links.delete(k)}};
 const member={User:'teacher',SID:'v',Sources:4|16|128};room.people.set('teacher',member);room.sync('teacher');
 links.get('screen')('high');room.media.weak=true;room.sync('teacher');
 assert.ok(links.has('screenLow')&&links.has('screenAudio')&&links.has('screen'));
 room.media.weak=false;room.sync('teacher');assert.ok(!links.has('screenLow'));
 links.get('screen')('restored');assert.deepEqual(seen,[['screen','high'],['screen','restored']]);
 room.clearReceivers();assert.equal(links.size,0);
});

test('congested publisher caps both low encoders without altering Opus or archive',async()=>{
 const media=new ClassroomMedia(new EventTarget());media.uplink(2);
 let rate;
 const pc={getSenders:()=>[{getParameters:()=>({encodings:[{}]}),setParameters:p=>{rate=p.encodings[0].maxBitrate}}]};
 for(const [name,expected] of Object.entries({cameraLow:32000,screenLow:140000,mic:32000,archive:900000})){
    await media.limit(pc,name);assert.equal(rate,expected);
 }
 media.close();
});

test('bundled Opus maps out-of-order receivers to slots and ignores stale callbacks',()=>{
 const calls=[],seen=[];let stops=0;
 const room=new PionRoom('me',(m,k,t)=>seen.push([m.User,t?.id]));
 room.stableAudio=room.voiceBundle=true;
 room.media={maintain(name,track,m,cb){assert.equal(m.voiceBundle,true);calls.push(cb);return ()=>stops++}};
 for(const slot of [3,1,2]){
    const User='u'+slot;room.people.set(User,{User,SID:User,Sources:1,MicSlot:slot});room.sync(User);
 }
 assert.equal(calls.length,1);
 for(const slot of [2,3,1])calls[0]({id:slot},slot);
 assert.deepEqual(seen,[['u2',2],['u3',3],['u1',1]]);
 room.clearReceivers();assert.equal(stops,1);
 const n=seen.length;calls[0]({id:9},2);assert.equal(seen.length,n);
});

test('unsupported bundled offer restores independent receivers',()=>{
 const calls=[];const room=new PionRoom('me',()=>{});
 room.stableAudio=room.voiceBundle=true;
 room.media={maintain(name,track,m){calls.push(m);return ()=>{}}};
 for(const slot of [3,2]){
    const User='u'+slot;room.people.set(User,{User,SID:User,Sources:1,MicSlot:slot});room.sync(User);
 }
 calls[0].fallback();calls[0].fallback();
 assert.equal(room.voiceBundle,false);assert.deepEqual(calls.map(m=>m.Slot),[1,2,3]);room.clearReceivers();
});

test('dual video handles reversed callbacks, fallback and stale tracks',()=>{
 const calls=[],seen=[];
 const room=new PionRoom('me',(_,source,t)=>seen.push([source,t?.id]));
 room.dualVideo=true;
 room.media={maintain(source,_,member,cb){calls.push({source,member,cb});return ()=>{}}};
 room.people.set('teacher',{User:'teacher',SID:'sid',Sources:6});room.sync('teacher');
 assert.deepEqual(calls.map(x=>x.source),['dual']);
 calls[0].cb({id:2},2);calls[0].cb({id:1},1);
 assert.deepEqual(seen,[['camera',2],['screen',1]]);
 calls[0].member.fallback();assert.deepEqual(calls.map(x=>x.source),['dual','screen','camera']);
 const n=seen.length;calls[0].cb({id:3},2);assert.equal(seen.length,n);
 room.clearReceivers();
});

test('quality report separates incoming 5.9 percent from measured zero outgoing loss',async t=>{
 let sample;const sent=[];
 t.mock.method(globalThis,'setInterval',fn=>{sample=fn;return undefined});
 const socket=Object.assign(new EventTarget(),{readyState:1,bufferedAmount:0,send:s=>sent.push(JSON.parse(s))});
 const media=new ClassroomMedia(socket);media.reportHealth=true;
 const pc=rows=>({connectionState:'connected',getStats:async()=>rows.map(r=>({...r}))});
 const rows=[{type:'candidate-pair',nominated:true,currentRoundTripTime:.074},{type:'inbound-rtp',ssrc:1,packetsReceived:0,packetsLost:0}];
 const audio={type:'media-source',kind:'audio',totalSamplesDuration:0,totalAudioEnergy:0};
 media.intents.add({source:'mic',track:{},live:{pc:pc([audio])}});
 media.intents.add({live:{pc:pc(rows)}});media.monitor();media.lastReport=-20000;await sample();
 assert.equal(sent[0].NoLossData,true);assert.equal(sent[0].Speaking,null);
 audio.totalSamplesDuration=3;audio.totalAudioEnergy=.02;
 rows[1]={...rows[1],packetsReceived:941,packetsLost:59};
 media.intents.add({track:{},live:{pc:pc([{type:'remote-inbound-rtp',fractionLost:0}])}});
 media.lastReport=-20000;await sample();
 assert.equal(sent[1].Speaking,true);assert.equal(sent[1].ReceiveLoss,59);assert.equal(sent[1].SendLoss,0);assert.equal(sent[1].RTT,74);
});

test('bounded video recovery and measured stream rates never restart bundled audio',async t=>{
 let sample;const sent=[];
 t.mock.method(globalThis,'setInterval',fn=>{sample=fn;return undefined});
 const socket=Object.assign(new EventTarget(),{readyState:1,bufferedAmount:0,send:s=>sent.push(JSON.parse(s))});
 const media=new ClassroomMedia(socket);media.reportHealth=true;
 let n=0;const repairs=[];
 for(const source of ['camera','av']){
  const pc={connectionState:'connected',getStats:async()=>[{type:'candidate-pair',nominated:true,currentRoundTripTime:.04},{ssrc:1,type:'inbound-rtp',kind:'video',timestamp:n*3000,packetsLost:0,packetsReceived:n*60,bytesReceived:n*30000,framesDecoded:4}]};
  media.intents.add({source,member:{},live:{pc},repair:()=>repairs.push(source)});
 }
 media.monitor();for(;n<8;n++){media.lastReport=-20000;await sample()}
 assert.deepEqual(repairs,['camera']);assert.equal(sent[3].Media.Flows,2);assert.equal(sent[3].Media.Video,40);assert.equal(sent[3].Media.ReceiveKbps,160);
});

test('three lanes with camera keep audio across pause, withdrawal and new SID',()=>{
 const calls=[],seen=[],paused=[];const room=new PionRoom('me',(m,k,t)=>seen.push([m.SID,k,t?.id]));
 room.laneVideo=room.stableAudio=room.voiceBundle=true;
 room.media={maintain(source,track,m,cb){calls.push({source,m,cb});return Object.assign(()=>{}, {video:on=>paused.push(on)});}};
 const m={User:'teacher',SID:'one',Sources:3,MicSlot:1};room.people.set('teacher',m);room.sync('teacher');
 assert.equal(calls.length,1);assert.equal(calls[0].m.laneVideo,true);
 calls[0].cb({id:'v'},4);calls[0].cb({id:'a'},1);
 room.setAudioOnly(true);room.setAudioOnly(false);assert.deepEqual(paused,[false,true]);
 m.Sources=1;room.sync('teacher');assert.equal(paused.at(-1),false);
 assert.equal(seen.filter(e=>e[1]==='mic').length,1);
 room.people.set('teacher',{...m,SID:'two',Sources:3});room.sync('teacher');
 assert.equal(calls[1].source,'camera');const n=seen.length;calls[0].cb({id:'old'},4);assert.equal(seen.length,n);
});
