#!/usr/bin/env bash
# Validate or install the school plugin's URL/key handoff for native baci.
# This script never prints the shared key and never changes baci.service.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 077
fail() { printf 'School bridge: %s\n' "$*" >&2; exit 1; }
usage() {
  cat <<'EOF'
Usage:
  bash school-bridge.sh --check < school.json
  bash school-bridge.sh --apply < school.json
  bash school-bridge.sh --status

--check validates stdin without changes. --apply installs the private
/etc/baci-native/school.json for an existing native installation; it does not
restart the service or modify its unit, database, TLS or network settings.
--status prints snapshot counts only. The JSON contains exactly url and key.
BACI_NATIVE_ROOT and BACI_SYSTEMCTL are staging/test facilities only.
EOF
}
[[ $# -eq 1 ]] || { usage >&2; exit 2; }
mode=$1
case $mode in
  --check|--apply|--status) ;;
  -h|--help) usage; exit 0 ;;
  *) usage >&2; exit 2 ;;
esac
# BACI_NATIVE_ROOT is a staging/test facility, like the native update script.
# Live use must leave it unset so all paths remain on the native machine.
root=${BACI_NATIVE_ROOT:-}
if [[ -n $root && ( $root != /* || $root == / ) ]]; then
  fail 'BACI_NATIVE_ROOT must be an absolute staging root other than /'
fi
p() { if [[ -n $root ]]; then printf '%s%s' "$root" "$1"; else printf '%s' "$1"; fi; }
etc=$(p /etc/baci-native)
binary=$(p /opt/baci/baci)
state=$(p /var/lib/baci)
if [[ $mode == --status ]]; then
  [[ $EUID -eq 0 || -n $root ]] || fail 'status requires root on the native machine'
  [[ -x $binary && -d $state ]] || fail 'existing native installation not found'
  cd "$state"
  exec "$binary" -school status
fi
command -v python3 >/dev/null || fail 'python3 is required'
tmp=$(mktemp)
new=
cleanup() {
  rm -f -- "$tmp"
  if [[ -n $new ]]; then rm -f -- "$new"; fi
}
trap cleanup EXIT
# Bound the input before parsing; the key is never included in an error message.
head -c 8193 >"$tmp"
[[ $(stat -c %s "$tmp") -le 8192 ]] || fail 'configuration exceeds 8192 bytes'
if ! python3 - "$tmp" <<'PY'
import json
import re
import sys
from urllib.parse import urlsplit

path = sys.argv[1]
def pairs(items):
    result = {}
    for key, value in items:
        if key in result:
            raise ValueError('duplicate field')
        result[key] = value
    return result
try:
    with open(path, 'rb') as source:
        raw = source.read()
    if len(raw) > 8192:
        raise ValueError('too large')
    value = json.loads(raw, object_pairs_hook=pairs)
    if type(value) is not dict or set(value) != {'url', 'key'}:
        raise ValueError('expected exactly url and key')
    url, key = value['url'], value['key']
    if type(url) is not str or type(key) is not str:
        raise ValueError('wrong field type')
    if any(c.isspace() or ord(c) < 32 or ord(c) == 127 for c in url):
        raise ValueError('invalid URL')
    parsed = urlsplit(url)
    _ = parsed.port  # Validate the port as Go's URL parser does.
    if (parsed.scheme != 'https' or not parsed.hostname or
            parsed.username is not None or parsed.password is not None or parsed.fragment):
        raise ValueError('invalid bridge URL')
    if re.fullmatch(r'[A-Fa-f0-9]{64}', key) is None:
        raise ValueError('invalid shared key')
except Exception:
    # Do not echo the input: it contains the shared secret.
    sys.exit(1)
with open(path, 'w', encoding='utf-8') as output:
    json.dump(value, output, separators=(',', ':'))
    output.write('\n')
PY
then
  fail 'invalid JSON; expected an HTTPS url and a 64-character hexadecimal key'
fi
[[ $mode == --check ]] && { printf 'School bridge configuration OK; no changes made.\n'; exit 0; }
[[ $EUID -eq 0 || -n $root ]] || fail '--apply requires root on the native machine'
[[ -x $binary && -d $state ]] || fail 'existing native installation not found'
systemctl_cmd=${BACI_SYSTEMCTL:-systemctl}
account=$("$systemctl_cmd" show baci.service --property=User --value)
group=$("$systemctl_cmd" show baci.service --property=Group --value)
[[ $account =~ ^[a-z_][a-z0-9_.-]*$ && $account != root ]] || fail 'baci.service must have a non-root User'
[[ $group =~ ^[a-z_][a-z0-9_.-]*$ ]] || fail 'baci.service must have a valid Group'
id "$account" >/dev/null 2>&1 || fail 'service User does not exist'
getent group "$group" >/dev/null || fail 'service Group does not exist'
[[ ! -L $etc ]] || fail 'native credential directory must not be a symlink'
mkdir -p "$etc"
if [[ $EUID -eq 0 ]]; then chown root:root "$etc"; fi
chmod 755 "$etc"
target=$etc/school.json
[[ ! -L $target && ! -d $target ]] || fail 'refusing to replace a non-regular credential path'
new=$(mktemp "$etc/.school.json.XXXXXX")
owner=()
if [[ $EUID -eq 0 ]]; then owner=(-o "$account" -g "$group"); fi
install -m400 "${owner[@]}" "$tmp" "$new"
mv -fT "$new" "$target"
new=
printf 'Private school bridge credential installed. Restart baci.service, then use /admin/settings to sync.\n'
