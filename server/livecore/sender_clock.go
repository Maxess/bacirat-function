package livecore

import (
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
)

// A browser publishes through separate PeerConnections. RTCP SRs correlate
// their independent RTP clocks to one sender NTP clock. Never compare client
// wall time directly to server time, or share an anchor across admissions.
type senderAnchor struct {
	ntp uint64
	at  time.Time
}
type mediaAnchor struct {
	stamp uint32
	at    time.Time
}
type mediaClock struct{ report atomic.Pointer[mediaAnchor] }

func (s *Session) observeReport(l *link, sr *rtcp.SenderReport, now time.Time) {
	if sr.SSRC != l.ssrc.Load() || sr.NTPTime == 0 {
		return
	}
	base := s.senderBase.Load()
	if base == nil {
		s.senderBase.CompareAndSwap(nil, &senderAnchor{sr.NTPTime, now})
		base = s.senderBase.Load()
	}
	delta := int64(sr.NTPTime - base.ntp)
	seconds := delta >> 32
	if seconds < -86400 || seconds > 86400 {
		return
	}
	at := base.at.Add(time.Duration(seconds)*time.Second + time.Duration(uint32(delta))*time.Second/(1<<32))
	if diff := now.Sub(at); diff < -time.Second || diff > time.Second {
		return
	}
	l.mediaClock.report.Store(&mediaAnchor{sr.RTPTime, at})
}
func (s *Session) reports(l *link, r *webrtc.RTPReceiver) {
	for {
		packets, _, err := r.ReadRTCP()
		if err != nil {
			return
		}
		now := time.Now()
		for _, p := range packets {
			if sr, ok := p.(*rtcp.SenderReport); ok {
				s.observeReport(l, sr, now)
			}
		}
	}
}
func (l *link) mediaTime(ts uint32, arrival time.Time) (time.Time, bool) {
	a := l.mediaClock.report.Load()
	if a == nil {
		return arrival, false
	}
	rate := int64(90000)
	if l.audio() {
		rate = 48000
	}
	// Signed modular difference handles wrap, including a report that arrives
	// after the first keyframe. Reject stale or implausible clock mappings.
	at := a.at.Add(time.Duration(int64(int32(ts-a.stamp)) * int64(time.Second) / rate))
	if diff := arrival.Sub(at); diff < -time.Second || diff > time.Second {
		return arrival, false
	}
	return at, true
}
