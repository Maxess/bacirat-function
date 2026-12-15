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

patch(portal/'bootstrap.php', "require __DIR__.'/data.php';", "require __DIR__.'/data.php';\nrequire_once __DIR__.'/live-adapter.php';")
patch(room/'api.php',"        if ($action === 'board-sync') {", """        if ($action === 'live-ticket' && !empty($context['portal']) && pilotClass($class['id'])) {
            return pilotTicket($lesson,$actor,$body['sid']);
        }
        if ($action === 'chat' && !empty($context['portal']) && pilotClass($class['id'])) {
            throw new ClassroomError(409,'برای گفت‌وگو صفحه را دوباره باز کنید.');
        }
        if ($action === 'board-sync') {""")
patch(room/'events.php','    try { cl_event_apply(','''    if (function_exists('pilotMediaEvent')) pilotMediaEvent($cfg,$event);
    try { cl_event_apply(''')
patch(room/'room-view.php','<section id="classroom"','''<section data-pilot="<?= !empty(cl_context()['portal']) && pilotClass($class['id']) ? 'yes' : 'no' ?>" id="classroom"''')
patch(room/'index.php',"$connect = $cfg['api_url'] . ' ' . $cfg['signal_url'];", """$connect = $cfg['api_url'] . ' ' . $cfg['signal_url'];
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
changes[portal/'live-adapter.php']=(src/'adapter.php').read_text()
for path,text in changes.items():path.write_text(text)
