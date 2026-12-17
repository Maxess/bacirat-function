package livecore

import (
	"sync/atomic"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// A publisher can be recording or feeding a voice lane without any direct
// subscribers. Only skip the redundant static-track write, never ingress,
// recording, timestamp progression, or the separate Opus lane fanout.
type publisherTrack struct {
	*webrtc.TrackLocalStaticRTP
	bindings atomic.Int32
}

func (p *publisherTrack) Bind(c webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	// Count in-progress binds so no packet is skipped after Pion installs one.
	p.bindings.Add(1)
	codec, err := p.TrackLocalStaticRTP.Bind(c)
	if err != nil {
		p.bindings.Add(-1)
	}
	return codec, err
}
func (p *publisherTrack) Unbind(c webrtc.TrackLocalContext) error {
	err := p.TrackLocalStaticRTP.Unbind(c)
	if err == nil {
		p.bindings.Add(-1)
	}
	return err
}
func (p *publisherTrack) WriteRTP(packet *rtp.Packet) error {
	if p.bindings.Load() == 0 {
		return nil
	}
	return p.TrackLocalStaticRTP.WriteRTP(packet)
}
