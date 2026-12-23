#!/usr/bin/env bash
# Update the binary of an existing native baci.service without replacing its state.
# The service unit, TLS files, network configuration and SQLite data are preserved.
set -Eeuo pipefail
export PATH=${BACI_NATIVE_PATH:-/usr/sbin:/usr/bin:/sbin:/bin}
umask 077

usage() {
  cat <<'EOF'
Usage:
  bash update.sh --check
  bash update.sh --apply --confirm UPDATE_NATIVE [--backup-dir PATH]

The install.sh wrapper accepts the same operations as:
  bash install.sh --update --check
  bash install.sh --update --apply --confirm UPDATE_NATIVE

Options:
  --check                 Read-only preflight; makes no changes
  --apply                 Back up and update the existing native binary
  --backup-dir PATH       New root-only backup directory
  --confirm WORD          Non-interactive confirmation; must be UPDATE_NATIVE
  -h, --help              Show this help

The package directory must contain baci-linux-amd64.gz and SHA256SUMS.
Set BACI_NATIVE_PACKAGE_DIR to use a different extracted package directory.
BACI_NATIVE_ROOT is a staging/test facility; live updates always use /opt,
/var/lib and /etc/systemd/system. No deployment or legacy migration is performed.
EOF
}
fail() { printf 'Native update: %s\n' "$*" >&2; exit 1; }

mode=--check
mode_set=0
backup_dir=${BACI_NATIVE_BACKUP_DIR:-}
confirm=
script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
package_dir=${BACI_NATIVE_PACKAGE_DIR:-$script_dir}
archive=${BACI_NATIVE_ARCHIVE:-}
public_key=${BACI_NATIVE_PUBLIC_KEY:-}
package_work=
package_signed=0
package_revision=0
set_mode() {
  if ((mode_set)) && [[ $mode != "$1" ]]; then fail 'choose exactly one of --check and --apply'; fi
  mode=$1
  mode_set=1
}
while [[ $# -gt 0 ]]; do
  case $1 in
    --update) shift ;; # Also accepted when update.sh is called directly.
    --check) set_mode --check; shift ;;
    --apply) set_mode --apply; shift ;;
    --backup-dir) [[ $# -ge 2 ]] || fail '--backup-dir needs a value'; backup_dir=$2; shift 2 ;;
    --confirm) [[ $# -ge 2 ]] || fail '--confirm needs a value'; confirm=$2; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; fail "unknown argument: $1" ;;
  esac
done
[[ $mode == --check || $mode == --apply ]] || fail 'an explicit mode is required'
if [[ $mode == --apply && $confirm != UPDATE_NATIVE ]]; then
  fail 'confirmation did not match; no changes made'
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
dropin_dir=$unit_path.d
binary_gz=$package_dir/baci-linux-amd64.gz
checksums=$package_dir/SHA256SUMS

work=
backup_ready=0
update_started=0
service_was_active=0
service_start_attempted=0
binary_replaced=0
state_changed=0
committed=0
worker_was_active=0
worker_created=0
worker_unit_changed=0
worker_unit_backed_up=0
host=
port=
connect=
service_user=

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

read_installed_revision() {
  local file=$state/native-release.json
  if [[ ! -e $file && ! -L $file ]]; then
    printf '0\n'
    return 0
  fi
  [[ -f $file && ! -L $file ]] || fail 'installed revision metadata is unsafe'
  python3 - "$file" <<'PY' || fail 'installed revision metadata is invalid'
import json, sys
def pairs(items):
    result = {}
    for key, value in items:
        if key in result:
            raise ValueError('duplicate field')
        result[key] = value
    return result
with open(sys.argv[1], 'rb') as source:
    value = json.loads(source.read(), object_pairs_hook=pairs)
if not isinstance(value, dict) or set(value) != {'format', 'revision'}:
    raise ValueError('layout')
if value['format'] != 'baci-native-installed/1' or type(value['revision']) is not int or not 0 <= value['revision'] <= 9223372036854775807:
    raise ValueError('revision')
print(value['revision'])
PY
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

# Read the effective unit (including drop-ins) and derive only the information
# needed for a local HTTPS health check. The unit itself is never rewritten.
read_service_config() {
  local dump=$1
  service_config=$(SERVICE_UNIT_DUMP=$dump python3 - /opt/baci/baci /var/lib/baci <<'PY'
import ipaddress
import os
import shlex
import sys
from urllib.parse import urlsplit

expected_executable, expected_working_directory = sys.argv[1:3]
exec_starts = []
working_directory = ""
user = "root"
for raw in os.environ["SERVICE_UNIT_DUMP"].splitlines():
    line = raw.strip()
    if not line or line.startswith(("#", ";")) or "=" not in line:
        continue
    key, value = line.split("=", 1)
    key, value = key.strip(), value.strip()
    if key == "ExecStart":
        if not value:
            exec_starts = []
        else:
            exec_starts.append(value)
    elif key == "WorkingDirectory":
        working_directory = value
    elif key == "User":
        user = value or "root"

if len(exec_starts) != 1:
    raise SystemExit("expected exactly one effective ExecStart")
try:
    args = shlex.split(exec_starts[0], posix=True)
except ValueError as exc:
    raise SystemExit("cannot parse ExecStart: %s" % exc)
if not args:
    raise SystemExit("empty ExecStart")
executable = args[0]
while executable and executable[0] in "@-:+!":
    executable = executable[1:]
if executable != expected_executable:
    raise SystemExit("baci.service does not execute /opt/baci/baci")
if working_directory != expected_working_directory:
    raise SystemExit("baci.service WorkingDirectory is not /var/lib/baci")

def option(name):
    value = None
    for index, arg in enumerate(args[1:], 1):
        if arg in ("-" + name, "--" + name):
            if index + 1 >= len(args):
                raise SystemExit("missing value for " + name)
            value = args[index + 1]
        elif arg.startswith("-" + name + "=") or arg.startswith("--" + name + "="):
            value = arg.split("=", 1)[1]
    if value is None:
        raise SystemExit("missing -" + name)
    return value

origin = option("origin")
listen = option("listen")
try:
    parsed = urlsplit(origin)
    origin_port = parsed.port or 443
except ValueError as exc:
    raise SystemExit("invalid origin: %s" % exc)
if (parsed.scheme != "https" or not parsed.hostname or parsed.username is not None or
        parsed.password is not None or parsed.path not in ("", "/") or
        parsed.query or parsed.fragment or ":" in parsed.hostname):
    raise SystemExit("origin must be a simple HTTPS origin without IPv6")

listen_host, separator, listen_port_text = listen.rpartition(":")
if not separator or not listen_port_text.isdigit():
    raise SystemExit("listen must be an IPv4 address or wildcard with a port")
if listen_host.startswith("[") and listen_host.endswith("]"):
    listen_host = listen_host[1:-1]
try:
    listen_port = int(listen_port_text)
    if not 1 <= listen_port <= 65535 or listen_port != origin_port:
        raise ValueError
    if listen_host in ("", "*", "0.0.0.0", "::", "[::]"):
        connect = "127.0.0.1"
    elif listen_host in ("127.0.0.1", "localhost"):
        connect = "127.0.0.1"
    else:
        address = ipaddress.ip_address(listen_host)
        if address.version != 4:
            raise ValueError
        connect = str(address)
except ValueError:
    raise SystemExit("listen and origin must use the same valid IPv4 TCP port")
if not parsed.hostname or not user or any(c in parsed.hostname + user for c in "\t\r\n"):
    raise SystemExit("invalid health-check identity")
print(parsed.hostname)
print(listen_port)
print(connect)
print(user)
PY
) || fail 'cannot safely derive the existing service health check'
  local -a config_lines
  mapfile -t config_lines <<<"$service_config"
  [[ ${#config_lines[@]} -eq 4 && -n ${config_lines[0]} && -n ${config_lines[1]} && \
     -n ${config_lines[2]} && -n ${config_lines[3]} ]] || fail 'incomplete service health-check configuration'
  host=${config_lines[0]}
  port=${config_lines[1]}
  connect=${config_lines[2]}
  service_user=${config_lines[3]}
}

check_installation() {
  [[ -d $base && ! -L $base ]] || fail 'existing /opt/baci directory is missing or is a symlink'
  [[ -d $state && ! -L $state ]] || fail 'existing /var/lib/baci directory is missing or is a symlink'
  [[ -f $unit_path && ! -L $unit_path ]] || fail 'existing baci.service unit is missing or is a symlink'
  if [[ -e $worker_unit_path || -L $worker_unit_path ]]; then
    [[ -f $worker_unit_path && ! -L $worker_unit_path ]] || fail 'existing baci-worker.service unit is unsafe'
  fi
  [[ -f $base/baci && ! -L $base/baci && -x $base/baci ]] || \
    fail 'existing /opt/baci/baci is not a regular executable file'
  for path in "$state/baci.db" "$state/cert.pem" "$state/key.pem"; do
    [[ -f $path && ! -L $path ]] || fail "required native state is missing or is a symlink: $path"
  done
  if [[ -f $script_dir/sqlite_state.py ]]; then
    python3 "$script_dir/sqlite_state.py" check "$state/baci.db" >/dev/null || fail 'existing SQLite database failed integrity or foreign-key checks'
  fi
  if [[ -e $state/network.json || -L $state/network.json ]]; then
    [[ -f $state/network.json && ! -L $state/network.json ]] || \
      fail 'network.json must be a regular non-symlink file'
  fi
  local path link
  for path in "$base" "$state" "$unit_path"; do
    if findmnt -rn -M "$path" >/dev/null 2>&1; then
      fail "refusing to update a mount point: $path"
    fi
  done
  local -a search_paths=("$base" "$state" "$unit_path")
  [[ ! -e $dropin_dir ]] || search_paths+=("$dropin_dir")
  if [[ -e $worker_unit_path || -L $worker_unit_path ]]; then
    search_paths+=("$worker_unit_path")
  fi
  local worker_dropin=$worker_unit_path.d
  [[ ! -e $worker_dropin ]] || search_paths+=("$worker_dropin")
  link=$(find "${search_paths[@]}" -type l -print -quit 2>/dev/null || true)
  [[ -z $link ]] || fail "symlinks are not supported in the native update layout: $link"

  local dump fragment
  if [[ -n $root ]]; then
    dump=$(cat "$unit_path")
    if [[ -d $dropin_dir ]]; then
      local dropin
      while IFS= read -r dropin; do dump+=$'\n'"$(cat "$dropin")"; done \
        < <(find "$dropin_dir" -maxdepth 1 -type f -name '*.conf' -print | sort)
    fi
  else
    dump=$(systemctl cat baci.service 2>/dev/null) || fail 'cannot read baci.service through systemd'
    fragment=$(systemctl show -p FragmentPath --value baci.service 2>/dev/null || true)
    [[ $fragment == "$unit_path" ]] || \
      fail "baci.service comes from an unexpected unit path: $fragment"
  fi
  read_service_config "$dump"
}

check_service_idle() {
  local connections
  if ((service_was_active)); then
    connections=$(ss -Htn state established "sport = :$port" 2>/dev/null) || \
      fail 'cannot inspect existing native TCP connections'
    [[ -z $connections ]] || fail 'native HTTPS/WebSocket connections are active; use a maintenance window'
    connections=$(ss -Htn state established "dport = :$port" 2>/dev/null) || \
      fail 'cannot inspect existing native TCP connections'
    [[ -z $connections ]] || fail 'native HTTPS/WebSocket connections are active; use a maintenance window'
  else
    connections=$(ss -H -ltn "sport = :$port" 2>/dev/null) || fail 'cannot inspect native TCP listener'
    [[ -z $connections ]] || fail "TCP $port is occupied while baci.service is inactive"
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
  if [[ -z $backup_dir ]]; then
    backup_dir=$(p "/root/baci-native-update-$(date +%Y%m%d-%H%M%S)")
  fi
  [[ $backup_dir == /* && $backup_dir != / && ! -e $backup_dir && ! -L $backup_dir ]] || \
    fail 'backup directory must be a new absolute path'
  case $backup_dir in
    "$base"|"$base"/*|"$state"|"$state"/*|"$(dirname "$unit_path")"|"$(dirname "$unit_path")"/*) \
      fail 'backup directory cannot be inside the native installation or systemd unit directory';;
  esac
  mkdir -p "$(dirname "$backup_dir")"
  mkdir "$backup_dir"
  chmod 700 "$backup_dir"
  local size avail base_avail
  size=$(du -sb "$base" "$state" | awk '{total += $1} END {print total + 0}')
  avail=$(df -P -B1 "$backup_dir" | awk 'NR==2 {print $4}')
  base_avail=$(df -P -B1 "$base" | awk 'NR==2 {print $4}')
  ((avail >= size + 104857600 && base_avail >= 104857600)) || \
    fail 'insufficient space for the backup and staged binary'
}

snapshot_tree() {
  local source=$1 destination=$2
  mkdir -p "$(dirname "$destination")"
  cp -a -- "$source" "$destination" || fail "could not copy backup source: $source"
  diff -r -- "$source" "$destination" >/dev/null || \
    fail "backup verification failed: $source"
}

snapshot_installation() {
  snapshot_tree "$base" "$backup_dir/opt/baci"
  snapshot_tree "$state" "$backup_dir/var/lib/baci"
  if [[ -f $script_dir/sqlite_state.py ]]; then
    # Keep the original DB and its sidecars for byte-for-byte rollback, but
    # independently prove a consistent online-backup image before mutation.
    mkdir -p "$backup_dir/sqlite"
    python3 "$script_dir/sqlite_state.py" backup "$state/baci.db" "$backup_dir/sqlite/baci.db" >/dev/null || \
      fail 'could not create a consistent SQLite backup'
    python3 "$script_dir/sqlite_state.py" check "$backup_dir/var/lib/baci/baci.db" >/dev/null || \
      fail 'copied SQLite state is not consistent; refusing update'
  fi
  snapshot_tree "$unit_path" "$backup_dir/etc/systemd/system/baci.service"
  if [[ -d $dropin_dir ]]; then
    snapshot_tree "$dropin_dir" "$backup_dir/etc/systemd/system/baci.service.d"
  fi
  local enabled_state
  enabled_state=$(systemctl is-enabled baci.service 2>/dev/null || true)
  printf 'active=%s\nenabled=%s\ncreated=%s\n' "$service_was_active" "$enabled_state" \
    "$(date -Is)" >"$backup_dir/manifest"
  backup_ready=1
}

stage_binary() {
  work=$(mktemp -d "$base/.baci-update.XXXXXX")
  gzip -dc "$binary_gz" >"$work/baci.new"
  chmod 755 "$work/baci.new"
  "$work/baci.new" -h >/dev/null 2>&1 || fail 'new binary failed its executable smoke test'
  cp -a -- "$base/baci" "$work/baci.previous"
}

# The pdf.js runtime asset rides along with the package when present
# (new packages list it in SHA256SUMS, so verification already required
# the download). Older packages without it update exactly as before.
stage_pdf_resources() {
  local pdf_zip=$package_dir/books/pdf-resources.zip
  [[ -f $pdf_zip && ! -L $pdf_zip ]] || return 0
  cp -a -- "$pdf_zip" "$work/pdf-resources.zip"
}

install_pdf_resources() {
  [[ -f $work/pdf-resources.zip ]] || return 0
  if [[ ! -d $state/books ]]; then
    install -d -m700 -o "$service_user" "$state/books" || fail 'could not create the books directory'
  fi
  cp -f -- "$work/pdf-resources.zip" "$state/books/.pdf-resources.zip.new" || fail 'could not stage pdf-resources.zip'
  chmod 644 "$state/books/.pdf-resources.zip.new" || fail 'could not chmod pdf-resources.zip'
  mv -f -- "$state/books/.pdf-resources.zip.new" "$state/books/pdf-resources.zip" || fail 'could not install pdf-resources.zip'
}

replace_binary() {
  # The previous binary remains in work and in the verified backup. rename(2)
  # within /opt/baci makes the new executable visible atomically.
  mv -f -- "$work/baci.new" "$base/baci"
  binary_replaced=1
}

health_check() {
  curl --noproxy '*' --retry 4 --retry-connrefused --max-time 10 \
    --resolve "$host:$port:$connect" -fsS "https://$host:$port/" \
    -o "$work/health.html" && grep -q '/web/portal.css' "$work/health.html"
}

assert_preserved() {
  local source=$1 saved=$2
  cmp -s -- "$source" "$saved" || fail "preserved file changed unexpectedly: $source"
}

verify_preserved() {
  assert_preserved "$unit_path" "$backup_dir/etc/systemd/system/baci.service"
  assert_preserved "$state/cert.pem" "$backup_dir/var/lib/baci/cert.pem"
  assert_preserved "$state/key.pem" "$backup_dir/var/lib/baci/key.pem"
  if [[ -f $state/network.json ]]; then
    assert_preserved "$state/network.json" "$backup_dir/var/lib/baci/network.json"
  fi
  [[ -f $state/baci.db ]] || fail 'SQLite database disappeared during update'
  if [[ -f $script_dir/sqlite_state.py ]]; then
    python3 "$script_dir/sqlite_state.py" check "$state/baci.db" >/dev/null || fail 'SQLite database failed integrity checks after update'
  fi
}

# Save a pre-existing worker unit before the narrow render-resource repair.
# The core unit remains byte-preserved; the worker backup is used only if the
# update rolls back after changing those four directives.
snapshot_worker_unit() {
  [[ -e $worker_unit_path ]] || return 0
  snapshot_tree "$worker_unit_path" "$backup_dir/etc/systemd/system/baci-worker.service" || fail 'could not back up worker unit'
  worker_unit_backed_up=1
}

# Phase 2 added CPU, memory and I/O throttles to the worker after deferred
# FFmpeg work had been changed to use available cores without nice or pinned
# threads. Remove only the exact generated values to restore those conditions;
# custom units and every other directive are left untouched. Production timing
# still needs a separate benchmark.
reconcile_worker_render_limits() {
  grep -Eq '^Description=Baci worker \((film rendering, delivery, deferred jobs|delivery, deferred jobs)\)$' "$worker_unit_path" || return 0
  grep -q ' worker ' "$worker_unit_path" || return 0
  local temporary
  temporary=$(mktemp)
  sed -E '/^(CPUWeight=30|CPUQuota=200%|MemoryMax=1024M|IOWeight=10)[[:space:]]*$/d' \
    "$worker_unit_path" >"$temporary"
  if ! cmp -s -- "$temporary" "$worker_unit_path"; then
    worker_unit_changed=1
    cat "$temporary" >"$worker_unit_path" || {
      rm -f -- "$temporary"
      fail 'could not restore worker render resources'
    }
  fi
  rm -f -- "$temporary"
}

# Phase-2 worker unit: created beside an existing baci.service and derived
# from it (account, group, state, binary path). Existing generated workers
# receive only the render-resource repair above; the core unit is preserved.
ensure_worker_unit() {
  if [[ -e $worker_unit_path ]]; then
    reconcile_worker_render_limits
    return 0
  fi
  if [[ ! -f $unit_path ]]; then
    return 0
  fi
  local account group state_dir exec_bin
  account=$(sed -n 's/^User=//p' "$unit_path" | head -n1)
  group=$(sed -n 's/^Group=//p' "$unit_path" | head -n1)
  state_dir=$(sed -n 's/^WorkingDirectory=//p' "$unit_path" | head -n1)
  exec_bin=$(sed -n 's/^ExecStart=//p' "$unit_path" | head -n1)
  exec_bin=${exec_bin%% *}
  [[ -n $account && -n $state_dir && -n $exec_bin ]] || return 0
  [[ -n $group ]] || group=$account
  cat >"$worker_unit_path" <<UNIT
[Unit]
Description=Baci worker (delivery, deferred jobs)
After=network-online.target baci.service
Wants=network-online.target
PartOf=baci.service
StartLimitIntervalSec=60
StartLimitBurst=3

[Service]
Type=notify
NotifyAccess=main
WatchdogSec=30s
# A separate runtime directory prevents worker shutdown from removing the
# core's health socket.
RuntimeDirectory=baci-worker
RuntimeDirectoryMode=0755
User=$account
Group=$group
WorkingDirectory=$state_dir
ExecStart=$exec_bin worker -health-socket /run/baci-worker/worker-health.sock -watchdog-interval 10s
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
ReadWritePaths=$state_dir
UMask=0077
TasksMax=256
LimitNOFILE=4096

[Install]
WantedBy=multi-user.target
UNIT
  chmod 644 "$worker_unit_path"
  worker_created=1
}

restore_state() {
  # Build the restored tree beside the live state, then swap directories. The
  # failed tree is retained for diagnosis instead of being silently deleted.
  local parent backup temporary old
  parent=$(dirname "$state")
  backup=$backup_dir/var/lib/baci
  temporary=$(mktemp -d "$parent/.baci-state-restore.XXXXXX") || return 1
  rmdir "$temporary" || { rm -rf -- "$temporary"; return 1; }
  if ! cp -a -- "$backup" "$temporary"; then
    rm -rf -- "$temporary"
    return 1
  fi
  if [[ -f $script_dir/sqlite_state.py && -f $temporary/baci.db ]]; then
    if ! python3 "$script_dir/sqlite_state.py" check "$temporary/baci.db" >/dev/null; then
      rm -rf -- "$temporary"
      return 1
    fi
  fi
  old=$(mktemp -d "$parent/.baci-state-old.XXXXXX") || { rm -rf -- "$temporary"; return 1; }
  rmdir "$old" || { rm -rf -- "$temporary" "$old"; return 1; }
  if ! mv -- "$state" "$old"; then
    rm -rf -- "$temporary"
    return 1
  fi
  if mv -- "$temporary" "$state"; then
    printf 'Native update: failed state retained at %s\n' "$old" >&2
    return 0
  fi
  mv -- "$old" "$state" >/dev/null 2>&1 || true
  rm -rf -- "$temporary"
  return 1
}

rollback() {
  printf 'Native update: rolling back; backup is retained at %s\n' "$backup_dir" >&2
  local failed=0
  systemctl stop baci-worker.service >/dev/null 2>&1 || true
  systemctl stop baci.service >/dev/null 2>&1 || true
  if ((binary_replaced)); then
    if [[ -n $work && -f $work/baci.previous ]]; then
      mv -f -- "$work/baci.previous" "$base/baci" || {
        printf 'Native update: could not restore the previous binary; recover from %s with the service stopped\n' "$backup_dir" >&2
        failed=1
      }
    else
      printf 'Native update: previous binary copy is missing; recover from %s with the service stopped\n' "$backup_dir" >&2
      failed=1
    fi
  fi
  if ((backup_ready && state_changed)); then
    if ! restore_state; then
      printf 'Native update: automatic state restore failed; recover from %s before starting the old binary\n' "$backup_dir" >&2
      failed=1
    fi
  fi
  # A worker unit created by this update must not survive the rollback:
  # the previous binary has no `worker` subcommand and would run a second
  # full service from this unit. Restore a pre-existing unit if its narrow
  # render-resource repair was applied before the failure.
  if ((worker_created)); then
    systemctl disable baci-worker.service >/dev/null 2>&1 || true
    rm -f -- "$worker_unit_path" || failed=1
    systemctl daemon-reload >/dev/null 2>&1 || true
  elif ((worker_unit_changed && worker_unit_backed_up)); then
    if [[ -f $backup_dir/etc/systemd/system/baci-worker.service ]]; then
      cat "$backup_dir/etc/systemd/system/baci-worker.service" >"$worker_unit_path" || failed=1
    else
      printf 'Native update: worker-unit backup is missing; recover it from %s\n' "$backup_dir" >&2
      failed=1
    fi
    systemctl daemon-reload >/dev/null 2>&1 || true
  fi
  # Never start a mixture of an unrestored executable and restored state.
  if ((failed == 0 && service_was_active)); then
    systemctl start baci.service >/dev/null 2>&1 || {
      printf 'Native update: could not restart baci.service; inspect %s\n' "$backup_dir" >&2
      failed=1
    }
    if ((worker_was_active)); then
      systemctl start baci-worker.service >/dev/null 2>&1 || true
    fi
  fi
  ((failed == 0))
}

on_exit() {
  local rc=$?
  trap - EXIT
  set +e
  if ((rc != 0 && update_started && !committed)); then rollback; fi
  [[ -z $work ]] || rm -rf -- "$work"
  [[ -z $package_work ]] || rm -rf -- "$package_work"
  exit "$rc"
}

for cmd in gzip sha256sum ss stat systemctl curl findmnt tar du df python3 readlink find diff cp cmp mktemp flock openssl sed; do
  command -v "$cmd" >/dev/null || fail "missing $cmd"
done
trap on_exit EXIT
prepare_package
verify_package
check_installation
if ((package_signed)); then
  current_revision=$(read_installed_revision)
  ((package_revision > current_revision)) || fail "release revision $package_revision is not newer than installed revision $current_revision"
fi
if systemctl is-active --quiet baci.service; then service_was_active=1; else service_was_active=0; fi

if [[ $mode == --apply ]]; then
  [[ $EUID -eq 0 || -n $root ]] || fail 'root is required for --apply'
  [[ -n $root || -d /run/systemd/system ]] || fail 'systemd is required for --apply'
  if [[ -z $root ]]; then
    source /etc/os-release
    [[ $ID == ubuntu && $VERSION_ID == 24.04 && $(uname -m) == x86_64 ]] || \
      fail 'live update requires Ubuntu 24.04 amd64'
  fi
  check_service_idle
fi

if [[ $mode == --check ]]; then
  printf 'Preflight OK: existing native installation, package, unit, TLS paths and health-check settings checked. No changes made.\n'
  exit 0
fi

acquire_lock
prepare_backup_dir
update_started=1
# Phase-2 worker: record its state, stop it first (deferred delivery must not
# hold the database or the binary being replaced), then ensure the unit exists
# for the updated installation. The core unit itself is never rewritten.
if systemctl is-active --quiet baci-worker.service; then worker_was_active=1; fi
if ((service_was_active || worker_was_active)); then
  systemctl stop baci-worker.service >/dev/null 2>&1 || true
fi
snapshot_worker_unit
ensure_worker_unit
if ((worker_created || worker_unit_changed)); then
  systemctl daemon-reload || fail 'could not reload the worker unit after the render-resource repair'
fi
if ((service_was_active)); then
  systemctl stop baci.service || fail 'could not stop baci.service'
fi
snapshot_installation
stage_binary
stage_pdf_resources
state_changed=1
replace_binary
install_pdf_resources
service_start_attempted=1
systemctl start baci.service || fail 'updated baci.service did not start'
health_check || fail 'updated native HTTPS health check failed'
verify_preserved
write_installed_revision
if (( ! service_was_active )); then
  systemctl stop baci.service || fail 'could not restore the original inactive service state'
else
  systemctl is-active --quiet baci.service || fail 'updated baci.service is not active'
fi
# Bring the worker back before committing: strict when it was running
# before this update, best-effort when this update created the unit (the
# core is already verified healthy; a worker start problem is logged, not
# rolled back — its jobs are lease-protected either way).
if (( worker_was_active )); then
  systemctl start baci-worker.service || fail 'updated baci-worker.service did not start'
elif (( worker_created && service_was_active )); then
  systemctl enable baci-worker.service >/dev/null 2>&1 || true
  systemctl start baci-worker.service >/dev/null 2>&1 || \
    printf 'Native update: baci-worker.service did not start; inspect journalctl -u baci-worker.service\n' >&2
fi
committed=1
printf '\nNative update complete. Existing unit, TLS, network settings and SQLite state were preserved.\n'
printf 'Binary: %s\nBackup: %s\nService was %s before update; enabled state was not changed.\n' \
  "$base/baci" "$backup_dir" "$([[ $service_was_active == 1 ]] && printf active || printf inactive)"
