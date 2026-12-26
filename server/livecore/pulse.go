package livecore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Resolve the current cgroup v2 unit, including transient systemd installations.
func serviceRoot(read func(string) ([]byte, error)) string {
	raw, _ := read("/proc/self/cgroup")
	for _, line := range strings.Split(string(raw), "\n") {
		if path, ok := strings.CutPrefix(line, "0::/"); ok {
			return filepath.Join("/sys/fs/cgroup", filepath.Clean("/"+path)) + "/"
		}
	}
	return "/sys/fs/cgroup/"
}

// NativePulse contains per-user diagnostics; expose only to the super administrator.
func (g *Gateway) NativePulse(ctx context.Context, titles map[string]string) map[string]any {
	live, complete := g.snapshotHealth(ctx, true)
	type room struct {
		Name      string `json:"name"`
		Recording bool   `json:"recording"`
		roomHealth
	}
	rooms := make([]room, 0, len(live))
	for epoch, h := range live {
		name := titles[epoch]
		if name == "" {
			name = "کلاس آزمایشی"
		}
		rooms = append(rooms, room{name, h.Recording, h})
	}
	read := func(file string) string { b, _ := os.ReadFile(file); return strings.TrimSpace(string(b)) }
	root := serviceRoot(os.ReadFile)
	p, _ := readLoad(os.ReadFile)
	p.SocketDrops = readUDPSocketDrops(os.ReadFile, g.udpPort())
	cores := strings.Count(read("/proc/stat"), "\ncpu")
	limit := float64(cores)
	var quota, period float64
	if _, e := fmt.Sscan(read(root+"cpu.max"), &quota, &period); e == nil && period > 0 {
		limit = min(limit, quota/period)
	}
	d := map[string]any{"at": p.At, "connected": complete, "rooms": rooms, "series": g.load.snapshot(), "models": g.load.models(p.At), "cores": cores, "cpuLimit": limit, "seatLimit": MaxPeople, "total": p.Total, "idle": p.Idle, "iowait": p.IOWait, "steal": p.Steal}
	if p.SocketDrops >= 0 {
		d["socketDrops"] = p.SocketDrops
		d["socketPort"] = g.udpPort()
	}
	for key, value := range map[string]int64{"cpu": p.CPU, "memory": p.Memory, "rx": p.RX, "tx": p.TX, "udp": p.UDP, "udpSendErrors": p.UDPSendErrors} {
		if value >= 0 {
			d[key] = value
		}
	}
	for key, path := range map[string]string{"wmemMax": "/proc/sys/net/core/wmem_max", "rmemMax": "/proc/sys/net/core/rmem_max"} {
		if n, e := strconv.ParseInt(read(path), 10, 64); e == nil && n > 0 {
			d[key] = n
		}
	}
	var ram, free int64
	for _, line := range strings.Split(read("/proc/meminfo"), "\n") {
		fmt.Sscanf(line, "MemTotal: %d", &ram)
		fmt.Sscanf(line, "MemAvailable: %d", &free)
	}
	if ram > 0 && free > 0 {
		d["ram"] = ram * 1024
		d["free"] = free * 1024
		available := float64(free*1024) - float64(ram*1024)*.2
		if n, e := strconv.ParseInt(read(root+"memory.max"), 10, 64); e == nil {
			available = min(available, float64(n)*.8-float64(p.Memory))
		}
		d["memFree"] = available
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(".", &fs) == nil {
		d["disk"] = fs.Bavail * uint64(fs.Bsize)
	}
	services := map[string]int64{}
	for _, unit := range []string{"school-classroom-https", "coturn", "nginx", "caddy"} {
		var n int64
		if _, e := fmt.Sscanf(read("/sys/fs/cgroup/system.slice/"+unit+".service/cpu.stat"), "usage_usec %d", &n); e == nil {
			services[unit] = n
		}
	}
	d["services"] = services
	d["at"] = float64(time.Now().UnixMilli()) / 1000
	return d
}
