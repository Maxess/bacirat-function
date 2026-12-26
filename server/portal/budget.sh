# Conservative limits for the web tier; reserve most memory for media and the OS.
portal_budget() {
  local mib=$1 cpu=$2
  workers=$((mib / 384))
  ((workers <= cpu*3)) || workers=$((cpu*3))
  ((workers <= 24)) || workers=24
  ((workers >= 2)) || workers=2
  buffer=$((mib / 16))
  ((buffer >= 48)) || buffer=48
  ((buffer <= 256)) || buffer=256
  profile=compact
  if ((mib >= 3072 && cpu >= 2)); then profile=full; fi
}
portal_detect() {
  local mem cpu max quota period
  mem=$(awk '/^MemTotal:/{print int($2/1024)}' /proc/meminfo)
  cpu=$(nproc)
  if read -r max 2>/dev/null </sys/fs/cgroup/memory.max && [[ $max =~ ^[0-9]+$ ]] && ((max/1048576 < mem)); then mem=$((max/1048576)); fi
  if read -r quota period 2>/dev/null </sys/fs/cgroup/cpu.max && [[ $quota =~ ^[0-9]+$ ]] && ((quota/period < cpu)); then cpu=$((quota/period)); fi
  portal_budget "$mem" "$cpu"
  echo "media=$profile php_workers=$workers innodb=${buffer}M"
}
