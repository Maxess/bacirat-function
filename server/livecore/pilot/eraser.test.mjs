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
