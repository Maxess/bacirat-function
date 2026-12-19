"""Bounded, non-redirecting TLS for the school API and the existing bot APIs."""
import http.client
import json
import re
import secrets
import socket
import ssl
import time
import sys
from urllib.parse import urlsplit

HOST = re.compile(r'(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\Z', re.I)
PART_LIMIT = 45_000_000
# Decimal bytes. Rubika uses the existing conservative local ceiling until
# the provider's bot-specific maximum can be independently verified.
BOT_CEILINGS = {'bale': 50_000_000, 'rubika': 45_000_000}

def movie_limit(provider, default=PART_LIMIT):
    return BOT_CEILINGS[provider]*95//100 if provider in BOT_CEILINGS else default
CONTEXT = ssl.create_default_context()


class ProtocolError(Exception):
    def __init__(self, status=0, reason="protocol"):
        super().__init__('service request not confirmed')
        self.status = status
        self.reason = reason


def safe_url(url):
    if not isinstance(url, str) or len(url) > 2048 or re.search(r'[\s\\\x00-\x1f\x7f]', url):
        raise ProtocolError()
    try:
        parts = urlsplit(url)
        if (parts.scheme != 'https' or not HOST.fullmatch(parts.hostname or '') or parts.netloc.lower() != parts.hostname
                or parts.fragment or not parts.path.startswith('/')):
            raise ProtocolError()
        return parts
    except ValueError:
        raise ProtocolError() from None


def bot_connect(address, timeout, source_address=None):
    """Prefer the tested IPv4 route. Only switch peers before TLS/HTTP."""
    deadline = time.monotonic() + timeout
    peers = socket.getaddrinfo(*address, type=socket.SOCK_STREAM)
    peers.sort(key=lambda peer: peer[0] != socket.AF_INET)
    for index, (family, kind, proto, _, endpoint) in enumerate(peers):
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            break
        sock = socket.socket(family, kind, proto)
        try:
            sock.settimeout(min(4, remaining) if index+1 < len(peers) else remaining)
            if source_address:
                sock.bind(source_address)
            sock.connect(endpoint)
            sock.settimeout(timeout)
            return sock
        except OSError:
            sock.close()
            if index+1 == len(peers):
                raise
    raise TimeoutError()


def post(url, headers, body, *, limit, seconds):
    parts = safe_url(url)
    path = parts.path + ('?' + parts.query if parts.query else '')
    start = time.monotonic()
    deadline = start + seconds
    sent = 0
    media = headers.get('Content-Type','').startswith('multipart/form-data')
    conn = http.client.HTTPSConnection(parts.hostname, context=CONTEXT, timeout=min(15 if media else 6, seconds))

    if parts.hostname in ('tapi.bale.ai', 'botapi.rubika.ir') or (media and parts.hostname.endswith(('.rubika.ir', '.iranlms.ir'))):
        conn._create_connection = bot_connect

    def bound(wait=12):
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise ProtocolError(reason=stage+'-deadline')
        if conn.sock is not None:
            conn.sock.settimeout(min(wait, remaining))

    try:
        stage='connect'
        conn.connect()
        stage='upload'
        bound()
        conn.putrequest('POST', path, skip_accept_encoding=True)
        for name, value in headers.items():
            conn.putheader(name, value)
        conn.endheaders()
        for chunk in body:
            bound(60 if media else 12)
            conn.send(chunk)
            sent += len(chunk)
        stage='response'
        bound(90 if media else 60)
        res = conn.getresponse()
        stage='read'
        raw = bytearray()
        while len(raw) <= limit:
            bound(45 if media else 12)
            data = res.read1(min(65536, limit + 1 - len(raw)))
            if not data:
                if res.length not in (0, None):  # read1() can return an early EOF with Content-Length remaining.
                    raise ProtocolError()
                return res.status, {k.lower(): v for k, v in res.getheaders()}, bytes(raw)
            raw.extend(data)
        raise ProtocolError()
    except (OSError, http.client.HTTPException, ValueError) as exc:
        print('Transport failure:',stage,type(exc).__name__,'bytes_sent',sent,'elapsed',round(time.monotonic()-start,1),file=sys.stderr)
        raise ProtocolError(reason=stage+'-'+type(exc).__name__) from None
    finally:
        conn.close()


def json_body(raw):
    try:
        data = json.loads(raw)
        return data if isinstance(data, dict) else {}
    except (ValueError, RecursionError):
        return {}


def json_post(url, data, headers=None, *, limit=131072, seconds=12):
    if safe_url(url).hostname == 'botapi.rubika.ir' and seconds == 12:
        seconds = 60
    body = json.dumps(data, ensure_ascii=False).encode()
    return post(url, {'Content-Type': 'application/json', 'Content-Length': str(len(body)), **(headers or {})},
                [body], limit=limit, seconds=seconds)


class School:
    def __init__(self, site, secret, worker, protocol=2):
        origin = safe_url(site + '/')
        if origin.query or not re.fullmatch(r'(?:/[A-Za-z0-9_-][A-Za-z0-9_.-]{0,63})*/', origin.path):
            raise ProtocolError()
        self.url = site + '/plugins/school-plugins.php?plugin=school-classroom&route=recording'
        # Identify the machine client: some school hosts reject requests without User-Agent.
        self.headers = {'Authorization': 'Bearer ' + secret, 'User-Agent': 'Baci-Classroom-Recorder/0.4.23'}
        self.worker, self.protocol = worker, protocol

    def __call__(self, action, job=None, **data):
        code, _, body = json_post(self.url, self.payload(action, job, data), self.headers, limit=1024 * 1024,
                                  seconds=18 if action == 'claim' else 7)
        obj = json_body(body)
        if code != 200 or obj.get('ok') is not True:
            raise ProtocolError(code)
        return obj

    def payload(self, action, job, data):
        return {'action': action, 'protocol': self.protocol, 'worker': self.worker, 'id': job, **data}

    def document(self, job, room, doc, byte_range):
        headers = self.headers.copy()
        if byte_range and len(byte_range) <= 192 and re.fullmatch(r'bytes=(?:[0-9]+-[0-9]+,){0,15}[0-9]+-[0-9]+', byte_range):
            headers['Range'] = byte_range
        return json_post(self.url, self.payload('document', job, {'room': room, 'doc': doc}), headers,
                         limit=17 * 1024 * 1024, seconds=15)


def multipart(url, fields, key, file):
    limit = movie_limit('bale') if safe_url(url).hostname == 'tapi.bale.ai' else PART_LIMIT
    if file.is_symlink() or not file.is_file() or not 0 < (size := file.stat().st_size) <= limit:
        raise ProtocolError()
    boundary = 'baci-' + secrets.token_hex(24)
    head = b''.join((f'--{boundary}\r\nContent-Disposition: form-data; name="{k}"\r\n\r\n{v}\r\n').encode()
                    for k, v in fields.items())
    mime = 'application/octet-stream' if key == 'file' else 'video/mp4'
    head += (f'--{boundary}\r\nContent-Disposition: form-data; name="{key}"; filename="lesson.mp4"\r\n'
             f'Content-Type: {mime}\r\n\r\n').encode()
    tail = f'\r\n--{boundary}--\r\n'.encode()
    with file.open('rb') as fp:
        def chunks():
            yield head
            yield from iter(lambda: fp.read(65536), b'')
            yield tail

        return post(url, {'User-Agent':'Baci-Recorder/1.0','Connection':'close','Content-Type': 'multipart/form-data; boundary=' + boundary,
                          'Content-Length': str(len(head) + size + len(tail))}, chunks(), limit=131072, seconds=240)


def identifier(value):
    return str(value) if type(value) in (int, str) else ''


def send_video(permit, path, *, post_json=json_post, upload=multipart):
    """Return (result, message_id). Never retry a possibly accepted group POST."""
    provider, chat, prefix, caption = (permit[k] for k in ('provider', 'chat', 'prefix', 'caption'))
    try:
        parts = safe_url(prefix)
        if provider not in ('bale', 'rubika', 'telegram') or parts.query or not prefix.endswith('/'):
            return 'rejected', ''
        if provider == 'bale' and parts.hostname != 'tapi.bale.ai' or provider == 'rubika' and parts.hostname != 'botapi.rubika.ir':
            return 'rejected', ''
    except ProtocolError:
        return 'rejected', ''
    if provider == 'rubika':
        permit['_diagnostic']='requestSendFile'
        # requestSendFile and the upload stage cannot post a message to a group.
        try:
            status, _, raw = post_json(prefix + 'requestSendFile', {'type': 'File' if permit.get('document') is True else 'Video'})
            permit['_diagnostic'] += ':HTTP-' + str(status)
            obj = json_body(raw)
            if status != 200 or obj.get('status') != 'OK' or not isinstance(obj.get('data'), dict):
                return ('retry' if status == 429 or status >= 500 else 'rejected'), ''
            url = obj['data'].get('upload_url')
            host = safe_url(url).hostname
            if not (host.endswith(('.rubika.ir', '.iranlms.ir')) or host in ('rubika.ir', 'iranlms.ir')):
                return 'rejected', ''
            permit['_diagnostic']='upload'
            status, _, raw = upload(url, {}, 'file', path)
            permit['_diagnostic'] += ':HTTP-' + str(status)
            obj = json_body(raw)
            data = obj.get('data', obj)
            file_id = identifier(data.get('file_id', data.get('fileId'))) if isinstance(data, dict) else ''
            if not 200 <= status < 300 or obj.get('status', 'OK') != 'OK' or not re.fullmatch(r'[A-Za-z0-9_\-]{1,256}', file_id):
                return ('retry' if status == 429 or status >= 500 else 'rejected'), ''
        except ProtocolError as exc:
            permit['_diagnostic']+=':'+exc.reason
            return 'retry', ''
    document=permit.get('document') is True and provider!='rubika'
    method='sendFile' if provider=='rubika' else 'sendDocument' if document else 'sendVideo'
    permit['_diagnostic']=method
    try:
        if provider == 'rubika':
            status, _, raw = post_json(prefix + 'sendFile', {'chat_id': chat, 'file_id': file_id, 'text': caption})
        elif document:
            status, _, raw = upload(prefix+'sendDocument', {'chat_id':chat,'caption':caption}, 'document', path)
        else:
            fields = {'chat_id': chat, 'caption': caption}
            if provider == 'telegram':
                fields['supports_streaming'] = 'true'
            status, _, raw = upload(prefix + 'sendVideo', fields, 'video', path)
    except ProtocolError as exc:
        permit['_diagnostic']=method+':'+exc.reason
        print('Film: no confirmed response',provider,file=sys.stderr)
        return 'uncertain', ''
    obj = json_body(raw)
    permit['_diagnostic']=method+':HTTP-'+str(status)
    rubika = provider == 'rubika'
    info = obj.get('data') if rubika and obj.get('status') == 'OK' else obj.get('result') if not rubika and obj.get('ok') is True else None
    if 200 <= status < 300 and isinstance(info, dict):
        receipt = identifier(info.get('message_id'))
        dest = info.get('chat_id') if rubika else info.get('chat', {}).get('id') if isinstance(info.get('chat'), dict) else None
        if re.fullmatch(r'[A-Za-z0-9_-]{1,96}', receipt) and (dest is None or identifier(dest) == chat):
            return 'accepted', receipt
    denied = obj.get('ok') is False if not rubika else obj.get('status') in ('ERROR', 'FAILED', 'INVALID_INPUT')
    if denied and status == 429:
        return 'retry', ''
    if denied and (status == 200 or status in (400, 401, 403, 404, 413)):
        return 'rejected', ''
    permit['_diagnostic']+=':no-json' if not obj else ':missing-or-mismatched-receipt'
    print('Film: unverified receipt',provider,'HTTP',status,'json',bool(obj),file=sys.stderr)
    return 'uncertain', ''
