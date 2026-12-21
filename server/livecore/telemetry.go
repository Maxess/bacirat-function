package livecore

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// systemSample is the centralized telemetry snapshot the adaptive controller
// consumes. It is derived INSIDE the existing 5-second SampleCapacity tick —
// no new goroutine, no database writes — so the controller can never become
// an additional sampling or CPU pressure source.
type systemSample struct {
	At          float64
	Valid       bool
	CPUQuotaPct float64 // engine cgroup CPU between samples, as % of quota
	CPUHostPct  float64 // whole-VPS CPU from /proc/stat deltas
	PSICPU      float64 // /proc/pressure/cpu some avg10
	PSIMem      float64 // /proc/pressure/memory some avg10
	PSIIO       float64 // /proc/pressure/io some avg10
	MemBytes    int64   // engine cgroup memory.current
	MemMax      int64   // engine cgroup memory.max (0 = unlimited)
	HeapBytes   uint64
	Goroutines  int
	GCPauseMs   float64 // last GC pause
	FDUsed      int64   // system-wide open files (file-nr)
	FDMax       int64
	DiskFree    int64
	UDPErr      int64 // RcvbufErrors delta since previous sample
	RXbps       float64
	TXbps       float64
	// Worker cgroup (baci-worker.service) — measured separately from the
	// core, exactly as the systemd split requires. 0 when the unit is absent.
	WorkerCPUPct float64
	WorkerMem    int64
}

// collectSystem extends two consecutive loadPoints with PSI, runtime, FD,
// disk and worker-cgroup readings. prev.Valid is false on the first call.
func collectSystem(prevValid bool, prev, cur loadPoint, read func(string) ([]byte, error)) systemSample {
	s := systemSample{At: cur.At, Valid: prevValid, MemBytes: cur.Memory}
	lines := func(path string) []string { b, _ := read(path); return strings.Split(string(b), "\n") }
	// PSI: "some avg10=0.00 avg60=..." — first value only, cheap and stable.
	psi := func(path string) float64 {
		for _, l := range lines(path) {
			if strings.HasPrefix(l, "some ") {
				for _, f := range strings.Fields(l) {
					if v, ok := strings.CutPrefix(f, "avg10="); ok {
						n, _ := strconv.ParseFloat(v, 64)
						return n
					}
				}
			}
		}
		return 0
	}
	s.PSICPU = psi("/proc/pressure/cpu")
	s.PSIMem = psi("/proc/pressure/memory")
	s.PSIIO = psi("/proc/pressure/io")
	// Deltas between the two samples.
	if dt := cur.At - prev.At; prevValid && dt >= 1 && dt <= 30 && cur.CPU >= prev.CPU && cur.Total > prev.Total {
		cores := float64(coresCount(read))
		if q := cpuQuotaCores(read); q > 0 {
			cores = q
		}
		s.CPUQuotaPct = float64(cur.CPU-prev.CPU) / dt / 1e6 / cores * 100
		hostUsed := float64(cur.Total - prev.Total)
		if hostIdle := float64(cur.Idle - prev.Idle); hostUsed > 0 {
			s.CPUHostPct = (1 - hostIdle/hostUsed) * 100
		}
		s.RXbps = float64(cur.RX-prev.RX) * 8 / dt
		s.TXbps = float64(cur.TX-prev.TX) * 8 / dt
		if cur.UDP >= prev.UDP {
			s.UDPErr = cur.UDP - prev.UDP
		}
		if prev.WorkerCPU >= 0 && cur.WorkerCPU >= prev.WorkerCPU {
			if q := cpuQuotaCores(read); q > 0 {
				s.WorkerCPUPct = float64(cur.WorkerCPU-prev.WorkerCPU) / dt / 1e6 / q * 100
			} else if c := float64(coresCount(read)); c > 0 {
				s.WorkerCPUPct = float64(cur.WorkerCPU-prev.WorkerCPU) / dt / 1e6 / c * 100
			}
		}
	}
	s.WorkerMem = cur.WorkerMem
	// Engine memory limit (bounded memory.max; "max" = unlimited).
	if v, e := strconv.ParseInt(strings.TrimSpace(string(mustRead(read, serviceRoot(read)+"memory.max"))), 10, 64); e == nil && v > 0 {
		s.MemMax = v
	}
	// Go runtime.
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	s.HeapBytes = ms.HeapAlloc
	s.Goroutines = runtime.NumGoroutine()
	if ms.NumGC > 0 {
		s.GCPauseMs = float64(ms.PauseNs[(ms.NumGC-1)%256]) / 1e6
	}
	// System-wide file descriptors: "used total max".
	if f := strings.Fields(strings.TrimSpace(string(mustRead(read, "/proc/sys/fs/file-nr")))); len(f) >= 3 {
		s.FDUsed, _ = strconv.ParseInt(f[0], 10, 64)
		s.FDMax, _ = strconv.ParseInt(f[2], 10, 64)
	}
	s.DiskFree = diskFree()
	return s
}

func mustRead(read func(string) ([]byte, error), path string) []byte {
	b, _ := read(path)
	return b
}

// cpuQuotaCores resolves cpu.max (quota/period) or 0 when unlimited.
func cpuQuotaCores(read func(string) ([]byte, error)) float64 {
	var quota, period float64
	if _, e := fmt.Sscan(strings.TrimSpace(string(mustRead(read, serviceRoot(read)+"cpu.max"))), &quota, &period); e == nil && period > 0 && quota > 0 {
		return quota / period
	}
	return 0
}

func coresCount(read func(string) ([]byte, error)) int {
	n := 0
	for _, l := range strings.Split(string(mustRead(read, "/proc/stat")), "\n") {
		if len(l) > 3 && strings.HasPrefix(l, "cpu") && l[3] >= '0' && l[3] <= '9' {
			n++
		}
	}
	if n == 0 {
		return 1
	}
	return n
}

// diskFree reports available bytes on the working filesystem.
func diskFree() int64 {
	var fs syscall.Statfs_t
	if syscall.Statfs(".", &fs) == nil {
		return int64(fs.Bavail) * int64(fs.Bsize)
	}
	return 0
}
