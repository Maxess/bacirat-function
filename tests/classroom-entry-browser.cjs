// The exact packaged classroom page/assets, a test-only school, and real Chromium.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const {createHash} = require('node:crypto');
const {setTimeout:delay} = require('node:timers/promises');
const {packaged, serveBrowser, send, skip} = require('./fixtures/classroom-browser.cjs');
const hasAttachments = process.platform !== 'win32';
async function waitForMessage(page, message, timeout=10_000) {
    await page.waitForFunction(expected => document.querySelector('#wait-message')?.textContent === expected, message, {timeout});
}
const file = {route:'content',lesson:'a'.repeat(32),epoch:'e'.repeat(24),doc:'b'.repeat(32),sid:'PA_Student'};

test('the compact waiting room replaces legacy light links while private lesson files stay scoped', {skip,timeout:65_000}, t=>{
    const fixture=packaged(t);
    const page=fixture.entryRequest();
    assert.equal(page.status,200);
    assert.match(page.body,/id="waiting"/);
    assert.match(page.body,/id="device-microphone"/);
    assert.match(page.body,/id="device-camera"/);
    assert.match(page.body,/id="other-browser"/);
    assert.doesNotMatch(page.body,/entry-lite|entry-details|class="lite-link"|نمای سبک درس/);

    for (const query of [{view:'lite'},{view:'lite',format:'json'}]) {
        const oldLink=fixture.entryRequest({query});
        assert.equal(oldLink.status,303,'old lesson links redirect to the canonical full classroom');
        assert.equal(oldLink.body,'','the old JSON endpoint is not served from the classroom page');
    }
    assert.equal(fixture.entryRequest({query:{...file,light:'1'}}).status,404,
        'legacy file snapshots are retired as well as the old page');

    if (hasAttachments) {
        const good=fixture.entryRequest({query:file,range:'bytes=0-4'});
        assert.deepEqual(good,{status:206,body:'%PDF-'});
        for (const request of [{query:{...file,epoch:'9'.repeat(24)}},{query:{...file,doc:'c'.repeat(32)}},
            {query:{...file,photo:'student-1'}},{query:file,phase:'stale'},{query:file,actor:2},{query:file,actor:0},
            {query:{...file,light:'0'}},{query:file,method:'POST'}]) {
            const result=fixture.entryRequest(request);
            assert.ok(result.status>=400,JSON.stringify(request));
            assert.equal(result.body,'');
        }
    }
});

test('real Chromium reports readiness, keeps waiting compact, and falls back to a same-class browser link', {skip,timeout:60_000}, async t=>{
    const fixture=packaged(t), html=fixture.entryRequest().body, actions=[];
    const {browser,origin}=await serveBrowser(t,async(req,res,url)=>{
        if (url.searchParams.get('route')==='api') {
            let raw=''; for await (const chunk of req) raw+=chunk;
            const {action}=JSON.parse(raw); actions.push(action);
            assert.equal(action,'status','the idle room does not request an entry ticket');
            return send(res,'application/json',JSON.stringify({ok:true,ready:true,phase:'idle'}));
        }
        if (fixture.serve(url,res)) return;
        return send(res,'text/html; charset=UTF-8',html);
    },['--use-fake-device-for-media-stream','--use-fake-ui-for-media-stream']);

    const ready=await browser.newPage({viewport:{width:360,height:700},reducedMotion:'reduce',permissions:['microphone','camera']});
    await ready.addInitScript(()=>{
        const original=navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
        window.__probeStreams=[]; window.__probeCalls=[];
        navigator.mediaDevices.getUserMedia=async constraints=>{
            window.__probeCalls.push({audio:constraints.audio,video:constraints.video});
            const stream=await original(constraints); window.__probeStreams.push(stream); return stream;
        };
    });
    await ready.goto(origin);
    await waitForMessage(ready,'کلاسی در حال برگزاری نیست');
    await ready.waitForFunction(()=>document.querySelector('#device-microphone').dataset.state!=='checking',{},{timeout:10_000});
    assert.equal(await ready.locator('#device-microphone').getAttribute('data-state'),'ready');
    assert.equal(await ready.locator('#device-camera').getAttribute('data-state'),'ready');
    assert.match(await ready.locator('#device-microphone-label').textContent(),/^میکروفون «.+»: آماده$/);
    assert.match(await ready.locator('#device-camera-label').textContent(),/^دوربین «.+»: آماده$/);
    assert.equal(await ready.locator('#waiting').isVisible(),true);
    assert.equal(await ready.locator('#live-panel').isHidden(),true);
    assert.equal(await ready.locator('#entry-lite').count(),0);
    assert.equal(await ready.locator('.lite-link').count(),0);
    assert.equal(await ready.locator('#other-browser').isHidden(),true);
    assert.deepEqual(await ready.evaluate(()=>window.__probeCalls),[{audio:true,video:true}],
        'the waiting room checks both devices even when webcam publishing is disabled');
    assert.equal(await ready.evaluate(()=>window.__probeStreams.every(stream=>stream.getTracks().every(track=>track.readyState==='ended'))),true,
        'device probes release their tracks immediately');
    await ready.waitForTimeout(100);
    assert.ok(actions.length>=1 && actions.every(action=>action==='status'));
    assert.equal(await ready.evaluate(()=>[...document.scripts].some(script=>script.src.includes('livekit-client'))),false,
        'an idle pupil does not download the media SDK');
    await ready.close();

    const unsupported=await browser.newPage({permissions:['microphone','camera']});
    await unsupported.addInitScript(()=>Object.defineProperty(window,'RTCPeerConnection',{value:undefined}));
    await unsupported.goto(origin);
    await waitForMessage(unsupported,'این مرورگر با کلاس سازگار نیست');
    assert.equal(await unsupported.locator('#other-browser').isVisible(),true);
    assert.equal(await unsupported.locator('#waiting').getAttribute('data-wait'),'no');
    assert.equal(await unsupported.locator('#live-panel').isHidden(),true);
    await unsupported.close();

    const blockedScript=await browser.newPage({permissions:['microphone','camera']});
    await blockedScript.route(url=>url.searchParams.get('name')==='assets/classroom.js',route=>route.abort('failed'));
    await blockedScript.goto(origin);
    await waitForMessage(blockedScript,'مرورگر نتوانست کلاس را آماده کند');
    assert.equal(await blockedScript.locator('#waiting').getAttribute('data-wait'),'no');
    assert.equal(await blockedScript.locator('#other-browser').isVisible(),true);
    assert.equal(await blockedScript.locator('#device-microphone').getAttribute('data-state'),'error');
    await blockedScript.close();

    const htmlOnly=await browser.newPage({javaScriptEnabled:false,viewport:{width:320,height:600}});
    await htmlOnly.goto(origin);
    // The room shell ships four deferred scripts that simply never run without JavaScript;
    // the contract is that the no-JS fallback itself embeds no scripts.
    assert.equal(await htmlOnly.locator('noscript script').count(),0);
    await htmlOnly.getByText('برای بررسی دستگاه‌ها و ورود به کلاس، جاوااسکریپت را فعال کن.',{exact:true}).waitFor();
    assert.equal(await htmlOnly.getByRole('link',{name:'لینک همین کلاس برای بازکردن در مرورگر دیگر'}).isVisible(),true);
    assert.equal(await htmlOnly.locator('#live-panel').isHidden(),true);
    await htmlOnly.close();

    t.diagnostic('BACI_ENTRY compact waiting state, one-time device check with immediate track release, legacy-route redirect, unsupported-browser and blocked-script fallbacks passed');
});


test('real websocket upgrade timeout, silent upgraded socket and explicit validation rejection stay distinct', {skip,timeout:55_000}, async t=>{
    const fixture=packaged(t), html=fixture.entryRequest().body;
    let mode='deny', issued=0, upgrades=0, validate=0;
    const {browser,origin}=await serveBrowser(t,async(req,res,url)=>{
        if (url.searchParams.get('route')==='api') {
            let raw=''; for await (const chunk of req) raw+=chunk;
            const {action}=JSON.parse(raw);
            const base={ok:true,lesson:'qa',epoch:'A'};
            if (action==='ticket') {
                issued++;
                return send(res,'application/json',JSON.stringify({...base,token:'fixture-ticket-not-for-display',url:origin.replace('http','ws')}));
            }
            assert.equal(action,'status');
            return send(res,'application/json',JSON.stringify({...base,phase:'live',ready:true,joinable:true}));
        }
        if (/^\/rtc(?:\/v1)?\/validate$/.test(url.pathname)) {
            validate++;
            res.writeHead(403,{'Content-Type':'text/plain'}).end('fixture-ticket-not-for-display'); return;
        }
        if (fixture.serve(url,res)) return;
        return send(res,'text/html; charset=UTF-8',html);
    },['--use-fake-device-for-media-stream','--use-fake-ui-for-media-stream'],(req,socket)=>{
        // Real upgrade handshakes, not just mocked Room.connect() rejections.
        upgrades++;
        if (mode==='deny') { socket.end('HTTP/1.1 403 Forbidden\r\nConnection: close\r\nContent-Length: 0\r\n\r\n'); return; }
        if (mode==='open-timeout') return;
        const accept=createHash('sha1').update(req.headers['sec-websocket-key']+'258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
        socket.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`);
    });
    for (const [fault,message] of [
        ['deny','ورود به کلاس پذیرفته نشد'],
        ['no-response','در حال اتصال به کلاس'],
        ['open-timeout','در حال اتصال به کلاس'],
    ]) {
        mode=fault;
        const prior=issued;
        const page=await browser.newPage({permissions:['microphone','camera']});
        await page.goto(origin,{waitUntil:'domcontentloaded'});
        if (fault==='deny') await waitForMessage(page,message,19_000);
        else await page.locator('#join').waitFor({state:'visible',timeout:19_000});
        const text=await page.locator('#wait-message').textContent();
        assert.equal(text,message);
        assert.doesNotMatch(text,/fixture-ticket|access_token|ws:\/\//);
        assert.equal(await page.locator('#entry-code').count(),0);
        assert.equal(await page.locator('#live-panel').isHidden(),true);
        if (fault==='deny') {
            assert.equal(validate,1);
            assert.equal(await page.locator('#join').isHidden(),true);
            await page.evaluate(()=>dispatchEvent(new Event('online')));
            await delay(1450); assert.equal(issued-prior,1);
        } else {
            assert.equal(await page.locator('#join').isVisible(),true);
        }
        await page.close();
    }
    assert.ok(upgrades>=3);
    t.diagnostic('BACI_ENTRY real WebSocket refusal/validation 403, first join response timeout and upgrade timeout separated; only concise status is shown and forbidden ticket is not retried');
});
