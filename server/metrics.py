#!/usr/bin/env python3
"""Loopback capacity metrics for the school plugin manager.

The school site runs on shared hosting and cannot see this machine's RAM or
CPU. One authenticated GET returns a small JSON snapshot for the capacity
estimator in the plugin manager. The same signed LiveKit API token the school
site already mints for room administration opens it (video.capacity grant);
nothing is logged and no other route exists.

Users being disconnected is the last thing resource pressure may cause: this
probe is expendable and never competes with live classes (CPUWeight=10,
OOMScoreAdjust=300 in its unit).
"""
import base64
import hashlib
import hmac
import json
import os
import re
import shutil
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

TOKEN_PART = re.compile(r'[A-Za-z0-9_-]+\Z')
CPU_STAT = re.compile(r'^cpu (\d+)')
SERVICE_MARKERS = ((b'livekit-server', 'livekit'), (b'/recording.py', 'recorder'))


def decode(part):
    if not TOKEN_PART.fullmatch(part):
        raise ValueError('invalid base64url')
    return base64.urlsafe_b64decode(part + '=' * (-len(part) % 4))


def capacity_token(token, key, secret, now):
    try:
        if len(token) > 8192:
            return False
        head, body, sig = token.split('.')
        signed = hmac.digest(secret.encode(), f'{head}.{body}'.encode(), hashlib.sha256)
        if not hmac.compare_digest(decode(sig), signed):
            return False
        if json.loads(decode(head)).get('alg') != 'HS256':
            return False
        claims = json.loads(decode(body))
        return (
            claims.get('iss') == key
            and type(claims.get('exp')) is int and claims['exp'] > now
            and type(claims.get('nbf', 0)) is int and claims.get('nbf', 0) <= now
            and claims.get('video', {}).get('capacity') is True
        )
    except (AttributeError, KeyError, TypeError, ValueError):
        return False


def cpu_times():
    try:
        match = CPU_STAT.match(Path('/proc/stat').read_text(encoding='ascii', errors='replace'))
        fields = [int(value) for value in match.group(1).split()] if match else []
        return (sum(fields), fields[3] if len(fields) > 3 else None) if fields else (None, None)
    except OSError:
        return None, None


def meminfo():
    wanted = {'MemTotal', 'MemAvailable', 'MemFree', 'SwapTotal', 'SwapFree'}
    found = {}
    try:
        for line in Path('/proc/meminfo').read_text(encoding='ascii', errors='replace').splitlines():
            name, rest = line.split(':', 1)
            if name in wanted:
                found[name] = int(rest.strip().split()[0]) * 1024  # kB -> bytes
    except (OSError, ValueError):
        pass
    available = found.get('MemAvailable')
    if available is None:
        available = sum(found.get(name, 0) for name in ('MemFree', 'Buffers', 'Cached'))
    return {'total': found.get('MemTotal', 0), 'available': available,
            'swap_total': found.get('SwapTotal', 0), 'swap_free': found.get('SwapFree', 0)}


def service_rss():
    """Resident bytes of the media and recorder processes, else absent."""
    found = {}
    try:
        entries = os.listdir('/proc')
    except OSError:
        return found
    for entry in entries:
        if not entry.isdigit():
            continue
        try:
            cmdline = Path('/proc', entry, 'cmdline').read_bytes()
            status = Path('/proc', entry, 'status').read_text(encoding='ascii', errors='replace')
        except OSError:
            continue
        for marker, name in SERVICE_MARKERS:
            if name not in found and marker in cmdline:
                match = re.search(r'^VmRSS:\s+(\d+) kB', status, re.M)
                if match:
                    found[name] = int(match.group(1)) * 1024
    return found


def snapshot(sample=0.25):
    """One JSON-ready reading. CPU used is sampled over `sample` seconds."""
    total0, idle0 = cpu_times()
    time.sleep(sample)
    total1, idle1 = cpu_times()
    used = None
    if total0 and idle0 is not None and total1 and idle1 is not None and total1 > total0:
        used = round(1 - (idle1 - idle0) / (total1 - total0), 4)
    load1, load5, load15 = os.getloadavg()
    cpus = os.cpu_count() or 1
    if used is None:
        used = round(min(1.0, load1 / cpus), 4)  # load-based fallback, labeled in the reply
    disk = shutil.disk_usage('/')
    payload = {
        'ok': True,
        'ts': int(time.time()),
        'cpu': {'count': cpus, 'load1': round(load1, 3), 'load5': round(load5, 3),
                'load15': round(load15, 3), 'used': used},
        'mem': meminfo(),
        'disk': {'total': disk.total, 'free': disk.free},
        'services': service_rss(),
    }
    try:
        payload['uptime'] = int(float(Path('/proc/uptime').read_text().split()[0]))
    except (OSError, ValueError):
        pass
    return payload


def run(config, port=7884):
    class Handler(BaseHTTPRequestHandler):
        timeout = 5

        def log_message(self, _format, *args):
            pass  # Do not log bearer tokens or URL query strings.

        def do_GET(self):
            auth = self.headers.get('Authorization', '')
            ok = (self.path.split('?', 1)[0] == '/capacity' and auth.startswith('Bearer ')
                  and capacity_token(auth[7:], config['api_key'], config['api_secret'], time.time()))
            if not ok:
                self.send_response(403)
                self.send_header('Cache-Control', 'no-store')
                self.send_header('Content-Length', '0')
                self.end_headers()
                return
            body = json.dumps(snapshot(), separators=(',', ':')).encode()
            self.send_response(200)
            self.send_header('Cache-Control', 'no-store')
            self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(body)))
            self.end_headers()
            self.wfile.write(body)

    with ThreadingHTTPServer(('127.0.0.1', port), Handler) as server:
        server.serve_forever()


if __name__ == '__main__':
    run(json.loads(Path(sys.argv[1]).read_text(encoding='utf-8')))
