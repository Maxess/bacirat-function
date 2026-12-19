import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import vm from 'node:vm';

const source=readFileSync(new URL('portal-room.js',import.meta.url),'utf8');
test('one erase removes one entire split pen gesture, not the line underneath',()=>{
    const ctx={save(){},restore(){},beginPath(){},lineTo(){},isPointInStroke(){return true;}};
    const visible=vm.runInNewContext(source.slice(source.indexOf('function pathWidth'),source.indexOf('const boardFrames='))+'\nvisibleLines',{ctx});
    const p={X:50,Y:50},q={X:70,Y:80};
    const first={User:'a',Ink:1,Points:Array(96).fill(p)};
    const other={User:'b',Ink:1,Points:[q,p]};
    const last={Member:{User:'a'},Ink:1,Points:[p,p,q]};
    const erase={Ink:5,Points:[q]};
    const page=[first,other,last];
    assert.deepEqual([...visible([...page,erase])],[other]);
    assert.deepEqual([...visible(page)],page);
    assert.equal(visible([...page,erase,{...erase}]).size,0);
});

test('sweep from blank space snaps to the first nearby stroke and ignores misses',()=>{
    const snap=vm.runInNewContext(source.slice(source.indexOf('function snapErase'),source.indexOf('function strokePacket'))+'\nsnapErase',{visibleLines:lines=>lines});
    const lines=[10000,30000].map(Y=>({Ink:1,Points:[{X:5000,Y},{X:25000,Y}]}));
    const samples=[0,10800,30000].map(Y=>({X:13000,Y}));
    assert.equal(snap(lines,samples,16).Y,10000);
    assert.equal(snap(lines,samples.slice(0,1),24),null);
    assert.equal(snap(lines,samples,10).Y,30000);
});

test('laser release clears the label at 500ms without deleting the trail',()=>{
    const timers=[],tag={point:{X:10,Y:20},classList:{contains:()=>true}};
    let visible=true,trace=false;
    const run=vm.runInNewContext(source.slice(source.indexOf('let laserPulse'),source.indexOf('function pointLaser'))+'\nfinishLaser',{
        clearInterval(){},clearTimeout(){},setTimeout(fn,ms){timers.push({fn,ms});},writers:new Map([['a',tag]]),identity:'a',
        traceLaser(){trace=true;},hideWriter(){visible=false;},currentPage(){},thickness:{value:4},lastHover:0,performance:{now:()=>100}
    });
    run();assert.ok(visible&&trace);timers.find(t=>t.ms===500).fn();assert.ok(!visible&&trace);
});

test('laser batches preserve curves, width and phase without matching ordinary pen previews',()=>{
    const code=source.slice(source.indexOf('function laserPacket'),source.indexOf('let laserPulse'))+
        source.slice(source.indexOf('function sizedPath'),source.indexOf('function stroke('));
    const {laserPacket,laserBatch,pathWidth}=vm.runInNewContext(code+'\n({laserPacket,laserBatch,pathWidth})',{previewPoints:p=>p});
    const path=[{X:0,Y:65535},{X:250,Y:400},{X:1000,Y:30}];
    for(const width of [1,4,16])for(const phase of [0,1,2]){
        const packet=laserPacket(path,phase,width);
        assert.equal(pathWidth(packet,2),width);
        const batch=laserBatch(packet.slice(width===4?0:2));
        assert.equal(batch.phase,phase);assert.deepEqual([...batch.points],path);
    }
    assert.equal(laserBatch([...path,...path]),undefined);
});

test('a steady 120-point laser stroke is batched and sleeps until fade',()=>{
    let now=120,strokes=0,wait;
    const g={clearRect(){},beginPath(){},moveTo(){},lineTo(){},stroke(){strokes++;}};
    const trails=new Map([['teacher',Array.from({length:120},(_,t)=>({x:t,y:t,t,width:4}))]]);
    const render=vm.runInNewContext(source.slice(source.indexOf('function renderTrail'),source.indexOf('function resetTrail'))+'\nrenderTrail',{
        trails,trailLayer:{getContext:()=>g},performance:{now:()=>now},setTimeout(fn,delay){wait=delay;}
    });
    render();assert.equal(strokes,1);assert.equal(wait,1180);
    now=1500;render();assert.equal(wait,40);assert.ok(strokes<=6);
    now=2120;render();assert.equal(trails.size,0);
});
