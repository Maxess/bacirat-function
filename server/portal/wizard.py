"""Read-only checks for the dedicated installer. Never log a key or snapshot."""
import hashlib, hmac, http.client, ipaddress, json, secrets, socket, ssl, sys, time
from urllib.parse import urlsplit


def addresses(host):
    return {r[4][0] for r in socket.getaddrinfo(host, 443, type=socket.SOCK_STREAM)}


def dns(host, ip):
    if not ipaddress.IPv4Address(ip).is_global or addresses(host) != {ip}:
        raise SystemExit(f'{host}: فقط یک رکورد A مستقیم به {ip} لازم است؛ پروکسی و AAAA را بررسی کنید.')


def bridge(url, key):
    u = urlsplit(url)
    if u.scheme != 'https' or not u.hostname:
        raise ValueError()
    nonce = secrets.token_hex(24)
    body = json.dumps(dict(action='snapshot', nonce=nonce, at=int(time.time()), data=[])).encode()
    def sign(data):
        return hmac.new(key, data, hashlib.sha256).hexdigest()
    conn = http.client.HTTPSConnection(u.hostname, timeout=45)
    try:
        conn.request('POST', u.path, body, {'Content-Type':'application/json','X-Baci':sign(body)})
        res = conn.getresponse()
        if res.status != 200:
            hint = {403:'مجوز همگام‌سازی، کلید، ساعت و فایروال هاست را بررسی کنید.',
                    404:'افزونه کلاس را نصب و فعال کنید و مسیر پل را بررسی کنید.',
                    422:'حساب مدیرکل فعال با رمز معتبر و شناسه‌های کاربران را بررسی کنید.',
                    503:'گزارش خطای افزونه و بانک اطلاعاتی هاست را بررسی کنید.'}
            raise SystemExit(f'HTTP {res.status}: '+hint.get(res.status,'نشانی نهایی سایت و دسترسی هاست را بررسی کنید.'))
        data = json.loads(res.read(64*1024*1024))
        if not hmac.compare_digest(sign((nonce+data['body']).encode()),data['mac']):
            raise SystemExit('امضای پاسخ مدرسه معتبر نیست.')
    finally:
        conn.close()


if __name__ == '__main__':
    try:
        if sys.argv[1]=='ip':
            ips=addresses(sys.argv[2])
            if len(ips)==1:
                print(ipaddress.IPv4Address(ips.pop()))
        else:
            _, _, portal, media, ip, url=sys.argv
            for host in (portal,media):
                dns(host,ip)
            bridge(url,sys.stdin.buffer.readline().strip())
            print('آدرس‌ها و پاسخ امضاشده مدرسه تأیید شد.')
    except socket.gaierror:
        sys.exit('نام دامنه با DNS سرور پیدا نشد. رکوردها و دسترسی DNS را بررسی کنید.')
    except ssl.SSLError:
        sys.exit('گواهی HTTPS سایت مدرسه معتبر نیست یا ارتباط امن برقرار نشد.')
    except (OSError,http.client.HTTPException):
        sys.exit('ارتباط با سایت مدرسه برقرار نشد یا مهلت پاسخ تمام شد.')
    except (ValueError,TypeError,KeyError):
        sys.exit('آدرس IP یا پاسخ پل مدرسه معتبر نیست.')
