package livecore

import (
	"testing"
	"time"

	"github.com/pion/rtp"
)

func vpacket(ts uint32, seq uint16, marker bool) *rtp.Packet {
	return &rtp.Packet{Header: rtp.Header{Timestamp: ts, SequenceNumber: seq, Marker: marker}, Payload: []byte{0x01, 0x02}}
}

// Video sheds whole frames only: once saturation starts, the queue skips to
// after the next frame boundary so the IVF writer never sees a torn frame.
func TestCaptureQueueFrameWholeShedding(t *testing.T) {
	q := newCaptureQueue(false) // cap 256
	// Frames of 2 packets each (non-marker + marker), unique timestamp per
	// frame. Push until the near-full threshold (3/4) is crossed.
	seq := uint16(0)
	frame := uint32(1)
	pushFrame := func() {
		q.Push(vpacket(frame, seq, false), time.Now())
		seq++
		q.Push(vpacket(frame, seq, true), time.Now())
		seq++
		frame++
	}
	// 96 frames = 192 packets = exactly 3/4 of 256.
	for i := 0; i < 96; i++ {
		pushFrame()
	}
	if got := len(q.ch); got != 192 {
		t.Fatalf("depth = %d, want 192", got)
	}
	// The next frame starts into a near-full queue → shed whole (both of
	// its packets, ending on the marker — the skipping state clears there).
	before := q.videoDrops.Load()
	pushFrame()
	if q.videoDrops.Load()-before != 2 {
		t.Fatalf("shed %d pkts, want whole frame (2)", q.videoDrops.Load()-before)
	}
	if q.skipping {
		t.Fatal("frame completed its skip on the marker")
	}
	// The queue is still near-full: every following frame is shed whole too.
	pushFrame()
	if q.videoDrops.Load()-before != 4 {
		t.Fatalf("cumulative shed %d, want 4", q.videoDrops.Load()-before)
	}
	if q.skipping {
		t.Fatal("second frame also completed on its marker")
	}
	// Drain: every received frame must be COMPLETE (both packets present),
	// never a partial frame.
	q.Close()
	seen := map[uint32][]bool{}
	for a := range q.ch {
		seen[a.p.Timestamp] = append(seen[a.p.Timestamp], a.p.Marker)
	}
	for ts, pkts := range seen {
		if len(pkts) != 2 {
			t.Fatalf("frame %d received partially: %v", ts, pkts)
		}
		if pkts[0] || !pkts[1] {
			t.Fatalf("frame %d wrong order: %v", ts, pkts)
		}
	}
	if len(seen) == 0 {
		t.Fatal("expected some complete frames")
	}
}

// Audio tail-drops: the queue is bounded, drops are counted, no panics.
func TestCaptureQueueAudioTailDrop(t *testing.T) {
	q := newCaptureQueue(true) // cap 512
	for i := 0; i < captureAudioQueue+50; i++ {
		q.Push(&rtp.Packet{Header: rtp.Header{Timestamp: uint32(i)}, Payload: []byte{0xf8, 0xff, 0xfe}}, time.Now())
	}
	if got := len(q.ch); got != captureAudioQueue {
		t.Fatalf("depth = %d, want %d", got, captureAudioQueue)
	}
	if q.audioDrops.Load() != 50 {
		t.Fatalf("audioDrops = %d, want 50", q.audioDrops.Load())
	}
	if q.depthMax.Load() < int32(captureAudioQueue) {
		t.Fatalf("depthMax = %d", q.depthMax.Load())
	}
	q.Close()
	q.Close() // idempotent
	// Push after close must not panic.
	q.Push(&rtp.Packet{}, time.Now())
	if got := len(q.ch); got != captureAudioQueue {
		t.Fatalf("post-close depth = %d", got)
	}
	// Remaining packets are still drainable after close.
	drained := 0
	for range q.ch {
		drained++
	}
	if drained != captureAudioQueue {
		t.Fatalf("drained %d, want %d", drained, captureAudioQueue)
	}
}

// Depth/age/write/sync counters feed room health.
func TestCaptureQueueMetrics(t *testing.T) {
	q := newCaptureQueue(false)
	q.noteAge(time.Now().Add(-250*time.Millisecond), time.Now())
	q.noteWrite(3 * time.Millisecond)
	q.noteSync(7 * time.Millisecond)
	q.noteReanchor(50000, 90000) // 50k ticks @90k = ~555ms jump
	depth, ageMax, writeMax, ad, vd, fd := q.stats()
	_ = depth
	if ageMax < 240 || ageMax > 400 {
		t.Fatalf("ageMax = %dms", ageMax)
	}
	if writeMax != 3 {
		t.Fatalf("writeMax = %dms", writeMax)
	}
	if ad+vd+fd != 0 {
		t.Fatal("unexpected drops")
	}
	if q.reanchors.Load() != 1 {
		t.Fatalf("reanchors = %d", q.reanchors.Load())
	}
	if ms := q.maxDriftUs.Load() / 1000; ms < 550 || ms > 560 {
		t.Fatalf("maxDrift = %dms", ms)
	}
	if q.syncMaxUs.Load() != 7000 {
		t.Fatalf("syncMax = %dµs", q.syncMaxUs.Load())
	}
}

// The full capture hand-off path: recordPacket copy + metrics + frame-aware
// shed decision + non-blocking send. Compared against the Phase-0 baseline
// of the raw inline select (≈ EgressEnqueue shape, 136 ns/op).
func BenchmarkCaptureQueuePush(b *testing.B) {
	q := newCaptureQueue(true) // audio: no frame logic on the hot path
	p := &rtp.Packet{Header: rtp.Header{Timestamp: 960}, Payload: []byte{0xf8, 0xff, 0xfe}}
	at := time.Now()
	// Keep the queue from ever filling: drain concurrently.
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-q.ch:
			}
		}
	}()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		q.Push(p, at)
	}
	b.StopTimer()
	close(done)
}
