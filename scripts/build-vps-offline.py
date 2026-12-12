#!/usr/bin/env python3
"""Online publisher-side builder. Run on official Ubuntu 24.04 amd64 (not on the VPS)."""
import argparse
from email.parser import Parser
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import shutil
import subprocess as sp
import sys
import tarfile
import tempfile
from zipfile import ZipFile

ROOT = Path(__file__).resolve().parents[1]
OFFLINE = ROOT / 'server/offline'
sys.path.insert(0, str(ROOT / 'server'))
sys.modules['vps_media'] = __import__('install')
spec = importlib.util.spec_from_file_location('offline_setup', OFFLINE / 'setup.py')
setup = importlib.util.module_from_spec(spec)
spec.loader.exec_module(setup)

BUNDLE = 'baci-classroom-vps-offline'
NAME = f'{BUNDLE}-v{setup.VERSION}-ubuntu24.04-amd64'
SITE = 'baci-classroom-site-upgrade-v0.4.43.zip'
ARCHIVE = 'https://archive.ubuntu.com/ubuntu/'
# The oldest supported live install (the add-on floor in setup.addition_preflight).
# Its bundle is the reviewed, era-matched APT pool: the builder must not depend on
# the mutable current Ubuntu state, and superseded noble-updates versions vanish
# from the archive while these pinned bytes live on in Releases. Bump both the
# reference and the supported floor together when the add-on drops old hosts.
REFERENCE_BUNDLE_SHA256 = '9a79d791d38e2277b5fb29f9d05ae223338bb4c25ae30ab83ffb7c9d148c1cb4'
REFERENCE_SOURCE_SHA256 = '0f0742af60180da82fe8b3936301dd01b95b10dcca84453f20c3a6a195d9c79a'
LOCK_HEADER = 'package\tarch\tversion\tsha256\tsource\tsource-version\n'


def run(*argv, **kw):
    return sp.run([str(a) for a in argv], check=True, **kw).stdout


def sha(path):
    with path.open('rb') as file:
        return hashlib.file_digest(file, 'sha256').hexdigest()


def checksums(paths, base):
    return ''.join(f'{sha(path)}  {path.relative_to(base)}\n' for path in sorted(paths))


def fetch(url, destination, digest):
    run('curl', '--proto', '=https', '--proto-redir', '=https', '--tlsv1.2', '--fail', '--silent', '--show-error',
        '--retry', '3', '--location', '--connect-timeout', '15', '--max-time', '240', '--output', destination, url)
    if sha(destination) != digest:
        raise ValueError(f'Wrong SHA-256: {destination.name}')


def non_deb(bundle):
    payload = bundle / 'payload'
    payload.mkdir()
    origins = {
        setup.media.ASSET: setup.media.URL,
        setup.CADDY_ASSET: f'https://github.com/caddyserver/caddy/releases/download/v{setup.CADDY_VERSION}/{setup.CADDY_ASSET}',
        setup.CHROME_ASSET: f'https://storage.googleapis.com/chrome-for-testing-public/{setup.BROWSER_VERSION}/linux64/{setup.CHROME_ASSET}',
    }
    for filename, digest in setup.PAYLOAD.items():
        path = payload / filename
        if filename in origins:
            fetch(origins[filename], path, digest)
        else:
            source = (ROOT / 'server/recorder/transport.py' if filename == setup.SCHOOL_HTTP_ASSET
                      else ROOT / 'artifacts' / filename)
            shutil.copyfile(source, path)
            if sha(path) != digest:
                raise ValueError(f'Reviewed Recorder payload changed: {filename}')
    with ZipFile(payload / setup.CHROME_ASSET) as chrome:
        notice = chrome.read(setup.BROWSER_TOP + '/LICENSE.headless_shell')
        if b'Redistribution and use in source and binary forms' not in notice or any('widevine' in n.lower() for n in chrome.namelist()):
            raise ValueError('Expected only the redistributable Chromium headless shell and its third-party notices')
    wheels = bundle / 'wheels'
    wheels.mkdir()
    run(sys.executable, '-Im', 'pip', '--isolated', 'download', '--disable-pip-version-check', '--no-cache-dir',
        '--only-binary=:all:', '--require-hashes', '--index-url', 'https://pypi.org/simple', '--dest', wheels,
        '-r', OFFLINE / 'requirements.lock')
    with ZipFile(next(wheels.glob('playwright-*.whl'))) as wheel:
        data = json.loads(wheel.read('playwright/driver/package/browsers.json'))
        shell = next(x for x in data['browsers'] if x['name'] == 'chromium-headless-shell')
        if (shell['browserVersion'], shell['revision']) != (setup.BROWSER_VERSION, '1223'):
            raise ValueError('Playwright and the Chromium payload do not match')
    return origins


def package_goals(filename):
    goals = [line for line in (OFFLINE / filename).read_text().splitlines() if line and not line.startswith('#')]
    if not goals or len(set(goals)) != len(goals) or not all(re.fullmatch(r'[a-z0-9][a-z0-9.+-]+', goal) for goal in goals):
        raise ValueError(f'Invalid package goals in {filename}')
    return goals


def apt_environment(apt, suites='noble noble-updates noble-security'):
    for folder in (apt / 'lists/partial', apt / 'archives/partial', apt / 'empty'):
        folder.mkdir(parents=True)
    own_sources = apt / 'ubuntu.sources'
    own_sources.write_text(f'Types: deb deb-src\nURIs: {ARCHIVE}\n'
                           f'Suites: {suites}\nComponents: main universe\n'
                           'Architectures: amd64\nSigned-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg\n')
    status = apt / 'empty-status'
    status.touch()
    config = apt / 'apt.conf'
    config.write_text('Dir::Etc::main "/dev/null";\n'
                      f'Dir::Etc::parts "{apt}/empty";\n'
                      f'Dir::Etc::sourcelist "{own_sources}";\nDir::Etc::sourceparts "{apt}/empty";\n'
                      f'Dir::Etc::preferences "/dev/null";\nDir::Etc::preferencesparts "{apt}/empty";\n'
                      f'Dir::State::lists "{apt}/lists";\nDir::State::status "{status}";\n'
                      f'Dir::State::extended_states "{apt}/extended_states";\n'
                      f'Dir::Cache::archives "{apt}/archives";\n'
                      'Dir::Cache::pkgcache "";\nDir::Cache::srcpkgcache "";\n'
                      'APT::Architecture "amd64";\nAPT::Architectures {"amd64";};\n'
                      'APT::Get::Always-Include-Phased-Updates "true";\n'
                      'APT::Install-Recommends "false";\n'
                      f'APT::Sandbox::User "{os.environ["USER"]}";\nAcquire::Languages "none";\nAcquire::Retries "3";\n')
    env = os.environ | {'APT_CONFIG': str(config), 'LC_ALL': 'C', 'DEBIAN_FRONTEND': 'noninteractive'}
    run('apt-get', '-q', '-o', 'APT::Update::Error-Mode=any', 'update', env=env)
    return env


def lock_rows(text):
    lines = text.splitlines()
    if not lines or lines[0] != LOCK_HEADER.rstrip('\n'):
        raise ValueError('Unexpected ubuntu-package-lock.tsv header')
    rows = {}
    for line in lines[1:]:
        name, arch, version, digest, source, source_version = line.split('\t')
        rows[name] = (arch, version, digest, source, source_version)
    return rows


def unpack_reference_pool(reference, pool):
    """Copy the era-matched pool from the pinned reference bundle, verifying every byte."""
    if sha(reference) != REFERENCE_BUNDLE_SHA256:
        raise ValueError('Reference bundle does not match its pinned SHA-256')
    lock, names = None, []
    with tarfile.open(reference, 'r|gz') as tar:
        for member in tar:
            if member.name == f'{BUNDLE}/ubuntu-package-lock.tsv':
                lock = lock_rows(tar.extractfile(member).read().decode())
            elif member.name.startswith(f'{BUNDLE}/apt/pool/') and member.name.endswith('.deb'):
                filename = Path(member.name).name
                with (pool / filename).open('wb') as out:
                    shutil.copyfileobj(tar.extractfile(member), out)
                names.append(filename)
    if lock is None or not names:
        raise ValueError('Reference bundle is missing its APT pool or lock')
    for filename in names:
        name, arch = filename[:-len('.deb')].rsplit('_', 1)
        row = lock.get(name)
        if not row or row[0] != arch or sha(pool / filename) != row[2]:
            raise ValueError(f'Reference pool file does not match its lock: {filename}')


def unpack_reference_sources(reference, sources, source_set):
    """Keep only the reference sources that still correspond to shipped binaries."""
    if sha(reference) != REFERENCE_SOURCE_SHA256:
        raise ValueError('Reference source archive does not match its pinned SHA-256')
    kept = set()
    with tarfile.open(reference) as tar:
        for member in tar:
            if not member.isfile() or not member.name.endswith(('.dsc', '.tar.xz', '.tar.gz', '.tar.bz2', '.diff.gz')):
                continue
            raw = tar.extractfile(member).read()
            if member.name.endswith('.dsc'):
                text = raw.decode()
                # Archive .dsc files are PGP clearsigned; the parser must see the
                # real control block past the armor, not stop at its blank line.
                if text.startswith('-----BEGIN PGP SIGNED MESSAGE-----'):
                    text = text.split('\n\n', 1)[1]
                control = Parser().parsestr(text)
                entry = (control['Source'], control['Version'])
                if not all(entry):
                    raise ValueError(f'Unparseable reference source control: {member.name}')
                if entry not in source_set:
                    continue
                kept.add(entry)
            (sources / Path(member.name).name).write_bytes(raw)
    return kept


def family_zone(roots, controls):
    """Undirected same-version Depends edges: Debian binary families (glib, dbus, python)."""
    edges = {name: set() for name in controls}
    for name, (version, control) in controls.items():
        for field in ('Depends', 'Pre-Depends'):
            for item in control.get(field, '').split(','):
                for piece in (part.strip() for part in item.split('|')):
                    match = re.fullmatch(r'([a-z0-9.+-]+) \(= ([^ )]+)\)', piece)
                    if match and match.group(2) == version and match.group(1) in edges:
                        edges[name].add(match.group(1))
                        edges[match.group(1)].add(name)
    zone, stack = set(), list(roots)
    while stack:
        name = stack.pop()
        if name in zone or name not in edges:
            continue
        zone.add(name)
        stack.extend(edges[name])
    return zone


def apt_bundle(work, bundle, sources, reference_bundle, reference_source):
    repo = bundle / 'apt'
    pool = repo / 'pool'
    pool.mkdir(parents=True)
    print('Unpacking the pinned reference APT pool…', flush=True)
    unpack_reference_pool(reference_bundle, pool)
    # Compatibility families resolve together at their signed current candidates so
    # the GA replay can realign the dated fixture's cohorts. They are never
    # unconditional install goals on the VPS and stay out of the add-on's frozen plan.
    missing = [goal for goal in package_goals('ubuntu-packages.txt') + package_goals('ubuntu-compat-packages.txt')
               if not any(pool.glob(f'{goal}_*.deb'))]
    if missing:
        apt = work / 'apt-build'
        print(f'Fetching {len(missing)} signed Noble candidates beyond the reference pool…', flush=True)
        env = apt_environment(apt)
        # An empty dpkg status avoids accidentally relying on anything installed on CI (including dev libraries).
        run('apt-get', '-qy', '--download-only', '--no-remove', 'install', *missing, env=env)
        controls = {}
        for archive in sorted((apt / 'archives').glob('*.deb')):
            control = Parser().parsestr(run('dpkg-deb', '-f', archive, text=True, capture_output=True).rstrip())
            controls[control['Package']] = (control['Version'], control, archive)
        # Only the families move to their coherent snapshot. Everything else keeps the
        # reviewed era bytes: base packages must not drift or the reference sources
        # stop corresponding to the shipped binaries.
        zone = family_zone(missing, {name: (version, control) for name, (version, control, _) in controls.items()})
        for name, (version, control, archive) in controls.items():
            filename = f'{name}_{control["Architecture"]}.deb'
            current = pool / filename
            if current.exists() and name not in zone:
                archive.unlink()
                continue
            if current.exists():
                existing = run('dpkg-deb', '-f', current, '-Version', text=True, capture_output=True).strip()
                if sp.run(['dpkg', '--compare-versions', version, 'gt', existing]).returncode:
                    current.unlink()
                else:
                    archive.unlink()
                    continue
            archive.rename(current)
    index, rows, source_set = [], [], set()
    for path in sorted(pool.glob('*.deb')):
        fields = run('dpkg-deb', '-f', path, text=True, capture_output=True).rstrip()
        control = Parser().parsestr(fields)
        name, arch, version = (control[x] for x in ('Package', 'Architecture', 'Version'))
        if arch not in ('all', 'amd64') or not name or not version:
            raise ValueError('Unexpected Ubuntu package architecture or name')
        digest = sha(path)
        index.append(fields + f'\nFilename: ./pool/{path.name}\nSize: {path.stat().st_size}\nSHA256: {digest}\n')
        source = control.get('Source', name)
        match = re.fullmatch(r'([a-z0-9.+-]+)(?: \(([^ )]+)\))?', source)
        if not match:
            raise ValueError(f'Unexpected source control field: {name}')
        source_pkg, source_ver = match[1], match[2] or version
        source_set.add((source_pkg, source_ver))
        for field in ('Built-Using', 'Static-Built-Using'):
            source_set.update(re.findall(r'([a-z0-9.+-]+) \(= ([^ )]+)\)', control.get(field, '')))
        rows.append((name, arch, version, digest, source_pkg, source_ver))
    if not index or not set(package_goals('ubuntu-packages.txt')) <= {row[0] for row in rows}:
        raise ValueError('APT pool does not cover all runtime goals')
    (repo / 'Packages').write_text('\n'.join(index))
    (bundle / 'ubuntu-package-lock.tsv').write_text(LOCK_HEADER
                                                    + ''.join('\t'.join(row) + '\n' for row in sorted(rows)))
    sources.mkdir()
    (sources / 'ubuntu-package-lock.tsv').write_bytes((bundle / 'ubuntu-package-lock.tsv').read_bytes())
    (sources / 'README.txt').write_text('Corresponding Ubuntu archive source packages (.dsc and referenced tar files).\n'
                                       'Not needed for VPS installation. See ubuntu-package-lock.tsv and the signed Ubuntu archive.\n')
    print('Unpacking the pinned reference Ubuntu sources…', flush=True)
    kept = unpack_reference_sources(reference_source, sources, source_set)
    outstanding = sorted(source_set - kept)
    if outstanding:
        print(f'Outstanding reference sources ({len(outstanding)}): '
              + ', '.join(f'{p}={v}' for p, v in outstanding), flush=True)
        env = apt_environment(work / 'apt-source')
        print(f'Fetching matching source for {len(outstanding)} extended Ubuntu binaries…', flush=True)
        run('apt-get', '-q', '--download-only', '--only-source', 'source',
            *(f'{p}={v}' for p, v in outstanding), env=env, cwd=sources)
    if len(list(sources.glob('*.dsc'))) != len(source_set):
        raise ValueError('Corresponding Ubuntu source download is incomplete')
    (sources / 'SHA256SUMS').write_text(checksums(sources.iterdir(), sources))
    print(f'Ubuntu dependency inventory: {len(rows)} binaries, {len(source_set)} source packages.', flush=True)
    return len(rows)


def tar(root, folder, destination, gzip):
    command = ['tar', '--sort=name', '--mtime=@0', '--owner=0', '--group=0', '--numeric-owner',
               '-C', str(root), '-cf', str(destination) if not gzip else '-', folder]
    if not gzip:
        run(*command)
    else:
        with destination.open('xb') as out, sp.Popen(command, stdout=sp.PIPE) as archive:
            try:
                run('gzip', '-n', '-3', stdin=archive.stdout, stdout=out)
            finally:
                archive.stdout.close()
            if archive.wait():
                raise ValueError('tar failed')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('output_dir', type=Path)
    parser.add_argument('--reference-bundle', type=Path, required=True,
                        help='the pinned v1.2.0 offline bundle (the supported live floor)')
    parser.add_argument('--reference-source', type=Path, required=True,
                        help='the pinned v1.2.0 corresponding Ubuntu source archive')
    args = parser.parse_args()
    if sys.version_info[:2] != (3, 12) or run('dpkg', '--print-architecture', text=True, capture_output=True).strip() != 'amd64' \
            or not re.search(r'^ID=ubuntu\n', Path('/etc/os-release').read_text(), re.M):
        parser.error('The builder must run on Ubuntu 24.04 amd64 with Python 3.12 + pip.')
    out = args.output_dir.resolve()
    out.mkdir(parents=True, exist_ok=True)
    if list(out.iterdir()):
        parser.error('Use a new output directory.')
    with tempfile.TemporaryDirectory(prefix='baci-offline-build-') as temp:
        root = Path(temp)
        bundle = root / BUNDLE
        bundle.mkdir()
        for name in ('install.sh', 'apt-local.sh', 'setup.py', 'compact-renderer.py', 'compact-ffmpeg.py', 'requirements.lock', 'ubuntu-packages.txt', 'ubuntu-compat-packages.txt', 'THIRD-PARTY.md'):
            shutil.copyfile(OFFLINE / name, bundle / name)
        shutil.copyfile(OFFLINE / 'START-HERE-fa.md', bundle / 'START-HERE-fa.md')
        shutil.copyfile(ROOT / 'server/install.py', bundle / 'vps_media.py')
        shutil.copyfile(ROOT / 'server/admission.py', bundle / 'admission.py')
        shutil.copyfile(ROOT / 'server/metrics.py', bundle / 'metrics.py')
        print('Fetching pinned application binaries, headless browser and hashed wheels…', flush=True)
        origins = non_deb(bundle)
        print('Resolving the signed Ubuntu binary and corresponding source closure…', flush=True)
        source_folder = root / f'{NAME}-ubuntu-source'
        count = apt_bundle(root, bundle, source_folder, args.reference_bundle, args.reference_source)
        site = ROOT / 'artifacts' / SITE
        shutil.copyfile(site, bundle / SITE)
        shutil.copyfile(site, out / SITE)
        (bundle / 'BUILD.json').write_text(json.dumps({'version': setup.VERSION, 'ubuntu': '24.04', 'arch': 'amd64',
            'git': run('git', 'rev-parse', 'HEAD', cwd=ROOT, text=True, capture_output=True).strip(),
            'tls_modes': ['auto', 'files'], 'minimum_visible_ram_kib': setup.MIN_RAM_KIB,
            'install_profiles': list(setup.PROFILES), 'recording_by_default': True,
            'school_recorder_user_agent': 'Baci-Classroom-Recorder/' + setup.RECORDER_RELEASE,
            'full_visible_ram_kib': setup.FULL_RAM_KIB,
            'compact_visible_ram_kib': setup.COMPACT_RAM_KIB, 'compact_swap_kib': setup.COMPACT_SWAP_KIB,
            'compact_no_swap_visible_ram_kib': setup.COMPACT_NOSWAP_RAM_KIB,
            'deb_count': count, 'apt_origin': f'reference:{REFERENCE_BUNDLE_SHA256[:12]} + signed archive compatibility candidates',
            'pinned_payload_sha256': setup.PAYLOAD, 'payload_origins': origins},
            indent=2, sort_keys=True) + '\n')
        (bundle / 'SHA256SUMS').write_text(checksums((p for p in bundle.rglob('*') if p.is_file()), bundle))
        tar(root, BUNDLE, out / f'{NAME}.tar.gz', gzip=True)
        tar(root, source_folder.name, out / f'{NAME}-ubuntu-source.tar', gzip=False)
        (out / f'{NAME}-SHA256SUMS.txt').write_text(checksums(out.iterdir(), out))
        print((out / f'{NAME}-SHA256SUMS.txt').read_text(), end='')
        print('Build complete; do not publish before the isolated Ubuntu rehearsals of both TLS modes.')


if __name__ == '__main__':
    main()
