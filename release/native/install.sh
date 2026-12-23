#!/usr/bin/env bash
# Install a fresh native stack or update an existing native baci.service.
# --fresh is the non-destructive clean-VPS path; --replace is destructive;
# --update preserves the existing native state.
set -Eeuo pipefail
export PATH=${BACI_NATIVE_PATH:-/usr/sbin:/usr/bin:/sbin:/bin}
umask 077

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
if [[ ${1:-} == --update ]]; then
  shift
  exec bash "$script_dir/update.sh" "$@"
fi
if [[ ${1:-} == --fresh ]]; then
  shift
  exec bash "$script_dir/fresh-install.sh" "$@"
fi

usage() {
  cat <<'EOF'
Usage:
  bash install.sh --fresh --check --host HOST --cert FULLCHAIN.pem --key PRIVATE.pem
  bash install.sh --fresh --apply --confirm INSTALL_NATIVE --host HOST --cert FULLCHAIN.pem --key PRIVATE.pem
  bash install.sh --update --check
  bash install.sh --update --apply --confirm UPDATE_NATIVE [--backup-dir PATH]
  bash install.sh --check [TLS options]
  bash install.sh --replace --host HOST --cert FULLCHAIN.pem --key PRIVATE.pem \
    [--udp-port 18969] [--network-config PATH] [--backup-dir PATH] \
    [--admin-user admin] --confirm REPLACE_NATIVE

Options:
  --fresh                 Install on a clean VPS without retiring legacy services
  --update                Update an existing native installation (use with --check or --apply)
  --check                 Read-only preflight; makes no changes
  --replace               Back up, replace and retire the legacy Baci stack
  --auto                  Auto-detect portal host and TLS files from this VPS
  --host HOST             Existing portal DNS name or IP (no port)
  --cert PATH             Full-chain PEM certificate (absolute path)
  --key PATH              Unencrypted private-key PEM (absolute path)
  --udp-port PORT         Final shared UDP port (default 18969; 0 disables mux)
  --network-config PATH   Optional owner-only JSON Network for NAT/TURN
  --backup-dir PATH       New backup directory (default: /root/baci-native-backup-TIMESTAMP)
  --admin-user NAME       Fresh local administrator name (default: admin)
  --confirm WORD          Non-interactive confirmation; must be REPLACE_NATIVE
  -h, --help              Show this help

The package directory must contain baci-linux-amd64.gz and SHA256SUMS.
Set BACI_NATIVE_PACKAGE_DIR to use a different extracted package directory.
--fresh uses the adjacent fresh-install.sh and refuses any existing native target.
--update uses the adjacent update.sh and preserves the existing native service/state.
--replace requires the recognized Class42 layout on Ubuntu 24.04 amd64.
It starts with fresh SQLite; legacy data is archived, never imported.
It does not apt-purge operating-system packages or remove unrelated accounts.
EOF
}
fail() { printf 'Native replacement: %s\n' "$*" >&2; exit 1; }

mode=--check
auto=0
host=${BACI_NATIVE_HOST:-}
cert=${BACI_NATIVE_CERT:-}
key=${BACI_NATIVE_KEY:-}
network_config=${BACI_NATIVE_NETWORK_CONFIG:-}
udp_port=${BACI_NATIVE_UDP_PORT:-18969}
backup_dir=${BACI_NATIVE_BACKUP_DIR:-}
admin_user=${BACI_NATIVE_ADMIN_USER:-admin}
confirm=
package_dir=${BACI_NATIVE_PACKAGE_DIR:-$script_dir}
archive=${BACI_NATIVE_ARCHIVE:-}
public_key=${BACI_NATIVE_PUBLIC_KEY:-}
package_work=
package_signed=0
package_revision=0
while [[ $# -gt 0 ]]; do
  case $1 in
    --check) mode=--check; shift ;;
    --replace) mode=--replace; shift ;;
    --auto) auto=1; shift ;;
    --host) [[ $# -ge 2 ]] || fail '--host needs a value'; host=$2; shift 2 ;;
    --cert) [[ $# -ge 2 ]] || fail '--cert needs a value'; cert=$2; shift 2 ;;
    --key) [[ $# -ge 2 ]] || fail '--key needs a value'; key=$2; shift 2 ;;
    --udp-port) [[ $# -ge 2 ]] || fail '--udp-port needs a value'; udp_port=$2; shift 2 ;;
    --network-config) [[ $# -ge 2 ]] || fail '--network-config needs a value'; network_config=$2; shift 2 ;;
    --backup-dir) [[ $# -ge 2 ]] || fail '--backup-dir needs a value'; backup_dir=$2; shift 2 ;;
    --admin-user) [[ $# -ge 2 ]] || fail '--admin-user needs a value'; admin_user=$2; shift 2 ;;
    --confirm) [[ $# -ge 2 ]] || fail '--confirm needs a value'; confirm=$2; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; fail "unknown argument: $1" ;;
  esac
done
[[ $udp_port =~ ^[0-9]+$ ]] || fail 'UDP port must be numeric'
udp_port=$((10#$udp_port))
(( udp_port == 0 || (udp_port >= 1024 && udp_port <= 65535) )) || fail 'UDP port must be 0 or 1024..65535'
if [[ -n $host && ! $host =~ ^[a-zA-Z0-9]([a-zA-Z0-9.-]*[a-zA-Z0-9])?$ ]]; then
  fail 'HOST must be a DNS name or IP without a port'
fi
[[ $admin_user =~ ^[a-zA-Z0-9_.-]{1,64}$ ]] || fail 'admin user must contain only letters, digits, dot, underscore or hyphen'
if [[ -n $network_config && $network_config == *[[:space:]]* ]]; then
  fail 'network config path must not contain whitespace'
fi

# BACI_NATIVE_ROOT is intentionally a staging/test facility. Live replacement
# always uses the real root and therefore cannot be redirected accidentally.
root=${BACI_NATIVE_ROOT:-}
p() { if [[ -n $root ]]; then printf '%s%s' "$root" "$1"; else printf '%s' "$1"; fi; }
base=$(p /opt/baci)
state=$(p /var/lib/baci)
unit_path=$(p /etc/systemd/system/baci.service)
worker_unit_path=$(p /etc/systemd/system/baci-worker.service)
account=baci
stage_port=18443
binary_gz=$package_dir/baci-linux-amd64.gz
checksums=$package_dir/SHA256SUMS

legacy_units=(
  baci-live.service baci-movies.service baci-movies.timer
  school-classroom-sfu.service school-classroom-admission.service
  school-classroom-recorder.service school-classroom-recorder.timer
  school-classroom-postprocess.service school-classroom-https.service
  baci-portal.service php8.3-fpm.service mariadb.service mysql.service
  baci-native.service baci45.service baci45-window.service baci45-return.timer
)
stop_order=(
  school-classroom-https.service baci-portal.service baci-native.service
  school-classroom-postprocess.service school-classroom-recorder.service
  school-classroom-recorder.timer baci-movies.timer baci-movies.service
  school-classroom-admission.service school-classroom-sfu.service
  baci-live.service baci45-return.timer baci45-window.service baci45.service
  php8.3-fpm.service mariadb.service mysql.service
)
legacy_paths=(
  /etc/baci /etc/school-classroom /etc/school-classroom-recorder.json
  /opt/baci-portal /var/lib/baci-portal /var/lib/baci-live
  /opt/school-classroom /var/lib/school-classroom-https
  /opt/school-classroom-recorder /var/lib/school-classroom-recorder
  /opt/baci-native /var/lib/baci-native /opt/baci45 /var/lib/baci45
)
legacy_files=(/etc/cron.d/baci-portal /etc/cron.d/baci-pion-school)
active_units=()
custom_units=()
retired_paths=()
work=
stage_created=0
stage_started=0
account_created=0
worker_created=0
cutover=0

prepare_package() {
  if [[ -n $archive ]]; then
    [[ -z ${BACI_NATIVE_PACKAGE_DIR:-} ]] || fail 'choose either BACI_NATIVE_ARCHIVE or BACI_NATIVE_PACKAGE_DIR'
    [[ -n $public_key ]] || fail 'BACI_NATIVE_PUBLIC_KEY is required for a signed archive'
    package_work=$(mktemp -d)
    local result
    result=$(python3 "$script_dir/verify_release.py" verify-archive "$archive" --public-key "$public_key" --output-dir "$package_work") || \
      fail 'signed archive verification failed before extraction'
    [[ $result == revision=* ]] || fail 'invalid verifier response'
    package_revision=${result#revision=}
    package_signed=1
    package_dir=$package_work
  fi
  [[ -d $package_dir && ! -L $package_dir ]] || fail "invalid package directory: $package_dir"
  if [[ -e $package_dir/RELEASE.json || -L $package_dir/RELEASE.json || -e $package_dir/RELEASE.sig || -L $package_dir/RELEASE.sig ]]; then
    [[ -n $public_key ]] || fail 'BACI_NATIVE_PUBLIC_KEY is required for a signed package'
    local result
    result=$(python3 "$script_dir/verify_release.py" verify-directory "$package_dir" --public-key "$public_key") || \
      fail 'signed package verification failed'
    [[ $result == revision=* ]] || fail 'invalid verifier response'
    package_revision=${result#revision=}
    package_signed=1
  elif [[ ${BACI_NATIVE_ALLOW_UNSIGNED:-0} != 1 ]]; then
    fail 'unsigned package directory requires explicit BACI_NATIVE_ALLOW_UNSIGNED=1 legacy mode'
  fi
  binary_gz=$package_dir/baci-linux-amd64.gz
  checksums=$package_dir/SHA256SUMS
}

write_installed_revision() {
  ((package_signed)) || return 0
  local temporary
  temporary=$(mktemp "$state/.native-release.XXXXXX") || fail 'could not stage installed revision'
  printf '{"format":"baci-native-installed/1","revision":%s}\n' "$package_revision" >"$temporary" || fail 'could not write installed revision'
  chmod 600 "$temporary"
  mv -fT -- "$temporary" "$state/native-release.json" || fail 'could not install revision metadata'
}

verify_package() {
  [[ -d $package_dir && ! -L $package_dir ]] || fail "invalid package directory: $package_dir"
  [[ -f $binary_gz && ! -L $binary_gz && -f $checksums && ! -L $checksums ]] || \
    fail 'package must contain regular baci-linux-amd64.gz and SHA256SUMS files'
  python3 - "$checksums" <<'PY' || fail 'package checksum paths are unsafe'
import re, sys
seen = set()
binary = False
for raw in open(sys.argv[1], 'rb').read().splitlines():
    if not raw:
        continue
    if raw.startswith(b'\\') or any(c < 32 or c == 127 for c in raw):
        raise SystemExit(1)
    try:
        line = raw.decode('utf-8')
    except UnicodeError:
        raise SystemExit(1)
    match = re.fullmatch(r'([0-9a-fA-F]{64}) ([ *])(.+)', line)
    if not match:
        raise SystemExit(1)
    name = match.group(3)
    parts = name.split('/')
    if (name in seen or name.startswith('/') or '\\' in name or
            any(part in ('', '.', '..') for part in parts) or
            parts[0] in ('etc', 'opt', 'var', 'root', 'run')):
        raise SystemExit(1)
    seen.add(name)
    binary = binary or name == 'baci-linux-amd64.gz'
if not binary:
    raise SystemExit(1)
PY
  (cd "$package_dir" && sha256sum -c --strict SHA256SUMS >/dev/null) || \
    fail 'package checksum verification failed'
  gzip -t "$binary_gz" || fail 'compressed binary is invalid'
}

cert_matches_host() {
  local candidate=$1
  if [[ $host =~ ^[0-9.]+$ ]]; then
    openssl x509 -in "$candidate" -checkip "$host" -noout 2>/dev/null | grep -q 'does match'
  else
    openssl x509 -in "$candidate" -checkhost "$host" -noout 2>/dev/null | grep -q 'does match'
  fi
}

auto_detect() {
  ((auto == 1)) || return 0
  local route detected_host candidate cert_candidate key_candidate
  route=$(p /etc/baci/portal.caddy)
  [[ -f $route && ! -L $route ]] || fail 'auto mode cannot read the existing portal route'
  detected_host=$(awk 'NF && $1 !~ /^#/ {print $1; exit}' "$route")
  [[ -n $detected_host ]] || fail 'auto mode cannot determine the portal host'
  if [[ -n $host && $host != "$detected_host" ]]; then
    fail "auto host must match the existing portal: $detected_host"
  fi
  host=$detected_host
  if [[ -z $cert && -z $key ]]; then
    local -a candidates=(
      '/etc/school-classroom/tls/fullchain.pem|/etc/school-classroom/tls/privkey.pem'
      "/etc/letsencrypt/live/$detected_host/fullchain.pem|/etc/letsencrypt/live/$detected_host/privkey.pem"
      '/var/lib/school-classroom-https/tls/fullchain.pem|/var/lib/school-classroom-https/tls/privkey.pem'
      '/var/lib/school-classroom-https/fullchain.pem|/var/lib/school-classroom-https/privkey.pem'
    )
    for candidate in "${candidates[@]}"; do
      cert_candidate=$(p "${candidate%%|*}")
      key_candidate=$(p "${candidate#*|}")
      if [[ -f $cert_candidate && -f $key_candidate ]]; then
        cert=$(readlink -f "$cert_candidate") || fail 'cannot resolve certificate path'
        key=$(readlink -f "$key_candidate") || fail 'cannot resolve private-key path'
        break
      fi
    done
    if [[ -z $cert && -z $key && -d $(p /var/lib/school-classroom-https) ]]; then
      while IFS= read -r cert_candidate; do
        key_candidate=${cert_candidate%.crt}.key
        [[ -f $key_candidate ]] || continue
        if ! cert_matches_host "$cert_candidate"; then continue; fi
        cert=$(readlink -f "$cert_candidate") || fail 'cannot resolve Caddy certificate path'
        key=$(readlink -f "$key_candidate") || fail 'cannot resolve Caddy private-key path'
        break
      done < <(find "$(p /var/lib/school-classroom-https)" -type f -name '*.crt' -print 2>/dev/null)
    fi
    if [[ -z $cert || -z $key ]]; then
      while read -r cert_candidate key_candidate; do
        [[ -n $cert_candidate && -n $key_candidate ]] || continue
        cert_candidate=$(p "$cert_candidate")
        key_candidate=$(p "$key_candidate")
        if [[ -f $cert_candidate && -f $key_candidate ]]; then
          cert=$(readlink -f "$cert_candidate") || fail 'cannot resolve certificate path'
          key=$(readlink -f "$key_candidate") || fail 'cannot resolve private-key path'
          break
        fi
      done < <(awk '$1 == "tls" && NF >= 3 {print $2, $3}' \
        "$(p /etc/school-classroom/Caddyfile)" "$(p /etc/baci/portal.caddy)" 2>/dev/null)
    fi
  elif [[ -z $cert || -z $key ]]; then
    fail 'CERT and KEY must be supplied together'
  fi
  [[ -n $cert && -n $key ]] || \
    fail 'auto mode could not find TLS files; supply --cert and --key explicitly'
}

check_tls() {
  [[ -n $host && -n $cert && -n $key ]] || fail 'HOST, CERT and KEY are all required'
  [[ $cert == /* && $key == /* ]] || fail 'certificate and key paths must be absolute'
  [[ $cert != "$key" ]] || fail 'certificate and key must be different files'
  [[ -f $cert && ! -L $cert && -f $key && ! -L $key ]] || fail 'TLS files must be regular, non-symlink files'
  openssl x509 -in "$cert" -checkend 3600 -noout || fail 'certificate is invalid or expires within one hour'
  if [[ $host =~ ^[0-9.]+$ ]]; then
    openssl x509 -in "$cert" -checkip "$host" -noout 2>&1 | grep -q 'does match' || \
      fail 'certificate IP address does not match HOST'
  else
    openssl x509 -in "$cert" -checkhost "$host" -noout 2>&1 | grep -q 'does match' || \
      fail 'certificate hostname does not match HOST'
  fi
  openssl x509 -in "$cert" -pubkey -noout >/dev/null || fail 'cannot read certificate public key'
  openssl pkey -in "$key" -passin pass: -pubout >/dev/null || fail 'private key is missing, encrypted or invalid'
  cmp <(openssl x509 -in "$cert" -pubkey -noout) <(openssl pkey -in "$key" -passin pass: -pubout) >/dev/null || \
    fail 'certificate and private key do not match'
}

check_network_config() {
  [[ -n $network_config ]] || return 0
  [[ $network_config == /* && -f $network_config && ! -L $network_config ]] || \
    fail 'network config must be an absolute regular non-symlink file'
  local mode size owner
  mode=$(stat -c '%a' "$network_config") || fail 'cannot inspect network config permissions'
  size=$(stat -c '%s' "$network_config") || fail 'cannot inspect network config size'
  owner=$(stat -c '%u' "$network_config") || fail 'cannot inspect network config owner'
  (( (8#$mode & 077) == 0 && size <= 4096 )) || \
    fail 'network config must be owner-only and no larger than 4096 bytes'
  [[ $owner == 0 || $owner == $EUID ]] || fail 'network config must be owned by root or the invoking user'
  python3 - "$network_config" "$udp_port" <<'PY' || fail 'network config must be strict JSON with a matching SharedUDP'
import json, sys

def pairs(items):
    result = {}
    folded = set()
    for key, value in items:
        normalized = key.lower()
        if normalized in folded:
            raise ValueError('duplicate field')
        folded.add(normalized)
        result[key] = value
    return result

def constant(_):
    raise ValueError('non-finite JSON number')

try:
    with open(sys.argv[1], encoding='utf-8') as f:
        cfg = json.load(f, object_pairs_hook=pairs, parse_constant=constant)
except (OSError, UnicodeError, ValueError):
    raise SystemExit(1)
if not isinstance(cfg, dict):
    raise SystemExit(1)
allowed = {'publicip', 'sharedudp', 'minudp', 'maxudp', 'turn', 'secret', 'relayonly'}
strings = {'publicip', 'turn', 'secret'}
ports = {'sharedudp', 'minudp', 'maxudp'}
for key, value in cfg.items():
    normalized = key.lower()
    if normalized not in allowed:
        raise SystemExit(1)
    if normalized in strings and not isinstance(value, str):
        raise SystemExit(1)
    if normalized in ports and (type(value) is not int or not 0 <= value <= 65535):
        raise SystemExit(1)
    if normalized == 'relayonly' and type(value) is not bool:
        raise SystemExit(1)
values = [v for k, v in cfg.items() if k.lower() == 'sharedudp']
if values and values[0] != int(sys.argv[2]):
    raise SystemExit(1)
PY
}

check_new_paths() {
  local path
  for path in "$base" "$state" "$unit_path" "$worker_unit_path"; do
    [[ ! -e $path && ! -L $path ]] || fail "new installation path already exists: $path"
  done
  if id "$account" >/dev/null 2>&1; then fail "new account already exists: $account"; fi
  if systemctl cat baci.service >/dev/null 2>&1; then fail 'baci.service already exists'; fi
}

skip_mysql_alias() {
  [[ $1 == mysql.service ]] && systemctl cat mariadb.service >/dev/null 2>&1
}

check_legacy() {
  local route route_host unit fragment found=0 path
  route=$(p /etc/baci/portal.caddy)
  [[ -f $route && ! -L $route && -f $(p /etc/baci/portal.php) && ! -L $(p /etc/baci/portal.php) ]] || \
    fail 'recognized Class42 portal configuration is missing'
  [[ -f $(p /opt/baci-portal/server/portal/bootstrap.php) ]] || fail 'Class42 portal code is missing'
  route_host=$(awk 'NF && $1 !~ /^#/ {print $1; exit}' "$route")
  [[ -n $route_host ]] || fail 'cannot determine the existing portal hostname'
  if [[ -n $host && $host != "$route_host" ]]; then fail "HOST must match the existing portal: $route_host"; fi
  for unit in "${legacy_units[@]}"; do
    if skip_mysql_alias "$unit"; then continue; fi
    if systemctl cat "$unit" >/dev/null 2>&1; then
      found=1
      fragment=$(systemctl show -p FragmentPath --value "$unit")
      case $fragment in
        "$(p /etc/systemd/system/$unit)")
          custom_units+=("$unit") ;;
        /usr/lib/systemd/system/*|/lib/systemd/system/*) ;;
        *) fail "unrecognized unit location for $unit: $fragment" ;;
      esac
      if systemctl is-active --quiet "$unit"; then active_units+=("$unit"); fi
    fi
  done
  ((found == 1)) || fail 'no recognized legacy Baci unit was found'
  for unit in caddy.service nginx.service apache2.service coturn.service livekit.service livekit-server.service galene.service php8.2-fpm.service php-fpm.service; do
    if systemctl is-active --quiet "$unit"; then
      fail "shared service is active; refusing to retire an unrecognized deployment: $unit"
    fi
  done
  for path in "${legacy_paths[@]}" "${legacy_files[@]}" /etc/baci/portal.caddy /etc/baci/portal.php; do
    path=$(p "$path")
    [[ ! -L $path ]] || fail "legacy path is a symlink: $path"
    if findmnt -rn -M "$path" >/dev/null 2>&1; then
      fail "legacy path is a mount point; finish or restore the trial first: $path"
    fi
  done
}

check_idle() {
  local port
  if [[ $EUID -ne 0 && -z $root ]]; then
    printf 'Warning: run as root to verify that legacy classes and jobs are idle.\n'
    return 0
  fi
  command -v php >/dev/null || fail 'PHP CLI is required to verify the legacy queues before retirement'
  runuser -u www-data -- php -r '
    require "/opt/baci-portal/server/portal/bootstrap.php";
    foreach (["active","pion_active","pion_pending","pion_movies"] as $b) if ($s->rows($b,1)) {fwrite(STDERR,"Busy: $b\n");exit(1);}
    foreach(cl_rec_pending($s) as $j) if(($j["flight"]["until"]??0)>time())exit(1);' || \
    fail 'legacy classes, recordings or deliveries are still busy'
  for port in 7896 7880; do
    if ss -Htn state established "sport = :$port" | grep -q .; then
      fail "legacy media connections are still open on TCP $port"
    fi
  done
}

check_ports() {
  local tcp udp
  tcp=$(ss -H -ltn "sport = :$stage_port") || fail 'cannot inspect TCP ports'
  [[ -z $tcp ]] || fail "temporary HTTPS port $stage_port is already in use"
  if ((udp_port != 0)); then
    udp=$(ss -H -lun "sport = :$udp_port") || fail 'cannot inspect UDP ports'
    if [[ -n $udp ]] && ! systemctl is-active --quiet baci-live.service && \
       ! systemctl is-active --quiet school-classroom-sfu.service; then
      fail "final UDP port $udp_port is occupied by an unrecognized service"
    fi
  fi
  tcp=$(ss -H -ltn 'sport = :443') || fail 'cannot inspect HTTPS port 443'
  if [[ -n $tcp ]] && ! systemctl is-active --quiet school-classroom-https.service; then
    fail 'TCP 443 is occupied by an unrecognized service'
  fi
}

acquire_lock() {
  local lock_dir lock_file
  lock_dir=$(p /run/lock)
  mkdir -p "$lock_dir"
  lock_file=$lock_dir/baci-native-update.lock
  [[ ! -L $lock_file ]] || fail 'refusing to follow a symlinked update lock'
  exec 9>"$lock_file"
  flock -n 9 || fail 'another native update or install operation holds the lock'
}

prepare_backup_dir() {
  if [[ -z $backup_dir ]]; then backup_dir=/root/baci-native-backup-$(date +%Y%m%d-%H%M%S); fi
  [[ $backup_dir == /* && ! -e $backup_dir && ! -L $backup_dir ]] || \
    fail 'backup directory must be a new absolute path'
  local path
  for path in "${legacy_paths[@]}"; do
    case $backup_dir in "$path"|"$path"/*) fail 'backup directory cannot be inside a legacy path';; esac
  done
  mkdir -p "$backup_dir"
  chmod 700 "$backup_dir"
  local device path_device
  device=$(stat -c '%d' "$backup_dir")
  for path in "${legacy_paths[@]}" "${legacy_files[@]}"; do
    path=$(p "$path")
    [[ -e $path || -L $path ]] || continue
    path_device=$(stat -c '%d' "$path")
    [[ $path_device == "$device" ]] || \
      fail "backup and legacy data are on different filesystems; choose a same-filesystem backup directory"
  done
}

is_volatile_path() {
  case $1 in
    /var/lib/*) return 0 ;;
    *) return 1 ;;
  esac
}

backup_legacy() {
  local path dest unit actual bytes size=0 avail
  local -a archive_paths=()
  mkdir -p "$backup_dir/systemd" "$backup_dir/config"
  # Archive stable config/code before stopping services. Live state under
  # /var/lib is archived separately after the old processes are quiesced.
  for path in "${legacy_paths[@]}" "${legacy_files[@]}"; do
    actual=$(p "$path")
    [[ -e $actual || -L $actual ]] || continue
    bytes=$(du -sb "$actual" | awk '{print $1}') || fail "cannot measure legacy path: $actual"
    size=$((size + bytes))
    if ! is_volatile_path "$path"; then archive_paths+=("${path#/}"); fi
  done
  avail=$(df -P -B1 "$backup_dir" | awk 'NR==2 {print $4}')
  (( avail >= size + 1073741824 )) || \
    fail "insufficient backup space: need at least $((size + 1073741824)) bytes"
  if ((${#archive_paths[@]})); then
    (cd "${root:-/}" && tar -czf "$backup_dir/legacy-files.tar.gz" -- "${archive_paths[@]}") || \
      fail 'legacy file archive failed; no legacy service was stopped'
    [[ -s $backup_dir/legacy-files.tar.gz ]] || fail 'legacy file archive is empty'
  fi
  if [[ -d $(p /etc/systemd/system) ]]; then cp -a "$(p /etc/systemd/system)" "$backup_dir/systemd/"; fi
  for path in /etc/baci /etc/school-classroom /etc/cron.d/baci-portal /etc/cron.d/baci-pion-school; do
    path=$(p "$path")
    [[ -e $path || -L $path ]] || continue
    dest=$backup_dir/config${path#"$root"}
    mkdir -p "$(dirname "$dest")"
    cp -a "$path" "$dest"
  done
  : >"$backup_dir/active-units"
  for unit in "${active_units[@]}"; do printf '%s\n' "$unit" >>"$backup_dir/active-units"; done
  if ! systemctl is-active --quiet mariadb.service && ! systemctl is-active --quiet mysql.service; then
    fail 'MariaDB must be active for a consistent database backup; start it before --replace'
  fi
  command -v mariadb-dump >/dev/null || fail 'mariadb-dump is required for the database backup'
  if ! mariadb-dump --single-transaction --quick --routines --triggers --databases baci_classroom >"$backup_dir/database.sql"; then
    fail 'database backup failed; no legacy service was stopped'
  fi
  [[ -s $backup_dir/database.sql ]] || fail 'database backup is empty'
  printf 'host=%s\ncreated=%s\nfresh_sqlite=true\n' "$host" "$(date -Is)" >"$backup_dir/manifest"
}

archive_volatile_legacy() {
  local path actual
  local -a archive_paths=()
  for path in "${legacy_paths[@]}"; do
    is_volatile_path "$path" || continue
    actual=$(p "$path")
    [[ -e $actual || -L $actual ]] || continue
    archive_paths+=("${path#/}")
  done
  ((${#archive_paths[@]})) || return 0
  (cd "${root:-/}" && tar -czf "$backup_dir/legacy-state.tar.gz" -- "${archive_paths[@]}") || \
    fail 'legacy state archive failed; rolling back legacy services'
  [[ -s $backup_dir/legacy-state.tar.gz ]] || fail 'legacy state archive is empty'
}

remove_new_install() {
  # check_new_paths guaranteed that these paths did not exist before this
  # installer created them. Never remove a path restored from the legacy backup.
  ((stage_created)) || return 0
  local logical retired
  for logical in /opt/baci /var/lib/baci; do
    for retired in "${retired_paths[@]}"; do
      if [[ $logical == "$retired" ]]; then
        printf 'Native replacement: refusing to remove restored legacy path: %s\n' "$logical" >&2
        return 1
      fi
    done
  done
  if ((worker_created)); then
    systemctl stop baci-worker.service >/dev/null 2>&1
    systemctl disable baci-worker.service >/dev/null 2>&1
    rm -f -- "$worker_unit_path"
  fi
  rm -f -- "$unit_path"
  rm -rf -- "$base" "$state"
  if ((account_created)); then userdel "$account" >/dev/null 2>&1; fi
}

cleanup_stage() {
  set +e
  if ((stage_created)); then
    systemctl stop baci.service >/dev/null 2>&1
    systemctl disable baci.service >/dev/null 2>&1
    remove_new_install
    systemctl daemon-reload >/dev/null 2>&1
  fi
}

rollback() {
  set +e
  systemctl stop baci.service >/dev/null 2>&1
  systemctl disable baci.service >/dev/null 2>&1
  local i path actual saved unit
  for ((i=${#retired_paths[@]}-1; i>=0; i--)); do
    path=${retired_paths[$i]}
    actual=$(p "$path")
    saved=$backup_dir/retired$path
    if [[ -e $saved && ! -e $actual ]]; then
      mkdir -p "$(dirname "$actual")"
      mv -- "$saved" "$actual"
    fi
  done
  for unit in "${legacy_units[@]}"; do
    saved=$backup_dir/systemd/system/$unit
    if [[ -f $saved ]]; then
      mkdir -p "$(dirname "$(p /etc/systemd/system/$unit)")"
      cp -a "$saved" "$(p /etc/systemd/system/$unit)"
    fi
  done
  # The failed native installation must not block the next preflight or leave
  # a disabled unit/account behind after the legacy stack has been restored.
  remove_new_install
  systemctl daemon-reload >/dev/null 2>&1
  # Restart in reverse dependency order rather than the discovery order.
  local active
  for ((i=${#stop_order[@]}-1; i>=0; i--)); do
    unit=${stop_order[$i]}
    for active in "${active_units[@]}"; do
      [[ $active == "$unit" ]] && systemctl start "$unit" >/dev/null 2>&1
    done
  done
  for active in "${active_units[@]}"; do
    local seen=0
    for unit in "${stop_order[@]}"; do [[ $active == "$unit" ]] && seen=1; done
    ((seen == 0)) && systemctl start "$active" >/dev/null 2>&1
  done
  printf 'Native replacement failed; legacy services were asked to restart. Inspect %s; failed native installation artifacts were removed when safe.\n' \
    "$backup_dir" >&2
}

on_exit() {
  local rc=$?
  trap - EXIT
  set +e
  if ((rc != 0)); then
    if ((cutover)); then rollback; else cleanup_stage; fi
  fi
  [[ -z $work ]] || rm -rf -- "$work"
  [[ -z $package_work ]] || rm -rf -- "$package_work"
  exit "$rc"
}
trap on_exit EXIT

retire_path() {
  local logical=$1 actual dest
  actual=$(p "$logical")
  [[ -e $actual || -L $actual ]] || return 0
  [[ ! -L $actual ]] || fail "refusing to retire symlink: $actual"
  if findmnt -rn -M "$actual" >/dev/null 2>&1; then fail "refusing to move mount point: $actual"; fi
  dest=$backup_dir/retired$logical
  mkdir -p "$(dirname "$dest")"
  mv -- "$actual" "$dest"
  retired_paths+=("$logical")
}

retire_units() {
  local unit actual drop path
  # Remove Baci cron entry points first so no new PHP job can start during cutover.
  for path in "${legacy_files[@]}"; do retire_path "$path"; done
  for unit in "${stop_order[@]}"; do
    if skip_mysql_alias "$unit"; then continue; fi
    if systemctl cat "$unit" >/dev/null 2>&1; then systemctl disable --now "$unit" || fail "cannot stop $unit"; fi
  done
  # State is archived only after the writers have been stopped. A failure here
  # enters the normal rollback path and asks the legacy services to restart.
  archive_volatile_legacy
  for unit in "${legacy_units[@]}"; do
    actual=$(p /etc/systemd/system/$unit)
    drop=$actual.d
    [[ ! -d $drop ]] || retire_path "/etc/systemd/system/$unit.d"
  done
  # Use the fragment recorded during preflight; a stopped unit may no longer
  # report FragmentPath through systemctl.
  for unit in "${custom_units[@]}"; do
    actual=$(p /etc/systemd/system/$unit)
    [[ ! -f $actual ]] || rm -f -- "$actual"
  done
  for path in "${legacy_paths[@]}"; do retire_path "$path"; done
  systemctl daemon-reload
}

write_unit() {
  local listen=$1 origin=$2 udp_arg=$3 network_arg=$4
  cat >"$unit_path" <<UNIT
[Unit]
Description=Baci native Go/Pion/SQLite replacement
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=60
StartLimitBurst=5

[Service]
Type=notify
NotifyAccess=main
WatchdogSec=30s
RuntimeDirectory=baci
RuntimeDirectoryMode=0755
User=$account
Group=$account
WorkingDirectory=$state
ExecStart=$base/baci -origin $origin -listen $listen -udp $udp_arg $network_arg -health-socket /run/baci/core-health.sock -watchdog-interval 10s
Restart=on-failure
RestartSec=5
TimeoutStopSec=45s
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
ReadWritePaths=$state
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
UMask=0077
LimitNOFILE=8192

[Install]
WantedBy=multi-user.target
UNIT
  chmod 644 "$unit_path"
}

# Phase-2 worker unit: the same binary's deferred-job mode. It shares the
# state directory (one SQLite) and remains separate from live classes. It does
# not impose the Phase-2 CPU, memory or I/O throttles, restoring the renderer's
# earlier available-core conditions. Process sandboxing, watchdog and task/file
# limits remain in place; production timing needs a separate benchmark.
write_worker_unit() {
  cat >"$worker_unit_path" <<UNIT
[Unit]
Description=Baci worker (film rendering, delivery, deferred jobs)
After=network-online.target baci.service
Wants=network-online.target
PartOf=baci.service
StartLimitIntervalSec=60
StartLimitBurst=3

[Service]
Type=notify
NotifyAccess=main
WatchdogSec=30s
# Do not share RuntimeDirectory with the core: systemd removes a runtime
# directory when its owning service stops.
RuntimeDirectory=baci-worker
RuntimeDirectoryMode=0755
User=$account
Group=$account
WorkingDirectory=$state
ExecStart=$base/baci worker -health-socket /run/baci-worker/worker-health.sock -watchdog-interval 10s
Restart=on-failure
RestartSec=5
TimeoutStopSec=45s
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
ReadWritePaths=$state
UMask=0077
TasksMax=256
LimitNOFILE=4096

[Install]
WantedBy=multi-user.target
UNIT
  chmod 644 "$worker_unit_path"
}

health_check() {
  local port=$1
  curl --noproxy '*' --retry 4 --retry-connrefused --max-time 10 \
    --resolve "$host:$port:127.0.0.1" -fsS "https://$host:$port/" -o "$work/health-$port.html" && \
    grep -q '/web/portal.css' "$work/health-$port.html"
}

for cmd in openssl gzip sha256sum ss stat systemctl curl useradd runuser install findmnt tar du df python3 readlink find mktemp flock; do
  command -v "$cmd" >/dev/null || fail "missing $cmd"
done
prepare_package
verify_package
auto_detect
check_new_paths
check_legacy
if [[ $mode == --replace ]]; then
  [[ $EUID -eq 0 || -n $root ]] || fail 'root is required for --replace'
  [[ -n $root || -d /run/systemd/system ]] || fail 'systemd is required for --replace'
  if [[ -z $root ]]; then
    source /etc/os-release
    [[ $ID == ubuntu && $VERSION_ID == 24.04 && $(uname -m) == x86_64 ]] || \
      fail 'live replacement requires Ubuntu 24.04 amd64'
  fi
  for cmd in nice ffmpeg mariadb-dump php; do command -v "$cmd" >/dev/null || fail "missing install prerequisite: $cmd"; done
  ffmpeg -hide_banner -encoders 2>/dev/null | grep -w libx264 >/dev/null || \
    fail 'FFmpeg with libx264 is required for recording'
  [[ -n $host && -n $cert && -n $key ]] || fail 'HOST, CERT and KEY are required for --replace'
  [[ $confirm == REPLACE_NATIVE ]] || fail 'confirmation did not match; no changes made'
  check_tls
elif [[ -n $host || -n $cert || -n $key ]]; then
  check_tls
else
  printf 'TLS inputs not supplied; replacement will require HOST, CERT and KEY.\n'
fi
check_network_config
check_idle
check_ports

if [[ $mode == --check ]]; then
  printf 'Preflight OK: legacy stack, idle queues, package, TLS and ports checked. No changes made.\n'
  exit 0
fi

acquire_lock
prepare_backup_dir
backup_legacy
work=$(mktemp -d)
gzip -dc "$binary_gz" >"$work/baci"
chmod 700 "$work/baci"
useradd -r -U -M -d "$state" -s /usr/sbin/nologin "$account"
account_created=1
stage_created=1
install -d -m755 "$base"
install -m755 "$work/baci" "$base/baci"
install -d -m700 -o "$account" -g "$account" "$state"
install -d -m700 -o "$account" -g "$account" "$state/books"
install -d -m700 -o "$account" -g "$account" "$state/movies"
write_installed_revision
# pdf.js runtime: without it no PDF renders on the board. New packages
# carry books/pdf-resources.zip (enforced through SHA256SUMS); an older
# package without it installs exactly as before.
if [[ -f $package_dir/books/pdf-resources.zip && ! -L $package_dir/books/pdf-resources.zip ]]; then
  install -m644 "$package_dir/books/pdf-resources.zip" "$state/books/pdf-resources.zip"
fi
install -m440 -g "$account" -- "$cert" "$state/cert.pem"
install -m440 -g "$account" -- "$key" "$state/key.pem"
network_arg=
if [[ -n $network_config ]]; then
  install -m440 -g "$account" -- "$network_config" "$state/network.json"
  network_arg="-network-config $state/network.json"
fi
runuser -u "$account" -- "$base/baci" -h >/dev/null 2>&1
admin_pass=$(runuser -u "$account" -- sh -c 'cd "$1" && exec "$2" -add "$3" -admin' sh "$state" "$base/baci" "$admin_user")
[[ $admin_pass =~ ^[0-9a-f]{32}$ ]] || fail 'could not create the fresh local administrator'
if [[ -f $script_dir/sqlite_state.py ]]; then
  python3 "$script_dir/sqlite_state.py" check "$state/baci.db" >/dev/null || fail 'fresh SQLite database failed integrity or foreign-key checks'
fi
printf 'url=https://%s\nusername=%s\npassword=%s\n' "$host" "$admin_user" "$admin_pass" >"$backup_dir/initial-admin.txt"
chmod 600 "$backup_dir/initial-admin.txt"
write_unit ":$stage_port" "https://$host:$stage_port" 0 ''
systemctl daemon-reload
systemctl start baci.service
stage_started=1
health_check "$stage_port" || fail 'temporary native health check failed; legacy services were not stopped'

cutover=1
retire_units
# The old HTTPS and media listeners must be gone before binding the final ports.
for _ in {1..50}; do
  if [[ -z $(ss -H -ltn 'sport = :443') && ( $udp_port == 0 || -z $(ss -H -lun "sport = :$udp_port") ) ]]; then break; fi
  sleep .1
done
[[ -z $(ss -H -ltn 'sport = :443') ]] || fail 'TCP 443 did not become free'
if ((udp_port != 0)); then [[ -z $(ss -H -lun "sport = :$udp_port") ]] || fail 'final UDP port did not become free'; fi
write_unit ':443' "https://$host" "$udp_port" "$network_arg"
# The unit on disk changed after the staging start. Reload before restarting;
# otherwise systemd reuses the staging listener (18443) and port 443 stays down.
systemctl daemon-reload
systemctl restart baci.service
health_check 443 || fail 'final HTTPS health check failed; rolling back legacy services'
systemctl enable baci.service
# Phase-2: the deferred-job half installs beside the healthy core and is
# enabled immediately so rendering, delivery and report retries resume.
write_worker_unit
worker_created=1
systemctl daemon-reload
systemctl enable baci-worker.service
systemctl start baci-worker.service || fail 'baci-worker.service did not start'
for unit in "${legacy_units[@]}"; do
  if skip_mysql_alias "$unit"; then continue; fi
  if systemctl is-active --quiet "$unit"; then fail "legacy unit is still active: $unit"; fi
  enabled_state=$(systemctl is-enabled "$unit" 2>/dev/null || true)
  case $enabled_state in
    enabled|enabled-runtime) fail "legacy unit is still enabled: $unit" ;;
  esac
done
systemctl is-active --quiet baci.service || fail 'native service is not active'
# From this point the new installation is committed; output errors must not
# trigger a rollback after a successful health check.
cutover=0
printf '\nReplacement complete. Only baci.service is enabled for Baci.\n'
printf 'HTTPS: https://%s/\nShared UDP: %s\nBackup and retired legacy data: %s\n' "$host" "$udp_port" "$backup_dir"
printf 'Fresh local administrator:\nURL: https://%s/\nUsername: %s\nPassword: %s\nInitial credentials: %s/initial-admin.txt\n' \
  "$host" "$admin_user" "$admin_pass" "$backup_dir"
printf 'Legacy packages and unrelated system accounts were not apt-purged; their Baci services and active paths were retired.\n'
