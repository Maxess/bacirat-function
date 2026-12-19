"""Build a scheduled, Pion-only web overlay. Fail on template drift."""
from pathlib import Path
import sys

root = Path(sys.argv[1]) / 'overlay'
room = root / 'school-addon/upload/online-classroom'
portal = root / 'server/portal'

def edit(path, start, stop, replacement):
    src = path.read_text()
    if src.count(start) != 1:
        raise SystemExit(f'Unexpected {path}: {start}')
    a = src.index(start)
    b = src.index(stop, a + len(start))
    path.write_text(src[:a] + replacement + src[b:])

edit(room/'index.php', "$connect = $cfg['api_url']", '\n    }', '''$pionLab = pionLab($class['id']);
        if (empty($pionLab['schedule'])) throw new ClassroomError(503,'تنظیمات کلاس در دسترس نیست.');
        $connect = 'wss://' . parse_url($cfg['site_origin'], PHP_URL_HOST);''')
edit(room/'index.php', '<?php elseif ($roomPage): ?>', '<?php if (!$roomPage): ?><link', '<?php endif; ?>\n')
edit(room/'room-view.php', 'data-sdk=', 'data-audio=', '')
api = room/'api.php'
src = api.read_text()
cut = src.index("        if ($action !== 'pion-ticket')")
if "cl_room_lock($s->db,'pion-school-import'" not in src[:cut]:
    raise SystemExit('Missing scheduled authorization')
api.write_text(src[:cut]+'''    }
    throw new ClassroomError(503,'کلاس به هستهٔ فعال متصل نیست.');
});
''')
public = portal/'public/index.php'
edit(public, "$path=is_file($prepared)", '    if (!is_file($path))', '''if (!in_array($name,['assets/pion-room.js','assets/classroom.css'],true)) {http_response_code(404);exit;}
    $path=$prepared;
''')
edit(public, 'if ($route==="recording")', '// Dedicated storage', '''if (in_array($route,['events','recording'],true)) {http_response_code(410);exit;}
''')
# Legacy clients are not shipped as part of the new overlay.
for path in [room/'assets/classroom.js',room/'events.php']:
    path.unlink(missing_ok=True)
for path in (portal/'static-livepilot1').iterdir():
    if path.name.removesuffix('.gz') not in {'pion-room.js','classroom.css'}:
        path.unlink()
