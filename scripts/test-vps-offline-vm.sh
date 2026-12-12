#!/usr/bin/env bash
# Maintainer/CI only: install the actual delivered tarball in a fresh Ubuntu VM,
# with QEMU SLIRP set to restrict=on. In auto mode a separate local CA
# actually validates the TLS-ALPN-01 challenge without contacting the Internet.
set -euo pipefail
archive=$(realpath "$1")
mode=${2:-files}
ram=${3:-4096}
scenario=${5:-default}
capacity=${6:-}
original=${7:-}
swap_mib=${8:-0}
# Release transport QA: exercise the separately shipped helper and launcher,
# and close UDP on two external browser peers, using the exact release payload.
resilience=${BACI_QA_RESILIENCE:-0}
school_captures=${BACI_QA_SCHOOL_CAPTURES:-}
school_plan=${BACI_QA_SCHOOL_PLAN:-0}
vm_baseline=${BACI_QA_BASELINE:-minimal}
provider=${BACI_QA_PROVIDER:-telegram}
[[ "$school_plan" == 0 || "$school_plan" == 1 ]]
[[ "$vm_baseline" == minimal || "$vm_baseline" == noble-ga-server ]]
[[ "$provider" == telegram || "$provider" == bale || "$provider" == rubika ]]
if [[ "$vm_baseline" == noble-ga-server ]]; then
    [[ "$scenario" == compact && "$ram" == 1024 && "$mode" == files && "$swap_mib" == 0 ]]
fi
if [[ "$resilience" == 1 ]]; then
    [[ "$scenario" == compact && "$mode" == files && "$ram" == 512 && "$swap_mib" == 512 && -z ${4:-} && -z "$capacity" ]]
    [[ -x "${BACI_QA_CHROMIUM:?}" && -d "${BACI_QA_PLAYWRIGHT:?}" ]]
fi
[[ "$swap_mib" == 0 || "$swap_mib" == 512 ]]
[[ "$scenario" == default || "$scenario" == compact || "$scenario" == upgrade || "$scenario" == capacity-update ]]
if [[ "$scenario" == upgrade || "$scenario" == capacity-update ]]; then original=$(realpath "$original"); fi
if [[ "$scenario" == capacity-update ]]; then [[ "$mode" == files && "$ram" == 4096 && -z "$capacity" ]]; fi
if [[ -n "$capacity" ]]; then capacity=$(realpath "$capacity"); fi
[[ "$mode" == files || "$mode" == auto ]]
[[ "$ram" == 512 || "$ram" == 1024 || "$ram" == 3072 || "$ram" == 4096 ]]
cpus=2
profile=full
if [[ "$ram" == 512 || "$ram" == 1024 ]]; then cpus=1; profile=live; fi
if [[ "$ram" == 3072 ]]; then cpus=3; profile=full; fi
if [[ "$scenario" == compact ]]; then profile=compact; fi
if [[ "$scenario" == upgrade ]]; then profile=live; fi
if [[ "$scenario" == compact || "$scenario" == upgrade ]]; then test "$ram" != 4096; fi
vm_affinity=()
if [[ "$school_plan" == 1 ]]; then
    # Model the announced package on a pinned 3-vCPU/3-GiB KVM guest. Keep the
    # external WebRTC driver on a distinct host CPU, never inside the guest.
    [[ "$school_captures" =~ ^(0|3)$ && -x "$capacity" && "$ram" == 3072 && "$mode" == files \
        && "$scenario" == default && "$swap_mib" == 0 && "$resilience" == 0 && "$vm_baseline" == minimal \
        && "$provider" == telegram && -r /dev/kvm && -w /dev/kvm && -z ${4:-} ]]
    mapfile -t host_cpus < <(python3 -c 'import os; print(*sorted(os.sched_getaffinity(0)), sep="\n")')
    (( ${#host_cpus[@]} >= 4 ))
    vm_affinity=(taskset -c "${host_cpus[0]},${host_cpus[1]},${host_cpus[2]}")
    VM_BENCH_CLIENT_CPUS="${host_cpus[3]}"
    printf 'QA_SCHOOL_PLAN_CI guest_cpu_affinity=%s fixture_cpu_affinity=%s\n' "${vm_affinity[2]}" "$VM_BENCH_CLIENT_CPUS"
elif [[ -n "$school_captures" ]]; then
    # Historical 2-vCPU comparisons use their original 4096-MiB guest shape.
    [[ "$school_captures" =~ ^(0|3|9)$ && -x "$capacity" && "$ram" == 4096 && "$mode" == files \
        && "$scenario" == default && "$swap_mib" == 0 && "$resilience" == 0 && "$vm_baseline" == minimal \
        && "$provider" == telegram && -r /dev/kvm && -w /dev/kvm && -z ${4:-} ]]
    mapfile -t host_cpus < <(python3 -c 'import os; print(*sorted(os.sched_getaffinity(0)), sep="\n")')
    (( ${#host_cpus[@]} >= 4 ))
    vm_affinity=(taskset -c "${host_cpus[0]},${host_cpus[1]}")
    VM_BENCH_CLIENT_CPUS="${host_cpus[2]},${host_cpus[3]}"
    printf 'QA_SCHOOL_CI guest_cpu_affinity=%s fixture_cpu_affinity=%s\n' "${vm_affinity[2]}" "$VM_BENCH_CLIENT_CPUS"
fi
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
work=$(mktemp -d)
port=22131
vm_pid=
test_network=
cleanup() {
    local rc=$?
    trap - EXIT
    if (( rc != 0 )); then
        echo 'VM rehearsal failed. Diagnostic tail (synthetic environment only):' >&2
        tail -20 "$work/serial.log" 2>/dev/null || true
        if [[ -n "$vm_pid" ]]; then
            vm 'tail -6 rejected.log preflight.log 2>/dev/null || true; grep -E "^(MemTotal|MemAvailable|SwapTotal):" /proc/meminfo; grep ^oom_kill /proc/vmstat; sudo journalctl -k --no-pager -g "oom-kill|Out of memory" -o cat; sudo journalctl --no-pager -n 16 -u "school-classroom-*" -o cat; sudo journalctl --no-pager -n 12 -u baci-qa-acme -o cat; sudo journalctl --no-pager -n 8 -u baci-qa-pebble -o cat' || true
        fi
    fi
    if [[ -n "$vm_pid" ]]; then
        kill "$vm_pid" 2>/dev/null || true
        wait "$vm_pid" 2>/dev/null || true
    fi
    if [[ -n "$test_network" ]]; then
        sudo ip netns del "$test_network" || true
        sudo rm -f "/etc/netns/$test_network/hosts"
        sudo rmdir "/etc/netns/$test_network" || true
    fi
    rm -rf "$work"
    exit "$rc"
}
trap cleanup EXIT
vm() { ssh -i "$work/ssh" -F /dev/null -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=4 -p "$port" vpsqa@127.0.0.1 "$@"; }
send() { scp -i "$work/ssh" -F /dev/null -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -P "$port" "$@" vpsqa@127.0.0.1:; }
wait_vm() {
    for attempt in $(seq 1 60); do
        if vm 'cloud-init status --wait >/dev/null' 2>/dev/null; then return; fi
        sleep 2
    done
    return 1
}
image=ubuntu-24.04-minimal-cloudimg-amd64.img
base=https://cloud-images.ubuntu.com/minimal/releases/noble/release
scheme='=https'
if [[ "$vm_baseline" == noble-ga-server ]]; then
    image=ubuntu-24.04-server-cloudimg-amd64.img
    # Canonical's historical image host is HTTP-only. Authenticate its
    # checksum with the stock Ubuntu cloud-image keyring *before* booting,
    # then require the reviewed, pinned SHA-256 of this release image too.
    base=http://cloud-images-archive.ubuntu.com/releases/noble/release-20240423
    scheme='=http,https'
fi
fetch_image() {
    curl --disable -fSsL --proto "$scheme" --proto-redir '=https' --connect-timeout 15 --max-time 240 --retry 2 "$base/$1" -o "$2"
}
fetch_image SHA256SUMS "$work/images.sha256"
if [[ "$vm_baseline" == noble-ga-server ]]; then
    fetch_image SHA256SUMS.gpg "$work/images.sha256.gpg"
    gpgv --keyring /usr/share/keyrings/ubuntu-cloudimage-keyring.gpg "$work/images.sha256.gpg" "$work/images.sha256"
fi
expected=$(awk -v name="*$image" '$2 == name {print $1}' "$work/images.sha256")
[[ "$expected" =~ ^[a-f0-9]{64}$ ]]
if [[ "$vm_baseline" == noble-ga-server ]]; then
    [[ "$expected" == 32a9d30d18803da72f5936cf2b7b9efcb4d0bb63c67933f17e3bdfd1751de3f3 ]]
fi
fetch_image "$image" "$work/base.img"
printf '%s  %s\n' "$expected" "$work/base.img" | sha256sum --check --strict
printf 'VM baseline Ubuntu 24.04 (%s) SHA-256: %s\n' "$vm_baseline" "$expected"
ssh-keygen -q -t ed25519 -N '' -f "$work/ssh"
cat > "$work/user-data" <<EOF_USER
#cloud-config
users:
  - name: vpsqa
    shell: /bin/bash
    lock_passwd: true
    sudo: ALL=(ALL) NOPASSWD:ALL
    ssh_authorized_keys:
      - $(cat "$work/ssh.pub")
package_update: false
package_upgrade: false
EOF_USER
printf 'instance-id: baci-offline-qa\nlocal-hostname: classroom-qa\n' > "$work/meta-data"
cloud-localds "$work/seed.img" "$work/user-data" "$work/meta-data"
disk_size=24G
if [[ "$school_plan" == 1 ]]; then disk_size=50G; fi
qemu-img create -q -f qcow2 -F qcow2 -b "$work/base.img" "$work/vm.img" "$disk_size"
accel=(-accel tcg -cpu max)
if [[ -r /dev/kvm && -w /dev/kvm ]]; then accel=(-accel kvm -cpu host); fi
extra_nic=()
if [[ -n "$capacity" || "$resilience" == 1 ]]; then
    test_network=baci-vps-recording
    sudo ip netns add "$test_network"
    sudo mkdir -p "/etc/netns/$test_network"
    printf '%s\n' '127.0.0.1 localhost' '192.0.0.9 media.example.test classroom-new.example.com' '172.30.124.2 school.example.test' \
        | sudo tee "/etc/netns/$test_network/hosts" >/dev/null
    sudo ip netns exec "$test_network" ip tuntap add dev qatap mode tap user "$(id -u)"
    sudo ip netns exec "$test_network" ip addr add 172.30.124.2/29 dev qatap
    sudo ip netns exec "$test_network" ip link set lo up
    sudo ip netns exec "$test_network" ip link set qatap up
    # Open TAP once and inherit only its fd into QEMU; QEMU's SSH hostfwd
    # remains in the runner's original network, with SLIRP restrict=on.
    cat > "$work/tap-launch.py" <<'PY_TAP'
import fcntl, os, struct, sys
import socket
import subprocess

script = """
import fcntl, os, socket, struct, sys
from array import array
with socket.socket(fileno=int(sys.argv[1])) as sock:
    with open('/dev/net/tun', 'r+b', buffering=0) as tap:
        fcntl.ioctl(tap, 0x400454ca, struct.pack('16sH', b'qatap', 0x1002))
        sock.sendmsg([b'T'], [(socket.SOL_SOCKET, socket.SCM_RIGHTS, array('i', [tap.fileno()]))])
"""
# sudo normally closes inherited fds. A private Unix listener passes the TAP fd
# back across the namespace boundary, without executing QEMU as root.
address = os.path.join(os.path.dirname(__file__), 'tapsock')
listener = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
listener.bind(address)
listener.listen(1)
listener.settimeout(8)
connector = script.replace('with socket.socket(fileno=int(sys.argv[1])) as sock:',
    'with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as sock:\n    sock.connect(sys.argv[1])')
subprocess.run(['sudo', 'ip', 'netns', 'exec', 'baci-vps-recording', 'python3', '-c', connector, address], check=True, timeout=6)
with listener.accept()[0] as sock:
    _, ancillary, _, _ = sock.recvmsg(1, socket.CMSG_SPACE(4))
listener.close()
assert len(ancillary) == 1 and ancillary[0][:2] == (socket.SOL_SOCKET, socket.SCM_RIGHTS)
fd, = struct.unpack('i', ancillary[0][2])
os.set_inheritable(fd, True)
os.execvp(sys.argv[1], sys.argv[1:] + ['-netdev', f'tap,id=qa-tap,fd={fd}', '-device', 'virtio-net-pci,netdev=qa-tap,mac=52:54:00:12:34:57'])
PY_TAP
    extra_nic=(python3 "$work/tap-launch.py")
fi
printf 'VM accelerator: %s\n' "${accel[*]}"
"${extra_nic[@]}" "${vm_affinity[@]}" qemu-system-x86_64 "${accel[@]}" -m "$ram" -smp "$cpus" -display none -monitor none -serial file:"$work/serial.log" \
    -drive file="$work/vm.img",if=virtio,format=qcow2 -drive file="$work/seed.img",if=virtio,format=raw,readonly=on \
    -netdev user,id=nic,restrict=on,hostfwd=tcp:127.0.0.1:$port-:22 -device virtio-net-pci,netdev=nic &
vm_pid=$!
# These synthetic keys are never bundled or published.
openssl req -x509 -newkey rsa:2048 -nodes -days 4 -subj '/CN=Baci offline QA root only' \
    -keyout "$work/ca.key" -out "$work/qa.crt" >/dev/null 2>&1
targets=(school)
if [[ "$mode" == auto ]]; then targets+=(acme); else targets+=(media); fi
for target in "${targets[@]}"; do
    name="$target.example.test"
    if [[ "$target" == acme ]]; then name=acme-v02.api.letsencrypt.org; fi
    openssl req -new -newkey rsa:2048 -nodes -subj "/CN=$name" \
        -keyout "$work/$target.key" -out "$work/$target.csr" >/dev/null 2>&1
    san="DNS:$name"
    if [[ "$target" == school && -n "$capacity" ]]; then
        # Only trusted by this throwaway VM. Provider API names are mapped to
        # the isolated TAP fixture; no requests are sent to real group APIs.
        case "$provider" in
            bale) san+=',DNS:tapi.bale.ai' ;;
            rubika) san+=',DNS:botapi.rubika.ir,DNS:upload.rubika.ir' ;;
        esac
    fi
    printf 'subjectAltName=%s\nextendedKeyUsage=serverAuth\n' "$san" > "$work/$target.ext"
    openssl x509 -req -days 3 -in "$work/$target.csr" -CA "$work/qa.crt" -CAkey "$work/ca.key" -CAcreateserial \
        -extfile "$work/$target.ext" -out "$work/$target.pem" >/dev/null 2>&1
done
wait_vm
if [[ "$scenario" == upgrade || "$scenario" == capacity-update ]]; then
    cp -- "$archive" "$work/recorder-candidate.tar.gz"
    send "$work/recorder-candidate.tar.gz"
    archive=$original
fi
send "$archive" "$work/qa.crt" "$work/school.pem" "$work/school.key" "$root/tests/fixtures/vps-offline-peer.py"
if [[ "$resilience" == 1 ]]; then send "$root/install-vps.sh" "$root/scripts/prepare-vps-swap.sh"; fi
if [[ -n ${4:-} ]]; then
    install -m 0755 "$4" "$work/vps-live-media"
    send "$work/vps-live-media"
fi
if [[ "$mode" == files ]]; then
    send "$work/media.pem" "$work/media.key"
else
    # These test CAs and the DNS responder are never shipped in the bundle.
    pebble_version=v2.10.3
    for item in pebble pebble-challtestsrv; do
        name="$item-linux-amd64.tar.gz"
        url="https://github.com/letsencrypt/pebble/releases/download/$pebble_version/$name"
        case "$item" in
          pebble) digest=7e33cf3e426b67e9e647c44e8cc91683caa8ab331f7a99e5e27fcee291c4c7e2 ;;
          pebble-challtestsrv) digest=00b2c5ef525cd8ad56cda898a7cac6169a10b0fd3f2a7456fe0cec92e7b36cb6 ;;
        esac
        curl -fSsL --retry 3 "$url" -o "$work/$name"
        printf '%s  %s\n' "$digest" "$work/$name" | sha256sum --check
        mkdir "$work/$item-payload"
        tar xzf "$work/$name" -C "$work/$item-payload"
        binary=$(find "$work/$item-payload" -type f -name "$item" -print -quit)
        if [[ -z "$binary" ]]; then binary=$(find "$work/$item-payload" -type f -name "$item-linux-amd64" -print -quit); fi
        [[ -n "$binary" ]]
        install -m 755 "$binary" "$work/$item"
    done
    send "$work/pebble" "$work/pebble-challtestsrv" "$work/acme.pem" "$work/acme.key" "$root/tests/fixtures/vps-acme-gateway.py"
fi
vm "ARCHIVE=$(basename "$archive") MODE=$mode RAM=$ram PROFILE=$profile SCENARIO=$scenario QA_SWAP_MIB=$swap_mib QA_RESILIENCE=$resilience QA_BASELINE=$vm_baseline QA_SCHOOL_PLAN=$school_plan bash -s" <<'GUEST'
set -Eeuo pipefail
trap 'echo "VM guest failure at line $LINENO: $BASH_COMMAND" >&2' ERR
installed_packages() {
    dpkg-query -W -f='${db:Status-Status}\t${binary:Package}\t${Version}\n' \
        | awk -F '\t' '$1 == "installed" {print $2 "\t" $3}' | LC_ALL=C sort
}
if [[ "$QA_BASELINE" == noble-ga-server ]]; then
    installed_packages > installed.before
    for expected in 'systemd-resolved 255.4-1ubuntu8' 'libpam-systemd 255.4-1ubuntu8' \
            'libdbus-1-3 1.14.10-4ubuntu4' 'libglib2.0-0t64 2.80.0-6ubuntu1' 'python3 3.12.3-0ubuntu1'; do
        read -r package version <<< "$expected"
        actual=$(dpkg-query -W -f='${Version}' "$package")
        if [[ "$actual" != "$version" ]]; then
            echo "QA_APT Expected $package=$version on the dated GA image; found $actual." >&2
            exit 1
        fi
    done
    echo 'QA_APT Dated Noble Server VM matches the old systemd, D-Bus, GLib and Python base versions.'
fi
if [[ "$QA_RESILIENCE" == 1 ]]; then
    sha256sum /etc/fstab > fstab.before
    sysctl -n vm.overcommit_memory > prep-overcommit.before
    grep -Eq '^SwapTotal: +0 kB$' /proc/meminfo
    sudo bash prepare-vps-swap.sh --check | grep -Fq swap=would_create
    test ! -e /var/lib/baci-vps-swap
    grep -Eq '^SwapTotal: +0 kB$' /proc/meminfo
    sudo bash prepare-vps-swap.sh --apply | grep -Fq 'swap=ready size_mib=512 persistent=yes'
    sudo bash prepare-vps-swap.sh --apply | grep -Fq swap=unchanged
    sha256sum -c fstab.before
    sysctl -n vm.overcommit_memory | cmp prep-overcommit.before -
    echo 'QA_RESILIENCE managed swap applied offline; precheck read-only, rerun unchanged.'
elif (( QA_SWAP_MIB )); then
    sudo install -m 0600 /dev/null /var/tmp/baci-qa.swap
    sudo fallocate -l "${QA_SWAP_MIB}M" /var/tmp/baci-qa.swap
    sudo mkswap /var/tmp/baci-qa.swap >/dev/null
    sudo swapon /var/tmp/baci-qa.swap
    echo '/var/tmp/baci-qa.swap none swap sw 0 0' | sudo tee -a /etc/fstab >/dev/null
fi
sysctl -n vm.overcommit_memory > overcommit.before
read -r total swap < <(awk '/^MemTotal:/{m=$2} /^SwapTotal:/{s=$2} END {print m,s}' /proc/meminfo)
printf 'VM memory: provisioned=%s MiB visible=%s KiB swap=%s KiB\n' "$RAM" "$total" "$swap"
if [[ "$RAM" != 4096 ]]; then
    test "$total" -le "$((RAM * 1024))"
    if (( QA_SWAP_MIB )); then test "$swap" -ge 512000; else test "$swap" -eq 0; fi
fi
awk '$1 == "oom_kill" {print $2}' /proc/vmstat > oom.before
test "$(cat oom.before)" = 0
python3 - <<'PY'
import socket
try:
    with socket.create_connection(('1.1.1.1', 443), 2):
        raise SystemExit('VM must not have outbound network access')
except OSError:
    print('No VM Internet egress before install')
PY
sudo install -m 0644 qa.crt /usr/local/share/ca-certificates/baci-qa.crt
sudo update-ca-certificates >/dev/null
# No public DNS. The synthetic CA sees the advertised IPv4 through a private route.
media=media.example.test
if [[ "$MODE" == auto ]]; then media=classroom-new.example.com; fi
printf '%s\n' "$media" > qa-media
printf '192.0.0.9 %s\n' "$media" | sudo tee -a /etc/hosts >/dev/null
sudo ip netns add schoolqa
sudo ip link add vpsqa0 type veth peer name schoolqa0 netns schoolqa
sudo ip addr add 172.30.123.1/29 dev vpsqa0
# LiveKit binds its UDP mux to non-loopback interfaces. Put the advertised
# address on the test WAN, not on lo, so ICE exercises the real UDP socket.
sudo ip addr add 192.0.0.9/32 dev vpsqa0
sudo ip link set vpsqa0 up
sudo ip netns exec schoolqa ip addr add 172.30.123.2/29 dev schoolqa0
sudo ip netns exec schoolqa ip link set schoolqa0 up
sudo ip netns exec schoolqa ip link set lo up
sudo ip netns exec schoolqa ip route add 192.0.0.9/32 via 172.30.123.1
printf '172.30.123.2 school.example.test\n' | sudo tee -a /etc/hosts >/dev/null
chmod 600 school.key
sha256sum /etc/apt/sources.list.d/* > apt.before
sysctl -n kernel.apparmor_restrict_unprivileged_userns > apparmor.before
tar xzf "$ARCHIVE"
installer=(sudo bash baci-classroom-vps-offline/install.sh --site https://school.example.test/campus --media "$media" --ipv4 192.0.0.9)
if [[ "$SCENARIO" == compact ]] && ! grep -Fq '"recording_by_default": true' baci-classroom-vps-offline/BUILD.json; then
    installer+=(--profile compact)  # Rehearsals against a historical installer.
fi
if [[ "$PROFILE" == live ]]; then
    if "${installer[@]}" --check --profile full > rejected.log 2>&1; then exit 1; fi
    grep -Fq 'use --profile live' rejected.log
    dpkg-query -W -f='${binary:Package} ${db:Status-Abbrev}\n' ffmpeg python3-venv > render-debs.before 2>/dev/null || true
    installer+=(--profile live)
fi
if [[ "$MODE" == files ]]; then
    mv media.pem fullchain.pem
    mv media.key privkey.pem
    chmod 600 privkey.pem
else
    test ! -e fullchain.pem && test ! -e privkey.pem
    # Refuse wrong DNS or unreachable ACME before any application path is written.
    if "${installer[@]}" --check --ipv4 192.0.0.10 > rejected.log 2>&1; then exit 1; fi
    grep -Fq 'Media DNS is not ready' rejected.log
    sudo ip netns exec schoolqa ip addr add 172.30.123.3/29 dev schoolqa0
    printf '172.30.123.3 acme-v02.api.letsencrypt.org\n' | sudo tee -a /etc/hosts >/dev/null
    if "${installer[@]}" --check > rejected.log 2>&1; then exit 1; fi
    grep -Fq 'Cannot reach the trusted Let' rejected.log
    test ! -e /etc/school-classroom
    # The production Let's Encrypt endpoint is mapped to a disposable CA only
    # inside this guest. No ACME validation bypass, no insecure HTTPS flags.
    chmod 700 pebble pebble-challtestsrv
    chmod 600 acme.key
    cat > pebble.json <<'ACME'
{"pebble":{"listenAddress":"127.0.0.1:14000","managementListenAddress":"172.30.123.3:15000","certificate":"acme.pem","privateKey":"acme.key","httpPort":80,"tlsPort":443,"retryAfter":{"authz":1,"order":1},"profiles":{"default":{"description":"isolated VPS QA","validityPeriod":2592000}}}}
ACME
    ip_bin=$(command -v ip)
    sudo systemd-run --quiet --unit=baci-qa-dns --property=WorkingDirectory="$PWD" "$ip_bin" netns exec schoolqa \
        "$PWD/pebble-challtestsrv" -http01= -https01= -tlsalpn01= -doh= -dnsserver=127.0.0.1:8053 \
        -management=127.0.0.1:8055 -defaultIPv4=192.0.0.9 -defaultIPv6=
    sudo systemd-run --quiet --unit=baci-qa-pebble --property=WorkingDirectory="$PWD" --setenv=PEBBLE_VA_NOSLEEP=1 \
        "$ip_bin" netns exec schoolqa "$PWD/pebble" -config pebble.json -dnsserver 127.0.0.1:8053
    sudo systemd-run --quiet --unit=baci-qa-acme --property=WorkingDirectory="$PWD" "$ip_bin" netns exec schoolqa \
        /usr/bin/python3 "$PWD/vps-acme-gateway.py" qa.crt acme.pem acme.key
    python3 - <<'PY_QA'
import json, ssl, time, urllib.request
from pathlib import Path
ctx = ssl.create_default_context(cafile='qa.crt')
client = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=ctx))
endpoint = 'https://acme-v02.api.letsencrypt.org'
for attempt in range(18):
    try:
        # Wait for both listeners; one becoming ready does not imply the other is ready.
        with client.open(endpoint + ':15000/roots/0', timeout=2) as reply:
            data = reply.read(8192)
        with client.open(endpoint + '/directory', timeout=2) as reply:
            directory = json.load(reply)
        assert data.startswith(b'-----BEGIN CERTIFICATE-----')
        assert directory['newOrder'].startswith(endpoint + '/')
        Path('pebble-issuer.crt').write_bytes(data)
        print('Test-only ACME directory and issuer root are ready.')
        break
    except (OSError, ValueError) as error:
        if attempt == 17:
            raise SystemExit('Test CA did not become ready: ' + str(error))
        time.sleep(1)
PY_QA
    sudo install -m 0644 pebble-issuer.crt /usr/local/share/ca-certificates/baci-qa-acme-issuer.crt
    sudo update-ca-certificates >/dev/null
fi
if [[ "$QA_RESILIENCE" == 1 ]]; then
    # No WAN route, no downloads, no profile/TLS flags. A verified local bundle
    # should pick recording, and automatically recognise the valid local PEMs.
    launcher=(bash ./install-vps.sh --bundle "$ARCHIVE" --site https://school.example.test/campus
              --media "$media" --ipv4 192.0.0.9)
    "${launcher[@]}" --check | tee launcher.log
    grep -Fq 'archive_sha256=ok' launcher.log
    grep -Fq 'preflight=ok tls=files profile=compact' launcher.log
    test ! -e /etc/school-classroom && test ! -e /run/baci-vps-install.lock
    echo 'QA_RESILIENCE offline launcher selected compact recording and local HTTPS files.'
fi
sha256sum /var/lib/dpkg/status > dpkg.before
"${installer[@]}" --check | tee preflight.log
sha256sum --check dpkg.before
grep -Fq "preflight=ok tls=$MODE profile=$PROFILE ram_kib=$total" preflight.log
if [[ "$QA_BASELINE" == noble-ga-server ]]; then
    grep -Fq 'apt_plan=ok (read-only; no packages were changed)' preflight.log
    echo 'QA_APT Real GA preflight passed without modifying dpkg state.'
fi
test ! -e /var/lib/school-classroom-https
if [[ "$MODE" == auto ]] && sudo journalctl --no-pager -u baci-qa-acme -o cat | grep -F '"POST '; then
    echo 'Read-only ACME preflight unexpectedly submitted a write.' >&2
    exit 1
fi
cp baci-classroom-vps-offline/requirements.lock original.lock
printf '\ncorrupted\n' >> baci-classroom-vps-offline/requirements.lock
if "${installer[@]}" > rejected.log 2>&1; then exit 1; fi
grep -Fq 'Bundle integrity check failed' rejected.log
mv original.lock baci-classroom-vps-offline/requirements.lock
if [[ "$MODE" == files ]]; then
    if "${installer[@]}" --check --key school.key > rejected.log 2>&1; then exit 1; fi
    grep -Fq 'does not match' rejected.log
else
    if "${installer[@]}" --check --tls files > rejected.log 2>&1; then exit 1; fi
    grep -Fq 'TLS files are incomplete' rejected.log
fi
sudo mkdir /opt/school-classroom
printf 'do not modify' | sudo tee /opt/school-classroom/foreign.txt >/dev/null
if "${installer[@]}" > rejected.log 2>&1; then exit 1; fi
sudo grep -Fq 'do not modify' /opt/school-classroom/foreign.txt
sudo rm /opt/school-classroom/foreign.txt
sudo rmdir /opt/school-classroom
if [[ "$QA_RESILIENCE" == 1 ]]; then
    "${launcher[@]}" | tee installation.log
    grep -Fq 'archive_sha256=ok' installation.log
    echo 'QA_RESILIENCE local launcher completed the compact install without Internet.'
else
    "${installer[@]}" | tee installation.log
fi
grep -Fq "installation=ok tls=$MODE profile=$PROFILE" installation.log
if [[ "$QA_SCHOOL_PLAN" == 1 ]]; then
    sudo /usr/bin/python3 -IB - <<'PY_PLAN_VM'
import json, os, shutil, tarfile
from pathlib import Path
state = json.loads(Path('/etc/school-classroom/offline-vps.json').read_text())
with tarfile.open('recorder-candidate.tar.gz') as candidate:
    build = json.loads(candidate.extractfile('baci-classroom-vps-offline/BUILD.json').read())
mem_kib = int(next(line.split()[1] for line in Path('/proc/meminfo').read_text().splitlines() if line.startswith('MemTotal:')))
disk = shutil.disk_usage('/')
assert state['version'] == build['version'] and state['profile'] == 'full', state
assert os.cpu_count() == 3, os.cpu_count()
assert 2_500_000 <= mem_kib <= 3_072 * 1024, mem_kib
assert disk.total >= 40 * 1024**3, disk.total
print(f"QA_SCHOOL_PLAN_VM vps={state['version']} profile={state['profile']} vcpus={os.cpu_count()} ram_mib={mem_kib/1024:.0f} disk_gib={disk.total/1024**3:.1f} swap_kib={int(next(line.split()[1] for line in Path('/proc/meminfo').read_text().splitlines() if line.startswith('SwapTotal:')))}")
PY_PLAN_VM
fi
if [[ "$QA_BASELINE" == noble-ga-server ]]; then
    installed_packages > installed.after
    python3 - <<'PY_PACKAGES'
from pathlib import Path
import subprocess


def inventory(file):
    return dict(row.split('\t') for row in Path(file).read_text().splitlines())


before, after = inventory('installed.before'), inventory('installed.after')
removed = sorted(before.keys() - after.keys())
if removed:
    raise SystemExit(f'GA VM lost installed packages: {removed}')
updates = {name: (old, after[name]) for name, old in before.items() if old != after[name]}
for name, (old, new) in updates.items():
    if name in ('systemd', 'systemd-resolved', 'libpam-systemd', 'openssh-server') or name.startswith('linux-image'):
        raise SystemExit(f'Unexpected GA base service/kernel upgrade: {name} {old} -> {new}')
    subprocess.run(['dpkg', '--compare-versions', new, 'gt', old], check=True)
print(f'QA_APT GA install preserved all {len(before)} installed packages ({len(updates)} updated, none downgraded).')
PY_PACKAGES
    test -z "$(sudo dpkg --audit)"
    sudo apt-get -q check
    systemctl is-active dbus.service systemd-resolved.service
fi
sudo grep -Fq 'includes: [192.0.0.9/32]' /etc/school-classroom/livekit.yaml
ss -Hlnu | grep -F '192.0.0.9:7882' >/dev/null
sha256sum --check apt.before
sysctl -n kernel.apparmor_restrict_unprivileged_userns | cmp apparmor.before -
test "$(stat -c '%a:%U' Baci-VPS-pairing.json)" = 600:vpsqa
test "$(sudo stat -c '%a:%U' /etc/school-classroom/site-pairing.json)" = 600:root
sudo cmp /etc/school-classroom/site-pairing.json Baci-VPS-pairing.json
units=(school-classroom-{sfu,https,admission}.service)
private=(/etc/school-classroom/{livekit.yaml,admission.json,site-pairing.json,offline-vps.json})
if [[ "$PROFILE" != live ]]; then
    grep -Fq renderer_mp4=ok installation.log
    sudo -u school-recorder test ! -r /etc/school-classroom/site-pairing.json
    sudo -u school-recorder test ! -r /etc/school-classroom/tls/privkey.pem
    sudo -u school-classroom-tls test ! -r /etc/school-classroom-recorder.json
    units+=(school-classroom-recorder.service)
    private+=(/etc/school-classroom-recorder.json)
else
    grep -Fq recorder=not_installed installation.log
    for path in /opt/school-classroom-recorder /var/lib/school-classroom-recorder /etc/school-classroom-recorder.json \
        /etc/apparmor.d/school-classroom-chromium /etc/systemd/system/school-classroom-{recorder,postprocess}.service; do
        sudo test ! -e "$path"
    done
    if getent passwd school-recorder >/dev/null; then exit 1; fi
    dpkg-query -W -f='${binary:Package} ${db:Status-Abbrev}\n' ffmpeg python3-venv > render-debs.after 2>/dev/null || true
    cmp render-debs.before render-debs.after
fi
if [[ "$MODE" == auto ]]; then
    test ! -e fullchain.pem && test ! -e privkey.pem
    test ! -d /etc/school-classroom/tls
    sudo test "$(sudo stat -c '%a:%U' /var/lib/school-classroom-https)" = 700:school-classroom-tls
    # Port 80 is still free after the real TLS-ALPN-01 issuance.
    sudo python3 -c 'import socket; s=socket.socket(); s.bind(("0.0.0.0", 80))'
    sudo journalctl --no-pager -u school-classroom-https -o cat | grep -F 'tls-alpn-01' > acme-validation.log
    sudo journalctl --no-pager -u baci-qa-pebble -o cat | grep -F 'set VALID by completed challenge' >> acme-validation.log
    openssl s_client -connect 192.0.0.9:443 -servername "$media" -verify_hostname "$media" -verify_return_error \
        -CAfile pebble-issuer.crt -no-CApath -no-CAstore </dev/null 2>/dev/null \
        | openssl x509 -noout -fingerprint -sha256 > issued.before
    echo 'Real ACME TLS-ALPN-01 challenge on TCP 443 passed without user PEM inputs or TCP 80.'
fi
sudo sha256sum "${private[@]}" > install.before
sudo systemctl show -p InvocationID --value school-classroom-sfu > sfu.before
"${installer[@]}"
sudo sha256sum --check install.before
sudo systemctl show -p InvocationID --value school-classroom-sfu | cmp sfu.before -
sudo baci-vps doctor
if sudo baci-vps export; then exit 1; fi
sudo cmp /etc/school-classroom/site-pairing.json Baci-VPS-pairing.json
# Verify signed controls with the private synthetic school; no messenger is ever contacted.
sudo systemd-run --quiet --unit=baci-fixture-peer --property=WorkingDirectory="$PWD" \
    "$(command -v ip)" netns exec schoolqa /usr/bin/python3 "$PWD/vps-offline-peer.py" school.pem school.key
sudo /usr/bin/python3 vps-offline-peer.py --exercise
sudo baci-vps doctor --online | tee online.log
grep -Fq 'school_webhook=ok' online.log
if [[ "$PROFILE" != live ]]; then
    grep -Fq 'school_recorder=ready' online.log
    grep -Fq "profile=$PROFILE recorder=ok renderer=ok" online.log
else
    grep -Fq 'profile=live recorder=not_installed renderer=not_installed' online.log
    test ! -e /run/baci-fixture-beat.json
fi
systemctl is-enabled "${units[@]}"
if [[ -x ./vps-live-media ]]; then
    if [[ "$MODE" == auto ]]; then
        # After issuance the classroom doesn't need the disposable CA processes.
        sudo systemctl stop baci-qa-acme baci-qa-pebble baci-qa-dns
    fi
    # The two test peers cannot fall back to TCP ICE (or use a TURN relay).
    sudo ip netns exec schoolqa ip rule add ipproto tcp dport 7881 prohibit
    sudo cat /etc/school-classroom/site-pairing.json \
        | sudo ip netns exec schoolqa timeout 70 ./vps-live-media
    sudo baci-vps doctor
fi
if [[ "$SCENARIO" == capacity-update ]]; then
    mkdir candidate
    tar -xzf recorder-candidate.tar.gz -C candidate
    update=(sudo bash candidate/baci-classroom-vps-offline/install.sh)
    sudo sha256sum /etc/school-classroom/{site-pairing.json,admission.json,Caddyfile,offline-vps.json,tls/privkey.pem} \
        /etc/school-classroom-recorder.json /var/lib/school-classroom-recorder/worker.json \
        /opt/school-classroom-recorder/releases/0.4.23/{postprocess.py,movie.py} > update.before
    sudo sha256sum /etc/school-classroom/livekit.yaml > sfu-yaml.before
    stable=(school-classroom-{admission,https}.service)
    sudo systemctl show -p InvocationID "${stable[@]}" > stable.before
    vm_spool=/var/lib/school-classroom-recorder/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
    sudo mkdir "$vm_spool"
    if "${update[@]}" --update-recorder > early-refusal.log 2>&1; then exit 1; fi
    grep -Fq 'Local Recorder spool still has jobs' early-refusal.log
    sudo rmdir "$vm_spool"
    "${update[@]}" --update-recorder --check | grep -F 'recorder_update=preflight_ok'
    "${update[@]}" --update-recorder | grep -F 'recorder_update=ok changed=yes restarted=yes'
    "${update[@]}" --update-recorder | grep -Fx 'recorder_update=ok changed=no restarted=no'
    sudo sha256sum --check sfu-yaml.before
    sudo systemctl show -p InvocationID --value school-classroom-sfu | cmp sfu.before -
    # The existing unit declares PartOf=Recorder, so its normal dependency
    # restarts once during the scheduler upgrade. No renderer file is changed.
    recording_units=(school-classroom-{recorder,postprocess}.service)
    sudo systemctl show -p InvocationID "${recording_units[@]}" > recording.after
    "${update[@]}" --update-udp --check | grep -Fx 'udp_batch=off change_needed=yes'
    "${update[@]}" --update-udp | grep -Fx 'udp_batch=on changed=yes restarted=yes'
    "${update[@]}" --restore-udp | grep -Fx 'udp_batch=off changed=yes restarted=yes'
    sudo sha256sum --check sfu-yaml.before
    "${update[@]}" --update-udp | grep -Fx 'udp_batch=on changed=yes restarted=yes'
    sudo sha256sum --check update.before
    sudo systemctl show -p InvocationID "${stable[@]}" | cmp stable.before -
    sudo systemctl show -p InvocationID "${recording_units[@]}" | cmp recording.after -
    sudo baci-vps doctor --online --wait | grep -Fx 'school_recorder=ready'
    echo 'QA_CAPACITY_UPDATE v1.3.3 r3→r4; busy spool refused; UDP applied and reverted byte-for-byte; pairing, HTTPS, renderer files and worker unchanged.'
fi
if [[ "$SCENARIO" == upgrade ]]; then
    mkdir candidate
    tar -xzf recorder-candidate.tar.gz -C candidate
    add=(sudo bash candidate/baci-classroom-vps-offline/install.sh --add-recorder --profile compact)
    sudo sha256sum /etc/school-classroom/{livekit.yaml,admission.json,site-pairing.json,Caddyfile} \
        /opt/school-classroom/{caddy,livekit-server,admission.py,vps_media.py} > live.before
    sudo systemctl show -p InvocationID "${units[@]}" > running.before
    "${add[@]}" --check | grep -Fq add_recorder_preflight=ok
    # Fail after the renderer is installed and probed, not merely at argument parsing.
    sudo touch /run/baci-qa-deny-third-maintenance
    if "${add[@]}" > rollback.log 2>&1; then exit 1; fi
    sudo rm /run/baci-qa-deny-third-maintenance
    grep -Fq 'Incomplete Recorder add-on rolled back' rollback.log
    grep -Fq 'school still has an open lesson' rollback.log
    sudo sha256sum --check install.before
    sudo test ! -e /opt/school-classroom-recorder
    sudo test ! -e /var/lib/school-classroom-recorder
    sudo test ! -e /etc/school-classroom-recorder.json
    sudo test ! -e /etc/apparmor.d/school-classroom-chromium
    ! getent passwd school-recorder
    sudo sha256sum --check live.before
    sudo systemctl show -p InvocationID "${units[@]}" | cmp running.before -
    echo 'QA_ADDON rollback after a late school refusal left the original live stack and pairing intact.'
    "${add[@]}" | tee addition.log
    grep -Fq 'add_recorder=ok profile=compact renderer_mp4=ok school_recorder=ready' addition.log
    sudo sha256sum --check live.before
    sudo systemctl show -p InvocationID "${units[@]}" | cmp running.before -
    if [[ "$MODE" == files ]]; then sudo cmp privkey.pem /etc/school-classroom/tls/privkey.pem; fi
    sudo cmp /etc/school-classroom/site-pairing.json Baci-VPS-pairing.json
    echo 'QA_ADDON enabled real Recorder on the unchanged v1.2.0 live install without re-pairing.'
    units+=(school-classroom-recorder.service)
    PROFILE=compact
fi
if [[ "$PROFILE" != live ]]; then
    units+=(school-classroom-postprocess.service)
    payload=baci-classroom-vps-offline/payload
    if [[ "$SCENARIO" == upgrade || "$SCENARIO" == capacity-update ]]; then payload=candidate/$payload; fi
    for revision in 3 4; do
        pack="$payload/baci-classroom-recorder-v0.4.23-r$revision.zip"
        [[ -f "$pack" ]] || continue
        sudo /usr/bin/python3 -IB - "$pack" "$PROFILE" "$revision" <<'PY_PROGRAM'
from pathlib import Path
import subprocess
import sys
from zipfile import ZipFile

program = Path('opt/school-classroom-recorder/releases/0.4.23')
with ZipFile(sys.argv[1]) as pack:
    for service, names in {
        'recorder': ('recording.py', 'transport.py'),
        'postprocess': ('movie.py', 'postprocess.py', 'frame.js', 'replay.js'),
    }.items():
        pid = int(subprocess.check_output(['systemctl', 'show', '-p', 'MainPID', '--value', f'school-classroom-{service}.service']))
        assert pid > 1
        for name in names:
            assert (Path(f'/proc/{pid}/root') / program / name).read_bytes() == pack.read(name), name
print(f'QA_R{sys.argv[3]} profile={sys.argv[2]} running services see the pinned Recorder and renderer without a repair step.')
PY_PROGRAM
    done
fi
for unit in "${units[@]}"; do
    test "$(systemctl show -p NRestarts --value "$unit")" -eq 0
    printf 'VM service %s %s\n' "$unit" "$(systemctl show -p MemoryCurrent -p MemoryPeak "$unit" | paste -sd ' ')"
done
awk '$1 == "oom_kill" {print $2}' /proc/vmstat | cmp oom.before -
sysctl -n vm.overcommit_memory | cmp overcommit.before -
if [[ "$RAM" != 4096 ]]; then
    awk -v expected="$swap" '/^SwapTotal:/ {exit ($2 != expected)}' /proc/meminfo
fi
printf 'VM before reboot: OOM kills=0; %s\n' "$(grep '^MemAvailable:' /proc/meminfo)"
# Model a provider's persistent assigned address after reboot. The first
# test pair resides in an ephemeral namespace that will not be recreated.
ip_bin=$(command -v ip)
sudo tee /etc/systemd/system/baci-qa-media-address.service >/dev/null <<UNIT
[Unit]
Before=school-classroom-sfu.service
[Service]
Type=oneshot
ExecStart=$ip_bin link add vpsqa0 type veth peer name qa-reboot0
ExecStart=$ip_bin addr add 192.0.0.9/32 dev vpsqa0
ExecStart=$ip_bin link set qa-reboot0 up
ExecStart=$ip_bin link set vpsqa0 up
[Install]
WantedBy=multi-user.target
UNIT
sudo systemctl enable baci-qa-media-address.service
cat /proc/sys/kernel/random/boot_id > boot.before
GUEST
if [[ "$scenario" == upgrade ]]; then profile=compact; fi
if [[ ${BACI_QA_AUDIO_REPAIR:-0} == 1 ]]; then
    [[ "$profile" != live ]]
    # shellcheck source=vps-audio-repair-rehearsal.sh
    source "$root/scripts/vps-audio-repair-rehearsal.sh"
    run_audio_repair_rehearsal
fi
if [[ -n "$school_captures" ]]; then
    # shellcheck source=vps-school-rehearsal.sh
    source "$root/scripts/vps-school-rehearsal.sh"
    run_school_rehearsal "$capacity" "$school_captures" "${BACI_QA_SCHOOL_QUALITY:-low}"
elif [[ -n "$capacity" ]]; then
    # shellcheck source=vps-recording-rehearsal.sh
    source "$root/scripts/vps-recording-rehearsal.sh"
    run_recording_rehearsal "$capacity"
fi
if [[ "$resilience" == 1 ]]; then
    # shellcheck source=vps-tcp-rehearsal.sh
    source "$root/scripts/vps-tcp-rehearsal.sh"
    run_tcp_rehearsal
fi
vm 'sudo reboot' || true
for attempt in $(seq 1 60); do
    if vm 'test "$(cat /proc/sys/kernel/random/boot_id)" != "$(cat boot.before)" && grep -Eq "^oom_kill +0$" /proc/vmstat && ss -Hlnu | grep -F "192.0.0.9:7882" >/dev/null && sudo baci-vps doctor' 2>/dev/null; then
        if [[ "$mode" == auto ]]; then
            vm 'set -o pipefail; media=$(cat qa-media); openssl s_client -connect 127.0.0.1:443 -servername "$media" -verify_hostname "$media" -verify_return_error </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256 | cmp issued.before -'
        fi
        if [[ "$resilience" == 1 ]]; then
            vm "awk -v file=/var/lib/baci-vps-swap/swapfile '\$1 == file && \$3 >= 512000 {ok=1} END {exit !ok}' /proc/swaps"
            echo 'QA_RESILIENCE managed swap active after reboot.'
        fi
        echo "VM passed: ${ram} MiB profile=$profile tls=$mode; trusted HTTPS, signed API/webhooks and reboot recovery."
        if [[ "$profile" == full ]]; then echo 'VM full test: sandboxed MP4 and Recorder heartbeat passed.'; fi
        exit 0
    fi
    sleep 2
done
exit 1
