#!/usr/bin/env bash
# Staging tests for the school-plugin credential handoff; no live paths are used.
set -Eeuo pipefail
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
script=${BACI_NATIVE_SCHOOL_BRIDGE_SCRIPT:-$repo/release/native/school-bridge.sh}
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
root=$work/root
fakebin=$work/fakebin
mkdir -p "$root/opt/baci" "$root/var/lib/baci" "$root/etc/systemd/system" "$fakebin"
printf 'state-sentinel' >"$root/var/lib/baci/baci.db"
printf 'unit-sentinel' >"$root/etc/systemd/system/baci.service"
cat >"$root/opt/baci/baci" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$FAKE_LOG"
printf 'status-ok\n'
EOF
chmod +x "$root/opt/baci/baci"
cat >"$fakebin/systemctl" <<'EOF'
#!/usr/bin/env bash
case " $* " in
  *' --property=User '*) printf '%s\n' "$FAKE_USER" ;;
  *' --property=Group '*) printf '%s\n' "$FAKE_GROUP" ;;
  *) exit 1 ;;
esac
EOF
chmod +x "$fakebin/systemctl"
export BACI_NATIVE_ROOT=$root BACI_SYSTEMCTL=$fakebin/systemctl
export FAKE_USER=$(id -un) FAKE_GROUP=$(id -gn) FAKE_LOG=$work/commands.log
key=$(printf 'a%.0s' {1..64})
valid="$work/valid.json"
printf '{"url":"https://school.example.org/plugins/class-bridge.php","key":"%s"}\n' "$key" >"$valid"
bash "$script" --check <"$valid" >"$work/check.log"
grep -q 'no changes made' "$work/check.log"
[[ ! -e $root/etc/baci-native/school.json ]]
# Invalid input is rejected before an apply can create a credential.
printf '{"url":"http://school.example.org/plugins/class-bridge.php","key":"%s"}\n' "$key" >"$work/invalid.json"
if bash "$script" --apply <"$work/invalid.json" >"$work/invalid.log" 2>&1; then
  echo 'invalid bridge URL was accepted' >&2
  exit 1
fi
[[ ! -e $root/etc/baci-native/school.json ]]
bash "$script" --apply <"$valid" >"$work/apply.log"
[[ -f $root/etc/baci-native/school.json && ! -L $root/etc/baci-native/school.json ]]
[[ $(stat -c %a "$root/etc/baci-native/school.json") == 400 ]]
cmp "$root/var/lib/baci/baci.db" <(printf 'state-sentinel')
cmp "$root/etc/systemd/system/baci.service" <(printf 'unit-sentinel')
# The status command uses the existing binary and SQLite working directory.
bash "$script" --status >"$work/status.log"
grep -q 'status-ok' "$work/status.log"
grep -q -- '-school status' "$FAKE_LOG"
# A symlink at the credential destination is never followed.
rm -f "$root/etc/baci-native/school.json"
printf 'outside-sentinel' >"$work/outside"
ln -s "$work/outside" "$root/etc/baci-native/school.json"
if bash "$script" --apply <"$valid" >"$work/symlink.log" 2>&1; then
  echo 'symlink credential destination was accepted' >&2
  exit 1
fi
[[ $(cat "$work/outside") == outside-sentinel ]]
printf 'PASS school bridge: validation, private apply, preserved unit/state, status and symlink refusal\n'
