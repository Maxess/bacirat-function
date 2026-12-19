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
