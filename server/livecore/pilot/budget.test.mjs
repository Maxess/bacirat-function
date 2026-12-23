import test from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {readFileSync} from 'node:fs';
const src=readFileSync(new URL('portal-room.js',import.meta.url),'utf8');
const room={media:{},ws:{bufferedAmount:0}};
function run(from,to,expr){return vm.runInNewContext(src.slice(src.indexOf(from),src.indexOf(to))+'\n'+expr,{room,navigator:{},document:{}});}
test('preview compaction preserves endpoints, never edits original',()=>{
 const [points,delay]=run('function previewDelay','let overlay,previewFrame','[previewPoints,previewDelay]');
 const line=Array.from({length:96},(_,i)=>({X:i*480,Y:i**2}));
 for(const [amount,n] of [[0,32],[3000,12]]){
    room.ws.bufferedAmount=amount;const result=points(line);assert.equal(result.length,n);
    assert.equal(result.at(-1),line.at(-1));assert.equal(result[0],line[0]);assert.equal(line.length,96);
    console.log('preview JSON bytes',JSON.stringify(line).length,JSON.stringify(result).length);
 }
 room.ws.bufferedAmount=8192;assert.equal(delay(),Infinity);
});
test('authenticated edition cache merges concurrent reads and limits concurrency',async()=>{
 const reader=run('function bookReader','async function loadPDF','bookReader');
 for(const economy of [false,true]){
    room.media.economy=economy;let busy=0,peak=0,calls=0;
    const read=reader(async(o,n,edition)=>{calls++;peak=Math.max(peak,++busy);await new Promise(setImmediate);busy--;return {edition,bytes:new Uint8Array(n)}});
    await Promise.all(Array.from({length:100},(_,i)=>read(i%4,100,'a')));
    assert.equal(peak,economy?1:2);await read(0,100,'a');assert.equal(calls,4);
    await read(0,100,'b');assert.equal(calls,5);
 }
});

test('board frame reuse invalidates a replacement of equal length',()=>{
 const lines=Array.from({length:40},()=>({Points:[{}]}));
 const api={pageKey:()=>1,pages:new Map([[1,lines]]),book:'',page:1,previews:new Map(),writers:new Map(),label:{},isText:()=>false,isDeck:()=>false,
    ctx:{clearRect(){},drawImage(){}},canvas:{width:1280,height:800},document:{createElement:()=>({getContext:()=>({drawImage(){}})})},
    visibleLines:v=>v,stroke:()=>calls++};let calls=0;
 const paint=vm.runInNewContext(src.slice(src.indexOf('const boardFrames='),src.indexOf('function draw(e,'))+'\npaint',api);
 for(let i=0;i<10;i++)paint();assert.equal(calls,40);
 lines.pop();lines.push({Points:[{}]});paint();assert.equal(calls,80);
});

test('admin monitor uses counter deltas and does not interpret room names as markup',async()=>{
 const php=readFileSync(new URL('monitor.php',import.meta.url),'utf8');
 const script=php.slice(php.indexOf('(()=>{'),php.indexOf('<?php exit; }'));
 const status={style:{}},box={replaceChildren(n){this.tree=n;}};
 const node=()=>({children:[],append(n){this.children.push(n)}});
 let poll,at=0;
 const document={getElementById:k=>k==='pulse'?status:k==='health'?box:null,createDocumentFragment:node,createElement:node};
 vm.runInNewContext(script,{document,setTimeout:f=>poll=f,AbortSignal,fetch:async()=>({ok:true,json:async()=>({
    at:++at,cpu:at*500000,rx:at*125000,tx:at*250000,udp:at,connected:true,
    rooms:[{name:'<test>',Online:33,Samples:3,Poor:1}]
 })})});
 await new Promise(setImmediate);await poll();
 const cards=box.tree.children;
 assert.ok(status.textContent.includes('UDP'));assert.equal(cards[6].children[0].textContent,'<test>');
 assert.match(cards[3].children[1].textContent,/۵۰/);assert.match(cards[4].children[1].textContent,/۱ Mbps.*۲ Mbps/);
});

test('capacity waits for samples, applies 20% reserve, ignores seats, network, UDP and stale guard',async()=>{
 const php=readFileSync(new URL('monitor.php',import.meta.url),'utf8');
 const script=php.slice(php.indexOf('(()=>{'),php.indexOf('<?php exit; }'));
 const node=()=>({style:{},append(){},replaceChildren(){}});
 const ids=Object.fromEntries(['health','pulse','port-speed','extra','estimate-note','limits'].map(k=>[k,node()]));
 const document={getElementById:id=>ids[id],createDocumentFragment:node,createElement:node};
 let recording=false,poll,i=0,udp=0,connected=true,memFree=1024**3,idle=0,idleStep=300;
 vm.runInNewContext(script,{document,setTimeout:f=>poll=f,AbortSignal,fetch:async()=>({ok:true,json:async()=>({
    at:++i*5,cpu:i*500000,total:i*500,idle:idle+=idleStep,cpuLimit:1,cores:1,memory:100*2**20,
    memFree,rx:0,tx:i*6250000,udp,connected,seatLimit:40,rooms:[{Online:20,recording,Connections:7+i%2}]
 })})});
 await new Promise(setImmediate);await poll();await poll();
 const result=()=>ids.extra.textContent.trim();assert.equal(result(),'—');
 await poll();assert.equal(result(),'۴۰');assert.match(ids['estimate-note'].textContent,/محاسبه نشده/);
 for(let n=0;n<24;n++){await poll();assert.equal(result(),"۴۰","transport churn must not reset capacity");}
 const speed=ids['port-speed'];speed.value='15';speed.oninput();assert.equal(result(),'۲۴');
 speed.value='100';memFree=10*2**20;await poll();assert.equal(result(),'۲۲');
 idleStep=50;await poll();assert.equal(result(),'۲۰');
 udp++;await poll();assert.match(ids['estimate-note'].textContent,/UDP/);
 recording=true;await poll();assert.equal(result(),'—');
 connected=false;await poll();assert.equal(result(),'—');
});

test('server window: matched marginal costs, idle baseline, stale rejection and whole-VPS CPU',()=>{
 const php=readFileSync(new URL('monitor.php',import.meta.url),'utf8');
 const profile=vm.runInNewContext('('+php.slice(php.indexOf('function profile(d)'),php.indexOf('function scenarios('))+')');
 const series=[];let at=0,cpu=0;
 function period(X,n){for(let j=0;j<8;j++)series.push({At:at+=5,X,CPU:cpu+=n*50000,Memory:n*2**20,Total:at*400,Idle:at*350,TX:at*1000,UDP:0});}
 period([0,0,0,0,0,0],1);period([1,2,0,0,0,0],4);period([1,2,1,0,0,0],6);period([1,2,1,1,0,0],9);
 const d={at,series,cores:4,cpuLimit:1,rooms:[{Online:2,Mics:1,Cameras:1}]};
 const p=profile(d);assert.equal(p.base[1],1);assert.equal(p.costs[2][1],2);assert.equal(p.costs[3][1],3);assert.equal(p.costs[1],null);
 assert.equal(p.recent.length,7);assert.ok(Math.abs(p.recent[0].cpuFree-2.7)<1e-6);
 assert.equal(profile({...d,at:at+20}).recent.length,0);
});

test('weak transport cannot raise planned capacity; history restores first poll rates',async()=>{
 const php=readFileSync(new URL('monitor.php',import.meta.url),'utf8');
 const script=php.slice(php.indexOf('(()=>{'),php.indexOf('<?php exit; }'));
 const node=()=>({children:[],style:{},append(n){this.children.push(n)},replaceChildren(n){this.children=n?[n]:[]}});
 const ids=Object.fromEntries(['health','pulse','port-speed','extra','estimate-note','limits','forecast'].map(k=>[k,node()]));
 const document={getElementById:id=>ids[id],createDocumentFragment:node,createElement:node};
 const X=[1,4,4,4,0,0];
 const series=Array.from({length:9},(_,i)=>({At:i*5,X,Degraded:true,Total:i*500,Idle:i*400,CPU:i*250000,Memory:12*2**20,TX:i*50000,RX:i*50000,UDP:0,Steal:0}));
 let poll;const d={at:40,total:4000,idle:3200,cpu:2000000,tx:400000,rx:400000,udp:0,steal:0,cpuLimit:1,cores:1,memory:12*2**20,memFree:2**30,connected:true,rooms:[{Online:4,Mics:4,Cameras:4,Poor:2}],series,models:[{At:5,N:10,X,Mean:[.1,12,.3]}]};
 vm.runInNewContext(script,{document,setTimeout:f=>poll=f,AbortSignal,fetch:async()=>({ok:true,json:async()=>d})});
 await new Promise(setImmediate);
 assert.match(ids.pulse.textContent,/تاریخچه/);assert.equal(ids.extra.textContent.trim(),'۱۲');
 assert.match(ids['estimate-note'].textContent,/مرجع سالم/);
 d.models=[];await poll();assert.match(ids['estimate-note'].textContent,/برای پذیرش معتبر نیست/);
 assert.equal(ids.forecast.children.length,1);assert.equal(ids.extra.textContent,'نامعتبر');
 Object.assign(d.rooms[0],{Poor:0,Warning:1,Samples:4,LossSamples:4,MediaReports:4,Audio:200,Video:100,Frames:60,Subscriptions:8});await poll();
 assert.match(ids['estimate-note'].textContent,/هشدار منفرد/);assert.notEqual(ids.extra.textContent,'نامعتبر');
 assert.ok(ids.forecast.children.some(c=>/سقف هر کلاس/.test(c.textContent)));
 d.models=[{At:5,N:10,X,Mean:[.1,12,.3],TrafficN:10,Traffic:[150,30,4]}];await poll();
 assert.match(ids['estimate-note'].textContent,/ذخیرهٔ اضافه/);
});

test('independent variation supports multiple regression but not collinear activities',()=>{
 const php=readFileSync(new URL('monitor.php',import.meta.url),'utf8');
 const profile=vm.runInNewContext('('+php.slice(php.indexOf('function profile(d)'),php.indexOf('function scenarios('))+')');
 const models=Array.from({length:12},(_,i)=>({At:1,N:10,X:[1,i+5,i%3,i%3,0,0],Mean:[.1+i*.01+(i%3)*.02,10+i*3,1]}));
 const p=profile({at:2,rooms:[],models});assert.ok(Math.abs(p.costs[1][1]-3)<1e-6);assert.equal(p.costs[2],null);assert.equal(p.costs[3],null);
});

test('pen width survives page replay without exceeding 96 points',()=>{
 const [pack,width]=run('function sizedPath','function stroke(line','[sizedPath,pathWidth]');
 const points=Array.from({length:94},(_,i)=>({X:65535-i,Y:i}));
 for(let w=1;w<=16;w++){
    const wire=JSON.parse(JSON.stringify(pack(points,0,w)));
    assert.ok(wire.length<=96);assert.equal(width(wire,0),w);
    assert.deepEqual(wire.slice(-94),points);
 }
 assert.equal(pack(points,5,9),points);assert.equal(pack(points,4,9),points);
});
