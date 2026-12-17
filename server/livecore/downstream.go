package livecore

import (
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/nack"
	"github.com/pion/interceptor/pkg/report"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// Subscribers only receive RTP. Preserve sender reports and video retransmission,
// but do not allocate inbound loss trackers, TWCC generators or stats collectors
// for every listener. Publisher feedback remains on the full Pion stack.
func downstreamAPI(se webrtc.SettingEngine, video bool) (*webrtc.API, error) {
	m := &webrtc.MediaEngine{}
	if err := m.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2, SDPFmtpLine: "minptime=10;useinbandfec=1"}, PayloadType: 111}, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, err
	}
	if err := m.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000, RTCPFeedback: []webrtc.RTCPFeedback{{Type: "nack"}, {Type: "nack", Parameter: "pli"}}}, PayloadType: 96}, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, err
	}
	r := &interceptor.Registry{}
	// Only downstream timing reports. Keep publisher clocks, immediate
	// PLI/NACK feedback and the media packet cadence unchanged.
	sr, err := report.NewSenderInterceptor(report.SenderInterval(2 * time.Second))
	if err != nil {
		return nil, err
	}
	r.Add(sr)
	// Opus-only subscriptions never negotiate NACK. Avoid the per-PC
	// responder and its retention state; AV bundles still need both.
	if !video {
		return webrtc.NewAPI(webrtc.WithSettingEngine(se), webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(r)), nil
	}
	responder, err := nack.NewResponderInterceptor(nack.ResponderSize(128), nack.DisableCopy())
	if err != nil {
		return nil, err
	}
	r.Add(responder)
	r.Add(videoHeader{})
	return webrtc.NewAPI(webrtc.WithSettingEngine(se), webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(r)), nil
}

// TrackLocalStaticRTP reuses its header while rewriting SSRC/PT for each
// binding. Freeze that header before NACK retention. TrackRemote.ReadRTP
// allocates a fresh immutable payload per packet, shared across all viewers.
// Keep this wrapper outside the responder (last in the registry).
type videoHeader struct{ interceptor.NoOp }

func (videoHeader) NewInterceptor(string) (interceptor.Interceptor, error) {
	return &videoHeader{}, nil
}
func (videoHeader) BindLocalStream(info *interceptor.StreamInfo, w interceptor.RTPWriter) interceptor.RTPWriter {
	if info.MimeType == webrtc.MimeTypeOpus {
		return w
	}
	return interceptor.RTPWriterFunc(func(h *rtp.Header, p []byte, a interceptor.Attributes) (int, error) {
		frozen := *h
		return w.Write(&frozen, p, a)
	})
}
