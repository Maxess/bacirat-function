package livecore

import (
	"github.com/pion/rtcp"
	"testing"
	"time"
)

func TestSenderClockAV(t *testing.T) {
	s := new(Session)
	a, v := &link{source: ScreenSound}, &link{source: Screen}
	a.ssrc.Store(1)
	v.ssrc.Store(2)
	now := time.Now()
	const base = uint64(98) << 32
	s.observeReport(a, &rtcp.SenderReport{SSRC: 1, NTPTime: base, RTPTime: 1000}, now)
	s.observeReport(v, &rtcp.SenderReport{SSRC: 2, NTPTime: base + 1<<31, RTPTime: 46000}, now.Add(770*time.Millisecond))
	stamp := uint32(1000)
	stamp -= 48000
	audio, ok := a.mediaTime(stamp, now.Add(-980*time.Millisecond))
	if !ok {
		t.Fatal("audio")
	}
	stamp = 1000
	stamp -= 90000
	video, ok := v.mediaTime(stamp, now.Add(-630*time.Millisecond))
	if !ok || !audio.Equal(video) {
		t.Fatal(audio, video)
	}
	if _, ok := v.mediaTime(stamp, now.Add(2*time.Second)); ok {
		t.Fatal("accepted obsolete report")
	}
}

// The uint32 RTP timestamp wrap maps through the same anchor without a
// jump: signed modular difference keeps continuity across zero.
func TestSenderClockStampWraparound(t *testing.T) {
	s := new(Session)
	v := &link{source: Screen}
	v.ssrc.Store(9)
	now := time.Now()
	const base = uint64(98) << 32
	s.observeReport(v, &rtcp.SenderReport{SSRC: 9, NTPTime: base, RTPTime: 0xffffff00}, now)
	// 2 s of 90 kHz video later the clock has wrapped past zero.
	stamp := uint32(0xffffff00)
	ts := stamp + 180000 // runtime wrap
	at, ok := v.mediaTime(ts, now.Add(2*time.Second))
	if !ok {
		t.Fatal("wrap mapping rejected")
	}
	if d := at.Sub(now.Add(2 * time.Second)); d < -50*time.Millisecond || d > 50*time.Millisecond {
		t.Fatalf("wrapped mapping off by %v", d)
	}
	// And a pre-wrap timestamp still resolves backwards through the anchor.
	at2, ok := v.mediaTime(0xffffff00-90000, now.Add(-time.Second))
	if !ok {
		t.Fatal("pre-wrap mapping rejected")
	}
	if d := at2.Sub(now.Add(-time.Second)); d < -50*time.Millisecond || d > 50*time.Millisecond {
		t.Fatalf("pre-wrap mapping off by %v", d)
	}
}
