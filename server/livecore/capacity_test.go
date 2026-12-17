package livecore

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLoadCounters(t *testing.T) {
	files := map[string]string{"cpu.stat": "usage_usec 987\n", "memory.current": "1234\n", "stat": "cpu 1 2 3 4 5 6 7 8 9 10", "dev": "lo: 0 0 0 0 0 0 0 0 123\neth0: 0 0 0 0 0 0 0 0 456", "snmp": "Udp: X RcvbufErrors\nUdp: 0 9"}
	read := func(path string) ([]byte, error) { return []byte(files[filepath.Base(path)]), nil }
	p, ok := readLoad(read)
	if !ok || p.CPU != 987 || p.Total != 36 || p.Idle != 4 || p.TX != 456 || p.UDP != 9 || p.Memory != 1234 {
		t.Fatal(p)
	}
	delete(files, "cpu.stat")
	if _, ok = readLoad(read); ok {
		t.Fatal("missing CPU")
	}
	var w loadWindow
	for i := 0; i < 400; i++ {
		p.At = float64(i * 5)
		w.add(p)
	}
	if len(w.snapshot()) != 361 {
		t.Fatal("unbounded")
	}
}
func TestHealthyProfile(t *testing.T) {
	dir := t.TempDir()
	var w, again loadWindow
	a := loadPoint{At: float64(time.Now().Unix() - 60), X: [6]int{1, 4, 2, 2}}
	b := a
	b.At += 5
	b.Total = 100
	b.CPU = 500000
	b.Memory = 10 << 20
	b.TX = 625000
	for i := 0; i < 6; i++ {
		w.learn(a, b)
	}
	b.Degraded = true
	b.CPU = 1
	w.learn(a, b)
	b.Degraded = false
	b.CPU = 99999999
	w.learn(a, b)
	w.save(dir)
	again.restore(dir)
	v := again.models(b.At)
	if len(v) != 1 || v[0].N != 6 || v[0].Mean != [3]float64{.1, 10, 1} {
		t.Fatal(v)
	}
	if len(again.models(b.At+8*86400)) != 0 {
		t.Fatal("expired baseline")
	}
}
