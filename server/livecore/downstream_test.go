package livecore

import (
	"github.com/pion/interceptor"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"testing"
)

// Model TrackLocalStaticRTP reusing the same header for the second viewer.
// Retransmission must see the first viewer's SSRC and original sequence.
func TestVideoRetentionIsolation(t *testing.T) {
	var retained []*rtp.Header
	data := []byte{1, 2, 3}
	writer := videoHeader{}.BindLocalStream(&interceptor.StreamInfo{MimeType: webrtc.MimeTypeVP8}, interceptor.RTPWriterFunc(func(h *rtp.Header, p []byte, _ interceptor.Attributes) (int, error) {
		if &p[0] != &data[0] {
			t.Fatal("copied payload")
		}
		retained = append(retained, h)
		return len(p), nil
	}))
	h := rtp.Header{SSRC: 1, SequenceNumber: 17}
	for i := uint32(1); i <= 2; i++ {
		h.SSRC = i
		if _, e := writer.Write(&h, data, nil); e != nil {
			t.Fatal(e)
		}
	}
	h = rtp.Header{}
	for i, v := range retained {
		if v.SSRC != uint32(i+1) || v.SequenceNumber != 17 {
			t.Fatal("aliased header", v)
		}
	}
}
