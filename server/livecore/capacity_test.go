package livecore

import (
	"path/filepath"
	"testing"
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
