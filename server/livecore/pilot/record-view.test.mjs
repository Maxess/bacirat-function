import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import vm from 'node:vm';

test('staff choices target individual publishers; only board pixels go to the archive camera',()=>{
    const code=readFileSync(new URL('./portal-room.js',import.meta.url),'utf8');
    const buttons={},timers=new Set(),tiles=new Map();
    let fail=false, frames=0, board=false,track;
    const canvas={},paper={};let drawn=[];
    const context=new Proxy({drawImage(v){
        if(fail){fail=false;throw Error('source ended');}
        if(v===paper)drawn.push('paper');
        if(v===canvas){board=true;drawn.push('board');}
        if(v.kind)throw Error('live media must not be composited');
        if(v.getContext)frames++;
    }},{get:(o,k)=>o[k]||(()=>{})});
    const host={append:b=>buttons[b.dataset.movieView]=b};
    const document={createElement:()=>({dataset:{},style:{},setAttribute(){},getContext:()=>context,
        captureStream:()=>({getVideoTracks:()=>[track={stop(){}}]})}),
        querySelector:()=>host,querySelectorAll:()=>Object.values(buttons),addEventListener(){},removeEventListener(){}};
    const choices=[],people=new Map([['teacher',{SID:'T',Sources:64}],['student-1',{SID:'A',Sources:6}],['student-2',{SID:'B',Sources:6}]]);
    const env={send:c=>choices.push(c),displayName:u=>u,document,tiles,canvas,staff:true,identity:'teacher',root:{dataset:{movies:'yes'}},bar:host,dock:host,trailLayer:null,
        el:()=>null,info(){},view:{Zoom:100,X:500,Y:500},deck:null,paper,book:'file-test',isDeck:()=>true,isText:()=>false,ready:true,writers:new Map(),rendered:false,
        setTimeout(fn){timers.add(fn);return fn},clearTimeout(fn){timers.delete(fn)},room:{people,media:{maintain:()=>()=>{}}}};
    vm.runInNewContext(code.slice(code.indexOf('let archiveStop,'),code.indexOf('const menu=el'))+
        `viewButton('camera',bar,'student-1');viewButton('screen',bar,'student-2');recordSession=true;archiveBoard();`,env);
    for(const kind of ['camera','screen'])tiles.set(JSON.stringify(['teacher',kind]),{querySelector:()=>({kind,readyState:3,videoWidth:640,videoHeight:480,srcObject:{active:true,getVideoTracks:()=>[{}]}})});
    buttons.camera.onclick({stopPropagation(){}});buttons.screen.onclick({stopPropagation(){}});
    assert.deepEqual(choices.map(c=>[c.User,c.SID,c.Rights,c.Enabled]),[['student-1','A',2,false],['student-2','B',4,false]]);
    people.get('student-1').Excluded=2;buttons.camera.updateView();buttons.camera.onclick({stopPropagation(){}});
    assert.equal(choices.at(-1).Enabled,true);
    for(let i=0;i<100;i++) for(const key of ['board','camera','screen'])buttons[key].onclick({stopPropagation(){}});
    assert.equal(timers.size,1);
    const n=frames;fail=true;[...timers][0]();assert.equal(frames,n);
    [...timers][0]();assert.equal(frames,n+1);
    tiles.clear();board=false;[...timers][0]();assert.ok(board);
    env.deck={};env.rendered=true;drawn=[];[...timers][0]();
    assert.deepEqual(drawn,['paper','board']);
    env.syncFileRecording();assert.equal(choices.at(-1).Rights,4);assert.equal(choices.at(-1).Enabled,false);
    env.deck=null;env.syncFileRecording();assert.equal(choices.at(-1).Enabled,true);
    const old=track;track.onended();assert.notEqual(old,track);assert.equal(timers.size,1);
});

import {ClassroomMedia} from './pion-client.mjs';
test('connected but frozen archive recovers after switch, not on idle',async()=>{
    const media=new ClassroomMedia({addEventListener(){},readyState:1});
    let sample,restarts=0;
    const original=global.setInterval;
    try{global.setInterval=fn=>{sample=fn};media.monitor();}finally{global.setInterval=original;}
    const w={source:'archive',live:{pc:{connectionState:'connected',getStats:async()=>[{type:'outbound-rtp',framesSent:50}]}},stop:{onStall(){restarts++}}};
    media.intents.add(w);
    await sample();await sample();await sample();assert.equal(restarts,0);
    w.changed=true;await sample();await sample();await sample();assert.equal(restarts,1);
});
