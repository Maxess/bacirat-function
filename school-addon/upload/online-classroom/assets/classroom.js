(() => {
    'use strict';
    const el = (id) => document.getElementById(id);
    class PublicError extends Error {
        constructor(message, status) { super(message); this.status = status; }
    }
    async function request(root, action, data = {}, {multipart = false, keepalive = false} = {}) {
        const ctl = new AbortController();
        const timeout = action === 'status' && portalRoom() && (!data.sid || data.slowLink) ? (data.sid ? 10000 : 24000) : multipart ? (action === 'upload' ? 90000 : 18000) : action === 'board-sync' ? 2300 : action === 'board-ink' && Number.isSafeInteger(data.seq) ? 3000
            : action === 'book-import' ? 45000 : action === 'open' || action === 'ticket' || (action === 'status' && !data.sid) ? 14000 : 7000;
        const timer = setTimeout(() => ctl.abort(), timeout);
        try {
            const headers = {'X-Classroom-CSRF': root.dataset.csrf};
            let body;
            if (multipart) body = data;
            else { headers['Content-Type'] = 'application/json'; body = JSON.stringify({action, ...data}); }
            const priority = ['status','open','ticket','leave'].includes(action) ? 'high' : action === 'book-import' ? 'low' : 'auto';
            // A standalone classroom never follows a school URL, even if the template is stale.
            const endpoint = root.dataset.portal === 'yes' ? '/?app=room&route=api' : root.dataset.api;
            const res = await fetch(endpoint, {method:'POST', credentials:'same-origin', cache:'no-store',
                headers, body, signal:ctl.signal, keepalive, priority, redirect:'manual'});
            if (res.type === 'opaqueredirect' || res.redirected) throw new PublicError('صفحهٔ کلاس را از پرتال دوباره باز کن.', 401);
            const reply = await res.json().catch(error => {
                if (ctl.signal.aborted || (res.ok && error?.name !== 'SyntaxError')) throw error;
                return null;
            });
            if (portalRoom() && action === 'status' && res.ok && (reply?.ok !== true || typeof reply.phase !== 'string')) {
                const invalid = new PublicError('پاسخ وضعیت کلاس ناقص بود.',0);
                invalid.transport = 'INCOMPLETE';
                throw invalid;
            }
            if (!res.ok || reply?.ok !== true) throw new PublicError((typeof reply?.message === 'string' && reply.message) || 'پاسخ معتبر از پرتال نرسید.', res.ok ? 502 : res.status);
            if (!reply.notified && portalRoom() && ['chat','set-access','set-wake','screen-access','set-quality','start-recording','record-source','guest-access'].includes(action)) {
                announceChange(data.sid);
            }
            return reply;
        } catch (error) {
            if (portalRoom() && !(error instanceof PublicError)) {
                const transport = new PublicError('ارتباط با پرتال برقرار نشد.', 0);
                transport.transport = ctl.signal.aborted ? 'TIMEOUT' : 'NETWORK';
                throw transport;
            }
            throw error;
        } finally {
            clearTimeout(timer);
        }
    }

    const root = el('classroom');
    if (!root) return;
    const portalRoom = () => root.dataset.portal === 'yes' || root.dataset.api.startsWith('/?app=room&');
    const stages = {sdk:'دریافت ابزار کلاس',site:'دریافت مجوز زنگ',signal:'اتصال به سرور رسانه',media:'برقراری صدا و تصویر',confirm:'تأیید حضور در کلاس'};
    let lk = window.LivekitClient, sdkLoad;
    let cameraSource = lk?.Track.Source.Camera, micSource = lk?.Track.Source.Microphone, screenSource = lk?.Track.Source.ScreenShare;
    const network = window.navigator?.connection;
    const mediaDevices = window.navigator?.mediaDevices;
    const canUseMediaDevices = typeof mediaDevices?.getUserMedia === 'function';
    const audioOnlyControl = el('audio-only');
    let audioOnly = root.dataset.audio === 'yes' || network?.saveData === true
        || ['slow-2g','2g','3g'].includes(network?.effectiveType);
    const fridaySlot = 'friday-test';
    const boardWire = 1, boardCueTopic = 'baci.board.cue.v1', boardCueLimit = 512;
    const headTopic = 'baci.board.head.v1', headPace = 220, headTTL = 5000, headRecovery = 2200;
    const headLaser = 1, headAccess = 2, headPage = 4;
    const snapshotPeriod = 12000;
    const confirmationTimeout = 38000; // Last resort if status goes away; the server's startup cutoff remains authoritative.
    // A thin line loses a poll or two all the time. Tearing the transport down and reconnecting on
    // that was what left pupils staring at "the teacher put the class on hold" for no reason, so
    // the window is generous: thirteen seconds is shorter than a single slow school response.
    const liveRetryLimit = 4, startRetryLimit = 3, readmitGrace = 40000;
    const openTimeout = portalRoom() ? 190000 : 75000; // At most the original startup and one fresh transport.
    const isRepeatSlot = value => typeof value === 'string' && /^repeat-[a-f0-9]{32}$/.test(value);
    const staff = root.dataset.moderator === 'yes';
    const roomClass = Number(root.dataset.class);
    const api = (action, data = {}, options) => request(root, action, {class: roomClass, ...data}, options);
    const student = (id) => /^student-[1-9]\d{0,17}$/.test(id);
    const guest = (id) => /^guest-[1-9]\d{0,5}$/.test(id);
    const persian = new Intl.NumberFormat('fa-IR');
    const faDigits = text => text.replace(/[0-9]/g, digit => persian.format(Number(digit)));
    const put = (node, text) => { if (node.textContent !== text) node.textContent = text; };
    const entryDeviceNames = {microphone:'میکروفون',camera:'دوربین'};
    const issueLabels = {
        'BROWSER-RTC':'این مرورگر با کلاس سازگار نیست',
        'SCHOOL-SESSION':'نشست مدرسه منقضی شده است',
        'SCHOOL-ACCESS':'دسترسی به کلاس تأیید نشد',
        'SCHOOL-SLOT':'این کلاس اکنون در دسترس نیست',
        'RTC-AUTH':'ورود به کلاس پذیرفته نشد',
        'RTC-REFUSED':'ورود به کلاس پذیرفته نشد',
        'DUPLICATE_IDENTITY':'این حساب در دستگاه دیگری باز است',
        'MEDIA-ASSETS':'مرورگر نتوانست کلاس را باز کند',
    };
    const permissionDenied = error => ['NotAllowedError','PermissionDeniedError','SecurityError'].includes(error?.name);
    function safeDeviceName(value) {
        return typeof value === 'string' ? value.trim().replace(/\s+/g,' ').slice(0,100) : '';
    }
    function deviceTrack(stream, device) {
        const getter = device === 'microphone' ? 'getAudioTracks' : 'getVideoTracks';
        try { return typeof stream?.[getter] === 'function' ? stream[getter]().find(track => track && track.readyState !== 'ended') || null : null; }
        catch (_) { return null; }
    }
    async function deviceName(device, track) {
        const label = safeDeviceName(track?.label);
        if (label) return label;
        let id = '';
        try { id = track?.getSettings?.().deviceId || ''; } catch (_) { /* The track label may still be available. */ }
        if (typeof mediaDevices?.enumerateDevices === 'function') {
            try {
                const kind = device === 'microphone' ? 'audioinput' : 'videoinput';
                const devices = await mediaDevices.enumerateDevices();
                const match = devices.find(item => item.kind === kind && (!id || item.deviceId === id) && safeDeviceName(item.label));
                if (match) return safeDeviceName(match.label);
            } catch (_) { /* Some browsers hide labels or do not implement enumeration. */ }
        }
        return 'نامشخص';
    }
    function setEntryDevice(device, state, name = '', reason = '') {
        const node = el(`device-${device}`), label = el(`device-${device}-label`);
        if (!node || !label) return;
        node.setAttribute('data-state',state);
        const status = state === 'ready' ? 'آماده'
            : state === 'error' && reason === 'permission' ? 'اجازهٔ دسترسی داده نشده'
            : state === 'error' ? 'در دسترس نیست' : 'در حال بررسی';
        const namedDevice = name ? ` «${safeDeviceName(name)}»` : '';
        put(label,`${entryDeviceNames[device]}${namedDevice}: ${status}`);
    }
    function stopCapture(stream) {
        try { for (const track of stream?.getTracks?.() || []) { try { track.stop(); } catch (_) {} } } catch (_) {}
    }
    async function probeEntryDevice(device) {
        let stream;
        try {
            const constraints = device === 'microphone' ? {audio:true,video:false} : {audio:false,video:true};
            stream = await mediaDevices.getUserMedia(constraints);
            const track = deviceTrack(stream,device);
            return {ready:!!track,name:await deviceName(device,track),reason:track ? '' : 'unavailable'};
        } catch (error) {
            return {ready:false,name:await deviceName(device,null),reason:permissionDenied(error) ? 'permission' : 'unavailable'};
        } finally { stopCapture(stream); }
    }
    async function checkEntryDevices() {
        if (staff) return;
        const generation = ++entryDeviceCheck;
        const current = () => generation === entryDeviceCheck && !stopped;
        if (!canUseMediaDevices) {
            setEntryDevice('microphone','error','نامشخص','unavailable');
            setEntryDevice('camera','error','نامشخص','unavailable');
            return;
        }
        setEntryDevice('microphone','checking');
        setEntryDevice('camera','checking');
        let stream, microphone = null, camera = null, retryIndividually = false;
        try {
            // Ask once when possible, identify each device, then release both tracks immediately.
            stream = await mediaDevices.getUserMedia({audio:true,video:true});
            const microphoneTrack = deviceTrack(stream,'microphone'), cameraTrack = deviceTrack(stream,'camera');
            const [microphoneName,cameraName] = await Promise.all([
                deviceName('microphone',microphoneTrack), deviceName('camera',cameraTrack),
            ]);
            microphone = {ready:!!microphoneTrack,name:microphoneName,reason:microphoneTrack ? '' : 'unavailable'};
            camera = {ready:!!cameraTrack,name:cameraName,reason:cameraTrack ? '' : 'unavailable'};
        } catch (_) {
            // A combined request cannot say which device was denied or missing; check each separately.
            retryIndividually = true;
        } finally { stopCapture(stream); }
        if (retryIndividually || !microphone?.ready || !camera?.ready) {
            const [checkedMicrophone,checkedCamera] = await Promise.all([
                microphone?.ready && !retryIndividually ? microphone : probeEntryDevice('microphone'),
                camera?.ready && !retryIndividually ? camera : probeEntryDevice('camera'),
            ]);
            microphone = checkedMicrophone; camera = checkedCamera;
        }
        if (current()) {
            setEntryDevice('microphone',microphone?.ready ? 'ready' : 'error',microphone?.name,microphone?.reason);
            setEntryDevice('camera',camera?.ready ? 'ready' : 'error',camera?.name,camera?.reason);
        }
    }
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
    const canCaptureCamera = canUseMediaDevices;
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
    let statusLostAt = null, slowUntil = 0;
    let statusFailures = 0, statusRetryAt = 0, siteIssue = null, entryStage = '', entryIssue = null;
    let lastOnline = -Infinity, entryDeviceCheck = 0;
    const offline = () => window.navigator?.onLine === false;
    const since = () => performance.now();
    let statusAt = 0, inkAt = Infinity, inkWakeAt = Infinity, aimAt = Infinity, inkRead = 0, inkRetryAt = 0, checkpointAt = Infinity;
    let calmPolls = 0, boardBusy = true;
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
    // LiveKit changes room.state BEFORE emitting SignalReconnecting. The media
    // peer can still be healthy: keep pulsing the already admitted SID only.
    function signalOnly(link) {
        return portalRoom() && link?.confirmed && !link.reconnecting && link.admittedSid
            && link.admittedSid === link.room.localParticipant.sid
            && link.room.state === lk.ConnectionState.SignalReconnecting;
    }
    function connected() {
        return !!active && !active.reconnecting && (active.room.state === lk?.ConnectionState.Connected || !!signalOnly(active));
    }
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
        if (guest(person.identity)) return state.profiles?.[person.identity]?.name || person.name || 'کاربر مهمان';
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
            // Authority and page hints keep the fast read; plain committed ink waits for
            // the coarser floor below, because a whole class follows every ink hint.
            if ((flags & headAccess) || ((flags & headLaser) && !board.hasFastLaser?.(person.identity))
                || ((flags & headPage) && rev === current.rev && board.missingPreview?.())) link.headFast = true;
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
        const recovery = Math.min(inkRead + headRecovery + (active.headJitter ??= Math.random()*180), hint.at + headTTL);
        return inkAt === Infinity ? recovery : Math.max(inkAt, recovery);
    }

    function forgetBoardHead(link, person) {
        if (active !== link || link.headSeen?.sid !== person?.sid || !link.headSeen) return;
        // An expired data path falls back immediately, not at the old recovery timer.
        link.headSeen = null;
        link.headWakeAt = Infinity;
        link.headFast = false;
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
                state = {...state, access:result.access, rosterRev:undefined};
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

    function changeGuestAccess(enabled) {
        return run(async () => {
            if (!staff || !hasAccess()) return;
            const link = active, local = scope(link);
            try {
                const result = await api('guest-access', {...local, enabled});
                if (active !== link || !hasAccess() || scope().sid !== local.sid) return;
                state = {...state, guest:result.guest};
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

    // A user toggle stops the hardware, not the RTP sender. Reuse the negotiated
    // publication on the next click; permission loss still tears it down.
    async function parkCamera(link) {
        const track = link.cameraTrack;
        if (!portalRoom() || !track?.replaceTrack || !track.mute || !track.unmute) return stopCamera(link);
        link.parkedCamera = {track,profile:link.cameraProfile};
        link.cameraTrack = link.cameraProfile = null;
        link.cameraCapture?.stop();
        link.cameraCapture = null;
        try { await track.mute(); }
        catch (_) { if (link.parkedCamera?.track === track) stopCamera(link); }
    }
    function stopCamera(link) {
        link.cameraAttempt++;
        const track = link.cameraTrack || link.parkedCamera?.track, capture = link.cameraCapture;
        link.parkedCamera = null;
        link.cameraTrack = link.cameraCapture = link.cameraProfile = null;
        capture?.stop();
        if (!track) return;
        // End capture immediately, even if signaling is unavailable or permission was revoked mid-publish.
        track.stop();
        return link.room.localParticipant.unpublishTrack(track, true).catch(() => {});
    }
    function mayShareSound(person) {
        return mayScreen(person) && person.permissions.canPublishSources.includes(4)
            && person.identity === state.screen?.identity && person.sid === state.screen.sid;
    }
    function receiveAudio(person,pub) {
        if (pub.source === micSource) return maySpeak(person);
        return !!lk.Track.Source.ScreenShareAudio && pub.source === lk.Track.Source.ScreenShareAudio && mayShareSound(person);
    }
    function canReceiveVideo(person, pub) {
        if (!hasAccess() || audioOnly || state.mediaMode === 'audio' || document.hidden || pub.kind !== lk.Track.Kind.Video || pub.isMuted) return false;
        if (pub.source === cameraSource) return !!state.cameraCodec && mayCamera(person) && pub === person.getTrackPublication(cameraSource);
        return pub.source === screenSource && mayScreen(person) && person.identity === state.screen?.identity && person.sid === state.screen.sid
            && pub === person.getTrackPublication(screenSource);
    }

    // Subscribe only after confirmed admission. The presenter's screen and any permitted
    // webcams can coexist; neither changes voice/board, and a hidden tab stops receiving video.
    // Data packets carry no authority or content. They only accelerate the next
    // authenticated read. Lost packets are repaired by the normal lease renewal.
    const changeTopic = 'baci.invalidate.1';
    function announceChange(sid) {
        const local = active?.room.localParticipant;
        if (!staff || !sid || local?.sid !== sid || !hasAccess() || !local.permissions?.canPublishData) return;
        local.publishData?.(new Uint8Array([1]),{reliable:true,topic:changeTopic}).catch(()=>{});
    }
    function nudgeStatus(link) {
        if (!portalRoom() || active !== link || !hasAccess() || statusFailures) return;
        // A scheduled full read can consume all earlier invalidations. An event
        // arriving during that read sets dirty again and cannot be swallowed.
        link.dirty = true;
        if (link.nudge) return;
        // Spread fan-out, coalesce bursts and avoid turning a cue into a request storm.
        const delay = Math.max(0,(link.nextNudge || 0)-since()) + 80 + Math.random()*420;
        link.nudge = setTimeout(()=>{
            link.nudge = null;
            if (active !== link || !hasAccess() || statusFailures || !link.dirty) return;
            link.nextNudge = since()+2000;
            refresh();
        },delay);
    }
    const economical = () => network?.saveData || ['slow-2g','2g','3g'].includes(network?.effectiveType);
    function cameraLayers(profile,codec) {
        // Don't spend extra uplink on unknown/weak networks or small cameras.
        if (!portalRoom() || !staff || codec !== 'vp8' || profile.width < 480 || !lk.VideoPreset
            || network?.effectiveType !== '4g' || economical() || since() < slowUntil
            || active?.room.localParticipant.connectionQuality !== 'excellent') return {simulcast:false};
        return {simulcast:true, videoSimulcastLayers:[new lk.VideoPreset(120,120,25000,8)]};
    }
    // One observer for the room. Pause forwarding at the SFU, not just playback;
    // retaining the DOM tile lets scrolling resume the same receiver.
    const offscreen = new WeakSet();
    const pausedVideo = new WeakSet();
    const viewport = window.IntersectionObserver && new window.IntersectionObserver(entries=>{
        let changed = false;
        for (const entry of entries) {
            if (offscreen.has(entry.target) === !entry.isIntersecting) continue;
            if (entry.isIntersecting) offscreen.delete(entry.target);
            else offscreen.add(entry.target);
            changed = true;
        }
        if (changed && hasAccess()) updateSubscriptions();
    });
    const requestedLayer = new WeakMap();
    function updateSubscriptions() {
        if (!active || !connected()) return;
        const live = hasAccess();
        if (active.constrained && since() >= active.recoverAfter && ['good','excellent'].includes(active.room.localParticipant.connectionQuality)) active.constrained = false;
        for (const person of active.room.remoteParticipants.values()) {
            for (const pub of person.trackPublications.values()) {
                const wanted = (live && pub.kind === lk.Track.Kind.Audio && receiveAudio(person,pub)
                    && pub === person.getTrackPublication(pub.source)) || canReceiveVideo(person, pub);
                if (pub.isDesired !== wanted) pub.setSubscribed(wanted);
                if (portalRoom() && wanted && pub.kind === lk.Track.Kind.Video && pub.setEnabled) {
                    const camera = pub.source === cameraSource;
                    const node = camera ? cameraTiles.get(person.identity)?.video : screenVideo;
                    const enlarged = previewTile && previewTile.track === pub.track;
                    const pause = !enlarged && (offscreen.has(node) || !!previewTile
                        || (camera && !!active.constrained && !!shownScreen));
                    if (pause !== pausedVideo.has(pub)) {
                        pub.setEnabled(!pause);
                        if (pause) pausedVideo.add(pub); else pausedVideo.delete(pub);
                    }
                }
                if (portalRoom() && wanted && pub.source === cameraSource && pub.setVideoQuality && lk.VideoQuality) {
                    // The strip is at most 6.5rem wide. Request the 120px layer
                    // unless this camera is enlarged; never change the recorder or screen.
                    const thumbnail = pub.simulcasted === true && (!previewTile || previewTile.track !== pub.track);
                    const low = thumbnail || economical() || active.constrained;
                    const layer = low ? lk.VideoQuality.LOW : lk.VideoQuality.HIGH;
                    if (requestedLayer.get(pub) !== layer) {
                        pub.setVideoQuality(layer);
                        requestedLayer.set(pub,layer);
                    }
                } else requestedLayer.delete(pub);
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
        // Keep the existing receiver, changing only its requested layer.
        if (portalRoom()) updateSubscriptions();
        tile.track.attach(previewVideo);
    }
    cameraPreview.addEventListener('close', () => {
        if (cameraPreview.open) return;
        detachCameraPreview();
        if (portalRoom() && hasAccess()) updateSubscriptions();
    });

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
            viewport?.unobserve(tile.video);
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
                if (portalRoom() && id !== active.room.localParticipant.identity) viewport?.observe(video);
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
        removeInput(link,'sound');
        link.pendingScreenSound?.stop();
        link.pendingScreenSound = null;
        const sound = link.screenSound;
        link.screenSound = null;
        if (sound) {
            sound.stop();
            link.room.localParticipant.unpublishTrack(sound,true).catch(() => {});
        }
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
        // The board is the default archive source, so its control is on unless the server says
        // the film is already fed by a teacher screen or webcam and the operator turned it off.
        const boardShown = prefs?.board !== false || !(prefs?.screen || prefs?.camera);
        for (const [button,selected,visible] of [[recordBoard,boardShown,allowed],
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
        if (active?.mix?.inputs.sound && !mayShareSound(local)) removeInput(active,'sound');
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
            if (portalRoom() && screenVideo) {
                viewport?.unobserve(screenVideo);
                offscreen.delete(screenVideo);
                if (display && !mine) viewport?.observe(screenVideo);
            }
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
        const guestOn = state.guest?.enabled === true;
        el('guest-entry').hidden = !live;
        el('guest-link-row').hidden = !live || !guestOn;
        el('guest-access').setAttribute('aria-pressed', String(guestOn));
        el('guest-access').disabled = !live || busy;
        if (guestOn && state.guest?.url) el('guest-link').value = state.guest.url;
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
        const unavailable = state.slot ? [] : state.schedule?.unavailable || [];
        const key = JSON.stringify([choices, unavailable]);
        if (key === slotKey) return;
        slotKey = key;
        const value = field.value;
        const option = (id, label) => {
            const node = document.createElement('option');
            node.value = String(id); node.textContent = faDigits(label);
            return node;
        };
        field.replaceChildren(option('', 'انتخاب زنگ'), ...choices.map(({id, label}) => option(id, label)),
            ...unavailable.map(label => Object.assign(option('', label), {disabled:true})));
        field.value = choices.some(({id}) => String(id) === value) ? value : choices.length === 1 ? String(choices[0].id) : '';
    }
    function render() {
        const live = hasAccess();
        const phase = state.phase;
        const serverIssue = state.ready === false || state.startFailure === 'media' ? failure('SCHOOL-MEDIA','ارتباط پرتال با سرور رسانه تأیید نشد.')
            : state.callbackMissing ? failure('SCHOOL-CALLBACK','اتصال دبیر دیده شد، اما رویداد امضاشدهٔ LiveKit نرسید. مدیر مدرسه دریافت وب‌هوک را بررسی کند.')
            : state.startFailure === 'presence' ? failure('ENTRY-CONFIRM','ورود اولیه در مهلت تعیین‌شده تأیید نشد.') : null;
        const issue = siteIssue || serverIssue || entryIssue;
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
        // Keep the room frame during a real ICE restart, never the grants. The
        // suspended board/chat are reset and controls stay inert until readmission.
        const recovering = !live && portalRoom() && !!active?.admittedSid && wanted && !permanent && issue?.code !== 'ROOM-UI'
            && active.lesson === state.lesson && active.epoch === state.epoch && phase === 'live'
            && (statusFailures > 0 || active.reconnecting || active.room.state === lk.ConnectionState.Reconnecting || !active.confirmed);
        el('live-panel').hidden = !live && !recovering;
        el('live-panel').inert = !live;
        waiting.hidden = live || recovering;
        const entryInProgress = connecting || !!active || !!retiring || !!opening || phase === 'starting' || (phase === 'live' && !dormant);
        const waitMessage = issueLabels[issue?.code]
            || (phase === 'paused' && state.ready !== false && !siteIssue ? 'دبیر کلاس را در حالت انتظار قرار داده است'
                : state.ready === null || state.ready === false || !!siteIssue || entryInProgress || !!issue?.retry ? 'در حال اتصال به کلاس'
                : ['idle','closing','reserved'].includes(phase) ? 'کلاسی در حال برگزاری نیست'
                : 'در حال اتصال به کلاس');
        waiting.dataset.wait = !live && !permanent && (state.ready === null || state.ready === false || entryInProgress || (!!issue?.retry && !dormant)) ? 'yes' : 'no';
        let detail = waitMessage;
        if (portalRoom() && !live) {
            const stage = connecting || active ? entryStage : '';
            if (recovering && statusFailures) detail = 'ارتباط با پورتال ضعیف است؛ بازیابی خودکار…';
            else if (recovering) detail = 'اتصال صدا و تصویر در حال بازیابی است؛ در کلاس بمانید.';
            else if (active?.reconnecting) detail = 'در حال بازیابی ارتباط رسانه…';
            else if (issue) {
                const code = issue.code.replace(/^SCHOOL-/, 'PORTAL-');
                const message = (issueLabels[issue.code] || issue.text).replace(/(?:سایت |هاست )?مدرسه/g,'پرتال');
                detail = `${message} (${code}${issue.http ? ' '+issue.http : ''})`;
            }
            else if (stage && stages[stage]) detail = `${stages[stage]}…`;
            else if (state.ready === null) detail = 'دریافت وضعیت کلاس… (STATUS)';
            else if (phase === 'starting') detail = 'در انتظار تأیید شروع زنگ (STARTING)';
            else if (phase === 'live') detail = 'در انتظار مجوز پیوستن به زنگ (JOIN)';
            else if (opening) detail = 'در حال آماده‌سازی زنگ (OPEN)';
            else if (phase === 'idle' && staff) detail = state.schedule?.choices?.length ? 'زنگ را انتخاب کنید و «شروع زنگ» را بزنید.' : state.schedule?.unavailable?.length ? 'زنگ‌های امروز خارج از ساعت مجازند. مدیر می‌تواند شروع دستی را در تنظیمات کلاس فعال کند.' : state.schedule?.reason || 'در این ساعت زنگ قابل شروعی برای شما ثبت نشده است.';
            root.dataset.entryStep = issue?.code || stage || (state.ready === null ? 'status' : phase);
        }
        put(el('wait-message'),detail);
        const browserLink = el('other-browser');
        if (browserLink) browserLink.hidden = live || !(issue?.code === 'BROWSER-RTC' || issue?.code === 'MEDIA-ASSETS' || !canUseMediaDevices);
        const progress = el('request-progress');
        if (progress) progress.hidden = !live || !busy;
        if (audioOnlyControl) {
            audioOnlyControl.checked = audioOnly;
            el('audio-only-label').hidden = state.mediaMode === 'audio';
        }
        root.dataset.live = live ? 'yes' : 'no';
        attention.setLive(live, state.wakeMode, state.wakeControl === true, busy);
        const status = live ? (signalOnly(active) ? 'کلاس فعال · بازیابی ارتباط کنترل' : 'در حال برگزاری') : detail;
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
            el('staff-start').hidden = live || recovering;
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
        const local = active?.room.localParticipant;
        el('microphone').disabled = !live || busy || !maySpeak(local);
        const micOn = live && (active.mix ? !!active.mix.inputs.mic : !!local?.isMicrophoneEnabled);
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

    // The deployed recorder consumes the microphone Opus source. Mix only the
    // presenter's own inputs (never remote playback), once, before publication.
    const mixerSupported = () => staff && portalRoom() && !!window.AudioContext && !!lk?.LocalAudioTrack;
    function mixer(link) {
        if (link.mix) return link.mix;
        const context = new window.AudioContext();
        const output = context.createMediaStreamDestination();
        const bus = {context,output, inputs:{}, track:new lk.LocalAudioTrack(output.stream.getAudioTracks()[0])};
        link.mix = bus;
        return bus;
    }
    function removeInput(link,key) {
        const bus=link.mix, input=bus?.inputs[key];
        if (!input) return;
        delete bus.inputs[key];
        input.node.disconnect(); input.raw.stop();
        if (!Object.keys(bus.inputs).length) bus.track.mute().catch(()=>{});
    }
    function disposeMix(link) {
        const bus=link?.mix;
        if (!bus) return;
        for (const key of Object.keys(bus.inputs)) removeInput(link,key);
        link.mix=null;
        bus.track.stop();
        link.room.localParticipant.unpublishTrack(bus.track,true).catch(()=>{});
        bus.context.close().catch(()=>{});
    }
    async function addInput(link,key,raw) {
        const person=link.room.localParticipant;
        const allowed=()=>active===link && hasAccess() && maySpeak(person) && (key==='mic' || (link.screenTrack && mayShareSound(person)));
        if (!raw) return;
        if (!allowed() || raw.readyState!=='live') { raw.stop(); return; }
        const bus=mixer(link);
        try {
            await bus.context.resume();
            if (!allowed() || link.mix!==bus) { raw.stop(); return; }
            const node=bus.context.createMediaStreamSource(new window.MediaStream([raw]));
            removeInput(link,key);
            bus.inputs[key]={node,raw};
            raw.enabled=true;
            node.connect(bus.output);
            raw.addEventListener('ended',()=>{
                if (bus.inputs[key]?.raw===raw) { removeInput(link,key); render(); }
            },{once:true});
            if (person.getTrackPublication(micSource)?.track!==bus.track) {
                bus.publishing ??= person.publishTrack(bus.track,{source:micSource,audioPreset:{maxBitrate:32000},dtx:false})
                    .finally(()=>{bus.publishing=null;});
                await bus.publishing;
            }
            if (!allowed() || link.mix!==bus) {
                if (bus.inputs[key]?.raw===raw) removeInput(link,key);
                if (link.mix!==bus) await person.unpublishTrack(bus.track,true).catch(()=>{});
                return;
            }
            if (bus.track.isMuted && Object.keys(bus.inputs).length) await bus.track.unmute();
        } catch (error) {
            if (bus.inputs[key]?.raw===raw) removeInput(link,key);
            raw.stop(); throw error;
        }
    }

    // Ephemeral, disabled clones only. Never ask for a new display capture from a
    // timer. An explicit exit, a different lesson/generation or browser stop wins.
    let savedMedia=null;
    function cancelRestore(...keys) {
        if (!savedMedia) return;
        for (const key of keys) {
            savedMedia.tracks[key]?.stop();
            delete savedMedia.tracks[key];
        }
    }
    function forgetMedia() {
        if (!savedMedia) return;
        clearTimeout(savedMedia.timer);
        for (const raw of Object.values(savedMedia.tracks)) raw.stop();
        savedMedia=null;
    }
    function rememberMedia(link) {
        if (!staff || !portalRoom() || !link?.admittedSid || !wanted || stopped || permanent || link!==active) return;
        const person=link.room.localParticipant;
        const tracks={camera:link.cameraTrack && link.cameraCapture?.raw, screen:link.screenTrack?.mediaStreamTrack,
            sound:link.mix?.inputs.sound?.raw || link.screenSound?.mediaStreamTrack, mic:link.mix?.inputs.mic?.raw};
        for (const [key,raw] of Object.entries(tracks)) {
            if (!raw?.clone || raw.readyState!=='live' || savedMedia?.tracks[key]) continue;
            let copy;
            try { copy=raw.clone(); copy.enabled=false; } catch (_) { continue; }
            savedMedia ??= {lesson:link.lesson,epoch:link.epoch,identity:person.identity,tracks:{},timer:setTimeout(forgetMedia,60000)};
            savedMedia.tracks[key]=copy;
        }
        if (savedMedia) {
            removeInput(link,'mic'); removeInput(link,'sound');
            stopCamera(link); stopScreen(link);
        }
    }
    async function resumeMedia(link) {
        const saved=savedMedia;
        if (!saved || !hasAccess() || active!==link || saved.running) return;
        const local=link.room.localParticipant;
        if (saved.lesson!==link.lesson || saved.epoch!==link.epoch || saved.identity!==local.identity) { forgetMedia(); return; }
        const current=()=>savedMedia===saved && active===link && hasAccess() && wanted;
        const take=key=>{const raw=saved.tracks[key];delete saved.tracks[key];return raw;};
        saved.running=true;
        try {
            if (saved.tracks.mic && mixerSupported() && maySpeak(local) && !link.mix?.inputs.mic) {
                await addInput(link,'mic',take('mic')).catch(()=>note('صدای میکروفون بازیابی نشد.'));
            }
            if (!current()) return;
            if (saved.tracks.camera && !link.cameraBusy && !link.cameraTrack && state.cameraCodec && state.quality?.camera && mayCamera(local)) {
                await toggleCamera(take('camera'));
            }
            if (!current()) return;
            if (saved.tracks.screen && saved.tracks.screen.readyState==='ended') {
                forgetMedia(); note('مرورگر اشتراک را پایان داد؛ صفحه را دوباره انتخاب کنید.'); return;
            }
            if (saved.tracks.screen && state.screenEnabled && !link.screenBusy && !link.screenTrack && state.quality?.screen) {
                if (staff && !state.screen && !saved.requested) {
                    saved.requested=true;
                    const result=await api('screen-access',{...scope(link),enabled:true});
                    if (!current()) return;
                    state={...state,screen:result.screen};
                    refresh();
                }
                if (state.screen && !itsScreen(link)) { forgetMedia(); return; }
                if (itsScreen(link) && mayScreen(local) && !busy) {
                    if (!mayShareSound(local)) cancelRestore("sound");
                    await toggleScreen({video:take('screen'),audio:take('sound')});
                }
            }
            if (!saved.tracks.screen && saved.tracks.sound) take('sound').stop();
            if (current() && !Object.keys(saved.tracks).length) forgetMedia();
        } catch (_) { if (current()) { saved.requested=false; note('در انتظار بازیابی مجوز ارائه…'); } }
        finally { saved.running=false; if (active===link) render(); }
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
            active.headFast = false;
            stopCamera(active); stopScreen(active);
        }
        admitted = false; inkAt = inkWakeAt = aimAt = checkpointAt = Infinity; inkRetryAt = 0;
        chatCursor = 0; seconds = {};
        delete state.profiles; delete state.profilesRev;
        delete state.quality; delete state.qualityRev;
    }
    function suspendActivity() {
        rememberMedia(active);
        if (active?.mix) { removeInput(active,'mic'); removeInput(active,'sound'); }
        const person = active?.room.localParticipant;
        if (!active?.mix && person?.isMicrophoneEnabled) person.setMicrophoneEnabled(false).catch(() => {});
        clearActivity();
    }
    function release(link = active, warn = false) {
        if (!link || active !== link) return;
        const current = scope(link);
        active = null;
        clearTimeout(link.headTimer);
        clearTimeout(link.reconnectTimer);
        link.headQueued = null;
        stopCamera(link); stopScreen(link); disposeMix(link);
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
                if (!lk?.Room) { reject(new PublicError('بخش صدا و تصویر بارگیری نشد. دوباره تلاش کن. (MEDIA-ASSETS)', 503)); return; }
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
            adaptiveStream:false, // Manual layer selection reuses the existing receiver.
            dynacast:true, // Suspend unused layers if explicitly enabled later; only eligible large cameras add a low layer.
            singlePeerConnection:false, // Preserve the tested first-speaker fix; publishing does not renegotiate the receiving PC.
            audioCaptureDefaults:{channelCount:1,echoCancellation:true,noiseSuppression:true,autoGainControl:true},
            publishDefaults:{audioPreset:{maxBitrate:12000,priority:'high'},dtx:true,red:false,forceStereo:false},
        });
    }
    const temporaryEntryError = error => !!error?.transport || !(error instanceof PublicError) || [408,409,429].includes(error.status) || error.status >= 500;
    const awaitingConfirmation = () => active && !active.confirmed && since() < active.confirmBy;
    const failure = (code, text, retry = true, http = null) => ({code,text,retry,http});
    const browserFailure = () => failure('BROWSER-RTC', 'ورود صوتی به HTTPS معتبر و مرورگر سازگار با WebRTC نیاز دارد.', false);
    const confirmationFailure = () => failure('ENTRY-CONFIRM', 'اتصال رسانه برقرار شد، اما سایت هنوز ورود دستگاه را تأیید نکرد.');
    const disconnectedFailure = () => failure('RTC-RECONNECT','ارتباط زندهٔ رسانه قطع شد.');
    function schoolFailure(error, stage, action) {
        if (portalRoom() && stage === 'status') {
            if (error?.transport === 'INCOMPLETE') return failure('PORTAL-INCOMPLETE','پاسخ وضعیت ناقص بود؛ تلاش دوباره…');
            if (error?.status === 502) return failure('PORTAL-GATEWAY','درگاه پورتال پاسخ نگرفت؛ تلاش دوباره…',true,502);
            if (error?.transport === 'TIMEOUT') return failure('PORTAL-TIMEOUT','پاسخ پرتال طول کشید؛ تلاش دوباره…');
            if (error?.transport === 'NETWORK') return failure('PORTAL-NETWORK','ارتباط با پرتال قطع شد؛ تلاش دوباره…');
            if (!(error instanceof PublicError)) return failure('ROOM-UI','اجرای رابط کلاس کامل نشد؛ صفحه را تازه کنید.');
        }
        const status = error instanceof PublicError ? error.status : null;
        if (status === 401) return failure('SCHOOL-SESSION','نشست مدرسه به پایان رسیده است؛ از پرتال دوباره وارد شو.',false,status);
        if (status === 403) return failure('SCHOOL-ACCESS',action === 'open' ? error.message
            : 'پرتال اجازهٔ ورود از این حساب یا صفحه را نداد؛ از پرتال دوباره بررسی کن.',false,status);
        if (status === 409 && action === 'open') return failure('SCHOOL-SLOT',error.message,false,status);
        const text = stage === 'sdk' ? 'بخش صدا و تصویر از پرتال بارگیری نشد.'
            : stage === 'site' ? 'دریافت مجوز ورود از پرتال کامل نشد.' : 'پاسخ معتبر از پرتال نرسید.';
        return failure(stage === 'sdk' ? 'MEDIA-ASSETS' : stage === 'site' ? 'PORTAL-TICKET' : 'PORTAL-STATUS',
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
    function resetEntry() {
        attempts = retryAt = 0; dormant = false; entryIssue = null;
    }
    function stopEntry(issue) {
        forgetMedia();
        wanted = false; autoStart = false; optedIntoTest = false; opening = null; dormant = false; retryAt = 0;
        if (issue) entryIssue = issue;
    }
    function retryEntry(issue) {
        if (!wanted || stopped || permanent) return;
        entryIssue = issue;
        attempts++;
        if (!issue.retry) {
            stopEntry(issue);
            return;
        }
        const running = state.phase === 'live' && state.joinable && !opening;
        if (attempts >= (running ? liveRetryLimit : startRetryLimit)) {
            if (running && portalRoom() && !offline()) {
                // Keep retrying transient failures for a still-joinable lesson, without
                // starting another bell or accumulating concurrent connections.
                retryAt = since()+15000+Math.random()*10000;
            } else if (running) { dormant = true; retryAt = 0; }
            else stopEntry(issue); // Do not make another generation of a failed bell indefinitely.
        } else {
            const delay = attempts >= startRetryLimit ? 26000 + Math.random()*6000
                : 650 * (2 ** (attempts - 1)) + Math.random()*300;
            retryAt = since() + delay;
        }
    }
    function disposeRoom(room) {
        return (typeof room.dispose === 'function' ? room.dispose() : room.disconnect()).catch(() => {});
    }
    function openSlot(slot, gesture = false) {
        // The click authorizes this slot only, even if the reply is lost before it identifies a lesson.
        opening ??= {slot, lesson:state.slot === slot ? state.lesson : null, until:performance.now() + openTimeout, restarted:false};
        return enter('open',{slot},gesture);
    }
    async function enter(action, data, gesture = false, issued = null) {
        if (active || retiring || connecting || dormant || !wanted || stopped || permanent || since() < statusRetryAt) return;
        const pending = ++flow;
        connecting = true;
        entryStage = lk?.Room ? 'site' : 'sdk';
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
            ticket = issued ?? await api(action,data);
            if (pending !== flow || !wanted || stopped || permanent) { await disposeRoom(room); return; }
            if (!['url','token','lesson','epoch'].every(key => typeof ticket[key] === 'string' && ticket[key])) {
                throw new PublicError('پاسخ معتبر از پرتال نرسید.',502);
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
                room.on(event, participant => {
                    if (active !== link) return;
                    // LiveKit already owns the participant list. Do not turn each
                    // join into a synchronized HTTP refresh by every passive viewer.
                    if (event===lk.RoomEvent.ParticipantConnected || event===lk.RoomEvent.ParticipantDisconnected) {
                        const supervisor = state.roomWire === 1 && /^(teacher|admin)-/.test(participant?.identity || '');
                        if (supervisor) state.roomWire = 0;
                        if (supervisor || staff || (!document.hidden && !el('people-panel').hidden)) nudgeStatus(link);
                    }
                    if (event===lk.RoomEvent.ConnectionStateChanged && room.state===lk.ConnectionState.Reconnecting) rememberMedia(link);
                    render();
                });
            }
            if (lk.RoomEvent.DataReceived && lk.DataPacket_Kind?.LOSSY !== undefined) {
                room.on(lk.RoomEvent.DataReceived, (payload, person, kind, topic) => {
                    if (topic === changeTopic) {
                        if (kind === lk.DataPacket_Kind.RELIABLE && payload?.length === 1 && payload[0] === 1
                            && (!person || (person.permissions?.canPublishData && room.remoteParticipants.get(person.identity) === person))) nudgeStatus(link);
                        return;
                    }
                    if (topic === headTopic) receiveBoardHead(link,payload,person,kind);
                    else receiveBoardCue(link,payload,person,kind,topic);
                });
            }
            if (portalRoom() && lk.RoomEvent.ConnectionQualityChanged) {
                room.on(lk.RoomEvent.ConnectionQualityChanged,(quality,person)=>{
                    if (active !== link || person !== room.localParticipant) return;
                    if (quality === 'poor' || quality === 'lost') {
                        link.constrained = true;
                        link.recoverAfter = since()+15000;
                    }
                    updateSubscriptions();
                });
            }
            room.on(lk.RoomEvent.ActiveSpeakersChanged, speakers => {
                if (active !== link || !connected()) return;
                link.speakers = speakers;
                renderSpeakers();
            });
            room.on(lk.RoomEvent.TrackSubscribed, (track, pub, person) => {
                if (active !== link) return;
                if (track.kind === lk.Track.Kind.Audio && receiveAudio(person,pub) && pub.isDesired) {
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
                    nudgeStatus(link);
                    if (!maySpeak(person) && link.mix) disposeMix(link);
                    else if (!maySpeak(person) && person.isMicrophoneEnabled) person.setMicrophoneEnabled(false).catch(() => {});
                    if (!mayCamera(person)) stopCamera(link);
                    if (!mayScreen(person)) stopScreen(link);
                } else if (person?.permissions?.canPublishData !== true) forgetBoardHead(link,person);
                render();
            });
            const retrying = () => {
                if (active !== link || link.reconnecting) return;
                link.reconnecting = true;
                flow++; // A status begun before signal loss cannot readmit this SID.
                // Pause access while LiveKit repairs the same SID. A portal signal
                // interruption is not an explicit leave, even during readmission.
                if (staff && !portalRoom()) {
                    if (!connecting) retryEntry(disconnectedFailure());
                    release(link, true); // Stop the staff lease at the first signal-loss event, not just after ICE timeout.
                } else {
                    const last = scope(link);
                    link.confirmed = false;
                    suspendActivity();
                    if (!portalRoom() && last.sid) api('leave', last, {keepalive:true}).catch(() => {});
                    link.reconnectTimer = setTimeout(() => {
                        if (active !== link || !link.reconnecting) return;
                        retryEntry(disconnectedFailure());
                        release(link); refresh();
                    },portalRoom() ? 45000 : 15000);
                    render();
                }
                refresh();
            };
            room.on(lk.RoomEvent.SignalReconnecting, () => {
                if (active !== link) return;
                if (!signalOnly(link)) return retrying();
                // Do not clear the board, unpublish tracks, or invalidate the pulse.
                // A real media failure emits Reconnecting separately.
                render(); refresh();
            });
            room.on(lk.RoomEvent.Reconnecting, retrying);
            room.on(lk.RoomEvent.Reconnected, () => {
                if (active !== link) return;
                if (!link.reconnecting && link.admittedSid === room.localParticipant.sid) {
                    render(); refresh(); return;
                }
                clearTimeout(link.reconnectTimer);
                flow++; // Ignore any status launched without a SID during recovery.
                link.reconnecting = false;
                link.confirmBy = since()+confirmationTimeout;
                statusRetryAt = 0;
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
                rememberMedia(link);
                release(link, true); refresh();
            });
            await Promise.race([
                room.connect(ticket.url, ticket.token, {autoSubscribe:false, maxRetries:1, websocketTimeout:12000, peerConnectionTimeout:15000}),
                new Promise((_, reject) => { deadline = setTimeout(() => reject(new Error('RTC deadline')), 28000); }),
            ]);
            if (active === link) {
                entryStage = 'confirm';
                if (portalRoom()) link.confirmBy = since()+confirmationTimeout;
            }
        } catch (error) {
            const current = link ? active === link : pending === flow;
            if (current && portalRoom() && action === 'ticket' && !link && error?.status === 409) {
                // The room changed or the class lock was busy. Refresh authority first;
                // never retry an obsolete epoch or consume the media retry budget.
                entryIssue = null;
                statusRetryAt = since()+500+Math.random()*700;
            } else if (current) retryEntry(link ? mediaFailure(error,entryStage) : schoolFailure(error,entryStage,action));
            if (link && active === link) release(link,true);
            else if (room && !link) await disposeRoom(room);
        } finally {
            clearTimeout(deadline);
            if (!active) entryStage = '';
            connecting = false;
            render(); refresh();
        }
    }

    function receiveBoard(view, local, requestedAt) {
        if (!view) { boardBusy = true; return; }
        // File/page commands and pupil permissions must use the same fresh authority
        // as the board toolbar, including a handoff received between status polls.
        const presenterChanged = staff && (view.navigate === true) !== (state.board?.navigate === true);
        if (board.sync(view, local, requestedAt) === false) {
            delete state.board; // Never authorize cues or page controls from a rejected delta.
            inkWakeAt = performance.now()+100;
            boardBusy = true;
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
        // A quiet board rides the next status heartbeat: status answers carry result.board too,
        // so a whole class no longer polls board-sync on an idle floor. Dedicated board reads
        // stay for activity, a page still waiting for its preview, and the hint/wakeup channels.
        const busy = view.more || view.moving || view.viewMoving || freshLaser || board.waitingForPreview?.();
        inkAt = busy
            ? inkRead + (view.more ? 85 : (view.moving || view.viewMoving || freshLaser ? 280 : 1600)) + Math.random()*(view.more ? 35 : 140)
            : Infinity;
        boardBusy = !!busy || presenterChanged;
    }
    async function poll(boardOnly) {
        if (polling || stopped || permanent || (connecting && !active)) return; // Don't contend with our own open/ticket.
        boardOnly &&= hasAccess() && !document.hidden;
        polling = true;
        let unchanged = false;
        const forced = needsRefresh || !!active?.dirty;
        if (!boardOnly) {
            needsRefresh = false;
            if (active) active.dirty = false;
        }
        const captured = flow;
        const local = connected() ? scope() : {};
        const requestedAt = performance.now();
        try {
            // Hints arriving during this read can schedule a follow-up, still rate limited below.
            inkWakeAt = Infinity;
            if (active) { active.headWakeAt = Infinity; active.headFast = false; }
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
            const slowLink = portalRoom() && (requestedAt < slowUntil || network?.saveData || ['slow-2g','2g','3g'].includes(network?.effectiveType));
            const pulseOnly = portalRoom() && !!local.sid && (statusFailures > 0 || !active.confirmed);
            const wantTicket = portalRoom() && !!lk?.Room && !active && !retiring && !connecting && !dormant && wanted && since() >= retryAt;
            const renew = portalRoom() && !staff && !forced && !people && !busy && !pulseOnly
                && hasAccess() && calmPolls >= 3 && !boardBusy && !state.chatMore && !position.checkpoint
                && state.leaseRev && requestedAt - active.viewAt < 22000;
            // Negotiate compact defaults with the portal first. Keep the board
            // cursor on the wire so a missed hint still recovers in one response.
            const compactView = portalRoom() && !staff && hasAccess() && state.viewWire === 2 && !pulseOnly;
            const view = compactView ? {viewWire:2,board:position.board,ink:position.ink,checkpoint:position.checkpoint}
                : {...(!staff && portalRoom() ? {eventView:true} : {}), ...(pulseOnly ? {} : position)};
            const result = await api('status', {...local, ...view, ...(!staff && portalRoom() && local.sid ? {roomWire:1} : {}), ...(renew ? {leaseRev:state.leaseRev} : {}),
                ...(wantTicket ? {wantTicket:true,practice:optedIntoTest} : {}), chat:chatCursor,
                people:compactView && !people ? undefined : people && !pulseOnly,
                ...(slowLink ? {slowLink:true} : {}), ...(pulseOnly ? {pulseOnly:true,compact:true} : {}),
                ...(staff && portalRoom() ? {deltaRoster:true,rosterRev:hasAccess() && state.members && state.access ? state.rosterRev : undefined} : {}),
                profilesRev:!renew && hasAccess() ? state.profilesRev : undefined, qualityRev:!renew && hasAccess() ? state.qualityRev : undefined});
            if (captured !== flow || stopped) return;
            if (since()-requestedAt > 1800) slowUntil = since()+90000;
            if (result.leaseAck) {
                if (renew && hasAccess() && result.admitted && result.ready && result.phase === 'live'
                    && scope().sid === local.sid && result.epoch === local.epoch && result.lesson === local.lesson
                    && result.leaseAck === state.leaseRev) {
                    inkRead = performance.now();
                    state.roomWire = result.roomWire;
                    unchanged = true;
                    return;
                }
                needsRefresh = true;
                return;
            }
            const issued = result.joinTicket;
            delete result.joinTicket;
            const siteReturned = statusFailures > 0;
            statusLostAt = null;
            statusFailures = statusRetryAt = 0;
            siteIssue = null;
            if (savedMedia && (result.lesson!==savedMedia.lesson || result.epoch!==savedMedia.epoch || result.phase!=='live')) forgetMedia();
            const prior = state;
            if (result.admitted && result.epoch === prior.epoch && result.lesson === prior.lesson) {
                if (result.rosterRev && result.rosterRev === prior.rosterRev) {
                    result.members ??= prior.members;
                    result.access ??= prior.access;
                }
                if (result.profilesRev && result.profilesRev === prior.profilesRev) result.profiles ??= prior.profiles;
                if (result.qualityRev && result.qualityRev === prior.qualityRev) result.quality ??= prior.quality;
            }
            state = result;
            if (!staff && state.phase === 'starting' && !lk?.Room) loadSdk().catch(() => {});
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
                active.admittedSid = local.sid;
                active.confirmed = true;
                active.unconfirmedSince = null;
                opening = null; resetEntry();
                admitted = true; seconds = result.seconds || {};
                if (savedMedia) resumeMedia(active);
                render();
                if (result.pulseOnly) {
                    // Admission was checked normally. Resume the heavier board and chat on the next read.
                    needsRefresh = true;
                    return;
                }
                active.viewAt = requestedAt;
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
                    const fresh = issued && issued.lesson === info.lesson && issued.epoch === info.epoch;
                    enter('ticket',info,false,fresh ? issued : null);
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
            // A stretch of fully calm responses earns a longer heartbeat; anything else
            // (board activity, chat, outage, phase/epoch change) snaps it back.
            calmPolls = !boardBusy && !result.chat?.length && !result.outage
                && result.phase === prior.phase && result.epoch === prior.epoch && result.lesson === prior.lesson
                ? calmPolls + 1 : 0;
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
            slowUntil = since()+90000;
            statusLostAt ??= since();
            statusFailures++;
            calmPolls = 0;
            statusRetryAt = performance.now() + Math.min(portalRoom() && active ? 4000 : 20000, 600 * 2 ** Math.min(6, statusFailures-1)) * (1+Math.random()*.45);
            if (offline()) siteIssue.text = 'مرورگر قطع شبکه را گزارش می‌کند و پاسخ پرتال نرسید.';
            suspendActivity();
            // Keep a confirmed SDK connection through a burst of failed polls. Access
            // remains suspended until a fresh authenticated status readmits this SID.
            const stale = portalRoom() && active?.confirmed ? since()-statusLostAt >= readmitGrace : statusFailures >= 3;
            if (active && !active.reconnecting && !awaitingConfirmation() && stale) release(active);
            if (opening && since() >= opening.until) {
                stopEntry(entryIssue || confirmationFailure()); release(active,true);
            }
        } finally {
            polling = false;
            if (!boardOnly) {
                // Supervisor and admission pulses always use the short path.
                const now = performance.now();
                const pending = awaitingConfirmation() || !!opening;
                const lobbyWait = !staff && wanted && !active && !connecting && !dormant && !document.hidden;
                const lobbyActive = lobbyWait && ['starting','live'].includes(state.phase);
                const quick = (active || connecting || (wanted && state.phase === 'starting')) && (staff || !hasAccess());
                // A long calm stretch (nothing to show, nothing changed) stretches the heartbeat
                // a little further; any board activity, chat, outage or phase change snaps it
                // back. Only negotiated passive listeners use the room lease.
                const idle = portalRoom() && hasAccess() && calmPolls >= 3 && !busy && !statusFailures
                    && !state.mediaPending && !state.chatMore && since() >= slowUntil && !economical();
                // Shared SFU observations keep admitted, passive listeners alive.
                // Explicit changes wake this scheduler immediately. The independent
                // portal check stays well inside the server's bounded 30s lease.
                const shared = idle && !staff && state.roomWire === 1 && !active.dirty
                    && !active.constrained && !state.board?.write && !state.outage
                    && el('people-panel').hidden && active.room.localParticipant.permissions?.canPublish === false;
                const interval = pending ? 760 : lobbyWait && state.phase === 'starting' ? 800
                    : lobbyWait && state.phase === 'live' ? 1100
                    : lobbyWait ? 2200 : shared ? 18000 : idle ? (staff ? 3200 : 7100) : quick ? 1900 : hasAccess() ? (calmPolls >= 3 ? 5600 : 4200)
                    : (document.hidden || (!staff && !wanted)) ? 9600 : 4200;
                const jitter = pending ? 190 : lobbyActive ? 180 : lobbyWait ? 250 : quick ? 270 : 900;
                statusAt = wanted && !active && !connecting && retryAt > now ? Math.max(now+60,retryAt) : now + interval + Math.random()*jitter;
                // First recovery is intentionally quick; repeated failures back off even
                // if UI events or another tab becoming visible request status again.
                if (statusFailures) statusAt = statusRetryAt;
                // No UI/model change on a validated renewal. Avoid rescanning every
                // remote publication, tile and audio attachment on large calls.
                if (!unchanged) render();
                else if (active?.constrained) updateSubscriptions();
            }
            schedulePoll();
        }
    }
    function schedulePoll() {
        if (stopped || permanent || polling || (connecting && !active)) return;
        const now = performance.now();
        const heartbeat = Math.max(statusRetryAt-now, needsRefresh ? 30 : Math.max(0,statusAt-now));
        const requested = Math.min(boardRecoveryAt(), inkWakeAt, Math.max(aimAt,inkRead+260),
            // Hint-driven committed-ink reads stay coarser than the laser/aim and authority
            // paths: the lossy pen cues already carry live stroke motion, and a whole class
            // polls on this floor.
            Math.max(active?.headWakeAt ?? Infinity,inkRead+(active?.headFast ? 260 : 700)));
        const read = !document.hidden && hasAccess() ? Math.max(0,requested-now,inkRetryAt-now) : Infinity;
        // One reader per tab, so a late ink response cannot undo a newer page or admission state.
        // Pull a nearby heartbeat forward instead of issuing board-sync then
        // status. Never fold writes, admission or a backed-off retry into a read.
        const merge = portalRoom() && !staff && !needsRefresh && !statusFailures && !busy
            && aimAt === Infinity && read < heartbeat && heartbeat - read <= 450;
        const quick = !merge && !needsRefresh && read + 100 < heartbeat;
        clearTimeout(pollTimer);
        pollTimer = setTimeout(() => {
            if (merge) needsRefresh = true; // request the actual board, not a lease ACK
            return poll(quick);
        }, quick || merge ? read : heartbeat);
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
        cancelRestore('mic');
        if (mixerSupported()) {
            if (link.mix?.inputs.mic) { removeInput(link,'mic'); return; }
            const bus=mixer(link);
            bus.context.resume().catch(()=>{});
            const stream=await window.navigator.mediaDevices.getUserMedia({audio:{echoCancellation:true,noiseSuppression:true,autoGainControl:true},video:false});
            await addInput(link,'mic',stream.getAudioTracks()[0]);
            return;
        }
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
        return {prepare,stop,raw};
    }

    el('camera').addEventListener('click', () => { cancelRestore('camera'); return toggleCamera(); });
    async function toggleCamera(restored) {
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
            if (link.cameraTrack) { await parkCamera(link); return; }
            link.cameraProfile = profile;
            // The source can be larger than the encoded square to accommodate ordinary camera modes.
            const {width,height,frameRate} = cameraVideo;
            const video = {facingMode:{ideal:'user'}, width:{ideal:width,max:Math.max(width,256)}, height:{ideal:height,max:Math.max(height,144)},
                aspectRatio:{ideal:1}, frameRate:{ideal:frameRate,max:frameRate}};
            const openCamera = () => window.navigator.mediaDevices.getUserMedia({video,audio:false});
            let stream;
            if (restored) restored.enabled=true;
            try { stream = restored ? new window.MediaStream([restored]) : await openCamera(); }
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
                if (link.cameraTrack && !link.cameraBusy) parkCamera(link);
                else stopCamera(link);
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
            const parked = link.parkedCamera;
            const reuse = parked && parked.profile === profile && local.getTrackPublication(cameraSource)?.track === parked.track;
            link.parkedCamera = null;
            if (parked && !reuse) {
                parked.track.stop();
                await local.unpublishTrack(parked.track,true).catch(() => {});
                if (!valid()) return;
            }
            const track = reuse ? parked.track : new lk.LocalVideoTrack(outgoing);
            link.cameraTrack = track;
            if (reuse) {
                await track.replaceTrack(outgoing,true);
                if (valid()) await track.unmute();
            } else await local.publishTrack(track, {source:cameraSource, videoCodec:codec, ...cameraLayers(cameraVideo,codec), backupCodec:false,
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
    }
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
    screenToggle?.addEventListener('click', () => { cancelRestore('screen','sound'); return toggleScreen(); });
    async function toggleScreen(restored) {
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
        let raw, sound, attempt;
        try {
            if (!itsScreen(link)) {
                if (!staff) return; // A pupil can use a confirmed invitation, never grant one.
                const result = await api('screen-access',{...local,enabled:true});
                if (link !== active || !hasAccess() || scope().sid !== local.sid) return;
                flow++;
                state = {...state,screen:result.screen};
                note('دوباره اشتراک را بزن؛ برای پخش صدا، زبانه و گزینهٔ اشتراک صدای آن را انتخاب کن.');
                return;
            }
            if (link.screenTrack) { await giveBackScreen(link); return; }
            if (!mayScreen(person)) return;
            attempt = ++link.screenAttempt;
            const profile = link.screenProfile = profileKey(shareVideo);
            const current = () => link === active && hasAccess() && scope().sid === local.sid && link.screenAttempt === attempt
                && state.screenEnabled && itsScreen(link) && mayScreen(person) && profile === profileKey(state.quality?.screen);
            // The browser picker requires explicit consent for each shared audio source.
            const audio = mayShareSound(person) && !!lk.Track.Source.ScreenShareAudio;
            const {width,height,frameRate} = shareVideo;
            const limits = {width:{max:width},height:{max:height},frameRate:{ideal:frameRate,max:frameRate}};
            if (audio && mixerSupported()) mixer(link).context.resume().catch(()=>{});
            if (restored) restored.video.enabled=true;
            const stream = restored ? new window.MediaStream([restored.video,restored.audio].filter(Boolean)) : await window.navigator.mediaDevices.getDisplayMedia({video:limits,audio,systemAudio:audio ? 'include' : 'exclude',
                selfBrowserSurface:'exclude',surfaceSwitching:'exclude'});
            [raw] = stream.getVideoTracks();
            sound = audio ? stream.getAudioTracks?.()[0] : null;
            for (const track of stream.getTracks()) if (track !== raw && track !== sound) track.stop();
            if (!raw) throw new PublicError('مرورگر هیچ صفحه‌ای برای ارسال نداده است.');
            if (!current()) { raw.stop(); return; }
            link.pendingScreenSound = sound;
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
            if (current() && sound && mayShareSound(person) && mixerSupported() && maySpeak(person)) {
                link.pendingScreenSound=null;
                await addInput(link,'sound',sound).catch(()=>note('صدای اشتراک منتشر نشد؛ اجازهٔ صدا را بررسی کنید.'));
            } else if (current() && sound && mayShareSound(person)) {
                sound.enabled=true;
                const voice = new lk.LocalAudioTrack(sound);
                link.pendingScreenSound = null;
                link.screenSound = voice;
                try {
                    await person.publishTrack(voice,{source:lk.Track.Source.ScreenShareAudio,audioPreset:{maxBitrate:48000},dtx:false});
                    if (!current() || !mayShareSound(person)) {
                        voice.stop();
                        await person.unpublishTrack(voice,true).catch(() => {});
                        if (link.screenSound === voice) link.screenSound = null;
                    }
                } catch (_) {
                    voice.stop();
                    if (link.screenSound === voice) link.screenSound = null;
                    if (current()) note('صفحه بدون صدا ارسال می‌شود.');
                }
            } else if (current() && audio) note('صفحه بدون صداست؛ برای صدا یک زبانه با گزینهٔ اشتراک صدا انتخاب کنید.');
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
            if (link.pendingScreenSound === sound) link.pendingScreenSound = null;
            if (sound && link.screenSound?.mediaStreamTrack !== sound && link.mix?.inputs.sound?.raw !== sound) sound.stop();
            if (!link.screenTrack && link.screenAttempt === attempt) link.screenProfile = null;
            link.screenBusy = false;
            if (link === active) { refresh(); render(); }
        }
    }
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
        wanted = false; stopped = true; flow++; entryDeviceCheck++; clearTimeout(pollTimer);
        forgetMedia(); release(active,true);
    });
    if (staff) {
        el('slot').addEventListener('change', () => { autoStart = false; render(); });
        el('open').addEventListener('click', () => run(async () => {
            if (state.phase === 'closing' || !state.ready || permanent || active || retiring || connecting || opening) return;
            const choice = state.slot || el('slot').value;
            const slot = choice === fridaySlot || isRepeatSlot(choice) || choice === 'virtual' ? choice : Number(choice);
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
        el('guest-access').addEventListener('click', () => changeGuestAccess(state.guest?.enabled !== true));
        el('guest-copy').addEventListener('click', async () => {
            const url = state.guest?.url, input = el('guest-link');
            if (!url) return;
            try {
                if (navigator.clipboard?.writeText) await navigator.clipboard.writeText(url);
                else { input.select(); document.execCommand('copy'); }
                note('لینک ورود کاربر مهمان کپی شد.');
            } catch (err) {
                input.select(); note('لینک انتخاب شد؛ آن را کپی کن.');
            }
        });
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
                forgetMedia(); release(active,true);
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
                    ? `مقصد: ${recording.messenger} — ${recording.group}. ساخت خودکار فیلم از ${persian.format(recording.delayMinutes ?? 180)} دقیقه پس از پایان کلاس مجاز است و ممکن است در صف بماند. «خیر» کلاس را بدون ساخت فیلم می‌بندد.`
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
        stopped = true; flow++; entryDeviceCheck++; clearTimeout(pollTimer);
        forgetMedia(); release(active,true);
    });
    window.addEventListener('pageshow', event => {
        if (event.persisted) { stopped = false; if (!staff) checkEntryDevices(); refresh(); }
    });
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
    if (!staff) {
        checkEntryDevices();
        statusAt = performance.now() + Math.random()*250; // Small spread without a noticeable first-connect delay.
    }
    schedulePoll();
})();
