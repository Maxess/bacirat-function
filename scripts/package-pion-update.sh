#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
for f in install-live.sh update-pion.sh server/livecore/scripts/cutover.sh;do bash -n "$f";done
for pair in 'install-live.sh livecore-pilot-linux-amd64' 'install-portal.sh baci-portal-0.5.29-rc1';do
  read -r installer file <<<"$pair"
  echo "$(sed -n 's/^sha=//p' "$installer")  artifacts/$file.tar.gz" | sha256sum -c -
done
out=artifacts/baci-pion-update-2-linux-amd64.tar.gz
tar --sort=name --mtime=@0 --owner=0 --group=0 --mode='u+rwX,go+rX,go-w' -czf "$out" update-pion.sh install-live.sh server/livecore/scripts/{cutover.sh,portal_swap.py} server/livecore/pilot/LAB-fa.md artifacts/{baci-portal-0.5.29-rc1,livecore-pilot-linux-amd64}.tar.gz
sha256sum "$out"
