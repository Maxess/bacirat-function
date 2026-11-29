(() => {
    'use strict';
    const el = (id) => document.getElementById(id);
    class PublicError extends Error {
        constructor(message, status) { super(message); this.status = status; }
    }
    async function request(root, action, data = {}, {multipart = false, keepalive = false} = {}) {
        const ctl = new AbortController();
        const timeout = multipart ? (action === 'upload' ? 90000 : 18000) : action === 'board-sync' ? 2300 : action === 'board-ink' && Number.isSafeInteger(data.seq) ? 3000
            : action === 'book-import' ? 45000 : action === 'open' || action === 'ticket' || (action === 'status' && !data.sid) ? 14000 : 7000;
        const timer = setTimeout(() => ctl.abort(), timeout);
        try {
            const headers = {'X-Classroom-CSRF': root.dataset.csrf};
            let body;
            if (multipart) body = data;
            else { headers['Content-Type'] = 'application/json'; body = JSON.stringify({action, ...data}); }
            const priority = ['status','open','ticket','leave'].includes(action) ? 'high' : action === 'book-import' ? 'low' : 'auto';
            const res = await fetch(root.dataset.api, {method:'POST', credentials:'same-origin', cache:'no-store',
                headers, body, signal:ctl.signal, keepalive, priority, redirect:'manual'});
            if (res.type === 'opaqueredirect' || res.redirected) throw new PublicError('صفحهٔ کلاس را از پنل مدرسه دوباره باز کن.', 401);
            const reply = await res.json().catch(() => ({}));
            if (!res.ok || reply?.ok !== true) throw new PublicError((typeof reply?.message === 'string' && reply.message) || 'پاسخ معتبر از سایت مدرسه نرسید.', res.ok ? 502 : res.status);
            return reply;
        } finally {
            clearTimeout(timer);
        }
    }

    const root = el('classroom');
    if (!root) return;
    let lk = window.LivekitClient, sdkLoad;
    let cameraSource = lk?.Track.Source.Camera, micSource = lk?.Track.Source.Microphone, screenSource = lk?.Track.Source.ScreenShare;
    const network = window.navigator?.connection;
    const audioOnlyControl = el('audio-only');
    let audioOnly = root.dataset.audio === 'yes' || network?.saveData === true
        || ['slow-2g','2g','3g'].includes(network?.effectiveType);
    const fridaySlot = 'friday-test';
    const boardWire = 1, boardCueTopic = 'baci.board.cue.v1', boardCueLimit = 512;
    const headTopic = 'baci.board.head.v1', headPace = 220, headTTL = 5000, headRecovery = 2200;
    const headLaser = 1, headAccess = 2, headPage = 4;
    const snapshotPeriod = 12000;
    const confirmationTimeout = 38000; // Last resort if status goes away; the server's startup cutoff remains authoritative.
    const liveRetryLimit = 4, startRetryLimit = 3, liteAge = 22000, readmitGrace = 13000;
    const openTimeout = 75000; // At most the original startup and one fresh transport.
    const isRepeatSlot = value => typeof value === 'string' && /^repeat-[a-f0-9]{32}$/.test(value);
    const staff = root.dataset.moderator === 'yes';
    const roomClass = Number(root.dataset.class);
    const api = (action, data = {}, options) => request(root, action, {class: roomClass, ...data}, options);
    const student = (id) => /^student-[1-9]\d{0,17}$/.test(id);
    const persian = new Intl.NumberFormat('fa-IR');
    const faDigits = text => text.replace(/[0-9]/g, digit => persian.format(Number(digit)));
    const put = (node, text) => { if (node.textContent !== text) node.textContent = text; };
    const panels = ['people', 'chat'];
    const features = {mic:{label:'میکروفون',icons:['mic','mic-off'],source:2},
        camera:{label:'دوربین',icons:['camera','camera-off'],source:1}, board:{label:'نوشتن روی تخته',icons:['pen']}};
    const permissionIcons = el('permission-icons')?.content;
    const profileKey = p => p && `${p.width}×${p.height}/${p.frameRate}/${p.bitrate}`;
    const screenToggle = el('screen-toggle'), screenAction = el('screen-action'), screenVideo = el('screen-video');
    const screenHint = el('screen-hint'), boardScreenHint = el('board-screen-hint'), screenWarning = el('screen-warning');
    const qualityButton = el('quality-open'), qualityDialog = el('quality-dialog');
    const recordButton = el('record-start'), recordStart = el('record-start-dialog'), recordClose = el('record-close-dialog');
    const recordStatus = el('recording-status');
    const recordBoard = el('record-board-display'), recordScreen = el('record-screen-display');
    let closeIntent = null;
    const qualityFields = ['teacherCamera','studentCamera','teacherScreen','studentScreen'];
    const canCaptureCamera = typeof window.navigator?.mediaDevices?.getUserMedia === 'function';
    const displayPolicy = document.permissionsPolicy ?? document.featurePolicy;
    const screenBlocked = displayPolicy?.features?.().includes('display-capture') && displayPolicy.allowsFeature?.('display-capture') === false
        ? 'اجازهٔ مرورگر برای اشتراک صفحه در این برگه بسته است؛ کلاس را دوباره باز کن.'
        : typeof window.navigator?.mediaDevices?.getDisplayMedia !== 'function'
            ? 'این مرورگر امکان اشتراک صفحه ندارد. این محدودیت از مرورگر است، نه اجازهٔ کلاس؛ برای اشتراک از یک مرورگر سازگار روی رایانه وارد شو.' : '';
    const attention = window.ClassroomAttention(changeWake);
    let active = null, connecting = false, busy = false, polling = false, needsRefresh = false, permanent = false, stopped = false;
    let wanted = true, autoStart = staff, optedIntoTest = false, opening = null;
    let state = {phase:'idle', ready:null}, chatCursor = 0, seconds = {}, admitted = false;
    let pollTimer, flow = 0, retryAt = 0, attempts = 0, dormant = false, retiring = null;
    let statusFailures = 0, statusRetryAt = 0, siteIssue = null, entryStage = '', entryIssue = null;
    let entrySlow = false, slowTimer, signalProbe, lastOnline = -Infinity;
    let study = null;
    const offline = () => window.navigator?.onLine === false;
    const since = () => performance.now();
    let statusAt = 0, inkAt = Infinity, inkWakeAt = Infinity, aimAt = Infinity, inkRead = 0, inkRetryAt = 0, checkpointAt = Infinity;
    let peopleKey = '', peopleRows = new Map(), speakersKey = '', slotKey = null;
    const cameraTiles = new Map();
    const cameraPreview = el('camera-preview'), previewVideo = el('camera-preview-video');
    let previewTile = null;
    let shownScreen = null, shownPublication = null;
    let toastTimer, lastNotice = '', lastNoticeAt = -Infinity;

    function note(text = '') {
        const notice = el('notice');
        const now = performance.now();
        if (text && text === lastNotice && now - lastNoticeAt < 12000) return;
        clearTimeout(toastTimer);
        put(notice, text);
        notice.hidden = !text;
        lastNotice = text;
        lastNoticeAt = now;
        if (text) toastTimer = setTimeout(() => { notice.hidden = true; put(notice, ''); }, 4000);
    }
    function connected() { return !!active && !active.reconnecting && active.room.state === lk?.ConnectionState.Connected; }
    function hasAccess() { return !!active && connected() && admitted; }
    function scope(link = active) {
        return link ? {lesson:link.lesson, epoch:link.epoch, sid:link.room.localParticipant.sid || ''} : {};
    }
    function allows(person, feature) {
        // A LiveKit grant with no explicit sources isn't a classroom permission.
        const p = person?.permissions;
        return p?.canPublish === true && Array.isArray(p.canPublishSources) && p.canPublishSources.includes(features[feature].source);
    }
    const maySpeak = person => allows(person, 'mic');
    const cameraInRoom = id => state.mediaMode !== 'audio' && (state.mediaMode !== 'teacher-video' || id === state.cameraTeacher);
    const mayCamera = person => cameraInRoom(person?.identity) && allows(person, 'camera');
    const mayScreen = person => state.mediaMode !== 'audio' && person?.permissions?.canPublish === true && Array.isArray(person.permissions.canPublishSources)
        && person.permissions.canPublishSources.includes(3); // LiveKit TrackSource.SCREEN_SHARE, not SCREEN_SHARE_AUDIO.
    function granted(feature, identity) {
        const rule = state.access?.[feature];
        return (rule?.members?.[identity] ?? rule?.all) === true;
    }
    function personName(person) {
        if (student(person.identity)) return state.profiles?.[person.identity]?.name || 'دانش‌آموز';
        return person.name || 'مسئول کلاس';
    }
    function duration(value) {
        const n = Math.max(0, Number(value) || 0);
        return faDigits([Math.floor(n / 3600), Math.floor(n % 3600 / 60)].map(v => String(v).padStart(2,'0')).join(':'));
    }
    function microphoneFailure(local, enabling, error) {
        const capture = enabling ? local?.lastMicrophoneError : null;
        const name = error?.name || capture?.name;
        if (['NotAllowedError','PermissionDeniedError','SecurityError'].includes(name) || capture?.name === 'NotAllowedError') {
            return 'مرورگر اجازهٔ استفاده از میکروفون را نداده است. (MIC-ACCESS)';
        }
        if (enabling && (capture || ['NotFoundError','DevicesNotFoundError','NotReadableError','TrackStartError','OverconstrainedError'].includes(name))) {
            return 'مرورگر نتوانست میکروفون را راه‌اندازی کند. (MIC-CAPTURE)';
        }
        if (enabling && ['OperationError','NegotiationError'].includes(name)) return 'مسیر ارسال صدا برقرار نشد. (MIC-RTC)';
        if (!connected() || ['ConnectionError','SignalReconnectError'].includes(name) || (name === 'PublishTrackError' && error.status === 408)) {
            return 'درخواست میکروفون به‌دلیل اختلال اتصال کامل نشد. (MIC-CONNECTION)';
        }
        if (enabling && (!maySpeak(local) || (name === 'PublishTrackError' && error.status === 403))) {
            return 'اجازهٔ ارسال صدا در کلاس تأیید نشد؛ از دبیر نوبت بگیر. (MIC-GRANT)';
        }
        return enabling ? 'میکروفون برای ارسال صدا فعال نشد. (MIC-PUBLISH)' : 'خاموش‌کردن میکروفون کامل نشد. (MIC-MUTE)';
    }

    function cueOwner(person) {
        const owner = state.board?.presenter;
        return !!(person && owner && person.identity === owner.identity && person.sid === owner.sid
            && person.permissions?.canPublishData === true && performance.now()-inkRead < 4000);
    }
    function publishBoardCue(kind, rev, points) {
        if (!staff || document.hidden || !hasAccess() || state.board?.rev !== rev || board.position().board !== rev) return;
        const link = active, person = link.room.localParticipant, now = performance.now();
        if (!cueOwner(person) || typeof person.publishData !== 'function' || link.cueSending || (link.cueAt ?? 0) > now) return;
        const seq = link.cueSeq = (link.cueSeq ?? 0)+1;
        const payload = new TextEncoder().encode(JSON.stringify([link.epoch,person.sid,rev,seq,kind,points]));
        if (payload.byteLength > boardCueLimit) return;
        // Keep at most one call in flight. Don't queue or retransmit old pointers
        // when the data transport is connecting or congested.
        link.cueAt = now+80;
        link.cueSending = true;
        person.publishData(payload,{reliable:false,topic:boardCueTopic}).catch(() => {}).finally(() => { link.cueSending = false; });
    }
    function receiveBoardCue(link, payload, person, kind, topic) {
        if (active !== link || !hasAccess() || document.hidden || topic !== boardCueTopic || kind !== lk.DataPacket_Kind?.LOSSY
            || !cueOwner(person) || !(payload instanceof Uint8Array) || !payload.byteLength || payload.byteLength > boardCueLimit) return;
        let value;
        try { value = JSON.parse(new TextDecoder('utf-8',{fatal:true}).decode(payload)); } catch { return; }
        if (!Array.isArray(value) || value.length !== 6) return;
        const [epoch,sid,rev,seq,mode,points] = value;
        if (epoch !== link.epoch || sid !== person.sid || rev !== state.board.rev || rev !== board.position().board
            || !Number.isSafeInteger(seq) || seq < 1 || seq > 2147483647
            || seq <= (link.cueSeen.get(sid) ?? 0)
            || (mode !== 'l' && mode !== 'c') || !Array.isArray(points) || points.length < 1 || points.length > (mode === 'c' ? 1 : 20)) return;
        let age = mode === 'c' ? 0 : 1899;
        for (const point of points) {
            if (!Array.isArray(point) || point.length !== 3 || !point.every(Number.isInteger)
                || point[0] < 0 || point[0] > 10000 || point[1] < 0 || point[1] > 10000 || point[2] < 0 || point[2] > age) return;
            age = point[2];
        }
        if (!link.cueSeen.has(sid) && link.cueSeen.size >= 8) link.cueSeen.delete(link.cueSeen.keys().next().value);
        link.cueSeen.set(sid,seq);
        board.remoteCue(mode,points,person.identity);
    }

    function headOf(view) {
        return [view?.rev, view?.head, view?.viewSeq ?? 0];
    }
    function validHead(head) {
        return head.every(n => Number.isSafeInteger(n) && n >= 0 && n <= 2147483647) && head[0] > 0;
    }
    function advertiseHead(link, head, flags = 0) {
        const person = link.room.localParticipant;
        if (active !== link || document.hidden || !hasAccess() || (!state.board?.notice && !(flags & headAccess))
            || !cueOwner(person) || typeof person.publishData !== 'function' || !validHead(head)) return;
        // At most one in-flight send and one coalesced next head. No peer may
        // send deltas, grants, or ink; all values are only wake-up hints.
        const queued = link.headQueued;
        if (!queued || head[0] > queued[0]) link.headQueued = head;
        else if (head[0] === queued[0]) link.headQueued = [head[0],Math.max(head[1],queued[1]),Math.max(head[2],queued[2])];
        link.headFlags = (link.headFlags ?? 0) | flags;
        if (link.headTimer || link.headSending) return;
        const sid = person.sid;
        const publish = () => {
            link.headTimer = null;
            const ready = link.headQueued, signals = link.headFlags;
            link.headQueued = null;
            link.headFlags = 0;
            if (active !== link || document.hidden || !hasAccess() || person.sid !== sid || !cueOwner(person)
                || (!state.board?.notice && !(signals & headAccess))) return;
            link.headSending = true;
            link.headAt = performance.now() + headPace;
            const seq = link.headSeq = (link.headSeq ?? 0)+1;
            const payload = new TextEncoder().encode(JSON.stringify([link.epoch,sid,seq,...ready,signals]));
            person.publishData(payload,{reliable:false,topic:headTopic}).catch(() => {}).finally(() => {
                link.headSending = false;
                const next = link.headQueued, flags = link.headFlags;
                link.headQueued = null; link.headFlags = 0;
                if (next) advertiseHead(link,next,flags);
            });
        };
        const wait = (link.headAt ?? 0)-performance.now();
        if (wait > 0) link.headTimer = setTimeout(publish,wait);
        else publish();
    }
    function receiveBoardHead(link, payload, person, kind) {
        const current = state.board;
        if (active !== link || !hasAccess() || document.hidden || kind !== lk.DataPacket_Kind?.LOSSY
            || !current?.notice || current.write || !cueOwner(person) || !(payload instanceof Uint8Array)
            || !payload.byteLength || payload.byteLength > 256) return;
        const now = performance.now();
        if (now < (link.headReadAt ?? 0)) return;
        let value;
        try { value = JSON.parse(new TextDecoder('utf-8',{fatal:true}).decode(payload)); } catch { return; }
        if (!Array.isArray(value) || value.length !== 7) return;
        const [epoch,sid,seq,rev,ink,viewSeq,flags] = value, head = [rev,ink,viewSeq];
        const old = link.headSeen?.sid === sid ? link.headSeen : null;
        if (epoch !== link.epoch || sid !== person.sid || !validHead(head) || rev < current.rev
            || !Number.isSafeInteger(seq) || seq <= (old?.seq ?? 0) || seq > 2147483647
            || !Number.isInteger(flags) || flags < 0 || flags > (headLaser | headAccess | headPage)) return;
        const nextView = current.viewSeq ?? 0;
        if (rev === current.rev && (ink < current.head || viewSeq < nextView) && !flags) return;
        link.headReadAt = now + 75;
        const ahead = rev > current.rev || ink > current.head || viewSeq > nextView;
        if ((flags & headAccess) || ((flags & headLaser) && !board.hasFastLaser?.(person.identity))
            || ((flags & headPage) && rev === current.rev && board.missingPreview?.())
            || (ahead && !head.every((n,i) => n === old?.head[i]))) {
            // Never apply a peer's state. Only wake the authorized HTTPS reader.
            link.headWakeAt = Math.min(link.headWakeAt ?? Infinity,now+20);
        }
        link.headSeen = {sid,seq,head:flags & headAccess ? [] : head,at:now};
        schedulePoll();
    }

    function boardRecoveryAt() {
        const view = state.board, hint = active?.headSeen, owner = view?.presenter;
        const person = owner && active?.room.remoteParticipants.get(owner.identity);
        const laser = view?.laser;
        if (!view?.notice || view.write || view.more || board.waitingForPreview?.() || board.position().board !== view.rev
            || (laser && !board.hasFastLaser?.(laser.by)) || !hint || hint.sid !== owner?.sid || !cueOwner(person)
            || performance.now()-hint.at >= headTTL || !headOf(view).every((n,i) => n === hint.head[i])) return inkAt;
        // Split idle wake-ups across tabs. A periodic authoritative read is
        // still needed for a missed final hint, handoff or newly granted writer.
        return Math.max(inkAt, Math.min(inkRead + headRecovery + (active.headJitter ??= Math.random()*180), hint.at + headTTL));
    }

    function forgetBoardHead(link, person) {
        if (active !== link || link.headSeen?.sid !== person?.sid || !link.headSeen) return;
        // An expired data path falls back immediately, not at the old recovery timer.
        link.headSeen = null;
        link.headWakeAt = Infinity;
        schedulePoll();
    }

    const board = window.ClassroomBoard(root, {
        canEdit: hasAccess,
        notice: note,
        identity:() => active?.room.localParticipant.identity,
        authorName(id) {
            if (student(id)) return state.profiles?.[id]?.name || '';
            return active?.room.remoteParticipants.get(id)?.name || '';
        },
        onExpand(value) {
            if (value && screenWarning) screenWarning.hidden = true;
            attention.expand(value);
        },
        publishCue:publishBoardCue,
        resync() { inkWakeAt = Math.min(inkWakeAt, performance.now()+85); schedulePoll(); },
        aimSoon() {
            aimAt = Math.min(aimAt, performance.now()+25);
            schedulePoll();
        },
        async send(action, data, file, preview) {
            if (!hasAccess() || (!staff && action !== 'board-ink') || ((file || preview || action === 'board-page' || action.startsWith('book-') || action.startsWith('resource')) && state.board?.navigate !== true)) {
                throw new PublicError('ویرایش تخته در این وضعیت مجاز نیست.');
            }
            const link = active, local = scope(link);
            let reply;
            try {
                if (file || preview) {
                    const form = new FormData();
                    for (const [k,v] of Object.entries({action, class:roomClass, ...local, ...data, wire:boardWire})) {
                        if (v != null) form.set(k,String(v));
                    }
                    if (file) form.set('file',file);
                    if (preview) form.set('preview',preview,preview.type === 'image/webp' ? 'page.webp' : 'page.jpg');
                    reply = await request(root,action,form,{multipart:true});
                } else reply = await api(action, {...local, ...data, wire:boardWire});
                if (staff && active === link && local.sid === scope().sid) {
                    const view = state.board;
                    if (Number.isSafeInteger(reply?.boardRev) && reply.boardRev > (view?.rev ?? 0)) {
                        advertiseHead(link,[reply.boardRev,0,0]);
                    } else if (reply?.previewReady === true && reply.boardRev === view?.rev) {
                        // No page or ink sequence changed. Only wake a reader
                        // still waiting for this page's HTTPS representation.
                        advertiseHead(link,headOf(view),headPage);
                    } else if (action === 'board-ink' && data.board === view?.rev && Number.isSafeInteger(reply?.ink)) {
                        advertiseHead(link,[view.rev,Math.max(view.head,reply.ink),view.viewSeq ?? 0]);
                    }
                }
                return reply;
            } finally {
                if (active === link && local.sid === scope().sid && hasAccess()) {
                    inkWakeAt = Math.min(inkWakeAt, Math.max(performance.now()+30, inkRead+(action==='board-ink' ? 245 : 65)));
                    schedulePoll();
                }
            }
        },
        explain: e => e instanceof PublicError ? e.message : 'پردازش فایل یا ارتباط با تخته کامل نشد.',
    });

    async function run(work) {
        if (busy) return;
        busy = true;
        render();
        try { await work(); }
        catch (err) { note(err instanceof PublicError ? err.message : 'عملیات کامل نشد؛ اتصال یا وضعیت کلاس را بررسی کن.'); }
        finally { busy = false; render(); }
    }

    function changeAccess(feature, enabled, identity = null) {
        return run(async () => {
            if (!staff || !hasAccess() || (feature === 'board' && enabled && state.board?.navigate !== true)) return;
            const link = active, local = scope(link);
            try {
                const result = await api('set-access', {...local, feature, enabled, identity});
                if (active !== link || !hasAccess() || scope().sid !== local.sid) return;
                flow++; // Discard reads made before this acknowledged permission change.
                if (feature === 'board') advertiseHead(link,headOf(state.board),headAccess);
                state = {...state, access:result.access};
            } finally { refresh(); }
        });
    }
    function changeWake(mode) {
        if (!hasAccess() || state.wakeControl !== true) return;
        return run(async () => {
            const link = active, local = scope(link);
            try {
                const result = await api('set-wake', {...local, mode});
                if (active !== link || !hasAccess() || scope().sid !== local.sid) return;
                flow++; // An older status response cannot put back the previous wake setting.
                state = {...state, wakeMode:result.wakeMode};
            } finally { refresh(); }
        });
    }

    function changePupilScreen(person) {
        return run(async () => {
            const link = active, {identity,sid} = person, local = scope();
            if (!staff || !hasAccess() || !state.pupilScreenEnabled || state.members?.[identity] !== sid) return;
            const selected = state.screen;
            if (selected && (selected.identity !== identity || selected.sid !== sid)) return;
            try {
                const result = await api('screen-access', {...local,identity,targetSid:sid,enabled:!selected});
                if (active !== link || !hasAccess() || scope().sid !== local.sid) return;
                flow++;
                state = {...state,screen:result.screen};
                if (result.screen) note('اجازه داده شد؛ دانش‌آموز باید خودش صفحه را انتخاب کند.');
            } finally { refresh(); }
        });
    }

    function personButton(identity, feature) {
        const btn = document.createElement('button');
        btn.type = 'button'; btn.className = 'icon-button';
        btn.dataset.feature = feature;
        for (const icon of features[feature].icons) {
            const svg = permissionIcons.querySelector(`.icon-${icon}`);
            btn.append(svg.cloneNode(true));
        }
        btn.addEventListener('click', () => changeAccess(feature, !granted(feature, identity), identity));
        return btn;
    }
    function personRow(person, key, label, photo) {
        const id = person.identity;
        const li = document.createElement('li'); li.dataset.identity = id;
        const line = document.createElement('div'); line.className = 'person-line';
        const name = document.createElement('span'); name.className = 'person-name'; name.dir = 'auto'; name.textContent = label;
        const avatar = document.createElement('span'); avatar.className = 'person-avatar';
        avatar.textContent = Array.from(label)[0] || '·'; avatar.setAttribute('aria-hidden', 'true');
        if (photo) {
            const img = document.createElement('img'); img.alt = ''; img.decoding = 'async'; img.loading = 'lazy';
            const url = new URL(root.dataset.content, document.baseURI);
            for (const [k,v] of Object.entries({...scope(), photo:id})) url.searchParams.set(k,v);
            img.addEventListener('error', () => img.remove(), {once:true});
            img.src = url.href;
            avatar.append(img);
        }
        const detail = document.createElement('span'); detail.className = 'person-detail';
        detail.append(name); line.append(avatar, detail);
        let timer;
        if (student(id)) {
            timer = document.createElement('bdi'); timer.className = 'duration'; timer.dir = 'ltr';
            timer.setAttribute('aria-label','مدت حضور ثبت‌شده'); detail.append(timer);
        }
        if (active.room.localParticipant === person) {
            li.className = 'person-self';
            const self = document.createElement('span'); self.className = 'self-tag'; self.textContent = 'شما'; line.append(self);
        }
        li.append(line);
        const controls = {};
        if (staff) {
            const box = document.createElement('div'); box.className = 'participant-controls';
            for (const feature of Object.keys(features)) {
                if (feature === 'board' && !student(id)) continue;
                controls[feature] = personButton(id, feature); box.append(controls[feature]);
            }
            if (student(id)) {
                const btn = document.createElement('button');
                btn.type = 'button'; btn.className = 'icon-button'; btn.dataset.feature = 'screen';
                btn.append(permissionIcons.querySelector('.icon-present').cloneNode(true));
                btn.addEventListener('click', () => changePupilScreen(person));
                box.append(controls.screen = btn);
            }
            li.append(box);
        }
        return {key, li, timer, controls};
    }
    function renderPeople() {
        const field = el('people');
        if (!hasAccess() || el('people-panel').hidden) {
            if (peopleKey) field.replaceChildren();
            peopleKey = ''; peopleRows.clear();
            if (!hasAccess()) put(el('people-count'), '۰');
            return;
        }
        const room = active.room;
        const people = [room.localParticipant, ...room.remoteParticipants.values()];
        put(el('people-count'), persian.format(people.length));
        const entries = people.map(person => [person.identity, person.sid, personName(person), state.profiles?.[person.identity]?.photo === true]);
        const key = JSON.stringify(entries);
        if (key !== peopleKey) {
            peopleKey = key;
            const rows = new Map();
            entries.forEach(([id, sid, label, photo], i) => {
                const k = JSON.stringify([sid,label,photo]), old = peopleRows.get(id);
                rows.set(id, old?.key === k ? old : personRow(people[i], k, label, photo));
            });
            peopleRows = rows;
            field.replaceChildren(...Array.from(rows.values(), row => row.li));
        }
        for (const person of people) {
            const id = person.identity, row = peopleRows.get(id);
            if (row.timer) {
                const value = seconds[id];
                put(row.timer, Number.isInteger(value) ? duration(value) : '—');
            }
            for (const [feature, btn] of Object.entries(row.controls)) {
                if (feature === 'screen') {
                    const selected = state.screen?.identity === id && state.screen.sid === person.sid;
                    const label = `${selected ? 'لغو اجازهٔ' : 'دادن اجازهٔ'} اشتراک صفحه · ${personName(person)}`;
                    btn.hidden = state.pupilScreenEnabled !== true;
                    btn.disabled = busy || state.members?.[id] !== person.sid || (!!state.screen && !selected);
                    btn.dataset.granted = String(selected);
                    btn.setAttribute('aria-pressed', String(selected));
                    btn.setAttribute('aria-label', label); btn.title = label;
                    continue;
                }
                const on = feature === 'mic' ? maySpeak(person) && person.isMicrophoneEnabled
                    : feature === 'camera' ? mayCamera(person) && person.isCameraEnabled : false;
                const enabled = granted(feature, id);
                const label = `${features[feature].label} · ${personName(person)}`;
                btn.dataset.granted = String(enabled);
                btn.dataset.on = String(!!on);
                btn.setAttribute('aria-pressed', String(enabled));
                btn.setAttribute('aria-label', label);
                btn.title = `${enabled ? 'لغو اجازهٔ' : 'دادن اجازهٔ'} ${label}${on ? ' (روشن)' : ''}`;
                btn.hidden = (feature === 'camera' && (!state.cameraCodec || !cameraInRoom(id)))
                    || (feature === 'board' && !enabled && state.board?.navigate !== true);
                btn.disabled = busy || state.members?.[id] !== person.sid || btn.hidden;
            }
        }
    }

    function stopCamera(link) {
        link.cameraAttempt++;
        const {cameraTrack:track, cameraCapture:capture} = link;
        link.cameraTrack = link.cameraCapture = link.cameraProfile = null;
        capture?.stop();
        if (!track) return;
        // End capture immediately, even if signaling is unavailable or permission was revoked mid-publish.
        track.stop();
        return link.room.localParticipant.unpublishTrack(track, true).catch(() => {});
    }
    function canReceiveVideo(person, pub) {
        if (!hasAccess() || audioOnly || state.mediaMode === 'audio' || document.hidden || pub.kind !== lk.Track.Kind.Video || pub.isMuted) return false;
        if (pub.source === cameraSource) return !!state.cameraCodec && mayCamera(person) && pub === person.getTrackPublication(cameraSource);
        return pub.source === screenSource && mayScreen(person) && person.identity === state.screen?.identity && person.sid === state.screen.sid
            && pub === person.getTrackPublication(screenSource);
    }

    // Subscribe only after confirmed admission. The presenter's screen and any permitted
    // webcams can coexist; neither changes voice/board, and a hidden tab stops receiving video.
    function updateSubscriptions() {
        if (!active || !connected()) return;
        const live = hasAccess();
        for (const person of active.room.remoteParticipants.values()) {
            for (const pub of person.trackPublications.values()) {
                const wanted = (live && pub.kind === lk.Track.Kind.Audio && pub.source === micSource && maySpeak(person)
                    && pub === person.getTrackPublication(micSource)) || canReceiveVideo(person, pub);
                if (pub.isDesired !== wanted) pub.setSubscribed(wanted);
            }
        }
    }

    function detachCameraPreview() {
        if (!previewTile) return;
        previewTile.track.detach(previewVideo);
        previewTile = null;
    }
    function showCameraPreview(tile) {
        if (!hasAccess() || document.hidden || cameraPreview.open || typeof cameraPreview.showModal !== 'function') return;
        detachCameraPreview();
        put(el('camera-preview-name'), tile.caption.textContent);
        cameraPreview.showModal();
        previewTile = tile;
        // Attach the same single-layer track. No new receiver, permission or capture.
        tile.track.attach(previewVideo);
    }
    cameraPreview.addEventListener('close', () => { if (!cameraPreview.open) detachCameraPreview(); });

    function renderCameras() {
        const strip = el('camera-strip');
        const cameraPeople = new Map();
        if (hasAccess() && state.cameraCodec && !document.hidden) {
            const room = active.room;
            for (const person of [room.localParticipant, ...room.remoteParticipants.values()]) {
                const pub = person.getTrackPublication(cameraSource);
                if (!mayCamera(person) || !pub?.track || pub.isMuted || pub.track.kind !== lk.Track.Kind.Video
                    || (person === room.localParticipant ? pub.track !== active.cameraTrack : !pub.isDesired || !canReceiveVideo(person, pub))) continue;
                cameraPeople.set(person.identity, {track:pub.track, name:personName(person),
                    publication:{identity:person.identity,publisherSid:person.sid,track:pub.trackSid}});
            }
        }
        for (const [id, tile] of cameraTiles) {
            if (cameraPeople.get(id)?.track === tile.track) continue;
            if (previewTile === tile) {
                if (cameraPreview.open) cameraPreview.close();
                detachCameraPreview();
            }
            tile.track.detach(tile.video); tile.figure.remove(); cameraTiles.delete(id);
        }
        for (const [id,{track,name,publication}] of cameraPeople) {
            let tile = cameraTiles.get(id);
            if (!tile) {
                const figure = document.createElement('figure'), caption = document.createElement('figcaption');
                const video = document.createElement('video');
                const button = document.createElement('button');
                button.type = 'button'; button.className = 'camera-tile-button';
                button.setAttribute('aria-haspopup', 'dialog');
                video.autoplay = true; video.playsInline = true; video.muted = true;
                figure.dataset.identity = id;
                track.attach(video);
                button.append(video); figure.append(button, caption); strip.append(figure);
                tile = {track,video,caption,figure,button}; cameraTiles.set(id,tile);
                button.addEventListener('click', () => showCameraPreview(tile));
                if (staff) {
                    const control = document.createElement('button');
                    control.type = 'button'; control.className = 'subtle-button archive-source camera-archive-source';
                    control.textContent = 'نمایش در ضبط'; control.hidden = true;
                    control.addEventListener('click', () => setArchiveSource('camera', tile));
                    video.addEventListener('loadeddata', renderArchiveControls);
                    video.addEventListener('emptied', renderArchiveControls);
                    figure.prepend(control);
                    tile.archiveButton = control;
                }
            }
            tile.publication = publication;
            put(tile.caption, name);
            const label = `بزرگ‌نمایی دوربین ${name}`;
            if (tile.button.title !== label) {
                tile.button.title = label;
                tile.button.setAttribute('aria-label', label);
            }
            if (previewTile === tile) put(el('camera-preview-name'), name);
        }
        strip.hidden = !cameraTiles.size;
        renderArchiveControls();
    }

    function itsScreen(link) {
        return link && state.screen?.identity === link.room.localParticipant.identity && state.screen.sid === link.room.localParticipant.sid;
    }
    function stopScreen(link) {
        link.screenAttempt++;
        const track = link.screenTrack;
        link.screenTrack = link.screenProfile = null;
        if (!track) return;
        track.stop();
        return link.room.localParticipant.unpublishTrack(track,true).catch(() => {});
    }
    async function giveBackScreen(link) {
        stopScreen(link);
        if (active !== link || !hasAccess() || !itsScreen(link)) return;
        const before = scope(link);
        try {
            const result = await api('screen-access',{...before,enabled:false});
            if (active === link && scope().sid === before.sid) {
                flow++;
                state = {...state,screen:result.screen};
            }
        } finally { refresh(); }
    }
    function playableScreen() {
        return shownPublication && screenVideo.readyState >= 2 && screenVideo.videoWidth > 0 ? shownPublication : null;
    }
    function playableCamera(tile) {
        const publication = tile?.publication;
        return publication && cameraTiles.get(publication.identity) === tile && !document.hidden
            && /^PA_[A-Za-z0-9_-]{1,69}$/.test(publication.publisherSid ?? '')
            && /^TR_[A-Za-z0-9_-]{1,69}$/.test(publication.track ?? '')
            && tile.video.readyState >= 2 && tile.video.videoWidth > 0 ? publication : null;
    }
    function sameCamera(choice, publication) {
        return !!choice && !!publication && choice.identity === publication.identity
            && choice.sid === publication.publisherSid && choice.track === publication.track;
    }
    function renderArchiveControls() {
        const publication = playableScreen();
        const prefs = state.recording?.archive;
        const allowed = hasAccess() && state.board?.navigate === true && !!prefs;
        for (const [button,selected,visible] of [[recordBoard,prefs?.board === true,allowed],
            [recordScreen,!!publication && prefs?.screen === publication.track,allowed && !!publication]]) {
            if (!button) continue;
            button.hidden = !visible;
            button.disabled = !visible || busy;
            button.setAttribute('aria-pressed',String(selected && visible));
        }
        for (const tile of cameraTiles.values()) {
            const button = tile.archiveButton;
            if (!button) continue;
            const camera = playableCamera(tile);
            const visible = allowed && Object.hasOwn(prefs, 'camera') && !!camera;
            button.hidden = !visible;
            button.disabled = !visible || busy;
            button.setAttribute('aria-pressed',String(visible && sameCamera(prefs.camera, camera)));
            const label = `نمایش در ضبط · وب‌کم ${tile.caption.textContent}`;
            if (button.title !== label) {
                button.title = label;
                button.setAttribute('aria-label', label);
            }
        }
    }
    function setArchiveSource(source, tile = null) {
        return run(async () => {
            const prefs = state.recording?.archive;
            const publication = source === 'screen' ? playableScreen() : source === 'camera' ? playableCamera(tile) : null;
            if (!hasAccess() || !prefs || state.board?.navigate !== true || (source !== 'board' && !publication)
                || (source === 'camera' && !Object.hasOwn(prefs, 'camera'))) return;
            const link = active, local = scope(link), recording = state.recording.id;
            const enabled = source === 'board' ? !prefs.board
                : source === 'screen' ? prefs.screen !== publication.track : !sameCamera(prefs.camera, publication);
            try {
                const reply = await api('record-source',{...local,source,enabled,...publication});
                if (link !== active || !hasAccess() || scope().sid !== local.sid || state.recording?.id !== recording) return;
                flow++;
                state = {...state,recording:{...state.recording,archive:reply.archive}};
            } finally { refresh(); }
        });
    }
    function renderScreen() {
        const live = hasAccess();
        const selected = state.screen;
        const local = active?.room.localParticipant;
        const mine = live && itsScreen(active);
        if (active?.screenProfile && (!mine || !state.screenEnabled || !mayScreen(local))) stopScreen(active);
        let person, pub, display = null;
        if (live && selected && !document.hidden) {
            person = mine ? local : active.room.remoteParticipants.get(selected.identity);
            pub = person?.getTrackPublication(screenSource);
            if (person?.sid === selected.sid && mayScreen(person) && pub?.track?.kind === lk.Track.Kind.Video && !pub.isMuted
                && (mine ? pub.track === active.screenTrack : pub.isDesired && canReceiveVideo(person, pub))) display = pub.track;
        }
        if (shownScreen !== display) {
            shownScreen?.detach(screenVideo);
            display?.attach(screenVideo);
            shownScreen = display;
        }
        el('screen-panel').hidden = !display;
        if (display) put(el('screen-label'), `اشتراک صفحهٔ ${personName(person)}`);
        shownPublication = display && /^TR_[A-Za-z0-9_-]+$/.test(pub.trackSid ?? '') ? {track:pub.trackSid,publisherSid:selected.sid} : null;
        renderArchiveControls();
        if (!screenToggle) return false;
        const button = screenToggle;
        // The invitation is visible independently of picker support and the SFU update's arrival order.
        const configured = live && state.mediaMode !== 'audio' && state.screenEnabled === true;
        const show = configured && (staff ? !!state.quality?.screen : mine);
        const sharing = !!(mine && active.screenTrack);
        const pending = !!mine && (!state.quality?.screen || !mayScreen(local));
        button.hidden = !show;
        // In a blocked browser the button only explains the problem, even while a pupil's grant is syncing.
        button.disabled = !show || (!screenBlocked && pending) || busy || !!active?.screenBusy || (!!selected && !mine);
        if (screenWarning && (!show || document.hidden || (!!selected && !mine))) screenWarning.hidden = true;
        const label = sharing ? 'توقف اشتراک صفحه' : !!selected && !mine ? 'ارائه‌دهندهٔ دیگری در حال اشتراک است'
            : mine ? 'اشتراک صفحه' : 'آماده‌سازی اشتراک صفحه';
        button.setAttribute('aria-label',label); button.title = label;
        button.setAttribute('aria-pressed',String(sharing));
        button.dataset.prepared = String(!!mine && !sharing);
        if (screenAction) put(screenAction, sharing ? 'توقف اشتراک' : 'اشتراک صفحه');
        const invited = show && !sharing && !staff && !screenBlocked;
        const syncing = pending ? 'در حال همگام‌سازی اجازهٔ اشتراک صفحه…' : '';
        if (screenHint) {
            const hint = invited ? syncing || 'دبیر اجازه داد؛ برای شروع، «اشتراک صفحه» را بزن.' : '';
            put(screenHint,hint);
            screenHint.hidden = !hint;
        }
        if (boardScreenHint) {
            const hint = invited ? syncing || 'دبیر اجازهٔ اشتراک صفحه داد. برای شروع به نمای کلاس برگرد.' : '';
            put(boardScreenHint,hint);
            boardScreenHint.hidden = !hint;
        }
        return show;
    }

    function setAccessMenu(open, restoreFocus = false) {
        const menu = el('access-menu'), btn = el('toggle-access');
        menu.hidden = !open;
        btn.setAttribute('aria-expanded', String(open));
        if (restoreFocus) btn.focus();
    }
    function renderAccessMenu(live) {
        el('access-features').hidden = !live;
        el('access-camera').hidden = !state.cameraCodec;
        el('camera-unavailable').hidden = !!state.cameraCodec;
        el('pupil-screen-hint').hidden = state.pupilScreenEnabled !== true;
        if (recordButton) {
            recordButton.hidden = !live || state.recording?.start !== true;
            recordButton.disabled = busy;
            if (recordButton.hidden && recordStart.open) recordStart.close();
        }
        if (qualityButton) {
            qualityButton.hidden = !live || !state.quality?.levels;
            qualityButton.disabled = busy;
            el('quality-save').disabled = busy;
            if (qualityButton.hidden && qualityDialog.open) qualityDialog.close();
        }
        for (const feature of Object.keys(features)) {
            const anyException = Object.keys(state.access?.[feature]?.members || {}).length > 0;
            const all = granted(feature);
            const give = el(`all-${feature}-give`), cut = el(`all-${feature}-cut`);
            give.setAttribute('aria-pressed', String(all && !anyException));
            cut.setAttribute('aria-pressed', String(!all && !anyException));
            give.hidden = feature === 'board' && state.board?.navigate !== true;
            give.disabled = !live || busy || give.hidden || (all && !anyException) || (feature === 'camera' && !state.cameraCodec);
            cut.disabled = !live || busy || (!all && !anyException);
        }
    }

    function renderSpeakers() {
        // Prune the last audio activity event. Unmuting or reconnecting must not restore old activity.
        if (active) {
            const room = active.room;
            active.speakers = connected() ? active.speakers.filter(person => person.isSpeaking && person.audioLevel > 0 && person.isMicrophoneEnabled
                && (person === room.localParticipant || room.remoteParticipants.get(person.identity) === person)) : [];
        }
        const names = (hasAccess() ? active.speakers : []).map(person => [person.identity, personName(person)]);
        names.sort((a,b) => a[0].localeCompare(b[0])); // Do not move badges around as levels change.
        const key = names.length ? JSON.stringify(names) : '';
        if (key === speakersKey) return;
        speakersKey = key;
        const strip = el('speaker-strip');
        el('speakers').replaceChildren(...names.map(([, name]) => {
            const entry = document.createElement('li');
            const label = document.createElement('bdi');
            label.textContent = name;
            entry.title = name;
            entry.append(label);
            return entry;
        }));
        strip.hidden = !names.length;
    }

    function syncSlots() {
        if (!staff) return;
        const field = el('slot');
        const choices = state.slot
            ? [{id:state.slot, label:[state.period, state.subject, state.bell].filter(Boolean).join(' · ')}]
            : state.schedule?.choices || [];
        const key = JSON.stringify(choices);
        if (key === slotKey) return;
        slotKey = key;
        const value = field.value;
        const option = (id, label) => {
            const node = document.createElement('option');
            node.value = String(id); node.textContent = faDigits(label);
            return node;
        };
        field.replaceChildren(option('', 'انتخاب زنگ امروز'), ...choices.map(({id, label}) => option(id, label)));
        field.value = choices.some(({id}) => String(id) === value) ? value : choices.length === 1 ? String(choices[0].id) : '';
    }
    function bellMessage() {
        const schedule = state.schedule;
        if (!schedule) return 'در حال بررسی زنگ‌های امروز…';
        if (schedule.choices.length === 1 && schedule.choices[0].id === fridaySlot) return 'برای آزمایش، «ورود به آزمایش جمعه» را بزن. این جلسه گزارش حضور یا اعلان ندارد.';
        if (schedule.choices.some(choice => isRepeatSlot(choice.id))) return 'برای تکرار یک زنگ پایان‌یافته، «برگزاری مجدد» را انتخاب کن. گزارش این اجرا جدا خواهد بود.';
        if (schedule.choices.some(choice => choice.manual)) return 'برای تک‌زنگ، درسِ این هفته را انتخاب کن و «شروع زنگ» را بزن.';
        if (schedule.choices.length > 1) return 'زنگ موردنظر را از برنامهٔ امروز انتخاب کن.';
        if (schedule.choices.length === 1) return 'زنگ مشخص است؛ برای ورود می‌توانی «شروع زنگ» را بزنی.';
        if (schedule.next) return `زنگ بعدی: ${faDigits(schedule.next)} (به وقت تهران).`;
        return schedule.timed ? 'برای این حساب اکنون زنگی در ساعت‌های ثبت‌شدهٔ امروز نیست.' : 'زنگ مجاز دیگری برای امروز در برنامهٔ این کلاس نیست.';
    }

    function clearStudy(view = study) {
        if (!view) return;
        clearTimeout(view.timer);
        clearTimeout(view.expiry);
        view.controller?.abort();
        el('entry-lite-content').replaceChildren();
        view.contentKey = '';
        study = null;
    }
    function drawStudy(view, snapshot) {
        const updated = el('entry-lite-status'), body = el('entry-lite-content');
        if (!snapshot || (view.lesson && (snapshot.lesson !== view.lesson || snapshot.epoch !== view.epoch))) {
            body.replaceChildren(); view.contentKey = ''; view.previewNode = null;
            put(updated, 'فعلاً زنگی با حضور تأییدشدهٔ دبیر برای نمایش در دسترس نیست.');
            return;
        }
        put(updated, `آخرین دریافت: ${faDigits(snapshot.clock)} به وقت تهران`);
        const {doc, preview, paths, chat, subject, page} = snapshot;
        const key = JSON.stringify([snapshot.lesson,snapshot.epoch,doc,preview,paths,chat,subject,page]);
        if (view.contentKey === key) return; // Don't move a reader's focus or rebuild unchanged ink.
        const text = (tag, label) => {
            const node = document.createElement(tag);
            put(node, label);
            return node;
        };
        const boardTitle = text('h3', `${subject} · تختهٔ کلاس`);
        const nodes = [boardTitle];
        if (doc && !doc.href) nodes.push(text('p', `${doc.name} · صفحهٔ ${persian.format(page)}`));
        if (doc?.href) {
            const url = new URL(doc.href, document.baseURI);
            if (url.origin === new URL(document.baseURI).origin && url.searchParams.get('light') === '1') {
                const file = text('a', `دریافت فایل جاری: ${doc.name} · صفحهٔ ${persian.format(page)}`);
                file.href = url.href; file.target = '_blank'; file.rel = 'noopener noreferrer';
                const line = document.createElement('p');
                line.append(file); nodes.push(line);
            }
        }
        let surface;
        if (preview && [preview.width,preview.height].every(n=>Number.isSafeInteger(n) && n > 0 && n <= 1440)) {
            const link = new URL(preview.href,document.baseURI);
            if (link.origin === new URL(document.baseURI).origin && link.searchParams.get('light') === '1'
                && link.searchParams.has('preview')) {
                let image = view.previewNode;
                if (image?.src !== link.href) {
                    image = document.createElement('img');
                    image.width = preview.width; image.height = preview.height;
                    image.alt = `تصویر صفحهٔ ${persian.format(page)} تخته`;
                    image.decoding = 'async';
                    image.addEventListener('error',() => {
                        if (study !== view || view.previewNode !== image) return;
                        // The next ordinary snapshot may retry an interrupted image;
                        // never spin or fetch the original automatically in lite mode.
                        view.contentKey = ''; view.previewNode = null;
                    },{once:true});
                    view.previewNode = image; image.src = link.href;
                }
                surface = document.createElement('div'); surface.className = 'lite-preview';
                surface.append(image); nodes.push(surface);
            }
        }
        if (!surface) view.previewNode = null;
        if (paths?.length) {
            if (doc && !surface) nodes.push(text('p','خطوط تخته، جدا از تصویر فایل:'));
            const svg = tag => document.createElementNS('http://www.w3.org/2000/svg', tag);
            const picture = svg('svg');
            for (const [attr, value] of Object.entries({viewBox:'0 0 10000 10000',preserveAspectRatio:'none',role:'img',
                'aria-label':'پیش‌نمایش خطوط تخته',fill:'none','stroke-linecap':'round','stroke-linejoin':'round'})) picture.setAttribute(attr,value);
            for (const mark of paths) {
                const path = svg('path');
                path.setAttribute('d',mark.d); path.setAttribute('stroke',mark.color); path.setAttribute('stroke-width',mark.width);
                picture.append(path);
            }
            if (surface) surface.append(picture); else nodes.push(picture);
        } else if (paths === null) nodes.push(text('p','پیش‌نمایش خطوط این صفحه در دسترس نیست.'));
        else if (!doc) nodes.push(text('p','تخته فعلاً خالی است.'));
        if (chat.length) {
            const list = document.createElement('ul');
            for (const post of chat) {
                const row = document.createElement('li'), content = text('p',post.text);
                content.dir = 'auto'; row.append(text('bdi',post.by), content); list.append(row);
            }
            nodes.push(text('h3','آخرین پیام‌های کلاس'), list);
        }
        body.replaceChildren(...nodes);
        view.contentKey = key;
    }
    function scheduleStudy(view, delay = 400 + Math.random()*850) {
        if (view !== study || document.hidden || view.controller || view.timer) return;
        view.timer = setTimeout(async () => {
            view.timer = null;
            if (view !== study || document.hidden) return;
            const controller = view.controller = new AbortController();
            const deadline = setTimeout(() => controller.abort(), 6500);
            try {
                const response = await fetch(root.dataset.lite,{credentials:'same-origin',cache:'no-store',
                    redirect:'error',signal:controller.signal,priority:'low'});
                if (!response.ok) throw new Error('snapshot unavailable');
                const result = await response.json();
                if (view !== study || stopped || hasAccess()) return;
                if (result?.ok !== true) throw new Error('snapshot unavailable');
                drawStudy(view,result.snapshot);
                clearTimeout(view.expiry);
                view.expiresAt = since()+liteAge;
                view.expiry = setTimeout(() => expireStudy(view),liteAge);
            } catch {
                if (view === study) expireStudy(view,'آخرین وضعیت درس دریافت نشد.');
            } finally {
                clearTimeout(deadline);
                view.controller = null;
                scheduleStudy(view, 11000 + Math.random()*3000);
            }
        },delay);
    }
    function expireStudy(view, message = 'برای دریافت وضعیت تازهٔ درس صبر کن…') {
        if (study !== view) return;
        el('entry-lite-content').replaceChildren(); view.contentKey = ''; view.previewNode = null; view.expiresAt = 0;
        put(el('entry-lite-status'),message);
    }
    function showStudy(show) {
        const section = el('entry-lite');
        if (!section) return;
        section.hidden = !show;
        el('waiting').dataset.study = show ? 'yes' : 'no';
        if (!show) { clearStudy(); return; }
        const lesson = state.lesson, epoch = state.epoch;
        if (study && (study.lesson !== lesson || study.epoch !== epoch)) clearStudy();
        if (!study) {
            study = {lesson,epoch};
            put(el('entry-lite-status'),'در حال دریافت آخرین وضعیت تخته و پیام‌ها…');
        }
        if (study.expiresAt && since() >= study.expiresAt) expireStudy(study);
        scheduleStudy(study);
    }

    function render() {
        const live = hasAccess();
        const phase = state.phase;
        const recovering = !!active && !live;
        const connectingNow = connecting || recovering || !!retiring || (wanted && !dormant && (!!opening || retryAt > since()));
        const serverIssue = state.ready === false || state.startFailure === 'media' ? failure('SCHOOL-MEDIA','ارتباط هاست مدرسه با سرور رسانه تأیید نشد.')
            : state.callbackMissing ? failure('SCHOOL-CALLBACK','اتصال دبیر دیده شد، اما رویداد امضاشدهٔ LiveKit نرسید. مدیر مدرسه دریافت وب‌هوک را بررسی کند.')
            : state.startFailure === 'presence' ? failure('ENTRY-CONFIRM','ورود اولیه در مهلت تعیین‌شده تأیید نشد.') : null;
        const issue = siteIssue || serverIssue || entryIssue;
        const showLight = !live && !stopped && !permanent && !!root.dataset.lite && (!!issue || entrySlow || !!active?.reconnecting)
            && (phase === 'live' || (state.ready === false && phase === 'paused') || (state.ready === null && !!siteIssue));
        const checking = !!siteIssue || state.ready === null;
        const waiting = el('waiting');
        const recording = state.recording;
        const capture = recording?.notice;
        root.dataset.recording = capture === 'live' ? 'yes' : 'no';
        if (recordStatus) {
            const text = capture === 'live' ? 'کلاس در حال ضبط است'
                : capture === 'preparing' ? 'ضبط کلاس در حال آماده‌سازی است'
                : capture === 'stopped' ? 'ضبط متوقف شد و فیلم ارسال نمی‌شود.' : '';
            put(recordStatus, text);
        }
        if (recordClose?.open && closeIntent?.lesson !== state.lesson) recordClose.close();
        el('live-panel').hidden = !live;
        waiting.hidden = live;
        waiting.dataset.wait = !live && !permanent && (checking || busy || connectingNow || phase === 'closing'
            || (wanted && !dormant && !staff && phase !== 'reserved') || (wanted && phase === 'starting')) ? 'yes' : 'no';
        showStudy(showLight);
        const details = el('entry-details');
        if (details) {
            details.hidden = live || !issue;
            if (issue) put(el('entry-code'), [issue.code,issue.http ? `HTTP=${issue.http}` : '',issue.https ? `HTTPS=${issue.https}` : '',
                issue === entryIssue && attempts ? `attempt=${attempts}` : ''].filter(Boolean).join(' · '));
        }
        const progress = el('request-progress');
        if (progress) progress.hidden = !live || !busy;
        if (audioOnlyControl) {
            audioOnlyControl.checked = audioOnly;
            el('audio-only-label').hidden = state.mediaMode === 'audio';
        }
        root.dataset.live = live ? 'yes' : 'no';
        attention.setLive(live, state.wakeMode, state.wakeControl === true, busy);
        const status = live ? 'در جریان' : showLight ? 'نمای سبک' : siteIssue ? 'ارتباط با سایت ناپایدار است' : (checking || connectingNow) ? 'در حال اتصال' : 'اتاق انتظار';
        put(el('status'), status);
        el('status-dot').title = status;
        const start = state.startTime || '';
        el('lesson-start').hidden = !start;
        put(el('lesson-start-time'), faDigits(start));
        for (const id of panels) el(`toggle-${id}`).disabled = !live;
        if (staff) {
            const slot = el('slot');
            const currentSlot = state.slot || 0;
            slot.disabled = !!currentSlot || busy || !!opening;
            el('staff-start').hidden = live;
            el('open').disabled = busy || !!active || connecting || !!opening || state.ready === null || permanent || phase === 'closing'
                || !!retiring || !state.ready || phase === 'reserved' || (!currentSlot && !slot.value) || (phase === 'paused' && !state.resumable);
            const test = (currentSlot || slot.value) === fridaySlot;
            el('open').textContent = test ? 'ورود به آزمایش جمعه' : phase === 'paused' ? 'ادامهٔ زنگ' : currentSlot ? 'پیوستن به زنگ'
                : isRepeatSlot(slot.value) ? 'برگزاری مجدد زنگ' : 'شروع زنگ';
            const end = currentSlot === fridaySlot ? 'بستن اتاق آزمایشی برای همه' : 'بستن کلاس برای همه';
            put(el('close-label'), end);
            el('close').title = end;
            el('close').hidden = !state.lesson || phase === 'reserved';
            el('close').disabled = busy || phase === 'closing';
            renderAccessMenu(live);
        }
        const retry = el('join');
        if (retry) {
            retry.hidden = live || permanent || !!active || connecting || !!retiring || !entryIssue
                || !state.joinable || (staff && state.slot === fridaySlot && !optedIntoTest)
                || (!entryIssue.retry && entryIssue.code !== 'DUPLICATE_IDENTITY');
            retry.disabled = busy || !!opening || !state.ready;
        }
        put(el('wait-title'), permanent ? 'ورود به نمای کامل ممکن نشد' : phase === 'closing' ? 'کلاس در حال پایان است'
            : showLight ? 'ورود زنده هنوز کامل نشده' : siteIssue ? 'در حال بازیابی ارتباط با سایت…' : checking ? 'در حال بررسی وضعیت کلاس…'
            : connectingNow ? (active?.confirmed ? 'در حال بازیابی ورود…' : 'در حال ورود…')
            : phase === 'paused' ? 'کلاس موقتاً متوقف است' : staff ? 'در انتظار شروع زنگ' : 'در انتظار ورود دبیر یا مسئول مدرسه');
        const progressText = entryStage === 'sdk' ? 'در حال بارگیری بخش صدا و ویدیو…'
            : entryStage === 'site' ? 'در حال دریافت مجوز ورود از سایت مدرسه…'
            : entryStage === 'signal' ? 'در حال اتصال به سرور صدا و تصویر…'
            : connecting && entryStage === 'media' ? 'سرور رسانه پاسخ داد؛ در حال برقراری مسیر صدا و تصویر…'
            : active?.reconnecting ? 'در حال بازیابی ارتباط زندهٔ رسانه…'
            : 'برای تأیید اتصال صبر کن؛ نیازی به زدن دوبارهٔ دکمهٔ ورود نیست.';
        const faultText = issue ? issueText(issue) + (!issue.retry ? ' برای دریافت درس از نمای سبک استفاده کن.'
            : dormant || (!wanted && issue === entryIssue) ? ' در صورت بازگشت شبکه یا با «تلاش دوباره» ورود زنده را بررسی کن؛ برای خواندن درس از نمای سبک استفاده کن.'
            : ' خودکار دوباره بررسی می‌کنیم؛ نیازی به زدن دکمه نیست. می‌توانی درس را در نمای سبک دنبال کنی.') : '';
        put(el('wait-message'), permanent || siteIssue ? faultText
            : state.ready === null ? 'در حال خواندن وضعیت از سایت مدرسه…'
            : phase === 'reserved' ? (staff ? 'اتاق این کلاس در اختیار جلسهٔ دیگری است.' : 'اتاق این کلاس هنوز برای ورود دانش‌آموز باز نیست.')
            : serverIssue ? faultText
            : connecting || recovering ? progressText
            : issue ? faultText : connectingNow ? progressText
            : phase === 'paused' ? 'با خروج آخرین مسئول، تایمر حضور متوقف می‌شود. بعد از بازگشت مسئول و تأیید اتصال، کلاس ادامه پیدا می‌کند.'
            : staff ? bellMessage()
            : state.practiceAvailable ? 'آزمایش جمعه برای کلاس تو مجاز است. پس از تأیید اتصال دبیر، خودکار وارد می‌شوی.'
            : 'وقتی اتصال دبیر یا مسئول مدرسه تأیید شود، خودکار وارد کلاس می‌شوی.');
        const local = active?.room.localParticipant;
        el('microphone').disabled = !live || busy || !maySpeak(local);
        const micOn = live && !!local?.isMicrophoneEnabled;
        const micAction = micOn ? 'خاموش‌کردن میکروفون' : 'روشن‌کردن میکروفون';
        el('microphone').setAttribute('aria-pressed', String(micOn));
        el('microphone').setAttribute('aria-label', micAction);
        el('microphone').title = live && !maySpeak(local) ? 'برای روشن‌کردن میکروفون از دبیر نوبت بگیر' : micAction;
        const cam = el('camera');
        if ((active?.cameraTrack || active?.cameraBusy) && (!live || !state.cameraCodec || !mayCamera(local))) stopCamera(active);
        if (live) {
            // Do not reopen a device or browser picker automatically after a profile change.
            const cameraChanged = active.cameraProfile && active.cameraProfile !== profileKey(state.quality?.camera);
            const screenChanged = active.screenProfile && active.screenProfile !== profileKey(state.quality?.screen);
            if (cameraChanged) stopCamera(active);
            if (screenChanged) stopScreen(active);
            if (cameraChanged || screenChanged) note('کیفیت تصویر تغییر کرد؛ برای ادامه، دوربین یا اشتراک صفحه را دوباره روشن کن.');
        }
        const camOn = live && !!active.cameraTrack && !!local.isCameraEnabled;
        const canCamera = live && canCaptureCamera && !!state.cameraCodec && !!state.quality?.camera && mayCamera(local);
        const camAction = camOn ? 'خاموش‌کردن دوربین' : 'روشن‌کردن دوربین';
        cam.hidden = !canCamera;
        cam.disabled = !canCamera || !!active?.cameraBusy;
        cam.setAttribute('aria-pressed', String(camOn));
        cam.setAttribute('aria-label', camAction); cam.title = camAction;
        el('enable-audio').hidden = !live || active.room.canPlaybackAudio;
        if (el('play-class-audio')) el('play-class-audio').hidden = el('enable-audio').hidden;
        updateSubscriptions();
        const canShare = renderScreen();
        root.dataset.extraControls = live && (staff || canCamera || canShare || !el('enable-audio').hidden) ? 'yes' : 'no';
        el('chat-text').disabled = !live || busy;
        el('chat-empty').hidden = chatCursor > 0;
        for (const audio of el('audio-tracks').children) audio.muted = !live;
        renderPeople();
        renderSpeakers();
        renderCameras();
    }

    function clearActivity() {
        if (admitted || chatCursor || board.position().board) {
            el('chat-log').replaceChildren();
            el('chat-text').value = '';
            board.reset();
        }
        if (active) {
            active.speakers = [];
            active.headSeen = null;
            active.headWakeAt = Infinity;
            stopCamera(active); stopScreen(active);
        }
        admitted = false; inkAt = inkWakeAt = aimAt = checkpointAt = Infinity; inkRetryAt = 0;
        chatCursor = 0; seconds = {};
        delete state.profiles; delete state.profilesRev;
        delete state.quality; delete state.qualityRev;
    }
    function suspendActivity() {
        const person = active?.room.localParticipant;
        if (person?.isMicrophoneEnabled) person.setMicrophoneEnabled(false).catch(() => {});
        clearActivity();
    }
    function release(link = active, warn = false) {
        if (!link || active !== link) return;
        const current = scope(link);
        active = null;
        clearTimeout(link.headTimer);
        clearTimeout(link.reconnectTimer);
        link.headQueued = null;
        stopCamera(link); stopScreen(link);
        clearActivity();
        flow++;
        el('audio-tracks').replaceChildren();
        if (warn && current.sid) api('leave', current, {keepalive:true}).catch(() => {});
        // The next identity must not compete with a room still being disconnected.
        retiring = disposeRoom(link.room).finally(() => { retiring = null; render(); refresh(); });
        render();
    }
    function pushChat(values) {
        const messages = [];
        const log = el('chat-log');
        const anchor = log.scrollTop > 24 ? log.firstElementChild : null;
        const oldTop = anchor?.getBoundingClientRect().top;
        const added = [];
        for (const row of values || []) {
            if (row.n <= chatCursor) continue;
            const item = document.createElement('li');
            const meta = document.createElement('div'); meta.className = 'chat-meta';
            const name = document.createElement('bdi'); name.className = 'chat-by'; name.textContent = row.by;
            meta.append(name);
            if (typeof row.clock === 'string' && /^\d{2}:\d{2}$/.test(row.clock)) {
                const stamp = document.createElement('time'); stamp.className = 'chat-clock'; stamp.dir = 'ltr';
                stamp.dateTime = row.clock; stamp.textContent = faDigits(row.clock);
                stamp.title = 'ساعت ارسال به وقت تهران';
                meta.append(stamp);
            }
            const text = document.createElement('span'); text.className = 'chat-text'; text.textContent = row.text;
            item.append(meta,text);
            added.push(item);
            chatCursor = row.n;
            messages.push(row);
        }
        if (!added.length) return messages;
        log.prepend(...added.reverse());
        while (log.children.length > 120) log.lastElementChild.remove();
        el('chat-empty').hidden = true;
        // Preserve the old reading position if the pupil scrolled into the history.
        if (!anchor) log.scrollTop = 0;
        else if (anchor.parentNode === log) log.scrollTop += anchor.getBoundingClientRect().top - oldTop;
        return messages;
    }

    function loadSdk() {
        if (lk?.Room) return Promise.resolve();
        if (sdkLoad) return sdkLoad;
        sdkLoad = new Promise((resolve, reject) => {
            const tag = document.createElement('script');
            const finish = () => {
                clearTimeout(timer);
                tag.onload = tag.onerror = null;
                tag.remove();
                lk = window.LivekitClient;
                if (!lk?.Room) { reject(new PublicError('بخش صدا و تصویر بارگیری نشد. از نمای سبک استفاده کن یا دوباره تلاش کن. (MEDIA-ASSETS)', 503)); return; }
                cameraSource = lk.Track.Source.Camera;
                micSource = lk.Track.Source.Microphone;
                screenSource = lk.Track.Source.ScreenShare;
                resolve();
            };
            const timer = setTimeout(finish, 25000);
            tag.onload = tag.onerror = finish;
            tag.src = root.dataset.sdk;
            document.head.append(tag);
        }).finally(() => { sdkLoad = null; });
        return sdkLoad;
    }

    function makeRoom() {
        return new lk.Room({
            adaptiveStream:false, // Enlarging a tile must not request another receiver or quality layer.
            dynacast:true, // Suspend unused layers if explicitly enabled later; publishers still use one layer.
            singlePeerConnection:false, // Preserve the tested first-speaker fix; publishing does not renegotiate the receiving PC.
            audioCaptureDefaults:{channelCount:1,echoCancellation:true,noiseSuppression:true,autoGainControl:true},
            publishDefaults:{audioPreset:{maxBitrate:12000,priority:'high'},dtx:true,red:false,forceStereo:false},
        });
    }
    const temporaryEntryError = error => !(error instanceof PublicError) || [408,409,429].includes(error.status) || error.status >= 500;
    const awaitingConfirmation = () => active && !active.confirmed && since() < active.confirmBy;
    const failure = (code, text, retry = true, http = null) => ({code,text,retry,http});
    const browserFailure = () => failure('BROWSER-RTC', 'ورود صوتی به HTTPS معتبر و مرورگر سازگار با WebRTC نیاز دارد.', false);
    const confirmationFailure = () => failure('ENTRY-CONFIRM', 'اتصال رسانه برقرار شد، اما سایت هنوز ورود دستگاه را تأیید نکرد.');
    const disconnectedFailure = () => failure('RTC-RECONNECT','ارتباط زندهٔ رسانه قطع شد.');
    const issueText = issue => `${issue.text} (${issue.code})`;
    function schoolFailure(error, stage, action) {
        const status = error instanceof PublicError ? error.status : null;
        if (status === 401) return failure('SCHOOL-SESSION','نشست مدرسه به پایان رسیده است؛ از پنل مدرسه دوباره وارد شو.',false,status);
        if (status === 403) return failure('SCHOOL-ACCESS',action === 'open' ? error.message
            : 'سایت مدرسه اجازهٔ ورود از این حساب یا صفحه را نداد؛ از پنل مدرسه دوباره بررسی کن.',false,status);
        if (status === 409 && action === 'open') return failure('SCHOOL-SLOT',error.message,false,status);
        const text = stage === 'sdk' ? 'بخش صدا و تصویر از سایت بارگیری نشد.'
            : stage === 'site' ? 'دریافت مجوز ورود از سایت مدرسه کامل نشد.' : 'پاسخ معتبر از سایت مدرسه نرسید.';
        return failure(stage === 'sdk' ? 'MEDIA-ASSETS' : stage === 'site' ? 'SITE-TICKET' : 'SITE-STATUS',
            text, temporaryEntryError(error), status);
    }
    function mediaFailure(error, stage) {
        const reason = error?.name === 'ConnectionError' && Number.isInteger(error.reason) ? error.reason : null;
        const reasons = lk?.ConnectionErrorReason;
        const status = Number.isInteger(error?.status) && error.status >= 400 && error.status <= 599 ? error.status : null;
        if (status === 404 && reasons && reason === reasons.NotAllowed) {
            return failure('RTC-ROOM','اتاق رسانه هنگام ورود در دسترس نبود. وضعیت زنگ دوباره بررسی می‌شود.',true,status);
        }
        if ([401,403].includes(status) || (reasons && reason === reasons.NotAllowed)) {
            return failure('RTC-AUTH','سرور رسانه مجوز ورود را نپذیرفت. مسئول مدرسه باید اتصال و تنظیمات کلاس را بررسی کند.',false,status);
        }
        if (status === 429 || status === 503) return failure('RTC-BUSY','سرور رسانه فعلاً اتصال تازه را قبول نمی‌کند.',true,status);
        if (reasons && reason === reasons.LeaveRequest) {
            return failure('RTC-REFUSED','سرور رسانه درخواست ورود را نپذیرفت. با مسئول مدرسه بررسی کن.',false,status);
        }
        if (stage === 'media') return failure('RTC-MEDIA','سرور رسانه پاسخ داد، اما مسیر صدا و تصویر برقرار نشد.',true,status);
        // SDK 2.24.1 preserves reason/status but collapses these two deadlines to Timeout.
        // Match only the known error suffixes; never display SDK messages, URLs or token data.
        if (reasons && reason === reasons.Timeout) {
            if (error.message?.endsWith('while waiting for the first message')) {
                return failure('RTC-SIGNAL-REPLY','اتصال اولیه باز شد، اما پاسخ ورود سرور رسانه به‌موقع نرسید.');
            }
            if (error.message?.endsWith('has timed out (signal)')) {
                return failure('RTC-SIGNAL-OPEN','اتصال اولیه با سرور رسانه به‌موقع باز نشد.');
            }
        }
        return failure('RTC-SIGNAL','ارتباط اولیه با سرور صدا و تصویر برقرار نشد.',true,status);
    }
    async function checkMediaHttps(address, issue) {
        if (!address || offline() || !['RTC-SIGNAL','RTC-SIGNAL-OPEN'].includes(issue.code)) return;
        let url;
        try { url = new URL(address); } catch { return; }
        const scheme = url.protocol === 'wss:' ? 'https:' : url.protocol === 'ws:' ? 'http:' : '';
        if (!scheme) return;
        const endpoint = `${scheme}//${url.host}/healthz`;
        if (signalProbe?.endpoint !== endpoint || since()-signalProbe.at >= 17000) {
            // A response proves only that the HTTPS host was reachable, not WSS, ICE or admission.
            // No bearer, cookies, room, Referer or redirected request leaves the school page here.
            const control = new AbortController();
            const timeout = setTimeout(() => control.abort(),2300);
            const result = fetch(endpoint,{mode:'no-cors',credentials:'omit',referrerPolicy:'no-referrer',
                cache:'no-store',redirect:'error',signal:control.signal,priority:'low'})
                .then(() => 'response', () => 'unconfirmed').finally(() => clearTimeout(timeout));
            signalProbe = {endpoint,result,at:since()};
        }
        issue.https = await signalProbe.result;
        if (entryIssue === issue && !stopped) render();
    }
    function resetEntry() {
        attempts = retryAt = 0; dormant = entrySlow = false; entryIssue = null;
        clearTimeout(slowTimer);
    }
    function stopEntry(issue) {
        wanted = false; autoStart = false; optedIntoTest = false; opening = null; dormant = false; retryAt = 0;
        clearTimeout(slowTimer); entrySlow = false;
        if (issue) entryIssue = issue;
    }
    function retryEntry(issue, ticket) {
        if (!wanted || stopped || permanent) return;
        entryIssue = issue;
        attempts++;
        if (!issue.retry) {
            stopEntry(issue);
            return;
        }
        const running = state.phase === 'live' && state.joinable && !opening;
        if (attempts >= (running ? liveRetryLimit : startRetryLimit)) {
            if (running) { dormant = true; retryAt = 0; }
            else stopEntry(issue); // Do not make another generation of a failed bell indefinitely.
        } else {
            const delay = attempts >= startRetryLimit ? 26000 + Math.random()*6000
                : 650 * (2 ** (attempts - 1)) + Math.random()*300;
            retryAt = since() + delay;
        }
        checkMediaHttps(ticket?.url,issue);
    }
    function disposeRoom(room) {
        return (typeof room.dispose === 'function' ? room.dispose() : room.disconnect()).catch(() => {});
    }
    function openSlot(slot, gesture = false) {
        // The click authorizes this slot only, even if the reply is lost before it identifies a lesson.
        opening ??= {slot, lesson:state.slot === slot ? state.lesson : null, until:performance.now() + openTimeout, restarted:false};
        return enter('open',{slot},gesture);
    }
    async function enter(action, data, gesture = false) {
        if (active || retiring || connecting || dormant || !wanted || stopped || permanent || since() < statusRetryAt) return;
        const pending = ++flow;
        connecting = true;
        entryStage = lk?.Room ? 'site' : 'sdk';
        clearTimeout(slowTimer);
        if (!entrySlow) slowTimer = setTimeout(() => { entrySlow = true; render(); },6500);
        render();
        let link = null, room, ticket, deadline;
        try {
            // Download before opening a room or issuing a short-lived ticket.
            if (!lk?.Room) await loadSdk();
            if (pending !== flow || !wanted || stopped || permanent) return;
            if (lk.isBrowserSupported?.() === false) { retryEntry(browserFailure()); return; }
            entryStage = 'site';
            render();
            room = makeRoom();
            if (gesture) room.startAudio().catch(() => {});
            ticket = await api(action,data);
            if (pending !== flow || !wanted || stopped || permanent) { await disposeRoom(room); return; }
            if (!['url','token','lesson','epoch'].every(key => typeof ticket[key] === 'string' && ticket[key])) {
                throw new PublicError('پاسخ معتبر از سایت مدرسه نرسید.',502);
            }
            entryStage = 'signal';
            if (opening) opening.lesson ??= ticket.lesson;
            link = {room, lesson:ticket.lesson, epoch:ticket.epoch, confirmed:false, confirmBy:since()+confirmationTimeout,
                speakers:[], cameraAttempt:0, cameraTrack:null, cameraCapture:null, cameraBusy:false,
                screenAttempt:0, screenTrack:null, screenBusy:false, cueSeen:new Map()};
            active = link;
            flow++; // Ignore status requests made before this transport was installed.
            render();
            if (lk.RoomEvent.SignalConnected) room.on(lk.RoomEvent.SignalConnected, () => {
                if (active === link && connecting) { entryStage = 'media'; render(); }
            });
            for (const event of [lk.RoomEvent.ParticipantConnected,lk.RoomEvent.ParticipantDisconnected,lk.RoomEvent.LocalTrackPublished,
                lk.RoomEvent.LocalTrackUnpublished,lk.RoomEvent.TrackPublished,lk.RoomEvent.TrackUnpublished,lk.RoomEvent.TrackMuted,lk.RoomEvent.TrackUnmuted,
                lk.RoomEvent.AudioPlaybackStatusChanged,lk.RoomEvent.ConnectionStateChanged]) {
                room.on(event, () => { if (active === link) render(); });
            }
            if (lk.RoomEvent.DataReceived && lk.DataPacket_Kind?.LOSSY !== undefined) {
                room.on(lk.RoomEvent.DataReceived, (payload, person, kind, topic) => {
                    if (topic === headTopic) receiveBoardHead(link,payload,person,kind);
                    else receiveBoardCue(link,payload,person,kind,topic);
                });
            }
            room.on(lk.RoomEvent.ActiveSpeakersChanged, speakers => {
                if (active !== link || !connected()) return;
                link.speakers = speakers;
                renderSpeakers();
            });
            room.on(lk.RoomEvent.TrackSubscribed, (track, pub, person) => {
                if (active !== link) return;
                if (track.kind === lk.Track.Kind.Audio && track.source === micSource && maySpeak(person) && pub.isDesired) {
                    const node = track.attach(); node.muted = !hasAccess(); el('audio-tracks').append(node);
                } else if (track.source === cameraSource) renderCameras();
                else if (track.source === screenSource) renderScreen();
            });
            room.on(lk.RoomEvent.TrackUnsubscribed, track => {
                if (track.kind === lk.Track.Kind.Audio) track.detach().forEach(node => node.remove());
                if (active === link && track.source === cameraSource) renderCameras();
                if (active === link && track.source === screenSource) renderScreen();
            });
            room.on(lk.RoomEvent.ParticipantDisconnected, person => forgetBoardHead(link,person));
            room.on(lk.RoomEvent.ParticipantPermissionsChanged, (_before, person) => {
                if (active !== link) return;
                if (person === room.localParticipant) {
                    if (!maySpeak(person) && person.isMicrophoneEnabled) person.setMicrophoneEnabled(false).catch(() => {});
                    if (!mayCamera(person)) stopCamera(link);
                    if (!mayScreen(person)) stopScreen(link);
                } else if (person?.permissions?.canPublishData !== true) forgetBoardHead(link,person);
                render();
            });
            const retrying = () => {
                if (active !== link || link.reconnecting) return;
                link.reconnecting = true;
                flow++; // A status begun before signal loss cannot readmit this SID.
                if (staff) {
                    if (!connecting) retryEntry(disconnectedFailure());
                    release(link, true); // Stop the staff lease at the first signal-loss event, not just after ICE timeout.
                } else {
                    const last = scope(link);
                    suspendActivity();
                    if (last.sid) api('leave', last, {keepalive:true}).catch(() => {});
                    link.reconnectTimer = setTimeout(() => {
                        if (active !== link || !link.reconnecting) return;
                        retryEntry(disconnectedFailure());
                        release(link); refresh();
                    },15000);
                    render();
                }
                refresh();
            };
            room.on(lk.RoomEvent.SignalReconnecting, retrying);
            room.on(lk.RoomEvent.Reconnecting, retrying);
            room.on(lk.RoomEvent.Reconnected, () => {
                if (active !== link) return;
                clearTimeout(link.reconnectTimer);
                link.reconnecting = false;
                render(); refresh();
            });
            room.on(lk.RoomEvent.Disconnected, (reason) => {
                if (active !== link) return;
                const code = Number.isInteger(reason) ? lk.DisconnectReason?.[reason] : '';
                if (code === 'DUPLICATE_IDENTITY') {
                    stopEntry(failure('DUPLICATE_IDENTITY','این حساب در دستگاه یا صفحهٔ دیگری وارد شده است. برای ورود اینجا، اول صفحهٔ دیگر را ببند.',false));
                } else if (connecting && code !== 'ROOM_DELETED') return; // Initial rejection belongs to connect().
                else if (['PARTICIPANT_REMOVED','USER_REJECTED'].includes(code)) {
                    stopEntry(failure('RTC-REFUSED','سرور رسانه ادامهٔ ورود را نپذیرفت. با مسئول مدرسه بررسی کن.',false));
                } else if (!['ROOM_DELETED','CLIENT_INITIATED'].includes(code)) retryEntry(disconnectedFailure());
                release(link, true); refresh();
            });
            await Promise.race([
                room.connect(ticket.url, ticket.token, {autoSubscribe:false, maxRetries:1, websocketTimeout:12000, peerConnectionTimeout:15000}),
                new Promise((_, reject) => { deadline = setTimeout(() => reject(new Error('RTC deadline')), 28000); }),
            ]);
            if (active === link) entryStage = 'confirm';
        } catch (error) {
            const current = link ? active === link : pending === flow;
            if (current) retryEntry(link ? mediaFailure(error,entryStage) : schoolFailure(error,entryStage,action),ticket);
            if (link && active === link) release(link,true);
            else if (room && !link) await disposeRoom(room);
        } finally {
            clearTimeout(deadline);
            if (!active) { entryStage = ''; clearTimeout(slowTimer); }
            connecting = false;
            render(); refresh();
        }
    }

    function receiveBoard(view, local, requestedAt) {
        if (!view) return;
        // File/page commands and pupil permissions must use the same fresh authority
        // as the board toolbar, including a handoff received between status polls.
        const presenterChanged = staff && (view.navigate === true) !== (state.board?.navigate === true);
        if (board.sync(view, local, requestedAt) === false) {
            delete state.board; // Never authorize cues or page controls from a rejected delta.
            inkWakeAt = performance.now()+100;
            return;
        }
        state.board = view;
        if (view.checkpoint === true) checkpointAt = performance.now()+snapshotPeriod;
        if (presenterChanged) {
            renderArchiveControls();
            renderAccessMenu(hasAccess());
            renderPeople();
        }
        inkRead = performance.now();
        // Keep the pointer visible while it fades, without continuing fast polling for an old snapshot.
        const freshLaser = !board.hasFastLaser?.(view.laser?.by)
            && (view.laser?.points?.at(-1)?.[2] ?? 0) - (inkRead - requestedAt) > 1200;
        inkAt = inkRead + (view.more ? 85 : (view.moving || view.viewMoving || freshLaser ? 280 : 850)) + Math.random()*(view.more ? 35 : 140);
    }
    async function poll(boardOnly) {
        if (polling || stopped || permanent || (connecting && !active)) return; // Don't contend with our own open/ticket.
        boardOnly &&= hasAccess() && !document.hidden;
        polling = true;
        if (!boardOnly) needsRefresh = false;
        const captured = flow;
        const local = connected() ? scope() : {};
        const requestedAt = performance.now();
        try {
            // Hints arriving during this read can schedule a follow-up, still rate limited below.
            inkWakeAt = Infinity;
            if (active) active.headWakeAt = Infinity;
            const position = {...board.position(), compact:true, wire:boardWire, boardNotice:true, pageWire:1,
                checkpoint:requestedAt >= checkpointAt || undefined};
            if (boardOnly) {
                aimAt = Infinity;
                const mutation = board.takeView(), aim = board.takeAim();
                const result = await api('board-sync', {...local, ...position, ...aim, ...mutation});
                if (captured === flow && !stopped && hasAccess() && local.sid === scope().sid) {
                    receiveBoard(result.board, local, requestedAt);
                    const view = result.board;
                    if (view && view === state.board && (mutation.view || aim.aim)) {
                        const mirrored = aim.aim && view.laser?.by === active.room.localParticipant.identity;
                        advertiseHead(active,headOf(view),mirrored ? headLaser : 0);
                    }
                }
                return;
            }
            const people = !document.hidden && !el('people-panel').hidden;
            const result = await api('status', {...local, ...position, chat:chatCursor, people,
                profilesRev:hasAccess() ? state.profilesRev : undefined, qualityRev:hasAccess() ? state.qualityRev : undefined});
            if (captured !== flow || stopped) return;
            const siteReturned = statusFailures > 0;
            statusFailures = statusRetryAt = 0;
            siteIssue = null;
            const prior = state;
            if (result.admitted && result.epoch === prior.epoch && result.lesson === prior.lesson) {
                if (result.profilesRev && result.profilesRev === prior.profilesRev) result.profiles ??= prior.profiles;
                if (result.qualityRev && result.qualityRev === prior.qualityRev) result.quality ??= prior.quality;
            }
            state = result;
            syncSlots();
            if (opening && (state.phase === 'closing' || state.phase === 'reserved'
                || (state.lesson ? (state.slot !== opening.slot || (opening.lesson && state.lesson !== opening.lesson)) : opening.lesson))) {
                stopEntry(); // Never follow a different bell or reopen a finished demo/repeat from an old click.
            }
            if (opening && state.lesson) opening.lesson ??= state.lesson;
            const permittedPhase = state.phase === 'live' || (staff && state.phase === 'starting');
            // 'paused' with ready=false can mean the school momentarily couldn't sample the SFU.
            // Withdraw access now, but retain the same transport briefly if its generation still matches.
            const uncertain = state.phase === 'paused' && state.ready === false;
            if (active && (active.epoch !== state.epoch || active.lesson !== state.lesson || (!permittedPhase && !uncertain))) release(active);
            if (staff && prior.lesson && state.phase === 'idle') { resetEntry(); stopEntry(); }
            if (wanted && !opening && prior.lesson && (state.lesson !== prior.lesson
                || (state.epoch && prior.epoch && state.epoch !== prior.epoch))) resetEntry();
            if (siteReturned && dormant && wanted && state.ready && state.joinable) resetEntry();
            // Repeat choices never auto-open and don't change the ordinary timetable's auto-open rules.
            const regularChoices = (state.schedule?.choices || []).filter(choice => !isRepeatSlot(choice.id));
            // Observe/rejoin one lesson per entry. An old tab never starts the next lesson on its own.
            if (state.lesson || state.phase === 'reserved' || regularChoices.some(choice => choice.id === fridaySlot || choice.manual)
                || (!state.schedule?.timed && regularChoices.length > 1)) autoStart = false;
            if (result.ready && permittedPhase && active && local.sid && scope().sid === local.sid && connected() && result.admitted === true) {
                active.confirmed = true;
                active.unconfirmedSince = null;
                opening = null; resetEntry();
                admitted = true; seconds = result.seconds || {};
                render();
                attention.snapshot(result.profiles, pushChat(result.chat), result.chatMore, active.room.localParticipant.identity);
                receiveBoard(result.board, scope(), requestedAt);
                if (state.board && state.board === result.board) advertiseHead(active,headOf(result.board));
                needsRefresh ||= !!result.chatMore;
            } else {
                suspendActivity();
                if (active && !connecting && !active.reconnecting) {
                    active.unconfirmedSince ??= since();
                    if (active.confirmed ? since() - active.unconfirmedSince >= readmitGrace : !awaitingConfirmation()) {
                        retryEntry(confirmationFailure());
                        release(active,true);
                    }
                }
            }
            if (opening && since() >= opening.until) {
                stopEntry(entryIssue || confirmationFailure()); release(active,true);
            }
            if (!active && !retiring && !dormant && !connecting && wanted && state.ready && since() >= retryAt
                && (!staff || state.slot !== fridaySlot || optedIntoTest)) {
                if (state.joinable) {
                    const info = {lesson:state.lesson,epoch:state.epoch};
                    enter('ticket',info);
                } else if (staff && state.resumable && state.slot) {
                    // Try one fresh generation after an unconfirmed start, never after a lasting error.
                    if (!state.startFailure && !state.callbackMissing) openSlot(state.slot);
                    else if (opening && !opening.restarted) {
                        opening.restarted = true;
                        openSlot(state.slot);
                    } else if (opening) stopEntry();
                } else if (opening && state.phase === 'idle') openSlot(opening.slot);
                else if (autoStart && state.phase === 'idle' && !document.hidden && state.schedule?.date === root.dataset.bellDate
                    && regularChoices.length === 1) {
                    autoStart = false;
                    openSlot(regularChoices[0].id);
                }
            }
        } catch (error) {
            if (captured !== flow || stopped) return;
            if (boardOnly) {
                // A full status read decides admission; do not let a busy ink read renew or tear down a lease.
                inkRetryAt = performance.now()+2200;
                needsRefresh = true;
                return;
            }
            siteIssue = schoolFailure(error,'status');
            if (!siteIssue.retry) {
                permanent = true;
                stopEntry(); release(active, true); clearActivity();
                return;
            }
            // Fail closed on content and publishing, but don't send 'leave' or churn the
            // media SID on a single lost school response. Only a fresh status can readmit.
            statusFailures++;
            statusRetryAt = performance.now() + Math.min(20000, 600 * 2 ** Math.min(6, statusFailures-1)) * (1+Math.random()*.45);
            if (offline()) siteIssue.text = 'مرورگر قطع شبکه را گزارش می‌کند و پاسخ سایت مدرسه نرسید.';
            suspendActivity();
            if (active && !awaitingConfirmation() && statusFailures >= 3) release(active);
            if (opening && since() >= opening.until) {
                stopEntry(entryIssue || confirmationFailure()); release(active,true);
            }
        } finally {
            polling = false;
            if (!boardOnly) {
                // Keep the supervisor pulse and first admission quick. Steady pupils can
                // poll less often, still comfortably inside the unchanged 12 s pulse TTL.
                const now = performance.now();
                const pending = awaitingConfirmation() || !!opening;
                const quick = (active || connecting || (wanted && state.phase === 'starting')) && (staff || !hasAccess());
                statusAt = wanted && !active && !connecting && retryAt > now ? Math.max(now+60,retryAt)
                    : now + (pending ? 760 : quick ? 1900 : hasAccess() ? 3500 : (document.hidden || (!staff && !wanted)) ? 12000 : 4200)
                        + Math.random()*(pending ? 190 : quick ? 270 : 900);
                // First recovery is intentionally quick; repeated failures back off even
                // if UI events or another tab becoming visible request status again.
                if (statusFailures) statusAt = statusRetryAt;
                render();
            }
            schedulePoll();
        }
    }
    function schedulePoll() {
        if (stopped || permanent || polling || (connecting && !active)) return;
        const now = performance.now();
        const heartbeat = Math.max(statusRetryAt-now, needsRefresh ? 30 : Math.max(0,statusAt-now));
        const requested = Math.min(boardRecoveryAt(), inkWakeAt, Math.max(aimAt,inkRead+260),
            Math.max(active?.headWakeAt ?? Infinity,inkRead+260));
        const read = !document.hidden && hasAccess() ? Math.max(0,requested-now,inkRetryAt-now) : Infinity;
        // One reader per tab, so a late ink response cannot undo a newer page or admission state.
        const quick = !needsRefresh && read + 100 < heartbeat;
        clearTimeout(pollTimer);
        pollTimer = setTimeout(() => poll(quick), quick ? read : heartbeat);
    }
    function refresh() {
        if (stopped || permanent) return;
        needsRefresh = true;
        schedulePoll();
    }

    audioOnlyControl?.addEventListener('change', () => { audioOnly = audioOnlyControl.checked; render(); });
    for (const id of panels) {
        const button = el(`toggle-${id}`);
        const panel = el(`${id}-panel`);
        button.addEventListener('click', () => {
            panel.hidden = !panel.hidden;
            button.setAttribute('aria-expanded', String(!panel.hidden));
            if (!panel.hidden) panel.scrollIntoView?.({block:'nearest'});
            if (id === 'people') {
                if (panel.hidden) seconds = {};
                else refresh();
                renderPeople();
            }
        });
    }

    el('microphone').addEventListener('click', () => run(async () => {
        const link = active;
        const local = link?.room.localParticipant;
        if (!hasAccess() || !maySpeak(local)) return;
        const enabling = !local.isMicrophoneEnabled;
        try {
            await local.setMicrophoneEnabled(enabling);
            if (link !== active || !hasAccess() || !maySpeak(local)) { await local.setMicrophoneEnabled(false).catch(() => {}); return; }
            if (local.isMicrophoneEnabled !== enabling) note(microphoneFailure(local,enabling));
        } catch (error) { if (active === link && hasAccess()) note(microphoneFailure(local,enabling,error)); }
    }));
    if (qualityButton) {
        const errorMessage = el('quality-message');
        qualityButton.addEventListener('click', () => {
            if (!hasAccess() || !state.quality?.levels || busy) return;
            for (const key of qualityFields) el(`quality-${key}`).value = state.quality.levels[key];
            errorMessage.hidden = true;
            setAccessMenu(false);
            qualityDialog.showModal();
        });
        el('quality-cancel').addEventListener('click', () => qualityDialog.close());
        qualityDialog.addEventListener('close', () => el('toggle-access').focus());
        el('quality-form').addEventListener('submit', event => {
            event.preventDefault();
            return run(async () => {
                if (!hasAccess() || !state.quality?.levels) return;
                const link = active, local = scope();
                const levels = Object.fromEntries(qualityFields.map(key => [key,el(`quality-${key}`).value]));
                errorMessage.hidden = true;
                try {
                    const result = await api('set-quality', {...local,levels});
                    if (active !== link || !hasAccess() || scope().sid !== local.sid) return;
                    flow++;
                    state = {...state,quality:result.quality,qualityRev:result.qualityRev};
                    qualityDialog.close();
                    note('کیفیت تصویر برای این کلاس ذخیره شد.');
                } catch (err) {
                    put(errorMessage, err instanceof PublicError ? err.message : 'ذخیرهٔ کیفیت کامل نشد؛ دوباره تلاش کن.');
                    errorMessage.hidden = false;
                } finally { refresh(); }
            });
        });
    }

    // Own both the physical capture and, if needed, its pre-encoder square crop.
    // Never publish a camera image in a size larger than the selected profile.
    function cameraCapture(raw, profile, ended) {
        let output = raw, input, timer, stopped = false;
        const stop = () => {
            if (stopped) return;
            stopped = true;
            clearTimeout(timer);
            if (output !== raw) output.stop();
            raw.stop();
            if (input) { input.pause(); input.srcObject = null; }
        };
        const prepare = async () => {
            const {width,height} = raw.getSettings();
            if (width === profile.width && height === profile.height) {
                // With a native crop, keep exact square dimensions even when the device rotates.
                try {
                    await raw.applyConstraints({width:{exact:width},height:{exact:height},aspectRatio:{exact:1},frameRate:{max:profile.frameRate}});
                    const size = raw.getSettings();
                    if (size.width === width && size.height === height && !(size.frameRate > profile.frameRate + .1)) return raw;
                } catch (_) { /* Use the fixed-size canvas instead. */ }
            }
            if (stopped || raw.readyState !== 'live') return null;
            const canvas = document.createElement('canvas');
            canvas.width = profile.width; canvas.height = profile.height;
            const ctx = canvas.getContext('2d', {alpha:false});
            const unsupported = () => new PublicError('این مرورگر نمی‌تواند تصویر مربعِ سبک وبکم را ارسال کند. (CAMERA-CROP)');
            if (!ctx || typeof canvas.captureStream !== 'function') throw unsupported();
            input = document.createElement('video');
            input.muted = true; input.playsInline = true;
            input.srcObject = new window.MediaStream([raw]);
            try { await input.play(); }
            catch (_) { if (stopped) return null; throw unsupported(); }
            if (stopped || raw.readyState !== 'live') return null;
            const stream = canvas.captureStream(profile.frameRate);
            const [track] = stream.getVideoTracks();
            for (const extra of stream.getTracks()) if (extra !== track) extra.stop();
            if (!track) throw unsupported();
            output = track;
            const draw = () => {
                if (stopped) return;
                if (raw.readyState !== 'live' || output.readyState !== 'live') { ended(); return; }
                const w = input.videoWidth, h = input.videoHeight, side = Math.min(w,h);
                try {
                    if (side > 0 && input.readyState >= 2) ctx.drawImage(input, (w-side)/2, (h-side)/2, side, side,
                        0, 0, canvas.width, canvas.height);
                } catch (_) { ended(); return; }
                timer = setTimeout(draw, 1000/profile.frameRate);
            };
            draw();
            return output;
        };
        return {prepare,stop};
    }

    el('camera').addEventListener('click', async () => {
        const link = active, codec = state.cameraCodec, cameraVideo = state.quality?.camera;
        const local = link?.room.localParticipant;
        if (!hasAccess() || !codec || !cameraVideo || !canCaptureCamera || !mayCamera(local) || link.cameraBusy) return;
        link.cameraBusy = true;
        const {sid} = scope(link);
        const attempt = ++link.cameraAttempt, profile = profileKey(cameraVideo);
        const valid = () => link === active && hasAccess() && scope(link).sid === sid && state.cameraCodec === codec
            && mayCamera(local) && link.cameraAttempt === attempt && profile === profileKey(state.quality?.camera);
        render();
        let raw, capture, keep = false;
        try {
            if (link.cameraTrack) { await stopCamera(link); return; }
            link.cameraProfile = profile;
            // The source can be larger than the encoded square to accommodate ordinary camera modes.
            const {width,height,frameRate} = cameraVideo;
            const video = {facingMode:{ideal:'user'}, width:{ideal:width,max:Math.max(width,256)}, height:{ideal:height,max:Math.max(height,144)},
                aspectRatio:{ideal:1}, frameRate:{ideal:frameRate,max:frameRate}};
            const openCamera = () => window.navigator.mediaDevices.getUserMedia({video,audio:false});
            let stream;
            try { stream = await openCamera(); }
            catch (error) {
                if (error?.name !== 'OverconstrainedError' || !valid()) throw error;
                // Devices with a higher minimum native mode still send only the configured square.
                video.width.max = 640; video.height.max = 480;
                stream = await openCamera();
            }
            [raw] = stream.getVideoTracks();
            for (const track of stream.getTracks()) if (track !== raw) track.stop();
            if (!raw) throw new PublicError('مرورگر تصویر دوربین را در اختیار کلاس نگذاشت.');
            if (!valid()) return;
            const ended = () => {
                if (link.cameraCapture !== capture) return;
                stopCamera(link);
                if (active === link) render();
            };
            capture = cameraCapture(raw, cameraVideo, ended);
            link.cameraCapture = capture;
            raw.addEventListener('ended', ended, {once:true});
            const oversized = () => {
                const size = raw.getSettings();
                return size.width > video.width.max || size.height > video.height.max || size.frameRate > frameRate + .1;
            };
            if (oversized()) await raw.applyConstraints(video);
            if (!valid()) return;
            if (oversized()) throw new PublicError('مرورگر نتوانست اندازه یا نرخ فریم وبکم را محدود کند. (CAMERA-SIZE)');
            const outgoing = await capture.prepare();
            if (!valid() || outgoing?.readyState !== 'live') return;
            if (outgoing !== raw) outgoing.addEventListener('ended', ended, {once:true});
            outgoing.contentHint = 'motion';
            const track = new lk.LocalVideoTrack(outgoing);
            link.cameraTrack = track;
            await local.publishTrack(track, {source:cameraSource, videoCodec:codec, simulcast:false, backupCodec:false,
                videoEncoding:{maxBitrate:cameraVideo.bitrate,maxFramerate:frameRate},degradationPreference:'maintain-resolution'});
            keep = valid();
            if (!keep && link.cameraTrack !== track) {
                // A late SDK publication can finish after stopCamera has already taken ownership away.
                track.stop();
                await local.unpublishTrack(track, true).catch(() => {});
            }
        } catch (error) {
            if (valid()) {
                note(error instanceof PublicError ? error.message
                    : ['NotAllowedError','PermissionDeniedError','SecurityError'].includes(error?.name)
                    ? 'مرورگر اجازهٔ استفاده از دوربین را نداده است. (CAMERA-ACCESS)'
                    : error?.name === 'OverconstrainedError' ? 'دستگاه کیفیت سبک وبکم را پشتیبانی نمی‌کند. (CAMERA-SIZE)'
                    : 'دوربین روشن نشد؛ دستگاه یا اتصال رسانه را بررسی کن. (CAMERA-START)');
            }
        } finally {
            if (!keep) {
                if (capture && link.cameraCapture === capture) stopCamera(link);
                else if (capture) capture.stop();
                else raw?.stop();
                if (link.cameraAttempt === attempt) link.cameraProfile = null;
            }
            link.cameraBusy = false;
            if (link === active) render();
        }
    });
    screenVideo?.addEventListener('loadeddata', renderArchiveControls);
    screenVideo?.addEventListener('emptied', renderArchiveControls);
    recordBoard?.addEventListener('click', () => setArchiveSource('board'));
    recordScreen?.addEventListener('click', () => setArchiveSource('screen'));
    if (screenWarning) {
        document.addEventListener('click', event => {
            if (!screenWarning.hidden && !screenWarning.contains(event.target) && !screenToggle?.contains(event.target)) screenWarning.hidden = true;
        }, {capture:true});
        screenToggle?.addEventListener('keydown', event => {
            if (event.key === 'Escape') screenWarning.hidden = true;
        });
    }
    screenToggle?.addEventListener('click', async () => {
        const link = active, shareVideo = state.quality?.screen;
        if (!hasAccess() || state.mediaMode === 'audio' || !state.screenEnabled || link.screenBusy || busy) return;
        if (state.screen && !itsScreen(link)) return;
        if (screenBlocked) {
            if (screenWarning) {
                screenWarning.hidden = !screenWarning.hidden;
                put(screenWarning, screenWarning.hidden ? '' : screenBlocked);
            }
            return; // No reservation, permission change or capture in this browser.
        }
        if (!shareVideo) return;
        const local = scope(link), person = link.room.localParticipant;
        link.screenBusy = true;
        render();
        let raw, attempt;
        try {
            if (!itsScreen(link)) {
                if (!staff) return; // A pupil can use a confirmed invitation, never grant one.
                const result = await api('screen-access',{...local,enabled:true});
                if (link !== active || !hasAccess() || scope().sid !== local.sid) return;
                flow++;
                state = {...state,screen:result.screen};
                note('آماده است؛ دوباره دکمهٔ اشتراک را بزن و یک پنجره یا زبانه انتخاب کن.');
                return;
            }
            if (link.screenTrack) { await giveBackScreen(link); return; }
            if (!mayScreen(person)) return;
            attempt = ++link.screenAttempt;
            const profile = link.screenProfile = profileKey(shareVideo);
            const current = () => link === active && hasAccess() && scope().sid === local.sid && link.screenAttempt === attempt
                && state.screenEnabled && itsScreen(link) && mayScreen(person) && profile === profileKey(state.quality?.screen);
            // A confirmed lease plus an explicit click is required. No saved capture or system sound.
            const {width,height,frameRate} = shareVideo;
            const limits = {width:{max:width},height:{max:height},frameRate:{ideal:frameRate,max:frameRate}};
            const stream = await window.navigator.mediaDevices.getDisplayMedia({video:limits,audio:false,systemAudio:'exclude',
                selfBrowserSurface:'exclude',surfaceSwitching:'exclude'});
            [raw] = stream.getVideoTracks();
            for (const track of stream.getTracks()) if (track !== raw) track.stop();
            if (!raw) throw new PublicError('مرورگر هیچ صفحه‌ای برای ارسال نداده است.');
            if (!current()) { raw.stop(); return; }
            raw.addEventListener('ended', () => {
                if (link.screenTrack?.mediaStreamTrack !== raw) return;
                giveBackScreen(link).catch(() => {}).finally(render);
            },{once:true});
            const oversized = () => {
                const size = raw.getSettings();
                return size.width > width || size.height > height || size.frameRate > frameRate + .1;
            };
            if (oversized()) await raw.applyConstraints(limits);
            if (oversized()) throw new PublicError('مرورگر نتوانست اندازه و سرعت اشتراک را محدود کند.');
            if (!current()) { raw.stop(); return; }
            if (raw.readyState !== 'live') throw new PublicError('اشتراک انتخاب‌شده پیش از ارسال متوقف شد.');
            raw.contentHint = 'detail';
            const track = new lk.LocalVideoTrack(raw);
            link.screenTrack = track;
            await person.publishTrack(track,{source:screenSource,videoCodec:'vp8',simulcast:false,backupCodec:false,
                screenShareEncoding:{maxBitrate:shareVideo.bitrate,maxFramerate:frameRate},degradationPreference:'maintain-resolution'});
            if (!current()) {
                if (link.screenTrack === track) stopScreen(link);
                else { track.stop(); await person.unpublishTrack(track,true).catch(() => {}); }
            }
        } catch (error) {
            raw?.stop();
            if (link === active && hasAccess() && (attempt === undefined || link.screenAttempt === attempt)) {
                await giveBackScreen(link).catch(() => {});
                if (link === active) note(error instanceof PublicError ? error.message : error?.name === 'NotAllowedError'
                    ? 'انتخاب صفحه لغو شد یا مرورگر اجازه نداد.' : 'اشتراک صفحه شروع نشد؛ مرورگر و اتصال را بررسی کن. (SCREEN-START)');
            }
        } finally {
            if (!link.screenTrack && link.screenAttempt === attempt) link.screenProfile = null;
            link.screenBusy = false;
            if (link === active) { refresh(); render(); }
        }
    });
    const playAudio = () => run(async () => {
        if (!hasAccess()) return;
        try { await active.room.startAudio(); }
        catch (_) { throw new PublicError('پخش صدا روی دستگاه شنونده فعال نشد. (AUDIO-PLAYBACK)'); }
    });
    el('enable-audio').addEventListener('click', playAudio);
    el('play-class-audio')?.addEventListener('click',playAudio);
    el('chat-form').addEventListener('submit', event => {
        event.preventDefault();
        run(async () => {
            if (!hasAccess()) return;
            const field = el('chat-text');
            await api('chat', {...scope(), text:field.value}); field.value = ''; refresh();
        });
    });
    el('leave').addEventListener('click', event => {
        if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        // The single exit goes back to the school panel without ending the lesson for everyone.
        wanted = false; stopped = true; flow++; clearTimeout(pollTimer); clearTimeout(slowTimer);
        clearStudy(); release(active,true);
    });
    if (staff) {
        el('slot').addEventListener('change', () => { autoStart = false; render(); });
        el('open').addEventListener('click', () => run(async () => {
            if (state.phase === 'closing' || !state.ready || permanent || active || retiring || connecting || opening) return;
            const choice = state.slot || el('slot').value;
            const slot = choice === fridaySlot || isRepeatSlot(choice) ? choice : Number(choice);
            if (!slot) return;
            optedIntoTest = slot === fridaySlot;
            wanted = true;
            autoStart = false;
            resetEntry(); note();
            if (state.joinable) await enter('ticket',{lesson:state.lesson,epoch:state.epoch},true);
            else await openSlot(slot,true);
        }));
        el('toggle-access').addEventListener('click', () => setAccessMenu(el('access-menu').hidden));
        document.addEventListener('click', event => {
            if (!el('access-menu').hidden && !el('room-permissions').contains(event.target)) setAccessMenu(false);
        });
        document.addEventListener('keydown', event => {
            if (event.key === 'Escape' && !cameraPreview.open && !el('access-menu').hidden) { event.preventDefault(); setAccessMenu(false, true); }
        });
        for (const feature of Object.keys(features)) {
            el(`all-${feature}-give`).addEventListener('click', () => changeAccess(feature,true));
            el(`all-${feature}-cut`).addEventListener('click', () => changeAccess(feature,false));
        }
        if (recordButton) {
            recordButton.addEventListener('click', () => {
                if (!hasAccess() || busy || !state.recording?.start) return;
                setAccessMenu(false);
                const demo = state.slot === fridaySlot;
                const help = el('record-practice-help');
                if (help) help.hidden = !demo;
                recordStart.setAttribute('aria-describedby', `record-start-help${demo ? ' record-practice-help' : ''}`);
                recordStart.showModal();
            });
            el('record-start-cancel').addEventListener('click', () => recordStart.close());
            recordStart.addEventListener('close', () => el('toggle-access').focus());
            el('record-start-yes').addEventListener('click', () => {
                recordStart.close();
                return run(async () => {
                    if (!hasAccess() || !state.recording?.start) return;
                    const local = scope();
                    const result = await api('start-recording',local);
                    if (state.lesson === local.lesson) state = {...state,recording:result.recording};
                    refresh();
                });
            });
            el('record-close-cancel').addEventListener('click', () => recordClose.close());
            recordClose.addEventListener('close', () => { closeIntent = null; el('toggle-access').focus(); });
            for (const [id,sendRecording] of [['record-close-yes',true],['record-close-no',false]]) {
                el(id).addEventListener('click', () => {
                    const intent = closeIntent;
                    recordClose.close();
                    if (intent && state.lesson === intent.lesson) return finishClass(intent.lesson,intent.test,{recording:intent.recording,sendRecording});
                });
            }
        }
        function finishClass(lesson, test, choice = {}) {
            return run(async () => {
                setAccessMenu(false, true);
                const prior = {wanted,optedIntoTest,opening};
                wanted = false; optedIntoTest = false; opening = null; flow++;
                let reply;
                try { reply = await api('close',{lesson,...choice}); }
                catch (error) { ({wanted,optedIntoTest,opening} = prior); refresh(); throw error; }
                release(active,true);
                state = {phase:'idle', ready:null};
                syncSlots();
                const base = test ? 'اتاق آزمایشی بسته شد؛ گزارشی ثبت نشد.' : 'زنگ پایان یافت.';
                const completion = reply.recording === 'queued' ? 'ساخت و ارسال فیلم به گروه کلاس در صف قرار گرفت.'
                    : reply.recording === 'discarded' ? 'فیلم ارسال نمی‌شود و نسخهٔ موقت حذف خواهد شد.'
                    : test ? '' : 'گزارش حضور در پنل ثبت شد.';
                note(completion ? `${base} ${completion}` : base);
                refresh();
            });
        }
        el('close').addEventListener('click', () => {
            const {lesson,recording} = state;
            const test = state.slot === fridaySlot;
            if (!lesson || busy) return;
            if (recording?.confirm && recordClose) {
                closeIntent = {lesson,test,recording:recording.id};
                put(el('record-close-help'), recording.canSend
                    ? `مقصد: ${recording.messenger} — ${recording.group}. ساخت فیلم زودتر از ${persian.format(recording.delayMinutes ?? 180)} دقیقه پس از پایان کلاس شروع نمی‌شود و ممکن است در صف بماند. «خیر» کلاس را بدون ساخت فیلم می‌بندد.`
                    : 'فقط دبیر همین زنگ یا مدیر مجاز می‌تواند ارسال فیلم را تأیید کند. با «خیر» کلاس بدون ارسال بسته می‌شود.');
                el('record-close-yes').disabled = recording.canSend !== true;
                setAccessMenu(false);
                recordClose.showModal();
            } else if (window.confirm(test ? 'اتاق آزمایشی برای همه بسته شود؟ تا پایان جمعه می‌توان دوباره آن را باز کرد.' : 'کلاس برای همه پایان یابد و گزارش حضور ثبت شود؟')) {
                finishClass(lesson,test);
            }
        });
    }
    el('join')?.addEventListener('click', () => {
        if (permanent || active || retiring || connecting || opening) return;
        wanted = true; resetEntry(); note(); render(); refresh();
    });
    window.addEventListener('pagehide', () => {
        stopped = true; flow++; clearTimeout(pollTimer); clearTimeout(slowTimer);
        clearStudy(); release(active,true);
    });
    window.addEventListener('pageshow', event => { if (event.persisted) { stopped = false; refresh(); } });
    document.addEventListener('visibilitychange', () => { render(); if (!document.hidden) refresh(); });
    window.addEventListener('online', () => {
        if (stopped || permanent || since()-lastOnline < 4000) return;
        lastOnline = since();
        const wake = since()+250+Math.random()*800;
        if (statusFailures) statusRetryAt = wake;
        if (wanted && !active && !connecting && entryIssue?.retry) {
            if (dormant) { dormant = false; attempts = 0; }
            retryAt = wake; statusRetryAt = wake;
        }
        refresh();
    });
    if (!window.isSecureContext || (!lk && (typeof window.RTCPeerConnection !== 'function' || typeof window.WebSocket !== 'function'))
        || typeof fetch !== 'function' || typeof AbortController !== 'function') {
        permanent = true;
        entryIssue = browserFailure();
    }
    render();
    root.dataset.entryReady = 'yes';
    if (!staff) statusAt = performance.now() + Math.random()*700; // Flatten the first waiting-room burst.
    schedulePoll();
})();
