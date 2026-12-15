#!/usr/bin/env bash
# Only the dedicated portal pool and offline renderer. Never throttle live capture.
set -euo pipefail
pool=/etc/php/8.3/fpm/pool.d/baci-portal.conf
if [[ -f $pool && ! -L $pool ]] && grep -qx 'pm = ondemand' "$pool" && grep -qx 'pm.process_idle_timeout = 15s' "$pool"; then
  php-fpm8.3 -t
  sed -i 's/^pm.process_idle_timeout = 15s$/pm.process_idle_timeout = 10s/' "$pool"
  if ! php-fpm8.3 -t; then
    sed -i 's/^pm.process_idle_timeout = 10s$/pm.process_idle_timeout = 15s/' "$pool"
    exit 1
  fi
fi
unit=school-classroom-postprocess.service
if [[ -f /etc/systemd/system/$unit ]]; then
  dir=/etc/systemd/system/$unit.d
  install -d -m 0755 "$dir"
  # Do not interrupt a running render. New processes inherit the allocator limits.
  cat >"$dir/55-baci-economy.conf" <<'EOF'
[Service]
Environment=MALLOC_ARENA_MAX=2 MALLOC_TRIM_THRESHOLD_=262144
CPUWeight=5
IOWeight=5
EOF
  systemctl daemon-reload
  echo 'FILM-ECONOMY: configured for next service start'
fi
