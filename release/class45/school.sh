#!/bin/bash
# One-shot import into private staging storage, outside the trial and legacy DBs.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 077
[[ $EUID == 0 && $(uname -sm) == 'Linux x86_64' && -f /etc/baci/portal.php ]] || { echo 'Requires root on an existing amd64 portal'; exit 1; }
exec 9>/run/baci-install.lock
flock -n 9 || exit 1
state=/var/lib/baci45-school-stage
[[ ! -L $state ]]
if [[ ! -d $state ]];then mkdir -m700 "$state";fi
[[ $(stat -c %u:%a "$state") == 0:700 ]]
cd "$state"
if [[ ${1:-} == status ]];then exec ./baci -school status;fi
tmp=$(mktemp -d);trap 'rm -rf "$tmp"' EXIT
curl --proto '=https' --proto-redir '=https' -fsSL --retry 2 https://raw.githubusercontent.com/Maxess/bacirat-function/33609fa0ae2f15afc321f44b18771b4afb9b9ff0/release/class45/baci-linux-amd64.gz -o "$tmp/baci.gz"
echo "55b3be9ad361bf8fc2840385763a254c7df7527a8c03a03fdd4f4c1c38212746  $tmp/baci.gz"|sha256sum -c -
gzip -dc "$tmp/baci.gz" >baci.new
chmod 700 baci.new
mv -fT baci.new baci
# Only the legacy config reader needs PHP. Never put the bridge key in argv.
runuser -u www-data -- php -r '$cfg=require "/etc/baci/portal.php";echo json_encode(["url"=>$cfg["url"],"key"=>$cfg["key"]],JSON_THROW_ON_ERROR);' | ./baci -school sync
