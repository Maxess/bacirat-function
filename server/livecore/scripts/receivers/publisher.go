package main

import (
	"bytes"
	"fmt"
	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/pion/webrtc/v4/pkg/media/ivfreader"
	"github.com/pion/webrtc/v4/pkg/media/oggreader"
	"io"
	"net/http"
	"os"
	"time"
)

// Replay pre-encoded frames so the test machine doesn't need one live
// video transcoder per class. Files are produced by prepare-clip.sh.
func publish(b batch) {
	ws, _, e := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/live/ws", b.Port), http.Header{"Origin": {b.Origin}})
	must(e)
	must(ws.WriteJSON(map[string]string{"Ticket": b.Tickets[0].Ticket}))
	_, _, e = ws.ReadMessage()
	must(e)
	for i, mime := range []string{webrtc.MimeTypeOpus, webrtc.MimeTypeVP8} {
		id := fmt.Sprintf("up%d", i)
		pc, e := webrtc.NewPeerConnection(webrtc.Configuration{})
		must(e)
		track, e := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: mime}, id, "teacher")
		must(e)
		sender, e := pc.AddTrack(track)
		must(e)
		go func() {
			for {
				if _, _, err := sender.ReadRTCP(); err != nil {
					return
				}
			}
		}()
		offer, e := pc.CreateOffer(nil)
		must(e)
		done := webrtc.GatheringCompletePromise(pc)
		must(pc.SetLocalDescription(offer))
		<-done
		must(ws.WriteJSON(map[string]any{"ID": id, "Op": "publish", "Rights": i + 1, "SDP": pc.LocalDescription().SDP}))
		for {
			var msg struct{ SDP, ID string }
			must(ws.ReadJSON(&msg))
			if msg.ID == id {
				must(pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: msg.SDP}))
				break
			}
		}
		go replay(track, i == 0)
	}
	for {
		_, _, err := ws.ReadMessage()
		if err != nil {
			return
		}
	}
}
func replay(track *webrtc.TrackLocalStaticSample, audio bool) {
	var frames [][]byte
	duration := time.Second / 12
	if audio {
		duration = 20 * time.Millisecond
		f, e := os.Open(os.Getenv("REPLAY") + ".ogg")
		must(e)
		defer f.Close()
		r, _, e := oggreader.NewWith(f)
		must(e)
		for {
			p, _, e := r.ParseNextPage()
			if e == io.EOF {
				break
			}
			must(e)
			if !bytes.HasPrefix(p, []byte("OpusTags")) {
				frames = append(frames, p)
			}
		}
	} else {
		f, e := os.Open(os.Getenv("REPLAY") + ".ivf")
		must(e)
		defer f.Close()
		r, _, e := ivfreader.NewWith(f)
		must(e)
		for {
			p, _, e := r.ParseNextFrame()
			if e == io.EOF {
				break
			}
			must(e)
			frames = append(frames, p)
		}
	}
	if len(frames) == 0 {
		panic("empty clip")
	}
	tick := time.NewTicker(duration)
	defer tick.Stop()
	for {
		for _, frame := range frames {
			<-tick.C
			must(track.WriteSample(media.Sample{Data: frame, Duration: duration}))
		}
	}
}
