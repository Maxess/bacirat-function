package main

import (
	"math"
	"testing"
	"time"
)

func TestPlanMicrophoneDutyCycle(t *testing.T) {
	epoch := time.Unix(1_800_000_000, 0)
	end := epoch.Add(24 * time.Second)
	const step = 10 * time.Millisecond

	var activeSamples, samples int
	var peak int
	var heard [planSchools][3]bool
	for at := epoch; at.Before(end); at = at.Add(step) {
		concurrent, activeRooms := 0, [planSchools]int{}
		for roomIndex := 0; roomIndex < planSchools; roomIndex++ {
			for owner := 0; owner < 3; owner++ {
				s := stream{owner: owner, intermittent: true, roomIndex: roomIndex, speechEpoch: epoch}
				if speaking, _ := s.speechTurn(at); speaking {
					concurrent++
					activeRooms[roomIndex]++
					heard[roomIndex][owner] = true
				}
			}
		}
		for roomIndex, count := range activeRooms {
			if count > 1 {
				t.Fatalf("classroom %d has %d simultaneous microphone publishers at %s", roomIndex+1, count, at.Sub(epoch))
			}
		}
		if concurrent > planSchools {
			t.Fatalf("%d simultaneous microphones exceeds the four-room bound", concurrent)
		}
		activeSamples += concurrent
		samples++
		if concurrent > peak {
			peak = concurrent
		}
	}

	mean := float64(activeSamples) / float64(samples)
	if math.Abs(mean-3) > .001 {
		t.Fatalf("expected three active microphone equivalents on average, got %.3f", mean)
	}
	if peak != 3 {
		t.Fatalf("expected the two-second room stagger to cap the scheduled peak at three, got %d", peak)
	}
	for roomIndex := range heard {
		for owner, wasHeard := range heard[roomIndex] {
			if !wasHeard {
				t.Fatalf("classroom %d never scheduled microphone owner %d", roomIndex+1, owner)
			}
		}
	}
}
