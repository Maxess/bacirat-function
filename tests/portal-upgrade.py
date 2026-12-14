import sys
from pathlib import Path
sys.path.insert(0, str(Path(sys.argv[1])/'server/portal'))
import upgrade as u
vps, media = u.vps, u.media
cfg = vps.names('https://school.example.org/sub','media.example.org','8.8.8.8')
cfg['tls_mode']='auto'
dep = dict(school_origin=cfg['origin'],api_key='a'*24,api_secret='f'*64)
new = 'https://class.example.org'
for version in u.SUPPORTED:
    cfg['version']=version
    for batch in [False,True]:
        base = media.engine_config(cfg['ipv4'],dep['api_key'],dep['api_secret'],udp_batch=batch)
        yaml = base + media.native_webhook_block(dep['api_key'], cfg['school'] + media.EVENT_ROUTE)
        edge = vps.edge_config(cfg).replace(media.CAPACITY_HANDLE,'')
        result, https = u.routes(cfg,dep,new,yaml,edge)
        assert result == base + media.native_webhook_block(dep['api_key'],new + media.EVENT_ROUTE)
        assert https.count(new)==2 and media.CAPACITY_HANDLE in https and cfg['origin'] not in https
        try: u.routes(cfg,dep,new,yaml,edge+'# customized')
        except vps.Refused: pass
        else: raise AssertionError('Accepted custom Caddyfile')
assert vps.school_http_bytes(u.LIB/'payload'/vps.SCHOOL_HTTP_ASSET)
print('PASS managed routes, prefixes, UDP retention, transport pin and custom edge refusal')

from unittest.mock import patch
import tempfile
import os

with patch.object(vps, 'json_file',return_value={'version':'1.4.0','profile':'live'}):
    try: u.inspect_state()
    except vps.Refused: pass
    else: raise AssertionError('Unexpected downgrade')
keys = dict(site=cfg['school'],signal_url='wss://'+cfg['media'],api_key=dep['api_key'],api_secret=dep['api_secret'])
cfg['profile']='live'
with patch.object(vps,'json_file',side_effect=[cfg,keys]), patch.object(media,'pilot_deployment',return_value=dep), patch.object(media,'local_rooms',return_value=[{}]):
    try: u.inspect_state()
    except vps.Refused as error: assert 'rooms' in str(error)
    else: raise AssertionError('Active rooms not blocked')
if os.geteuid()==0:
    with tempfile.TemporaryDirectory() as folder:
        root=Path(folder)
        f=root/'Caddyfile'
        f.write_text('old'); f.chmod(0o640)
        saved={f:('old',f.stat())}
        with patch.object(vps,'CFG',root),patch.object(u,'EDGE',f),patch.object(vps,'run'),patch.object(u.sp,'run'),patch.object(u,'save_files',return_value=saved),patch.object(u,'plan',return_value=(cfg,{f:'new'})),patch.object(media,'local_rooms',return_value=[]),patch.object(u,'restart',side_effect=[vps.Refused('failed health'),None]) as restart:
            try: u.migrate(cfg,keys,dep,'class.example.org')
            except vps.Refused as error: assert str(error)=='failed health'
            else: raise AssertionError('Expected health failure')
            assert f.read_text()=='old' and f.stat().st_mode & 0o777 == 0o640 and restart.call_count==2
    print('PASS rollback after simulated failed restart')
