package livecore

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Aggregate only. Retain at most 30 minutes, never media, names or room IDs.
type loadPoint struct {
	Traffic                                      [3]float64
	Degraded                                     bool
	At                                           float64
	CPU, Memory, Total, Idle, TX, UDP, RX, Steal int64
	X                                            [6]int // rooms, users, microphones, cameras, screens, recordings
}
type loadWindow struct {
	sync.Mutex
	points  []loadPoint
	learned map[[6]int]baseline
}

func (w *loadWindow) snapshot() []loadPoint {
	w.Lock()
	defer w.Unlock()
	return append([]loadPoint(nil), w.points...)
}
func (w *loadWindow) add(p loadPoint) {
	w.Lock()
	defer w.Unlock()
	for len(w.points) > 0 && (len(w.points) >= 361 || p.At-w.points[0].At > 1801) {
		w.points = w.points[1:]
	}
	w.points = append(w.points, p)
}
func (g *Gateway) SampleCapacity(stop <-chan struct{}) {
	dir := g.core.JournalDir
	g.load.restore(dir)
	defer g.load.save(dir)
	var prev loadPoint
	saved := time.Now()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			rooms, ok := g.snapshotHealth(context.Background(), false)
			if !ok {
				continue
			}
			p, ok := readLoad(os.ReadFile)
			if !ok {
				continue
			}
			for _, r := range rooms {
				if r.Poor+r.Warning+r.Stalls > 0 || r.LossSamples < r.Online || r.MediaReports < r.Online {
					p.Degraded = true
				}
				p.Traffic[0] += float64(r.Audio + r.Video)
				p.Traffic[1] += float64(r.Frames)
				p.Traffic[2] += float64(r.Subscriptions)
				p.X[0]++
				p.X[1] += r.Online
				p.X[2] += r.Mics
				p.X[3] += r.Cameras
				p.X[4] += r.Screens
				if r.Recording {
					p.X[5]++
				}
			}
			g.load.learn(prev, p)
			prev = p
			g.load.add(p)
			if time.Since(saved) >= time.Minute {
				g.load.save(dir)
				saved = time.Now()
			}
		}
	}
}
func readLoad(read func(string) ([]byte, error)) (loadPoint, bool) {
	const root = "/sys/fs/cgroup/system.slice/baci-live.service/"
	p := loadPoint{At: float64(time.Now().UnixMilli()) / 1000, CPU: -1, UDP: -1, TX: -1}
	valid := true
	num := func(s string) int64 {
		n, e := strconv.ParseInt(s, 10, 64)
		if e != nil || n < 0 {
			valid = false
		}
		return n
	}
	lines := func(path string) []string { b, _ := read(path); return strings.Split(string(b), "\n") }
	for _, l := range lines(root + "cpu.stat") {
		if v, ok := strings.CutPrefix(l, "usage_usec "); ok {
			p.CPU = num(v)
		}
	}
	p.Memory = num(lines(root + "memory.current")[0])
	f := strings.Fields(lines("/proc/stat")[0])
	if len(f) < 9 {
		return p, false
	}
	for _, v := range f[1:9] {
		p.Total += num(v)
	}
	p.Idle = num(f[4])
	p.Steal = num(f[8])
	for _, l := range lines("/proc/net/dev") {
		name, data, ok := strings.Cut(l, ":")
		v := strings.Fields(data)
		if ok && strings.TrimSpace(name) != "lo" && len(v) > 8 {
			p.RX += num(v[0])
			p.TX = max(p.TX, 0) + num(v[8])
		}
	}
	snmp := lines("/proc/net/snmp")
	for i, l := range snmp {
		if strings.HasPrefix(l, "Udp:") && i+1 < len(snmp) {
			v := strings.Fields(snmp[i+1])
			for j, k := range strings.Fields(l) {
				if k == "RcvbufErrors" && j < len(v) {
					p.UDP = num(v[j])
				}
			}
		}
	}
	return p, valid && p.CPU >= 0 && p.Memory > 0 && p.Total > 0 && p.TX >= 0 && p.UDP >= 0
}
