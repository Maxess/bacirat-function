#!/bin/bash
# Fresh isolated pilot only; no legacy uninstall, migration or upgrade.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 077
fail(){ echo "$*" >&2; exit 1; }
[[ $EUID == 0 && $(uname -sm) == 'Linux x86_64' && -d /run/systemd/system ]] || fail 'Requires root on Linux amd64 with systemd'
for cmd in openssl systemctl curl gzip sha256sum ss useradd runuser;do command -v "$cmd" >/dev/null || fail "Missing $cmd";done
base=/opt/baci45
state=/var/lib/baci45
unit=/etc/systemd/system/baci45.service
for f in "$base" "$state" "$unit" /etc/baci /etc/school-classroom;do [[ ! -e $f && ! -L $f ]] || fail "Existing installation: $f";done
if id baci45 &>/dev/null || systemctl cat baci45.service &>/dev/null;then fail 'Existing account or unit';fi
ports=$(ss -H -lun 'sport = :18969'; ss -H -ltn 'sport = :8443'); [[ -z $ports ]] || fail 'Ports busy'
read -rp 'Isolated pilot only. DNS hostname (no port): ' host </dev/tty
[[ $host =~ ^[a-z0-9][a-z0-9.-]+[a-z0-9]$ ]] || fail 'Invalid hostname'
read -rp 'Full chain PEM path: ' cert </dev/tty
read -rp 'Private key PEM path: ' key </dev/tty
[[ -f $cert && -f $key ]] || fail 'TLS files missing'
openssl x509 -in "$cert" -checkend 3600 -noout
openssl x509 -in "$cert" -checkhost "$host" -noout |grep -q 'does match' || fail 'Certificate hostname mismatch'
cmp <(openssl x509 -in "$cert" -pubkey -noout) <(openssl pkey -in "$key" -passin pass: -pubout) || fail 'TLS key mismatch'
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
curl --proto '=https' --proto-redir '=https' -fsSL --retry 2 https://raw.githubusercontent.com/Maxess/bacirat-function/class45-native-preview.1/release/class45/baci-linux-amd64.gz -o "$work/server.gz"
echo "248bbc3a8815d528e0003e64a126179b5e5b1c5f200bc2bff7e7dd37dc8f1c05  $work/server.gz" |sha256sum -c -
gzip -dc "$work/server.gz" > "$work/baci"
useradd -r -U -M -d "$state" -s /usr/sbin/nologin baci45
install -d -m755 "$base"; install -m755 "$work/baci" "$base/baci"
install -d -m700 -o baci45 -g baci45 "$state"
install -m440 -g baci45 -- "$cert" "$state/cert.pem"
install -m440 -g baci45 -- "$key" "$state/key.pem"
cd "$state"
for u in teacher student; do
  args=(-add "$u"); if [[ $u == teacher ]];then args+=(-teacher);fi
  password=$(runuser -u baci45 -- "$base/baci" "${args[@]}");printf '%s password: %s\n' "$u" "$password" >/dev/tty
done
cat >"$unit" <<UNIT
[Unit]
Description=Baci Class45 Native pilot
After=network.target
[Service]
User=baci45
WorkingDirectory=$state
ExecStart=$base/baci -origin https://$host:8443
Restart=on-failure
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=$state
UMask=0077
[Install]
WantedBy=multi-user.target
UNIT
chmod 644 "$unit";systemctl daemon-reload;systemctl start baci45
if ! curl --noproxy '*' --retry 4 --retry-connrefused --resolve "$host:8443:127.0.0.1" -fsS "https://$host:8443/" -o /dev/null;then systemctl stop baci45; fail 'TLS check failed; files retained';fi
systemctl enable baci45;echo "Pilot: https://$host:8443/"
