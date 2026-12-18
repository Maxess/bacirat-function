"""Generate a lab overlay from a fresh 0.5.29 portal tree, never patch /opt in place."""
from pathlib import Path
import sys

src = Path(__file__).resolve().parent
base = Path(sys.argv[1]).resolve()
if base == Path('/opt/baci-portal') or not (base / '.isolated-lab').is_file():
    raise SystemExit('Requires a disposable staging directory with .isolated-lab')
portal = base / 'server/portal'
room = base / 'school-addon/upload/online-classroom'
changes = {}

def patch(path, old, new):
    text = changes.get(path, path.read_text())
    if text.count(old) != 1:
        raise SystemExit(f'unrecognized source: {path}')
    changes[path] = text.replace(old,new)

patch(portal/'cli.php',"    require $room.'/job.php';", "    try { pionSweep($s,$config); } catch (Throwable $error) { error_log('Pion: report pending'); }\n    require $room.'/job.php';")
patch(portal/'bootstrap.php', "require __DIR__.'/data.php';", "require __DIR__.'/data.php';\nrequire_once __DIR__.'/live-adapter.php';")
patch(room/'api.php',"        if ($action === 'board-sync') {", """        if ($action === 'live-ticket' && !empty($context['portal']) && pilotClass($class['id'])) {
            return pilotTicket($lesson,$actor,$body['sid']);
        }
        if ($action === 'chat' && !empty($context['portal']) && pilotClass($class['id'])) {
            throw new ClassroomError(409,'برای گفت‌وگو صفحه را دوباره باز کنید.');
        }
        if ($action === 'board-sync') {""")
lesson=room/'lesson.php'
patch(room/'store.php','function scheduledLessons(array $ids): array','function scheduledLessons(array $ids, bool $pilot=false): array')
patch(room/'store.php',"WHERE bucket='lesson' AND item IN ($marks)\", array_values($ids)","WHERE bucket=? AND item IN ($marks)\", array_merge([$pilot?'pion_bell':'lesson'],array_values($ids))")
patch(lesson,'    $prior = $s->scheduledLessons(array_unique($ids));', '''    $prior = $s->scheduledLessons(array_unique($ids));
    $scheduledPilot = function_exists('pionLab') && !empty(pionLab($class['id'])['schedule']);
    $pilotPrior = $scheduledPilot ? $s->scheduledLessons(array_unique($ids),true) : [];''')
patch(lesson,'        $previous = $prior[$base] ?? null;', '''        $previous = $prior[$base] ?? null;
        if ($scheduledPilot && (!$previous && isset($pilotPrior[$base]))) continue;''')
patch(lesson,'function cl_observe(array $lesson, array $observed, array $staff, int $at, int $now): array',
      'function cl_observe(array $lesson, array $observed, array $staff, int $at, int $now, bool $useCore=false): array')
patch(lesson,'cl_observe($lesson, $observed, $staff, $now, $now);',
      "cl_observe($lesson, $observed, $staff, $now, $now, function_exists('pilotClass') && pilotClass($class['id']) && !$test);")
patch(lesson,"    $supervised = array_intersect_assoc(","    $wasOut = isset($lesson['outage_since']);\n    $supervised = array_intersect_assoc(")
patch(lesson,"    if ($lesson['phase'] === 'live' && $elapsed <= CL_SAMPLE_TTL", """    $credit = $useCore ? pilotCredit($lesson,$seen,$presentStaff,$at,$wasOut) : null;
    if ($credit !== null) {
        $lesson['active_seconds'] += $credit['Active'];
        foreach ($credit['Seconds'] as $who=>$seconds) {
            $lesson['seconds'][$who] = ($lesson['seconds'][$who] ?? 0) + $seconds;
        }
    } elseif ((!$useCore || !$wasOut) && $lesson['phase'] === 'live' && $elapsed <= CL_SAMPLE_TTL""")
patch(lesson,"    if (!cl_is_friday_test($lesson)) {\n        foreach (array_intersect_key($seen, $lesson['roster'])", """    if ($credit !== null) {
        foreach ($credit['FirstSeen'] as $who=>$first) $lesson['first_seen'][$who] ??= $first;
    } elseif (!cl_is_friday_test($lesson)) {
        foreach (array_intersect_key($seen, $lesson['roster'])""")
patch(room/'events.php','    try { cl_event_apply(','''    if (function_exists('pilotMediaEvent')) pilotMediaEvent($cfg,$event);
    try { cl_event_apply(''')
patch(room/'room-view.php','<section id="classroom"','''<section data-pilot="<?= !empty(cl_context()['portal']) && pilotClass($class['id']) ? 'yes' : 'no' ?>" id="classroom"''')
patch(room/'index.php',"$connect = $cfg['api_url'] . ' ' . $cfg['signal_url'];", """$connect = $cfg['api_url'] . ' ' . $cfg['signal_url'];
        $pionLab = !empty(cl_context()['portal']) ? pionLab($class['id']) : null;
        if (function_exists('pilotClass') && pilotClass($class['id'])) $connect .= ' wss://' . parse_url($cfg['site_origin'], PHP_URL_HOST);""")
j=room/'assets/classroom.js'
patch(j,'    function pushChat(values) {',(src/'chat.js').read_text()+'\n    function pushChat(values) {')
patch(j,'    function suspendActivity() {','    function suspendActivity() {\n        stopPilot(active);')
patch(j,'        clearTimeout(link.headTimer);\n        clearTimeout(link.reconnectTimer);','        stopPilot(link);\n        clearTimeout(link.headTimer);\n        clearTimeout(link.reconnectTimer);')
patch(j,'                if (savedMedia) resumeMedia(active);',"                if (savedMedia) resumeMedia(active);\n                if (root.dataset.pilot==='yes') startPilot(active);")
patch(j,'                active.viewAt = requestedAt;',"                if (root.dataset.pilot==='yes') result.chatMore=false;\n                active.viewAt = requestedAt;")
patch(j,'pushChat(result.chat)',"root.dataset.pilot==='yes'?[]:pushChat(result.chat)")
patch(j,"            await api('chat',", """            if (root.dataset.pilot==='yes') {
                const p=active.pilot;
                if (!p?.ready || p.ws.readyState!==1) {note('در انتظار اتصال گفت‌وگو…');return;}
                if (!p.pending) {p.ws.send(JSON.stringify({Op:'post',Text:field.value}));p.pending=field.value;} return;
            }
            await api('chat',""")
for f in [portal/'public/index.php',portal/'prepare-assets.sh']:
    patch(f,'static-529','static-livepilot1')
changes[portal/'public/index.php']=changes[portal/'public/index.php'].replace('portal-529','portal-livepilot1')
changes[portal/'movie.php']=(src/'movie.php').read_text()
changes[portal/'live-adapter.php']=(src/'adapter.php').read_text()
patch(room/'api.php',"    if ($action === 'book-import')", """    if (!empty($context['portal']) && ($lab=pionLab($class['id'])) !== null) {
        if (($lab['schedule'] ?? false)===true) return cl_class_lock($s,$cfg,$class['id'],static fn()=>pionScheduled($s,$cfg,$class,$actor,$body,time(),'pilotControl'));
        if ($action !== 'pion-ticket') throw new ClassroomError(409,'صفحهٔ کلاس آزمایشی را دوباره باز کنید.');
        return cl_class_lock($s,$cfg,$class['id'],static fn()=>pionAdmission($s,$class,$actor,$lab));
    }
    if ($action === 'book-import')""")
patch(room/'index.php','    <?php if ($roomPage): ?>', '''    <?php if ($roomPage && !empty($pionLab)): ?>
    <link rel="modulepreload" href="<?= cl_html(cl_asset('pion-room.js').'&ui=class42') ?>" fetchpriority="high">
    <script type="module" src="<?= cl_html(cl_asset('pion-room.js').'&ui=class42') ?>"></script>
    <?php elseif ($roomPage): ?>''')
patch(room/'room-view.php','<section data-pilot=', '''<section data-movies="<?= !empty($pionLab['movies']) ? 'yes' : 'no' ?>" data-scheduled="<?= !empty($pionLab['schedule']) ? 'yes' : 'no' ?>" data-identity="<?= cl_html($actor['identity']) ?>" data-pilot=''')
css=room/'assets/classroom.css'
changes[css]=css.read_text()+'\n'+(src/'studio.css').read_text()
patch(room/'index.php',"cl_asset('classroom.css')", "cl_asset('classroom.css').'&ui=class42'")
changes[room/'assets/pion-room.js']=(src/'pion-client.mjs').read_text()+'\n'+(src/'portal-room.js').read_text()
patch(room/'reports.php', '        <section class="card report-summary">', '''        <section class="card report-summary">
            <?php if (isset($r['pion_epoch'])): ?>
            <p role="note">گزارش آزمایشی بر اساس اتصال رسانه یا مشاهدهٔ تخته هنگام تدریس؛ این زمان اثبات توجه نیست.</p>
            <?php if (!empty($r['pion_recovered'])): ?>
            <p role="alert">گزارش پس از وقفه بازیابی شده است. زمان فقط تا آخرین رویداد معتبر محاسبه شده؛ پیش از ثبت غیبت بررسی کنید.</p>
            <?php endif; endif; ?>''')
patch(portal/'public/index.php','// The classroom API performs its own year, account and CSRF checks.', '''// Guest sessions are admitted only to the Pion room and its ticket endpoint.
if (($_GET['app']??'')==='room' && isset($_GET['pion_invite'])) {
    try {cl_session_identity($_SESSION);http_response_code(403);exit('لینک را در پنجرهٔ خصوصی باز کنید.');}
    catch (ClassroomError $error) {if ($error->status!==401) {http_response_code(403);exit;}}
    try {
        $guest=pionGuestEntry($s,$config,cl_id($_GET['class']??null),(string)$_GET['pion_invite']);
        if (!session_regenerate_id(true)) throw new RuntimeException();
        $_SESSION=['version'=>$snapshot['version'],'csrf'=>bin2hex(random_bytes(32)),'cl_guest'=>$guest,'until'=>$guest['until']];
        header('Referrer-Policy: no-referrer');header('Location: /?app=room&class='.$guest['class'],true,303);exit;
    } catch(Throwable $e){http_response_code(403);exit('دعوت نامعتبر یا منقضی شده است.');}
}
if (isset($_SESSION['cl_guest']['epoch']) && ($_GET['app']??'')==='room') {
    $guest=$_SESSION['cl_guest'];
    if (empty(pionLab($guest['class'])['schedule'])) {http_response_code(403);exit;}
    if ($route==='api') {require $room.'/api.php';exit;}
    if ($route==='' && cl_id($_GET['class']??0)===$guest['class'] && !isset($_GET['view'],$_GET['guest']) && count($_GET)===2 && $_SERVER['REQUEST_METHOD']==='GET') {require $room.'/index.php';exit;}
    http_response_code(403);exit;
}
// The classroom API performs its own year, account and CSRF checks.''')
patch(room/'api.php',"    if ($action === 'book-import')", """    if (isset($session['cl_guest']['epoch'])) throw new ClassroomError(403,'درخواست مهمان مجاز نیست.');
    if ($action === 'book-import')""")
patch(room/'api.php',"        if (($lab['schedule'] ?? false)===true)","""        if (isset($session['cl_guest']['epoch'])) {
            if ($action!=='pion-ticket' || $class['id']!==$session['cl_guest']['class'] || empty($lab['schedule'])) throw new ClassroomError(403,'دعوت معتبر نیست.');
            $actor['pion_epoch']=$session['cl_guest']['epoch'];
        }
        if ($action==='pion-document' && !empty($lab['schedule'])) pionBook($s,$class,$actor,$body);
        if (($lab['schedule'] ?? false)===true)""")
patch(portal/"prepare-assets.sh", "for file in classroom.css", "for file in pion-room.js classroom.css")
patch(portal/'bootstrap.php', '''    $data = exchangeSchool($portal,'snapshot',['groupSync'=>1]);
    if ($s->rows('active',1)) throw new RuntimeException('Active classes');
    importSchool($s,$data,$admin,isset($data['groupBox'])
        ? static fn()=>portalImportGroups($s,$data['groupBox'],$portal['key'],$portal['config']['api_secret']) : null);''', '''    $version=$s->get('portal','snapshot')['version']??null;
    if ($s->rows('active',1)||$s->rows('pion_active',1)||$s->rows('pion_pending',1)) throw new RuntimeException('Active classes');
    $data = exchangeSchool($portal,'snapshot',['groupSync'=>1]);
    pionSchoolImport($s,$data,$admin,isset($data['groupBox'])
        ? static fn()=>portalImportGroups($s,$data['groupBox'],$portal['key'],$portal['config']['api_secret']) : null,$version);''')
patch(portal/'cli.php',"if ($argv[1]==='tick') {", """if ($argv[1]==='school-sync') {
    if ($s->rows('active',1)||$s->rows('pion_active',1)||$s->rows('pion_pending',1)) {echo "SCHOOL: DEFERRED\\n";exit;}
    try {
        syncPortal($portal,$s,null);
        $year=cl_current_year($db);
        printf("SCHOOL: OK classes=%d students=%d teachers=%d groups=%s\\n",count(cl_classes($db,$year)),
            $db->query('SELECT COUNT(*) FROM students')->fetchColumn(),$db->query('SELECT COUNT(*) FROM teachers')->fetchColumn(),
            !empty($s->get('pion_meta','school')['groups'])?'synced':'not-provided');
    } catch(Throwable $e){fwrite(STDERR,"SCHOOL: FAILED OR DEFERRED; local snapshot retained on import failure\\n");exit(1);}
    exit;
}
if ($argv[1]==='tick') {""")
patch(room/'api.php',"        if (($lab['schedule'] ?? false)===true) return cl_class_lock($s,$cfg,$class['id'],static fn()=>pionScheduled($s,$cfg,$class,$actor,$body,time(),'pilotControl'));", """        if (($lab['schedule'] ?? false)===true) {
            $enter=static fn()=>cl_class_lock($s,$cfg,$class['id'],static fn()=>pionScheduled($s,$cfg,$class,$actor,$body,time(),'pilotControl'));
            if (!in_array($action,['pion-open','pion-ticket'],true)) return $enter();
            return cl_room_lock($s->db,'pion-school-import',static function()use($s,$session,$enter){
                if (($session['version']??null)!==($s->get('portal','snapshot')['version']??null)) throw new ClassroomError(401,'اطلاعات مدرسه تغییر کرد؛ دوباره وارد شوید.');
                return $enter();
            });
        }""")
patch(portal/'public/index.php', "'camera_share'=>isset($_POST['webcam'])",
      "'friday_classes'=>isset($_POST['fridayClasses']),'friday_students'=>isset($_POST['fridayStudents']),'grade_classes'=>isset($_POST['gradeClasses']),'general_class'=>isset($_POST['generalClass']),'camera_share'=>isset($_POST['webcam'])")
patch(portal/'public/index.php', "'attendance_min_minutes'=>cl_attendance_minimum($_POST)",
      "'notice_present'=>isset($_POST['notice_present']),'notice_absent'=>isset($_POST['notice_absent']),\n            'attendance_min_minutes'=>cl_attendance_minimum($_POST)")
for name in ['book-import.php','textbooks-view.php','recordings-view.php']:
    changes[room/name]=(src.parents[2]/'school-addon/upload/online-classroom'/name).read_text()
for font in ['Shabnam-FD.woff2','Shabnam-Bold-FD.woff2','Shabnam-LICENSE']:
    (portal/'fonts'/font).write_bytes((src.parents[1]/'portal/fonts'/font).read_bytes())
patch(portal/'public/index.php',"readfile(dirname(__DIR__).'/fonts/Vazirmatn-FD-'.$weight.'.woff2');", """$file=($_GET['v']??'')==='shabnam36' ? ($weight==='Bold'?'Shabnam-Bold-FD':'Shabnam-FD') : 'Vazirmatn-FD-'.$weight;
    readfile(dirname(__DIR__).'/fonts/'.$file.'.woff2');""")
patch(room/'textbooks-view.php',"style-src 'self';", "style-src 'self'; font-src 'self';")
changes[css]=changes[css].replace('ClassroomVazir','Shabnam').replace("../assets/fonts/screen/Vazirmatn-Regular.woff2",'/?route=font&weight=400&v=shabnam36',1).replace("../assets/fonts/screen/Vazirmatn-Bold.woff2",'/?route=font&weight=700&v=shabnam36',1)
# The teaching canvas keeps its own layout; administrative pages share the portal theme.
changes[portal/'public/portal.css']=(src.parents[1]/'portal/public/portal.css').read_text()
style='<link rel="stylesheet" href="/portal.css?v=542">'
for name in ['index.php','recordings-view.php','textbooks-view.php']:
    if name!='index.php':
        patch(room/name,"cl_asset('classroom.css')", "cl_asset('classroom.css').'&ui=class42'")
    theme=style if name!='index.php' else '<?php if (!$roomPage): ?>'+style+'<?php endif ?>'
    patch(room/name,'</head>',theme+'\n</head>')
    if name=='index.php':
        links='<?php if ($bookAdmin): ?><a href="/?app=room&amp;view=recordings">گروه‌ها و ضبط</a><a href="/?monitor=1">مانیتور</a><?php endif ?>'
    else:
        other='<a href="/?app=room&amp;view=textbooks">کتاب‌های درسی</a>' if name=='recordings-view.php' else '<a href="/">پنل مدیر</a><a href="/?app=room&amp;view=recordings">گروه‌ها و ضبط</a>'
        links=other+'<a href="/?app=room&amp;view=reports">حضور و غیاب</a><a href="/?monitor=1">مانیتور</a>'
    patch(room/name,'<nav', '<input class="rail-switch" id="rail-switch" type="checkbox" aria-label="منوی پرتال"><label class="rail-handle" for="rail-switch">☰ منوی پرتال</label><nav class="portal-rail"')
    patch(room/name,'</nav>',links+'</nav>')
patch(room/'index.php', "$choices = cl_staff_schedule($s, $cfg, $class, $actor, $now)['choices'];", """$scheduleCfg=pionDayConfig($cfg,$now);
            $choices = $scheduleCfg===null ? [] : cl_staff_schedule($s, $scheduleCfg, $class, $actor, $now)['choices'];""")
patch(room/'index.php',"<small><?= $staff ? 'برنامه و اتاق کلاس' : 'ورود به اتاق انتظار' ?></small>", '')
for path,text in changes.items():path.write_text(text)
