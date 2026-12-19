#!/usr/bin/env bash
set -euo pipefail
umask 077
cd /opt/baci-portal
[[ $EUID == 0 && -f /etc/baci/pending-upgrade ]] || exit 2
exec 9>/run/baci-vps-install.lock
flock -n 9 || exit 1
if ! runuser -u www-data -- php server/portal/cli.php initial; then
  echo 'School sync failed before switching media. Correct the bridge and retry sudo bash /opt/baci-portal/server/portal/cutover.sh' >&2
  exit 1
fi
python3 -IB server/portal/upgrade.py apply
rm /etc/baci/pending-upgrade
