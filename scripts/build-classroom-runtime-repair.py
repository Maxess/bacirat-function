#!/usr/bin/env python3
"""Build the reviewed classroom runtime-queue repair from the pinned 0.1.39/0.4.32 releases."""
from __future__ import annotations

import argparse
from hashlib import sha256
from io import BytesIO
from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parents[1]
ARTIFACTS = ROOT / 'artifacts'
RELEASE = ROOT / 'release/classroom-runtime-repair'
MANAGER_SOURCE = RELEASE / 'school-plugins.php'
GUIDE = RELEASE / 'START-HERE-fa.txt'

VERSION = '0.1.43'
CLASSROOM_VERSION = '0.4.32'
BASE_COMMIT = '669d5ab6cdc77f1019698edba0d084c860c6f3fc'
BASE_MANAGER_UPDATE = ARTIFACTS / 'reference/baci-plugin-manager-update-v0.1.39-669d5ab6.zip'
BASE_MANAGER_UPDATE_SHA = 'a024f9590e8ace30c884f7090bce60b3dab57718e168d06af268c14103a680e3'
BASE_MANAGER_FULL = ARTIFACTS / 'reference/baci-plugin-manager-v0.1.39-669d5ab6.zip'
BASE_MANAGER_FULL_SHA = '4293bbd813aefdd839a474df6f947a14c37c78c490ed77e3277a7e58dc484a54'
BASE_CLASSROOM = ARTIFACTS / 'school-classroom-plugin-v0.4.32-base-669d5ab6.zip'
BASE_CLASSROOM_SHA = '28aa94b4cbe5c08da7f01cf957a2bd95a6be56452f090388120ec0b24363d2aa'

UPDATE_NAME = f'baci-plugin-manager-update-v{VERSION}.zip'
FULL_NAME = f'baci-plugin-manager-v{VERSION}.zip'
CLASSROOM_NAME = f'school-classroom-plugin-v{CLASSROOM_VERSION}.zip'
BUNDLE_NAME = f'baci-classroom-site-repair-v{VERSION}.zip'
SUMS_NAME = f'SHA256SUMS-classroom-runtime-repair-v{VERSION}.txt'


def digest(data: bytes) -> str:
    return sha256(data).hexdigest()


def verify(path: Path, expected: str) -> bytes:
    raw = path.read_bytes()
    if digest(raw) != expected:
        raise ValueError(f'{path.name} is not the reviewed baseline ({digest(raw)})')
    return raw


def write_zip(path: Path, entries: dict[str, bytes]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with ZipFile(path, 'w') as archive:
        for name, data in sorted(entries.items()):
            item = ZipInfo(name)
            item.external_attr = 0o100644 << 16
            archive.writestr(item, data, compress_type=ZIP_DEFLATED, compresslevel=9)


def manager_archive(base: bytes, gateway: bytes) -> dict[str, bytes]:
    with ZipFile(BytesIO(base)) as archive:
        entries = {name: archive.read(name) for name in archive.namelist()}
    path = 'plugins/school-plugins.php'
    if path not in entries:
        raise ValueError(f'Pinned manager archive has no {path}')
    entries[path] = gateway
    return entries


def checksums(items: dict[str, bytes]) -> bytes:
    return ''.join(f'{digest(data)}  {name}\n' for name, data in sorted(items.items())).encode('ascii')


def build(output_dir: Path) -> dict[str, str]:
    base_update = verify(BASE_MANAGER_UPDATE, BASE_MANAGER_UPDATE_SHA)
    base_full = verify(BASE_MANAGER_FULL, BASE_MANAGER_FULL_SHA)
    classroom = verify(BASE_CLASSROOM, BASE_CLASSROOM_SHA)
    gateway = MANAGER_SOURCE.read_bytes()
    guide = GUIDE.read_bytes()
    if BASE_COMMIT.encode() not in guide:
        raise ValueError('Release guide does not identify the requested base commit')
    if f"const MPM_VERSION = '{VERSION}';".encode() not in gateway:
        raise ValueError('Release manager source/version mismatch')
    if b"version_compare($manifest['version'], $row['version'], '<=')" in gateway:
        raise ValueError('The manager still blocks equal/older approved releases')
    for feature in (b'function mpm_stage_release', b"return 'downgraded'", b'function mpm_release_matches_package'):
        if feature not in gateway:
            raise ValueError(f'Release manager is missing required rollback behavior: {feature!r}')
    if f"'0.4.32' => '147d3d3ef5af698aad4df10d29861521b69a006ed65447ae9a3e78f714288ed1'".encode() not in gateway:
        raise ValueError('The manager must pin the exact 0.4.32 manifest from the requested base commit')

    update_entries = manager_archive(base_update, gateway)
    full_entries = manager_archive(base_full, gateway)
    if 'README-fa.md' not in full_entries:
        raise ValueError('Full manager baseline is incomplete')
    output_dir.mkdir(parents=True, exist_ok=True)
    classroom_path = output_dir / BASE_CLASSROOM.name
    classroom_path.write_bytes(classroom)
    update_path = output_dir / UPDATE_NAME
    full_path = output_dir / FULL_NAME
    write_zip(update_path, update_entries)
    write_zip(full_path, full_entries)

    bundle_entries = {
        UPDATE_NAME: update_path.read_bytes(),
        CLASSROOM_NAME: classroom,
        'START-HERE-fa.txt': guide,
    }
    bundle_entries['SHA256SUMS.txt'] = checksums(bundle_entries)
    bundle_path = output_dir / BUNDLE_NAME
    write_zip(bundle_path, bundle_entries)

    release_files = {
        UPDATE_NAME: update_path.read_bytes(),
        FULL_NAME: full_path.read_bytes(),
        BASE_CLASSROOM.name: classroom,
        BUNDLE_NAME: bundle_path.read_bytes(),
    }
    sums_path = output_dir / SUMS_NAME
    sums_path.write_bytes(checksums(release_files))
    return {name: digest(data) for name, data in sorted(release_files.items())}


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output-dir', type=Path, default=ARTIFACTS)
    args = parser.parse_args()
    hashes = build(args.output_dir)
    for name, value in hashes.items():
        print(f'{name}: {value}')
    print(f'{SUMS_NAME}: {args.output_dir / SUMS_NAME}')


if __name__ == '__main__':
    main()
