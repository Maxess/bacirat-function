package livecore

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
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
func TestRoomSnapshotContextCannotWaitForever(t *testing.T) {
	r := &Room{inbox: make(chan func(*state)), done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := r.doContext(ctx, func(*state) error { return nil })
	if err != context.DeadlineExceeded {
		t.Fatalf("stalled room returned %v, want deadline exceeded", err)
	}
}

func TestHealthSnapshotDoesNotWaitForCoreRosterLock(t *testing.T) {
	g := &Gateway{}
	g.core.mu.Lock()
	result := make(chan bool, 1)
	go func() {
		_, ok := g.snapshotHealth(context.Background(), false)
		result <- ok
	}()
	select {
	case ok := <-result:
		g.core.mu.Unlock()
		if ok {
			t.Fatal("contended roster unexpectedly produced a complete snapshot")
		}
	case <-time.After(100 * time.Millisecond):
		g.core.mu.Unlock()
		t.Fatal("health snapshot waited for the core roster lock")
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

// Exercise real procfs counters even outside a systemd service. Only supply
// the two unavailable cgroup counters from a fixture on development hosts.
func BenchmarkMonitorCounters(b *testing.B) {
	read := func(path string) ([]byte, error) {
		switch filepath.Base(path) {
		case "cpu.stat":
			return []byte("usage_usec 1000"), nil
		case "memory.current":
			return []byte("1048576"), nil
		}
		return os.ReadFile(path)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, ok := readLoad(read); !ok {
			b.Fatal("missing counters")
		}
	}
}
func BenchmarkMonitorSnapshot(b *testing.B) {
	g := &Gateway{}
	defer g.Stop()
	until := time.Now().Add(time.Hour)
	for j := 0; j < 5; j++ {
		k := Key{fmt.Sprintf("pion:bell-test-%d", j), fmt.Sprint(j)}
		if _, e := g.core.Open(k, until); e != nil {
			b.Fatal(e)
		}
		for i := 0; i < 60; i++ {
			id := fmt.Sprint(i)
			s, _, e := g.core.Join(Admission{Room: k, User: id, SID: id, Name: "test", Staff: i == 0, Until: until})
			if e != nil {
				b.Fatal(e)
			}
			s.quality.Store(&linkSample{at: time.Now(), media: &mediaRates{Audio: 50}})
		}
	}
	for i := 0; i < 361; i++ {
		g.load.add(loadPoint{At: float64(i) * 5})
	}
	for _, details := range []bool{false, true} {
		b.Run(fmt.Sprint(details), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if details {
					w := httptest.NewRecorder()
					g.health(w, httptest.NewRequest("POST", "/health?details=1&capacity=1", nil))
					if w.Code != 200 {
						b.Fatal(w.Code)
					}
				} else {
					r, ok := g.snapshotHealth(context.Background(), false)
					if !ok || len(r) != 5 {
						b.Fatal("snapshot")
					}
					for _, v := range r {
						if v.Online != 60 {
							b.Fatal(v.Online)
						}
					}
				}
			}
		})
	}
}
