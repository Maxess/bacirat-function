import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import vm from 'node:vm';

test('rapid source toggles and transient video failure do not stop capture',()=>{
    const code=readFileSync(new URL('./portal-room.js',import.meta.url),'utf8');
    const buttons={},timers=new Set(),tiles=new Map();
    let fail=false, frames=0, board=false,track;
    const canvas={};let broken=false,drawn=[];
    const context=new Proxy({drawImage(v){
        if(fail){fail=false;throw Error('source ended');}
        if(v===canvas){board=true;drawn.push('board');}
        if(v.kind){if(broken&&v.kind==='camera')throw Error('stale camera');drawn.push(v.kind);}
        if(v.getContext)frames++;
    }},{get:(o,k)=>o[k]||(()=>{})});
    const host={append:b=>buttons[b.dataset.movieView]=b};
    const document={createElement:()=>({dataset:{},style:{},setAttribute(){},getContext:()=>context,
        captureStream:()=>({getVideoTracks:()=>[track={stop(){}}]})}),
        querySelector:()=>host,querySelectorAll:()=>Object.values(buttons),addEventListener(){},removeEventListener(){}};
    const env={document,tiles,canvas,staff:true,identity:'teacher',root:{dataset:{movies:'yes'}},bar:host,
        el:()=>null,info(){},view:{Zoom:100,X:500,Y:500},deck:null,rendered:false,
        setTimeout(fn){timers.add(fn);return fn},clearTimeout(fn){timers.delete(fn)},room:{media:{maintain:()=>()=>{}}}};
    vm.runInNewContext(code.slice(code.indexOf('let archiveStop,'),code.indexOf('const menu=el'))+
        `viewButton('camera',bar);recordSession=true;archiveBoard();`,env);
    for(const kind of ['camera','screen'])tiles.set(JSON.stringify(['teacher',kind]),{querySelector:()=>({kind,readyState:3,videoWidth:640,videoHeight:480,srcObject:{active:true,getVideoTracks:()=>[{}]}})});
    function toggle(key,expected){
        drawn=[];buttons[key].onclick({stopPropagation(){}});assert.deepEqual(drawn,expected);
    }
    for(let i=0;i<20;i++){
        toggle('screen',['board','camera']);toggle('board',['camera']);
        broken=true;toggle('board',['board']);toggle('screen',['board','screen']);broken=false;
    }
    for(let i=0;i<100;i++) for(const key of ['board','camera','screen'])buttons[key].onclick({stopPropagation(){}});
    assert.equal(timers.size,1);
    const n=frames;fail=true;[...timers][0]();assert.equal(frames,n);
    [...timers][0]();assert.equal(frames,n+1);
    tiles.clear();board=false;[...timers][0]();assert.ok(board);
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
