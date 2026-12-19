#!/usr/bin/env python3
"""Assemble the 7:30 cut repair bundle for a Recorder VPS.

Everything in the bundle is pinned: the installer, its patch archive, and one SHA256SUMS file so
the operator can verify before `sudo`. The bundle is deliberately small - two modules of the
running Recorder - because the site package cannot carry recorder code at all.
"""
import argparse
import hashlib
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
RECORDER = ROOT / 'server' / 'recorder'
VERSION = '0.4.23'
PACK = f'baci-classroom-recorder-cut-v{VERSION}-r3.zip'
INSTALLER = f'repair-cut-v{VERSION}-r3.py'
DOC = 'vps-recorder-cut-r3.fa.md'


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument('--output-dir', type=Path, default=ROOT / 'artifacts' / 'candidates' / 'cut-r3')
    args = cli.parse_args()
    out = args.output_dir
    out.mkdir(parents=True, exist_ok=True)

    # Rebuild the patch archive from source so the bundle can never drift from the tree.
    import subprocess, sys
    subprocess.run([sys.executable, str(ROOT / 'scripts' / 'build-managed-school.py'),
                    '--cut-repair', '--output-dir', str(out)], check=True, capture_output=True)
    pack = out / PACK
    installer = RECORDER / INSTALLER

    if f"PATCH_SHA256 = '{sha(pack)}'" not in installer.read_text(encoding='utf-8'):
        raise SystemExit('installer pin does not match the built archive; rebuild refused')

    (out / INSTALLER).write_bytes(installer.read_bytes())
    (out / DOC).write_bytes((ROOT / 'docs' / DOC).read_bytes())
    lines = [f'{sha(pack)}  {PACK}', f'{sha(installer)}  {INSTALLER}', f'{sha(ROOT / "docs" / DOC)}  {DOC}']
    (out / 'SHA256SUMS-cut-r3.txt').write_text('\n'.join(lines) + '\n', encoding='ascii')
    for line in lines:
        print(line)
    # The guide quotes the same two hashes; keep them honest.
    guide = (ROOT / 'docs' / DOC).read_text(encoding='utf-8')
    for digest in (sha(pack), sha(installer)):
        if digest not in guide:
            raise SystemExit(f'guide does not quote {digest}; update docs/{DOC}')
    print(f'bundle ready in {out}')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
