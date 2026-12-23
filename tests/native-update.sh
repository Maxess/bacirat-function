#!/usr/bin/env bash
# Staging tests for the non-destructive native existing-install update path.
set -Eeuo pipefail
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
installer=${BACI_NATIVE_TEST_INSTALLER:-$repo/release/native/install.sh}
package_dir=${BACI_NATIVE_TEST_PACKAGE_DIR:-$repo/release/native}
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
expected_package=$package_dir
expected_revision=
if [[ -n ${BACI_NATIVE_TEST_ARCHIVE:-} ]]; then
  expected_package=$work/expected-package
  result=$(python3 "$repo/release/native/verify_release.py" verify-archive "$BACI_NATIVE_TEST_ARCHIVE" \
    --public-key "$BACI_NATIVE_TEST_PUBLIC_KEY" --output-dir "$expected_package")
  expected_revision=${result#revision=}
  [[ $result == revision=* && -n $expected_revision ]]
fi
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
cat >"$fakebin/diff" <<'EOF'
#!/usr/bin/env bash
if [[ -n ${FAKE_SNAPSHOT_FAIL:-} && " $* " == *" $FAKE_ROOT/etc/systemd/system/baci.service "* ]]; then
  exit 1
fi
exec /usr/bin/diff "$@"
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
  python3 - "$root/var/lib/baci/baci.db" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
con.execute('PRAGMA foreign_keys=ON')
con.execute('CREATE TABLE fixture(parent TEXT PRIMARY KEY, child TEXT REFERENCES parent(id))')
con.execute('CREATE TABLE parent(id TEXT PRIMARY KEY)')
con.execute('INSERT INTO parent VALUES (?)', ('original',))
con.commit()
con.close()
PY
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

make_worker_fixture() {
  local name=$1
  make_fixture "$name"
  cat >"$root/etc/systemd/system/baci-worker.service" <<'EOF'
[Unit]
Description=Baci worker (film rendering, delivery, deferred jobs)
[Service]
Type=notify
User=baci
Group=baci
WorkingDirectory=/var/lib/baci
ExecStart=/opt/baci/baci worker -health-socket /run/baci-worker/worker-health.sock
CPUWeight=30
CPUQuota=200%
MemoryMax=1024M
IOWeight=10
Environment=BACI_CUSTOM_RENDER_SENTINEL=keep
EOF
  cp -a "$root/etc/systemd/system/baci-worker.service" "$work/$name/original-worker-unit"
}

run_update() {
  local -a package_environment
  if [[ -n ${BACI_NATIVE_TEST_ARCHIVE:-} ]]; then
    package_environment=(BACI_NATIVE_ARCHIVE="$BACI_NATIVE_TEST_ARCHIVE" BACI_NATIVE_PUBLIC_KEY="$BACI_NATIVE_TEST_PUBLIC_KEY")
  else
    # The old directory fixture is explicitly a legacy compatibility case;
    # signed archives never use this opt-in.
    package_environment=(BACI_NATIVE_PACKAGE_DIR="$package_dir" BACI_NATIVE_ALLOW_UNSIGNED=1)
  fi
  env FAKE_ROOT="$root" FAKE_LOG="$log" \
    FAKE_CURL_FAIL="${FAKE_CURL_FAIL:-}" FAKE_START_FAIL="${FAKE_START_FAIL:-}" \
    FAKE_SS_BUSY="${FAKE_SS_BUSY:-}" FAKE_SNAPSHOT_FAIL="${FAKE_SNAPSHOT_FAIL:-}" \
    BACI_NATIVE_ROOT="$root" BACI_NATIVE_PATH="$fakebin:/usr/bin:/bin" \
    "${package_environment[@]}" \
    bash "$installer" --update "$@"
}

expect_success_state() {
  # The updater intentionally installs the packaged PDF runtime. Signed
  # updates also advance the installed revision exactly once.
  if [[ -f $expected_package/books/pdf-resources.zip ]]; then
    cp "$expected_package/books/pdf-resources.zip" "$work/$1/expected-state/books/pdf-resources.zip"
  fi
  if [[ -n ${BACI_NATIVE_TEST_ARCHIVE:-} ]]; then
    printf '{"format":"baci-native-installed/1","revision":%s}\n' "$expected_revision" >"$work/$1/expected-state/native-release.json"
    chmod 600 "$work/$1/expected-state/native-release.json"
  fi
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

# A successful update changes the executable and intended packaged assets and retains a verified backup.
make_fixture success
expect_success_state success
run_update --apply --confirm UPDATE_NATIVE --backup-dir "$work/success/backup" >"$work/success.log"
grep -q 'Native update complete' "$work/success.log"
diff -r "$work/success/expected-state" "$root/var/lib/baci" >/dev/null
cmp "$work/success/expected-unit" "$root/etc/systemd/system/baci.service"
cmp "$work/success/expected-binary" "$work/success/backup/opt/baci/baci"
gzip -dc "$expected_package/baci-linux-amd64.gz" | sha256sum >"$work/new-binary.sha"
sha256sum "$root/opt/baci/baci" | awk '{print $1"  baci-linux-amd64"}' >"$work/installed-binary.sha"
[[ $(awk '{print $1}' "$work/new-binary.sha") == $(awk '{print $1}' "$work/installed-binary.sha") ]]
[[ -f $root/active ]]
! grep -Eq '^(disable|enable)( |$)' "$log"
! find "$root/opt/baci" -maxdepth 1 -name '.baci-update.*' | grep -q .

# A generated Phase-2 worker is reconciled narrowly, and systemd is reloaded
# so the removed resource limits actually take effect. Custom settings survive.
make_worker_fixture worker-success
expect_success_state worker-success
run_update --apply --confirm UPDATE_NATIVE --backup-dir "$work/worker-success/backup" >"$work/worker-success.log"
! grep -Eq '^(CPUWeight=30|CPUQuota=200%|MemoryMax=1024M|IOWeight=10)$' "$root/etc/systemd/system/baci-worker.service"
grep -q '^Environment=BACI_CUSTOM_RENDER_SENTINEL=keep$' "$root/etc/systemd/system/baci-worker.service"
grep -q '^daemon-reload$' "$log"
cmp "$work/worker-success/expected-unit" "$root/etc/systemd/system/baci.service"
diff -r "$work/worker-success/expected-state" "$root/var/lib/baci" >/dev/null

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

# The worker repair is backed up before the installation snapshot. If that
# snapshot fails, the original worker unit is restored even though the general
# installation backup is not ready yet.
make_worker_fixture worker-rollback
if FAKE_SNAPSHOT_FAIL=1 run_update --apply --confirm UPDATE_NATIVE --backup-dir "$work/worker-rollback/backup" >"$work/worker-rollback.log" 2>&1; then
  echo 'expected worker-repair snapshot failure' >&2
  exit 1
fi
cmp "$work/worker-rollback/original-worker-unit" "$root/etc/systemd/system/baci-worker.service"
assert_unchanged worker-rollback
[[ -f $root/active ]]

# An originally inactive service is started only for the check and stopped again.
make_fixture inactive
expect_success_state inactive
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

if [[ -n ${BACI_NATIVE_TEST_ARCHIVE:-} ]]; then
  # A signed archive cannot be replayed against the revision it installed.
  make_fixture replay
  run_update --apply --confirm UPDATE_NATIVE --backup-dir "$work/replay/backup" >"$work/replay-first.log"
  cp -a "$root/var/lib/baci" "$work/replay/after-state"
  cp "$root/opt/baci/baci" "$work/replay/after-binary"
  cp "$root/etc/systemd/system/baci.service" "$work/replay/after-unit"
  if run_update --check >"$work/replay.log" 2>&1; then
    echo 'expected signed revision replay to be refused' >&2
    exit 1
  fi
  diff -r "$work/replay/after-state" "$root/var/lib/baci" >/dev/null
  cmp "$work/replay/after-binary" "$root/opt/baci/baci"
  cmp "$work/replay/after-unit" "$root/etc/systemd/system/baci.service"

  # A package older than the installed revision is also a read-only refusal.
  make_fixture downgrade
  downgrade_revision=$((expected_revision + 1))
  printf '{"format":"baci-native-installed/1","revision":%s}\n' "$downgrade_revision" >"$root/var/lib/baci/native-release.json"
  chmod 600 "$root/var/lib/baci/native-release.json"
  rm -rf "$work/downgrade/expected-state"
  cp -a "$root/var/lib/baci" "$work/downgrade/expected-state"
  if run_update --check >"$work/downgrade.log" 2>&1; then
    echo 'expected downgrade to be refused' >&2
    exit 1
  fi
  assert_unchanged downgrade
fi

printf 'PASS native existing-install update: preflight, preservation, backup, rollback, inactive state, replay/downgrade and safety refusals\n'
