#!/usr/bin/env bash
# Staging tests for the non-destructive clean-VPS fresh-install path.
# The fake system commands keep this test unprivileged; the real native binary,
# release verifier, SQLite helper and openssl are still exercised.
set -Eeuo pipefail
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
installer=${BACI_NATIVE_TEST_INSTALLER:-$repo/release/native/fresh-install.sh}
package_dir=${BACI_NATIVE_TEST_PACKAGE_DIR:-$repo/release/native}
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
real_install=$(command -v install)
fakebin=$work/fakebin
mkdir -p "$fakebin"

cat >"$fakebin/systemctl" <<'EOF'
#!/usr/bin/env bash
set -u
printf '%s\n' "$*" >>"$FAKE_LOG"
cmd=${1:-}
unit=
case $cmd in
  cat|start|stop|enable|disable) unit=${2:-} ;;
  is-active)
    shift
    [[ ${1:-} == --quiet ]] && shift
    unit=${1:-}
    ;;
esac
case $cmd in
  cat)
    [[ -n $unit && -f $FAKE_ROOT/etc/systemd/system/$unit ]] || exit 1
    cat "$FAKE_ROOT/etc/systemd/system/$unit"
    ;;
  is-active) [[ -n $unit && -f $FAKE_ROOT/active/$unit ]] ;;
  start)
    [[ -z ${FAKE_START_FAIL:-} || $FAKE_START_FAIL != "$unit" ]] || exit 1
    mkdir -p "$FAKE_ROOT/active"
    touch "$FAKE_ROOT/active/$unit"
    ;;
  stop) [[ -z $unit ]] || rm -f "$FAKE_ROOT/active/$unit" ;;
  enable)
    mkdir -p "$FAKE_ROOT/enabled"
    touch "$FAKE_ROOT/enabled/$unit"
    ;;
  disable) [[ -z $unit ]] || rm -f "$FAKE_ROOT/enabled/$unit" ;;
  daemon-reload) : ;;
  *) exit 0 ;;
esac
EOF

cat >"$fakebin/curl" <<'EOF'
#!/usr/bin/env bash
set -u
printf '%s\n' "$*" >>"$FAKE_LOG"
out=
while [[ $# -gt 0 ]]; do
  if [[ $1 == -o ]]; then out=$2; shift 2; else shift; fi
done
[[ -z ${FAKE_CURL_FAIL:-} ]] || exit 1
[[ -n $out ]] || exit 1
printf '<html><link href="/web/portal.css"></html>\n' >"$out"
EOF

cat >"$fakebin/ss" <<'EOF'
#!/usr/bin/env bash
set -u
printf '%s\n' "$*" >>"$FAKE_LOG"
if [[ ${FAKE_SS_BUSY_TCP:-} == 1 && " $* " == *' -ltn '* ]]; then
  printf 'LISTEN 0 0 0.0.0.0:443 0.0.0.0:*\n'
fi
if [[ ${FAKE_SS_BUSY_UDP:-} == 1 && " $* " == *' -lun '* ]]; then
  printf 'UNCONN 0 0 0.0.0.0:18969 0.0.0.0:*\n'
fi
exit 0
EOF

cat >"$fakebin/useradd" <<'EOF'
#!/usr/bin/env bash
set -u
printf 'useradd %s\n' "$*" >>"$FAKE_LOG"
mkdir -p "$FAKE_ROOT"
touch "$FAKE_ROOT/account-created"
EOF
cat >"$fakebin/userdel" <<'EOF'
#!/usr/bin/env bash
set -u
printf '%s\n' "$*" >>"$FAKE_LOG"
rm -f "$FAKE_ROOT/account-created"
EOF
cat >"$fakebin/id" <<'EOF'
#!/usr/bin/env bash
set -u
if [[ ${1:-} == baci ]]; then
  [[ -f $FAKE_ROOT/account-created ]]
  exit
fi
exec /usr/bin/id "$@"
EOF
cat >"$fakebin/runuser" <<'EOF'
#!/usr/bin/env bash
set -u
printf '%s\n' "$*" >>"$FAKE_LOG"
[[ ${1:-} == -u ]] || exit 1
shift 2
[[ ${1:-} == -- ]] && shift
exec "$@"
EOF
cat >"$fakebin/install" <<'EOF'
#!/usr/bin/env bash
set -u
printf '%s\n' "$*" >>"$FAKE_LOG"
# The test runs unprivileged. Strip only ownership options; all modes, paths,
# content copies and directory creation remain the real install(1) behavior.
args=()
while [[ $# -gt 0 ]]; do
  case $1 in
    -o|-g) shift 2 ;;
    *) args+=("$1"); shift ;;
  esac
done
exec "$REAL_INSTALL" "${args[@]}"
EOF
cat >"$fakebin/chown" <<'EOF'
#!/usr/bin/env bash
# The unprivileged staging test has no baci account; ownership is covered by
# the unit template and the real install(1) commands instead.
exit 0
EOF
cat >"$fakebin/findmnt" <<'EOF'
#!/usr/bin/env bash
exit 1
EOF
cat >"$fakebin/ffmpeg" <<'EOF'
#!/usr/bin/env bash
set -u
printf '%s\n' "$*" >>"$FAKE_LOG"
if [[ ${1:-} == -hide_banner && ${2:-} == -encoders ]]; then
  if [[ -z ${FAKE_FFMPEG_BROKEN:-} || -f $FAKE_ROOT/ffmpeg-ready ]]; then
    printf ' V....D libx264              libx264 H.264/MPEG-4 AVC codec\n'
  fi
  exit 0
fi
exit 1
EOF
cat >"$fakebin/apt-get" <<'EOF'
#!/usr/bin/env bash
set -u
printf 'apt-get %s\n' "$*" >>"$FAKE_LOG"
[[ -z ${FAKE_APT_FAIL:-} ]] || exit 1
if [[ ${1:-} == install ]]; then touch "$FAKE_ROOT/ffmpeg-ready"; fi
exit 0
EOF
chmod +x "$fakebin"/*

# A real, hostname-matching certificate and unencrypted key.
mkdir -p "$work/tls"
openssl req -x509 -newkey rsa:2048 -nodes -days 2 \
  -subj '/CN=school.example.org' \
  -addext 'subjectAltName=DNS:school.example.org' \
  -keyout "$work/tls/privkey.pem" -out "$work/tls/fullchain.pem" \
  >/dev/null 2>&1
chmod 600 "$work/tls/privkey.pem"

# Wrapper and launcher help are available without touching the host.
bash "$repo/release/native/install.sh" --fresh --help | grep -q 'Fresh installation only'
bash "$repo/release/native/fresh-install-from-github.sh" --help | grep -q 'fresh-install.sh'
if BACI_NATIVE_REF='bad..ref' bash "$repo/release/native/fresh-install-from-github.sh" --check >/dev/null 2>&1; then
  echo 'expected invalid launcher ref refusal' >&2; exit 1
fi

root=
log=
make_root() {
  local name=$1
  root=$work/$name/root
  log=$work/$name/system.log
  mkdir -p "$root/etc/systemd/system" "$root/run/lock" "$root/opt" "$root/var/lib" "$(dirname "$log")"
  : >"$log"
}

run_fresh() {
  local -a package_environment
  if [[ -n ${BACI_NATIVE_TEST_ARCHIVE:-} ]]; then
    package_environment=(BACI_NATIVE_ARCHIVE="$BACI_NATIVE_TEST_ARCHIVE" BACI_NATIVE_PUBLIC_KEY="$BACI_NATIVE_TEST_PUBLIC_KEY")
  else
    package_environment=(BACI_NATIVE_PACKAGE_DIR="$package_dir" BACI_NATIVE_ALLOW_UNSIGNED=1)
  fi
  env FAKE_ROOT="$root" FAKE_LOG="$log" REAL_INSTALL="$real_install" \
    FAKE_CURL_FAIL="${FAKE_CURL_FAIL:-}" FAKE_START_FAIL="${FAKE_START_FAIL:-}" \
    FAKE_SS_BUSY_TCP="${FAKE_SS_BUSY_TCP:-}" FAKE_SS_BUSY_UDP="${FAKE_SS_BUSY_UDP:-}" \
    FAKE_FFMPEG_BROKEN="${FAKE_FFMPEG_BROKEN:-}" FAKE_APT_FAIL="${FAKE_APT_FAIL:-}" \
    BACI_NATIVE_ROOT="$root" BACI_NATIVE_PATH="$fakebin:/usr/bin:/bin" \
    "${package_environment[@]}" \
    bash "$installer" --host school.example.org \
    --cert "$work/tls/fullchain.pem" --key "$work/tls/privkey.pem" "$@"
}

assert_no_target() {
  [[ ! -e $root/opt/baci && ! -L $root/opt/baci ]]
  [[ ! -e $root/var/lib/baci && ! -L $root/var/lib/baci ]]
  [[ ! -e $root/etc/systemd/system/baci.service && ! -L $root/etc/systemd/system/baci.service ]]
  [[ ! -e $root/etc/systemd/system/baci-worker.service && ! -L $root/etc/systemd/system/baci-worker.service ]]
  [[ ! -e $root/account-created ]]
}
assert_clean_target() {
  assert_no_target
  ! grep -Eq '^(stop|disable|useradd|apt-get)( |$)' "$log"
}

# Read-only preflight succeeds without creating a target, account or backup.
make_root check
run_fresh --check >"$work/check.log"
grep -q 'Fresh preflight OK' "$work/check.log"
assert_clean_target check
[[ ! -e $work/check/backup ]]

# An existing destination is refused without cleanup touching a sentinel.
make_root existing
mkdir -p "$root/opt/baci"
printf 'do-not-delete' >"$root/opt/baci/sentinel"
if run_fresh --check >"$work/existing.log" 2>&1; then
  echo 'expected existing destination refusal' >&2; exit 1
fi
grep -q 'fresh destination already exists' "$work/existing.log"
[[ $(cat "$root/opt/baci/sentinel") == do-not-delete ]]
! grep -Eq '^(stop|disable|useradd|apt-get)( |$)' "$log"

# A wrong confirmation and busy ports fail before apt/account/target changes.
make_root confirmation
if run_fresh --apply --confirm WRONG --backup-dir "$work/confirmation/backup" >"$work/confirmation.log" 2>&1; then
  echo 'expected confirmation refusal' >&2; exit 1
fi
assert_clean_target confirmation
[[ ! -e $work/confirmation/backup ]]
make_root busy
if FAKE_SS_BUSY_TCP=1 run_fresh --apply --confirm INSTALL_NATIVE --backup-dir "$work/busy/backup" >"$work/busy.log" 2>&1; then
  echo 'expected busy-port refusal' >&2; exit 1
fi
assert_clean_target busy
[[ ! -e $work/busy/backup ]]

# FFmpeg is a prerequisite in preflight, and --install-deps is never run by a
# read-only check or by a denied apply.
make_root ffmpeg-check
if FAKE_FFMPEG_BROKEN=1 run_fresh --check >"$work/ffmpeg-check.log" 2>&1; then
  echo 'expected FFmpeg prerequisite refusal' >&2; exit 1
fi
assert_clean_target ffmpeg-check
make_root ffmpeg-denied
if FAKE_FFMPEG_BROKEN=1 run_fresh --apply --install-deps --confirm WRONG --backup-dir "$work/ffmpeg-denied/backup" >"$work/ffmpeg-denied.log" 2>&1; then
  echo 'expected denied FFmpeg apply refusal' >&2; exit 1
fi
assert_clean_target ffmpeg-denied

# A checksum-valid but corrupt PDF runtime is rejected before target changes.
if [[ -z ${BACI_NATIVE_TEST_ARCHIVE:-} ]]; then
  make_root bad-pdf
  bad_package=$work/bad-package
  mkdir -p "$bad_package/books"
  cp "$repo/release/native/baci-linux-amd64.gz" "$bad_package/"
  cp "$repo/release/native/books/pdf-resources.zip" "$bad_package/books/"
  printf 'not a zip archive' >"$bad_package/books/pdf-resources.zip"
  (cd "$bad_package" && sha256sum baci-linux-amd64.gz books/pdf-resources.zip >SHA256SUMS)
  saved_package=$package_dir
  package_dir=$bad_package
  if run_fresh --check >"$work/bad-pdf.log" 2>&1; then
    echo 'expected corrupt PDF runtime refusal' >&2; exit 1
  fi
  package_dir=$saved_package
  grep -q 'PDF runtime archive is corrupt or incomplete' "$work/bad-pdf.log"
  assert_clean_target bad-pdf
fi

# Successful apply uses the real native binary to create a fresh administrator,
# verifies SQLite, installs both units and starts both services. A signed archive
# additionally records its verified revision.
make_root success
FAKE_FFMPEG_BROKEN=1 run_fresh --apply --install-deps --confirm INSTALL_NATIVE \
  --backup-dir "$work/success/backup" >"$work/success.log"
grep -q 'Fresh native installation complete' "$work/success.log"
[[ -x $root/opt/baci/baci ]]
[[ -f $root/var/lib/baci/baci.db ]]
[[ -f $root/var/lib/baci/books/pdf-resources.zip ]]
[[ -f $root/var/lib/baci/cert.pem && -f $root/var/lib/baci/key.pem ]]
[[ -f $root/etc/systemd/system/baci.service && -f $root/etc/systemd/system/baci-worker.service ]]
[[ -f $root/active/baci.service && -f $root/active/baci-worker.service ]]
grep -q -- '-origin https://school.example.org -listen :443 -udp 18969' "$root/etc/systemd/system/baci.service"
grep -q 'baci worker ' "$root/etc/systemd/system/baci-worker.service"
! grep -Eq '^(CPUWeight=30|CPUQuota=200%|MemoryMax=1024M|IOWeight=10)$' "$root/etc/systemd/system/baci-worker.service"
grep -Eq '^password=[0-9a-f]{32}$' "$work/success/backup/initial-admin.txt"
python3 "$repo/release/native/sqlite_state.py" check "$root/var/lib/baci/baci.db" >/dev/null
if [[ -n ${BACI_NATIVE_TEST_ARCHIVE:-} ]]; then
  grep -q '"format":"baci-native-installed/1"' "$root/var/lib/baci/native-release.json"
fi
# The dependency installation path was used only after confirmation.
grep -q '^apt-get install ' "$log"

# A failed health check rolls back only files created by this installer and
# preserves the diagnostic backup, rather than touching a pre-existing stack.
make_root rollback
if FAKE_CURL_FAIL=1 run_fresh --apply --confirm INSTALL_NATIVE --backup-dir "$work/rollback/backup" >"$work/rollback.log" 2>&1; then
  echo 'expected health-check failure' >&2; exit 1
fi
grep -q 'fresh native HTTPS health check failed' "$work/rollback.log"
assert_no_target
[[ -f $work/rollback/backup/initial-admin.txt ]]

payload=unsigned-directory
if [[ -n ${BACI_NATIVE_TEST_ARCHIVE:-} ]]; then payload=signed-archive; fi
printf 'PASS native clean-VPS fresh install (%s): read-only preflight, safety refusals, dependency gate, core/worker, credentials and rollback\n' "$payload"
