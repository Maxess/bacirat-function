#!/usr/bin/env python3
"""Guarded repair for the 7:30 part boundary on a running Baci Recorder 0.4.23.

The school reported the teacher appearing to drop at each part boundary. Two causes, both in the
live capture path:

  capture.py    `movflags=+faststart` made ffmpeg copy the finished ~38 MB part once more at every
                cut, which stopped it reading its input pipe; and a 4 s `stdin.drain()` deadline
                turned that stall into a capture fault, ending the film.
  recording.py  a part over the upload rail was reported as a broken capture instead of its own
                reason ('size'), so the admin page blamed the wrong stage.

This repair replaces exactly those two modules of the installed release through a read-only bind
mount, and restarts only the Recorder. The renderer, LiveKit, keys, spool and every recording stay
untouched. It refuses to run unless the installed bytes are one of the two reviewed baselines and
the school is idle.
"""
import argparse
from contextlib import contextmanager
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import signal
import stat
import sys
import tempfile
import time
from types import ModuleType
from zipfile import BadZipFile, ZipFile

PATCH_SHA256 = '389dc85f603f14f6f5baca97ca2635bc90984ec44e6a42d228973b40ba52bb1e'
PATCH_DIR = '0.4.23-cut-r3'
DROPIN = '71-cut-r3.conf'
SFU = 'school-classroom-sfu.service'
FIXED = ('capture.py', 'recording.py')
MAX_PATCH = 128 * 1024
HEX = re.compile(r'[a-f0-9]{32}')
# The exact bytes this repair replaces, for the two releases a school can be running.
STOCK_CAPTURE = '2c9371dd9f6d433d'
STOCK_RECORDING = {'r3': 'fe11f7da', 'r4': '14ca45e5'}
# transport.py: the stock file, or the same file after the reviewed school HTTP repair.
STOCK_TRANSPORT = ('1f621489fcb38901662d9c106f4e49c944ce37bbd7eb2845bd4732cadec3791d',
                   '72550ec6cb374a0e86e618e65b84a455fbeb506a7b8cafdf4c5c8e6736c953c4')


def read_patch(path):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, 'rb') as fp:
        info = os.fstat(fp.fileno())
        if not stat.S_ISREG(info.st_mode) or not 0 < info.st_size <= MAX_PATCH:
            raise ValueError('Expected a small local cut repair ZIP.')
        raw = fp.read(MAX_PATCH + 1)
    if hashlib.sha256(raw).hexdigest() != PATCH_SHA256:
        raise ValueError('Cut repair ZIP SHA-256 does not match the reviewed payload.')
    with ZipFile(__import__('io').BytesIO(raw)) as archive:
        entries = archive.infolist()
        if len(entries) != 4 or {item.filename for item in entries} != {*FIXED, 'inventories.json', 'maintenance.py'} \
                or sum(item.file_size for item in entries) > MAX_PATCH:
            raise ValueError('Unexpected layout in cut repair ZIP.')
        # Load the reviewed 0.4.23 maintenance helpers only after the whole ZIP matched its pin.
        up = ModuleType('_baci_pinned_maintenance')
        exec(compile(archive.read('maintenance.py'), '<pinned maintenance>', 'exec'), up.__dict__)
        inventories = json.loads(archive.read('inventories.json'))
        up.require(set(inventories) == set(STOCK_RECORDING), 'Expected one inventory per reviewed baseline.')
        for name, inventory in inventories.items():
            up.require(set(inventory) == up.PROGRAM | up.UNITS, f'Invalid Recorder inventory: {name}.')
        return up, inventories, {name: archive.read(name) for name in FIXED}


@contextmanager
def installation_lock(up):
    up.directory(up.ROOT)
    fd = os.open(up.ROOT, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise up.Refused('Another Recorder maintenance process is running.') from None
        yield
    finally:
        os.close(fd)


class Repair:
    def __init__(self, up, inventories, files):
        self.up, self.inventories, self.files = up, inventories, files
        self.baseline = self.inventory = None
        self.base = up.ROOT / 'releases' / up.VERSION
        self.patch = self.base.with_name(PATCH_DIR)
        self.drop = up.SYSTEMD / (up.RECORDER + '.d') / DROPIN
        self.uid = up.pwd.getpwnam('school-recorder').pw_uid
        up.require(self.uid > 0, 'Expected the unprivileged school-recorder account.')

    def loaded(self, fixed=False):
        up = self.up
        drops = [up.SYSTEMD / up.DROPIN / name for name in (up.CREDENTIAL, up.NATIVE)]
        if fixed:
            drops.append(self.drop)
        props = up.properties(up.RECORDER, 'FragmentPath', 'DropInPaths', 'NeedDaemonReload', 'SubState')
        up.require(props == {'FragmentPath': str(up.SYSTEMD / up.RECORDER), 'DropInPaths': ' '.join(map(str, drops)),
                             'NeedDaemonReload': 'no', 'SubState': 'running'},
                   'Expected the running and loaded Recorder unit.')

    def stock(self):
        up = self.up
        up.require(up.platform.system() == 'Linux' and up.platform.machine() == 'x86_64', 'Expected Linux x86-64.')
        up.require(up.CGROUP.is_file() and {'cpu', 'memory'} <= set(up.CGROUP.read_text().split()),
                   'Expected systemd with cgroup v2 CPU/memory controllers.')
        for directory in (self.base.parent, self.base, self.base / 'fonts', up.SYSTEMD, up.SYSTEMD / up.DROPIN):
            up.directory(directory)
        up.require(not up.exists(self.patch) and not up.exists(self.drop),
                   'A cut repair or a custom drop-in already exists. Do not apply again.')
        up.require({p.name for p in self.base.iterdir()} == {n.split('/')[0] for n in up.PROGRAM}
                   and {p.name for p in (self.base / 'fonts').iterdir()} == {n[6:] for n in up.PROGRAM if n.startswith('fonts/')},
                   'Expected the stock 0.4.23 program layout (no extra modules or caches).')
        up.require({p.name for p in (up.SYSTEMD / up.DROPIN).iterdir()} == {up.CREDENTIAL, up.NATIVE},
                   'Expected only the two stock Recorder drop-ins.')
        # Identify which reviewed baseline is installed, then hold it to that baseline exactly.
        recorded = up.sha(self.base / 'recording.py')
        matches = [name for name, inventory in self.inventories.items()
                   if recorded == inventory['recording.py']]
        up.require(len(matches) == 1, 'Installed recording.py is not a reviewed 0.4.23 baseline.')
        self.baseline = matches[0]
        self.inventory = self.inventories[self.baseline]
        for root, names in ((self.base, up.PROGRAM), (up.SYSTEMD, up.UNITS)):
            for name in sorted(names):
                installed = up.sha(root / name)
                # transport.py has two reviewed states: the baseline's own, or the pinned school HTTP
                # repair that setup.py and baci-recorder-http-fix.py install. Accept either.
                if name == 'transport.py' and installed in STOCK_TRANSPORT:
                    continue
                up.require(installed == self.inventory[name],
                           f'Installed 0.4.23 bytes differ: {self.baseline}/{name}.')
        # The two modules this repair replaces must be the reviewed ones, not something else.
        up.require(up.sha(self.base / 'capture.py').startswith(STOCK_CAPTURE),
                   'Installed capture.py is not the reviewed 0.4.23 file.')
        up.require(up.sha(self.base / 'transport.py') in STOCK_TRANSPORT,
                   'Installed transport.py is neither the stock nor the pinned school HTTP build.')
        self.loaded()
        self.keeper = {unit: up.running_invocation(unit) for unit in (up.POSTPROCESS, SFU)}
        up.require(all(self.keeper.values()), 'Expected the renderer and local LiveKit services to be running.')
        self.config = up.read_config()
        self.worker = up.check_spool(self.uid)
        self.idle(ready=True)

    def idle(self, ready=False):
        up = self.up
        state = up.guard(self.config, self.uid, self.worker)
        if ready:
            up.require(state['native_ready'], 'The school did not confirm a healthy native Recorder heartbeat.')

    def same_others(self):
        up = self.up
        up.require(all(up.running_invocation(unit) == prior for unit, prior in self.keeper.items()),
                   'Renderer or LiveKit restarted independently during maintenance.')

    def stage(self, directory):
        up = self.up
        stage = directory / PATCH_DIR
        stage.mkdir()
        stage.chmod(0o755)
        for name, data in self.files.items():
            with (stage / name).open('xb') as fp:
                fp.write(data)
                os.fchmod(fp.fileno(), 0o644)
                fp.flush()
                os.fsync(fp.fileno())
        unit = directory / DROPIN
        # Nothing else changes: the two fixed modules are bound over the installed release.
        unit.write_text('[Service]\n' + ''.join(f'BindReadOnlyPaths={self.patch / name}:{self.base / name}\n' for name in FIXED))
        up.require(not up.exists(self.patch), 'Cut repair path appeared during staging.')
        stage.rename(self.patch)
        return unit

    def apply(self):
        up = self.up
        stopped = drop_installed = patch_installed = drop_created = start_attempted = False
        try:
            with tempfile.TemporaryDirectory(prefix='.cut-r3-', dir=self.base.parent) as temp:
                unit = self.stage(Path(temp))
                patch_installed = True
                self.same_others()
                self.idle(ready=True)
                old = up.running_invocation(up.RECORDER)
                up.require(old, 'The Recorder is no longer running.')
                stopped = True
                up.sys_command('systemctl', 'stop', up.RECORDER)
                # Check again after the recorder released the spool: nothing may be mid-capture.
                self.idle()
                self.drop.parent.mkdir(mode=0o755)
                drop_created = True
                self.drop.parent.chmod(0o755)
                up.install_unit(unit, self.drop)
                drop_installed = True
                up.sys_command('systemctl', 'daemon-reload')
                start_attempted = True
                up.sys_command('systemctl', 'start', up.RECORDER)
                self.loaded(fixed=True)
                current = up.running_invocation(up.RECORDER)
                up.require(current and current != old, 'The repaired Recorder did not start as a new invocation.')
                # The repaired process must import the bound modules and reach the school.
                logs = up.sys_command('journalctl', '--no-pager', '-n', '60', '-o', 'cat',
                                      '_SYSTEMD_INVOCATION_ID=' + current, read=True)
                up.require('recorder: native live capture available' in logs,
                           'The repaired Recorder did not report a native capture.')
                time.sleep(19)
                self.loaded(fixed=True)
                up.require(up.running_invocation(up.RECORDER) == current, 'The repaired Recorder restarted during the check.')
                self.idle(ready=True)
                self.same_others()
                return
        except (Exception, KeyboardInterrupt) as error:
            try:
                if start_attempted:
                    # Never interrupt work that was queued during the repair; report instead.
                    if up.properties(up.RECORDER, 'ActiveState').get('ActiveState') not in ('failed', 'inactive'):
                        self.idle()
                    up.sys_command('systemctl', 'stop', up.RECORDER)
                if drop_installed:
                    self.drop.unlink()
                if drop_created:
                    self.drop.parent.rmdir()
                if drop_installed:
                    up.sys_command('systemctl', 'daemon-reload')
                if stopped:
                    up.sys_command('systemctl', 'start', up.RECORDER)
                    self.loaded()
                if patch_installed:
                    for name in FIXED:
                        (self.patch / name).unlink()
                    self.patch.rmdir()
            except (Exception, KeyboardInterrupt):
                raise up.Refused('Cut repair rollback could not be confirmed. Do not reapply or delete recordings; '
                                 'check the Recorder service locally.') from None
            reason = str(error) if isinstance(error, up.Refused) else type(error).__name__
            detail = 'Original Recorder is running again.' if stopped else 'No service was stopped.'
            raise up.Refused(f'{reason} {detail} No recording files were changed by the repair.') from None


def run(args):
    up, inventory, files = read_patch(args.archive)
    try:
        with installation_lock(up):
            repair = Repair(up, inventory, files)
            repair.stock()
            print('Verified stock Recorder 0.4.23, the reviewed modules, a healthy native heartbeat, '
                  'and no open room or pending recording.', flush=True)
            if args.apply:
                print('Restarting the Recorder only; renderer, LiveKit and every recording stay untouched.', flush=True)
                repair.apply()
                print('Recorder 0.4.23-r3 is ready: parts stay 7:30 and a cut no longer disturbs the class '
                      '(no faststart rewrite, 20 s encoder wait).')
            else:
                print('Check only; no service or installed file was changed.')
    except up.Refused as error:
        raise ValueError(str(error)) from None


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    mode = cli.add_mutually_exclusive_group(required=True)
    mode.add_argument('--check-only', action='store_true')
    mode.add_argument('--apply', action='store_true')
    cli.add_argument('archive', type=Path, help='local, SHA-256-pinned cut repair ZIP')
    args = cli.parse_args()
    if os.geteuid() != 0:
        cli.error('Run this verified script as root on the Recorder VPS.')
    os.umask(0o077)

    def interrupted(*_):
        raise KeyboardInterrupt

    signal.signal(signal.SIGTERM, interrupted)
    try:
        run(args)
    except ValueError as error:
        print(f'Cut repair refused: {error}', file=sys.stderr)
        return 1
    except (OSError, KeyError, BadZipFile, KeyboardInterrupt) as error:
        print(f'Cut repair could not run ({type(error).__name__}); check paths and systemd locally.', file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
