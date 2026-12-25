package livecore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// A bounded moving mean per activity mix; no rooms, users or raw reports on disk.
type baseline struct {
	Traffic  [3]float64
	TrafficN int
	X        [6]int
	N        int
	At       float64
	Mean     [3]float64
}

func (w *loadWindow) models(now float64) []baseline {
	w.Lock()
	defer w.Unlock()
	var out []baseline
	for _, b := range w.learned {
		if b.At <= now && now-b.At < 7*86400 && b.N > 0 {
			out = append(out, b)
		}
	}
	return out
}
func (w *loadWindow) learn(a, b loadPoint) {
	dt := b.At - a.At
	if dt < 4 || dt > 7 || a.X != b.X || a.Degraded || b.Degraded || b.UDP != a.UDP || (a.UDPSendErrors >= 0 && b.UDPSendErrors >= 0 && b.UDPSendErrors != a.UDPSendErrors) || (a.SocketDrops >= 0 && b.SocketDrops >= 0 && b.SocketDrops != a.SocketDrops) || b.TX < a.TX || b.CPU < a.CPU || b.Total <= a.Total {
		return
	}
	values := [3]float64{float64(b.CPU-a.CPU) / dt / 1e6, float64(b.Memory) / (1 << 20), float64(b.TX-a.TX) * 8e-6 / dt}
	w.Lock()
	defer w.Unlock()
	if w.learned == nil {
		w.learned = make(map[[6]int]baseline)
	}
	m := w.learned[b.X]
	if b.At-m.At > 7*86400 {
		m = baseline{}
	}
	if m.N >= 6 {
		for i, v := range values {
			if v > max(3*m.Mean[i], [3]float64{.05, 32, 2}[i]) {
				return
			}
		}
	}
	m.X = b.X
	m.At = b.At
	m.N = min(120, m.N+1)
	for i, v := range values {
		m.Mean[i] += (v - m.Mean[i]) / float64(m.N)
	}
	if b.TrafficValid {
		m.TrafficN = min(120, m.TrafficN+1)
		for i, v := range b.Traffic {
			m.Traffic[i] += (v - m.Traffic[i]) / float64(m.TrafficN)
		}
	}
	w.learned[b.X] = m
	if len(w.learned) > 128 {
		old := m
		for _, v := range w.learned {
			if v.At < old.At {
				old = v
			}
		}
		delete(w.learned, old.X)
	}
}
func (w *loadWindow) save(dir string) {
	if dir == "" {
		return
	}
	data, err := json.Marshal(w.models(float64(time.Now().UnixMilli()) / 1000))
	if err != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".capacity-")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if f.Close() == nil && err == nil {
		os.Rename(f.Name(), filepath.Join(dir, "capacity-v2.json"))
	}
}
func (w *loadWindow) restore(dir string) {
	if dir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(dir, "capacity-v2.json"))
	var rows []baseline
	if err != nil || json.Unmarshal(data, &rows) != nil || len(rows) > 128 {
		return
	}
	w.Lock()
	defer w.Unlock()
	w.learned = make(map[[6]int]baseline)
	for _, b := range rows {
		if b.N > 0 && b.N <= 120 {
			w.learned[b.X] = b
		}
	}
}
