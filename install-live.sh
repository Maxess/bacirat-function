#!/usr/bin/env bash
# Stage the private engine only. No public route or live classroom switch.
set -Eeuo pipefail
umask 077
[[ $EUID == 0 && $(uname -m) == x86_64 && -f /etc/baci/full-install ]] || { echo 'نیاز به نصب کامل پرتال روی لینوکس x86_64 و sudo'; exit 1; }
base=/opt/baci-portal
unit=/etc/systemd/system/baci-live.service
bin=/usr/local/libexec/baci-live
envfile=/etc/baci/live-pilot.env
marker=/etc/baci/live-staged
sock=/run/baci-live/control.sock
legacy=14cec5ef23b452b33d850246b8e774c238bde8c739702257fbbcf4bdaf51cad3
legacy2=8f12a88f7fc3c644d28718f0e9399a6487443d6a8f4c999531003597d35ca680
legacy3=ceb19a6109aca0d24da9252ebc283dd58b82a81ee6d02f4531f1951b94c20713
legacy4=97e7a395d8661cb64a87f87d36a00c082ba7c2cc3f30b242986ecfe9fbf9a496
previous=b91b08d8b10dd65ea9bbef631eab8558e57053de68dc972bee17bfdd003a591e
previous_rev=94065f29b0b8ef0359322c21cf954013f22f8dcb
sha=6b0b26ca29a574704865fed59ce798789a7b4b801359879cb616db5246dc8ee5
latest=$sha
rev=b421befce1df3de84a8636661d353bbac6cea141
if [[ ${1:-} == --rollback ]]; then
  [[ $# == 1 && -f $marker && $(cat "$marker") == "$latest" ]] || exit 2
  sha=$previous; rev=$previous_rev; shift
fi
archive=livecore-pilot-linux-amd64.tar.gz
exec 9>/run/baci-install.lock
flock -n 9 || { echo 'نصب دیگری در حال اجراست'; exit 1; }
work=$(mktemp -d)
changed=0
cleanup(){
  rc=$?; set +e
  if ((changed==2)); then
    systemctl stop baci-live.service
    install -m755 "$work/old-bin" "$bin" && install -m644 "$work/old-unit" "$unit" && cp "$work/old-marker" "$marker" && systemctl daemon-reload && systemctl start baci-live.service || echo 'LIVE: RESTORE FAILED' >&2
  elif ((changed)); then
    echo 'LIVE: نصب کامل نشد؛ بازگردانی سرویس جدید' >&2
    systemctl disable --now baci-live.service
    rm -f "$unit" "$bin" "$envfile" "$marker"
    systemctl daemon-reload
  fi
  rm -rf "$work"; exit "$rc"
}
trap cleanup EXIT
trap 'exit 1' INT TERM
[[ ! -e /etc/baci/live-pilot-class && ! -e $base/server/portal/live-adapter.php ]] || { echo 'نسخه آزمایشگاهی فعال است'; exit 1; }
origin=$(runuser -u www-data -- php -r '
require "/opt/baci-portal/server/portal/bootstrap.php";
if ($s->rows("active",1)) {fwrite(STDERR,"ابتدا کلاس‌ها را ببندید.\n");exit(1);}
foreach(cl_rec_pending($s) as $j) if (($j["flight"]["until"]??0)>time()) {fwrite(STDERR,"ارسال فیلم در جریان است.\n");exit(1);}
echo $config["site_origin"];')
[[ $origin =~ ^https://[A-Za-z0-9.-]+$ && $origin == https://$(awk 'NR==1{print $1}' /etc/baci/portal.caddy) ]] || { echo 'LIVE: ORIGIN'; exit 1; }
if [[ -f $marker ]]; then
  installed=$(cat "$marker")
  [[ $installed == "$latest" || $installed == "$previous" || $installed == "$legacy" || $installed == "$legacy2" || $installed == "$legacy3" || $installed == "$legacy4" ]] || exit 1
  if [[ ${1:-} == --remove ]]; then
    systemctl disable --now baci-live.service
    rm -f "$unit" "$bin" "$envfile" "$marker"
    systemctl daemon-reload; echo 'LIVE: REMOVED'; exit 0
  fi
else
  for p in "$unit" "$bin" "$envfile" "$sock"; do
    [[ ! -e $p && ! -L $p ]] || { echo "LIVE: conflict $p"; exit 1; }
  done
  if systemctl cat baci-live.service &>/dev/null; then exit 1; fi
fi
[[ $# == 0 ]] || exit 2
if [[ $sha == "$latest" && -f $(dirname "$0")/artifacts/$archive ]]; then
  cp "$(dirname "$0")/artifacts/$archive" "$work/package"
else
  curl -fsSL --retry 3 --max-time 180 "https://raw.githubusercontent.com/Maxess/bacirat-function/$rev/artifacts/$archive" -o "$work/package"
fi
echo "$sha  $work/package" | sha256sum -c -
tar -xzf "$work/package" -C "$work" baci-live baci-live.service
printf 'PORTAL_ORIGIN=%s\n' "$origin" > "$work/env"
if [[ ! -f $marker ]]; then
  python3 -c 'import socket; socket.socket().bind(("127.0.0.1",7896))'
  if ! id baci-live &>/dev/null; then
    useradd --system --no-create-home --shell /usr/sbin/nologin baci-live
  fi
  [[ $(id -u baci-live) != 0 && $(getent passwd baci-live | cut -d: -f7) == /usr/sbin/nologin ]] || exit 1
  changed=1
  install -D -m755 "$work/baci-live" "$bin"
  install -m644 "$work/baci-live.service" "$unit"
  install -m600 "$work/env" "$envfile"
  systemctl daemon-reload
  systemctl enable --now baci-live.service
elif [[ $installed != "$sha" ]]; then
  cmp "$work/env" "$envfile"
  cp "$bin" "$work/old-bin"; cp "$unit" "$work/old-unit"; cp "$marker" "$work/old-marker"
  changed=2
  systemctl stop baci-live.service
  install -m755 "$work/baci-live" "$bin"
  install -m644 "$work/baci-live.service" "$unit"
  systemctl daemon-reload
  systemctl start baci-live.service
else
  cmp "$work/baci-live" "$bin"; cmp "$work/baci-live.service" "$unit"; cmp "$work/env" "$envfile"
  systemctl start baci-live.service
fi
for i in {1..50}; do [[ -S $sock ]] && break; sleep .1; done
systemctl is-active --quiet baci-live.service
runuser -u www-data -- python3 -I - "$origin" <<'PY'
import base64, http.client, json, os, socket, sys, time
origin=sys.argv[1]
name='probe:'+os.urandom(10).hex()
claims=dict(Lesson=name,Epoch='check',User='probe',SID='PA_probe',Staff=False,Deadline=int(time.time())+30)
def control(path):
    c=http.client.HTTPConnection('localhost',timeout=4)
    c.sock=socket.socket(socket.AF_UNIX);c.sock.settimeout(4);c.sock.connect('/run/baci-live/control.sock')
    c.request('POST',path,json.dumps(claims));r=c.getresponse();body=r.read();c.close()
    if r.status not in (200,204):raise RuntimeError('control failed')
    return body
with socket.create_connection(('127.0.0.1',7896),4) as s:
    key=base64.b64encode(os.urandom(16)).decode()
    s.sendall(f'GET /live/ws HTTP/1.1\r\nHost: localhost\r\nOrigin: {origin}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: {key}\r\n\r\n'.encode())
    f=s.makefile('rb');r=http.client.HTTPResponse(s);r.begin()
    if r.status!=101:raise RuntimeError('upgrade failed')
    def send(data):
        mask=os.urandom(4)
        s.sendall(bytes([129,128+len(data)])+mask+bytes(x^mask[i%4] for i,x in enumerate(data)))
    def read():
        op,n=f.read(2)
        if op!=129 or n>126:raise RuntimeError('frame')
        return json.loads(f.read(int.from_bytes(f.read(2),'big') if n==126 else n))
    send(control('/ticket'))
    if read()['Snapshot']['Room']['Lesson']!=name:raise RuntimeError('room')
    send(b'{"op":"post","text":"probe"}')
    if read()['Event']['Text']!='probe':raise RuntimeError('echo')
    control('/retire')
print('LIVE: CONTROL / WS / CHAT / RETIRE OK')
PY
printf '%s\n' "$sha" > "$marker"
changed=0
echo 'LIVE: STAGED (private only)'
