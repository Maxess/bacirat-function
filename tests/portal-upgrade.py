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
from contextlib import ExitStack
cfg['profile']='full'
keys['recording_secret']='c'*64
with tempfile.TemporaryDirectory() as folder, ExitStack() as stack:
    spool=Path(folder)
    stack.enter_context(patch.object(vps,'SPOOL',spool))
    stack.enter_context(patch.object(media,'pilot_deployment',return_value=dep))
    stack.enter_context(patch.object(media,'local_rooms',return_value=[]))
    stack.enter_context(patch.object(vps,'json_file',side_effect={vps.STATE:cfg,vps.PAIR:keys,vps.REC_CFG:{'site':cfg['school'],'secret':keys['recording_secret']},spool/'worker.json':{'id':'b'*32}}.__getitem__))
    probe=stack.enter_context(patch.object(vps,'recorder_idle'))
    u.inspect_state(True)
    probe.assert_not_called()
    u.inspect_state()
    probe.assert_called_once()
    (spool/('d'*32)).mkdir()
    try: u.inspect_state(True)
    except vps.Refused as e: assert 'local recording' in str(e)
    else: raise AssertionError('Local pending recording ignored')
    _,changed=u.routes(cfg,dep,new,yaml,edge,'newmedia.example.org')
    assert 'newmedia.example.org {' in changed and 'media.example.org {' not in changed.replace('newmedia.example.org {','')
print('PASS detached isolation, local recording guard, connected probe and media rename')
for direct in (True,False):
    with patch.object(vps,'local_ipv4',return_value=direct):
        changed,_ = u.routes(cfg,dep,new,yaml,edge,'newmedia.example.org','1.1.1.1')
        ip,layout,path=media.installed_layout(changed,dep | {'school_origin':new})
        assert ip=='1.1.1.1' and layout['bound_udp']==direct and layout['udp_batch']==batch and path==''
with patch.object(vps,'check_media_dns') as probe:
    u.check_dns(cfg,'class.example.org','newmedia.example.org','1.1.1.1')
    assert [(c.args[0]['media'],c.args[0]['ipv4']) for c in probe.call_args_list]==[('newmedia.example.org','1.1.1.1'),('class.example.org','1.1.1.1')]
print('PASS new IPv4 for both DNS checks, direct and NAT binding')
