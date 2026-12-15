"""Patch only the deferred finish path of reviewed 0.4.23 builds, not live capture."""
from hashlib import sha256
from pathlib import Path
import os
import subprocess
import tempfile

STOCK = {
    'c9d4c71c143a18658ad827d8d3b3a880fe17b6bdf25c18eb5422c9724f880392',
    'fe11f7dad4574aeac594cf8d023844d3841de4491b2d933dd865722b01f1f9fa',
    'cab8fc3242c991d0dbc6c91187c30b573f94573a29009611c07ea510a656dc19',
}
OLD = b'''            if fault := await asyncio.to_thread(read_obj, path / '.fault.json'):
                await site.rpc('fault', reason=fault.get('reason'))
                return
'''
NEW = b'''            if fault := await asyncio.to_thread(read_obj, path / '.fault.json'):
                # Do not replay a historical failure instead of executing an authorized retry.
                if (path / 'receipt.json').is_file():
                    await site.receipt(path / 'receipt.json')
                    return
                decision = await site.rpc('poll')
                if decision.get('command') not in ('render', 'deliver'):
                    return
                if decision.get('retry_fault') is not True:
                    await site.rpc('fault', reason=fault.get('reason'))
                    return
                await wait()
                (path / '.fault.json').unlink(missing_ok=True)
'''


def patch(data):
    original = data.replace(NEW, OLD)
    if sha256(original).hexdigest() not in STOCK or original.count(OLD) != 1:
        raise SystemExit('Recorder: unrecognized recording.py; custom file not changed')
    updated = original.replace(OLD, NEW)
    compile(updated, 'recording.py', 'exec')
    return updated


def install(target):
    if not target.exists():
        return  # live-only profile
    if target.is_symlink() or target.stat().st_uid or target.stat().st_mode & 0o022:
        raise SystemExit('Unsafe recorder path')
    before = target.read_bytes()
    after = patch(before)
    if before == after:
        return
    backup = target.with_suffix('.py.before-519')
    if not backup.exists():
        with backup.open('xb') as out:
            out.write(before)
    if backup.is_symlink() or backup.read_bytes() != before:
        raise SystemExit('Recorder backup mismatch')
    with tempfile.NamedTemporaryFile(dir=target.parent, delete=False) as out:
        out.write(after)
        os.fchmod(out.fileno(), 0o644)
    os.replace(out.name, target)
    restart = ['systemctl','restart','school-classroom-recorder.service']
    try:
        subprocess.run(restart, check=True)
    except subprocess.CalledProcessError:
        os.replace(backup, target)
        subprocess.run(restart, check=True)
        raise
    print('RECORDER-RETRY: OK')


if __name__ == '__main__':
    install(Path('/opt/school-classroom-recorder/releases/0.4.23/recording.py'))
