#!/usr/bin/env bash
# Only called for an installation started by --full.
set -euo pipefail
umask 077
base=/opt/baci-portal
edge=/etc/school-classroom/Caddyfile
service=school-classroom-https.service
[[ -f /etc/baci/full-install && -f $edge && -f /etc/baci/portal.caddy ]] || exit 2
cd "$base"
domain=$(awk 'NR==1{print $1}' /etc/baci/portal.caddy)
if ! grep -Fxq 'import /etc/baci/portal.caddy' "$edge"; then
  cp -p "$edge" "$edge.before-portal"
  candidate=$(mktemp /etc/school-classroom/portal.XXXXXX)
  trap 'rm -f "$candidate"' EXIT
  cat "$edge" > "$candidate"
  printf '\nimport /etc/baci/portal.caddy\n' >> "$candidate"
  chmod 644 "$candidate"
  runuser -u school-classroom-tls -- env XDG_DATA_HOME=/var/lib/school-classroom-https /opt/school-classroom/caddy validate --config "$candidate" --adapter caddyfile
  mv "$candidate" "$edge"
  if ! systemctl restart "$service"; then
    cp -p "$edge.before-portal" "$edge"; systemctl restart "$service"; exit 1
  fi
fi
if ! runuser -u www-data -- php server/portal/cli.php initial; then
  echo 'School sync failed. Check /etc/baci/portal.php and the school bridge, then run sudo bash /opt/baci-portal/server/portal/finish.sh' >&2
  exit 1
fi
if ! curl -fsS --resolve "$domain:443:127.0.0.1" --retry 12 --retry-all-errors --retry-delay 5 --max-time 8 "https://$domain/" | grep 'name="login"' >/dev/null; then
  echo 'Portal TLS or login page not ready. Check DNS and edge logs, then rerun finish.sh.' >&2
  exit 1
fi
echo "Login page verified: https://$domain/"
