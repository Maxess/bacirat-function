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
	Degraded, TrafficValid                    bool
	At                                           float64
	CPU, Memory, Total, Idle, IOWait, TX, UDP, UDPSendErrors, SocketDrops, RX, Steal int64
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
			// Client telemetry and remote link quality do not invalidate
			// independently measured server resource counters.
			p.SocketDrops = readUDPSocketDrops(os.ReadFile, g.udpPort())
			p.TrafficValid = true
			for _, r := range rooms {
				if r.MediaReports < r.MediaExpected {
					p.TrafficValid = false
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
	root := serviceRoot(read)
	p := loadPoint{At: float64(time.Now().UnixMilli()) / 1000, CPU: -1, UDP: -1, UDPSendErrors: -1, TX: -1, SocketDrops: -1}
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
	p.IOWait = num(f[5])
	p.Idle += p.IOWait // I/O wait is not CPU execution time.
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
				switch k {
				case "RcvbufErrors":
					if j < len(v) {
						p.UDP = num(v[j])
					}
				case "SndbufErrors":
					if j < len(v) {
						p.UDPSendErrors = num(v[j])
					}
				}
			}
		}
	}
	return p, valid && p.CPU >= 0 && p.Memory > 0 && p.Total > 0 && p.TX >= 0 && p.UDP >= 0
}


// readUDPSocketDrops reads Linux's per-socket drop counter for the configured
// shared ICE UDP port. The host-wide SNMP counter alone can miss socket-local
// receive-queue overflow. -1 means the counter could not be measured.
func readUDPSocketDrops(read func(string) ([]byte, error), port uint16) int64 {
	if port == 0 {
		return -1
	}
	raw, err := read("/proc/net/udp")
	if err != nil {
		return -1
	}
	var total int64
	found := false
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.HasPrefix(fields[0], "sl") {
			continue
		}
		address := strings.Split(fields[1], ":")
		if len(address) != 2 {
			continue
		}
		value, err := strconv.ParseUint(address[1], 16, 16)
		if err != nil || value != uint64(port) {
			continue
		}
		if len(fields) < 13 {
			return -1
		}
		drops, err := strconv.ParseInt(fields[len(fields)-1], 10, 64)
		if err != nil || drops < 0 {
			return -1
		}
		total += drops
		found = true
	}
	if !found {
		return 0
	}
	return total
}

func (g *Gateway) udpPort() uint16 {
	if g == nil || g.network == nil {
		return 0
	}
	return g.network.cfg.SharedUDP
}
