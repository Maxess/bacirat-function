"""Prepare an exact-baseline overlay and atomically swap sibling code trees.
No SQL, private documents or /etc credentials belong in either tree.
"""
import ctypes
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile


def prepare(base, baseline, package, lint=True, check=False):
    candidate = base.with_name(base.name+'.pion-swap')
    if candidate.exists() or candidate.is_symlink():
        raise ValueError('Existing rollback tree')
    for path in [base, *base.rglob('*')]:
        if path.is_symlink() or (not path.is_dir() and not path.is_file()):
            raise ValueError('Unexpected path: '+str(path))
        if path.stat().st_uid != os.geteuid() or path.stat().st_mode & 0o022:
            raise ValueError('Unsafe ownership: '+str(path))
    with tempfile.TemporaryDirectory(dir=base.parent) as tmp:
        dest=Path(tmp)/'candidate'
        shutil.copytree(base,dest)
        for tree in ('overlay','server'):
            for src in (package/tree).rglob('*'):
                if not src.is_file():
                    continue
                rel=src.relative_to(package/tree if tree=='overlay' else package)
                old=baseline/rel
                dst=dest/rel
                if dst.exists() != old.exists() or (old.exists() and dst.read_bytes()!=old.read_bytes()):
                    raise ValueError('Unexpected local revision: '+str(rel))
                dst.parent.mkdir(mode=0o755,parents=True,exist_ok=True)
                shutil.copyfile(src,dst);dst.chmod(0o644)
                if lint and src.suffix=='.php':
                    subprocess.run(['php','-l',str(dst)],check=True,stdout=subprocess.DEVNULL)
        if not check:
            dest.rename(candidate)


def swap(base):
    other=base.with_name(base.name+'.pion-swap')
    if not all(p.is_dir() and not p.is_symlink() for p in (base,other)):
        raise ValueError('Missing source or rollback tree')
    libc=ctypes.CDLL(None,use_errno=True)
    if libc.renameat2(-100,os.fsencode(base),-100,os.fsencode(other),2):
        raise OSError(ctypes.get_errno(),'atomic exchange failed')


if __name__=='__main__':
    base=Path('/opt/baci-portal')
    if sys.argv[1] in ('prepare','check'):
        os.umask(0o022)
        prepare(base,Path(sys.argv[2]),Path(sys.argv[3]),check=sys.argv[1]=='check')
    elif sys.argv[1]=='swap':
        swap(base)
    else:
        sys.exit(2)
