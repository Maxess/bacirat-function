import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import vm from 'node:vm';

test('rapid source toggles and transient video failure do not stop capture',()=>{
    const code=readFileSync(new URL('./portal-room.js',import.meta.url),'utf8');
    const buttons={},timers=new Set(),tiles=new Map();
    let fail=false, frames=0, board=false,track;
    const canvas={};
    const context=new Proxy({drawImage(v){
        if(fail){fail=false;throw Error('source ended');}
        if(v===canvas)board=true;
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
    for(const kind of ['camera','screen'])tiles.set(JSON.stringify(['teacher',kind]),{querySelector:()=>({readyState:3,videoWidth:640,videoHeight:480,srcObject:{active:true,getVideoTracks:()=>[{}]}})});
    for(let i=0;i<100;i++) for(const key of ['board','camera','screen'])buttons[key].onclick({stopPropagation(){}});
    assert.equal(timers.size,1);
    const n=frames;fail=true;[...timers][0]();assert.equal(frames,n);
    [...timers][0]();assert.equal(frames,n+1);
    tiles.clear();board=false;[...timers][0]();assert.ok(board);
    const old=track;track.onended();assert.notEqual(old,track);assert.equal(timers.size,1);
});
