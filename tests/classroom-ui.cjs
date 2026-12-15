const assert = require('node:assert/strict');
const test = require('node:test');
const {execFileSync} = require('node:child_process');
const {join} = require('node:path');
const {fixture,listener,Element} = require('./fixtures/classroom-ui.cjs');
const mic = {canPublish:true,canPublishSources:[2]};
const camera = {canPublish:true,canPublishSources:[1]};

test('the shared UI fixture can render both roles from the archived board-load packages',async()=>{
    for (const version of ['0.4.27','0.4.28']) {
        const archive=join(__dirname,`../artifacts/school-classroom-plugin-v${version}.zip`);
        const classroomScript=execFileSync('unzip',['-p',archive,'assets/classroom.js'],{encoding:'utf8'});
        for (const staff of [false,true]) {
            const page=fixture(staff,0,{classroomScript});
            await page.time();
            assert.ok(page.elements['wait-message'].textContent,`${version} staff=${staff} should render a waiting message`);
            assert.ok(page.elements.status.textContent,`${version} staff=${staff} should render the room status`);
        }
    }
});

test('waiting room keeps its three short status lines and notices a new class promptly',async()=>{
    const f=fixture(false), messages=[]; await f.time();
    messages.push(f.elements['wait-message'].textContent);
    assert.equal(messages.at(-1),'کلاسی در حال برگزاری نیست');
    f.srv.phase='paused'; await f.status();
    messages.push(f.elements['wait-message'].textContent);
    assert.equal(messages.at(-1),'دبیر کلاس را در حالت انتظار قرار داده است');
    f.srv.phase='live'; await f.status();
    messages.push(f.elements['wait-message'].textContent);
    assert.equal(messages.at(-1),'در حال اتصال به کلاس');
    for (const message of messages) assert.doesNotMatch(message,/برگزاری مجدد|نمای سبک|حضور|RTC-|WebRTC|http/i);

    const fast=fixture(false); await fast.time(); fast.srv.phase='live';
    await fast.advance(2700);
    assert.ok(fast.requests.some(r=>r.action==='ticket'), 'the shorter lobby poll finds a started class without waiting a full old interval');
});

test('student auto-enters; pupil durations remain only in the optional roster, not the room or lobby',async()=>{
    const f=fixture(false); await f.time();
    assert.equal(f.room,undefined); assert.equal(f.elements['live-panel'].hidden,true);
    assert.equal(f.requests.some(r=>r.action==='ticket'),false);
    f.srv.phase='live'; await f.time(); await f.time();
    assert.equal(f.room.options.singlePeerConnection,false); assert.equal(f.room.connectOptions.autoSubscribe,false);
    assert.equal(f.elements['live-panel'].hidden,false);
    assert.equal(f.elements['people-panel'].hidden,true);
    assert.deepEqual(f.elements.people.children,[]);
    await f.elements['toggle-people'].click(); await f.status();
    assert.deepEqual(f.elements.people.querySelectorAll('bdi').map(n=>n.textContent),['۰۰:۰۰','۰۰:۰۰']);
    assert.equal(f.elements.people.children[0].className,'person-self');
    const [,detail,self] = f.elements.people.children[0].children[0].children;
    assert.deepEqual(detail.children.map(n=>n.textContent), ['آزمایشی','۰۰:۰۰']);
    assert.equal(self.textContent,'شما');
    assert.ok(f.elements.people.children.slice(1).every(n=>n.className!=='person-self'));
    assert.deepEqual(f.room.localParticipant.micCalls,[]); assert.equal(f.elements.microphone.disabled,true);
    f.change('student-1',mic); assert.deepEqual(f.room.localParticipant.micCalls,[]);
    await f.elements.microphone.click(); assert.equal(f.room.localParticipant.isMicrophoneEnabled,true);
    const first=f.room; f.srv.phase='paused'; await f.status();
    assert.equal(f.elements['live-panel'].hidden,true); assert.equal(first.state,'disconnected'); assert.equal(f.elements.microphone.disabled,true);
    assert.ok(f.boards.includes('reset'));
    assert.deepEqual(f.elements.people.children,[]);
    f.srv.epoch='epoch-B'; f.srv.phase='live'; await f.time(); await f.time();
    assert.notEqual(first,f.room); assert.equal(f.elements['live-panel'].hidden,false);
    assert.equal(f.elements.microphone.disabled,true); assert.deepEqual(f.room.localParticipant.micCalls,[]);
});

test('a moderator uses icon-only individual toggles and one menu for class permissions',async()=>{
    const f=fixture(true); await f.time(); assert.equal(f.elements.open.disabled,true);
    await f.elements['toggle-access'].click();
    assert.equal(f.elements['access-menu'].hidden,false);
    assert.equal(f.elements['access-features'].hidden,true);
    assert.equal(f.elements.close.hidden,true);
    await f.elements['toggle-access'].click();
    f.elements.slot.value='11'; f.elements.slot.handlers.change(); await f.elements.open.click();
    assert.equal(f.requests.find(r=>r.action==='open').slot,11);
    await f.time();
    assert.equal(f.requests.some(r=>r.action==='ticket'),false);
    f.srv.staffCanJoin=true; await f.time();
    assert.deepEqual(f.room.localParticipant.micCalls,[]);
    f.srv.phase='live'; await f.time();
    await f.elements['toggle-access'].click();
    assert.equal(f.elements['access-menu'].hidden,false);
    assert.equal(f.elements['access-features'].hidden,false);
    const toggles = f.controls('student-1').filter(button => !button.hidden);
    const [micIcon,camIcon,penIcon] = toggles;
    assert.deepEqual(toggles.map(b=>[b.dataset.feature,b.textContent,b['aria-pressed']]),[['mic','','false'],['camera','','false'],['board','','false']]);
    await micIcon.click(); assert.equal(micIcon.dataset.granted,'true');
    assert.equal(micIcon.dataset.on,'false');
    const pupil=f.room.remoteParticipants.get('student-1');
    pupil.isMicrophoneEnabled=true; f.room.emit('TrackUnmuted',{},pupil);
    assert.equal(micIcon.dataset.on,'true');
    await camIcon.click(); await penIcon.click();
    assert.deepEqual(pupil.permissions.canPublishSources,[1,2]);
    assert.equal(penIcon['aria-pressed'],'true');
    await f.elements['all-camera-give'].click();
    assert.deepEqual(f.room.localParticipant.permissions.canPublishSources,[1]);
    assert.equal(f.room.localParticipant.isCameraEnabled,false);
    assert.equal(f.cameraAttempts,0);
    await f.elements['all-camera-cut'].click();
    assert.deepEqual(pupil.permissions.canPublishSources,[2]);
    await f.elements['all-mic-cut'].click();
    assert.deepEqual(pupil.permissions.canPublishSources,[]);
    assert.equal(f.elements.notice.hidden,true,'all permission changes are quiet');
    assert.ok(f.requests.filter(r=>r.action==='set-access').every(r=>r.sid==='PA_teacher-1' && r.lesson===f.srv.lesson));
    await f.elements.close.click(); await f.time();
    assert.equal(f.requests.filter(r=>r.action==='open').length,1); assert.equal(f.elements['live-panel'].hidden,true);
    assert.equal(f.elements['access-menu'].hidden,true);
});

test('compact reads update the roster, class grants and page commands on a presenter handoff', async()=>{
    const f=fixture(true);
    f.srv.phase='live';
    f.srv.navigate=false;
    f.srv.access={board:{all:false,members:{'student-1':true}}};
    await f.time(); await f.time();
    const grant=f.elements['all-board-give'], cut=f.elements['all-board-cut'];
    const pen=id=>f.controls(`student-${id}`).find(button=>button.dataset.feature==='board');
    assert.ok(grant.hidden && pen(2).hidden);
    assert.ok(!cut.disabled && !pen(1).hidden, 'non-presenting staff can still revoke');
    const before=f.requests.length;
    f.srv.navigate=true;
    await f.time();
    assert.deepEqual(f.requests.slice(before).map(r=>r.action), ['status'],
        'an unhinted handoff lands on the next compact read; status carries the board too');
    assert.ok(!grant.hidden && !grant.disabled && !pen(2).hidden, 'class and individual grants follow the same authority');
    await f.boardSend('board-page',{board:1,doc:null,page:1});
    assert.equal(f.requests.at(-1).action,'board-page');
    f.srv.navigate=false;
    await f.time();
    assert.equal(f.requests.at(-1).action,'board-sync');
    assert.ok(grant.hidden && pen(2).hidden && !pen(1).hidden);
    await assert.rejects(f.boardSend('board-page',{board:1,doc:null,page:1}));
    await pen(1).click();
    assert.deepEqual(f.requests.at(-1),{action:'set-access',class:22,lesson:f.srv.lesson,epoch:f.srv.epoch,sid:'PA_teacher-1',
        feature:'board',enabled:false,identity:'student-1'});
});

test('microphone access failure is shown without exposing browser diagnostics',async()=>{
    const f=fixture(false); f.srv.phase='live'; await f.time(); await f.time();
    f.change('student-1',mic);
    f.room.localParticipant.error=Object.assign(new Error('sensitive-device-detail'),{name:'NotAllowedError'});
    await f.elements.microphone.click();
    assert.match(f.elements.notice.textContent,/MIC-ACCESS/);
    assert.doesNotMatch(f.elements.notice.textContent,/sensitive-device-detail/);
    await f.advance(4100);
    assert.equal(f.elements.notice.hidden,true); assert.equal(f.elements.notice.textContent,'');
});


test('on entry staff auto-opens the unmistakable bell, and never auto-opens the next one', async()=>{
    const f=fixture(true, 11);
    await f.time(); await f.time();
    assert.equal(f.requests.filter(r=>r.action==='open').length,1);
    assert.equal(f.requests.find(r=>r.action==='open').slot,11);
    f.srv.staffCanJoin=true;
    await f.time(); await f.time();
    f.srv.phase='live'; await f.time();
    assert.equal(f.elements['live-panel'].hidden,false);
    f.srv.phase='idle'; await f.time(); await f.time();
    assert.equal(f.requests.filter(r=>r.action==='open').length,1);
});


test('server clock selects the timed bell without a reload; waiting and the next bell do not auto-start another room', async()=>{
    const f=fixture(true);
    f.srv.schedule={...f.srv.schedule,timed:true,choices:[],next:'زنگ ۱ · ریاضی · 08:30 تا 09:15'};
    await f.time(); await f.time();
    assert.ok(f.elements.open.disabled);
    assert.equal(f.elements['wait-message'].textContent,'کلاسی در حال برگزاری نیست');
    assert.equal(f.requests.filter(r=>r.action==='open').length,0);
    f.srv.hidden=true;
    f.srv.schedule={...f.srv.schedule, choices:[{id:11,label:'زنگ ۱ · ریاضی · 08:30 تا 09:15'}],next:null};
    await f.time();
    assert.equal(f.requests.filter(r=>r.action==='open').length,0, 'a hidden tab does not start the next bell');
    f.srv.hidden=false;
    await f.time(); await f.time();
    assert.deepEqual(f.requests.filter(r=>r.action==='open').map(r=>r.slot),[11]);
    f.srv.phase='live'; await f.time(); await f.time();
    const room=f.room;
    f.srv.phase='idle'; f.srv.schedule={...f.srv.schedule,choices:[{id:12,label:'زنگ ۲ · علوم · 09:15 تا 10:00'}]};
    await f.time(); await f.time();
    assert.equal(room.state,'disconnected');
    assert.equal(f.elements['live-panel'].hidden,true);
    assert.deepEqual(f.elements.slot.options.map(n=>n.value),['','12']);
    assert.deepEqual(f.requests.filter(r=>r.action==='open').map(r=>r.slot),[11]);
    assert.equal(f.elements.open.disabled,false, 'staff can explicitly start the newly available period');
});

test('repeat availability does not hide or replace a fresh regular timed bell', async()=>{
    const f=fixture(true);
    f.srv.schedule={...f.srv.schedule, timed:true, choices:[
        {id:'repeat-'+'c'.repeat(32),label:'برگزاری مجدد زنگ ۱',manual:true},
        {id:12,label:'زنگ ۲ · علوم · 09:15 تا 10:00',manual:false},
    ]};
    f.srv.slot=12;
    await f.time(); await f.time();
    assert.deepEqual(f.requests.filter(r=>r.action==='open').map(r=>r.slot), [12]);
});

test('a shared weekly bell requires a manual start even when only one teacher option is visible', async()=>{
    const f=fixture(true);
    const shared={id:24,label:'زنگ ۱ · ریاضی · تک‌زنگ',manual:true};
    f.srv.schedule={...f.srv.schedule,timed:true,choices:[shared]};
    await f.status(); await f.status();
    assert.deepEqual(f.requests.filter(r=>r.action==='open'),[]);
    assert.equal(f.elements.slot.value,'24');
    assert.equal(f.elements['wait-message'].textContent,'کلاسی در حال برگزاری نیست');
    await f.elements.open.click();
    assert.equal(f.requests.find(r=>r.action==='open').slot,24);

    const admin=fixture(true);
    admin.srv.schedule={...admin.srv.schedule,timed:true,choices:[shared,{id:25,label:'زنگ ۱ · علوم · تک‌زنگ',manual:true}]};
    await admin.status();
    assert.equal(admin.elements.slot.value,'');
    assert.ok(admin.elements.open.disabled);
    admin.srv.schedule={...admin.srv.schedule,choices:[{id:26,label:'زنگ ۲'}]};
    await admin.status(); await admin.status();
    assert.deepEqual(admin.requests.filter(r=>r.action==='open'),[], 'waiting on a shared bell does not auto-open a later one');
});

test('a waiting tab left open overnight does not auto-start the following day', async()=>{
    const f=fixture(true);
    f.srv.schedule={...f.srv.schedule,timed:true,choices:[],next:null};
    await f.time();
    f.srv.schedule={...f.srv.schedule,date:'2026-11-19',choices:[{id:13,label:'زنگ ۱'}]};
    await f.time(); await f.time();
    assert.equal(f.elements.slot.value,'13');
    assert.equal(f.requests.filter(r=>r.action==='open').length,0);
});


test('the first staff click retries a temporary open failure with the same selected bell', async()=>{
    const f=fixture(true);
    await f.status();
    f.elements.slot.value='12'; f.elements.slot.handlers.change(); f.srv.slot=12;
    let remaining=1;
    f.srv.fault=input=>input.action==='open' && remaining-- > 0 ? 502 : 0;
    f.srv.onConnect=()=>{ f.srv.phase='live'; };
    await f.elements.open.click();
    await f.advance(2200);
    assert.deepEqual(f.requests.filter(r=>r.action==='open').map(r=>r.slot), [12,12]);
    assert.equal(f.elements['live-panel'].hidden,false);
    assert.equal(f.elements.notice.textContent,'');
});

test('a lost open response reuses the room and a transient confirmation error cannot drop the first link', async()=>{
    const f=fixture(true);
    f.srv.slot=11;
    await f.status();
    f.elements.slot.value='11'; f.elements.slot.handlers.change();
    let firstPulse=true;
    f.srv.fault=input=>{
        if (input.action==='open') { f.srv.phase='starting'; f.srv.staffCanJoin=true; return 503; }
        if (input.action==='status' && input.sid && firstPulse) { firstPulse=false; return 409; }
    };
    f.srv.onConnect=()=>{ f.srv.phase='live'; };
    await f.elements.open.click();
    await f.advance(2600);
    assert.deepEqual(f.requests.filter(r=>['open','ticket','leave'].includes(r.action)).map(r=>r.action), ['open','ticket']);
    assert.equal(f.elements['live-panel'].hidden,false);
    assert.equal(f.elements.notice.textContent,'');
});

test('one pupil entry survives transient ticket and first pulse errors but an admitted pupil still fails closed', async()=>{
    const f=fixture(false);
    f.srv.phase='live';
    let badTicket=true, badPulse=true;
    f.srv.fault=input=>{
        if (input.action==='ticket' && badTicket) { badTicket=false; return 502; }
        if (input.action==='status' && input.sid && badPulse) { badPulse=false; return 503; }
    };
    await f.advance(3250);
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,2);
    assert.equal(f.requests.filter(r=>r.action==='leave').length,0);
    assert.equal(f.elements['live-panel'].hidden,false);
    const room=f.room;
    f.change('student-1',mic);
    await f.elements.microphone.click();
    f.srv.fault=input=>input.action==='status' ? 503 : 0;
    await f.status();
    assert.equal(f.elements['live-panel'].hidden,true);
    assert.equal(f.elements['wait-message'].textContent,'در حال اتصال به کلاس');
    assert.equal(f.elements.waiting.dataset.wait,'yes');
    assert.equal(f.room.state,'connected');
    assert.deepEqual(f.room.localParticipant.micCalls,[true,false]);
    f.srv.fault=null;
    await f.status();
    assert.equal(f.room,room,'only the fresh school response readmits the existing SID');
    assert.equal(f.elements['live-panel'].hidden,false);
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,2);
    assert.equal(f.requests.filter(r=>r.action==='leave').length,0);
});

test('the first signal failure reuses the same lesson and waits for authoritative admission', async()=>{
    const f=fixture(true,'friday-test'); f.srv.slot='friday-test'; f.srv.staffCanJoin=true;
    let connects=0;
    f.srv.onConnect=()=>{ if (++connects===1) throw Error('temporary signaling failure'); };
    await f.status(); await f.elements.open.click();
    await f.advance(1500);
    assert.equal(f.requests.filter(r=>r.action==='open').length,1);
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,1);
    assert.equal(f.elements['live-panel'].hidden,true, 'WebRTC connection by itself is not admission');
    assert.equal(f.elements['wait-message'].textContent,'در حال اتصال به کلاس');
    f.srv.phase='live'; await f.status();
    assert.equal(f.elements['live-panel'].hidden,false);
});

test('an unconfirmed startup gets one fresh generation, then shows the actual callback warning', async()=>{
    const f=fixture(true,'friday-test'); f.srv.slot='friday-test'; f.srv.staffCanJoin=true;
    let opens=0;
    f.srv.fault=input=>{
        if (input.action==='open') { f.srv.epoch=`epoch-${++opens}`; f.srv.startFailure=null; }
    };
    await f.status(); await f.elements.open.click(); await f.status();
    for (let i=0;i<2;i++) {
        f.srv.phase='paused'; f.srv.resumable=true; f.srv.startFailure='callback'; f.srv.epoch=null;
        await f.status();
        await f.advance(240); // Let the previous SDK room finish closing before the next generation.
    }
    await f.advance(4500);
    assert.deepEqual(f.requests.filter(r=>r.action==='open').map(r=>r.slot),['friday-test','friday-test']);
    assert.equal(f.elements['live-panel'].hidden,true);
    assert.equal(f.elements['wait-message'].textContent,'دبیر کلاس را در حالت انتظار قرار داده است');
    assert.equal(f.elements.open.disabled,false);
});

test('entry retries are bounded and a refused action is not retried', async()=>{
    for (const [failure,expected] of [[502,3],[403,1]]) {
        const f=fixture(true);
        await f.status(); f.elements.slot.value='12'; f.elements.slot.handlers.change();
        f.srv.fault=input=>input.action==='open' ? failure : 0;
        await f.elements.open.click();
        await f.advance(20000);
        assert.equal(f.requests.filter(r=>r.action==='open').length,expected);
        assert.equal(f.elements['live-panel'].hidden,true);
        assert.equal(f.elements.open.disabled,false, 'manual entry remains available after the bounded recovery');
    }
});

test('Friday test requires a click on both idle and running rooms and has no report message', async()=>{
    const slot='friday-test';
    const f=fixture(true,slot);
    f.srv.slot=slot;
    await f.time(); await f.time();
    assert.equal(f.requests.filter(r=>r.action==='open').length,0);
    assert.equal(f.elements.slot.value,slot);
    assert.match(f.elements.open.textContent,/آزمایش جمعه/);
    await f.elements.open.click();
    assert.equal(f.requests.find(r=>r.action==='open').slot,slot);
    f.srv.phase='live'; await f.time();
    assert.equal(f.elements['live-panel'].hidden,false);
    await f.elements['toggle-access'].click(); await f.elements.close.click(); await f.time();
    assert.match(f.elements.notice.textContent,/گزارشی ثبت نشد/);
    assert.equal(f.requests.filter(r=>r.action==='open').length,1);

    const arriving=fixture(true,slot); arriving.srv.slot=slot; arriving.srv.phase='live';
    await arriving.time(); await arriving.time();
    assert.equal(arriving.room,undefined);
    assert.equal(arriving.requests.filter(r=>r.action==='ticket').length,0);
    await arriving.elements.open.click();
    assert.equal(arriving.requests.filter(r=>r.action==='open').length,0,'a late Friday supervisor does not recreate the running bell');
    assert.equal(arriving.requests.find(r=>r.action==='ticket').epoch,arriving.srv.epoch);
});


test('Friday recording is explicit and preserves the no-attendance close message for yes and no', async()=>{
    for (const send of [true,false]) {
        const f=fixture(true,'friday-test');
        f.srv.slot='friday-test'; f.srv.recording={start:true};
        f.srv.onConnect=()=>{ f.srv.phase='live'; };
        await f.status();
        await f.elements.open.click(); await f.status();
        await f.elements['toggle-access'].click();
        await f.elements['record-start'].click();
        assert.equal(f.elements['record-start-dialog'].open,true);
        assert.equal(f.requests.filter(r=>r.action==='start-recording').length,0);
        await f.elements['record-start-yes'].click(); await f.status();
        assert.equal(f.requests.find(r=>r.action==='start-recording').sid,'PA_teacher-1');
        assert.match(f.elements['recording-status'].textContent,/در حال آماده‌سازی/);
        f.srv.recording.notice='live'; await f.status();
        assert.equal(f.elements.classroom.dataset.recording,'yes');
        await f.elements.close.click();
        assert.equal(f.elements['record-close-dialog'].open,true);
        assert.match(f.elements['record-close-help'].textContent,/گروه کلاس/);
        await f.elements[send?'record-close-yes':'record-close-no'].click();
        await f.advance(150);
        assert.deepEqual(f.requests.find(r=>r.action==='close'),{action:'close',class:22,lesson:'lesson-11',recording:'fixture-recording',sendRecording:send});
        assert.match(f.elements.notice.textContent,/آزمایشی.*گزارشی ثبت نشد/);
        assert.match(f.elements.notice.textContent,send ? /در صف/ : /ارسال نمی‌شود/);
    }
});

test('opted-in pupil waits for the teacher, sees a server-timed demo, and returns to waiting without adding time', async()=>{
    const f = fixture(false);
    f.srv.slot='friday-test'; f.srv.practiceAvailable=true;
    await f.time(); await f.time();
    assert.equal(f.elements['lesson-start'].hidden,true);
    assert.equal(f.elements['wait-message'].textContent,'کلاسی در حال برگزاری نیست');
    f.srv.phase='starting'; await f.time();
    assert.equal(f.requests.some(r=>r.action==='ticket'),false);
    f.srv.phase='live'; f.srv.startTime='08:31'; f.srv.seconds['student-1']=75;
    await f.time(); await f.time();
    const selfTime=()=>f.elements.people.querySelectorAll('bdi')[0]?.textContent;
    await f.elements['toggle-people'].click(); await f.status();
    assert.equal(selfTime(),'۰۰:۰۱');
    assert.equal(f.elements['lesson-start-time'].textContent,'۰۸:۳۱');
    assert.equal(f.elements['lesson-start'].hidden,false);
    assert.equal(f.elements['live-panel'].hidden,false);
    assert.equal(f.elements['people-count'].textContent,'۳');
    await f.elements['toggle-chat'].click();
    assert.equal(f.elements['chat-panel'].hidden,true);
    await f.elements['toggle-chat'].click();
    assert.equal(f.elements['chat-panel'].hidden,false);
    f.srv.phase='paused'; await f.status();
    assert.equal(selfTime(),undefined);
    assert.equal(f.elements['waiting'].hidden,false);
    assert.equal(f.elements['toggle-chat'].disabled,true);
    f.srv.phase='live'; f.srv.epoch='epoch-B'; f.srv.seconds['student-1']=138;
    await f.time(); await f.time();
    assert.equal(selfTime(),'۰۰:۰۲');
    assert.equal(f.elements['lesson-start-time'].textContent,'۰۸:۳۱');
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,2);
});


test('chat uses the server Tehran clock and keeps newest-first ordering without duplicates', async()=>{
    const f=fixture(false); f.srv.phase='live';
    f.srv.chat=[{n:1,by:'Teacher',text:'اول'},{n:2,by:'Student',text:'دوم',at:1794973500,clock:'08:31'}];
    await f.time(); await f.time();
    const entries=()=>f.elements['chat-log'].children.map(n=>n.children[1].textContent);
    assert.deepEqual(entries(), ['دوم','اول']);
    const stamp=f.elements['chat-log'].querySelectorAll('time');
    assert.equal(stamp.length,1,'a legacy row has no invented clock');
    assert.equal(stamp[0].dateTime,'08:31'); assert.equal(stamp[0].textContent,'۰۸:۳۱');
    assert.equal(stamp[0].dir,'ltr');
    f.srv.chat.push({n:3,by:'Teacher',text:'سوم'});
    await f.status(); await f.status();
    assert.deepEqual(entries(), ['سوم','دوم','اول']);
    assert.equal(f.requests.filter(r=>r.action==='status').at(-1).chat,3);
});

test('board reads speed up while writing without renewing the full heartbeat or reading while hidden', async()=>{
    const f=fixture(false); f.srv.phase='live'; f.srv.moving=true;
    await f.time(); await f.time();
    const before=f.requests.length;
    await f.time(); await f.time(); await f.time();
    assert.deepEqual(f.requests.slice(before).map(r=>r.action), ['board-sync','board-sync','board-sync']);
    assert.ok(f.requests.slice(before).every(r=>r.sid==='PA_student-1' && !Object.hasOwn(r,'chat')));
    f.srv.hidden=true;
    await f.time(); await f.time();
    assert.deepEqual(f.requests.slice(-2).map(r=>r.action), ['status','status']);
    await f.elements.leave.click();
    assert.equal(f.room.state,'disconnected');
    assert.equal(f.requests.at(-1).action,'leave');
    assert.deepEqual(f.requests.filter(r=>r.action==='close'), []);
});


test('a long calm stretch earns a slower heartbeat and board activity snaps it back', async()=>{
    const f=fixture(false); f.srv.phase='live';
    await f.time(); await f.time();
    await f.status(); await f.status(); await f.status(); // three fully calm responses
    let before=f.requests.filter(r=>r.action==='status').length;
    await f.advance(5300);
    assert.equal(f.requests.filter(r=>r.action==='status').length,before,
        'the calm heartbeat stretches past the 4.2 s floor, still inside the 12 s pulse TTL');
    f.srv.moving=true; await f.status();
    before=f.requests.filter(r=>r.action==='status').length;
    await f.advance(5300);
    assert.ok(f.requests.filter(r=>r.action==='status').length>before,'board activity snaps the heartbeat back');
});

test('lesson wake policy is read by pupils and only changed through a confirmed, bound teacher request',async()=>{
    const pupil=fixture(false); pupil.srv.phase='live'; await pupil.time(); await pupil.time();
    assert.deepEqual(pupil.wakeStates.at(-1),[true,'live',false,false]);
    pupil.srv.wakeMode='system'; await pupil.status();
    assert.deepEqual(pupil.wakeStates.at(-1),[true,'system',false,false]);
    await pupil.chooseWake('live'); assert.equal(pupil.requests.some(r=>r.action==='set-wake'),false);
    pupil.srv.phase='paused'; await pupil.status(); assert.equal(pupil.wakeStates.at(-1)[0],false);
    const teacher=fixture(true); teacher.srv.phase='live'; await teacher.time(); await teacher.time();
    assert.deepEqual(teacher.wakeStates.at(-1),[true,'live',true,false]);
    await teacher.chooseWake('idle');
    assert.deepEqual(teacher.requests.find(r=>r.action==='set-wake'),{
        action:'set-wake',class:22,lesson:'lesson-11',epoch:'epoch-A',sid:'PA_teacher-1',mode:'idle',
    });
    assert.deepEqual(teacher.wakeStates.at(-1),[true,'idle',true,false]);
    teacher.srv.wakeControl=false; await teacher.status(); await teacher.chooseWake('live');
    assert.equal(teacher.requests.filter(r=>r.action==='set-wake').length,1);
});

test('a status response captured before the teacher save cannot restore an older wake mode',async()=>{
    const f=fixture(true); f.srv.phase='live'; await f.time(); await f.time();
    let release;
    const started=new Promise(resolve=>{
        f.srv.afterStatus=()=>new Promise(done=>{ release=done; resolve(); });
    });
    const old=f.status(); await started;
    f.srv.afterStatus=null;
    await f.chooseWake('system');
    release(); await old;
    assert.deepEqual(f.wakeStates.at(-1),[true,'system',true,false]);
});

test('a laser trail queued during a status read rides the next board-only request and does not create an idle stream',async()=>{
    const f=fixture(true); f.srv.phase='live'; await f.time(); await f.time();
    let calls=0;
    f.srv.beforeStatus=()=>{ calls++; if(calls===1){f.aim([[111,222,0]]); f.aim([[333,444,0]]);} };
    await f.status();
    assert.equal(f.requests.filter(r=>r.aim).length,0,'status requests are not laser mutations');
    const before=f.requests.length;
    await f.advance(450);
    assert.deepEqual(f.requests.slice(before).map(r=>[r.action,r.aim]), [['board-sync',[[333,444,0]]]]);
    await f.advance(400);
    assert.equal(f.requests.length,before+1,'no continual fast polls for an idle point');
});


test('only speaking participants appear, including multiple speakers; silence, mute and teardown clear them', async()=>{
    const f=fixture(false); f.srv.phase='live'; await f.time(); await f.time();
    const room=f.room, local=room.localParticipant, peer=room.remoteParticipants.get('teacher-1');
    const strip=f.elements['speaker-strip'];
    const names=()=>f.elements.speakers.children.flatMap(row=>row.children.map(node=>node.textContent));
    f.change(local.identity,mic);
    await f.elements.microphone.click();
    assert.equal(strip.hidden,true,'opening the mic with permission is not speech');
    const activity=(...people)=>room.emit('ActiveSpeakersChanged',people);
    Object.assign(local,{isSpeaking:true,audioLevel:0});
    activity(local);
    assert.equal(strip.hidden,true,'speaking flag with zero audio level is not enough');
    Object.assign(local,{isSpeaking:true,audioLevel:.5});
    Object.assign(peer,{isSpeaking:true,audioLevel:.2,isMicrophoneEnabled:true,name:'دبیر نمونه'});
    activity(peer,local);
    assert.equal(strip.hidden,false);
    assert.deepEqual(names(),['آزمایشی','دبیر نمونه']);
    activity(local,peer);
    assert.deepEqual(names(),['آزمایشی','دبیر نمونه'],'volume order does not reorder labels');
    peer.isMicrophoneEnabled=false;
    room.emit('TrackMuted',{},peer);
    assert.deepEqual(names(),['آزمایشی']);
    peer.isMicrophoneEnabled=true;
    room.emit('TrackUnmuted',{},peer);
    assert.deepEqual(names(),['آزمایشی'],'unmute without a new activity event cannot restore a speaker');
    activity();
    assert.equal(strip.hidden,true);
    activity(local,peer);
    await f.elements.microphone.click();
    assert.deepEqual(names(),['دبیر نمونه']);
    room.remoteParticipants.delete(peer.identity);
    room.emit('ParticipantDisconnected',peer);
    assert.equal(strip.hidden,true);
    await f.elements.microphone.click();
    activity(local);
    assert.equal(strip.hidden,false);
    f.srv.phase='paused'; await f.status();
    assert.equal(strip.hidden,true);
    f.srv.phase='live'; f.srv.epoch='epoch-B'; await f.time(); await f.time();
    assert.notEqual(room,f.room);
    activity(local,peer);
    assert.equal(strip.hidden,true,'old-room events cannot restore speakers');
    assert.deepEqual(names(),[]);
});


test('render the school photo and shortened roster label without raw profile URL or full name',async()=>{
    const f=fixture(false); f.srv.phase='live';
    f.srv.profiles={'student-1':{name:'ح\u200cاحسانی',photo:true},'student-2':{name:'ع\u200cاحسانی',photo:false}};
    await f.time(); await f.time();
    await f.elements['toggle-people'].click(); await f.status();
    const [avatar,detail] = f.elements.people.children[0].children[0].children;
    const [image] = avatar.children;
    assert.equal(detail.children[0].textContent,'ح‌احسانی');
    assert.equal(avatar.textContent,'ح');
    const url=new URL(image.src);
    assert.equal(url.origin,'https://school.fixture.test');
    assert.deepEqual(Object.fromEntries(url.searchParams),{class:'22', lesson:'lesson-11',epoch:'epoch-A',sid:'PA_student-1',photo:'student-1'});
    f.change('student-1',mic); assert.equal(f.elements.people.querySelectorAll('img')[0],image,'mic changes do not reload the photo');
    image.handlers.error(); assert.equal(avatar.children.length,0); assert.equal(avatar.textContent,'ح');
});

test('pupil webcam center-crops at the sender before single-layer video-only publication',async()=>{
    const f=fixture(false); f.srv.phase='live'; f.srv.cameraCodec=null; await f.time(); await f.time();
    const local=f.room.localParticipant;
    f.change(local.identity,{canPublish:true,canPublishSources:[1,2]});
    assert.equal(f.elements.camera.hidden,true); await f.elements.camera.click();
    assert.equal(f.cameraAttempts,0,'the global setting blocks a stale WebRTC grant');
    f.srv.cameraCodec='vp8'; await f.status();
    assert.equal(f.elements.camera.hidden,false); assert.equal(f.cameraAttempts,0);
    const raw=f.rawVideo(); f.srv.capture=f.stream(raw);
    await f.elements.microphone.click(); await f.elements.camera.click();
    assert.equal(f.cameraAttempts,1); assert.equal(f.elements.camera['aria-pressed'],'true');
    const capture=f.cameraCaptures[0];
    assert.equal(capture.audio,false);
    assert.equal(capture.video.aspectRatio.ideal,1); assert.equal(capture.video.frameRate.max,8);
    const track=local.getTrackPublication('camera').track;
    const {track:square,calls}=f.crops[0];
    assert.equal(track.mediaStreamTrack,square); assert.notEqual(square,raw);
    assert.deepEqual(square.getSettings(),{width:128,height:128,frameRate:8});
    assert.deepEqual(calls[0].slice(1),[56,0,144,144,0,0,128,128]);
    const tile=f.elements['camera-strip'].children[0];
    const [button]=tile.children, [video]=button.children;
    assert.equal(video.muted,true); assert.equal(video.playsInline,true);
    assert.equal(f.publications[0].opts.videoEncoding.maxBitrate,25000);
    assert.equal(f.publications[0].opts.videoEncoding.maxFramerate,8);
    assert.equal(f.publications[0].opts.simulcast,false); assert.equal(f.publications[0].opts.backupCodec,false);
    assert.equal(f.elements['camera-strip'].children.length,1);
    await button.click();
    assert.equal(f.elements['camera-preview'].open,true);
    assert.equal(f.elements['camera-preview-video'].track,track,'the owner can magnify the same published track');
    f.change(local.identity,mic);
    assert.equal(f.elements['camera-preview'].open,false);
    assert.equal(f.elements['camera-preview-video'].track,null);
    assert.equal(track.stopped,true); assert.equal(f.elements['camera-strip'].hidden,true);
    assert.equal(raw.readyState,'ended'); assert.equal(square.readyState,'ended');
    assert.equal(f.inputs[0].paused,true); assert.equal(f.inputs[0].srcObject,null);
    const drawn=calls.length; await f.advance(500); assert.equal(calls.length,drawn);
    assert.equal(local.isMicrophoneEnabled,true); assert.equal(f.elements.camera.hidden,true); assert.equal(f.elements.notice.hidden,true);
});

test('a square already produced on the pupil device needs no canvas', async()=>{
    const f=fixture(false); f.srv.phase='live'; f.srv.noCrop=true; await f.time(); await f.time();
    f.change('student-1',camera);
    const raw=f.rawVideo({width:128,height:128,frameRate:8}); f.srv.capture=f.stream(raw);
    await f.elements.camera.click();
    assert.equal(f.publications[0].track.mediaStreamTrack,raw); assert.equal(f.crops.length,0);
    assert.equal(raw.constraints.width.exact,128); assert.equal(raw.constraints.height.exact,128);
    assert.equal(raw.constraints.aspectRatio.exact,1);
    await f.elements.camera.click(); assert.equal(raw.readyState,'ended');
});

test('a native-looking square that cannot be locked still publishes a fixed-size square track', async()=>{
    const f=fixture(false); f.srv.phase='live'; await f.time(); await f.time();
    f.change('student-1',camera);
    const raw=f.rawVideo({width:128,height:128,frameRate:8});
    raw.applyConstraints=async()=>{throw Error('aspect not enforceable');};
    f.srv.capture=f.stream(raw);
    await f.elements.camera.click();
    assert.equal(f.publications[0].track.mediaStreamTrack,f.crops[0].track);
    assert.notEqual(f.crops[0].track,raw);
    await f.elements.camera.click();
    assert.equal(raw.readyState,'ended'); assert.equal(f.crops[0].track.readyState,'ended');
});

test('staff quality is admin gated, saves four choices, and replaces only the affected capture', async()=>{
    const f=fixture(true); f.srv.phase='live'; await f.time(); await f.time();
    const button = f.elements['quality-open'], dialog = f.elements['quality-dialog'];
    assert.equal(button.hidden,true);
    f.change('teacher-1',camera);
    await f.elements.camera.click();
    const first=f.publications[0];
    assert.deepEqual(first.track.mediaStreamTrack.getSettings(),{width:128,height:128,frameRate:8});
    f.srv.qualityEnabled=true; await f.status();
    assert.equal(button.hidden,false);
    await button.click(); assert.equal(dialog.open,true);
    const choices={teacherCamera:'high',studentCamera:'medium',teacherScreen:'low',studentScreen:'high'};
    for (const [key,value] of Object.entries(choices)) {
        const field=f.elements['quality-'+key]; assert.equal(field.value,'low'); field.value=value;
    }
    await f.elements['quality-form'].handlers.submit({preventDefault(){}});
    assert.deepEqual(f.requests.find(r=>r.action==='set-quality'),{
        action:'set-quality', class:22,lesson:'lesson-11',epoch:'epoch-A',sid:'PA_teacher-1',levels:choices,
    });
    assert.equal(dialog.open,false); assert.equal(first.track.stopped,true);
    assert.equal(f.cameraAttempts,1,'no automatic new capture');
    await f.elements.camera.click();
    const next=f.publications.at(-1);
    assert.deepEqual(next.track.mediaStreamTrack.getSettings(),{width:360,height:360,frameRate:20});
    assert.equal(next.opts.videoEncoding.maxBitrate,350000);
    assert.equal(next.opts.videoEncoding.maxFramerate,20);
    assert.equal(next.opts.degradationPreference,'maintain-resolution');
    await f.status();
    assert.ok(f.requests.filter(r=>r.action==='status').at(-1).qualityRev);
    assert.equal(next.track.stopped,false,'not repeating profiles does not stop video');
    f.srv.levels.studentCamera='low'; await f.status();
    assert.equal(next.track.stopped,false,'pupil-only change does not affect staff camera');
    await button.click(); assert.equal(f.elements['quality-teacherCamera'].value,'high');
    f.srv.phase='paused'; await f.status(); assert.equal(dialog.open,false); assert.equal(next.track.stopped,true);
});

test('missing square-crop capability fails closed without publishing the raw rectangle',async()=>{
    const f=fixture(false); f.srv.phase='live'; f.srv.noCrop=true; await f.time(); await f.time();
    f.change('student-1',camera);
    const raw=f.rawVideo(); f.srv.capture=f.stream(raw);
    await f.elements.camera.click();
    assert.equal(f.publications.length,0); assert.equal(raw.readyState,'ended');
    assert.match(f.elements.notice.textContent,/CAMERA-CROP/);
});

test('leaving during crop setup releases the camera before input playback resolves',async()=>{
    const f=fixture(false); f.srv.phase='live'; await f.time(); await f.time();
    f.change('student-1',camera);
    const raw=f.rawVideo(); f.srv.capture=f.stream(raw);
    let ready, finish;
    const started=new Promise(resolve=>{ready=resolve;});
    f.srv.beforePlay=()=>new Promise(resolve=>{finish=resolve; ready();});
    const click=f.elements.camera.click(); await started;
    f.srv.phase='paused'; await f.status();
    assert.equal(raw.readyState,'ended'); assert.equal(f.inputs[0].srcObject,null);
    finish(); await click;
    assert.equal(f.publications.length,0); assert.equal(f.crops.length,0);
});

test('ending the physical camera or a failed publication does not leave a crop running',async()=>{
    const f=fixture(false); f.srv.phase='live'; await f.time(); await f.time();
    f.change('student-1',camera);
    let raw=f.rawVideo(); f.srv.capture=f.stream(raw);
    await f.elements.camera.click();
    raw.handlers.ended();
    assert.equal(raw.readyState,'ended'); assert.equal(f.crops[0].track.readyState,'ended');
    assert.equal(f.elements['camera-strip'].hidden,true);
    raw=f.rawVideo(); f.srv.capture=f.stream(raw);
    f.srv.beforePublish=()=>{throw Error('fixture publish failed');};
    await f.elements.camera.click();
    assert.equal(raw.readyState,'ended'); assert.equal(f.crops[1].track.readyState,'ended');
    assert.match(f.elements.notice.textContent,/CAMERA-START/);
});

test('unsupported webcam hardware cannot publish larger frames or extra audio',async()=>{
    const f=fixture(false); f.srv.phase='live'; await f.time(); await f.time();
    f.change('student-1',camera);
    const raw=f.rawVideo({width:640,height:360,frameRate:25});
    const audio={stopped:false,stop(){this.stopped=true;}};
    f.srv.capture={...f.stream(raw),getTracks:()=>[raw,audio]};
    await f.elements.camera.click();
    assert.equal(raw.limitsApplied,true); assert.equal(raw.readyState,'ended'); assert.equal(audio.stopped,true);
    assert.equal(f.publications.length,0); assert.match(f.elements.notice.textContent,/CAMERA-SIZE/);
});

test('a camera prompt resolved after revocation is stopped and reconnection never enables capture',async()=>{
    const f=fixture(false); f.srv.phase='live'; await f.time(); await f.time();
    f.change('student-1',camera);
    let finish;
    f.srv.capture=new Promise(resolve=>{finish=resolve;});
    const click=f.elements.camera.click();
    const raw=f.rawVideo();
    f.change('student-1',listener); finish(f.stream(raw)); await click;
    assert.equal(raw.readyState,'ended'); assert.equal(f.room.localParticipant.isCameraEnabled,false);
    f.srv.phase='paused'; await f.status();
    f.srv.phase='live'; f.srv.epoch='epoch-B'; await f.time(); await f.time();
    f.change('student-1',camera);
    assert.equal(f.cameraAttempts,1); assert.equal(f.elements.camera['aria-pressed'],'false');
});


test('a stale camera prompt stays cancelled after the global setting is switched back on', async()=>{
    const f=fixture(false); f.srv.phase='live'; await f.time(); await f.time();
    f.change('student-1',camera);
    let finish;
    f.srv.capture=new Promise(resolve=>{finish=resolve;});
    const click=f.elements.camera.click();
    f.srv.cameraCodec=null; await f.status();
    f.srv.cameraCodec='vp8'; await f.status();
    const raw=f.rawVideo(); finish(f.stream(raw)); await click;
    assert.equal(raw.readyState,'ended');
    assert.equal(f.publications.length,0);
});

test('revoking a webcam during publication stops the camera even if publishing completes later', async()=>{
    const f=fixture(false); f.srv.phase='live'; await f.time(); await f.time();
    f.change('student-1',{canPublish:true,canPublishSources:[1,2]});
    await f.elements.microphone.click();
    const raw=f.rawVideo(); f.srv.capture=f.stream(raw);
    let ready, finish;
    const publication=new Promise(resolve=>{ready=resolve;});
    f.srv.beforePublish=()=>new Promise(resolve=>{finish=resolve; ready();});
    const click=f.elements.camera.click(); await publication;
    f.change('student-1',mic);
    assert.equal(raw.readyState,'ended','camera hardware stops before the publication promise resolves');
    assert.equal(f.crops[0].track.readyState,'ended','the crop also stops before the publication promise resolves');
    finish(); await click;
    assert.equal(f.room.localParticipant.getTrackPublication('camera'),undefined);
    assert.equal(f.room.localParticipant.isMicrophoneEnabled,true);
});

test('the pilot screen needs two explicit actions, never asks for system audio, and stopping preserves the mic',async()=>{
    const f=fixture(true); f.srv.phase='live'; await f.time(); await f.time();
    assert.equal(f.room.options.publishDefaults.audioPreset.maxBitrate,12000);
    assert.equal(f.room.options.publishDefaults.dtx,true);
    assert.equal(f.room.options.publishDefaults.red,false);
    assert.equal(f.room.options.dynacast,true);
    assert.deepEqual(Object.entries(f.room.options.audioCaptureDefaults),Object.entries({channelCount:1,echoCancellation:true,noiseSuppression:true,autoGainControl:true}));
    assert.equal(f.room.options.publishDefaults.forceStereo,false);
    const button=f.elements['screen-toggle']; assert.equal(button.hidden,true);
    f.srv.screenEnabled=true; f.srv.cameraCodec=null; await f.status(); assert.equal(button.hidden,false);
    f.change('teacher-1',mic); await f.elements.microphone.click();
    await button.click(); assert.equal(button.dataset.prepared,'true'); assert.equal(f.captures.length,0);
    await button.click();
    assert.equal(f.captures.length,1); assert.equal(f.captures[0].audio,false);
    assert.equal(f.captures[0].video.frameRate.max,5);
    assert.equal(f.captures[0].video.width.max,640);
    assert.equal(f.captures[0].video.height.max,360);
    const {track,opts}=f.publications.at(-1);
    assert.equal(opts.source,'screen_share'); assert.equal(opts.screenShareEncoding.maxBitrate,70000);
    assert.equal(opts.screenShareEncoding.maxFramerate,5);
    assert.equal(opts.simulcast,false); assert.equal(opts.backupCodec,false);
    assert.equal(track.mediaStreamTrack.contentHint,'detail');
    assert.equal(f.elements['screen-panel'].hidden,false);
    await button.click();
    assert.equal(track.mediaStreamTrack.readyState,'ended'); assert.equal(f.elements['screen-panel'].hidden,true);
    assert.equal(f.room.localParticipant.isMicrophoneEnabled,true);
    assert.deepEqual(f.room.localParticipant.permissions.canPublishSources,[2]);
});

test('an open picker cannot start screen capture in a newer transport',async()=>{
    const f=fixture(true); f.srv.phase='live'; f.srv.screenEnabled=true; await f.time(); await f.time();
    await f.elements['screen-toggle'].click();
    let choose;
    f.srv.screenPrompt=new Promise(resolve=>{ choose=resolve; });
    const click=f.elements['screen-toggle'].click();
    f.srv.phase='paused'; await f.status();
    let stopped=false;
    const raw={stop(){stopped=true;}};
    choose({getVideoTracks:()=>[raw],getTracks:()=>[raw]}); await click;
    assert.equal(stopped,true); assert.equal(f.publications.length,0);
});


test('authorized screen and named webcam tiles play together with voice; hidden tabs pause only video', async()=>{
    const f=fixture(false); f.srv.phase='live'; await f.time(); await f.time();
    const person=f.room.remoteParticipants.get('teacher-1'), pupil=f.room.remoteParticipants.get('student-2');
    f.change(person.identity,{canPublish:true,canPublishSources:[1,2,3]});
    f.change(pupil.identity,camera);
    const audio={kind:'audio',source:'microphone',attach:()=>new Element('audio'),detach(){return []}};
    const micPub=f.remoteTrack(person,'microphone',audio,'audio');
    const screenAudio=f.remoteTrack(person,'screen_share_audio',audio,'audio');
    const teacherCam=f.remoteTrack(person,'camera',f.fixtureVideo());
    const pupilCam=f.remoteTrack(pupil,'camera',f.fixtureVideo());
    const screen=f.remoteTrack(person,'screen_share',f.fixtureVideo('screen_share'));
    assert.equal(screen.isDesired,false,'a screen with no current lease is never received');
    f.srv.screen={identity:person.identity,sid:person.sid}; await f.status();
    assert.equal(f.elements['audio-tracks'].children.length,1);
    assert.equal(f.elements['screen-panel'].hidden,false);
    assert.equal(f.elements['camera-strip'].hidden,false);
    assert.deepEqual(f.elements['camera-strip'].children.map(t=>[t.dataset.identity,t.children[1].textContent]),
        [['teacher-1','teacher-1'],['student-2','دوم']]);
    assert.equal(f.elements['live-panel'].hidden,false);
    assert.ok(f.boards.some(update=>Array.isArray(update)), 'board stays subscribed alongside the media');
    const preview=f.elements['camera-preview'], large=f.elements['camera-preview-video'];
    const noAdditionalSubscriptions=f.subscriptions.length;
    for (const tile of f.elements['camera-strip'].children) {
        const [button,caption]=tile.children, [small]=button.children;
        await button.click();
        assert.equal(preview.open,true); assert.match(button['aria-label'],new RegExp(caption.textContent));
        assert.equal(f.elements['camera-preview-name'].textContent,caption.textContent);
        assert.ok(large.track); assert.equal(large.track,small.track);
        preview.close(); assert.equal(large.track,null); assert.ok(small.track);
    }
    assert.equal(f.subscriptions.length,noAdditionalSubscriptions);
    await f.elements['camera-strip'].children[0].children[0].click();
    f.visibility(true); assert.equal(screen.isDesired,false); assert.equal(micPub.isDesired,true);
    assert.equal(teacherCam.isDesired,false); assert.equal(pupilCam.isDesired,false);
    assert.equal(preview.open,false); assert.equal(large.track,null);
    f.visibility(false); assert.equal(screen.isDesired,true); assert.equal(teacherCam.isDesired,true); assert.equal(pupilCam.isDesired,true);
    f.srv.screen={identity:person.identity,sid:'PA_other'}; await f.status();
    assert.equal(screen.isDesired,false); assert.equal(teacherCam.isDesired,true);
    f.change(pupil.identity,listener);
    assert.equal(pupilCam.isDesired,false); assert.equal(f.elements['camera-strip'].children.length,1);
    assert.equal(screenAudio.isDesired,false); assert.equal(micPub.isDesired,true);
});

test('pupil status uses profile validation and does not request everybody’s timer unless roster is open',async()=>{
    const f=fixture(false); f.srv.phase='live'; await f.time(); await f.time();
    const status=()=>f.requests.filter(r=>r.action==='status').at(-1);
    await f.status();
    assert.equal(status().compact,true); assert.equal(status().people,false); assert.ok(status().profilesRev);
    await f.elements['toggle-people'].click(); await f.status();
    assert.equal(status().people,true);
    assert.equal(f.elements.people.children[0].children[0].children[1].children[0].textContent,'آزمایشی');
    f.srv.profiles={'student-1':{name:'نام تازه',photo:false}}; await f.status();
    assert.equal(f.elements.people.children[0].children[0].children[1].children[0].textContent,'نام تازه');
    await f.elements['toggle-people'].click(); await f.status();
    assert.equal(status().people,false);
    assert.deepEqual(f.elements.people.children,[]);
});


test('a finished bell is a distinct manual repeat choice, never automatic on arrival or after closing', async()=>{
    const repeat='repeat-'+'a'.repeat(32);
    const f=fixture(true,repeat);
    f.srv.slot=repeat;
    await f.time(); await f.time();
    assert.equal(f.requests.some(r=>r.action==='open'),false);
    assert.equal(f.elements.slot.value,repeat);
    assert.match(f.elements.open.textContent,/برگزاری مجدد/);
    await f.elements.open.click();
    assert.equal(f.requests.find(r=>r.action==='open').slot,repeat);
    f.srv.phase='live'; await f.time(); await f.time();
    await f.elements['toggle-access'].click(); await f.elements.close.click(); await f.time(); await f.time();
    assert.equal(f.requests.filter(r=>r.action==='open').length,1);
    assert.equal(f.requests.find(r=>r.action==='close').lesson,f.srv.lesson);
});

test('individual pupil screen grant is targeted, opt-in, and never opens the staff picker',async()=>{
    const f=fixture(true); f.srv.phase='live'; f.srv.screenEnabled=true;
    await f.time(); await f.time();
    const button = () => f.controls('student-1').find(item=>item.dataset.feature==='screen');
    assert.equal(button().hidden,true);
    f.srv.pupilScreenEnabled=true; await f.status();
    await button().click();
    assert.deepEqual(f.requests.find(r=>r.action==='screen-access'),{
        action:'screen-access',class:22,lesson:'lesson-11',epoch:'epoch-A',sid:'PA_teacher-1',
        identity:'student-1',targetSid:'PA_student-1',enabled:true,
    });
    assert.equal(f.captures.length,0);
    assert.equal(f.elements['screen-toggle'].disabled,true,'there is only one presenter');
    assert.equal(button()['aria-pressed'],'true');
    await button().click();
    assert.equal(f.requests.filter(r=>r.action==='screen-access').at(-1).enabled,false);
    assert.equal(f.elements['screen-toggle'].disabled,false);
});

test('pupil screen needs a matching lease and uses the independent pupil profile',async()=>{
    const f=fixture(false); Object.assign(f.srv,{phase:'live',screenEnabled:true,pupilScreenEnabled:true,qualityEnabled:true,
        levels:{teacherCamera:'high',studentCamera:'low',teacherScreen:'low',studentScreen:'high'}});
    await f.time(); await f.time();
    const toggle = f.elements['screen-toggle'];
    f.change('student-1',{canPublish:true,canPublishSources:[3]});
    assert.equal(toggle.hidden,true); assert.equal(f.elements['quality-open'],undefined);
    f.srv.screen={identity:'student-1',sid:'PA_stale'}; await f.status();
    assert.equal(toggle.hidden,true,'a previous connection cannot use an invitation');
    f.srv.screen={identity:'student-1',sid:f.room.localParticipant.sid}; await f.status();
    assert.equal(toggle.hidden,false); assert.equal(f.captures.length,0);
    await toggle.click();
    const first=f.publications[0];
    assert.equal(f.captures[0].audio,false);
    assert.deepEqual(first.track.mediaStreamTrack.getSettings(),{width:1280,height:720,frameRate:15});
    assert.equal(first.opts.screenShareEncoding.maxBitrate,500000);
    assert.equal(f.requests.some(r=>r.action==='screen-access'),false,'using an invitation does not grant a second lease');
    f.srv.levels.studentScreen='medium'; await f.status();
    assert.equal(first.track.stopped,true); assert.equal(f.captures.length,1);
    await toggle.click();
    assert.deepEqual(f.publications[1].track.mediaStreamTrack.getSettings(),{width:854,height:480,frameRate:10});
    await toggle.click();
    assert.equal(f.publications[1].track.stopped,true);
    assert.equal(f.requests.at(-1).enabled,false);
    assert.equal(toggle.hidden,true);
});

test('a lingering laser cue does not keep the quick board poll active',async()=>{
    const f=fixture(false); f.srv.phase='live';
    f.srv.laser={by:'teacher-1',points:[[1000,2000,950]]};
    await f.time(); await f.time();
    let before = f.requests.length;
    await f.advance(600);
    assert.equal(f.requests.length,before,'already fading: no new fast poll');
    f.srv.laser={by:'teacher-1',points:[[2000,2000,1800]]};
    await f.time(); // Normal read sees the new point.
    before=f.requests.length; await f.advance(440);
    assert.ok(f.requests.slice(before).some(r=>r.action==='board-sync'),'fresh movement uses the existing fast channel');
});


test('opt-in room mode receives only the assigned teacher webcam or no video; speech grants still apply', async()=>{
    const f=fixture(false); f.srv.phase='live'; f.srv.mediaMode='teacher-video'; await f.time(); await f.time();
    const teacher=f.room.remoteParticipants.get('teacher-1'), pupil=f.room.remoteParticipants.get('student-2');
    f.change(teacher.identity,{canPublish:true,canPublishSources:[1,2,3]});
    f.change(pupil.identity,camera);
    const sound={kind:'audio',source:'microphone',attach:()=>new Element('audio'),detach(){return []}};
    const staffMic=f.remoteTrack(teacher,'microphone',sound,'audio'), pupilMic=f.remoteTrack(pupil,'microphone',sound,'audio');
    const staffCam=f.remoteTrack(teacher,'camera',f.fixtureVideo()), pupilCam=f.remoteTrack(pupil,'camera',f.fixtureVideo());
    f.srv.screen={identity:teacher.identity,sid:teacher.sid}; await f.status();
    const screen=f.remoteTrack(teacher,'screen_share',f.fixtureVideo('screen_share'));
    assert.equal(f.room.connectOptions.autoSubscribe,false);
    assert.equal(pupilMic.isDesired,false); assert.equal(pupilCam.isDesired,false);
    assert.equal(staffMic.isDesired,true); assert.equal(staffCam.isDesired,true); assert.equal(screen.isDesired,true);
    f.change(pupil.identity,{canPublish:true,canPublishSources:[1,2]}); assert.equal(pupilMic.isDesired,true);
    f.srv.mediaMode='audio'; await f.status();
    assert.equal(pupilCam.isDesired,false); assert.equal(staffCam.isDesired,false); assert.equal(screen.isDesired,false);
    assert.equal(pupilMic.isDesired,true); assert.equal(staffMic.isDesired,true);
    assert.ok(f.boards.some(Array.isArray));
});

test('the presenter uses bounded lossy packets only for current-page cues, never a queued retry',async()=>{
    const f=fixture(true); f.srv.phase='live'; f.srv.presenter={identity:'teacher-1',sid:'PA_teacher-1'};
    await f.time(); await f.time();
    const points=Array.from({length:20},(_,i)=>[10000,10000,1800-i*80]);
    f.publishCue('l',1,points);
    assert.equal(f.cuePackets.length,0,'a server presenter alone lacks the SFU grant');
    f.change('teacher-1',{...listener,canPublishData:true});
    let unblock; f.srv.cuePending=new Promise(resolve=>{unblock=resolve;});
    f.publishCue('l',1,points);
    assert.equal(f.cuePackets.length,1);
    const {packet,opts}=f.cuePackets[0];
    assert.deepEqual(opts,{reliable:false,topic:'baci.board.cue.v1'});
    assert.ok(packet.length<=512);
    assert.deepEqual(JSON.parse(packet),[f.srv.epoch,'PA_teacher-1',1,1,'l',points]);
    await f.advance(160); f.publishCue('c',1,[[2,3,0]]);
    assert.equal(f.cuePackets.length,1,'no queue while the lossy call is pending');
    unblock(); await new Promise(resolve=>setImmediate(resolve));
    f.publishCue('c',1,[[2,3,0]]); assert.equal(f.cuePackets.length,2);
    await f.advance(100); f.change('teacher-1',listener);
    f.publishCue('l',1,points); assert.equal(f.cuePackets.length,2);
    assert.ok(!f.requests.some(r=>r.action==='board-ink'),'cues cannot change durable ink');
});

test('cue gaps heal with the next trail, while reordered, oversized, off-page and non-presenter packets do nothing',async()=>{
    const f=fixture(false); f.srv.phase='live'; f.srv.presenter={identity:'teacher-1',sid:'PA_teacher-1'};
    await f.time(); await f.time();
    const presenter=f.room.remoteParticipants.get('teacher-1'), pupil=f.room.remoteParticipants.get('student-2');
    f.change(presenter.identity,{...listener,canPublishData:true});
    f.change(pupil.identity,{...listener,canPublishData:true}); // Even a surprising SFU grant is not authority.
    const topic='baci.board.cue.v1';
    function rx(seq,mode='l',p=presenter,{rev=1,sid=p.sid,epoch=f.srv.epoch,pts=[[seq,2,0]],kind=1,channel=topic}={}) {
        f.room.emit('DataReceived',new TextEncoder().encode(JSON.stringify([epoch,sid,rev,seq,mode,pts])),p,kind,channel);
    }
    const before=f.requests.length;
    rx(1); rx(3,'l',presenter,{pts:[[2,2,50],[3,2,0]]}); rx(2); rx(3);
    rx(4,'c',pupil); rx(4,'c',presenter,{sid:'PA_Previous'}); rx(4,'c',presenter,{epoch:'old'});
    rx(4,'l',presenter,{pts:[[1,2,0],[4,5,51]]}); rx(4,'c',presenter,{kind:0}); rx(4,'c',presenter,{channel:'other'});
    f.room.emit('DataReceived',new Uint8Array(513),presenter,1,topic);
    rx(4,'c');
    assert.deepEqual(f.cues,[['l',[[1,2,0]],'teacher-1'],['l',[[2,2,50],[3,2,0]],'teacher-1'],['c',[[4,2,0]],'teacher-1']]);
    assert.equal(f.requests.length,before,'ephemeral frames do not trigger an HTTP write or read');
    f.srv.boardRev=2; await f.status(); rx(5,'l'); rx(6,'l',presenter,{rev:2});
    assert.equal(f.cues.length,4);
    f.srv.presenter=null; await f.status(); rx(7,'l',presenter,{rev:2});
    assert.equal(f.cues.length,4,'handoff revokes the old sender even before its SFU grant disappears');
});

test('periodic board checkpoints ride existing sync/status while deltas continue through the same cursor', async()=>{
    const f=fixture(false); f.srv.phase='live'; f.srv.checkpoint=true;
    await f.time(); await f.time();
    await f.advance(11900);
    assert.ok(!f.requests.some(r=>r.checkpoint));
    await f.advance(5300); // a quiet board rides the status heartbeat past the 12 s snapshot mark
    const req=f.requests.find(r=>r.checkpoint===true);
    assert.ok(req); assert.equal(req.wire,1); assert.equal(req.board,1); assert.equal(req.ink,0);
});

test('a fresh live laser suppresses the duplicate fast HTTPS read, but fallback resumes after loss',async()=>{
    const f=fixture(false); f.srv.phase='live'; f.srv.presenter={identity:'teacher-1',sid:'PA_teacher-1'};
    await f.time(); await f.time();
    const person=f.room.remoteParticipants.get('teacher-1');
    f.change(person.identity,{...listener,canPublishData:true});
    f.room.emit('DataReceived',new TextEncoder().encode(JSON.stringify([f.srv.epoch,person.sid,1,1,'l',[[45,70,0]]])),
        person,1,'baci.board.cue.v1');
    f.srv.laser={by:person.identity,points:[[45,70,1800]]};
    f.visibility(false); await f.status();
    let before=f.requests.length;
    await f.advance(500);
    assert.equal(f.requests.length,before,'do not wake the fast HTTP reader for the mirrored trail');
    f.visibility(false); await f.status();
    before=f.requests.length;
    await f.advance(500);
    assert.ok(f.requests.slice(before).some(r=>r.action==='board-sync'),'no more fast datagrams, use the existing HTTPS readers');
});

const headTopic = 'baci.board.head.v1';
async function headFixture(staff = false, enabled = true) {
    const f=fixture(staff);
    Object.assign(f.srv,{phase:'live',presenter:{identity:'teacher-1',sid:'PA_teacher-1'},boardHead:0,boardNotice:enabled,write:staff});
    await f.time(); await f.time();
    f.change('teacher-1',{...listener,canPublishData:true});
    return f;
}
function rxHead(f, seq, {at=f.srv.epoch, rev=1, ink=0, view=0, flags=0, kind=1, sid, who='teacher-1'}={}) {
    const person = f.room.remoteParticipants.get(who);
    f.room.emit('DataReceived',new TextEncoder().encode(JSON.stringify([at,sid ?? person.sid,seq,rev,ink,view,flags])),person,kind,headTopic);
}
const readCount = f => f.requests.filter(r=>['status','board-sync'].includes(r.action)).length;

test('healthy board heads suppress idle reads, wake on a commit, and heal a lost final notice',async()=>{
    const f=await headFixture();
    const before=readCount(f);
    rxHead(f,1);
    await f.advance(1300);
    assert.equal(readCount(f),before,'a matching, authorized head backs off polling');
    rxHead(f,2,{ink:12});
    assert.equal(f.boards.at(-1)[0].head,0,'a peer packet is not authoritative');
    f.srv.boardHead=12;
    await f.advance(320);
    assert.equal(readCount(f),before+1);
    assert.equal(f.boards.at(-1)[0].head,12);
    f.srv.boardHead=23; // No notice at all: a short recovery read still sees the commit.
    await f.advance(2410);
    assert.equal(f.boards.at(-1)[0].head,23);
    const lost=readCount(f);
    await f.advance(1200);
    assert.ok(readCount(f)>lost,'a divergent HTTP head restores regular polling');
});

test('malformed, untrusted, old and reliable heads cannot create a fast poll or replace the page',async()=>{
    const f=await headFixture();
    rxHead(f,8);
    await f.advance(100);
    const before=readCount(f);
    f.change('student-2',{...listener,canPublishData:true});
    rxHead(f,9,{who:'student-2',rev:17});
    rxHead(f,9,{sid:'PA_Stale',rev:17});
    rxHead(f,9,{at:'other',rev:17});
    rxHead(f,9,{kind:0,rev:17});
    rxHead(f,9,{view:-1});
    rxHead(f,9,{flags:8});
    rxHead(f,7,{rev:17});
    rxHead(f,8,{rev:17});
    f.room.emit('DataReceived',new Uint8Array(257),f.room.remoteParticipants.get('teacher-1'),1,headTopic);
    await f.advance(1000);
    assert.equal(readCount(f),before);
    assert.equal(f.boards.at(-1)[0].rev,1);
    rxHead(f,9,{flags:2});
    f.srv.boardNotice=false; f.srv.write=true;
    await f.advance(300);
    assert.equal(f.boards.at(-1)[0].write,true,'a change hint prompts an authorized grant check');
    await f.advance(5300); // the writer fallback rides the coalesced status heartbeat
    assert.ok(readCount(f)>=before+2);
});

test('late page pixels wake HTTPS at the same page and ink head; a lost hint does not hide them',async()=>{
    for (const drop of [false,true]) {
        const f=await headFixture();
        Object.assign(f.srv,{pageWire:true,pageWaiting:true,boardHead:13});
        f.visibility(false); await f.status();
        assert.equal(f.boards.at(-1)[0].preview,null);
        const before=readCount(f);
        rxHead(f,1,{ink:13});
        await f.advance(100);
        const paper={id:'a'.repeat(32),width:100,height:60,bytes:2000,mime:'image/webp'};
        f.srv.preview=paper;
        if (!drop) rxHead(f,2,{ink:13,flags:4});
        assert.equal(f.boards.at(-1)[0].preview,null,'a data hint contains no pixels or new authority');
        await f.advance(drop?1800:325);
        assert.equal(readCount(f),before+1);
        const [board]=f.boards.at(-1);
        assert.deepEqual([board.rev,board.head,board.preview],[1,13,paper]);
        assert.equal(f.requests.at(-1).pageWire,1);
        await f.advance(100);
        rxHead(f,3,{ink:13,flags:4});
        await f.advance(325);
        assert.equal(readCount(f),before+1,'a duplicate readiness hint does not wake a reader that has the page');
    }
    const teacher=await headFixture(true);
    teacher.srv.writeReply={boardRev:1,previewReady:true};
    await teacher.boardSend('board-preview',{board:1,doc:'b'.repeat(32),page:2});
    assert.deepEqual(JSON.parse(teacher.cuePackets[0].packet),[teacher.srv.epoch,'PA_teacher-1',1,1,0,0,4]);
});

test('legacy, unfocused, multi-writer and unavailable data paths do not rely on head notices',async()=>{
    for (const mode of ['old-server','old-teacher','pen','sfu-revoked']) {
        const f=await headFixture(false,mode!=='old-server');
        if (mode==='pen') { f.srv.write=true; f.visibility(false); await f.status(); }
        if (mode==='sfu-revoked') { rxHead(f,1); f.change('teacher-1',listener); }
        else if (mode!=='old-teacher') rxHead(f,1);
        const before=readCount(f);
        await f.advance(6800); // hint-free fallback reads ride the coalesced status heartbeat
        assert.ok(readCount(f)>before,mode);
        f.visibility(true);
        const boardBefore=f.requests.filter(r=>r.action==='board-sync').length;
        rxHead(f,2,{rev:2}); await f.advance(1300);
        assert.equal(f.requests.filter(r=>r.action==='board-sync').length,boardBefore,'no hidden pulls');
    }
});

test('only acknowledged changes publish a head, with one coalesced send under backpressure',async()=>{
    const f=await headFixture(true);
    let unblock; f.srv.beforeWrite=()=>new Promise(resolve=>{unblock=resolve;});
    const first=f.boardSend('board-ink',{board:1,seq:1});
    assert.equal(f.cuePackets.length,0);
    let send; f.srv.cuePending=new Promise(resolve=>{send=resolve;});
    f.srv.writeReply={seq:1,ink:23}; unblock(); await first;
    assert.equal(f.cuePackets.length,1);
    assert.deepEqual(JSON.parse(f.cuePackets[0].packet),[f.srv.epoch,'PA_teacher-1',1,1,23,0,0]);
    f.srv.beforeWrite=null;
    f.srv.writeReply={seq:2,ink:40}; await f.boardSend('board-ink',{board:1,seq:2});
    f.srv.writeReply={seq:3,ink:55}; await f.boardSend('board-ink',{board:1,seq:3});
    assert.equal(f.cuePackets.length,1);
    send(); await new Promise(resolve=>setImmediate(resolve)); await f.advance(225);
    assert.equal(f.cuePackets.length,2);
    assert.deepEqual(JSON.parse(f.cuePackets[1].packet),[f.srv.epoch,'PA_teacher-1',2,1,55,0,0]);
    f.srv.fault=input=>input.action==='board-ink' ? 409 : null;
    await assert.rejects(f.boardSend('board-ink',{board:1,seq:4}));
    await f.advance(320);
    assert.equal(f.cuePackets.length,2,'a failed write cannot announce an uncommitted change');
});

test('repeated school failures back off, keep waiting feedback visible and stop on lost session',async()=>{
    const f=fixture(false);
    f.srv.phase='live';
    f.srv.fault = input=>input.action==='status' ? 503 : 0;
    await f.advance(80000);
    assert.ok(f.requests.length>=6 && f.requests.length<=10, `${f.requests.length} requests over 80 simulated seconds`);
    assert.ok(f.requests.every(r=>r.action==='status' && !r.sid));
    assert.equal(f.elements.waiting.dataset.wait,'yes');
    f.srv.fault=()=>401;
    await f.status();
    assert.equal(f.elements.waiting.dataset.wait,'no');
    const before=f.requests.length;
    await f.advance(60000);
    assert.equal(f.requests.length,before);
});

test('video economy suppresses camera subscriptions, not Opus or admission, without new HTTP calls',async()=>{
    const f=fixture(false,0,{network:{saveData:true},permissions:id=>id==='teacher-1' ? {canPublish:true,canPublishSources:[1,2]} : listener});
    f.srv.phase='live'; await f.time(); await f.time();
    const host=f.room.remoteParticipants.get('teacher-1');
    const video=f.remoteTrack(host,'camera',{kind:'video',source:'camera',attach(){},detach(){}});
    const audio=f.remoteTrack(host,'microphone',{kind:'audio',source:'microphone',attach:()=>new Element('audio'),detach:()=>[]},'audio');
    assert.equal(f.elements['audio-only'].checked,true);
    assert.equal(video.isDesired,false);
    assert.equal(audio.isDesired,true);
    const requests=f.requests.length;
    f.elements['audio-only'].checked=false; f.elements['audio-only'].handlers.change();
    assert.equal(video.isDesired,true);
    f.elements['audio-only'].checked=true; f.elements['audio-only'].handlers.change();
    assert.equal(video.isDesired,false);
    assert.equal(audio.isDesired,true);
    assert.equal(f.requests.length,requests);
});

test('a stuck media attempt has a deadline and keeps the waiting status concise',async()=>{
    const f=fixture(false);
    f.srv.phase='live';
    f.srv.onConnect=room=>{ room.emit('SignalConnected'); return new Promise(()=>{}); };
    await f.advance(1000);
    assert.equal(f.elements['wait-message'].textContent,'در حال اتصال به کلاس');
    assert.equal(f.elements.waiting.dataset.wait,'yes');
    await f.advance(96000);
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,3);
    assert.equal(f.room.state,'disconnected');
    assert.equal(f.elements['wait-message'].textContent,'در حال اتصال به کلاس');
    assert.doesNotMatch(f.elements['wait-message'].textContent,/RTC-|fixture|access_token/);
    await f.advance(75000);
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,4,'one slow retry and then no new transports');
    assert.equal(f.elements.waiting.dataset.wait,'no');
    assert.equal(f.elements.join.hidden,false,'a bounded retry remains user-controlled');
    assert.ok(!f.requests.some(r=>r.action==='status' && r.sid),'a peer that never connected does not heartbeat a SID');
});

test('the waiting page checks permitted devices without publishing tracks or exposing class content before admission',async()=>{
    const f=fixture(false);
    await f.time();
    assert.deepEqual(f.deviceChecks.map(({audio,video})=>[audio,video]),[[true,true]]);
    assert.deepEqual(f.elements['device-microphone'].dataset,{state:'ready'});
    assert.deepEqual(f.elements['device-camera'].dataset,{state:'ready'});
    assert.equal(f.elements['device-microphone-label'].textContent,'میکروفون «Fixture microphone»: آماده');
    assert.equal(f.elements['device-camera-label'].textContent,'دوربین «Fixture camera»: آماده');
    assert.ok(f.deviceTracks.length>=2 && f.deviceTracks.every(track=>track.readyState==='ended'), 'probe tracks are stopped immediately');
    assert.equal(f.cameraAttempts,0,'the readiness check does not create or publish a room camera');
    assert.equal(f.room,undefined);
    assert.equal(f.requests.some(r=>r.action==='ticket'),false);

    const noCamera=fixture(false,0,{cameraCheck:false});
    await noCamera.time();
    assert.deepEqual(noCamera.deviceChecks.map(({audio,video})=>[audio,video]),[[true,true]],
        'both pupil devices are checked even when the classroom camera feature is off');
    assert.equal(noCamera.elements['device-camera'].dataset.state,'ready');
    assert.equal(noCamera.elements['device-microphone'].dataset.state,'ready');

    const blockedMic=fixture(false,0,{combinedDeviceError:'NotAllowedError',microphoneError:'NotAllowedError'});
    await blockedMic.time();
    assert.equal(blockedMic.elements['device-microphone'].dataset.state,'error');
    assert.equal(blockedMic.elements['device-microphone-label'].textContent,'میکروفون «نامشخص»: اجازهٔ دسترسی داده نشده');
    assert.equal(blockedMic.elements['device-camera'].dataset.state,'ready',
        'a combined permission failure is identified per device instead of marking both unavailable');
    assert.equal(blockedMic.elements['device-camera-label'].textContent,'دوربین «Fixture camera»: آماده');
    assert.ok(blockedMic.deviceTracks.every(track=>track.readyState==='ended'));

    const missingDevices=fixture(false,0,{combinedDeviceError:'NotFoundError',cameraError:'NotFoundError'});
    await missingDevices.time();
    assert.deepEqual(missingDevices.deviceChecks.map(({audio,video})=>[audio,video]),[[true,true],[true,false],[false,true]]);
    assert.equal(missingDevices.elements['device-microphone'].dataset.state,'ready');
    assert.equal(missingDevices.elements['device-camera'].dataset.state,'error');
    assert.ok(missingDevices.deviceTracks.every(track=>track.readyState==='ended'));

    f.srv.phase='live';
    f.srv.onConnect=()=>{throw Error('blocked access_token=disposable')};
    await f.advance(17000);
    assert.equal(f.elements['live-panel'].hidden,true);
    assert.equal(f.elements['waiting'].hidden,false);
    assert.equal(f.elements['other-browser'].hidden,true,'a network/media outage is not mislabeled as a browser compatibility failure');
    assert.doesNotMatch(f.elements['wait-message'].textContent,/disposable|access_token|RTC-|https:\/\//);
    assert.ok(!f.requests.some(r=>r.action==='status' && r.sid),'a non-admitted connection never sends a SID heartbeat');
    assert.equal(f.deviceChecks.length,1,'device permission checks are bounded to one pass');
    assert.ok(f.requests.every(r=>['status','ticket','leave'].includes(r.action)), 'no lesson snapshot or content is fetched while waiting');
    f.srv.onConnect=null;
    f.networkEvent('online');
    await f.advance(2100);
    assert.equal(f.elements['live-panel'].hidden,false);
    assert.equal(f.elements['waiting'].hidden,true);
});

test('explicit media or school denials use short messages and do not retry, even on a new online event', async()=>{
    for (const [error,status,message] of [
        [null,302,'نشست مدرسه منقضی شده است'],[null,403,'دسترسی به کلاس تأیید نشد'],
        [Object.assign(Error('do not disclose bearer example'),{name:'ConnectionError',status:403,reason:0,reasonName:'ServerUnreachable'}),null,'ورود به کلاس پذیرفته نشد'],
    ]) {
        const f=fixture(false); f.srv.phase='live';
        if (status) f.srv.fault=req=>req.action === 'ticket' ? status : 0;
        else f.srv.onConnect=()=>{throw error};
        await f.advance(6500);
        assert.equal(f.elements['wait-message'].textContent,message);
        assert.doesNotMatch(f.elements['wait-message'].textContent,/bearer|example|https:\/\//);
        assert.equal(f.elements.join.hidden,true);
        f.networkEvent('online'); await f.advance(66000);
        assert.equal(f.requests.filter(r=>r.action==='ticket').length,1,message);
    }
});

test('blocked RTC capability prevents entry tickets and offers a supported-browser link',async()=>{
    const f=fixture(false); f.srv.phase='live'; f.srv.browserSupported=false;
    await f.advance(5000);
    assert.equal(f.elements['wait-message'].textContent,'این مرورگر با کلاس سازگار نیست');
    assert.equal(f.elements['other-browser'].hidden,false);
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,0);
    assert.equal(f.room,undefined);
});

test('stalled signaling errors keep a short status and a bounded manual retry',async()=>{
    for (const suffix of ['has timed out (signal)','while waiting for the first message']) {
        const f=fixture(false); f.srv.phase='live';
        f.srv.onConnect=()=>{throw Object.assign(Error('fixture '+suffix),{name:'ConnectionError',reason:5});};
        await f.advance(2000);
        assert.equal(f.elements['wait-message'].textContent,'در حال اتصال به کلاس');
        assert.equal(f.elements.join.hidden,false);
        assert.equal(f.elements['other-browser'].hidden,true);
        assert.doesNotMatch(f.elements['wait-message'].textContent,/fixture|RTC-|https:\/\//);
    }
});

test('a failed school-to-SFU sample suspends admission but a quick recovery keeps the exact room',async()=>{
    for (const staff of [false,true]) {
        const f=fixture(staff); f.srv.phase='live'; f.srv.slot=11;
        await f.advance(2800);
        assert.equal(f.elements['live-panel'].hidden,false);
        const room=f.room;
        f.srv.ready=false; f.srv.phase='paused';
        await f.status();
        assert.equal(f.elements['wait-message'].textContent,'در حال اتصال به کلاس');
        assert.equal(f.elements['live-panel'].hidden,true);
        assert.equal(room.state,'connected');
        f.srv.ready=true; f.srv.phase='live';
        await f.status();
        assert.equal(f.room,room);
        assert.equal(f.elements['live-panel'].hidden,false);
        assert.equal(f.requests.filter(r=>r.action==='ticket').length,1);
        assert.ok(!f.requests.some(r=>r.action==='leave'));
    }
});

test('a media connection that never gets authoritative admission stays in the waiting state',async()=>{
    const f=fixture(false); f.srv.phase='live'; f.srv.holdAdmission=true;
    await f.advance(8000);
    const room=f.room;
    assert.equal(room.state,'connected');
    assert.equal(f.elements.waiting.hidden,false);
    assert.equal(f.elements['live-panel'].hidden,true);
    // No attempt may reuse the account while the old transport is still tearing down.
    let closeOld;
    f.srv.beforeDisconnect=()=>new Promise(resolve=>{closeOld=resolve;});
    await f.advance(37000);
    assert.equal(f.elements['wait-message'].textContent,'در حال اتصال به کلاس');
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,1);
    f.srv.beforeDisconnect=null; closeOld(); f.srv.holdAdmission=false;
    await new Promise(resolve=>setImmediate(resolve));
    await f.advance(2700);
    assert.notEqual(f.room,room);
    assert.equal(f.elements['live-panel'].hidden,false);
});

test('a duplicate account does not get into a takeover loop and audio playback has its own action',async()=>{
    const f=fixture(false); f.srv.phase='live';
    f.srv.onConnect=room=>{room.canPlaybackAudio=false;};
    f.srv.onStartAudio=room=>{room.canPlaybackAudio=true;};
    await f.advance(2800);
    assert.equal(f.elements['play-class-audio'].hidden,false);
    await f.elements['play-class-audio'].click();
    assert.equal(f.elements['play-class-audio'].hidden,true);
    f.room.emit('Disconnected',2);
    f.networkEvent('online'); await f.advance(25000);
    assert.equal(f.elements['wait-message'].textContent,'این حساب در دستگاه دیگری باز است');
    assert.doesNotMatch(f.elements['wait-message'].textContent,/fixture|token|https:\/\//);
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,1);
    assert.equal(f.elements.join.hidden,false);
});

test('a pupil page keeps the class when the server reports an outage, not a pause',async()=>{
    const f=fixture(false); f.srv.phase='live'; f.srv.joinable=true;
    await f.advance(2800);
    assert.equal(f.elements['live-panel'].hidden,false);
    const room=f.room;
    // The teacher's link dies but the bell stays live and joinable: the server says so, and the
    // page must obey it instead of inventing a wait. A busy tab is the awkward case - it polls
    // lazily - so several slow ticks run here.
    f.srv.outage={age:8,graceLeft:292,abandonLeft:892,boardLeft:1192};
    for (let s=0;s<6;s++) { await f.advance(13000); f.srv.phase='live'; f.srv.joinable=true; }
    assert.equal(f.elements['live-panel'].hidden,false,'the pupil keeps the class in front of them');
    assert.equal(f.elements.waiting.dataset.wait,'no');
    assert.equal(f.room,room,'the pupil is not reconnected or thrown to the waiting page');
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,1);
});

test('a brief admission hiccup does not tear the transport down',async()=>{
    const f=fixture(false); f.srv.phase='live'; f.srv.ready=true; f.srv.joinable=true;
    await f.advance(2800);
    assert.equal(f.elements['live-panel'].hidden,false);
    const room=f.room;
    // Admission stops matching for twenty seconds - a teacher link drop, or a slow school reply.
    // Tearing the transport down for that costs a full reconnect and drops the pupil back to the
    // lobby, which is what the field reported on a thin line.
    f.srv.holdAdmission=true;
    await f.advance(20000);
    f.srv.holdAdmission=false;
    await f.advance(4000);
    assert.equal(f.room,room,'the same media transport is kept');
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,1,'no reconnect was needed');
    assert.equal(f.requests.filter(r=>r.action==='leave').length,0,'no leave is sent');
    assert.equal(f.elements['live-panel'].hidden,false);
    // A sustained mismatch still recovers, so a genuinely stale admission cannot linger.
    f.srv.holdAdmission=true;
    await f.advance(70000);
    assert.ok(f.requests.filter(r=>r.action==='ticket').length>1,'a lasting mismatch still triggers a fresh entry');
});

test('portal wait distinguishes status failure from ordinary connection',async()=>{
    const f=fixture(true);
    f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.fault=input=>input.action==='status' ? 503 : 0;
    await f.advance(1000);
    assert.match(f.elements['wait-message'].textContent,/PORTAL-STATUS 503/);
});

test('portal shows the media stage while waiting for a real peer connection',async()=>{
    const f=fixture(false);
    f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live';
    f.srv.onConnect=room=>{ room.emit('SignalConnected'); return new Promise(()=>{}); };
    await f.advance(1000);
    assert.equal(f.elements.classroom.dataset.entryStep,'media');
});

test('portal staff briefly losing signal keep one transport but need a fresh pulse for access',async()=>{
    const f=fixture(true);
    f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live';
    await f.advance(1400);
    const same=f.room;
    assert.equal(f.elements['live-panel'].hidden,false);
    same.state='reconnecting'; same.emit('ConnectionStateChanged'); same.emit('Reconnecting');
    assert.equal(f.elements['live-panel'].hidden,false);
    assert.equal(f.elements['live-panel'].inert,true);
    assert.equal(f.elements.waiting.hidden,true);
    assert.ok(!f.requests.some(r=>r.action==='leave'));
    await f.advance(300);
    same.state='connected'; same.emit('Reconnected');
    await f.advance(1000);
    assert.equal(f.room,same);
    assert.equal(f.elements['live-panel'].inert,false);
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,1);
    assert.equal(f.elements['live-panel'].hidden,false);
});

test('a browser failure processing a valid status is not reported as unreachable school',async()=>{
    const f=fixture(true,0,{onBoard(){throw new Error('fixture rendering fault');}});
    f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live';
    await f.advance(1000);
    assert.match(f.elements['wait-message'].textContent,/ROOM-UI/);
});

test('portal camera toggles reuse publication and stop hardware without leaving or muting speech',async()=>{
    const f=fixture(true); f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live'; await f.advance(1400);
    const room=f.room, local=room.localParticipant;
    f.change(local.identity,{canPublish:true,canPublishSources:[1,2]});
    await f.elements.microphone.click();
    const first=f.rawVideo(); f.srv.capture=f.stream(first);
    await f.elements.camera.click();
    const track=local.getTrackPublication('camera').track;
    track.mute=async()=>{local.isCameraEnabled=false;};
    track.replaceTrack=async raw=>{track.mediaStreamTrack=raw;};
    track.unmute=async()=>{local.isCameraEnabled=true;};
    await f.elements.camera.click();
    assert.equal(first.readyState,'ended'); assert.equal(local.isMicrophoneEnabled,true);
    f.srv.capture=f.stream(f.rawVideo()); await f.elements.camera.click();
    assert.equal(local.isCameraEnabled,true); assert.equal(f.publications.length,1);
    await f.elements.microphone.click(); assert.equal(local.isCameraEnabled,true);
    assert.equal(f.room,room); assert.equal(f.requests.some(r=>r.action==='leave'),false);
});

test('screen audio follows presenter lease and stops independently of the microphone',async()=>{
    const f=fixture(true); f.srv.phase='live'; f.srv.screenEnabled=true; f.srv.shareSound=true;
    await f.advance(1400); f.change('teacher-1',mic); await f.elements.microphone.click();
    const button=f.elements['screen-toggle']; await button.click(); await button.click();
    assert.equal(f.captures[0].audio,true);
    assert.deepEqual(f.publications.map(p=>p.opts.source),['screen_share','screen_share_audio']);
    await button.click(); assert.equal(f.publications[1].track.mediaStreamTrack.readyState,'ended');
    assert.equal(f.room.localParticipant.isMicrophoneEnabled,true);
});

test('screen sound is received only from the authorized presentation SID, even without mic',async()=>{
    const f=fixture(false); f.srv.phase='live'; await f.time(); await f.time();
    const p=f.room.remoteParticipants.get('teacher-1');
    f.change(p.identity,{canPublish:true,canPublishSources:[3,4]});
    const audio={kind:'audio',source:'screen_share_audio',attach:()=>new Element('audio'),detach(){return []}};
    const pub=f.remoteTrack(p,audio.source,audio,'audio');
    assert.equal(pub.isDesired,false);
    f.srv.screen={identity:p.identity,sid:p.sid}; await f.status();
    assert.equal(pub.isDesired,true); assert.equal(f.elements['audio-tracks'].children.length,1);
    f.srv.screen={identity:p.identity,sid:'PA_other'}; await f.status();
    assert.equal(pub.isDesired,false);
});

test('portal retains admitted transport across a burst of failed heartbeats',async()=>{
    const f=fixture(false); f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live'; await f.advance(2500);
    const room=f.room;
    f.srv.fault=input=>input.action==='status'?503:0;
    await f.advance(16000);
    assert.equal(f.elements['live-panel'].inert,true);
    assert.equal(f.elements['live-panel'].hidden,false);
    assert.equal(room.state,'connected');
    f.srv.fault=null; await f.advance(20000);
    assert.equal(f.room,room); assert.equal(f.elements['live-panel'].hidden,false);
    assert.equal(f.requests.filter(r=>r.action==='ticket').length,1);
});

for (const staff of [true,false]) test(`portal signal-only interruption preserves media, board and SID for ${staff?'staff':'student'}`,async()=>{
    const f=fixture(staff); f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live'; await f.advance(2500);
    const room=f.room, person=room.localParticipant;
    f.change(person.identity,{canPublish:true,canPublishSources:[1,2]});
    await f.elements.microphone.click(); await f.elements.camera.click();
    const track=person.getTrackPublication('camera').track;
    const start=f.requests.length, resets=f.boards.filter(x=>x==='reset').length;
    room.state='signalReconnecting'; room.emit('ConnectionStateChanged');
    assert.equal(f.elements['live-panel'].hidden,false);
    room.emit('SignalReconnecting'); await f.advance(16000);
    assert.equal(f.elements['live-panel'].hidden,false);
    assert.equal(person.isMicrophoneEnabled,true); assert.equal(person.getTrackPublication('camera').track,track);
    assert.equal(f.boards.filter(x=>x==='reset').length,resets);
    assert.ok(f.requests.slice(start).some(x=>x.action==='status' && x.sid===person.sid));
    room.state='connected'; room.emit('ConnectionStateChanged'); room.emit('Reconnected'); await f.advance(1500);
    assert.equal(f.room,room); assert.equal(f.requests.filter(x=>x.action==='ticket').length,1);
    assert.ok(!f.requests.some(x=>x.action==='leave'));
});

test('portal separates a truncated success from a real gateway failure',async()=>{
    for (const [fault,code] of [['truncated',/PORTAL-INCOMPLETE/],[502,/PORTAL-GATEWAY 502/]]) {
        const f=fixture(false); f.elements.classroom.dataset.api='/?app=room&route=api';
        f.srv.fault=({action})=>action==='status'?fault:0;
        await f.advance(500); assert.match(f.elements['wait-message'].textContent,code);
    }
});

test('slow portal readmission prioritizes a compact pulse then catches up without another ticket',async()=>{
    const f=fixture(false,0,{network:{effectiveType:'2g'}}); f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live'; await f.advance(3000);
    const room=f.room, start=f.requests.length;
    let failed=false;
    f.srv.fault=({action})=>{if (!failed && action==='status'){failed=true;return 502;}};
    await f.advance(12000);
    const reads=f.requests.slice(start).filter(x=>x.action==='status');
    assert.ok(reads[1].pulseOnly && reads[1].slowLink && reads[1].sid===room.localParticipant.sid);
    assert.ok(reads.length>=3 && !reads[2].pulseOnly); assert.equal(f.room,room);
    assert.equal(f.elements['live-panel'].inert,false);
});

test('portal rechecks status after a ticket conflict and joins the fresh epoch without another ticket request',async()=>{
    const f=fixture(false); f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live'; f.srv.fault=input=>{
        if(input.action==='ticket') { f.srv.epoch='epoch-B'; f.srv.inlineTicket=true; return 409; }
    };
    await f.advance(6000);
    assert.equal(f.requests.filter(x=>x.action==='ticket').length,1);
    assert.ok(f.requests.some(x=>x.action==='status' && x.epoch==='epoch-B' && x.sid));
    assert.equal(f.elements['live-panel'].hidden,false);
});

test('portal can join directly from the authorized status and does not request tokens on admitted pulses',async()=>{
    const f=fixture(false); f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live'; f.srv.inlineTicket=true;
    await f.advance(8000);
    assert.equal(f.requests.filter(x=>x.action==='ticket').length,0);
    assert.ok(f.requests.some(x=>x.wantTicket)); assert.ok(!f.requests.some(x=>x.sid && x.wantTicket));
    assert.equal(f.elements['live-panel'].hidden,false);
});

test('portal presenter resumes live sources after ICE loss, mixing tab and voice once for recorder',async()=>{
    const mix=new Set(), f=fixture(true,0,{mix});
    f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live'; f.srv.screenEnabled=true; f.srv.shareSound=true;
    await f.advance(2000);
    const room=f.room, person=room.localParticipant;
    f.change(person.identity,{canPublish:true,canPublishSources:[1,2]});
    await f.elements.microphone.click(); await f.elements.camera.click();
    const screen=f.elements['screen-toggle']; await screen.click(); await screen.click();
    assert.equal(mix.size,2); assert.equal(f.publications.filter(x=>x.opts.source==='microphone').length,1);
    assert.ok(!f.publications.some(x=>x.opts.source==='screen_share_audio'));
    room.state='reconnecting'; room.emit('ConnectionStateChanged'); room.emit('Reconnecting');
    await f.advance(2000); assert.equal(mix.size,0);
    room.state='connected'; room.emit('Reconnected'); await f.advance(5000);
    assert.equal(mix.size,2); assert.equal(f.cameraAttempts,1); assert.equal(f.captures.length,1);
    assert.equal(f.elements.camera['aria-pressed'],'true'); assert.equal(screen['aria-pressed'],'true');
    await f.elements.microphone.click(); assert.equal(mix.size,1);
    await screen.click(); assert.equal(mix.size,0);
});

test('portal recovers a screen-only presentation under a fresh SID without opening microphone or picker',async()=>{
    const mix=new Set(), f=fixture(true,0,{mix});
    f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live'; f.srv.screenEnabled=true; f.srv.shareSound=true;
    await f.advance(2000); const room=f.room;
    f.change('teacher-1',mic);
    const button=f.elements['screen-toggle']; await button.click(); await button.click();
    assert.equal(mix.size,1); assert.equal(f.elements.microphone['aria-pressed'],'false');
    room.state='reconnecting'; room.emit('Reconnecting'); await f.advance(500);
    room.localParticipant.sid='PA_rejoined'; f.srv.screen=null; f.change('teacher-1',mic);
    room.state='connected'; room.emit('Reconnected'); await f.advance(6000);
    assert.equal(f.srv.screen?.sid,'PA_rejoined'); assert.equal(f.captures.length,1);
    assert.equal(button['aria-pressed'],'true'); assert.equal(mix.size,1);
    assert.equal(f.elements.microphone['aria-pressed'],'false');
});

test('portal never restores media into a different lesson',async()=>{
    const mix=new Set(), f=fixture(true,0,{mix});
    f.elements.classroom.dataset.api='/?app=room&route=api'; f.srv.phase='live';
    await f.advance(2000); const room=f.room;
    f.change('teacher-1',{canPublish:true,canPublishSources:[1,2]});
    await f.elements.microphone.click(); await f.elements.camera.click();
    room.state='reconnecting'; room.emit('Reconnecting');
    f.srv.lesson='new-bell'; f.srv.epoch='next'; await f.advance(5000);
    f.change('teacher-1',{canPublish:true,canPublishSources:[1,2]}); await f.advance(5000);
    assert.equal(mix.size,0); assert.equal(f.publications.filter(p=>p.opts.source==='camera').length,1);
});

test('portal uses local connection quality to reduce video and restores after a stable interval',async()=>{
    const f=fixture(false); f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live'; await f.advance(3000);
    const room=f.room, host=room.remoteParticipants.get('teacher-1'), local=room.localParticipant;
    f.change(host.identity,camera);
    const cam=f.remoteTrack(host,'camera',f.fixtureVideo()), layers=[];
    cam.setVideoQuality=q=>layers.push(q);
    const quality=q=>{local.connectionQuality=q;room.emit('ConnectionQualityChanged',q,local);};
    quality('poor'); quality('good'); await f.advance(5000);
    assert.deepEqual(layers,[0]); await f.advance(18000);
    assert.deepEqual(layers,[0,2]); assert.equal(cam.isDesired,true);
});

test('portal invalidation hints coalesce and never substitute for authenticated reads',async()=>{
    const f=fixture(false); f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live'; await f.advance(3000); const room=f.room, host=room.remoteParticipants.get('teacher-1');
    await f.status();const start=f.requests.length;
    const hint=()=>room.emit('DataReceived',new Uint8Array([1]),host,0,'baci.invalidate.1');
    hint();await f.advance(600);assert.equal(f.requests.length,start);
    host.permissions={canPublishData:true};for(let i=0;i<100;i++)hint();
    await f.advance(700);assert.deepEqual(f.requests.slice(start).map(r=>r.action),['status']);
});

test('quiet portal class stays below 1400 status reads per 31 users in five virtual minutes',async()=>{
    let count=0,bytes=0,acks=0;
    for(let i=0;i<31;i++) {
        const f=fixture(i===0); f.elements.classroom.dataset.api='/?app=room&route=api';
        f.srv.phase='live';f.srv.checkpoint=true;await f.advance(3000);const start=f.requests.length;
        f.srv.events=true;await f.advance(300000);acks+=f.srv.acks||0;
        for(const r of f.requests.slice(start)) if(r.action==='status') {
            count++;bytes+=Buffer.byteLength(JSON.stringify(r));assert.ok(r.sid);
        }
    }
    console.log({count,bytes,acks});assert.ok(acks>450);assert.ok(count>1100 && count<1400);
});

for(const effectiveType of ['4g','2g']) test('portal large VP8 camera layer policy on '+effectiveType,async()=>{
    const f=fixture(true,0,{largeCamera:true,network:{effectiveType}});
    f.elements.classroom.dataset.api='/?app=room&route=api';
    Object.assign(f.srv,{phase:'live',qualityEnabled:true,levels:{teacherCamera:'high',teacherScreen:'low'}});
    await f.advance(3000);f.room.localParticipant.connectionQuality='excellent';
    f.change('teacher-1',camera);await f.elements.camera.click();
    const opts=f.publications[0].opts;
    assert.equal(opts.simulcast,effectiveType==='4g');
    if(opts.simulcast) assert.equal(opts.videoSimulcastLayers[0].bitrate,25000);
});

test('server events bypass quiet leases and a revoked admission is never cached',async()=>{
    const f=fixture(false);f.elements.classroom.dataset.api='/?app=room&route=api';
    Object.assign(f.srv,{phase:'live',events:true});await f.advance(35000);
    assert.ok(f.srv.acks);const start=f.requests.length;
    f.srv.boardRev=7;
    f.room.emit('DataReceived',new Uint8Array([1]),undefined,0,'baci.invalidate.1');
    await f.advance(800);assert.ok(f.requests.length>start);assert.equal(f.requests.at(-1).leaseRev,undefined);
    assert.equal(f.position.rev,7);
    f.srv.holdAdmission=true;await f.advance(9000);assert.equal(f.elements['chat-text'].disabled,true);
});

test('portal roster bursts only wake visible rosters and staff; compact cursor survives a missed cue',async()=>{
    for(const staff of [false,true]) {
        const f=fixture(staff); f.elements.classroom.dataset.api='/?app=room&route=api';
        Object.assign(f.srv,{phase:'live',events:true,checkpoint:true});
        await f.advance(30000);await f.status();const before=f.requests.length;
        for(let n=0;n<40;n++) f.room.emit('ParticipantConnected');
        await f.advance(800);assert.equal(f.requests.length-before,staff?1:0);
        if(staff) continue;
        f.srv.boardRev=9;await f.status();
        const read=f.requests.at(-1);
        assert.equal(read.viewWire,2);assert.equal(read.board,1);assert.equal(read.compact,undefined);
        assert.equal(f.position.rev,9);
        await f.elements['toggle-people'].click();await f.advance(500);
        const opened=f.requests.length;
        f.room.emit('ParticipantConnected');await f.advance(800);
        assert.equal(f.requests.length,opened+1);assert.equal(f.requests.at(-1).people,true);
    }
});

test('portal uses the thumbnail layer, upgrades only the enlarged camera and never resubscribes',async()=>{
    const f=fixture(false);f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live';await f.advance(3000);
    const host=f.room.remoteParticipants.get('teacher-1');f.change(host.identity,camera);
    const pub=f.remoteTrack(host,'camera',f.fixtureVideo()), layers=[];
    pub.simulcasted=true;pub.setVideoQuality=q=>layers.push(q);
    const before=f.subscriptions.length;
    await f.status();await f.elements['camera-strip'].children[0].children[0].click();
    f.elements['camera-preview'].close();
    assert.deepEqual(layers,[0,2,0]);assert.equal(f.subscriptions.length,before);
});

test('offscreen remote tiles pause at the SFU; preview and scroll resume without touching audio',async()=>{
    let notify;const observed=new Set();
    const f=fixture(false,0,{observer:class {
        constructor(fn){notify=fn;}
        observe(node){observed.add(node);}
        unobserve(node){observed.delete(node);}
    }});
    f.elements.classroom.dataset.api='/?app=room&route=api';f.srv.phase='live';await f.advance(3000);
    const host=f.room.remoteParticipants.get('teacher-1');f.change(host.identity,{canPublish:true,canPublishSources:[1,2]});
    const cam=f.remoteTrack(host,'camera',f.fixtureVideo()), switches=[];
    const voice=f.remoteTrack(host,'microphone',{kind:'audio',source:'microphone',attach:()=>new Element('audio'),detach:()=>[]},'audio');
    voice.setEnabled=()=>assert.fail('never pause audio');cam.setEnabled=value=>switches.push(value);
    const button=f.elements['camera-strip'].children[0].children[0],target=button.children[0];
    assert.ok(observed.has(target));
    notify([{target,isIntersecting:false}]);await f.status();
    assert.deepEqual(switches,[false]);await button.click();f.elements['camera-preview'].close();
    notify([{target,isIntersecting:true}]);assert.deepEqual(switches,[false,true,false,true]);
    assert.ok(voice.isDesired);f.change(host.identity,listener);assert.equal(observed.size,0);
});

test('poor link keeps presentation ahead of camera and restores camera after recovery',async()=>{
    const f=fixture(false);f.elements.classroom.dataset.api='/?app=room&route=api';
    f.srv.phase='live';await f.advance(3000);
    const host=f.room.remoteParticipants.get('teacher-1'),local=f.room.localParticipant;
    f.change(host.identity,{canPublish:true,canPublishSources:[1,2,3]});
    const cam=f.remoteTrack(host,'camera',f.fixtureVideo()),changes=[];
    const screen=f.remoteTrack(host,'screen_share',f.fixtureVideo('screen_share'));
    f.srv.screen={identity:host.identity,sid:host.sid};await f.status();
    cam.setEnabled=v=>changes.push(v);screen.setEnabled=()=>assert.fail('visible screen has priority');
    const quality=q=>{local.connectionQuality=q;f.room.emit('ConnectionQualityChanged',q,local);};
    quality('poor');quality('good');assert.deepEqual(changes,[false]);await f.advance(23000);
    assert.deepEqual(changes,[false,true]);assert.ok(screen.isDesired);
});

test('a pending room event shares a full roster read but a newer event is not lost',async()=>{
    const f=fixture(false);f.elements.classroom.dataset.api='/?app=room&route=api';
    Object.assign(f.srv,{phase:'live',events:true});await f.advance(3000);
    const hint=()=>f.room.emit('DataReceived',new Uint8Array([1]),undefined,0,'baci.invalidate.1');
    const start=f.requests.length;hint();await f.elements['toggle-people'].click();await f.advance(700);
    assert.equal(f.requests.length,start+1);assert.equal(f.requests.at(-1).people,true);
    f.srv.beforeStatus=()=>{f.srv.beforeStatus=null;hint();};
    await f.elements['toggle-people'].click();await f.elements['toggle-people'].click();await f.advance(800);
    assert.equal(f.requests.length,start+3);
});

test('negotiated room presence reduces quiet listener reads and wakes on server changes',async()=>{
    const f=fixture(false);f.elements.classroom.dataset.api='/?app=room&route=api';
    Object.assign(f.srv,{phase:'live',events:true,roomWire:true,checkpoint:true});
    await f.advance(3000);const start=f.requests.length;await f.advance(300000);
    const reads=f.requests.slice(start).filter(r=>r.action==='status');
    assert.ok(reads.length>=15 && reads.length<=20, String(reads.length));
    await f.status(); const before=f.requests.length;f.srv.boardRev=8;
    f.room.emit('DataReceived',new Uint8Array([1]),undefined,0,'baci.invalidate.1');
    await f.advance(800);assert.equal(f.requests.length,before+1);assert.equal(f.position.rev,8);
    f.change('student-1',mic);await f.advance(3000);
    const enabled=f.requests.length;await f.advance(8500);assert.ok(f.requests.length>enabled);
});
