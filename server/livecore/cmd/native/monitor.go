package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Linux host totals, not per-class estimates. Keep five minutes only in RAM.
type measurements struct {
	mu          sync.Mutex
	total, idle uint64
	points      []int
}

func (m *measurements) sample() {
	raw, e := os.ReadFile("/proc/stat")
	if e != nil {
		return
	}
	fields := strings.Fields(strings.SplitN(string(raw), "\n", 2)[0])
	if len(fields) < 9 {
		return
	}
	var total, idle uint64
	for i, s := range fields[1:9] {
		n, e := strconv.ParseUint(s, 10, 64)
		if e != nil {
			return
		}
		total += n
		if i == 3 || i == 4 {
			idle += n
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.total != 0 && total > m.total && idle >= m.idle && idle-m.idle <= total-m.total {
		m.points = append(m.points, 100-int(100*(idle-m.idle)/(total-m.total)))
		if len(m.points) > 60 {
			m.points = m.points[1:]
		}
	}
	m.total, m.idle = total, idle
}
func (m *measurements) run(ctx context.Context) {
	m.sample()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			m.sample()
		}
	}
}
func (m *measurements) summary() response {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := response{"Points": append([]int(nil), m.points...), "CPU": "—", "RAM": "—", "Disk": "—"}
	if n := len(m.points); n > 0 {
		d["CPU"] = fmt.Sprintf("%d%%", m.points[n-1])
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(".", &fs) == nil {
		d["Disk"] = fmt.Sprintf("%.1f GiB", float64(fs.Bavail)*float64(fs.Bsize)/(1<<30))
	}
	raw, _ := os.ReadFile("/proc/meminfo")
	var total, available uint64
	for _, line := range strings.Split(string(raw), "\n") {
		fmt.Sscanf(line, "MemTotal: %d", &total)
		fmt.Sscanf(line, "MemAvailable: %d", &available)
	}
	if available > 0 && available <= total {
		d["RAM"] = fmt.Sprintf("%d / %d MiB", (total-available)/1024, total/1024)
	}
	return d
}
