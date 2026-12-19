#!/usr/bin/env bash
# Explicit, maintenance-window pilot switch on an isolated full-install clone.
# Never changes the DB schema, user sessions, bot credentials or LiveKit.
set -Eeuo pipefail
cd "$(dirname "$0")/../../.."
umask 077
trap 'echo "PION: cutover failed at line $LINENO" >&2' ERR
[[ $EUID == 0 && -f /etc/baci/full-install && -f /etc/baci/isolated-pion-test ]] || exit 2
exec 9>/run/baci-install.lock
flock -n 9 || exit 1
base=/opt/baci-portal
state=/etc/baci/pion-swap
route=/etc/baci/portal.caddy
edge=/etc/school-classroom/Caddyfile
swap(){ python3 -I server/livecore/scripts/portal_swap.py swap; }
check(){
  runuser -u www-data -- php -r '
    require "/opt/baci-portal/server/portal/bootstrap.php";
    foreach(["active","pion_active","pion_pending","pion_movies"] as $bucket) if ($s->rows($bucket,1)) exit(1);
    foreach(cl_rec_pending($s) as $j) if (($j["flight"]["until"]??0)>time()) exit(1);'
}
reload(){
  runuser -u school-classroom-tls -- env XDG_DATA_HOME=/var/lib/school-classroom-https /opt/school-classroom/caddy validate --config "$edge" --adapter caddyfile
  systemctl restart school-classroom-https.service
  systemctl reload php8.3-fpm
}
disable_sync(){
  if [[ -f $state/school ]]; then rm -f /etc/cron.d/baci-pion-school; fi
}
disable_network(){
  [[ -f $state/network ]] || return 0
  rm -f /etc/systemd/system/baci-live.service.d/80-pion-test.conf /etc/baci/pion-network.json
  systemctl daemon-reload
  systemctl restart baci-live.service
}
disable_movies(){
  [[ -f $state/movies ]] || return 0
  systemctl disable --now baci-movies.timer
  rm -f /etc/systemd/system/baci-movies.{service,timer} /etc/systemd/system/baci-live.service.d/90-movies.conf /etc/baci/live-movies.json
  systemctl daemon-reload
  systemctl restart baci-live.service
}
check
if [[ ${1:-} == --rollback ]]; then
  [[ -f $state/active && -f $base/server/portal/live-adapter.php ]]
  if systemctl is-active --quiet baci-movies.service; then exit 1; fi
  disable_sync
  disable_movies
  disable_network
  swap
  cp -p "$state/portal.caddy" "$route"
  rm -f /etc/baci/{live-pilot-class,pion-lab.json}
  reload
  mv "$state/active" "$state/restored"
  echo 'RESTORED: preserve the swap tree and configuration backups until review'; exit
fi
[[ ${1:-} == --activate && ( ${2:-} == all || ${2:-} =~ ^[1-9][0-9]*(,[1-9][0-9]*)*$ ) && ( $# == 2 || ( $# == 3 && $3 == --movies ) ) ]]
[[ ! -e $state && ! -e $base.pion-swap && ! -e /etc/baci/live-pilot-class && ! -e /etc/baci/pion-lab.json ]]
grep -Fxq 'import /etc/baci/portal.caddy' "$edge"
[[ $(grep -c '^    @portal path ' "$route") == 1 ]] && ! grep -q '/live/ws' "$route" || exit 1
systemctl is-active --quiet baci-live.service
[[ -S /run/baci-live/control.sock ]]
sha=$(sed -n 's/^sha=//p' install-live.sh)
[[ $(cat /etc/baci/live-staged) == "$sha" ]]
archive=artifacts/livecore-pilot-linux-amd64.tar.gz
old=artifacts/baci-portal-0.5.29-rc1.tar.gz
echo "$sha  $archive" | sha256sum -c -
echo "6da34c7501c4b1ad911c216cee057507146b8f5386d7b1ba250246cd7b761de0  $old" | sha256sum -c -
work=$(mktemp -d); changed=0; configured=0
cleanup(){
  rc=$?; set +e
  if ((rc && configured)); then
    disable_sync
    disable_movies
    disable_network
    if ((changed)); then swap || echo 'RESTORE TREE FAILED' >&2; fi
    cp -p "$state/portal.caddy" "$route"
    rm -f /etc/baci/{live-pilot-class,pion-lab.json}
    reload || echo 'RESTORE RELOAD FAILED' >&2
  fi
  rm -rf "$work"; exit "$rc"
}
trap cleanup EXIT
mkdir "$work"/{old,new}
tar xzf "$archive" -C "$work/new"; tar xzf "$old" -C "$work/old"
cmp /usr/local/libexec/baci-live "$work/new/baci-live"
python3 -I server/livecore/scripts/portal_swap.py prepare "$work/old" "$work/new"
mkdir "$state"; cp -p "$route" "$state/portal.caddy"
configured=1
printf '%s\n' "$2" >/etc/baci/live-pilot-class
classes="[$2]"
if [[ $2 == all ]]; then
  [[ ! -e /etc/cron.d/baci-pion-school && ! -L /etc/cron.d/baci-pion-school ]]
  systemctl is-active --quiet cron
  classes='"all"'
fi
printf '{"classes":%s,"schedule":true,"movies":false}\n' "$classes" >/etc/baci/pion-lab.json
chown root:www-data /etc/baci/{live-pilot-class,pion-lab.json}; chmod 640 /etc/baci/{live-pilot-class,pion-lab.json}
sed -i '/^    @portal path /i\    handle /live/ws {\n        reverse_proxy 127.0.0.1:7896\n    }' "$route"
check; swap; changed=1
if [[ ${3:-} == --movies ]]; then
  command -v ffmpeg >/dev/null
  for file in /etc/systemd/system/baci-movies.{service,timer} /etc/systemd/system/baci-live.service.d/90-movies.conf /etc/baci/live-movies.json; do
    [[ ! -e $file && ! -L $file ]]
  done
  touch "$state/movies"
  install -m644 "$work/new"/baci-movies.{service,timer} /etc/systemd/system/
  install -d -m700 -o baci-live -g www-data /var/lib/baci-live/movies
  printf '%s\n' '{"Movies":"/var/lib/baci-live/movies"}' >/etc/baci/live-movies.json
  chown baci-live:www-data /etc/baci/live-movies.json
  install -d -m755 /etc/systemd/system/baci-live.service.d
  cat >/etc/systemd/system/baci-live.service.d/90-movies.conf <<'UNIT'
[Service]
# Go enumerates IPv4 interfaces through rtnetlink for the shared UDP mux.
RestrictAddressFamilies=AF_UNIX AF_INET AF_NETLINK
ExecStart=
ExecStart=/usr/local/libexec/baci-live -origin ${PORTAL_ORIGIN} -journal /var/lib/baci-live -pion-config /etc/baci/live-movies.json
UNIT
  systemctl daemon-reload
  systemctl restart baci-live.service
  systemctl is-active --quiet baci-live.service
  sed -i 's/"movies":false/"movies":true/' /etc/baci/pion-lab.json
  systemctl enable --now baci-movies.timer
else
  drop=/etc/systemd/system/baci-live.service.d/80-pion-test.conf
  [[ ! -e $drop && ! -L $drop && ! -e /etc/baci/pion-network.json && ! -L /etc/baci/pion-network.json ]]
  touch "$state/network"
  install -d -m755 /etc/systemd/system/baci-live.service.d
  printf '%s\n' '{"Network":{"SharedUDP":18969}}' >/etc/baci/pion-network.json
  chown baci-live:www-data /etc/baci/pion-network.json
  cat >"$drop" <<'UNIT'
[Service]
# Go enumerates IPv4 interfaces through rtnetlink for the shared UDP mux.
RestrictAddressFamilies=AF_UNIX AF_INET AF_NETLINK
ExecStart=
ExecStart=/usr/local/libexec/baci-live -origin ${PORTAL_ORIGIN} -journal /var/lib/baci-live -pion-config /etc/baci/pion-network.json
UNIT
  systemctl daemon-reload
  systemctl restart baci-live.service
  for i in {1..50}; do [[ -S /run/baci-live/control.sock ]] && break; sleep .1; done
  [[ -S /run/baci-live/control.sock ]]
  systemctl is-active --quiet baci-live.service
fi
check; reload
domain=$(awk 'NR==1{print $1}' "$route")
curl -fsS --noproxy '*' --retry 3 --retry-connrefused --max-time 10 --resolve "$domain:443:127.0.0.1" "https://$domain/?app=room&route=asset&name=assets/pion-room.js" | cmp -s - "$base/school-addon/upload/online-classroom/assets/pion-room.js"
echo 'PION: HTTPS ASSET OK'
python3 -I - "$domain" <<'PY'
import base64, hashlib, http.client, os, socket, ssl, sys
host=sys.argv[1]
key=base64.b64encode(os.urandom(16)).decode()
with socket.create_connection(('127.0.0.1',443),timeout=8) as raw:
    with ssl.create_default_context().wrap_socket(raw,server_hostname=host) as ws:
        ws.sendall(f'GET /live/ws HTTP/1.1\r\nHost: {host}\r\nOrigin: https://{host}\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: {key}\r\n\r\n'.encode())
        response=http.client.HTTPResponse(ws);response.begin()
        accept=base64.b64encode(hashlib.sha1((key+'258EAFA5-E914-47DA-95CA-C5AB0DC85B11').encode()).digest()).decode()
        if response.status!=101 or response.getheader('Sec-WebSocket-Accept')!=accept:
            raise SystemExit('PION: WSS probe failed')
print('PION: WSS OK')
PY
if [[ $2 == all ]]; then
  touch "$state/school"
  printf '%s\n' '*/30 * * * * www-data flock -n /var/lib/baci-portal/pion-sync.lock php /opt/baci-portal/server/portal/cli.php school-sync >/dev/null' >/etc/cron.d/baci-pion-school
  chmod 644 /etc/cron.d/baci-pion-school
fi
touch "$state/active"; configured=0
if [[ $2 == all ]]; then
  runuser -u www-data -- php "$base/server/portal/cli.php" school-sync || echo 'SCHOOL: using previous local snapshot; check school bridge' >&2
fi
echo 'PION: selected classes active'
