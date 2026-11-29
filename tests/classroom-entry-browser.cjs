// The exact packaged page and assets, a test-only SQLite school, and real Chromium.
const assert = require('node:assert/strict');
const {test} = require('node:test');
const {createHash} = require('node:crypto');
const {setTimeout:delay} = require('node:timers/promises');
const {packaged, serveBrowser, send, skip} = require('./fixtures/classroom-browser.cjs');
const {boardWebP} = require('./fixtures/classroom-board-docs.cjs');
const lite = {view:'lite'}, liteJson={...lite,format:'json'};
const hasAttachments = process.platform !== 'win32';
const file = {route:'content',light:'1',lesson:'a'.repeat(32),epoch:'e'.repeat(24),doc:'b'.repeat(32)};

test('light mode has no media session, is read-only and enforces live class and attachment scope', {skip,timeout:65_000}, t=>{
    const f=packaged(t);
    const page=f.entryRequest({query:lite});
    assert.equal(page.status,200);
    assert.match(page.body,/آخرین پیام‌های کلاس/);
    if (hasAttachments) assert.match(page.body,/صفحهٔ ۲.*از فایل/);
    assert.match(page.body,/&lt;b&gt;پیام تازهٔ آزمون&lt;\/b&gt;/);
    assert.equal((page.body.match(/<li>/g)||[]).length,16);
    assert.equal((page.body.match(/<path /g)||[]).length,1,'erased stroke is not published by the snapshot');
    assert.doesNotMatch(page.body, /<script|<iframe|<audio|<video|data-csrf|livekit-client/);
    assert.ok(Buffer.byteLength(page.body)<16*1024);
    const json=f.entryRequest({query:liteJson});
    assert.equal(json.status,200);
    const {ok,snapshot}=JSON.parse(json.body);
    assert.equal(ok,true); assert.equal(snapshot.chat.length,16);
    assert.equal(snapshot.chat[0].text,'<b>پیام تازهٔ آزمون</b>');
    assert.equal(snapshot.paths.length,1);
    if (hasAttachments) {
        assert.equal(snapshot.page,2);
        assert.deepEqual(Object.keys(snapshot.doc).sort(),['href','name']);
        assert.equal(new URL(snapshot.doc.href,'https://fixture.invalid').searchParams.get('doc'),'b'.repeat(32));
    } else assert.equal(snapshot.doc,null);
    assert.doesNotMatch(json.body,/token|secret|csrf|worksheet.*worksheet/);
    assert.ok(Buffer.byteLength(json.body)<16*1024);
    assert.equal(f.entryRequest({query:liteJson,method:'POST'}).status,405);
    for (const phase of ['starting','paused','closing','stale']) {
        const r=f.entryRequest({query:lite,phase});
        assert.equal(r.status,200); assert.match(r.body,/در انتظار کلاس/);
        assert.doesNotMatch(r.body,/worksheet\.pdf|پیام تازهٔ آزمون/);
        assert.deepEqual(JSON.parse(f.entryRequest({query:liteJson,phase}).body),{ok:true,snapshot:null});
    }
    for (const actor of [0,2]) {
        const r=f.entryRequest({query:lite,actor});
        assert.equal(r.status,actor===0?401:403); assert.doesNotMatch(r.body,/worksheet\.pdf|پیام تازهٔ آزمون/);
        const json=f.entryRequest({query:liteJson,actor});
        assert.equal(json.status,r.status); assert.deepEqual(JSON.parse(json.body),{ok:false});
    }
    const empty=f.entryRequest({query:lite,phase:'empty'});
    assert.equal(empty.status,200); assert.doesNotMatch(empty.body,/worksheet\.pdf|Deprecated/);
    assert.match(empty.body,/آخرین پیام‌های کلاس/);
    if (hasAttachments) {
        const good=f.entryRequest({query:file,range:'bytes=0-4'});
        assert.deepEqual(good,{status:206,body:'%PDF-'});
        for (const request of [{query:{...file,epoch:'9'.repeat(24)}},{query:{...file,doc:'c'.repeat(32)}},
            {query:{...file,photo:'student-1'}},{query:file,phase:'stale'},{query:file,actor:2},{query:file,actor:0},
            {query:{...file,light:'0'}},{query:file,method:'POST'}]) {
            const r=f.entryRequest(request);
            assert.ok(r.status>=400, JSON.stringify(request)); assert.equal(r.body,'');
        }
    }
});

test('light read-only fallback works with no JS and also appears automatically on blocked signaling', {skip,timeout:60_000}, async t=>{
    const fixture=packaged(t);
    const full=fixture.entryRequest().body;
    const light=fixture.entryRequest({query:lite}).body;
    const snapshot=fixture.entryRequest({query:liteJson}).body;
    const paper={paper:boardWebP.toString('base64')};
    const pageWithImage=fixture.entryRequest({query:lite,...paper}).body;
    const candidate=hasAttachments && /class="lite-preview"/.test(pageWithImage);
    const paperJson=candidate ? fixture.entryRequest({query:liteJson,...paper}).body : snapshot;
    let previewURL, previewBytes;
    if (candidate) {
        const {preview,page}=JSON.parse(paperJson).snapshot;
        assert.equal(page,2);
        assert.deepEqual([preview.width,preview.height],[24,18]);
        previewURL=new URL(preview.href,'https://fixture.invalid');
        assert.equal(previewURL.searchParams.get('light'),'1');
        assert.equal(previewURL.searchParams.get('doc'),file.doc);
        assert.ok(!previewURL.searchParams.has('sid'));
        const query=Object.fromEntries(previewURL.searchParams);
        const raw=fixture.entryRequest({query,binary:true,...paper});
        assert.equal(raw.status,200);
        previewBytes=Buffer.from(raw.body,'base64');
        assert.deepEqual(previewBytes,boardWebP);
    }
    const requests=[], calls=[];
    let waiting=true, classEnded=false;
    const {browser,origin}=await serveBrowser(t,async(req,res,url)=>{
        requests.push(url.searchParams.get('name') || url.pathname);
        if (previewURL?.search === url.search) return send(res,'image/webp',previewBytes,{'Cache-Control':'private, no-store'});
        if (url.searchParams.get('view')==='lite') {
            if (url.searchParams.get('format')==='json') {
                calls.push({action:'study',method:req.method});
                return send(res,'application/json',classEnded ? '{"ok":true,"snapshot":null}' : paperJson);
            }
            return send(res,'text/html; charset=UTF-8',candidate?pageWithImage:light,{'Content-Security-Policy':"default-src 'none'; style-src 'self'; img-src 'self'"});
        }
        if (url.pathname==='/healthz') {
            assert.equal(url.search,''); assert.equal(req.headers.authorization,undefined); assert.equal(req.headers.referer,undefined);
            return send(res,'text/plain','alive');
        }
        if (url.searchParams.get('route')==='api') {
            let raw=''; for await (const chunk of req) raw+=chunk;
            const {action,sid}=JSON.parse(raw); calls.push({action,sid});
            if (action==='ticket') return send(res,'application/json',JSON.stringify({ok:true,lesson:'a'.repeat(32),epoch:'e'.repeat(24),token:'disposable',url:origin.replace('http','ws')}));
            assert.equal(action,'status');
            return send(res,'application/json',JSON.stringify(waiting || classEnded ? {ok:true,ready:true,phase:'idle'}
                : {ok:true,ready:true,phase:'live',joinable:true,lesson:'a'.repeat(32),epoch:'e'.repeat(24)}));
        }
        if (fixture.serve(url,res)) return;
        if (url.pathname==='/rtc' || url.pathname.includes('/validate')) { res.writeHead(503).end(); return; }
        return send(res,'text/html; charset=UTF-8',full);
    });
    const old=await browser.newPage({viewport:{width:360,height:700},reducedMotion:'reduce'});
    await old.addInitScript(()=>Object.defineProperty(window,'RTCPeerConnection',{value:undefined}));
    await old.goto(origin);
    await old.locator('#wait-message').filter({hasText:/BROWSER-RTC/}).waitFor();
    assert.equal(await old.locator('#waiting').getAttribute('data-wait'),'no');
    assert.ok(!requests.some(r=>r.includes('livekit-client')));
    await old.getByRole('link',{name:'نمای سبک درس (بدون صدا و ویدیو)'}).click();
    await old.getByText('<b>پیام تازهٔ آزمون</b>',{exact:true}).waitFor();
    await old.close();

    const blockedScript=await browser.newPage();
    await blockedScript.route(url=>url.searchParams.get('name')==='assets/classroom.js',route=>route.abort('failed'));
    await blockedScript.goto(origin);
    await blockedScript.locator('#wait-message').filter({hasText:/PAGE-ASSETS/}).waitFor();
    assert.equal(await blockedScript.locator('#waiting').getAttribute('data-wait'),'no');
    await blockedScript.close();

    const htmlOnly=await browser.newPage({javaScriptEnabled:false,viewport:{width:320,height:600}});
    await htmlOnly.goto(origin);
    await htmlOnly.getByText(/ورود صوتی به جاوااسکریپت/).waitFor();
    await htmlOnly.getByRole('link',{name:'نمای سبک درس (بدون صدا و ویدیو)'}).click();
    await htmlOnly.getByText('<b>پیام تازهٔ آزمون</b>',{exact:true}).waitFor();
    assert.equal(await htmlOnly.locator('script').count(),0);
    assert.equal(await htmlOnly.locator('.lite-board path').count(),1);
    if (candidate) {
        assert.equal(await htmlOnly.locator('.lite-preview > img').evaluate(img=>img.naturalWidth),24);
        assert.equal(await htmlOnly.locator('.lite-preview > svg path').count(),1);
    }
    const start=requests.length;
    await htmlOnly.getByRole('link',{name:'تازه‌کردن',exact:true}).click();
    await htmlOnly.getByText(hasAttachments ? 'دریافت فایل اصلی' : 'آخرین پیام‌های کلاس',{exact:true}).waitFor();
    assert.ok(requests.slice(start).length<=(candidate?3:2),'manual refresh fetches only HTML, the active sheet and possibly its stylesheet');
    await htmlOnly.close();

    const page=await browser.newPage();
    await page.routeWebSocket(/\/rtc\b/, ws=>ws.close({code:1011,reason:'isolated signal unavailable'}));
    const cdp=await page.context().newCDPSession(page);
    await cdp.send('Network.enable');
    await cdp.send('Network.emulateNetworkConditions',{offline:false,latency:280,downloadThroughput:500_000,uploadThroughput:500_000});
    await page.goto(origin);
    await page.getByText(/وقتی اتصال دبیر یا مسئول مدرسه تأیید شود/).waitFor();
    assert.equal(await page.evaluate(()=>getComputedStyle(document.querySelector('.waiting-icon'),'::after').animationName),'classroom-wait');
    await page.emulateMedia({reducedMotion:'reduce'});
    assert.equal(await page.evaluate(()=>getComputedStyle(document.querySelector('.waiting-icon'),'::after').animationName),'none');
    assert.ok(!requests.some(r=>r.includes('livekit-client')),'an idle pupil does not fetch the SDK');
    waiting=false;
    await page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')));
    const startFailure=performance.now();
    await page.locator('#entry-lite').getByText('<b>پیام تازهٔ آزمون</b>',{exact:true}).waitFor({timeout:20_000});
    await page.waitForFunction(()=>document.querySelector('#entry-code').textContent.includes('HTTPS=response'));
    const studyMs=performance.now()-startFailure;
    assert.equal(new URL(page.url()).searchParams.get('view'),null,'no navigation/click to show authorized study');
    assert.equal(await page.locator('#live-panel').isHidden(),true);
    assert.equal(await page.locator('#entry-lite svg path').count(),1);
    if (candidate) {
        await page.waitForFunction(()=>document.querySelector('#entry-lite .lite-preview > img')?.naturalWidth===24);
        assert.equal(await page.locator('#entry-lite .lite-preview > svg path').count(),1);
    }
    assert.ok(calls.some(r=>r.action==='study' && r.method==='GET'));
    assert.ok(calls.every(r=>['study','ticket','status'].includes(r.action) && !r.sid));
    classEnded=true;
    await page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')));
    await page.locator('#entry-lite').waitFor({state:'hidden',timeout:9_000});
    assert.equal(await page.locator('#entry-lite-content > *').count(),0);
    t.diagnostic(`BACI_ENTRY HTTP at 4 Mb/s and 280 ms latency, blocked WebSocket, automatic read-only view in ${studyMs.toFixed(1)} ms, lazy SDK, reduced motion, HTML-only fallback and close passed`);
});


test('real websocket upgrade timeout, silent upgraded socket and explicit validation rejection stay distinct', {skip,timeout:55_000}, async t=>{
    const fixture=packaged(t), html=fixture.entryRequest().body;
    let mode='deny', issued=0, upgrades=0, validate=0;
    const {browser,origin}=await serveBrowser(t,async(req,res,url)=>{
        if (url.searchParams.get('format')==='json') return send(res,'application/json','{"ok":true,"snapshot":null}');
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
        if (url.pathname==='/healthz') return send(res,'text/plain','reachable');
        if (!fixture.serve(url,res)) return send(res,'text/html; charset=UTF-8',html);
    }, [], (req,socket)=>{
        // Real upgrade handshakes, not just mocked Room.connect() rejections.
        upgrades++;
        if (mode==='deny') { socket.end('HTTP/1.1 403 Forbidden\r\nConnection: close\r\nContent-Length: 0\r\n\r\n'); return; }
        if (mode==='open-timeout') return;
        const accept=createHash('sha1').update(req.headers['sec-websocket-key']+'258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
        socket.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`);
    });
    for (const [fault,code] of [['deny','RTC-AUTH'],['no-response','RTC-SIGNAL-REPLY'],['open-timeout','RTC-SIGNAL-OPEN']]) {
        mode=fault;
        const prior=issued;
        const page=await browser.newPage();
        await page.goto(origin,{waitUntil:'domcontentloaded'});
        await page.waitForFunction(code=>document.querySelector('#entry-code').textContent.startsWith(code),code,{timeout:19_000});
        const text=await page.locator('#entry-code').textContent();
        assert.doesNotMatch(text,/fixture-ticket|access_token|ws:\/\//);
        assert.equal(await page.locator('#live-panel').isHidden(),true);
        if (fault==='deny') {
            assert.equal(validate,1);
            assert.match(text,/HTTP=403/);
            await page.evaluate(()=>dispatchEvent(new Event('online')));
            await delay(1450); assert.equal(issued-prior,1);
        }
        await page.close();
    }
    assert.ok(upgrades>=3);
    t.diagnostic('BACI_ENTRY real WebSocket refusal/validation 403, first join response timeout and upgrade timeout separated; forbidden ticket not retried');
});
