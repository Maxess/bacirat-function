#!/usr/bin/env bash
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 077
cd "$(dirname "$0")"
fail(){ echo "Class42: $*" >&2; exit 1; }
case ${1:---upgrade} in --check|--upgrade|--retire-sfu) ;; *) fail 'Use --check, --upgrade or --retire-sfu';; esac
sha256sum -c SHA256SUMS
[[ $EUID == 0 ]] || fail 'root required'
source /etc/os-release
[[ $ID == ubuntu && $VERSION_ID == 24.04 && $(uname -m) == x86_64 ]] || fail 'Ubuntu 24.04 amd64 only'
for f in /etc/baci/{isolated-pion-test,pion-swap/active,pion-swap/network,pion-network.json,pion-lab.json,live-pilot-class,portal.caddy,portal.php} /opt/baci-portal/server/portal/monitor.php;do
 [[ -f $f && ! -L $f ]] || fail "Missing $f. Only existing Pion installations are supported."
done
[[ $(cat /etc/baci/live-pilot-class) == all ]] || fail 'Mixed media deployment: refusing cutover'
python3 -I - <<'PY'
import json
from pathlib import Path
cfg=json.loads(Path('/etc/baci/pion-lab.json').read_text())
net=json.loads(Path('/etc/baci/pion-network.json').read_text())
if cfg.get('classes')!='all' or cfg.get('schedule') is not True or not net.get('Network',{}).get('SharedUDP'):
    raise SystemExit('All classes must already use scheduled Pion with shared UDP')
PY
systemctl show -p ExecStart --value baci-live.service | grep -F -- '-pion-config /etc/baci/pion-network.json' >/dev/null || fail 'Bad engine configuration'
runuser -u www-data -- php -r '
require "/opt/baci-portal/server/portal/bootstrap.php";
foreach (["active","pion_active","pion_pending","pion_movies"] as $b) if ($s->rows($b,1)) {fwrite(STDERR,"Busy: $b\n");exit(1);}
foreach(cl_rec_pending($s) as $j) if(($j["flight"]["until"]??0)>time())exit(1);'
bash probe.sh
case ${1:---upgrade} in
 --check) echo 'Class42: preflight passed; no deployment performed'; exit;;
 --upgrade) exec bash update-media.sh;;
 --retire-sfu)
  # Never remove a generic LiveKit, proxy, database or TLS service.
  exec 9>/run/baci-install.lock; flock -n 9 || fail 'Another installation is active'
  expected=$(sed -n 's/^sha=//p' update-media.sh)
  [[ -n $expected && $(cat /etc/baci/pion-swap/media) == "$expected" ]] || fail 'Install this release first'
  unit=school-classroom-sfu.service
  [[ $(systemctl show -p FragmentPath --value "$unit") == /etc/systemd/system/$unit ]] || fail 'Unrecognized service'
  [[ -z $(systemctl show -p DropInPaths --value "$unit") ]] || fail 'Custom service'
  grep -Fxq 'ExecStart=/opt/school-classroom/livekit-server --config /etc/school-classroom/livekit.yaml' "/etc/systemd/system/$unit" || fail 'Unknown SFU command'
  [[ $(systemctl is-enabled "$unit") == enabled ]] && systemctl is-active --quiet "$unit" || fail 'Expected an enabled running legacy service'
  echo 'Only for a dedicated server with NO remaining LiveKit clients, jobs or other schools. Take a snapshot and block admissions first.'
  read -rp 'Type RETIRE-LIVEKIT to stop and disable only the legacy SFU: ' ok </dev/tty
  [[ $ok == RETIRE-LIVEKIT ]] || fail 'Cancelled'
  backup=$(mktemp -d /root/class42-sfu.XXXXXXXX)
  cp -p "/etc/systemd/system/$unit" /etc/school-classroom/livekit.yaml "$backup/"
  echo "Backup: $backup; recovery: systemctl enable --now $unit"
  trap 'systemctl enable --now "$unit"; exit 1' ERR
  systemctl disable --now "$unit"
  bash probe.sh
  trap - ERR
  echo 'Legacy SFU disabled. Configuration and binary retained for recovery.';;
esac
