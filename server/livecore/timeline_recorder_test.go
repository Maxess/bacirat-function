package livecore

import (
	"sync"
	"testing"

	"github.com/pion/rtp"
)

func TestTrackRecorderFastGate(t *testing.T) {
	var recorder trackRecorder
	packet := &rtp.Packet{Header: rtp.Header{SequenceNumber: 7}, Payload: []byte{1, 2, 3}}

	// Inactive recording must leave the packet untouched and enqueue nothing.
	recorder.write(packet)
	if recorder.queue != nil {
		t.Fatal("inactive recorder unexpectedly has a queue")
	}

	q := make(chan arrival, 1)
	recorder.mu.Lock()
	recorder.queue = q
	recorder.active.Store(recorderActive)
	recorder.mu.Unlock()

	recorder.write(packet)
	select {
	case got := <-q:
		if got.p == packet || got.p.SequenceNumber != packet.SequenceNumber || len(got.p.Payload) != len(packet.Payload) {
			t.Fatal("active recorder did not queue an independent RTP packet header")
		}
	default:
		t.Fatal("active recorder did not enqueue the packet")
	}

	recorder.active.Store(recorderTransition)
	recorder.mu.Lock()
	recorder.queue = nil
	recorder.active.Store(recorderInactive)
	recorder.mu.Unlock()
	recorder.write(packet)
}

// Concurrent packet writers must never send to a closed queue while the room
// actor repeatedly toggles recording. This is specifically run under -race.
func TestTrackRecorderConcurrentStartStop(t *testing.T) {
	var recorder trackRecorder
	packet := &rtp.Packet{Header: rtp.Header{SequenceNumber: 9}, Payload: []byte{1, 2, 3}}
	stop := make(chan struct{})
	var writers sync.WaitGroup
	for i := 0; i < 4; i++ {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for {
				select {
				case <-stop:
					return
				default:
					recorder.write(packet)
				}
			}
		}()
	}
	for i := 0; i < 2000; i++ {
		// Same ordering as recording(): publish transition before the mutex.
		recorder.active.Store(recorderTransition)
		recorder.mu.Lock()
		if recorder.queue != nil {
			close(recorder.queue)
			recorder.queue = nil
		}
		q := make(chan arrival, 4)
		recorder.queue = q
		recorder.active.Store(recorderActive)
		recorder.mu.Unlock()

		recorder.active.Store(recorderTransition)
		recorder.mu.Lock()
		if recorder.queue != nil {
			close(recorder.queue)
			recorder.queue = nil
		}
		recorder.active.Store(recorderInactive)
		recorder.mu.Unlock()
	}
	close(stop)
	writers.Wait()
	if recorder.queue != nil {
		t.Fatal("recorder queue remained active after final stop")
	}
}
