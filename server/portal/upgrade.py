"""Cut over a managed idle VPS to the local portal, not a fresh media install."""
import json
import os
from pathlib import Path
import re
import stat
import subprocess as sp
import sys
import tempfile
import time

LIB = Path(__file__).resolve().parents[1] / 'migration'
sys.path.insert(0, str(LIB))
import setup as vps
from setup import media, need

SUPPORTED = ('1.3.4','1.3.5','1.3.6','1.3.7')
EDGE = vps.CFG / 'Caddyfile'
ADMISSION = vps.CFG / 'admission.json'
ENGINE = vps.CFG / 'livekit.yaml'
METRIC_UNIT = vps.SYSTEMD / vps.METRICS
PORTAL = Path('/etc/baci/portal.caddy')


def inspect_state(detached=False):
    cfg = vps.json_file(vps.STATE)
    version = cfg['version']
    print(f"Installed media={version} profile={cfg.get('profile')} target={vps.VERSION}", flush=True)
    need(version in SUPPORTED and cfg.get('profile') in ('live','compact','full'),
         'Unsupported managed release or profile. No downgrade or fresh install attempted.')
    keys = vps.json_file(vps.PAIR)
    dep = media.pilot_deployment()
    need(cfg['school'] == cfg['origin'] + cfg['site_path'] == keys['site']
         and keys['signal_url'] == 'wss://' + cfg['media'] and cfg['origin'] == dep['school_origin']
         and all(dep[k] == keys[k] for k in ('api_key','api_secret')), 'Inconsistent media pairing.')
    need(not media.local_rooms(dep), 'Close all LiveKit rooms first.')
    if vps.with_recording(cfg):
        need(vps.json_file(vps.REC_CFG) == {'site': cfg['school'], 'secret': keys['recording_secret']},
             'Recorder pairing mismatch.')
        need(not any(re.fullmatch('[a-f0-9]{32}', f.name) for f in vps.SPOOL.iterdir()),
             'Wait for all local recording jobs to finish.')
        worker = vps.json_file(vps.SPOOL / 'worker.json')['id']
        need(isinstance(worker,str) and re.fullmatch('[a-f0-9]{32}',worker), 'Invalid Recorder identity.')
        if detached:
            print('Detached: old school queue NOT verified. Local rooms and recording spool are clear.')
        else:
            vps.recorder_idle(cfg, keys, worker)
    return cfg, keys, dep


def routes(cfg, dep, origin, yaml, edge, host=None, ip=None):
    # Preserve network binding, codec and existing UDP tuning exactly.
    current, layout, path = media.installed_layout(yaml, dep)
    need(current == cfg['ipv4'], 'Managed LiveKit address differs from installation state.')
    need(path == cfg['site_path'], 'Unexpected webhook path.')
    old = media.webhook_url(cfg['origin'], path)
    new = media.webhook_url(origin, '')
    need(yaml.count(old) == 1, 'Missing managed webhook.')
    edge, _ = media.caddy_capacity_insert(edge)
    need(edge == vps.edge_config(cfg), 'Custom Caddy configuration: refusing automatic migration.')
    updated = vps.edge_config(cfg | {'origin':origin,'media':host or cfg['media']})
    # The original media host with manual TLS still has its explicit certificate.
    updated = updated.replace('    auto_https off\n', '    auto_https disable_redirects\n')
    if ip and ip != current:
        # Re-evaluate interface binding on direct-IP versus provider NAT deployments.
        layout['bound_udp'] = vps.local_ipv4(ip)
        yaml = media.engine_config(ip,dep['api_key'],dep['api_secret'],**layout) + media.native_webhook_block(dep['api_key'],old)
    return yaml.replace(old, new), updated + '\nimport /etc/baci/portal.caddy\n'


def plan(cfg, keys, dep, origin, host, ip):
    target = cfg | vps.names(origin, host, ip)
    yaml, edge = routes(cfg, dep, origin, ENGINE.read_text(), EDGE.read_text(), host, target['ipv4'])
    encode = lambda obj: json.dumps(obj, sort_keys=True) + '\n'
    changes = {ENGINE:yaml, EDGE:edge, ADMISSION:encode(dep | {'school_origin':origin}),
               vps.PAIR:encode(keys | {'site':origin,'signal_url':'wss://'+host}), vps.STATE:encode(target),
               METRIC_UNIT:media.metrics_unit()}
    target['media_base_version'] = cfg.get('media_base_version', cfg['version'])
    if vps.with_recording(cfg):
        target['recorder_bundle'] = cfg.get('recorder_bundle', cfg['version'])
        changes[vps.REC_CFG] = encode({'site':origin,'secret':keys['recording_secret']})
    for src, name in [('setup.py','baci-vps.py'),('vps_media.py','vps_media.py'),
                      ('admission.py','admission.py'),('metrics.py','metrics.py')]:
        changes[vps.APP / name] = (LIB / src).read_text()
    changes[vps.STATE] = encode(target)
    return target, changes


def save_files(changes):
    Path('/var/backups').mkdir(exist_ok=True)
    backup = Path(tempfile.mkdtemp(prefix='baci-before-portal-',dir='/var/backups'))
    print('Private backup:', backup, flush=True)
    saved = {}
    for path in changes:
        if not path.exists() and not path.is_symlink() and path in (METRIC_UNIT,vps.APP/'metrics.py'):
            saved[path] = None
            continue
        vps.managed(path,stat.S_ISREG)
        st = path.stat()
        text = path.read_text()
        saved[path] = text, st
        vps.write(backup/path.name,text,stat.S_IMODE(st.st_mode),uid=st.st_uid,gid=st.st_gid)
    return saved


def publish(path, text, before, *, restore=False):
    if before is None:
        vps.write(path,text)
    else:
        _, st = before
        with tempfile.TemporaryDirectory(dir=path.parent) as d:
            tmp = Path(d)/path.name
            mode = 0o644 if not restore and path == vps.APP/'metrics.py' else stat.S_IMODE(st.st_mode)
            vps.write(tmp,text,mode,uid=st.st_uid,gid=st.st_gid)
            os.replace(tmp,path)


def restart(cfg, metrics):
    sp.run(['systemctl','daemon-reload'],check=True)
    services = [vps.SFU,vps.GATE,vps.HTTPS]
    if vps.with_recording(cfg): services.append(vps.RECORDER)
    if metrics: services.append(vps.METRICS)
    sp.run(['systemctl','restart',*services],check=True,timeout=120)
    vps.wait_ready(lambda: vps.local_checks(cfg),150,'Local media checks failed.')


def migrate(cfg, keys, dep, domain, host=None, ip=None):
    origin = 'https://' + domain
    target, changes = plan(cfg,keys,dep,origin,host or cfg['media'],ip or cfg['ipv4'])
    need(origin != cfg['origin'], 'Choose a new portal hostname.')
    with tempfile.TemporaryDirectory(dir=vps.CFG) as d:
        os.chmod(d,0o755)
        candidate = Path(d)/'Caddyfile'
        vps.write(candidate,changes[EDGE])
        vps.run('runuser','-u',vps.ACCOUNTS[1],'--','env','XDG_DATA_HOME='+str(vps.HTTPS_STATE),vps.APP/'caddy','validate','--config',candidate,
                '--adapter','caddyfile',label='Portal edge validation')
    saved = save_files(changes)
    active = sp.run(['systemctl','is-active','--quiet',vps.METRICS]).returncode == 0
    need(not media.local_rooms(dep),'Another room opened. Stop new entries before migrating.')
    written = []
    try:
        for path, value in changes.items():
            if saved[path] and saved[path][0] == value and path != vps.APP/'metrics.py': continue
            publish(path,value,saved[path]); written.append(path)
        restart(target,True)
        media.probe_capacity(dep,'http://127.0.0.1:7884/capacity')
        for _ in range(30):
            page = sp.run(['curl','-fs','--max-time','5','--resolve',domain+':443:127.0.0.1',origin+'/'],stdout=sp.PIPE)
            if page.returncode == 0 and b'name="login"' in page.stdout: break
            time.sleep(4)
        else: raise vps.Refused('Portal TLS/login check failed.')
        media.verify_receiver(dep,media.webhook_url(origin,''))
        if vps.with_recording(cfg):
            vps.recorder_idle(target,keys,vps.json_file(vps.SPOOL/'worker.json')['id'])
        sp.run(['systemctl','enable',vps.METRICS],check=True)
    except BaseException:
        print('Restoring previous media settings and services...', file=sys.stderr)
        if not active: sp.run(['systemctl','stop',vps.METRICS])
        for path in reversed(written):
            if saved[path] is None: path.unlink(missing_ok=True)
            else: publish(path,saved[path][0],saved[path],restore=True)
        restart(cfg,active)
        raise
    print('Media management updated to',vps.VERSION,'Portal:',origin)


def check_dns(cfg, domain, host, ip):
    target = vps.names('https://' + domain, host, ip)
    need(host == cfg['media'] or cfg.get('tls_mode') == 'auto', 'Media rename requires automatic TLS.')
    for name in (target['media'], domain):
        vps.check_media_dns(target | {'media':name})


def main():
    vps.system_preflight()
    if sys.argv[1] == 'dns':
        check_dns(vps.json_file(vps.STATE), *sys.argv[2:])
        return
    apply = sys.argv[1:] == ['apply']
    if apply:
        mode,host,ip = Path('/etc/baci/pending-upgrade').read_text().split()
    else:
        mode = sys.argv[2]
    need(mode in ('detached','connected'), 'Invalid connection mode.')
    with media.locked_config(apply):
        cfg, keys, dep = inspect_state(mode == 'detached')
        if not apply:
            routes(cfg,dep,cfg['origin'],ENGINE.read_text(),EDGE.read_text())
            try: vps.check_media_dns(cfg)
            except vps.Refused as error: print('Warning:',error)
            print('Managed configuration and local idle checks passed.')
            return
        domain = PORTAL.read_text().split()[0]
        check_dns(cfg,domain,host,ip)
        migrate(cfg,keys,dep,domain,host,ip)


if __name__ == '__main__':
    os.umask(0o077)
    try: main()
    except (vps.Refused,ValueError,OSError,KeyError,sp.SubprocessError) as exc:
        sys.exit(f'Upgrade stopped: {exc}')
