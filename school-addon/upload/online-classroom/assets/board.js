(() => {
    'use strict';
    window.ClassroomBoard = (root, options) => {
        const el = id => document.getElementById(id);
        const card = el('board'), stage = el('board-stage'), viewport = el('board-scroll'), bed = el('board-bed');
        const paper = el('board-paper'), ink = el('board-ink');
        const context = ink.getContext('2d');
        const background = paper.getContext('2d', {alpha:false});
        const zoom = el('board-zoom'), zoomOut = el('board-zoom-out'), zoomIn = el('board-zoom-in'), sharedZoom = el('board-zoom-shared');
        const zoomSteps = [.75, 1, 1.25, 1.5, 2, 2.5, 3];
        const percentage = new Intl.NumberFormat('fa-IR', {style:'percent'}), pageNumber = new Intl.NumberFormat('fa-IR');
        const fullView = {zoom:100,crop:[0,0,10000,10000]}; // Same normalized sheet coordinates as ink.
        let zoomLevel = 1, framing = fullView, viewFrame;
        let data = null, transport = null, cursor = 0, ops = [], stroke = null, pointer = null;
        let pending = [], sent = [], writing = null, writeTimer, generation = 0, targetRev = 0;
        let serial = 0, retry = null, resnapshot = false, rebaseWrites = false;
        const removed = new Set(), undone = new Set(), bounds = new WeakMap();
        const packetSize = 96, eraseSize = 32, batchSize = 6, queueLimit = 48, writeDelay = 175;
        const tip = el('eraser-tip');
        let tool = 'pen', busy = false, renderVersion = 0, documentVersion = 0, docsKey = '';
        const loadFile = el('board-load-file'), fileRetry = el('board-file-receive'), originalLink = el('board-file-original');
        let drag = null, pointerType = '', candidate = null, pinch = null, pinchFrame, touchBlocked = false, penUntil = 0, space = false;
        const contacts = new Map();
        const writers = el('board-writers'), labels = new Map();
        const laserTtl = 1900, laserLimit = 20, laserSampleMs = 48; // Wire limits match activity.php.
        const laserTrail = side => ({dot:el(`board-laser-${side}`), layer:el(`board-laser-${side}-trail`), samples:[], lines:[]});
        const localLaser = laserTrail('local'), remoteLaser = laserTrail('remote');
        let aimPending = null, laserFrame, fastLaser = null, cursorTimer;
        const remoteCursor = el('board-remote-cursor');
        let library, pdfSession, rendering, imageLoad, imageFile, localOriginal;
        let pageWait, previewKey, previewTransfer, allowOnlineRetry;
        const encodedPages = new Map();
        const newRanges = () => ({read:new Map(),bytes:0,single:false});
        let activeRanges = newRanges();
        const bookStatus = el('board-book-status'), resourcePanel = el('board-resources');
        const lastPages = new Map();
        let bookTask, bookNextAt = 0, resources = [], libraryBusy = false;
        const pdfChunk = 16 * 1024, pdfBatch = 16; // Multi-range cap matches content.php.
        const previewLimit = 96*1024, previewSide = 1440, rangeCacheLimit = 4*1024*1024;
        const staff = root.dataset.moderator === 'yes';
        const pageDelivery = !options.rasterOnly && root.dataset.pageDelivery === '1';
        const previewPublisher = pageDelivery && staff && typeof paper.toBlob === 'function';
        class TransferFailure extends Error {
            constructor(kind, status = 0) { super(kind); this.kind = kind; this.status = status; }
        }
        const transient = error => error?.kind === 'network';
        const url = value => new URL(value, document.baseURI).href;
        const widthLimit = 2048;
        const reducedMotion = window.matchMedia?.('(prefers-reduced-motion: reduce)');
        let playback = null;

        const message = text => { if (text) options.notice(text); };
        function cancelRender() {
            renderVersion++;
            clearTimeout(pageWait); pageWait = undefined;
            rendering?.cancel();
            rendering = null;
        }
        function clearPDF() {
            const session = pdfSession;
            pdfSession = null;
            stopPDF(session);
        }
        function stopPDF(session) {
            clearTimeout(session?.timer);
            session?.controller.abort();
            session?.task?.destroy().catch(() => {});
        }
        function clearImage() {
            imageLoad?.abort(); imageLoad = null;
            imageFile?.close?.(); imageFile = null;
        }
        function clearDocument(keepRanges = false) {
            cancelRender();
            documentVersion++;
            clearPDF(); clearImage();
            if (!keepRanges) { activeRanges = newRanges(); previewTransfer = null; }
        }
        function forgetLocalOriginal() {
            localOriginal?.task?.destroy().catch(() => {});
            localOriginal?.image?.close?.();
            localOriginal = null;
        }
        function pdfLib() {
            if (!library) library = Promise.all([
                import(url(root.dataset.pdf)),
                // Load on demand, before painting to a canvas (which will not repaint when a font arrives).
                Promise.allSettled([400,700].map(weight => document.fonts?.load(`${weight} 16px ClassroomPDFPersian`, 'گچپژکی'))),
            ]).then(([lib]) => {
                lib.GlobalWorkerOptions.workerSrc = url(root.dataset.pdfWorker);
                return lib;
            }).catch(e => { library = null; throw e; });
            return library;
        }
        function pdfOptions() {
            const prefix = url(root.dataset.pdfData);
            return {
                cMapUrl:`${prefix}cmaps/`, cMapPacked:true, standardFontDataUrl:`${prefix}standard_fonts/`,
                wasmUrl:`${prefix}wasm/`, iccUrl:`${prefix}iccs/`, useWorkerFetch:true, enableXfa:false,
                // Parse/decode in the PDF worker; paint in the document so its local fallback font is available.
                disableWorkerRendering:true, isEvalSupported:false, maxImageSize:24_000_000, canvasMaxAreaInBytes:24_000_000,
            };
        }
        function httpFailure(status) {
            if ([401,403,404,409].includes(status)) return new TransferFailure('access',status);
            if (status === 408 || status === 429 || status >= 500) return new TransferFailure('network',status);
            return new TransferFailure('format',status);
        }
        const discardBody = response => response.body?.cancel().catch(() => {});
        // A slow transfer with progress is not a stalled one. Cancel on loss of
        // progress, scope change, or a long absolute ceiling, not on file size alone.
        async function boardFetch(source, signal, range, consume) {
            if (signal.aborted) throw signal.reason;
            const control = new AbortController();
            const cancel = () => control.abort();
            signal.addEventListener('abort',cancel,{once:true});
            let response, idle;
            const progress = () => { clearTimeout(idle); idle = setTimeout(cancel,8500); };
            const limitAt = setTimeout(cancel,60000);
            progress();
            try {
                response = await fetch(source,{mode:'same-origin',credentials:'same-origin',cache:'no-store',
                    redirect:'error',priority:range ? 'low' : 'auto',signal:control.signal,headers:range ? {Range:range} : undefined});
                progress();
                return await consume(response,async (limit,save) => {
                    if (Number(response.headers.get('Content-Length')) > limit) throw new TransferFailure('format');
                    const reader = response.body?.getReader();
                    if (!reader) {
                        const bytes = new Uint8Array(await response.arrayBuffer());
                        if (bytes.length > limit) throw new TransferFailure('format');
                        save?.(bytes); return bytes;
                    }
                    const chunks = [];
                    let size = 0;
                    try {
                        while (true) {
                            const {done,value} = await reader.read();
                            if (done) break;
                            if (value.length) progress();
                            size += value.length;
                            if (size > limit) throw new TransferFailure('format');
                            if (save) save(value); else chunks.push(value);
                        }
                    } finally { reader.releaseLock(); }
                    if (save) return size;
                    if (chunks.length === 1) return chunks[0];
                    const bytes = new Uint8Array(size);
                    let at = 0;
                    for (const chunk of chunks) { bytes.set(chunk,at); at += chunk.length; }
                    return bytes;
                });
            } catch (error) {
                if (signal.aborted || error instanceof TransferFailure) throw error;
                throw new TransferFailure('network');
            } finally {
                clearTimeout(limitAt); clearTimeout(idle);
                signal.removeEventListener('abort',cancel);
                if (response) discardBody(response);
            }
        }
        function retryTransfer(work, signal, tries = 3) {
            const run = async attempt => {
                if (signal.aborted) throw signal.reason;
                try { return await work(); }
                catch (error) {
                    if (signal.aborted || !transient(error) || attempt + 1 >= tries) throw error;
                    await new Promise((resolve,reject) => {
                        const abort = () => { clearTimeout(timer); reject(signal.reason); };
                        const timer = setTimeout(() => { signal.removeEventListener('abort',abort); resolve(); },400 * 2**attempt + Math.random()*200);
                        signal.addEventListener('abort',abort,{once:true});
                    });
                    return run(attempt+1);
                }
            };
            return run(0);
        }
        function remember(cache,a,b,bytes,signal) {
            const key = `${a}-${b}`;
            if (signal.aborted || cache.read.has(key) || bytes.length > rangeCacheLimit) return;
            while (cache.bytes + bytes.length > rangeCacheLimit) {
                const oldest = cache.read.keys().next().value;
                cache.bytes -= cache.read.get(oldest).length;
                cache.read.delete(oldest);
            }
            cache.read.set(key,bytes.slice()); cache.bytes += bytes.length;
        }
        async function pdfBytes(source, length, session, begin, end, allowWhole) {
            const {controller:{signal}, cache} = session;
            const cached = cache.read.get(`${begin}-${end}`);
            if (cached) return cached.slice(); // PDF.js may transfer ownership of the returned buffer.
            const ranged = !allowWhole || end - begin < length;
            const bytes = await retryTransfer(() => boardFetch(source,signal,ranged ? `bytes=${begin}-${end-1}` : null,async (response,read) => {
                if (!response.ok) throw httpFailure(response.status);
                const whole = response.status === 200 && allowWhole;
                const partial = response.status === 206 && ranged && response.headers.get('Content-Range') === `bytes ${begin}-${end-1}/${length}`;
                if ((!whole && !partial) || response.headers.get('Content-Type')?.split(';')[0] !== 'application/pdf') throw new TransferFailure('format');
                const expected = whole ? length : end-begin, data = await read(expected);
                if (data.length !== expected) throw new TransferFailure('network');
                return data;
            }),signal);
            remember(cache,begin,end,bytes,signal);
            return bytes;
        }
        async function pdfParts(source, length, session, ranges) {
            const {controller:{signal}, cache} = session;
            const retained = new Map(ranges.map(([a,b])=>[`${a}-${b}`,cache.read.get(`${a}-${b}`)]));
            const missing = ranges.filter(([a,b]) => !retained.get(`${a}-${b}`));
            if (missing.length > 1 && !cache.single) {
                try {
                    const chunks = await boardFetch(source,signal,'bytes=' + missing.map(([a,b]) => `${a}-${b-1}`).join(','),async (res,read) => {
                        if (![200,206,416].includes(res.status)) throw httpFailure(res.status);
                        const boundary = /^multipart\/byteranges;\s*boundary="?([\w-]{1,70})"?$/i.exec(res.headers.get('Content-Type') || '')?.[1];
                        if (res.status !== 206 || !boundary) throw new TransferFailure('format');
                        const bytes = await read(missing.reduce((sum,[a,b])=>sum+b-a+256,128)), encoder = new TextEncoder();
                        let at = 0;
                        const expect = text => {
                            const header = encoder.encode(text);
                            if (!header.every((byte,i) => bytes[at+i] === byte)) throw new TransferFailure('format');
                            at += header.length;
                        };
                        const parts = missing.map(([a,b]) => {
                            expect(`--${boundary}\r\nContent-Type: application/pdf\r\nContent-Range: bytes ${a}-${b-1}/${length}\r\n\r\n`);
                            const end = at+b-a, part = bytes.slice(at,end);
                            at = end; expect('\r\n');
                            return part;
                        });
                        expect(`--${boundary}--\r\n`);
                        if (at !== bytes.length) throw new TransferFailure('format');
                        return parts;
                    });
                    missing.forEach(([a,b],i)=>remember(cache,a,b,chunks[i],signal));
                    // Assemble from the local results even if a large chunk evicts older cache entries.
                    return ranges.map(([a,b]) => {
                        const index = missing.findIndex(([x,y]) => x === a && y === b);
                        return index < 0 ? retained.get(`${a}-${b}`).slice() : chunks[index];
                    });
                } catch (error) {
                    if (signal.aborted || error?.kind === 'access') throw error;
                    // Middleboxes and interrupted batches: only retry the needed
                    // spans as single requests, never a second whole-file transfer.
                    cache.single = true;
                }
            }
            const parts = [];
            for (const [a,b] of ranges) parts.push(await pdfBytes(source,length,session,a,b,false));
            return parts;
        }
        async function openPDF(pdf, source, length, session) {
            const {signal} = session.controller;
            const end = length > 128*1024 ? pdfChunk : length;
            // Don't start a full GET just to discover range support. Seed the worker with the
            // first range; a host that ignores Range can still supply one complete response.
            const data = await pdfBytes(source,length,session,0,end,!session.strict || end === length);
            if (signal.aborted) throw signal.reason;
            let input = {data};
            if (data.length < length) {
                input = {range:new class extends pdf.PDFDataRangeTransport {
                    requestDataRange(begin,end) {
                        if (signal.aborted) return;
                        session.queue.push([begin,end]);
                        session.timer ??= setTimeout(() => this.flush(),8);
                    }
                    flush() {
                        session.timer = undefined;
                        if (signal.aborted) return;
                        // Page dictionaries can be scattered all over a scanned PDF. Group the
                        // worker's concurrent reads, without fetching the intervening images.
                        const queued = session.queue.splice(0).sort((a,b) => a[0]-b[0]);
                        session.work = (session.work || Promise.resolve()).then(async () => {
                            for (let i=0;i<queued.length && !signal.aborted;i+=pdfBatch) {
                                const group = queued.slice(i,i+pdfBatch);
                                const parts = await pdfParts(source,length,session,group);
                                if (!signal.aborted) group.forEach(([a],j) => this.onDataRange(a,parts[j]));
                            }
                        }).catch(error => { if (!signal.aborted) session.failed(error); });
                    }
                    abort() { session.controller.abort(); }
                }(length,data,true)};
            }
            session.task = pdf.getDocument({...input, rangeChunkSize:pdfChunk, disableAutoFetch:true, disableStream:true, ...pdfOptions()});
            return session.task.promise;
        }
        function activePDF(pdf, doc, scope) {
            if (localOriginal?.id === doc.id && localOriginal.file) return localOriginal.file;
            if (!pdfSession) {
                const session = pdfSession = {controller:new AbortController(),queue:[],cache:activeRanges,
                    strict:doc.source === 'official',failed:documentFailed};
                session.promise = openPDF(pdf,documentURL(doc,scope),doc.bytes,session);
            }
            return pdfSession.promise;
        }
        function documentURL(doc, scope) {
            const link = new URL(root.dataset.content, document.baseURI);
            for (const [key,val] of Object.entries({...scope, doc:doc.id})) link.searchParams.set(key,val);
            return link.href;
        }
        const clamp = (n, min=0, max=1) => Math.max(min, Math.min(max,n));
        const controlsView = () => staff && data?.navigate === true;
        const canNavigate = () => controlsView() && editable();
        const sameView = (a,b) => a.zoom === b.zoom && a.crop.every((n,i) => n === b.crop[i]);
        function checkedView(view) {
            const {zoom,crop} = view ?? {};
            return Number.isInteger(zoom) && zoom >= 75 && zoom <= 300 && Array.isArray(crop) && crop.length === 4
                && crop.every(n => Number.isInteger(n) && n >= 0 && n <= 10000)
                && crop[2]-crop[0] >= 3000 && crop[3]-crop[1] >= 3000
                && (zoom > 100 || crop.every((n,i) => n === fullView.crop[i])) ? view : fullView;
        }
        function fitView() {
            if (options.rasterOnly) return;
            const follow = controlsView() ? 'no' : 'yes';
            if (viewport.dataset.follow !== follow) {
                viewport.dataset.follow = follow;
                viewport.setAttribute('aria-label', follow === 'yes' ? 'نمای تخته، همگام با دبیر' : 'نمای تخته؛ بزرگ‌نمایی و پیمایش');
                bed.style.width = bed.style.height = stage.style.left = stage.style.top = '';
            }
            const w = viewport.clientWidth, h = viewport.clientHeight;
            if (!w || !h) return;
            const aspect = paper.width / paper.height;
            if (follow === 'yes') {
                const [l,t,r,b] = framing.crop.map(n => n/10000);
                const scale = Math.min(w/((r-l)*aspect),h/(b-t)) * Math.min(framing.zoom/100,1);
                bed.style.width = `${scale*(r-l)*aspect}px`;
                bed.style.height = `${scale*(b-t)}px`;
                stage.style.width = `${scale*aspect}px`;
                stage.style.left = `${-scale*aspect*l}px`;
                stage.style.top = `${-scale*t}px`;
            } else {
                const width = `${Math.max(1, Math.round(Math.min(w,h*aspect)*zoomLevel))}px`;
                if (stage.style.width !== width) stage.style.width = width;
                queueView();
            }
            dragState();
        }
        function canDrag() { return canNavigate() && (viewport.scrollWidth > viewport.clientWidth || viewport.scrollHeight > viewport.clientHeight); }
        function dragState() { viewport.dataset.drag = drag || pinch ? 'moving' : canDrag() && (tool === 'pan' || space) ? 'ready' : 'no'; }
        const at = event => [event.clientX,event.clientY];
        function center() {
            const box = viewport.getBoundingClientRect();
            return [box.left + viewport.clientWidth/2, box.top + viewport.clientHeight/2];
        }
        function relative(point) {
            const box = stage.getBoundingClientRect();
            return [clamp((point[0]-box.left)/Math.max(1,box.width)),clamp((point[1]-box.top)/Math.max(1,box.height))];
        }
        function focusAt(anchor, point = center()) {
            const box = stage.getBoundingClientRect();
            const dx = box.left + anchor[0]*box.width - point[0], dy = box.top + anchor[1]*box.height - point[1];
            if (Math.abs(dx) >= .5) viewport.scrollLeft += dx;
            if (Math.abs(dy) >= .5) viewport.scrollTop += dy;
        }
        function zoomLabels() {
            const teacher = controlsView();
            if (zoom) {
                zoom.hidden = zoomOut.hidden = zoomIn.hidden = !teacher;
                zoom.disabled = !canNavigate();
                zoomOut.disabled = zoom.disabled || zoomLevel <= zoomSteps[0];
                zoomIn.disabled = zoom.disabled || zoomLevel >= zoomSteps[zoomSteps.length-1];
                const value = percentage.format(zoomLevel);
                if (zoom.textContent !== value) zoom.textContent = value;
            }
            if (sharedZoom) {
                sharedZoom.hidden = teacher;
                const value = percentage.format(framing.zoom/100);
                if (sharedZoom.textContent !== value) sharedZoom.textContent = value;
            }
        }
        function setZoom(level, point = center(), anchor = relative(point)) {
            if (!canNavigate()) return;
            zoomLevel = Math.round(100*clamp(level, zoomSteps[0], zoomSteps[zoomSteps.length-1]))/100;
            fitView();
            focusAt(anchor,point);
            zoomLabels();
        }
        function stepZoom(direction) {
            const list = direction > 0 ? zoomSteps : [...zoomSteps].reverse();
            const next = list.find(n => direction*(n-zoomLevel) > .01);
            if (next !== undefined) setZoom(next);
        }
        function takeView() {
            if (!canNavigate() || document.hidden || !viewport.clientWidth || !viewport.clientHeight) return {};
            const zoom = Math.round(100*zoomLevel);
            let crop = fullView.crop;
            if (zoom > 100) {
                const a = viewport.getBoundingClientRect(), b = stage.getBoundingClientRect();
                if (!b.width || !b.height) return {};
                const normalized = (p, origin, size) => Math.round(10000*clamp((p-origin)/size));
                crop = [normalized(a.left,b.left,b.width), normalized(a.top,b.top,b.height),
                    normalized(a.left+viewport.clientWidth,b.left,b.width), normalized(a.top+viewport.clientHeight,b.top,b.height)];
            }
            const view = {zoom,crop};
            return checkedView(view) === view && !sameView(view,framing) ? {view} : {};
        }
        function queueView() {
            if (!controlsView() || viewFrame !== undefined || !options.aimSoon) return;
            viewFrame = requestAnimationFrame(() => {
                viewFrame = undefined;
                if (takeView().view) options.aimSoon();
            });
        }
        function fit(width, height) {
            if (!(width > 0 && height > 0 && Number.isFinite(width/height))) throw new Error('Invalid board size');
            if (pointer !== null || candidate) stopGestures();
            const anchor = controlsView() ? relative(center()) : null;
            const scale = Math.min(widthLimit / Math.max(width,height), Math.sqrt(3000000 / (width*height)));
            ink.width = paper.width = Math.max(1, Math.ceil(width * scale));
            ink.height = paper.height = Math.max(1, Math.ceil(height * scale));
            stage.style.aspectRatio = `${paper.width} / ${paper.height}`;
            fitView();
            if (anchor) focusAt(anchor);
            background.fillStyle = '#fff';
            background.fillRect(0,0,paper.width,paper.height);
            redraw();
            return scale;
        }
        function paint(op) {
            const p = op.points;
            if (!p.length) return;
            const w = ink.width, h = ink.height, d = Math.min(w,h);
            const x = n => w * n / 10000, y = n => h * n / 10000;
            const size = Math.max(1, d * op.size / 550);
            context.save();
            context.globalCompositeOperation = op.tool === 'erase' ? 'destination-out' : 'source-over';
            context.fillStyle = context.strokeStyle = op.color;
            context.lineWidth = size;
            context.lineJoin = context.lineCap = 'round';
            context.beginPath();
            if (p.length === 1) {
                context.arc(x(p[0][0]),y(p[0][1]),size/2,0,2*Math.PI);
                context.fill();
            } else {
                context.moveTo(x(p[0][0]),y(p[0][1]));
                for (let i = 1; i < p.length; i++) context.lineTo(x(p[i][0]),y(p[i][1]));
                context.stroke();
            }
            context.restore();
        }
        const samePoint = (a, b) => a[0] === b[0] && a[1] === b[1];
        const last = list => list[list.length - 1];
        const drafts = () => [...sent.flatMap(entry => entry.ops), ...pending];
        const hiddenStroke = id => removed.has(id) || undone.has(id);
        const ordered = () => Number.isSafeInteger(data?.head);
        const ambiguous = error => !error.status || error.status === 408 || error.status === 429 || error.status >= 500;
        function collectRemoved(hidden, list) {
            for (const op of list) if (op.tool === 'erase-stroke') for (const id of op.targets) hidden.add(id);
            return hidden;
        }
        function paintVisible(op, hidden) {
            if ((op.tool === 'pen' || op.tool === 'erase') && !hidden.has(op.id) && !undone.has(op.id)) paint(op);
        }
        function redraw() {
            stopPlayback();
            const draft = drafts();
            const hidden = collectRemoved(new Set(removed), draft);
            context.clearRect(0,0,ink.width,ink.height);
            for (const op of ops) paintVisible(op, hidden);
            for (const op of draft) paintVisible(op, hidden);
        }
        function stopPlayback(finish = false) {
            if (!playback) return;
            const current = playback;
            playback = null;
            cancelAnimationFrame(current.frame);
            if (finish) current.draw(1);
        }
        function locate(node, point) {
            node.style.left = `${point[0]/100}%`;
            node.style.top = `${point[1]/100}%`;
        }
        function clearLabels() {
            for (const cue of labels.values()) clearTimeout(cue.timer);
            labels.clear(); writers.replaceChildren();
        }
        function writer(op, point) {
            if (!op.live || !op.author || op.author === options.identity() || !point || hiddenStroke(op.id)) return;
            const name = options.authorName(op.author);
            if (!name) return;
            let cue = labels.get(op.author);
            if (!cue) {
                const label = document.createElement('bdi');
                label.className = 'ink-writer';
                writers.append(label);
                labels.set(op.author, cue = {label});
            }
            const {label} = cue;
            if (label.textContent !== name) label.textContent = name;
            locate(label,point);
            label.dataset.left = String(point[0] > 5450);
            label.dataset.below = String(point[1] < 1600);
            label.classList.remove('fading');
            cue.id = op.id;
            clearTimeout(cue.timer);
            cue.timer = setTimeout(() => {
                label.classList.add('fading');
                cue.timer = setTimeout(() => { label.remove(); labels.delete(op.author); }, reducedMotion?.matches ? 0 : 160);
            }, 370);
        }
        function lastWriters(rows) {
            const latest = new Map();
            for (const op of rows) if (op.tool === 'pen' && op.live && op.author) latest.set(op.author,op);
            for (const op of latest.values()) writer(op,last(op.points));
        }
        function presentInk(view, catchingUp) {
            stopPlayback(true);
            const rows = view.ops;
            // A quick character can arrive entirely in one HTTP response. Reveal just recent ink
            // along its actual path; old pages, erasures and catch-up never wait for an animation.
            if (pointer === null && !document.hidden && !reducedMotion?.matches && view.moving && !catchingUp && rows.length <= 8
                && rows.every(op => op.tool === 'pen' && op.id && !op.id.startsWith('old-'))) {
                const parts = [];
                let length = 0;
                for (const op of rows) {
                    if (hiddenStroke(op.id)) continue;
                    if (op.points.length === 1) {
                        parts.push({op, from:length, to:length+4});
                        length += 4;
                    }
                    for (let i = 1; i < op.points.length; i++) {
                        const a = op.points[i-1], b = op.points[i];
                        if (samePoint(a,b)) continue;
                        const distance = Math.hypot((b[0]-a[0])*ink.width, (b[1]-a[1])*ink.height)/10000;
                        parts.push({op,a,b,from:length,to:length+distance});
                        length += distance;
                    }
                }
                if (parts.some(part => part.b)) {
                    const duration = Math.min(245, Math.max(145, 112 + .24*length));
                    const start = performance.now();
                    let index = 0, painted = 0;
                    const current = {draw(fraction) {
                        const target = length*fraction;
                        const cues = new Map();
                        while (index < parts.length && painted < target) {
                            const {op,a,b,from,to} = parts[index];
                            const end = Math.min(target,to);
                            if (b) {
                                const at = n => {
                                    const f = (n-from)/(to-from);
                                    return [a[0]+f*(b[0]-a[0]), a[1]+f*(b[1]-a[1])];
                                };
                                const head = at(end);
                                paint({...op, points:[at(painted),head]});
                                if (op.live && op.author) cues.set(op.author,[op,head]);
                            } else if (painted === from) {
                                paint(op);
                                if (op.live && op.author) cues.set(op.author,[op,op.points[0]]);
                            }
                            painted = end;
                            if (painted === to) index++;
                        }
                        for (const [op,point] of cues.values()) writer(op,point);
                    }};
                    function tick(now) {
                        if (playback !== current) return;
                        const fraction = Math.max(0, Math.min(1, (now-start)/duration));
                        current.draw(fraction);
                        if (fraction < 1) current.frame = requestAnimationFrame(tick);
                        else playback = null;
                    }
                    playback = current;
                    current.frame = requestAnimationFrame(tick);
                    return;
                }
            }
            for (const op of rows) paintVisible(op, removed);
            if (!catchingUp && !document.hidden) lastWriters(rows);
        }
        function receive(incoming) {
            collectRemoved(removed, incoming);
            for (const op of incoming) {
                if (op.tool === 'undo' || op.tool === 'redo') {
                    for (const id of op.targets) op.tool === 'undo' ? undone.add(id) : undone.delete(id);
                    continue;
                }
                const tail = last(ops);
                if (op.tool === 'pen' && tail?.tool === 'pen' && tail.id === op.id && op.id && tail.color === op.color && tail.size === op.size
                    && samePoint(last(tail.points), op.points[0]) && tail.points.length + op.points.length - 1 <= packetSize) {
                    ops[ops.length - 1] = {...op, points:[...tail.points, ...op.points.slice(1)]};
                } else ops.push(op);
            }
        }
        function prune() {
            const before = sent.length;
            sent = sent.filter(entry => entry.until === null || entry.until > cursor);
            return before !== sent.length;
        }
        function clearTrail(trail) {
            trail.samples = [];
            if (trail.lines.length) trail.layer.replaceChildren();
            trail.lines = [];
            trail.head = null;
            trail.dot.hidden = true;
        }
        function drawTrail(trail, now) {
            if (!trail.samples.length) return false;
            while (trail.samples[0]?.[2] <= now) trail.samples.shift();
            if (!trail.samples.length) { clearTrail(trail); return false; }
            const {samples,lines,layer,dot} = trail;
            const head = last(samples);
            if (trail.head !== head) { trail.head = head; locate(dot,head); }
            dot.hidden = false;
            dot.style.opacity = String(Math.min(1,(head[2]-now)/500));
            // Each segment loses opacity with its own age, so the tail fades before the tip.
            for (let i = 1; i < samples.length; i++) {
                const a = samples[i-1], b = samples[i];
                let line = lines[i-1];
                if (!line) {
                    const node = document.createElementNS('http://www.w3.org/2000/svg','line');
                    layer.append(node);
                    lines.push(line = {node});
                }
                if (line.from !== a || line.to !== b) {
                    line.node.setAttribute('x1', a[0]); line.node.setAttribute('y1', a[1]);
                    line.node.setAttribute('x2', b[0]); line.node.setAttribute('y2', b[1]);
                    line.from = a; line.to = b;
                }
                line.node.style.opacity = String(Math.min(1,(a[2]-now)/1200));
            }
            while (lines.length >= samples.length) lines.pop().node.remove();
            return true;
        }
        function animateLaser() {
            if (laserFrame !== undefined || document.hidden) return;
            laserFrame = requestAnimationFrame(now => {
                laserFrame = undefined;
                const local = drawTrail(localLaser, now), remote = drawTrail(remoteLaser, now);
                if (local || remote) animateLaser();
            });
        }
        function clearRemoteCues() {
            fastLaser = null;
            clearTrail(remoteLaser);
            clearTimeout(cursorTimer);
            if (remoteCursor) remoteCursor.hidden = true;
        }
        function clearPointers() {
            aimPending = null;
            cancelAnimationFrame(laserFrame); laserFrame = undefined;
            clearTrail(localLaser); clearRemoteCues();
        }
        function hasFastLaser(by) {
            return fastLaser && (!by || fastLaser.by === by) && performance.now()-fastLaser.at < 430;
        }
        function remoteCue(kind, points, by) {
            if (!data || resnapshot || document.hidden) return;
            const now = performance.now();
            if (kind === 'l') {
                fastLaser = {by,at:now};
                remoteLaser.samples = points.map(([x,y,age]) => [x,y,now+laserTtl-age]);
                animateLaser();
            } else if (remoteCursor) {
                locate(remoteCursor, points[0]); remoteCursor.hidden = false;
                clearTimeout(cursorTimer);
                cursorTimer = setTimeout(() => { remoteCursor.hidden = true; }, 440);
            }
        }
        function showRemoteLaser(aim, requestedAt) {
            if (hasFastLaser(aim?.by)) return;
            if (!aim?.points?.length || (!options.rasterOnly && (aim.by === options.identity() || document.hidden))) {
                clearTrail(remoteLaser); return;
            }
            const now = performance.now();
            // Conservatively spend the read's round-trip time from the cue, so delayed replies never replay it.
            remoteLaser.samples = aim.points.filter(([, , left]) => requestedAt+left > now)
                .map(([x,y,left]) => [x,y,requestedAt+left]);
            if (!remoteLaser.samples.length) clearTrail(remoteLaser);
            else if (!options.rasterOnly) animateLaser(); // The archive paints and fades its own clipped canvas overlay.
        }
        function pointerEnd(commit = true) {
            if (commit && ordered() && stroke?.style) {
                const {id} = stroke.style, tail = last(pending);
                if (tail?.tool === 'pen' && tail.id === id) tail.end = true;
                else pending.push({tool:'pen-end',id,part:stroke.part+1});
                scheduleWrite();
            }
            pointer = null; pointerType = ''; stroke = null; candidate = null;
            tip.hidden = true;
        }
        function abandonUnsentTouch() {
            // A touch can begin moving just before the second finger or the stylus is detected.
            // Discard only its unshared preview; never retract established handwriting.
            if (pointerType !== 'touch' || stroke.shared) return;
            const id = stroke.style?.id, erasures = stroke.erasures;
            if (!id && !erasures) return;
            const count = pending.length;
            pending = pending.filter(op => !(id && op.id === id) && !erasures?.has(op));
            if (id) stroke.style = null;
            if (pending.length !== count) redraw();
        }
        function stopGestures(commit = true) {
            abandonUnsentTouch();
            cancelAnimationFrame(pinchFrame); pinchFrame = undefined;
            if (contacts.size) touchBlocked = true;
            pinch = drag = null; space = false;
            pointerEnd(commit); dragState();
        }
        function wipeInk() {
            generation++;
            stopPlayback(); stopGestures(false); clearLabels(); clearPointers();
            clearTimeout(writeTimer); writeTimer = undefined;
            ops = []; pending = []; sent = []; retry = null;
            removed.clear(); undone.clear(); targetRev = 0; cursor = serial = 0;
            resnapshot = rebaseWrites = false;
        }
        function canWrite() { return options.canEdit() && (staff || data?.write === true); }
        function editable() { return !!data && !busy && !resnapshot && data.rev >= targetRev && canWrite(); }
        function queuedSlot() {
            if (pending.length + sent.reduce((count, entry) => count + entry.ops.length, 0) < queueLimit) return true;
            message('همگام‌سازی تخته عقب افتاده است؛ لحظه‌ای صبر کن.');
            pointerEnd();
            return false;
        }
        function scheduleWrite() {
            if (writing || writeTimer !== undefined || (!pending.length && !retry) || busy || resnapshot || !canWrite()) return;
            writeTimer = setTimeout(write, retry ? Math.max(0,retry.at-performance.now()) : writeDelay);
        }
        function write() {
            clearTimeout(writeTimer); writeTimer = undefined;
            if (writing || !data || (!pending.length && !retry) || resnapshot || !canWrite()) return writing;
            if (retry && retry.at > performance.now()) return Promise.resolve(false);
            const stamp = generation, versioned = ordered();
            const entry = retry || {ops:pending.splice(0,batchSize),until:null,seq:serial+1,attempt:0};
            if (!retry) {
                if (pointerType === 'touch' && entry.ops.some(op => (stroke.style && op.id === stroke.style.id)
                    || stroke.erasures?.has(op))) stroke.shared = true;
                sent.push(entry);
            }
            retry = null;
            const payload = {board:data.rev,strokes:entry.ops,...(versioned ? {seq:entry.seq} : {})};
            writing = options.send('board-ink',payload).then(reply => {
                if (stamp !== generation) return false;
                if (versioned && (reply.seq !== entry.seq || !Number.isSafeInteger(reply.ink))) throw new Error('Missing ink acknowledgement');
                serial = entry.seq;
                entry.until = reply.ink;
                if (prune()) redraw();
                return true;
            }).catch(error => {
                if (stamp !== generation) return false;
                if (versioned && ambiguous(error)) {
                    // Same bytes and sequence after an ambiguous response, never skip the head.
                    entry.at = performance.now()+Math.min(2000,250*2**Math.min(3,entry.attempt++));
                    retry = entry;
                    if (entry.attempt === 1) message('دریافت خط تأیید نشد؛ دوباره تلاش می‌کنیم.');
                } else {
                    pending = []; sent = sent.filter(row => row !== entry);
                    pointerEnd(false); redraw(); message(options.explain(error));
                    if (versioned) { resnapshot = rebaseWrites = true; options.resync?.(); }
                }
                return false;
            }).finally(() => { writing = null; scheduleWrite(); });
            return writing;
        }
        function area(op) {
            if (!bounds.has(op)) {
                let x0 = 10000, y0 = 10000, x1 = 0, y1 = 0;
                for (const [x,y] of op.points) { x0 = Math.min(x0,x); y0 = Math.min(y0,y); x1 = Math.max(x1,x); y1 = Math.max(y1,y); }
                bounds.set(op, [x0,y0,x1,y1]);
            }
            return bounds.get(op);
        }
        function distance2(p, a, b, sx, sy) {
            const dx = (b[0]-a[0])*sx, dy = (b[1]-a[1])*sy;
            const x = (p[0]-a[0])*sx, y = (p[1]-a[1])*sy;
            const t = Math.max(0, Math.min(1, (x*dx+y*dy)/(dx*dx+dy*dy || 1)));
            return (x-t*dx)**2 + (y-t*dy)**2;
        }
        function crosses(a, b, c, d) {
            const sign = (p, q, r) => Math.sign((q[0]-p[0])*(r[1]-p[1]) - (q[1]-p[1])*(r[0]-p[0]));
            return sign(a,b,c)*sign(a,b,d) <= 0 && sign(c,d,a)*sign(c,d,b) <= 0
                && [0,1].every(i => Math.max(Math.min(a[i],b[i]),Math.min(c[i],d[i])) <= Math.min(Math.max(a[i],b[i]),Math.max(c[i],d[i])));
        }
        function touches(op, a, b, r, radius) {
            const sx = r.width / 10000, sy = r.height / 10000;
            const reach = radius + Math.min(r.width,r.height)*op.size/1100;
            const [x0,y0,x1,y1] = area(op);
            if (Math.max(a[0],b[0])+reach/sx < x0 || Math.min(a[0],b[0])-reach/sx > x1
                || Math.max(a[1],b[1])+reach/sy < y0 || Math.min(a[1],b[1])-reach/sy > y1) return false;
            const hit = reach*reach, p = op.points;
            if (p.length === 1) return distance2(p[0],a,b,sx,sy) <= hit;
            for (let i = 1; i < p.length; i++) {
                const c = p[i-1], d = p[i];
                if (crosses(a,b,c,d) || distance2(a,c,d,sx,sy) <= hit || distance2(b,c,d,sx,sy) <= hit
                    || distance2(c,a,b,sx,sy) <= hit || distance2(d,a,b,sx,sy) <= hit) return true;
            }
            return false;
        }
        function blankPaper(doc) {
            // Keep image ink aligned while loading and never show pixels of the previous page.
            fit(doc?.width || 1600, doc?.height || 1000);
        }
        function documentFailed(error) {
            allowOnlineRetry = transient(error);
            clearDocument(allowOnlineRetry);
            fileRetry.hidden = false;
            blankPaper(data?.doc);
            if (error?.kind === 'access') options.resync?.();
            message(error?.kind === 'access' ? 'دسترسی به این صفحه تغییر کرد؛ وضعیت کلاس دوباره بررسی می‌شود. (BOARD-ACCESS)'
                : 'نمایش فایل تخته کامل نشد؛ دوباره برای همین صفحه تلاش کن. (BOARD-FILE)');
        }
        function previewURL(view, scope) {
            const source = new URL(documentURL(view.doc,scope));
            source.searchParams.set('preview',view.preview.id);
            source.searchParams.set('page',view.page);
            return source.href;
        }
        async function loadPreview(view, scope, ticket) {
            const frame = view.preview;
            if (!Number.isSafeInteger(frame.bytes) || frame.bytes < 1 || frame.bytes > previewLimit
                || !['image/webp','image/jpeg'].includes(frame.mime) || !/^[a-f0-9]{32}$/.test(frame.id)
                || ![frame.width,frame.height].every(n=>Number.isSafeInteger(n) && n>0 && n<=previewSide)) throw new TransferFailure('format');
            clearImage();
            const load = imageLoad = new AbortController();
            const source = previewURL(view,scope);
            const job = previewTransfer?.source === source ? previewTransfer :
                (previewTransfer = {source,offset:0,bytes:new Uint8Array(frame.bytes)});
            await retryTransfer(() => {
                const start = job.offset, end = frame.bytes - 1;
                if (start > end) return;
                return boardFetch(source,load.signal,start ? `bytes=${start}-${end}` : null,async (res,read) => {
                    if (!res.ok) throw httpFailure(res.status);
                    const encoding = res.headers.get('Content-Encoding');
                    if ((encoding && encoding !== 'identity') || res.headers.get('Content-Type')?.split(';')[0] !== frame.mime) {
                        throw new TransferFailure('format');
                    }
                    if (res.status === 200) job.offset = 0; // A proxy ignored Range. Never concatenate a whole response.
                    else if (res.status !== 206 || !start || res.headers.get('Content-Range') !== `bytes ${start}-${end}/${frame.bytes}`) {
                        throw new TransferFailure('format');
                    }
                    await read(frame.bytes-job.offset,chunk => { job.bytes.set(chunk,job.offset); job.offset += chunk.length; });
                    if (job.offset !== frame.bytes) throw new TransferFailure('network');
                });
            },load.signal,4);
            const img = await decodeImage(new Blob([job.bytes],{type:frame.mime})).catch(()=>{ throw new TransferFailure('decode'); });
            if (previewTransfer === job) previewTransfer = null;
            try {
                if (ticket !== renderVersion || !options.canEdit()) return;
                if (img.width !== frame.width || img.height !== frame.height) throw new TransferFailure('format');
                fit(img.width,img.height);
                background.drawImage(img,0,0,paper.width,paper.height);
            } finally { img.close?.(); }
        }
        const toBlob = (canvas,type,quality) => new Promise(resolve=>canvas.toBlob(resolve,type,quality));
        async function encodePreview(input) {
            // The white paper layer only. Ink, pointers and the shared crop stay separate.
            // Prefer legibility over aggressive compression, with a hard byte ceiling.
            const canvas = document.createElement('canvas');
            const ctx = canvas.getContext('2d',{alpha:false});
            for (const [edge,quality] of [[1440,.8],[1200,.68],[960,.57],[720,.48],[512,.42],[384,.37]]) {
                const scale = Math.min(1,edge/Math.max(input.width,input.height));
                canvas.width = Math.max(1,Math.round(input.width*scale));
                canvas.height = Math.max(1,Math.round(input.height*scale));
                ctx.fillStyle = '#fff'; ctx.fillRect(0,0,canvas.width,canvas.height);
                ctx.drawImage(input,0,0,canvas.width,canvas.height);
                let blob = await toBlob(canvas,'image/webp',quality);
                if (blob?.type !== 'image/webp') blob = await toBlob(canvas,'image/jpeg',quality);
                if (blob && blob.size > 0 && blob.size <= previewLimit && ['image/webp','image/jpeg'].includes(blob.type)) return blob;
            }
            return null;
        }
        async function pdfPreview(pdf, file, n, current, signal) {
            const page = await file.getPage(n);
            if (!current()) return null;
            const v = page.getViewport({scale:1});
            const viewport = page.getViewport({scale:Math.min(2,previewSide/Math.max(v.width,v.height))});
            const surface = document.createElement('canvas');
            surface.width = Math.max(1,Math.floor(viewport.width)); surface.height = Math.max(1,Math.floor(viewport.height));
            const task = page.render({canvasContext:surface.getContext('2d',{alpha:false}),viewport,annotationMode:pdf.AnnotationMode.DISABLE});
            const cancel = () => task.cancel();
            signal?.addEventListener('abort',cancel,{once:true});
            try { await task.promise; }
            finally { signal?.removeEventListener('abort',cancel); page.cleanup(); }
            return current() ? encodePreview(surface) : null;
        }
        function cachePreview(doc, page, preview) {
            if (!preview || !doc) return;
            const key = `${doc}/${page}`;
            encodedPages.delete(key);
            if (encodedPages.size >= 12) encodedPages.delete(encodedPages.keys().next().value);
            encodedPages.set(key,preview);
        }
        const missingPreview = () => pageDelivery && !!data?.doc && data.preview === null;
        async function publishPreview(view, scope, ticket) {
            if (!previewPublisher || !controlsView() || view.preview !== null) return;
            const key = `${scope.epoch}/${scope.sid}/${view.rev}/${view.doc.id}/${view.page}`;
            if (previewKey === key) return;
            previewKey = key;
            const current = () => ticket === renderVersion && options.canEdit() && controlsView()
                && data?.rev === view.rev && !data.preview;
            try {
                const preview = encodedPages.get(`${view.doc.id}/${view.page}`) || await encodePreview(paper);
                if (preview && current()) {
                    cachePreview(view.doc.id,view.page,preview);
                    const send = () => options.send('board-preview',{board:view.rev,doc:view.doc.id,page:view.page},null,preview);
                    try { await send(); }
                    catch (error) {
                        if (!ambiguous(error) || !current()) return;
                        await new Promise(resolve => setTimeout(resolve,500));
                        if (current()) await send(); // Idempotent, still scoped to this revision and page.
                    }
                }
            } catch { /* Original remains available; a stale publication cannot replace the current page. */ }
        }
        async function show(view, scope, waited = false, originalOnly = false) {
            cancelRender();
            const ticket = renderVersion;
            const docTicket = documentVersion;
            fileRetry.hidden = true; allowOnlineRetry = false;
            stage.classList.toggle('has-document', !!view.doc);
            if (originalLink) {
                originalLink.hidden = !view.doc || !pageDelivery || view.doc.source === 'official';
                if (!originalLink.hidden) originalLink.href = documentURL(view.doc,scope);
                else originalLink.removeAttribute('href');
            }
            if (!view.doc) return;
            const doc = view.doc;
            const previewOnly = doc.source === 'official' && !controlsView();
            try {
                if (previewOnly) {
                    if (view.preview) return await loadPreview(view,scope,ticket);
                    fileRetry.hidden = false;
                    return; // Official originals are served only to the active presenter.
                }
                if (pageDelivery && !controlsView() && !originalOnly && 'preview' in view) {
                    if (view.preview) return await loadPreview(view,scope,ticket);
                    if (!waited) {
                        // Wait only when using the new page protocol. A legacy file,
                        // takeover or unsupported encoder may not have a preview yet.
                        pageWait = setTimeout(() => {
                            if (ticket === renderVersion && options.canEdit()) show(data,transport,true);
                        },3200);
                        return;
                    }
                }
                if (doc.mime === 'application/pdf') {
                    const pdf = await pdfLib();
                    if (docTicket !== documentVersion || ticket !== renderVersion) return;
                    const file = await activePDF(pdf,doc,scope);
                    if (ticket !== renderVersion) return;
                    if (view.page > file.numPages) throw new Error('Invalid PDF page');
                    const page = await file.getPage(view.page);
                    if (ticket !== renderVersion) return;
                    const base = page.getViewport({scale:1});
                    const scale = fit(base.width,base.height);
                    const task = page.render({canvasContext:background,viewport:page.getViewport({scale}),annotationMode:pdf.AnnotationMode.DISABLE});
                    rendering = task;
                    await task.promise;
                    if (rendering === task) rendering = null;
                    if (ticket === renderVersion) page.cleanup();
                } else {
                    const local = localOriginal?.id === doc.id ? localOriginal.image : null;
                    if (!local && !imageFile) {
                        const ctrl = new AbortController(); imageLoad = ctrl;
                        const res = await fetch(documentURL(doc,scope),{credentials:'same-origin',cache:'no-store',signal:ctrl.signal,priority:'low',redirect:'error'});
                        if (!res.ok) throw httpFailure(res.status);
                        const blob = await res.blob();
                        const img = await decodeImage(blob);
                        if (docTicket !== documentVersion || ticket !== renderVersion) { img.close?.(); return; }
                        imageFile = img;
                    }
                    const img = local || imageFile;
                    fit(img.width,img.height);
                    background.drawImage(img,0,0,paper.width,paper.height);
                }
                if (ticket === renderVersion) publishPreview(view,scope,ticket);
            } catch (err) {
                if (ticket !== renderVersion || err?.name === 'RenderingCancelledException') return;
                // A complete but undecodable image (e.g. a browser without WebP)
                // can use the legacy renderer. A broken link never triggers this.
                if (!previewOnly && !originalOnly && err?.kind === 'decode') return show(view,scope,true,true);
                documentFailed(err);
            }
        }
        async function decodeImage(blob) {
            if ('createImageBitmap' in window) return await window.createImageBitmap(blob);
            const src = URL.createObjectURL(blob);
            try {
                return await new Promise((resolve,reject) => {
                    const img = new Image(); img.onload = () => resolve(img); img.onerror = reject; img.src = src;
                });
            } finally { URL.revokeObjectURL(src); }
        }
        function toolState() {
            const ready = editable();
            el('ink-tools').hidden = !staff && !canWrite();
            stage.classList.toggle('editable', ready);
            stage.classList.toggle('erasing',ready && tool === 'erase');
            if (!ready) tip.hidden = true;
            el('eraser').hidden = !staff && !canWrite();
            for (const id of ['pen','eraser','ink-color','ink-size']) el(id).disabled = !ready;
            for (const id of ['board-undo','board-redo']) {
                const button = el(id);
                if (button) { button.hidden = !ordered(); button.disabled = !ready; }
            }
            viewport.dataset.ink = ready ? 'yes' : 'no';
            zoomLabels();
            dragState();
            if (!staff) return;
            const teacher = controlsView(), navigate = canNavigate();
            for (const id of ['board-laser','board-clear']) el(id).disabled = !ready;
            el('pan').hidden = el('board-pages').hidden = el('toggle-files').hidden = !teacher;
            if (!teacher) {
                el('board-files').hidden = true;
                el('toggle-files').setAttribute('aria-expanded','false');
            }
            for (const id of ['pan','toggle-files','board-file','board-doc']) el(id).disabled = !navigate;
            el('board-upload').querySelector('button').disabled = !navigate;
            const pages = data?.doc?.pages || 1;
            const n = data?.page || 1;
            el('page-number').max = String(pages);
            el('page-number').disabled = el('page-go').disabled = !navigate || pages === 1;
            el('page-prev').disabled = !navigate || n <= 1;
            el('page-next').disabled = !navigate || n >= pages;
            if (bookStatus) fileState(navigate);
        }
        const sameTransport = scope => transport && scope.lesson === transport.lesson && scope.epoch === transport.epoch && scope.sid === transport.sid;
        const pendingBook = status => ['queued','fetching','staged'].includes(status);
        function fileState(navigate) {
            const b = data?.book;
            const status = b?.status;
            const year = b ? b.year.replace(/[0-9]/g,n=>'۰۱۲۳۴۵۶۷۸۹'[n]) : '';
            let text = '';
            if (status === 'queued' || status === 'fetching') text = `دریافت کتاب ${year}: ${b.name} · کلاس و فایل‌های دیگر آماده‌اند.`;
            if (status === 'staged') text = `آماده‌سازی صفحهٔ اول: ${b.name}`;
            if (status === 'failed' || status === 'unmapped') text = `کتاب ${year}: ${b.reason} از «فایل‌های کلاس» استفاده کن.`;
            if (status === 'ready') text = `کتاب پیش‌فرض ${year}: ${b.name} · فقط برای این زنگ`;
            bookStatus.hidden = !b || !text;
            if (bookStatus.textContent !== text) bookStatus.textContent = text;
            const hold = el('board-book-hold'), retryBook = el('board-book-retry'), save = el('board-resource-save');
            hold.hidden = !pendingBook(status) || b.hold === true;
            retryBook.hidden = !['failed','unmapped'].includes(status) || !b.retry;
            el('board-book-actions').hidden = hold.hidden && retryBook.hidden;
            hold.disabled = retryBook.disabled = !navigate;
            resourcePanel.hidden = !b; // Friday practice is not a real class library.
            save.hidden = !b || !data?.doc || !!data.doc.source || resources.some(row=>row.id === data.doc.id);
            save.disabled = !navigate || libraryBusy;
            const row = resources.find(row=>row.id === el('board-resource').value);
            el('board-resource-use').disabled = !navigate || libraryBusy || !row;
            el('board-resource-remove').hidden = !row?.remove;
            el('board-resource-remove').disabled = !navigate || libraryBusy;
        }
        function resetFilePanel() {
            stopPDF(bookTask?.pdf);
            bookTask = null; bookNextAt = 0;
            lastPages.clear();
            if (resourcePanel) replaceResources([]);
        }
        function replaceResources(rows) {
            resources = rows;
            const select = el('board-resource'), previous = select.value;
            const choice = (id,name) => { const opt = document.createElement('option'); opt.value = id; opt.textContent = name; return opt; };
            select.replaceChildren(choice('', rows.length ? 'فایل را انتخاب کن' : 'هنوز فایلی ذخیره نشده'),...rows.map(row=>choice(row.id,row.name)));
            select.value = rows.some(row=>row.id === previous) ? previous : '';
        }
        async function resourcesAction(action, doc) {
            if (!canNavigate() || !data.book || libraryBusy) return;
            const scope = transport;
            libraryBusy = true; toolState();
            try {
                const reply = await options.send(action,doc ? {doc} : {});
                if (sameTransport(scope) && controlsView() && Array.isArray(reply.resources)) replaceResources(reply.resources);
            } catch (error) {
                if (sameTransport(scope)) message(options.explain(error));
            } finally { libraryBusy = false; toolState(); }
        }
        async function loadDefaultBook(view, scope) {
            const book = view.book;
            if (!bookStatus || !sameTransport(scope) || data !== view || !controlsView() || !options.canEdit() || !book || bookTask || performance.now() < bookNextAt) return;
            if (book.status === 'queued') {
                const task = bookTask = {};
                let delay = 400;
                try { await options.send('book-import',{}); }
                catch { delay = 6000 + Math.random()*1800; } // One bounded transfer slot per school.
                finally { if (bookTask === task) { bookTask = null; bookNextAt = performance.now()+delay; } }
                return;
            }
            if (book.status !== 'staged' || !book.id) return;
            const task = bookTask = {};
            const current = () => bookTask === task && sameTransport(scope) && options.canEdit() && controlsView()
                && data?.book?.id === book.id && data.book.status === 'staged';
            let timer, preview, pages;
            try {
                try {
                    if (!previewPublisher) throw new Error('Page preview unavailable');
                    const pdf = await pdfLib();
                    if (!current()) return;
                    const controller = new AbortController();
                    const failed = new Promise((_,reject) => {
                        task.pdf = {controller,queue:[],cache:newRanges(),strict:true,failed:reject};
                        timer = setTimeout(() => reject(new Error('Book preview timed out')),65000);
                    });
                    const first = async () => {
                        const file = await openPDF(pdf,documentURL(book,{...scope,book:'1'}),book.bytes,task.pdf);
                        if (!current()) return null;
                        pages = file.numPages;
                        return pages > 0 && pages <= 3000 ? pdfPreview(pdf,file,1,current,controller.signal) : null;
                    };
                    preview = await Promise.race([first(),failed]);
                    if (!preview) throw new Error('Book preview unavailable');
                } catch {
                    if (current()) await options.send('book-reject',{book:book.id});
                    return;
                }
                if (!current()) return;
                cachePreview(book.id,1,preview);
                // Honor a gesture or a file selection which hasn't reached PHP yet.
                const hold = busy || pointer !== null || candidate || pending.length || writing || retry;
                await options.send('book-accept',{book:book.id,pages,hold:hold ? '1' : '0'},null,preview);
            } catch (error) {
                if (current() && error.status !== 409) message(options.explain(error));
            } finally {
                clearTimeout(timer); stopPDF(task.pdf);
                if (bookTask === task) { bookTask = null; bookNextAt = performance.now()+3000; }
            }
        }
        function recover() {
            if (options.rasterOnly) message('ترتیب تاریخچهٔ تخته معتبر نیست.');
            resnapshot = true;
            stopPlayback(true); clearRemoteCues(); toolState();
            return false;
        }
        function contiguous(next, from) {
            if (!Number.isSafeInteger(next.head) || !Number.isSafeInteger(next.rev) || next.rev < 1
                || !Number.isSafeInteger(next.cursor) || next.cursor < from || next.head < next.cursor
                || !!next.more !== (next.cursor < next.head)) return false;
            if (next.ops != null && !Array.isArray(next.ops)) return false;
            for (const op of next.ops || []) {
                if (!op || op.from !== from || !Number.isSafeInteger(op.seq) || op.seq <= from || op.seq > next.cursor) return false;
                from = op.seq;
            }
            return from === next.cursor;
        }
        function sync(next, scope, requestedAt = performance.now()) {
            if (!next) return;
            const versioned = 'head' in next;
            const rival = transport && (transport.lesson !== scope.lesson || transport.epoch !== scope.epoch || transport.sid !== scope.sid);
            const resetPage = next.reset || !data || next.rev !== data.rev || rival;
            if (next.checkpoint && !('doc' in next)) return recover();
            if (!('doc' in next)) {
                // Compact deltas carry no document metadata; never borrow it from a different SID or page.
                if (resetPage) return versioned ? recover() : undefined;
                next = {...next,doc:data.doc,page:data.page,docs:data.docs,ops:next.ops || []};
            }
            if (versioned && (!contiguous(next, resetPage ? 0 : cursor) || (resnapshot && !next.reset)
                || (!resetPage && ((next.viewSeq ?? 0) < (data.viewSeq ?? 0) || next.page !== data.page || next.doc?.id !== data.doc?.id))
                || (!options.rasterOnly && next.write && !data?.write && !Number.isSafeInteger(next.writeSeq)))) return recover();
            const reloadDoc = rival || next.doc?.id !== data?.doc?.id;
            const changedPreview = pageDelivery && (!next.navigate && next.preview?.id !== data?.preview?.id
                || !!next.navigate !== !!data?.navigate);
            const changedPaper = !data || reloadDoc || next.page !== data.page || changedPreview;
            const catchingUp = data?.more || next.more;
            const revoked = !staff && data?.write === true && next.write !== true;
            const wasNavigating = controlsView();
            const shared = checkedView(next.view), viewChanged = !sameView(shared,framing);
            const keepDraft = versioned && data && !rival && data.rev === next.rev && !rebaseWrites && !revoked && next.head >= cursor;
            if (resetPage) {
                if (keepDraft) {
                    stopPlayback(); clearLabels(); clearRemoteCues();
                    ops = []; removed.clear(); undone.clear();
                } else {
                    if (versioned && (pending.length || retry || sent.some(row=>row.until === null))) {
                        message('بخش تأییدنشدهٔ قلم روی صفحه یا اتصال قبلی باقی ماند.');
                    }
                    wipeInk();
                    serial = next.writeSeq ?? 0;
                }
                resnapshot = rebaseWrites = false;
            } else if (revoked) {
                // Keep confirmed ink; discard unsent strokes and make any old ACK harmless.
                generation++;
                clearTimeout(writeTimer); writeTimer = undefined;
                pending = []; sent = []; retry = null; pointerEnd(false); clearRemoteCues();
                rebaseWrites = true;
            }
            if (!resetPage && rebaseWrites && !data?.write && next.write && Number.isSafeInteger(next.writeSeq)) {
                serial = next.writeSeq; rebaseWrites = false;
            }
            if (next.presenter?.sid !== data?.presenter?.sid) clearRemoteCues();
            transport = scope;
            data = next;
            framing = shared;
            const restoringView = controlsView() && (changedPaper || !wasNavigating);
            if (restoringView) zoomLevel = framing.zoom/100;
            if (!controlsView() && (wasNavigating || viewChanged)) {
                // The coordinate transform must not change underneath a continuous pen path.
                stopGestures();
                if (tool === 'pan') setTool('pen');
            }
            cursor = next.cursor;
            const dropped = prune();
            receive(next.ops);
            if (hiddenStroke(stroke?.style?.id)) pointerEnd();
            for (const [id,cue] of labels) if (hiddenStroke(cue.id)) {
                clearTimeout(cue.timer); cue.label.remove(); labels.delete(id);
            }
            showRemoteLaser(next.rev < targetRev ? null : next.laser, requestedAt);
            if (rival) { encodedPages.clear(); resetFilePanel(); }
            if (wasNavigating && !controlsView()) resetFilePanel();
            if (rival || (localOriginal && next.rev >= localOriginal.rev && next.doc?.id !== localOriginal.id)) forgetLocalOriginal();
            if (reloadDoc || changedPreview) clearDocument();
            else if (changedPaper) { clearImage(); previewTransfer = null; }
            let paperReady;
            if (changedPaper) {
                blankPaper(next.doc);
                paperReady = show(next,scope);
            } else if (resetPage || revoked || dropped || (next.ops.length && (pending.length || sent.length || next.ops.some(op => op.tool !== 'pen')))) {
                redraw();
                if (!resetPage && !catchingUp && !document.hidden) lastWriters(next.ops);
            }
            else if (next.ops.length) presentInk(next, catchingUp);
            if (!changedPaper && (wasNavigating !== controlsView() || (!controlsView() && viewChanged))) fitView();
            if (restoringView) {
                const [l,t,r,b] = framing.crop;
                focusAt([(l+r)/20000,(t+b)/20000]);
            }
            const caption = next.doc ? pageNumber.format(next.page) : '';
            if (el('board-page-label').textContent !== caption) el('board-page-label').textContent = caption;
            el('board-footer').hidden = !caption;
            if (controlsView()) {
                if (next.doc) lastPages.set(next.doc.id,next.page);
                const book = next.book?.doc;
                const docs = book && !next.docs.some(d=>d.id === book.id) ? [...next.docs,book] : next.docs;
                const stamp = docs.map(d => d.id).join(',');
                const select = el('board-doc');
                if (stamp !== docsKey) {
                    docsKey = stamp;
                    const blank = document.createElement('option'); blank.value=''; blank.textContent='تختهٔ خالی';
                    select.replaceChildren(blank,...docs.map(d => {
                        const opt = document.createElement('option'); opt.value=d.id;
                        opt.textContent = d.source === 'official' ? `کتاب پیش‌فرض · ${d.name}` : d.name;
                        return opt;
                    }));
                }
                select.value = next.doc?.id || '';
                if (resetPage || document.activeElement !== el('page-number')) el('page-number').value = String(next.page);
            }
            toolState(); scheduleWrite();
            if (next.book && next.navigate) queueMicrotask(() => { void loadDefaultBook(next,scope); });
            // A fast-forwarded archive must wait for the selected page, not capture
            // a blank canvas at the time when the live UI would still be loading it.
            return paperReady;
        }
        function reset() {
            data = transport = null; zoomLevel = 1; framing = fullView;
            cancelAnimationFrame(viewFrame); viewFrame = undefined;
            wipeInk(); clearDocument(); forgetLocalOriginal(); resetFilePanel(); encodedPages.clear(); previewKey = null; fileRetry.hidden = true;
            if (originalLink) { originalLink.hidden = true; originalLink.removeAttribute('href'); }
            stage.classList.remove('has-document');
            fit(1600,1000);
            if (card.classList.contains('expanded')) setExpanded(false);
            el('board-page-label').textContent = ''; el('board-footer').hidden = true; toolState();
        }
        function retryActivePage() {
            if (!data?.doc || !transport || !options.canEdit() || fileRetry.hidden) return;
            show(data,transport,true);
        }
        loadFile.addEventListener('click',retryActivePage);
        window.addEventListener?.('online',() => { if (allowOnlineRetry) retryActivePage(); });
        function setExpanded(expand) {
            const anchor = controlsView() ? relative(center()) : null;
            stopGestures();
            card.classList.toggle('expanded',expand);
            options.onExpand(expand);
            for (const node of root.querySelectorAll('.room-top, .staff-actions, .receive-tools, .screen-panel, .speaker-strip, .camera-strip, .room-side')) node.inert = expand;
            const btn = el('board-expand');
            btn.setAttribute('aria-pressed',String(expand));
            btn.setAttribute('aria-label', expand ? 'بازگشت به کلاس' : 'نمای بزرگ تخته');
            btn.title = expand ? 'بازگشت به کلاس' : 'نمای بزرگ تخته';
            fitView();
            if (anchor) focusAt(anchor);
            if (expand) btn.focus({preventScroll:true});
        }
        el('board-expand').addEventListener('click', () => setExpanded(!card.classList.contains('expanded')));
        card.addEventListener('keydown', e => {
            if (e.key !== 'Escape') return;
            const wakeControl = el('wake-control');
            if (wakeControl?.open) { wakeControl.open = false; wakeControl.querySelector('summary').focus(); }
            else setExpanded(false);
        });
        zoom?.addEventListener('click', () => setZoom(1));
        zoomOut?.addEventListener('click', () => stepZoom(-1));
        zoomIn?.addEventListener('click', () => stepZoom(1));
        if (!options.rasterOnly) {
            if ('ResizeObserver' in window) new ResizeObserver(fitView).observe(viewport);
            else window.addEventListener('resize', fitView);
            viewport.addEventListener('scroll', queueView, {passive:true});
        }
        fitView();

        if (staff) {
            const files = el('board-files'), toggle = el('toggle-files');
            toggle.addEventListener('click', () => {
                if (!canNavigate()) return;
                files.hidden = !files.hidden;
                toggle.setAttribute('aria-expanded', String(!files.hidden));
                if (!files.hidden && resourcePanel) void resourcesAction('resources');
            });
        }
        function setTool(value) {
            if (value === 'pan' && !canNavigate()) return;
            pointerEnd();
            tool = value;
            el('pen').setAttribute('aria-pressed',String(value==='pen'));
            el('eraser').setAttribute('aria-pressed',String(value==='erase'));
            el('board-laser')?.setAttribute('aria-pressed',String(value==='laser'));
            el('pan')?.setAttribute('aria-pressed',String(value==='pan'));
            stage.classList.toggle('pan',value==='pan');
            toolState();
        }
        function xy(event, r) {
            const limit = n => Math.round(Math.max(0,Math.min(1,n))*10000);
            return [limit((event.clientX-r.left)/r.width),limit((event.clientY-r.top)/r.height)];
        }
        function aim(point, type) {
            tip.hidden = false;
            tip.classList.toggle('touch',type === 'touch');
            tip.style.left = `${point[0]/100}%`;
            tip.style.top = `${point[1]/100}%`;
            options.publishCue?.('c',data.rev,[[...point,0]]);
        }
        function erase(a, b, rect, type) {
            const draft = drafts();
            const hidden = collectRemoved(new Set([...removed,...undone]), draft);
            let changed = false;
            for (const op of [...ops,...draft]) {
                if (op.tool !== 'pen' || !op.id || (!staff && (!data.owner || !op.id.startsWith(data.owner))) || hidden.has(op.id) || !touches(op,a,b,rect,type==='touch' ? 19 : 14)) continue;
                let tail = last(pending);
                if (tail?.tool !== 'erase-stroke' || tail.targets.length >= eraseSize || (stroke.erasures && !stroke.erasures.has(tail))) {
                    if (!queuedSlot()) break;
                    tail = {tool:'erase-stroke',targets:[]};
                    pending.push(tail);
                    stroke.erasures?.add(tail);
                }
                tail.targets.push(op.id);
                hidden.add(op.id);
                changed = true;
            }
            if (changed) { redraw(); scheduleWrite(); }
        }
        function laserPoint(point) {
            const now = performance.now(), samples = localLaser.samples;
            while (samples[0]?.[2] <= now) samples.shift();
            const end = [...point, now+laserTtl];
            // Retain the start of even a very short sweep; replace its newest point within each sample interval.
            if (samples.length >= 2 && end[2] - samples[samples.length-2][2] < laserSampleMs) samples[samples.length-1] = end;
            else { samples.push(end); if (samples.length > laserLimit) samples.shift(); }
            options.publishCue?.('l',data.rev,laserPoints(now));
            if (!aimPending) options.aimSoon(); // Also keep the existing HTTP mirror for fallback/recording.
            aimPending = {at:now, rev:data.rev};
            animateLaser();
        }
        function laserPoints(now) {
            return localLaser.samples.filter(([, , expires]) => expires > now)
                .map(([x,y,expires]) => [x,y,Math.max(0,Math.floor(now + laserTtl - expires))]);
        }
        function takeAim() {
            const item = aimPending;
            aimPending = null;
            const now = performance.now();
            if (!staff || !editable() || item?.rev !== data.rev || now-item.at > 850) return {};
            const points = laserPoints(now);
            return points.length ? {aim:points} : {};
        }
        function beginStroke(id, type, point, rect, mode = tool) {
            if (!editable() || pointer !== null || mode === 'pan' || (mode === 'pen' && !queuedSlot())) return;
            stopPlayback(true);
            pointer = id; pointerType = type;
            stroke = {last:point,mode,part:0};
            if (mode === 'erase') {
                if (type === 'touch') stroke.erasures = new Set();
                aim(point,type); erase(point,point,rect,type);
            } else if (mode === 'laser') {
                localLaser.samples = []; // A new gesture must never bridge to the end of the previous one.
                laserPoint(point);
            } else {
                const raw = Array.from(crypto.getRandomValues(new Uint8Array(16)), n => n.toString(16).padStart(2,'0')).join('');
                const id = data.owner ? data.owner + raw.slice(16) : raw;
                stroke.style = {tool:'pen',id,color:el('ink-color').value,size:Number(el('ink-size').value)};
                const op = {...stroke.style,points:[point],...(ordered() ? {part:0} : {})};
                pending.push(op); paint(op); scheduleWrite();
            }
        }
        function penPoint(point) {
            const before = stroke.last, style = stroke.style;
            if (Math.hypot(point[0]-before[0],point[1]-before[1]) < 12) return;
            let tail = last(pending);
            if (tail?.id !== style.id || tail.points.length >= packetSize) {
                if (!queuedSlot()) return;
                tail = {...style,points:[before],...(ordered() ? {part:++stroke.part} : {})};
                pending.push(tail);
            }
            tail.points.push(point); bounds.delete(tail);
            stroke.last = point;
            paint({...style,points:[before,point]}); scheduleWrite();
            options.publishCue?.('c',data.rev,[[...point,0]]);
        }
        function inkPoint(point, rect) {
            if (!stroke) return;
            if (stroke.mode === 'erase') {
                const before = stroke.last; stroke.last = point;
                aim(point,pointerType);
                if (!samePoint(before,point)) erase(before,point,rect,pointerType);
            } else if (stroke.mode === 'laser') {
                if (!samePoint(stroke.last,point)) { stroke.last = point; laserPoint(point); }
            } else penPoint(point);
        }
        function beginDrag(event) {
            const [x,y] = at(event);
            drag = {id:event.pointerId,x:x+viewport.scrollLeft,y:y+viewport.scrollTop};
            dragState();
        }
        function moveDrag(event) {
            if (!canNavigate()) return;
            viewport.scrollLeft = drag.x-event.clientX;
            viewport.scrollTop = drag.y-event.clientY;
        }
        function pair(ids) {
            const [a,b] = ids.map(id => contacts.get(id));
            return {point:[(a[0]+b[0])/2,(a[1]+b[1])/2], distance:Math.max(12,Math.hypot(a[0]-b[0],a[1]-b[1]))};
        }
        function beginPinch() {
            cancelAnimationFrame(pinchFrame); pinchFrame = undefined;
            drag = null; touchBlocked = true;
            abandonUnsentTouch(); pointerEnd(); aimPending = null; clearTrail(localLaser);
            if (canNavigate()) {
                const ids = [...contacts.keys()].slice(0,2), sample = pair(ids);
                pinch = {ids, level:zoomLevel, distance:sample.distance, anchor:relative(sample.point), zooming:false};
            }
            dragState();
        }
        function movePinch() {
            if (pinchFrame !== undefined) return;
            pinchFrame = requestAnimationFrame(() => {
                pinchFrame = undefined;
                if (!pinch) return;
                const sample = pair(pinch.ids);
                const ratio = sample.distance / pinch.distance;
                pinch.zooming ||= Math.abs(ratio-1) > .035; // Two-finger panning shouldn't jitter the scale.
                setZoom(pinch.level * (pinch.zooming ? ratio : 1), sample.point, pinch.anchor);
            });
        }
        function drawingTarget(event) { return event.target === ink; }
        function grab(event) {
            const target = event.target?.setPointerCapture ? event.target : viewport;
            target.setPointerCapture?.(event.pointerId);
            event.preventDefault();
        }
        function start(event) {
            const type = event.pointerType, id = event.pointerId;
            if (type === 'touch') {
                if (pointerType === 'pen' || performance.now() < penUntil || (!editable() && !canNavigate())) return;
                if (!contacts.size) touchBlocked = false;
                contacts.set(id,at(event)); grab(event);
                if (!pinch && contacts.size >= 2 && pointerType !== 'pen') { beginPinch(); return; }
                if (touchBlocked || pointer !== null) return;
                if (tool === 'pan' || !drawingTarget(event)) { if (canDrag()) beginDrag(event); return; }
                const rect = ink.getBoundingClientRect();
                if (!rect.width || !rect.height) return;
                if (tool === 'laser') beginStroke(id,type,xy(event,rect),rect);
                else candidate = {id, at:performance.now(), start:at(event), first:xy(event,rect), trail:[]};
                return;
            }
            const buttonErase = type === 'pen' && (event.button === 5 || (event.buttons & 32) !== 0);
            if (event.button !== 0 && event.button !== 1 && !buttonErase) return;
            if (type === 'pen') {
                penUntil = performance.now() + 420;
                if (contacts.size && pointerType !== 'pen') stopGestures();
            }
            if (event.button === 1 || space || !editable() || tool === 'pan' || !drawingTarget(event)) {
                if (canDrag() && pointer === null) { grab(event); beginDrag(event); }
                else if (event.button === 1) event.preventDefault();
                return;
            }
            const rect = ink.getBoundingClientRect();
            if (pointer !== null || !rect.width || !rect.height) return;
            grab(event);
            beginStroke(id,type,xy(event,rect),rect,buttonErase ? 'erase' : tool);
        }
        function commitTouch(id, rect) {
            if (!candidate || candidate.id !== id) return;
            const {first,trail} = candidate;
            candidate = null;
            beginStroke(id,'touch',first,rect);
            for (const point of trail) inkPoint(point,rect);
        }
        function move(event) {
            const id = event.pointerId, type = event.pointerType;
            if (type === 'touch') {
                if (!contacts.has(id)) return;
                contacts.set(id,at(event));
                if (pinch) { if (pinch.ids.includes(id)) movePinch(); return; }
                if (touchBlocked || pointerType === 'pen') return;
            }
            if (drag?.id === id) { moveDrag(event); return; }
            if (!editable() || tool === 'pan') return;
            if (type === 'pen') penUntil = performance.now() + 420;
            if (pointer !== id && candidate?.id !== id && !(type !== 'touch' && drawingTarget(event))) return;
            const rect = ink.getBoundingClientRect();
            if (!rect.width || !rect.height) return;
            if (candidate?.id === id) {
                const [x,y] = candidate.start;
                if (Math.hypot(event.clientX-x,event.clientY-y) < 6 && !candidate.trail.length) return;
                if (candidate.trail.length < 12) candidate.trail.push(xy(event,rect));
                if (performance.now() - candidate.at >= 120) commitTouch(id,rect);
            }
            if (pointer === id && stroke) {
                const samples = event.getCoalescedEvents?.();
                for (const sample of samples?.length ? samples : [event]) inkPoint(xy(sample,rect),rect);
            } else if (type !== 'touch' && drawingTarget(event)) {
                const point = xy(event,rect);
                if (tool === 'erase') aim(point,type);
                else if (tool === 'pen') options.publishCue?.('c',data.rev,[[...point,0]]);
            }
        }
        function done(event) {
            const id = event.pointerId;
            if (event.pointerType === 'pen') penUntil = performance.now() + 420;
            if (event.type === 'pointerup' && !touchBlocked && candidate?.id === id && editable()) {
                const rect = ink.getBoundingClientRect();
                if (rect.width && rect.height) commitTouch(id,rect);
            }
            if (pointer === id) {
                if (event.type === 'pointerup') move(event);
                pointerEnd();
            }
            if (candidate?.id === id) candidate = null;
            if (drag?.id === id) { drag = null; dragState(); }
            if (!contacts.delete(id)) return;
            if (pinch?.ids.includes(id)) {
                cancelAnimationFrame(pinchFrame); pinchFrame = undefined;
                pinch = null;
                if (contacts.size >= 2) beginPinch();
                else dragState();
            }
            if (!contacts.size) touchBlocked = false;
        }
        viewport.addEventListener('pointerdown',start);
        viewport.addEventListener('pointermove',move);
        for (const type of ['pointerup','pointercancel','lostpointercapture']) viewport.addEventListener(type,done);
        viewport.addEventListener('pointerleave',() => { if (pointer === null) tip.hidden = true; });
        viewport.addEventListener('wheel',event => {
            if (!event.ctrlKey || !event.deltaY) return;
            event.preventDefault();
            setZoom(zoomLevel*Math.exp(clamp(-event.deltaY*.003,-.22,.22)),at(event));
        }, {passive:false});
        viewport.addEventListener('keydown',event => {
            if (!canNavigate()) return;
            if (event.code === 'Space') { event.preventDefault(); space = true; dragState(); }
            if (event.key === '+' || event.key === '=') { event.preventDefault(); stepZoom(1); }
            if (event.key === '-') { event.preventDefault(); stepZoom(-1); }
        });
        viewport.addEventListener('keyup',event => { if (event.code === 'Space') { space = false; dragState(); } });
        viewport.addEventListener('blur',() => { space = false; dragState(); });
        document.addEventListener('visibilitychange',() => { if (document.hidden) { stopGestures(); stopPlayback(true); clearLabels(); clearPointers(); } });
        el('pen').addEventListener('click',() => setTool('pen'));
        el('eraser').addEventListener('click',() => setTool('erase'));
        el('board-laser')?.addEventListener('click',() => setTool('laser'));
        el('pan')?.addEventListener('click',() => setTool('pan'));
        for (const tool of ['undo','redo']) el(`board-${tool}`)?.addEventListener('click', () => {
            if (!ordered() || !editable() || !queuedSlot()) return;
            pointerEnd();
            pending.push({tool}); scheduleWrite();
        });
        if (staff) {
            async function act(work, navigate = false) {
                if (!editable() || (navigate && !canNavigate())) return;
                const stamp = generation;
                busy = true; pointerEnd(); aimPending = null; clearTrail(localLaser); toolState();
                try {
                    // Commit the last drawn points on this page before changing the revision.
                    while (stamp === generation && options.canEdit() && (writing || pending.length || retry)) {
                        const accepted = await (writing || write());
                        if (!accepted) { message('اول منتظر تأیید نوشته‌های همین صفحه بمان.'); return; }
                    }
                    const current = () => stamp === generation && options.canEdit() && (!navigate || controlsView());
                    if (!current()) return;
                    const result = await work(current);
                    if (stamp === generation && result?.boardRev) targetRev = result.boardRev;
                } catch (e) { if (stamp === generation) message(options.explain(e)); }
                finally { busy = false; toolState(); scheduleWrite(); }
            }
            function changePage(action, fields, navigate = false) {
                act(async current => {
                    const input = {board:data.rev,...fields};
                    let preview = action === 'board-page' ? encodedPages.get(`${fields.doc}/${fields.page}`) : null;
                    const stillHere = () => current() && data?.rev === input.board;
                    if (!preview && action === 'board-page' && previewPublisher && 'preview' in data && fields.doc && data.doc?.id === fields.doc
                        && data.doc.mime === 'application/pdf' && data.page !== fields.page && fields.page > 0 && fields.page <= data.doc.pages) {
                        const doc = data.doc, scope = transport;
                        let timer;
                        const budget = new AbortController();
                        const preparing = () => !budget.signal.aborted && stillHere();
                        const prepare = async () => {
                            const pdf = await pdfLib();
                            if (!preparing()) return null;
                            const file = await activePDF(pdf,doc,scope);
                            return preparing() ? pdfPreview(pdf,file,fields.page,preparing,budget.signal) : null;
                        };
                        try {
                            // Prefer a single atomic page+image change. Never block navigation
                            // forever if the local renderer or its range source is unavailable.
                            preview = await Promise.race([prepare(),new Promise(resolve=>{timer=setTimeout(()=>{budget.abort(); resolve(null);},5500);})]);
                        } catch { /* The new active page can publish after its ordinary render instead. */ }
                        finally { clearTimeout(timer); }
                    }
                    if (!stillHere()) return;
                    if (action === 'board-page') cachePreview(fields.doc,fields.page,preview);
                    const send = () => options.send(action,input,null,preview);
                    try { return await send(); }
                    catch (error) {
                        if (preview && [413,415].includes(error.status) && stillHere()) return options.send(action,input);
                        if (!ordered() || !ambiguous(error)) throw error;
                        // Retry only this revision. A committed clear/page change advanced it,
                        // so a lost reply can never clear a later page or apply twice.
                        await new Promise(resolve => setTimeout(resolve,250));
                        if (stillHere()) return send();
                    }
                }, navigate);
            }
            function page(doc,n) { changePage('board-page',{doc,page:n}, true); }
            el('page-prev').addEventListener('click',() => page(data?.doc?.id || null,data.page-1));
            el('page-next').addEventListener('click',() => page(data?.doc?.id || null,data.page+1));
            el('page-go').addEventListener('click',() => page(data?.doc?.id || null,Number(el('page-number').value)));
            el('board-doc').addEventListener('change',e => page(e.target.value||null,lastPages.get(e.target.value)||1));
            if (bookStatus) {
                el('board-book-hold').addEventListener('click',() => act(() => options.send('book-hold',{}),true));
                el('board-book-retry').addEventListener('click',() => act(() => options.send('book-retry',{}),true));
                el('board-resource').addEventListener('change',toolState);
                el('board-resource-use').addEventListener('click',() => {
                    const doc = el('board-resource').value;
                    if (doc) act(() => options.send('resource-use',{doc,board:data.rev}),true);
                });
                el('board-resource-save').addEventListener('click',() => {
                    const doc = data?.doc;
                    if (doc && !doc.source && window.confirm('این فایل در منابع خصوصی همین کلاس برای زنگ‌های بعد بماند؟')) void resourcesAction('resource-save',doc.id);
                });
                el('board-resource-remove').addEventListener('click',() => {
                    const doc = el('board-resource').value;
                    if (doc && window.confirm('این فایل از منابع زنگ‌های بعد حذف شود؟ فایل‌های همین زنگ حذف نمی‌شوند.')) void resourcesAction('resource-remove',doc);
                });
            }
            el('board-clear').addEventListener('click',() => {
                if (window.confirm('فقط نوشته‌های همین صفحه پاک شود؟')) changePage('board-clear',{});
            });
            el('board-upload').addEventListener('submit',event => {
                event.preventDefault();
                act(async current => {
                    const field = el('board-file'), file = field.files[0];
                    if (!file) return;
                    if (file.size > 16*1024*1024) { message('حداکثر حجم هر فایل ۱۶ مگابایت است.'); return; }
                    if (pendingBook(data.book?.status) && !data.book.hold) await options.send('book-hold',{});
                    if (!current()) return;
                    const rev = data.rev;
                    let pages = 1, loading, original, image, preview, keep = false;
                    try {
                        if (file.type === 'application/pdf' || /\.pdf$/i.test(file.name)) {
                            const pdf = await pdfLib();
                            loading = pdf.getDocument({data:new Uint8Array(await file.arrayBuffer()),...pdfOptions()});
                            original = await loading.promise;
                            pages = original.numPages;
                            if (previewPublisher && 'preview' in data && current()) preview = await pdfPreview(pdf,original,1,current).catch(()=>null);
                        } else if (previewPublisher && 'preview' in data && current()) {
                            try {
                                image = await decodeImage(file);
                                preview = await encodePreview(image);
                            } catch { /* Upload validation handles the original format. */ }
                        }
                        if (!current()) return;
                        let result;
                        try { result = await options.send('upload',{board:rev,pages},file,preview); }
                        catch (error) {
                            if (!preview || ![413,415].includes(error.status) || !current()) throw error;
                            result = await options.send('upload',{board:rev,pages},file);
                        }
                        if (result?.docId && current()) cachePreview(result.docId,1,preview);
                        if (previewPublisher && (loading || image) && result?.docId && current()) {
                            forgetLocalOriginal();
                            localOriginal = {id:result.docId,rev:result.boardRev,task:loading,file:original,image};
                            keep = true;
                        }
                        field.value = '';
                        return result;
                    } finally {
                        if (!keep) { image?.close?.(); if (loading) await loading.destroy(); }
                    }
                }, true);
            });
        }
        toolState();
        return {position:() => resnapshot ? {board:0,ink:0} : {board:data?.rev || 0,ink:cursor},
            missingPreview,waitingForPreview:() => pageWait !== undefined,
            framing:() => framing,laser:() => remoteLaser.samples,takeView,takeAim,sync,reset,remoteCue,hasFastLaser};
    };
})();
