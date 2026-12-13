#!/usr/bin/bash
# Private file-only APT configuration; never read or modify the VPS' sources.
set -euo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l
umask 077
bundle=$1
shift
no_upgrades=false
check_only=false
while (( $# )); do
    case $1 in
        --no-upgrades) no_upgrades=true; export NEEDRESTART_SUSPEND=1; shift ;;
        --check) check_only=true; shift ;;
        *) break ;;
    esac
done
[[ "$bundle" =~ ^/var/tmp/baci-vps\.[a-zA-Z0-9]+$ && -s "$bundle/apt/Packages" ]]
work=$(mktemp -d "$bundle/apt-state.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/empty" "$work/lists/partial" "$work/archives/partial"
# The add-on's frozen plan may consult both pools: the reviewed floor pool (the
# oldest supported live install's own era) and the current one. APT's resolver,
# under the frozen pin below, then picks for each missing package exactly the
# version that matches the host's installed era - never an upgrade, never a base
# movement, and a host must never be asked for candidates its era cannot take.
if [[ "$no_upgrades" == true && -s "$bundle/apt-floor/Packages" ]]; then
    printf 'deb [trusted=yes arch=amd64] file:%s/apt ./\n' "$bundle" > "$work/sources.list"
    printf 'deb [trusted=yes arch=amd64] file:%s/apt-floor ./\n' "$bundle" >> "$work/sources.list"
else
    printf 'deb [trusted=yes arch=amd64] file:%s/apt ./\n' "$bundle" > "$work/sources.list"
fi
export APT_CONFIG="$work/apt.conf"
cat > "$APT_CONFIG" <<EOF_APT
Dir::Etc::main "/dev/null";
Dir::Etc::parts "$work/empty";
Dir::Etc::sourcelist "$work/sources.list";
Dir::Etc::sourceparts "$work/empty";
Dir::Etc::preferences "/dev/null";
Dir::Etc::preferencesparts "$work/empty";
Dir::State::lists "$work/lists";
Dir::Cache::archives "$work/archives";
Dir::Cache::pkgcache "";
Dir::Cache::srcpkgcache "";
APT::Sandbox::User "root";
APT::Install-Recommends "false";
APT::Install-Suggests "false";
APT::Get::Always-Include-Phased-Updates "true";
DPkg::Lock::Timeout "60";
Dpkg::Options { "--force-confold"; };
Acquire::Languages "none";
EOF_APT
if (( $# == 0 )); then
    mapfile -t goals < <(grep -Ev '^#|^$' "$bundle/ubuntu-packages.txt")
else
    goals=("$@")
fi
(( ${#goals[@]} > 0 ))
for package in "${goals[@]}"; do [[ "$package" =~ ^[a-z0-9][a-z0-9.+-]+$ ]]; done
# unshare also prevents maintainer subprocesses from relying on Internet access.
offline=(/usr/bin/unshare --net -- /usr/bin/apt-get)
"${offline[@]}" -qq -o APT::Update::Error-Mode=any update
args=()
if [[ "$no_upgrades" == true ]]; then
    # Freeze installed versions for the real solver too, not just the dry run.
    # This may refuse on a host needing Ubuntu security/package maintenance;
    # an add-on must not upgrade base packages or restart the running classroom.
    dpkg-query -W -f='${db:Status-Status}\t${binary:Package}\t${Version}\n' | awk -F '\t' '
        $1 == "installed" {sub(/:amd64$/, "", $2); printf "Package: %s\nPin: version %s\nPin-Priority: 1001\n\n", $2, $3}
    ' > "$work/frozen.pref"
    args=(-o "Dir::Etc::preferences=$work/frozen.pref" --no-upgrade)
fi
# The frozen plan tries the current pool first and then an era-biased fallback
# over the floor pool. APT never backtracks package versions on its own, so on a
# hybrid host (the dated base plus today's targeted updates) the preferred
# candidate for each missing package must already be the one whose exact family
# matches the installed era. Both passes freeze installed versions: no upgrade,
# no base movement, and no candidates a host's era cannot take.
passes=(current)
if [[ "$no_upgrades" == true && -s "$bundle/apt-floor/Packages" ]]; then
    cp "$work/frozen.pref" "$work/era.pref"
    dpkg-query -W -f='${db:Status-Status}\t${binary:Package}\t${Version}\n' | awk -F '\t' '
        $1 == "installed" {sub(/:amd64$/, "", $2); print $2 "\t" $3}
    ' > "$work/installed.versions"
    # Pin the floor version only for families whose installed members already sit
    # exactly at that era: a hybrid host (the dated base plus today's targeted
    # updates) holds different families at different eras, and each missing
    # package must prefer the candidate whose exact family matches its own.
    python3 - "$work/installed.versions" "$bundle/apt-floor/Packages" >> "$work/era.pref" <<'PY_PIN'
import re
import sys

installed = {}
for line in open(sys.argv[1]):
    name, version = line.rstrip('\n').split('\t')
    installed[name] = version
stanzas, order = {}, []
for raw in open(sys.argv[2]):
    if raw.startswith('Package: '):
        name = raw.split(': ', 1)[1].strip()
        stanzas[name] = {'version': '', 'depends': ''}
        order.append(name)
    elif name and raw.startswith('Version: '):
        stanzas[name]['version'] = raw.split(': ', 1)[1].strip()
    elif name and (raw.startswith('Depends: ') or raw.startswith('Pre-Depends: ')):
        stanzas[name]['depends'] += raw.split(': ', 1)[1]
for name in order:
    stanza = stanzas[name]
    version = stanza['version']
    stanza['edges'] = set()
    for item in stanza['depends'].split(','):
        for piece in (part.strip() for part in item.split('|')):
            match = re.fullmatch(r'([a-z0-9.+-]+) \(= ([^ )]+)\)', piece)
            if match and match.group(2) == version and match.group(1) in stanzas:
                stanza['edges'].add(match.group(1))
pinned = {}
for root in order:
    if root in installed or root in pinned:
        continue
    version = stanzas[root]['version']
    family, stack, ok = set(), [root], True
    while stack and ok:
        name = stack.pop()
        if name in family:
            continue
        family.add(name)
        stanza = stanzas.get(name)
        if stanza is None or stanza['version'] != version:
            ok = False
            break
        stack.extend(stanza['edges'])
    if not ok:
        continue
    held = {name: installed[name] for name in family if name in installed}
    if held and all(version == each for each in held.values()):
        for name in family:
            if name not in installed:
                pinned[name] = version
for name, version in sorted(pinned.items()):
    print(f'Package: {name}\nPin: version {version}\nPin-Priority: 1002\n')
PY_PIN
    passes=(current era)
fi
conflicts='^(Remv |Purg |The following (packages will be DOWNGRADED|held packages will be changed):)'
plan_ok=false last_rc=0
for pass in "${passes[@]}"; do
    if [[ "$pass" == era ]]; then
        pass_args=(-o "Dir::Etc::preferences=$work/era.pref" --no-upgrade)
    else
        pass_args=("${args[@]}")
    fi
    # Let the *simulation only* describe removals. APT --no-remove can refuse
    # before emitting the Remv lines, which hides the reason on a provider image.
    if "${offline[@]}" -q --simulate -o Debug::pkgProblemResolver=true "${pass_args[@]}" install "${goals[@]}" > "$work/plan" 2>&1; then
        last_rc=0
        if ! grep -Eq "$conflicts" "$work/plan" && { [[ "$no_upgrades" != true ]] || ! grep -Eq '^Inst [^ ]+ \[' "$work/plan"; }; then
            plan_ok=true
            args=("${pass_args[@]}")
            break
        fi
    else
        last_rc=$?
    fi
done
if [[ "$plan_ok" != true ]]; then
    tail -60 "$work/plan" >&2
    grep -E '^(Remv |Purg |Broken |Inst [^ ]+ \[|The following)' "$work/plan" >&2
    if (( last_rc != 0 )); then
        printf 'apt_plan=unresolved (no package install was attempted)\n' >&2
    else
        printf '%s\n' 'apt_plan=blocked (no package install was attempted).' \
            'The bundle cannot be installed with the current Ubuntu package versions without a removal, downgrade, held change or disallowed upgrade.' \
            'Do not force the resolver. Use a compatible stock Ubuntu image or resolve the specific package versions with your provider.' >&2
    fi
    exit 1
fi
if [[ "$check_only" == true ]]; then
    printf 'apt_plan=ok (read-only; no packages were changed)\n'
    exit 0
fi
# Retain APT's own guards for the real transaction even if the plan was clean.
"${offline[@]}" -qy --no-remove -o APT::Get::allow-downgrades=false "${args[@]}" install "${goals[@]}"
