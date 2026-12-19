#!/usr/bin/env bash
# Staging tests for the non-destructive native existing-install update path.
set -Eeuo pipefail
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
installer=${BACI_NATIVE_TEST_INSTALLER:-$repo/release/native/install.sh}
package_dir=${BACI_NATIVE_TEST_PACKAGE_DIR:-$repo/release/native}
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
fakebin=$work/fakebin
mkdir -p "$fakebin"

cat >"$fakebin/systemctl" <<'EOF'
#!/usr/bin/env bash
set -u
printf '%s\n' "$*" >>"$FAKE_LOG"
case ${1:-} in
  is-active) [[ -f $FAKE_ROOT/active ]] ;;
  is-enabled) printf 'enabled\n' ;;
  stop) rm -f "$FAKE_ROOT/active" ;;
  start)
    [[ -z ${FAKE_START_FAIL:-} ]] || exit 1
    touch "$FAKE_ROOT/active"
    ;;
  cat) cat "$FAKE_ROOT/etc/systemd/system/baci.service" ;;
  show) printf '%s\n' "$FAKE_ROOT/etc/systemd/system/baci.service" ;;
  *) exit 0 ;;
esac
EOF
cat >"$fakebin/curl" <<'EOF'
#!/usr/bin/env bash
set -u
out=
while [[ $# -gt 0 ]]; do
  if [[ $1 == -o ]]; then out=$2; shift 2; else shift; fi
done
[[ -z ${FAKE_CURL_FAIL:-} ]] || exit 1
[[ -n $out ]] || exit 1
printf '<html>/web/portal.css</html>\n' >"$out"
EOF
cat >"$fakebin/ss" <<'EOF'
#!/usr/bin/env bash
if [[ -n ${FAKE_SS_BUSY:-} ]]; then printf 'ESTAB 0 0 127.0.0.1:18443 127.0.0.1:50000\n'; fi
exit 0
EOF
cat >"$fakebin/findmnt" <<'EOF'
#!/usr/bin/env bash
exit 1
EOF
chmod +x "$fakebin"/*

root=
log=
make_fixture() {
  local name=$1
  root=$work/$name/root
  log=$work/$name/systemctl.log
  mkdir -p "$root/opt/baci" "$root/var/lib/baci/books" \
    "$root/var/lib/baci/movies" "$root/var/lib/baci/journal" \
    "$root/etc/systemd/system" "$(dirname "$log")"
  cp /bin/true "$root/opt/baci/baci"
  printf 'old-db-sentinel' >"$root/var/lib/baci/baci.db"
  printf 'cert-sentinel' >"$root/var/lib/baci/cert.pem"
  printf 'key-sentinel' >"$root/var/lib/baci/key.pem"
  printf '{"SharedUDP":18969,"PublicIP":"192.0.2.10"}\n' >"$root/var/lib/baci/network.json"
  printf 'book-data' >"$root/var/lib/baci/books/book.pdf"
  printf 'movie-data' >"$root/var/lib/baci/movies/movie.mp4"
  printf 'job-data' >"$root/var/lib/baci/journal/job.json"
  cat >"$root/etc/systemd/system/baci.service" <<'EOF'
[Unit]
Description=Baci native test
[Service]
Type=simple
User=baci
Group=baci
WorkingDirectory=/var/lib/baci
ExecStart=/opt/baci/baci -origin https://school.example.org:18443 -listen :18443 -udp 18969 -network-config /var/lib/baci/network.json
[Install]
WantedBy=multi-user.target
EOF
  touch "$root/active"
  cp -a "$root/var/lib/baci" "$work/$name/expected-state"
  cp -a "$root/etc/systemd/system/baci.service" "$work/$name/expected-unit"
  cp -a "$root/opt/baci/baci" "$work/$name/expected-binary"
}

run_update() {
  env FAKE_ROOT="$root" FAKE_LOG="$log" \
    FAKE_CURL_FAIL="${FAKE_CURL_FAIL:-}" FAKE_START_FAIL="${FAKE_START_FAIL:-}" \
    FAKE_SS_BUSY="${FAKE_SS_BUSY:-}" \
    BACI_NATIVE_ROOT="$root" BACI_NATIVE_PATH="$fakebin:/usr/bin:/bin" \
    BACI_NATIVE_PACKAGE_DIR="$package_dir" \
    bash "$installer" --update "$@"
}

assert_unchanged() {
  diff -r "$work/$1/expected-state" "$root/var/lib/baci" >/dev/null
  cmp "$work/$1/expected-unit" "$root/etc/systemd/system/baci.service"
  cmp "$work/$1/expected-binary" "$root/opt/baci/baci"
}

# Read-only preflight must not touch the installation or create a backup.
make_fixture check
run_update --check >"$work/check.log"
grep -q 'Preflight OK' "$work/check.log"
assert_unchanged check
[[ ! -e $work/check/backup ]]

# A successful update changes only the executable and retains a verified backup.
make_fixture success
run_update --apply --confirm UPDATE_NATIVE --backup-dir "$work/success/backup" >"$work/success.log"
grep -q 'Native update complete' "$work/success.log"
diff -r "$work/success/expected-state" "$root/var/lib/baci" >/dev/null
cmp "$work/success/expected-unit" "$root/etc/systemd/system/baci.service"
cmp "$work/success/expected-binary" "$work/success/backup/opt/baci/baci"
gzip -dc "$package_dir/baci-linux-amd64.gz" | sha256sum >"$work/new-binary.sha"
sha256sum "$root/opt/baci/baci" | awk '{print $1"  baci-linux-amd64"}' >"$work/installed-binary.sha"
[[ $(awk '{print $1}' "$work/new-binary.sha") == $(awk '{print $1}' "$work/installed-binary.sha") ]]
[[ -f $root/active ]]
! grep -Eq '^(disable|enable)( |$)' "$log"
! find "$root/opt/baci" -maxdepth 1 -name '.baci-update.*' | grep -q .

# A failed health check restores the old executable, state and active state.
make_fixture rollback
if FAKE_CURL_FAIL=1 run_update --apply --confirm UPDATE_NATIVE --backup-dir "$work/rollback/backup" >"$work/rollback.log" 2>&1; then
  echo 'expected health-check failure' >&2
  exit 1
fi
grep -q 'rolling back' "$work/rollback.log"
assert_unchanged rollback
[[ -f $root/active ]]
[[ -f $work/rollback/backup/var/lib/baci/baci.db ]]

# An originally inactive service is started only for the check and stopped again.
make_fixture inactive
rm -f "$root/active"
run_update --apply --confirm UPDATE_NATIVE --backup-dir "$work/inactive/backup" >"$work/inactive.log"
[[ ! -e $root/active ]]
diff -r "$work/inactive/expected-state" "$root/var/lib/baci" >/dev/null

# Busy connections and an incorrect confirmation are refused before changes.
make_fixture busy
if FAKE_SS_BUSY=1 run_update --apply --confirm UPDATE_NATIVE --backup-dir "$work/busy/backup" >"$work/busy.log" 2>&1; then
  echo 'expected busy-connection refusal' >&2
  exit 1
fi
assert_unchanged busy
[[ ! -e $work/busy/backup ]]
make_fixture confirmation
if run_update --apply --confirm WRONG --backup-dir "$work/confirmation/backup" >"$work/confirmation.log" 2>&1; then
  echo 'expected confirmation refusal' >&2
  exit 1
fi
assert_unchanged confirmation
[[ ! -e $work/confirmation/backup ]]

# Symlinked state is not recursively backed up or modified.
make_fixture symlink
ln -s /tmp "$root/var/lib/baci/books-link"
if run_update --check >"$work/symlink.log" 2>&1; then
  echo 'expected symlink refusal' >&2
  exit 1
fi
grep -q 'symlinks are not supported' "$work/symlink.log"

printf 'PASS native existing-install update: preflight, preservation, backup, rollback, inactive state and safety refusals\n'
