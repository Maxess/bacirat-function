#!/usr/bin/env bash
# Fresh, non-destructive installation of the native Baci stack on a clean VPS.
# This path never retires legacy services and never imports or replaces state.
set -Eeuo pipefail
export PATH=${BACI_NATIVE_PATH:-/usr/sbin:/usr/bin:/sbin:/bin}
umask 077

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

usage() {
  cat <<'EOF'
Usage:
  bash fresh-install.sh --check --host HOST --cert FULLCHAIN.pem --key PRIVATE.pem
  bash fresh-install.sh --apply --confirm INSTALL_NATIVE \
    --host HOST --cert FULLCHAIN.pem --key PRIVATE.pem \
    [--udp-port 18969] [--network-config PATH] [--backup-dir PATH] \
    [--admin-user admin] [--install-deps]

Fresh installation only. It requires a clean native destination and does not
retire Class42, Caddy, PHP, MariaDB, LiveKit or any other service.

Options:
  --check                 Read-only preflight; makes no changes
  --apply                 Install core and worker; confirmation required
  --host HOST             DNS name or IP without a port
  --cert PATH             Full-chain PEM certificate
  --key PATH              Unencrypted private-key PEM
  --udp-port PORT         Final shared UDP port (default 18969; 0 disables mux)
  --network-config PATH   Optional owner-only JSON Network for NAT/TURN
  --backup-dir PATH       New root-only backup/credential directory
  --admin-user NAME       Fresh local administrator name (default: admin)
  --install-deps          On --apply only, install missing FFmpeg with apt-get
  --confirm WORD          Non-interactive confirmation; must be INSTALL_NATIVE
  -h, --help              Show this help

Package inputs:
  BACI_NATIVE_ARCHIVE=/absolute/signed.tar.gz
  BACI_NATIVE_PUBLIC_KEY=/absolute/public-key.pem
or BACI_NATIVE_PACKAGE_DIR=/absolute/extracted/package. Unsigned directories
require the explicit legacy compatibility opt-in BACI_NATIVE_ALLOW_UNSIGNED=1.

BACI_NATIVE_ROOT is a staging/test facility. Live installation always uses
/opt/baci, /var/lib/baci and /etc/systemd/system and requires root.
EOF
}
fail() { printf 'Native fresh install: %s\n' "$*" >&2; exit 1; }

mode=--check
mode_set=0
install_deps=0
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
verifier=$script_dir/verify_release.py
sqlite_helper=$script_dir/sqlite_state.py

set_mode() {
  if ((mode_set)) && [[ $mode != "$1" ]]; then fail 'choose exactly one of --check and --apply'; fi
  mode=$1
  mode_set=1
}
while [[ $# -gt 0 ]]; do
  case $1 in
    --check) set_mode --check; shift ;;
    --apply) set_mode --apply; shift ;;
    --install-deps) install_deps=1; shift ;;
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
((mode_set == 1)) || { usage >&2; fail 'an explicit --check or --apply is required'; }
if ((install_deps)) && [[ $mode != --apply ]]; then
  fail '--install-deps is only valid with --apply; preflight never changes packages'
fi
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

root=${BACI_NATIVE_ROOT:-}
if [[ -n $root && ( $root != /* || $root == / ) ]]; then
  fail 'BACI_NATIVE_ROOT must be an absolute staging root other than /'
fi
p() { if [[ -n $root ]]; then printf '%s%s' "$root" "$1"; else printf '%s' "$1"; fi; }
base=$(p /opt/baci)
state=$(p /var/lib/baci)
unit_path=$(p /etc/systemd/system/baci.service)
worker_unit_path=$(p /etc/systemd/system/baci-worker.service)
account=baci
binary_gz=$package_dir/baci-linux-amd64.gz
checksums=$package_dir/SHA256SUMS
work=
unit_tmp=
base_created=0
state_created=0
account_created=0
core_unit_created=0
worker_unit_created=0
install_started=0
committed=0

prepare_package() {
  # A signed directory may be used from a different checkout; prefer the
  # adjacent verifier, then the verified payload's own helper.
  if [[ ! -f $verifier && -f $package_dir/verify_release.py && ! -L $package_dir/verify_release.py ]]; then
    verifier=$package_dir/verify_release.py
  fi
  if [[ ! -f $sqlite_helper && -f $package_dir/sqlite_state.py && ! -L $package_dir/sqlite_state.py ]]; then
    sqlite_helper=$package_dir/sqlite_state.py
  fi
  if [[ -n $archive ]]; then
    [[ -z ${BACI_NATIVE_PACKAGE_DIR:-} ]] || fail 'choose either BACI_NATIVE_ARCHIVE or BACI_NATIVE_PACKAGE_DIR'
    [[ $archive == /* && $public_key == /* ]] || fail 'signed archive and public key paths must be absolute'
    [[ -n $public_key ]] || fail 'BACI_NATIVE_PUBLIC_KEY is required for a signed archive'
    [[ -f $verifier && ! -L $verifier ]] || fail 'verify_release.py is required beside fresh-install.sh for archive verification'
    package_work=$(mktemp -d)
    local result
    result=$(python3 "$verifier" verify-archive "$archive" --public-key "$public_key" --output-dir "$package_work") || \
      fail 'signed archive verification failed before extraction'
    [[ $result == revision=* ]] || fail 'invalid verifier response'
    package_revision=${result#revision=}
    package_signed=1
    package_dir=$package_work
  fi
  [[ -d $package_dir && ! -L $package_dir ]] || fail "invalid package directory: $package_dir"
  if [[ -e $package_dir/RELEASE.json || -L $package_dir/RELEASE.json || -e $package_dir/RELEASE.sig || -L $package_dir/RELEASE.sig ]]; then
    [[ $public_key == /* && -n $public_key ]] || fail 'BACI_NATIVE_PUBLIC_KEY is required for a signed package'
    local result
    [[ -f $verifier && ! -L $verifier ]] || fail 'verify_release.py is required for signed directory verification'
    result=$(python3 "$verifier" verify-directory "$package_dir" --public-key "$public_key") || \
      fail 'signed package verification failed'
    [[ $result == revision=* ]] || fail 'invalid verifier response'
    package_revision=${result#revision=}
    package_signed=1
  elif [[ ${BACI_NATIVE_ALLOW_UNSIGNED:-0} != 1 ]]; then
    fail 'unsigned package directory requires explicit BACI_NATIVE_ALLOW_UNSIGNED=1 legacy mode'
  fi
  binary_gz=$package_dir/baci-linux-amd64.gz
  checksums=$package_dir/SHA256SUMS
  if [[ ! -f $sqlite_helper && -f $package_dir/sqlite_state.py && ! -L $package_dir/sqlite_state.py ]]; then
    sqlite_helper=$package_dir/sqlite_state.py
  fi
  [[ -f $sqlite_helper && ! -L $sqlite_helper ]] || fail 'sqlite_state.py is required for fresh database verification'
}

verify_package() {
  [[ -d $package_dir && ! -L $package_dir ]] || fail 'invalid package directory'
  [[ -f $binary_gz && ! -L $binary_gz && -f $checksums && ! -L $checksums ]] || \
    fail 'package must contain regular baci-linux-amd64.gz and SHA256SUMS files'
  python3 - "$checksums" "$package_dir" <<'PY' || fail 'package checksum paths are unsafe'
import os, re, stat, sys
seen = set()
binary = False
for raw in open(sys.argv[1], 'rb').read().splitlines():
    if not raw:
        continue
    if raw.startswith(b'\\') or b'\\' in raw or any(c < 32 or c == 127 for c in raw):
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
    current = sys.argv[2]
    for index, part in enumerate(parts):
        current = os.path.join(current, part)
        try:
            info = os.lstat(current)
        except OSError:
            raise SystemExit(1)
        if stat.S_ISLNK(info.st_mode):
            raise SystemExit(1)
        if index + 1 < len(parts) and not stat.S_ISDIR(info.st_mode):
            raise SystemExit(1)
        if index + 1 == len(parts) and not stat.S_ISREG(info.st_mode):
            raise SystemExit(1)
    seen.add(name)
    binary = binary or name == 'baci-linux-amd64.gz'
if not binary:
    raise SystemExit(1)
PY
  (cd "$package_dir" && sha256sum -c --strict SHA256SUMS >/dev/null) || \
    fail 'package checksum verification failed'
  gzip -t "$binary_gz" || fail 'compressed binary is invalid'
  # A fresh installation must include the PDF.js runtime, not silently lose
  # textbook/board PDF support because an older package omitted it.
  [[ -f $package_dir/books/pdf-resources.zip && ! -L $package_dir/books/pdf-resources.zip ]] || \
    fail 'fresh package must contain regular books/pdf-resources.zip'
  python3 - "$package_dir/books/pdf-resources.zip" <<'PY' || fail 'PDF runtime archive is corrupt or incomplete'
import sys, zipfile
try:
    with zipfile.ZipFile(sys.argv[1]) as archive:
        bad = archive.testzip()
        names = set(archive.namelist())
        required = {'runtime/pdf.min.mjs', 'runtime/pdf.worker.min.mjs'}
        if bad is not None or not required.issubset(names):
            raise SystemExit(1)
except (OSError, zipfile.BadZipFile, RuntimeError):
    raise SystemExit(1)
PY
}

check_tls() {
  [[ -n $host && -n $cert && -n $key ]] || fail 'HOST, CERT and KEY are all required for fresh install'
  [[ $cert == /* && $key == /* ]] || fail 'certificate and key paths must be absolute'
  [[ $cert != "$key" ]] || fail 'certificate and key must be different files'
  # Let's Encrypt live paths are commonly symlinks. Resolve them once, then
  # enforce the same regular-file policy as the existing installer.
  if [[ -L $cert ]]; then cert=$(readlink -f "$cert") || fail 'cannot resolve certificate path'; fi
  if [[ -L $key ]]; then key=$(readlink -f "$key") || fail 'cannot resolve private-key path'; fi
  [[ -f $cert && ! -L $cert && -f $key && ! -L $key ]] || fail 'TLS targets must be regular, non-symlink files'
  local key_mode
  key_mode=$(stat -c '%a' "$key") || fail 'cannot inspect private-key permissions'
  (( (8#$key_mode & 077) == 0 )) || fail 'private key must be owner-only (for example chmod 600)'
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
normalized = {k.lower(): v for k, v in cfg.items()}
shared = normalized.get('sharedudp', int(sys.argv[2]))
minimum = normalized.get('minudp', 0)
maximum = normalized.get('maxudp', 0)
if shared != 0 and (shared < 1024 or minimum != 0 or maximum != 0):
    raise SystemExit(1)
if (minimum != 0 or maximum != 0) and (minimum < 1024 or maximum < minimum):
    raise SystemExit(1)
if normalized.get('relayonly', False) and not normalized.get('turn', ''):
    raise SystemExit(1)
values = [v for k, v in cfg.items() if k.lower() == 'sharedudp']
if values and values[0] != int(sys.argv[2]):
    raise SystemExit(1)
PY
}

check_new_paths() {
  local path
  for path in "$base" "$state" "$unit_path" "$worker_unit_path"; do
    [[ ! -e $path && ! -L $path ]] || fail "fresh destination already exists: $path"
  done
  if id "$account" >/dev/null 2>&1; then fail "new account already exists: $account"; fi
  if systemctl cat baci.service >/dev/null 2>&1; then fail 'baci.service already exists'; fi
  if systemctl cat baci-worker.service >/dev/null 2>&1; then fail 'baci-worker.service already exists'; fi
}

check_ports() {
  local tcp udp
  tcp=$(ss -H -ltn 'sport = :443') || fail 'cannot inspect TCP ports'
  [[ -z $tcp ]] || fail 'TCP 443 is already occupied; choose a free host or stop the conflicting service'
  if ((udp_port != 0)); then
    udp=$(ss -H -lun "sport = :$udp_port") || fail 'cannot inspect UDP ports'
    [[ -z $udp ]] || fail "UDP port $udp_port is already occupied"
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
  if [[ -z $backup_dir ]]; then backup_dir=$(p "/root/baci-native-fresh-$(date +%Y%m%d-%H%M%S)"); fi
  [[ $backup_dir == /* && $backup_dir != / && ! -e $backup_dir && ! -L $backup_dir ]] || \
    fail 'backup directory must be a new absolute path'
  case $backup_dir in
    "$base"|"$base"/*|"$state"|"$state"/*|\
    "$(dirname "$unit_path")"|"$(dirname "$unit_path")"/*|\
    "$(p /run)"|"$(p /run)"/*)
      fail 'backup directory cannot be inside native state, systemd units or runtime paths';;
  esac
  mkdir -p "$(dirname "$backup_dir")"
  mkdir "$backup_dir"
  chmod 700 "$backup_dir"
  local avail
  avail=$(df -P -B1 "$backup_dir" | awk 'NR==2 {print $4}')
  (( avail >= 104857600 )) || fail 'insufficient space for fresh-install backup and staged binary'
  printf 'host=%s\ncreated=%s\nmode=fresh\n' "$host" "$(date -Is)" >"$backup_dir/manifest"
}

write_installed_revision() {
  ((package_signed)) || return 0
  local temporary
  temporary=$(mktemp "$state/.native-release.XXXXXX") || fail 'could not stage installed revision'
  printf '{"format":"baci-native-installed/1","revision":%s}\n' "$package_revision" >"$temporary" || fail 'could not write installed revision'
  chmod 600 "$temporary"
  mv -fT -- "$temporary" "$state/native-release.json" || fail 'could not install revision metadata'
}

write_unit_file() {
  local destination=$1 temporary
  temporary=$(mktemp "$(dirname "$destination")/.baci-unit.XXXXXX")
  unit_tmp=$temporary
  cat >"$temporary"
  chmod 644 "$temporary"
  # ln -T never overwrites an existing file or follows a destination symlink.
  # The temporary and destination are on the same filesystem by construction.
  if ! ln -T "$temporary" "$destination"; then
    rm -f -- "$temporary"
    unit_tmp=
    return 1
  fi
  rm -f -- "$temporary"
  unit_tmp=
}

write_unit() {
  local listen=$1 origin=$2 udp_arg=$3 network_arg=$4
  write_unit_file "$unit_path" <<UNIT
[Unit]
Description=Baci native Go/Pion/SQLite fresh installation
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
}

write_worker_unit() {
  write_unit_file "$worker_unit_path" <<UNIT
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
CPUWeight=30
CPUQuota=200%
MemoryMax=1024M
IOWeight=10
TasksMax=256
LimitNOFILE=4096

[Install]
WantedBy=multi-user.target
UNIT
}

health_check() {
  curl --noproxy '*' --retry 4 --retry-connrefused --max-time 10 \
    --resolve "$host:443:127.0.0.1" -fsS "https://$host/" -o "$work/health-443.html" && \
    grep -q '/web/portal.css' "$work/health-443.html"
}

install_ffmpeg() {
  command -v apt-get >/dev/null || fail 'FFmpeg with libx264 is missing and apt-get is unavailable'
  [[ $EUID -eq 0 || -n $root ]] || fail 'root is required to install FFmpeg'
  apt-get update
  apt-get install -y --no-install-recommends ffmpeg
}

ensure_ffmpeg() {
  if command -v ffmpeg >/dev/null 2>&1 && ffmpeg -hide_banner -encoders 2>/dev/null | grep -w libx264 >/dev/null; then
    return 0
  fi
  if ((install_deps)) && [[ $mode == --apply ]]; then
    install_ffmpeg
  fi
  command -v ffmpeg >/dev/null 2>&1 || fail 'FFmpeg with libx264 is required; install it or use --install-deps on --apply'
  ffmpeg -hide_banner -encoders 2>/dev/null | grep -w libx264 >/dev/null || \
    fail 'FFmpeg does not provide libx264; recording would be unavailable'
}

cleanup_fresh() {
  set +e
  # A preflight or a failure before unit creation must not stop or disable any
  # service. Only unit files successfully created by this installer are stopped.
  if ((worker_unit_created)); then
    systemctl stop baci-worker.service >/dev/null 2>&1
    systemctl disable baci-worker.service >/dev/null 2>&1
  fi
  if ((core_unit_created)); then
    systemctl stop baci.service >/dev/null 2>&1
    systemctl disable baci.service >/dev/null 2>&1
  fi
  ((core_unit_created)) && rm -f -- "$unit_path"
  ((worker_unit_created)) && rm -f -- "$worker_unit_path"
  ((state_created)) && rm -rf -- "$state"
  ((base_created)) && rm -rf -- "$base"
  ((account_created)) && userdel "$account" >/dev/null 2>&1
  systemctl daemon-reload >/dev/null 2>&1
}

on_exit() {
  local rc=$?
  trap - EXIT
  set +e
  if ((rc != 0 && !committed && install_started)); then
    cleanup_fresh
    [[ -z $backup_dir ]] || printf 'Native fresh install failed; backup/diagnostics preserved at %s\n' "$backup_dir" >&2
  fi
  [[ -z $unit_tmp ]] || rm -f -- "$unit_tmp"
  [[ -z $work ]] || rm -rf -- "$work"
  [[ -z $package_work ]] || rm -rf -- "$package_work"
  exit "$rc"
}
trap on_exit EXIT

# Standard Ubuntu tools are checked before any package extraction or target
# change. FFmpeg is checked separately so --install-deps can repair it only in
# explicit apply mode.
for cmd in openssl gzip sha256sum ss stat systemctl curl useradd runuser userdel install df python3 readlink mktemp flock cmp grep awk id uname mkdir rm mv chmod chown ln date dirname cat; do
  command -v "$cmd" >/dev/null || fail "missing $cmd"
done
prepare_package
verify_package
[[ -n $host && -n $cert && -n $key ]] || fail 'HOST, CERT and KEY are required for fresh install'
check_tls
check_network_config
check_new_paths
check_ports
if [[ -z $root ]]; then
  [[ -r /etc/os-release ]] || fail 'cannot read /etc/os-release'
  source /etc/os-release
  [[ $ID == ubuntu && $VERSION_ID == 24.04 && $(uname -m) == x86_64 ]] || \
    fail 'live fresh install requires Ubuntu 24.04 amd64'
  [[ -d /run/systemd/system ]] || fail 'systemd is required for fresh install'
fi

if [[ $mode == --check ]]; then
  # Preflight is strictly read-only with respect to the host: even a missing
  # FFmpeg is reported as a failed prerequisite, never installed here.
  ensure_ffmpeg
  printf 'Fresh preflight OK: clean destination, package, TLS, PDF runtime, ports and FFmpeg checked. No changes made.\n'
  exit 0
fi
[[ $EUID -eq 0 || -n $root ]] || fail 'root is required for --apply'
[[ $confirm == INSTALL_NATIVE ]] || fail 'confirmation did not match; no changes made'

acquire_lock
# Package installation is deliberately after confirmation and the lock. A
# failed confirmation or preflight never runs apt-get.
ensure_ffmpeg
prepare_backup_dir
work=$(mktemp -d)
gzip -dc "$binary_gz" >"$work/baci"
chmod 700 "$work/baci"
# Recheck after locking and dependency handling so a path that appeared during
# preflight is refused rather than overwritten or recursively removed.
check_new_paths
install_started=1
useradd -r -U -M -d "$state" -s /usr/sbin/nologin "$account"
account_created=1
mkdir -p "$(dirname "$base")" "$(dirname "$state")"
mkdir -m755 "$base"
base_created=1
install -m755 "$work/baci" "$base/baci"
mkdir -m700 "$state"
state_created=1
chown "$account:$account" "$state"
for directory in books movies journal lessons resources; do
  install -d -m700 -o "$account" -g "$account" "$state/$directory"
done
install -m644 "$package_dir/books/pdf-resources.zip" "$state/books/pdf-resources.zip"
install -m440 -g "$account" -- "$cert" "$state/cert.pem"
install -m440 -g "$account" -- "$key" "$state/key.pem"
network_arg=
if [[ -n $network_config ]]; then
  install -m440 -g "$account" -- "$network_config" "$state/network.json"
  network_arg="-network-config $state/network.json"
fi
# Run the binary with WorkingDirectory=state so its SQLite DSN cannot create
# a stray baci.db in the installer's checkout or another caller directory.
runuser -u "$account" -- sh -c 'cd "$1" && exec "$2" -h' sh "$state" "$base/baci" >/dev/null 2>&1
admin_pass=$(runuser -u "$account" -- sh -c 'cd "$1" && exec "$2" -add "$3" -admin' sh "$state" "$base/baci" "$admin_user")
[[ $admin_pass =~ ^[0-9a-f]{32}$ ]] || fail 'could not create the fresh local administrator'
[[ -f $sqlite_helper && ! -L $sqlite_helper ]] || fail 'sqlite_state.py is required for fresh database verification'
python3 "$sqlite_helper" check "$state/baci.db" >/dev/null || fail 'fresh SQLite database failed integrity or foreign-key checks'
printf 'url=https://%s\nusername=%s\npassword=%s\n' "$host" "$admin_user" "$admin_pass" >"$backup_dir/initial-admin.txt"
chmod 600 "$backup_dir/initial-admin.txt"

mkdir -p "$(dirname "$unit_path")" "$(dirname "$worker_unit_path")"
write_unit ':443' "https://$host" "$udp_port" "$network_arg"
core_unit_created=1
write_worker_unit
worker_unit_created=1
systemctl daemon-reload
systemctl enable baci.service
systemctl start baci.service
health_check || fail 'fresh native HTTPS health check failed'
systemctl enable baci-worker.service
systemctl start baci-worker.service
systemctl is-active --quiet baci.service || fail 'fresh core service is not active'
systemctl is-active --quiet baci-worker.service || fail 'fresh worker service is not active'
write_installed_revision
committed=1
printf '\nFresh native installation complete. Core and worker are enabled; no legacy service was changed.\n'
printf 'HTTPS: https://%s/\nShared UDP: %s\nBackup and initial credentials: %s\n' "$host" "$udp_port" "$backup_dir"
printf 'Fresh local administrator:\nURL: https://%s/\nUsername: %s\nInitial credentials: %s/initial-admin.txt\n' \
  "$host" "$admin_user" "$backup_dir"
printf 'The initial password is stored only in the root-only backup file; it is not written to the repository or terminal log.\n'
