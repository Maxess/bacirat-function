// Opt-in packaged Chromium test: set MPM_TEST_BACI (pinned, extracted site),
// MPM_TEST_CHROMIUM, MPM_TEST_PLAYWRIGHT (playwright-core module path), and optionally MPM_TEST_PHP.
const assert = require('node:assert/strict');
const {deflateSync} = require('node:zlib');
const {setTimeout:delay} = require('node:timers/promises');
const test = require('node:test');
const {packaged, serveBrowser, send, skip} = require('./fixtures/classroom-browser.cjs');

function persianFonts(first,stream) {
    const map = `/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def
/CMapName /PersianFixture def\n/CMapType 2 def\n1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange
4 beginbfchar\n<0001> <FB7B>\n<0002> <FB94>\n<0003> <FB8B>\n<0004> <FB58>\nendbfchar
endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n`;
    return [
        `<< /Type /Font /Subtype /Type0 /BaseFont /PersianFixtureMissing /Encoding /Identity-H /DescendantFonts [${first+1} 0 R] /ToUnicode ${first+3} 0 R >>`,
        `<< /Type /Font /Subtype /CIDFontType2 /BaseFont /PersianFixtureMissing /FontDescriptor ${first+2} 0 R /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /DW 600 >>`,
        '<< /Type /FontDescriptor /FontName /PersianFixtureMissing /Flags 4 /FontBBox [0 -200 1000 950] /ItalicAngle 0 /Ascent 900 /Descent -200 /CapHeight 800 /StemV 100 >>',
        stream(map)];
}

function persianPDF() {
    // A deliberately unembedded CID font, with Persian presentation forms and real positions.
    const stream = data => `<< /Length ${Buffer.byteLength(data)} >>\nstream\n${data}\nendstream`;
    const text = n => `0 g BT /F 40 Tf 90 80 Td <${n}> Tj ET\nBT /L 12 Tf 26 30 Td (Page fixture) Tj ET\n`;
    const page = (box, contents, rotation=0) => `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ${box}] /Rotate ${rotation} /Contents ${contents} 0 R /Resources << /Font << /F 7 0 R /L 11 0 R >> >> >>`;
    const objects = ['<< /Type /Catalog /Pages 2 0 R >>', '<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>',
        page('300 180', 5), page('280 160', 6, 90), stream(text('00010002')), stream(text('00030004')),
        ...persianFonts(7,stream), '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>'];
    let file = '%PDF-1.5\n';
    const offsets = objects.map((data, i) => {
        const offset = file.length;
        file += `${i+1} 0 obj\n${data}\nendobj\n`;
        return `${String(offset).padStart(10,'0')} 00000 n \n`;
    });
    return Buffer.from(`${file}xref\n0 ${objects.length+1}\n0000000000 65535 f \n${offsets.join('')}trailer\n<< /Root 1 0 R /Size ${objects.length+1} >>\nstartxref\n${file.length}\n%%EOF\n`);
}

const docScript = (bytes,pages,manual) => `
const root = document.getElementById('classroom');
document.getElementById('live-panel').hidden = false;
const doc = {id:'sample',mime:'application/pdf',pages:${pages},name:'گچ.pdf',bytes:${bytes}};
let scope = {lesson:'test',epoch:'epoch',sid:'PA_fixture'};
let page = 1, rev = 1, connection = 0;
const sync = () => board.sync({rev,doc,page,docs:[doc],cursor:1,navigate:true,
    ops:[{tool:'pen',id:'fixture',size:9,color:page===1?'#dd0033':'#0044ee',points:[[3500,5500]]}]},scope);
const board = window.ClassroomBoard(root, {canEdit:()=>true,identity:()=> 'teacher-1',onExpand(){},
    notice(text){if (text) window.lastBoardNotice=text;},explain:e=>String(e),
    async send(action,data) {
        if (action !== 'board-page' || data.board !== rev || data.page < 1 || data.page > doc.pages) throw Error('bad page');
        page=data.page; rev++; setTimeout(sync,0); return {boardRev:rev};
    }});
window.changePDFConnection = () => { scope = {...scope,sid:'PA_fixture_'+(++connection)}; sync(); };
${manual ? 'window.qaStartBoard = sync;' : 'sync();'}`;

async function pdfFixture(t,pdf,pages,manual = false) {
    const fixture = packaged(t), html = fixture.render();
    const requests = [], staticRequests = [];
    const delivery = {ignoreRange:false, pause:null};
    const {browser,origin} = await serveBrowser(t, (req,res,url) => {
        const route = url.searchParams.get('route');
        if (url.pathname === '/') {
            res.setHeader('Content-Security-Policy', "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; font-src 'self' blob: data:; worker-src 'self'");
            return send(res,'text/html; charset=UTF-8',html,{'Cache-Control':'no-store'});
        }
        if (url.pathname === '/fixture.js') return send(res,'text/javascript',docScript(pdf.length,pages,manual),{'Cache-Control':'no-store'});
        if (route === 'content') {
            const range = req.headers.range;
            const spans = !range || delivery.ignoreRange ? [] : range.slice(6).split(',').map(part=>part.split('-').map(Number));
            const entry = {status:spans.length ? 206 : 200, queued:0, range, sid:url.searchParams.get('sid'), closed:false};
            requests.push(entry);
            res.on('close',() => { entry.closed = true; });
            const headers = {'Content-Type':'application/pdf','Accept-Ranges':'bytes','Cache-Control':'no-store, private, no-transform'};
            const boundary='baci-fixture';
            let data=pdf;
            if (spans.length === 1) {
                const [a,b]=spans[0], end=Math.min(b,pdf.length-1);
                headers['Content-Range'] = `bytes ${a}-${end}/${pdf.length}`;
                data=pdf.subarray(a,end+1);
            } else if (spans.length > 1) {
                headers['Content-Type']=`multipart/byteranges; boundary=${boundary}`;
                data=Buffer.concat([...spans.flatMap(([a,b])=>[Buffer.from(`--${boundary}\r\nContent-Type: application/pdf\r\nContent-Range: bytes ${a}-${b}/${pdf.length}\r\n\r\n`),
                    pdf.subarray(a,b+1),Buffer.from('\r\n')]),Buffer.from(`--${boundary}--\r\n`)]);
            }
            res.writeHead(entry.status,{...headers,'Content-Length':data.length});
            if (delivery.cut?.(entry)) {
                entry.cut = true;
                entry.queued = 8192;
                res.write(data.subarray(0,entry.queued),()=>res.destroy());
                return;
            }
            let offset=0;
            const pump = () => {
                if (res.destroyed) return;
                while (offset < data.length) {
                    const next = Math.min(data.length,offset+65536);
                    const ready = res.write(data.subarray(offset,next));
                    entry.queued += next-offset; offset=next;
                    if (!ready) { res.once('drain',pump); return; }
                }
                res.end();
            };
            if (delivery.pause) delivery.pause(entry,pump); else pump();
            return;
        }
        if (route === 'asset' || route === 'pdf') staticRequests.push(url.search);
        if (!fixture.serve(url,res)) res.writeHead(404).end();
    });
    return {browser,origin,requests,staticRequests,delivery};
}

test('packaged PDF draws Persian fallback glyphs and keeps page rotation, navigation and ink aligned', {skip, timeout:35000}, async t => {
    const {browser,origin,requests} = await pdfFixture(t,persianPDF(),2);
    const page = await browser.newPage();
    page.setDefaultTimeout(6500);
    const pageErrors = [];
    page.on('pageerror',e=>pageErrors.push(e.message));
    await page.addInitScript(() => {
        window.paintedGlyphs = [];
        const fill = CanvasRenderingContext2D.prototype.fillText;
        CanvasRenderingContext2D.prototype.fillText = function(char,...args) {
            if (this.canvas.id === 'board-paper' && /[\uFB50-\uFDFF]/u.test(char)) window.paintedGlyphs.push([char,this.font]);
            return fill.call(this,char,...args);
        };
    });
    await page.goto(origin);
    assert.equal(await page.locator('#quality-open + #leave').count(),1);
    assert.equal(await page.locator('#quality-dialog select').count(),4);
    assert.deepEqual(await page.locator('#quality-dialog select').evaluateAll(nodes => nodes.map(node=>[...node.options].map(opt=>opt.value))),
        Array.from({length:4},()=>['default','low','medium','high']));
    const waitPaint = n => page.waitForFunction(n=>window.paintedGlyphs.length >= n,n,{timeout:6000});
    await waitPaint(2);
    const inspect = () => page.evaluate(() => {
        const paper=document.getElementById('board-paper'), ink=document.getElementById('board-ink');
        const px = ink.getContext('2d').getImageData(Math.floor(ink.width*.35),Math.floor(ink.height*.55),1,1).data;
        const raster = paper.getContext('2d').getImageData(0,0,paper.width,paper.height).data;
        let dark=0;
        for (let i=0;i<raster.length;i+=4) if (raster[i]<100) dark++;
        return {glyphs:window.paintedGlyphs,width:paper.width,height:paper.height,ink:[...px],dark,
            aligned:paper.width===ink.width && paper.height===ink.height, label:document.getElementById('board-page-label').textContent,
            loaded:[...document.fonts].some(f=>f.family==='ClassroomPDFPersian' && f.status==='loaded')};
    });
    const first = await inspect();
    assert.equal(first.loaded,true);
    assert.deepEqual(first.glyphs.map(g=>g[0]),['\ufb7b','\ufb94']);
    assert.ok(first.glyphs.every(g=>g[1].includes('ClassroomPDFPersian')));
    assert.ok(first.aligned && first.width>first.height && first.dark>500);
    assert.deepEqual(first.ink,[221,0,51,255]); assert.equal(first.label,'۱');
    await page.locator('#page-next').click(); await waitPaint(4);
    const second = await inspect();
    assert.ok(second.aligned && second.height>second.width && second.dark>500);
    assert.deepEqual(second.ink,[0,68,238,255]); assert.equal(second.label,'۲');
    await page.locator('#page-prev').click(); await waitPaint(6);
    const again=await inspect();
    assert.equal(again.label,'۱'); assert.equal(again.dark,first.dark); assert.deepEqual(again.ink,first.ink);
    assert.equal(requests.length,1,'render the current page using the same PDF, not a second file per page');
    assert.deepEqual(pageErrors,[]);
});

function scanPDF(pages, decorated = false) {
    // Synthetic scan-like pages: independent deflated RGB images, no real pupil or lesson data.
    let seed=0x12345678, size=0;
    const chunks=[], xref=[];
    const push = value => { const chunk=Buffer.from(value); size+=chunk.length; chunks.push(chunk); };
    const object = (id,value,binary) => {
        xref[id]=size; push(`${id} 0 obj\n${value}`);
        if (binary) { push('\nstream\n'); push(binary); push('\nendstream'); }
        push('\nendobj\n');
    };
    push('%PDF-1.5\n');
    object(1,'<< /Type /Catalog /Pages 2 0 R >>');
    object(2,`<< /Type /Pages /Kids [${Array.from({length:pages},(_,i)=>`${3+3*i} 0 R`).join(' ')}] /Count ${pages} >>`);
    for (let i=0;i<pages;i++) {
        const id=3+3*i, rgb=Buffer.alloc(420*224*3);
        for (let j=0;j<rgb.length;j++) {
            seed^=seed<<13; seed^=seed>>>17; seed^=seed<<5;
            rgb[j]=seed&255;
        }
        const scan=deflateSync(rgb);
        const color = i === 0 ? '1 0 1' : '0 1 1';
        const font=3+3*pages;
        const header=decorated ? ' 1 g 0 172 320 52 re f 0 g BT /F 28 Tf 110 181 Td <0001000200030004> Tj ET' : '';
        const paint=Buffer.from(`q 320 0 0 224 0 0 cm /I Do Q ${color} rg 130 88 60 50 re f${header}`);
        object(id,`<< /Type /Page /Parent 2 0 R /MediaBox [0 0 320 224] /Rotate ${decorated && i%2===1 ? 90 : 0} /Contents ${id+2} 0 R /Resources << /XObject << /I ${id+1} 0 R >> ${decorated ? `/Font << /F ${font} 0 R >>` : ''} >> >>`);
        object(id+1,`<< /Type /XObject /Subtype /Image /Width 420 /Height 224 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode /Length ${scan.length} >>`,scan);
        object(id+2,`<< /Length ${paint.length} >>`,paint);
    }
    if (decorated) persianFonts(3+3*pages,text=>`<< /Length ${text.length} >>\nstream\n${text}endstream`)
        .forEach((value,i)=>object(3+3*pages+i,value));
    const table=size;
    push(`xref\n0 ${xref.length}\n0000000000 65535 f \n`);
    for (const addr of xref.slice(1)) push(`${String(addr).padStart(10,'0')} 00000 n \n`);
    push(`trailer\n<< /Root 1 0 R /Size ${xref.length} >>\nstartxref\n${table}\n%%EOF\n`);
    return Buffer.concat(chunks);
}

async function waitColor(page, rgb) {
    await page.waitForFunction(rgb => {
        const canvas=document.getElementById('board-paper');
        const actual=canvas.getContext('2d').getImageData(canvas.width>>1,canvas.height>>1,1,1).data;
        return rgb.every((value,i)=>actual[i]===value);
    },rgb,{timeout:6500});
}
const payload = entries => ({requests:entries.length, bytes:entries.reduce((sum,r)=>sum+r.queued,0)});

test('automatic PDF following fetches only current ranges and cancels a replaced SID', {skip, timeout:40000}, async t => {
    const pages=32, pdf=scanPDF(pages);
    const {browser,origin,requests,staticRequests,delivery} = await pdfFixture(t,pdf,pages);
    const page = await browser.newPage();
    page.setDefaultTimeout(6500);
    await page.goto(origin);
    await waitColor(page,[255,0,255]);
    const first=payload(requests), firstRequests=requests.slice();
    await page.locator('#page-next').click(); await waitColor(page,[0,255,255]);
    const second=payload(requests.slice(first.requests));
    await page.locator('#page-prev').click(); await waitColor(page,[255,0,255]);
    const revisit=payload(requests.slice(first.requests+second.requests));
    t.diagnostic(`PDF ${pdf.length} B; first=${JSON.stringify(first)}, next=${JSON.stringify(second)}, prev=${JSON.stringify(revisit)}`);
    assert.equal(firstRequests[0].range,'bytes=0-16383','no unbounded GET to discover range support');
    assert.ok(requests.every(r=>r.status===206 && r.range && r.sid==='PA_fixture'));
    assert.ok(first.bytes < pdf.length/8 && first.requests < 12);
    assert.ok(second.bytes > 0 && second.bytes < pdf.length/8 && second.requests < 12);
    assert.deepEqual(revisit,{requests:0,bytes:0});
    assert.equal(await page.locator('#board-load-file').isVisible(),false);

    const oldStatic=staticRequests.filter(s=>s.includes('route=pdf')).length;
    const paused = new Promise(resolve => { delivery.pause = r => resolve(r); });
    await page.evaluate(() => window.changePDFConnection());
    const inflight = await paused;
    assert.equal(inflight.sid,'PA_fixture_1','the new SID opens its own private file');
    delivery.pause=null;
    await page.evaluate(() => window.changePDFConnection());
    await waitColor(page,[255,0,255]);
    assert.ok(inflight.closed && !inflight.queued, 'replacing the loading PDF cancels the old HTTP request');
    assert.equal(requests.at(-1).sid,'PA_fixture_2');
    assert.equal(staticRequests.filter(s=>s.includes('route=pdf')).length,oldStatic,'recreating one worker uses cacheable non-personal assets');
    const beforeNav=requests.length;
    delivery.ignoreRange=true;
    await page.goto(`${origin}/?return=1`);
    await waitColor(page,[255,0,255]);
    assert.deepEqual(payload(requests.slice(beforeNav)),{requests:1,bytes:pdf.length},'range-ignoring proxy serves one full fallback, not two transfers');
    assert.equal(staticRequests.filter(s=>s.includes('route=pdf')).length,oldStatic,'fresh navigation does not revalidate fingerprinted PDF assets');
});

test('legacy PDF range fallback retries a broken piece without starting the document again', {skip,timeout:45_000}, async t => {
    const {browser,origin,requests,delivery} = await pdfFixture(t,scanPDF(32),32);
    const page=await browser.newPage();
    await page.goto(origin);
    await waitColor(page,[255,0,255]);
    const before=requests.length;
    let dropped;
    delivery.cut=entry=>!dropped && (dropped=entry);
    await page.locator('#page-next').click();
    await waitColor(page,[0,255,255]);
    const calls=requests.slice(before);
    assert.ok(calls[0].cut && calls.length>=2);
    assert.ok(!calls.some(r=>r.range==='bytes=0-16383'));
    assert.equal(await page.locator('#board-load-file').isVisible(),false);
    t.diagnostic('BACI_PAGE legacy PDF range was cut mid-response: resumed automatically without requesting the initial range again');
});

function pageRoom() {
    const teacher=document.getElementById('classroom').dataset.moderator==='yes';
    class Room {
        constructor() {
            this.localParticipant={sid:teacher?'PA_Teacher':'PA_Pupil',identity:teacher?'teacher-1':'student-1',permissions:{}};
            this.remoteParticipants=new Map(); this.canPlaybackAudio=true;
        }
        on() {}
        async connect() { this.state='connected'; }
        async disconnect() { this.state='disconnected'; }
        async startAudio() {}
    }
    window.LivekitClient={Room,Track:{Source:{Camera:'camera',Microphone:'microphone',ScreenShare:'screen_share'}},
        RoomEvent:{},ConnectionState:{Connected:'connected'}};
}
function webpDimensions(data) {
    assert.equal(data.toString('ascii',0,4),'RIFF');
    assert.equal(data.toString('ascii',8,12),'WEBP');
    const type=data.toString('ascii',12,16);
    if (type==='VP8X') return [data.readUIntLE(24,3)+1,data.readUIntLE(27,3)+1];
    if (type==='VP8L') {
        const bits=data.readUInt32LE(21);
        return [(bits&16383)+1,((bits>>>14)&16383)+1];
    }
    assert.equal(type,'VP8 ');
    return [data.readUInt16LE(26)&16383,data.readUInt16LE(28)&16383];
}

// Real PDF.js, real browser canvas/WebP encoder, real classroom multipart/GET
// and board compositor. This fixture isolates the school API from LiveKit;
// packaged PHP separately verifies the exact same multipart and read scopes.
// CDP limits only the pupil: 320 kbit/s, 350 ms. Cut one real HTTP response.
test('a weak-network pupil automatically sees only the selected page of a large teacher PDF, even after a cut',
    {skip,timeout:65_000}, async t => {
    const f=packaged(t), teacherHTML=f.render('teacher',true), pupilHTML=f.render('student',true);
    const pdf=scanPDF(48,true), id='d'.repeat(32), lesson='a'.repeat(32), epoch='e'.repeat(24);
    const doc={id,name:'scan.pdf',mime:'application/pdf',pages:48,bytes:pdf.length};
    let rev=1, active=0, frame, nextCut=false, blockPage=0, blocked, originalGets=0, originalUploads=0, publishedAt=0, outage=false;
    let fixtureError;
    const gets=[], commits=[];
    const {browser,origin}=await serveBrowser(t,async (req,res,url) => {
        const ref=new URL(req.headers.referer || '/',url), teacher=ref.pathname==='/teacher';
        const route=url.searchParams.get('route');
        if (url.pathname==='/teacher' || url.pathname==='/student') return send(res,'text/html; charset=UTF-8',url.pathname==='/teacher'?teacherHTML:pupilHTML);
        if (url.pathname==='/fixture.js') return send(res,'text/javascript',`(${pageRoom})();`);
        try {
            if (route === 'content') {
                if (!url.searchParams.has('preview')) { originalGets++; return res.writeHead(503).end(); }
                const n=Number(url.searchParams.get('page'));
                if (n!==active || !frame || url.searchParams.get('preview')!==frame.id) return res.writeHead(404).end();
                assert.equal(url.searchParams.get('doc'),doc.id);
                assert.equal(url.searchParams.get('epoch'),epoch);
                assert.equal(url.searchParams.get('sid'),'PA_Pupil');
                const selected=frame, total=selected.bytes.length, range=req.headers.range;
                const start=range ? Number(/^bytes=(\d+)-\d+$/.exec(range)?.[1]) : 0;
                const entry={page:n,start,queued:0,closed:false}; gets.push(entry);
                res.on('close',()=>{entry.closed=true;});
                if (n===blockPage) { blocked=entry; return; }
                if (outage) { entry.failed=true; return res.writeHead(503).end(); }
                res.writeHead(range?206:200,{'Content-Type':selected.mime,'Content-Length':total-start,
                    'Cache-Control':'private, no-store',...(range?{'Content-Range':`bytes ${start}-${total-1}/${total}`}:{})});
                if (nextCut && n===2 && !range) {
                    nextCut=false; entry.cut=true; entry.queued=Math.min(8192,total-1);
                    res.write(selected.bytes.subarray(0,entry.queued));
                    setTimeout(()=>res.destroy(),850);
                    return;
                }
                entry.queued=total-start; res.end(selected.bytes.subarray(start)); return;
            }
            if (route === 'api') {
                const chunks=[]; for await (const c of req) chunks.push(c);
                const raw=Buffer.concat(chunks), type=req.headers['content-type'];
                const multipart=type.startsWith('multipart/form-data;');
                const input=multipart ? Object.fromEntries(await new Response(raw,{headers:{'Content-Type':type}}).formData()) : JSON.parse(raw);
                const {action}=input, sid=teacher?'PA_Teacher':'PA_Pupil';
                const result={ok:true,phase:'live',ready:true,lesson,epoch,slot:1,joinable:true,mediaMode:'audio'};
                if (action==='ticket') Object.assign(result,{url:origin.replace('http','ws'),token:'isolated'});
                else if (['status','board-sync'].includes(action)) {
                    if (input.sid===sid) {
                        assert.equal(input.pageWire,1);
                        const reset=input.board!==rev, stroke={from:0,seq:1,tool:'pen',id:'fixture',size:14,color:'#9020ac',points:[[3500,5500]]};
                        result.admitted=true;
                        result.board={rev,head:active?1:0,cursor:active?1:0,reset,write:teacher,writeSeq:0,navigate:teacher,
                            doc:active?doc:null,docs:active?[doc]:[],page:active||1,preview:frame?{id:frame.id,mime:frame.mime,width:frame.width,
                                height:frame.height,bytes:frame.bytes.length}:null,ops:active&&(reset||!input.ink)?[stroke]:[]};
                    }
                } else if (['upload','board-page'].includes(action)) {
                    assert.ok(teacher && multipart && Number(input.board)===rev,'each presentation step commits one bounded image with the page');
                    assert.ok(input.preview.size<=96*1024 && input.preview.size>0);
                    if (action === 'upload') {
                        originalUploads++; assert.equal(Number(input.pages),48);
                        assert.equal(input.file.size,pdf.length);
                        active=1; result.docId=id;
                    } else {
                        assert.equal(input.doc,id); assert.ok(!input.file);
                        active=Number(input.page);
                    }
                    const bytes=Buffer.from(await input.preview.arrayBuffer());
                    const [width,height]=webpDimensions(bytes);
                    assert.ok(width<=1440 && height<=1440);
                    rev++; result.boardRev=rev;
                    frame={id:String(rev).padStart(32,'0'),mime:input.preview.type,width,height,bytes};
                    publishedAt=performance.now(); commits.push({page:active,bytes:bytes.length,at:publishedAt});
                } else assert.equal(action,'leave');
                return send(res,'application/json',JSON.stringify(result));
            }
        } catch (error) { fixtureError=error; throw error; }
        if (!f.serve(url,res)) res.writeHead(404).end();
    });
    const teacher=await browser.newPage(), pupil=await browser.newPage({viewport:{width:430,height:800}});
    for (const page of [teacher,pupil]) await page.addInitScript(()=>Object.defineProperty(document,'hidden',{get:()=>false}));
    const pupilRequests=[];
    pupil.on('request',req=>pupilRequests.push(new URL(req.url()).searchParams.get('route')));
    await Promise.all([teacher.goto(origin+'/teacher'),pupil.goto(origin+'/student')]);
    await Promise.all([teacher.locator('#live-panel').waitFor(),pupil.locator('#live-panel').waitFor()]);
    const cdp=await pupil.context().newCDPSession(pupil);
    await cdp.send('Network.enable');
    await cdp.send('Network.emulateNetworkConditions',{offline:false,latency:350,downloadThroughput:40_000,uploadThroughput:40_000});
    const paint = (page,n,cyan) => page.waitForFunction(({n,cyan})=>{
        const digits=new Intl.NumberFormat('fa-IR').format(n);
        if (document.getElementById('board-page-label').textContent!==digits) return false;
        const b=document.getElementById('board-paper'), ink=document.getElementById('board-ink');
        const [r,g,blue]=b.getContext('2d').getImageData(b.width>>1,b.height>>1,1,1).data;
        const color=cyan ? r<40 && g>210 && blue>210 : r>210 && g<40 && blue>210;
        return color && b.width===ink.width && b.height===ink.height
            && ink.getContext('2d').getImageData(Math.floor(ink.width*.35),Math.floor(ink.height*.55),1,1).data[3]>180;
    },{n,cyan},{timeout:13_000});
    try {
        await teacher.locator('#toggle-files').click();
        await teacher.locator('#board-file').setInputFiles({buffer:pdf,name:'scan.pdf',mimeType:'application/pdf'});
        const submitted=performance.now();
        await teacher.locator('#board-upload button').click();
        await Promise.all([paint(teacher,1,false),paint(pupil,1,false)]);
        const firstMs=performance.now()-publishedAt, uploadMs=publishedAt-submitted;
        const header=await pupil.locator('#board-paper').evaluate(canvas=>{
            const ctx=canvas.getContext('2d');
            const pixels=ctx.getImageData(0,0,canvas.width,Math.floor(canvas.height*.18)).data;
            let dark=0, white=0;
            for (let i=0;i<pixels.length;i+=4) {
                if (Math.max(pixels[i],pixels[i+1],pixels[i+2])<90) dark++;
                if (Math.min(pixels[i],pixels[i+1],pixels[i+2])>240) white++;
            }
            return {dark,white,landscape:canvas.width>canvas.height};
        });
        assert.ok(header.landscape && header.dark>900 && header.white>20_000,'Persian glyphs survive the page encoder and pupil receives that drawing');
        assert.equal(gets.length,1);
        assert.equal(gets[0].queued,commits[0].bytes);
        assert.ok(await pupil.getByRole('link',{name:'دریافت فایل اصلی'}).isVisible());
        nextCut=true;
        await teacher.locator('#page-next').click();
        await paint(pupil,2,true);
        const secondMs=performance.now()-publishedAt;
        assert.ok(await pupil.locator('#board-paper').evaluate(c=>c.height>c.width),'rotated page keeps its portrait geometry');
        const page2=gets.filter(r=>r.page===2);
        assert.deepEqual(page2.map(x=>x.start),[0,page2[0].queued],'the second GET resumes the image at the byte actually received');
        assert.equal(page2.reduce((n,r)=>n+r.queued,0),commits[1].bytes);
        assert.equal(await pupil.locator('#board-load-file').isVisible(),false);

        blockPage=3;
        await teacher.locator('#page-next').click();
        await pupil.locator('#board-page-label').getByText('۳',{exact:true}).waitFor();
        for (let i=0;i<45&&!blocked;i++) await delay(30);
        assert.ok(blocked,'old page image is in flight');
        await teacher.locator('#page-number').fill('47');
        await teacher.locator('#page-go').click();
        await paint(pupil,47,true);
        const jumpMs=performance.now()-publishedAt;
        assert.ok(blocked.closed && !blocked.queued,'change of active page aborts obsolete bytes');

        const late=await browser.newPage();
        const lateBefore=gets.length;
        await late.goto(origin+'/student');
        await paint(late,47,true);
        assert.deepEqual(gets.slice(lateBefore).map(x=>x.page),[47]);
        await late.close();

        await teacher.locator('#page-number').fill('1');
        await teacher.locator('#page-go').click();
        await paint(pupil,1,false);
        assert.equal(commits.at(-1).bytes,commits[0].bytes,'a revisit uses the presenter’s bounded raster cache');

        outage=true;
        await teacher.locator('#page-number').fill('48');
        await teacher.locator('#page-go').click();
        await pupil.locator('#board-load-file').waitFor({timeout:12_000});
        assert.equal(gets.filter(x=>x.page===48 && x.failed).length,4);
        outage=false;
        await pupil.evaluate(()=>window.dispatchEvent(new Event('online')));
        await paint(pupil,48,true);
        assert.equal(await pupil.locator('#board-load-file').isVisible(),false);
        assert.equal(originalGets,0,'the presenter uses the uploaded local document and no pupil downloads it');
        assert.equal(originalUploads,1);
        assert.ok(!pupilRequests.includes('pdf'),'pupil needs neither PDF.js nor PDF resources to see these pages');
        assert.deepEqual(commits.map(c=>c.page),[1,2,3,47,1,48]);
        t.diagnostic(`BACI_PAGE 48-page Persian PDF ${pdf.length} B; local presenter submit-to-commit ${uploadMs.toFixed(0)} ms; `
            + `frames ${commits[0].bytes}/${commits[1].bytes}/${commits[3].bytes} B; pupil paints in ${firstMs.toFixed(0)}/${secondMs.toFixed(0)}/${jumpMs.toFixed(0)} ms after commits (first/cut/jump), no pupil original or PDF.js; `
            + 'late join, revisit, exhausted retry + network return and obsolete response cancellation passed');
    } catch (error) { throw fixtureError || error; }
});

// Opt-in measurement with the frozen .30 package. Do not run candidate assertions against it.
if (process.env.MPM_BOARD_BENCH_LEGACY === '1') test('exact 0.4.30 cold and second page at 320 kbit', {skip,timeout:105_000},async t=>{
    const pdf=scanPDF(48,true);
    const {browser,origin,requests}=await pdfFixture(t,pdf,48,true);
    const page=await browser.newPage({viewport:{width:430,height:800}});
    await page.goto(origin);
    await page.waitForFunction(()=>typeof window.qaStartBoard==='function');
    const cdp=await page.context().newCDPSession(page);
    await cdp.send('Network.enable');
    await cdp.send('Network.emulateNetworkConditions',{offline:false,latency:350,downloadThroughput:40_000,uploadThroughput:40_000});
    const color=cyan=>page.waitForFunction(cyan=>{
        const b=document.getElementById('board-paper');
        const [r,g,blue]=b.getContext('2d').getImageData(b.width>>1,b.height>>1,1,1).data;
        return cyan ? r<40 && g>210 && blue>210 : r>210 && g<40 && blue>210;
    },cyan,{timeout:72_000});
    const t0=performance.now();
    await page.evaluate(()=>window.qaStartBoard());
    await color(false);
    const firstMs=performance.now()-t0, n=requests.length, first=payload(requests);
    const t1=performance.now();
    await page.locator('#page-next').click();
    await color(true);
    const secondMs=performance.now()-t1, second=payload(requests.slice(n));
    t.diagnostic(`BACI_PAGE_BASE exact .30 ${pdf.length} B 48 pages, ${JSON.stringify({first,firstMs,second,secondMs})}`);
});

test('a slow official import leaves the exam on the board, then either file can be presented again', {skip,timeout:50_000}, async t => {
    const f=packaged(t), staffHTML=f.render('teacher',true), pupilHTML=f.render('student',true);
    const bookPDF=scanPDF(128,true), examPDF=persianPDF();
    assert.ok(bookPDF.length>34*1024*1024);
    const docBook={id:'b'.repeat(32),name:'ریاضی هفتم',mime:'application/pdf',source:'official',pages:128,bytes:bookPDF.length,editionYear:'1405/1406'};
    const exam={id:'a'.repeat(32),name:'نمونه سؤال.pdf',mime:'application/pdf',pages:2,bytes:examPDF.length};
    const lesson='a'.repeat(32), epoch='e'.repeat(24);
    const book={status:'queued',year:'1405/1406',name:docBook.name};
    let current=null, preview=null, n=1, rev=1, uploads=0, imports=0, saved=[], fixtureError;
    const docs=[], gets=[];
    let release;
    const transfer=new Promise(resolve=>{release=resolve;});
    t.after(release);
    const {browser,origin}=await serveBrowser(t,async(req,res,url)=>{
        const isStaff=new URL(req.headers.referer || '/',url).pathname==='/teacher';
        if (url.pathname==='/teacher' || url.pathname==='/student') return send(res,'text/html; charset=UTF-8',url.pathname==='/teacher'?staffHTML:pupilHTML);
        if (url.pathname==='/fixture.js') return send(res,'text/javascript',`(${pageRoom})();`);
        try {
            if (url.searchParams.get('route')==='content') {
                const key=url.searchParams.get('doc');
                const variant=url.searchParams.get('preview');
                gets.push({key,isStaff,variant,range:req.headers.range});
                if (variant) {
                    if (!preview || key!==current?.id || variant!==preview.meta.id) return res.writeHead(404).end();
                    return send(res,preview.meta.mime,preview.bytes);
                }
                assert.equal(isStaff,true,'the pupil never requests the original');
                if (url.searchParams.get('book')==='1') assert.equal(book.status,'staged');
                const pdf=key===docBook.id?bookPDF:examPDF;
                const ranges=req.headers.range?.slice(6).split(',').map(r=>r.split('-').map(Number));
                const headers={'Content-Type':'application/pdf','Accept-Ranges':'bytes'};
                if (!ranges) { assert.notEqual(key,docBook.id); return send(res,'application/pdf',pdf); }
                let bytes;
                if (ranges.length===1) {
                    const [a,b]=ranges[0];
                    bytes=pdf.subarray(a,b+1); headers['Content-Range']=`bytes ${a}-${b}/${pdf.length}`;
                } else {
                    headers['Content-Type']='multipart/byteranges; boundary=synthetic-book';
                    bytes=Buffer.concat([...ranges.flatMap(([a,b])=>[Buffer.from(`--synthetic-book\r\nContent-Type: application/pdf\r\nContent-Range: bytes ${a}-${b}/${pdf.length}\r\n\r\n`),pdf.subarray(a,b+1),Buffer.from('\r\n')]),Buffer.from('--synthetic-book--\r\n')]);
                }
                return res.writeHead(206,{...headers,'Content-Length':bytes.length}).end(bytes);
            }
            if (url.searchParams.get('route')==='api') {
                const chunks=[]; for await(const c of req) chunks.push(c);
                const type=req.headers['content-type'], raw=Buffer.concat(chunks);
                const input=type.startsWith('multipart/form-data;') ? Object.fromEntries(await new Response(raw,{headers:{'Content-Type':type}}).formData()) : JSON.parse(raw);
                const out={ok:true,phase:'live',ready:true,lesson,epoch,slot:1,joinable:true,mediaMode:'audio'};
                const sid=isStaff?'PA_Teacher':'PA_Pupil';
                const frame=async(file,stamp)=>{
                    assert.ok(file?.size>0 && file.size<=96*1024);
                    const bytes=Buffer.from(await file.arrayBuffer()), [width,height]=webpDimensions(bytes);
                    assert.ok(width<=1440 && height<=1440);
                    return {meta:{id:String(stamp).padStart(32,'0'),width,height,bytes:bytes.length,mime:file.type},bytes};
                };
                if (input.action==='ticket') Object.assign(out,{url:origin.replace('http','ws'),token:'isolated'});
                else if (['status','board-sync'].includes(input.action)) {
                    if (input.sid===sid) {
                        const reset=input.board!==rev;
                        out.admitted=true;
                        out.board={rev,head:0,cursor:0,write:isStaff,navigate:isStaff,preview:preview?.meta??null,
                            ...(isStaff?{book:{...book}}:{}),...(reset?{reset,doc:current,docs:isStaff?docs:[],page:n,writeSeq:0,ops:[]}: {})};
                    }
                } else if (input.action==='leave') { /* cleanup */ }
                else {
                    assert.ok(isStaff && input.sid===sid && input.epoch===epoch);
                    switch (input.action) {
                        case 'book-import':
                            assert.equal(++imports,1);
                            book.status='fetching';
                            await transfer;
                            Object.assign(book,{status:'staged',id:docBook.id,bytes:bookPDF.length});
                            break;
                        case 'book-hold': book.hold=true; break;
                        case 'book-accept': {
                            assert.equal(input.book,docBook.id);
                            assert.equal(Number(input.pages),docBook.pages);
                            assert.equal(input.file,undefined);
                            await frame(input.preview,rev);
                            assert.equal(book.hold,true);
                            assert.equal(current.id,exam.id,'a completed import does not displace the exam');
                            docs.push(docBook); Object.assign(book,{status:'ready',doc:docBook}); delete book.id;
                            Object.assign(out,{docId:docBook.id,boardRev:rev,selected:false});
                            break;
                        }
                        case 'upload':
                            assert.equal(book.hold,true,'manual intent arrives before the upload');
                            assert.deepEqual(Buffer.from(await input.file.arrayBuffer()),examPDF);
                            uploads++; current=exam; docs.push(exam); n=1; preview=await frame(input.preview,++rev);
                            Object.assign(out,{docId:exam.id,boardRev:rev}); break;
                        case 'board-page':
                            assert.equal(Number(input.board),rev);
                            current=docs.find(d=>d.id===input.doc); n=Number(input.page);
                            rev++; preview=input.preview ? await frame(input.preview,rev) : null;
                            out.boardRev=rev; break;
                        case 'board-preview':
                            if (Number(input.board)===rev && input.doc===current.id && Number(input.page)===n) {
                                preview=await frame(input.preview,rev); out.previewReady=true; out.boardRev=rev;
                            }
                            break;
                        case 'resources': out.resources=saved; break;
                        case 'resource-save':
                            assert.equal(input.doc,exam.id);
                            out.resources=saved=[{...exam,remove:true}]; break;
                        default: throw Error(`unexpected action ${input.action}`);
                    }
                }
                return send(res,'application/json',JSON.stringify(out));
            }
        } catch (error) { fixtureError=error; throw error; }
        if (!f.serve(url,res)) res.writeHead(404).end();
    });
    const staff=await browser.newPage(), pupil=await browser.newPage({viewport:{width:430,height:800}});
    const errors=[]; staff.on('pageerror',e=>errors.push(e.message)); pupil.on('pageerror',e=>errors.push(e.message));
    for (const page of [staff,pupil]) {
        page.setDefaultTimeout(10_000);
        await page.addInitScript(()=>Object.defineProperty(document,'hidden',{get:()=>false}));
    }
    const painted = (page,digit,cyan) => page.waitForFunction(({digit,cyan})=>{
        const c=document.getElementById('board-paper');
        if (document.getElementById('board-page-label').textContent!==digit) return false;
        const [r,g,b] = c.getContext('2d').getImageData(c.width>>1,c.height>>1,1,1).data;
        return cyan ? r<40 && g>210 && b>210 : r>210 && g<40 && b>210;
    },{digit,cyan},{timeout:10_000});
    try {
        await Promise.all([staff.goto(origin+'/teacher'),pupil.goto(origin+'/student')]);
        await Promise.all([staff.locator('#live-panel').waitFor(),pupil.locator('#live-panel').waitFor()]);
        for (let i=0;i<50 && !imports;i++) await delay(50);
        assert.equal(imports,1,'the import begins after staff admission');
        await staff.locator('#toggle-files').click();
        await staff.locator('#board-file').setInputFiles({buffer:examPDF,name:exam.name,mimeType:'application/pdf'});
        await staff.locator('#board-upload button').click();
        await staff.waitForFunction(id=>document.getElementById('board-doc').value===id,exam.id);
        assert.equal(book.status,'fetching','pupil joined and the exam was uploaded while the source was stalled');
        release();
        await staff.waitForFunction(id=>[...document.getElementById('board-doc').options].some(o=>o.value===id && o.label.includes('کتاب پیش‌فرض')),docBook.id);
        assert.equal(await staff.locator('#board-doc').inputValue(),exam.id);
        staff.once('dialog',d=>d.accept()); await staff.locator('#board-resource-save').click();
        await staff.waitForFunction(id=>[...document.getElementById('board-resource').options].some(o=>o.value===id),exam.id);
        await staff.locator('#board-doc').selectOption(docBook.id); await painted(pupil,'۱',false);
        assert.equal(await pupil.locator('#board-file-original').isVisible(),false);
        await staff.locator('#page-next').click(); await painted(pupil,'۲',true);
        await staff.locator('#board-doc').selectOption(exam.id);
        await pupil.waitForFunction(()=>document.getElementById('board-page-label').textContent==='۱' && !document.getElementById('board-file-original').hidden);
        await staff.locator('#board-doc').selectOption(docBook.id); await painted(pupil,'۲',true);
        await staff.locator('#board-doc').selectOption(exam.id);
        await staff.waitForFunction(id=>document.getElementById('board-doc').value===id,exam.id);
        assert.equal(uploads,1);
        assert.ok(gets.some(r=>r.key===docBook.id && !r.isStaff && r.variant));
        assert.ok(gets.every(r=>r.variant || r.isStaff));
        assert.ok(gets.filter(r=>r.key===docBook.id && !r.variant).every(r=>r.range));
        assert.deepEqual(errors,[]);
    } catch (error) { throw fixtureError ?? error; }
});
