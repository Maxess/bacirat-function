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
