#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
for f in install-portal.sh server/portal/*.sh; do bash -n "$f"; done
source server/portal/budget.sh
portal_budget 768 1
[[ $workers == 2 && $profile == compact && $buffer == 48 ]]
portal_budget 8192 1
[[ $workers == 3 && $profile == compact && $buffer == 256 ]]
portal_budget 65536 32
[[ $workers == 24 && $profile == full && $buffer == 256 ]]
archive=$(sed -n 's/^archive=//p' install-portal.sh)
sha=$(sed -n 's/^sha=//p' install-portal.sh)
echo "$sha  artifacts/$archive" | sha256sum -c -
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tar xzf "artifacts/$archive" -C "$work"
for path in install-vps.sh server/portal school-addon/upload/online-classroom; do diff -qr "$path" "$work/$path"; done
python3 -IB tests/portal-upgrade.py "$work"
python3 -IB tests/portal-wizard.py "$work"
# A pre-existing media deployment is never a valid --full target.
sed -e 's|^source /etc/os-release|ID=ubuntu; VERSION_ID=24.04|' -e 's|/etc/school-classroom |/etc/passwd |' server/portal/setup.sh > "$work/server/portal/test.sh"
if [[ $EUID == 0 ]]; then
  if bash "$work/server/portal/test.sh" --full >"$work/log" 2>&1; then exit 1; fi
  grep -q 'Fresh VPS required' "$work/log"
fi
echo 'PASS installer budgets, syntax, checksum and packaged source'
