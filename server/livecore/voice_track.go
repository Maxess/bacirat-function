package livecore

import (
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"sync"
)

// A lane owns one dedicated track per listener, never a shared publisher
// track. Keep Pion codec negotiation and its interceptor/SRTP writer, but
// avoid a pooled packet and a fanout loop for every single-destination send.
type voiceTrack struct {
	*webrtc.TrackLocalStaticRTP
	mu     sync.Mutex
	writer webrtc.TrackLocalWriter
	ssrc   uint32
	pt     uint8
	header rtp.Header
}

func (v *voiceTrack) Bind(c webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.writer != nil {
		return webrtc.RTPCodecParameters{}, ErrDenied
	}
	codec, err := v.TrackLocalStaticRTP.Bind(c)
	if err == nil {
		v.writer = c.WriteStream()
		v.ssrc = uint32(c.SSRC())
		v.pt = uint8(codec.PayloadType)
	}
	return codec, err
}
func (v *voiceTrack) Unbind(c webrtc.TrackLocalContext) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.TrackLocalStaticRTP.Unbind(c); err != nil {
		return err
	}
	v.writer = nil
	v.header = rtp.Header{}
	return nil
}
func (v *voiceTrack) WriteRTP(p *rtp.Packet) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.writer == nil {
		return nil
	}
	v.header = p.Header
	v.header.SSRC = v.ssrc
	v.header.PayloadType = v.pt
	if v.header.PaddingSize == 0 {
		v.header.PaddingSize = p.PaddingSize
	}
	_, err := v.writer.WriteRTP(&v.header, p.Payload)
	return err
}
