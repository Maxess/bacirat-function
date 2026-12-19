#!/usr/bin/env bash
set -euo pipefail
systemctl is-active --quiet baci-live.service
systemctl is-active --quiet php8.3-fpm.service
[[ -S /run/baci-live/control.sock ]]
base=/opt/baci-portal
domain=$(awk 'NR==1{print $1}' /etc/baci/portal.caddy)
[[ $domain =~ ^[a-zA-Z0-9.-]+$ ]]
curl -fsS --noproxy '*' --retry 3 --retry-connrefused --max-time 10 --resolve "$domain:443:127.0.0.1" "https://$domain/?app=room&route=asset&name=assets/pion-room.js" | cmp - "$base/school-addon/upload/online-classroom/assets/pion-room.js"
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
