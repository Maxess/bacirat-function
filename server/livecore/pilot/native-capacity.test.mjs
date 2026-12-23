import test from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {readFileSync} from 'node:fs';

const source=readFileSync(new URL('../cmd/native/web/pulse.js',import.meta.url),'utf8');
const profileSource=source.slice(source.indexOf('function profile(d)'),source.indexOf('function scenarios('));
const estimateSource=source.slice(source.indexOf('function estimate(d)'),source.indexOf('async function poll(){'));

function profile(d){
    return vm.runInNewContext('('+profileSource+')',{})(d);
}

test('capacity uses whole-VPS CPU load, not only the class engine',()=>{
    const X=[1,10,1,1,0,0];
    const d={
        at:5,cores:4,cpuLimit:1,
        rooms:[{Online:10,Mics:1,Cameras:1,Screens:0,recording:false}],
        series:[
            {At:0,X,CPU:0,Memory:10*2**20,Total:1000,Idle:800,TX:0,UDP:0},
            {At:5,X,CPU:500000,Memory:20*2**20,Total:2000,Idle:1200,TX:1000,UDP:0},
        ],
    };
    const result=profile(d).recent;
    assert.equal(result.length,1);
    // The engine used only 0.1 core, while the whole host used 2.4 cores.
    assert.equal(result[0].core,.01);
    assert.equal(result[0].hostUsed,2.4);
    assert.equal(result[0].hostCore,.24);
    assert.ok(Math.abs(result[0].cpuFree-.8)<1e-9);
});

function node(){
    return {children:[],style:{},textContent:'',append(n){this.children.push(n);},replaceChildren(n){this.children=n?[n]:[];}};
}
function room(online){
    return {Online:online,Mics:1,Cameras:1,Screens:0,recording:false,Warning:0,Poor:0,Stalls:0,
        Samples:online,LossSamples:online,MediaReports:online,Audio:0,Video:0,Frames:0,Subscriptions:0};
}
function samples(users,hostUsed,engineUsed,cpuFree){
    return Array.from({length:3},()=>({
        core:engineUsed/users,hostCore:hostUsed/users,hostUsed,
        ram:10*2**20,traffic:1,tx:0,udp:0,cpuFree,memFree:1024**3,
    }));
}
function estimate(rooms,history,seatLimit=220){
    const ids=Object.fromEntries(['forecast','extra','estimate-note','limits'].map(k=>[k,node()]));
    const document={getElementById:k=>ids[k]||null,createElement:()=>node()};
    const context={
        history,document,speed:{value:''},
        fmt:(n,u='')=>Number.isFinite(n)?String(Math.floor(n+1e-9))+(u?' '+u:''):'—',
        profile:()=>({reference:null,costs:Array(6).fill(null),x:[rooms.length,rooms.reduce((n,r)=>n+r.Online,0),rooms.reduce((n,r)=>n+r.Mics,0),rooms.reduce((n,r)=>n+r.Cameras,0),rooms.reduce((n,r)=>n+r.Screens,0),rooms.filter(r=>r.recording).length]}),
        scenarios:()=>{},
    };
    vm.createContext(context);
    const run=vm.runInNewContext('('+estimateSource+')',context);
    run({connected:true,at:100,seatLimit,rooms});
    return ids.extra.textContent;
}

test('total capacity increases when fixed class overhead is shared by another class',()=>{
    // One and two identical classes have the same engine cost per user. The
    // old engine-only estimate is therefore flat (36 in both cases). Whole-
    // host accounting includes the fixed non-class load and yields 12 then 20.
    const one=estimate([room(5)],samples(5,1.3,.3,1.9));
    const two=estimate([room(5),room(5)],samples(10,1.6,.6,1.6));
    assert.equal(one,'12');
    assert.equal(two,'20');
    assert.ok(Number(two)>Number(one));
    assert.equal(5+Math.floor(1.9/(.3/5)),36);
    assert.equal(10+Math.floor(1.6/(.6/10)),36);
    // A class seat ceiling is not a server-capacity constraint.
    assert.equal(estimate([room(5)],samples(5,1.3,.3,1.9),1),'12');
});
