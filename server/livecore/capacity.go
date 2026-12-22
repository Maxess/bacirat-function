package livecore

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A room actor must not be able to hold the capacity sampler (and therefore
// the native watchdog heartbeat) forever. The timeout is shorter than the
// five-second sampling period; a timed-out sample is skipped, not partially
// trusted by the adaptive controller.
const capacitySnapshotTimeout = 2 * time.Second

// Aggregate only. Retain at most 30 minutes, never media, names or room IDs.
type loadPoint struct {
	Traffic                                      [3]float64
	Degraded                                     bool
	At                                           float64
	CPU, Memory, Total, Idle, TX, UDP, RX, Steal int64
	WorkerCPU, WorkerMem                         int64  // baci-worker.service cgroup (−1 = unit absent)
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
	g.adaptive.restore(dir)
	defer g.load.save(dir)
	defer g.adaptive.save(dir)
	var prev loadPoint
	prevOK := false
	saved := time.Now()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			sampleCtx, cancelSample := context.WithTimeout(context.Background(), capacitySnapshotTimeout)
			rooms, ok := g.snapshotHealth(sampleCtx, false)
			cancelSample()
			if !ok {
				continue
			}
			p, ok := readLoad(os.ReadFile)
			if !ok {
				continue
			}
			// Phase-4: one controller evaluation on this same sample —
			// no extra goroutine, no extra health snapshot, no database.
			g.adaptive.tick(collectSystem(prevOK, prev, p, os.ReadFile), mediaFrom(rooms), p.At)
			g.adaptive.setWorkload(int64(p.X[0]), int64(p.X[1]))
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
			prev, prevOK = p, true
			g.load.add(p)
			g.sampleProgress()
			if time.Since(saved) >= time.Minute {
				g.load.save(dir)
				saved = time.Now()
			}
		}
	}
}
func readLoad(read func(string) ([]byte, error)) (loadPoint, bool) {
	root := serviceRoot(read)
	p := loadPoint{At: float64(time.Now().UnixMilli()) / 1000, CPU: -1, UDP: -1, TX: -1, WorkerCPU: -1}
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
	// Worker cgroup (separate measurement from the core). Absent unit keeps
	// the −1 sentinel and never invalidates the sample.
	wroot := "/sys/fs/cgroup/system.slice/baci-worker.service/"
	for _, l := range lines(wroot + "cpu.stat") {
		if v, ok := strings.CutPrefix(l, "usage_usec "); ok {
			if n, e := strconv.ParseInt(v, 10, 64); e == nil && n >= 0 {
				p.WorkerCPU = n
			}
		}
	}
	if v := lines(wroot + "memory.current"); len(v) > 0 {
		if n, e := strconv.ParseInt(strings.TrimSpace(v[0]), 10, 64); e == nil && n >= 0 {
			p.WorkerMem = n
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
