// Independent loopback WebRTC subscribers for a CPU-limited load generator.
// Counts decrypted RTP on each transport, not decoded pictures or sound.
package main

import (
	"encoding/json"
	"fmt"
	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

type counters struct{ audio, video, bytes atomic.Uint64 }
type batch struct {
	Port    int
	Origin  string
	Tickets []struct{ Ticket string }
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func connect(port int, origin, ticket string, c *counters) {
	ws, _, e := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/live/ws", port), http.Header{"Origin": {origin}})
	must(e)
	must(ws.WriteJSON(map[string]string{"Ticket": ticket}))
	_, _, e = ws.ReadMessage()
	must(e)
	pc, e := webrtc.NewPeerConnection(webrtc.Configuration{})
	must(e)
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		counter := &c.audio
		if t.Kind() == webrtc.RTPCodecTypeVideo {
			counter = &c.video
		}
		buf := make([]byte, 2048)
		for {
			n, _, err := t.Read(buf)
			if err != nil {
				return
			}
			counter.Add(1)
			c.bytes.Add(uint64(n))
		}
	})
	for _, k := range []webrtc.RTPCodecType{webrtc.RTPCodecTypeAudio, webrtc.RTPCodecTypeVideo} {
		_, e = pc.AddTransceiverFromKind(k, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
		must(e)
	}
	offer, e := pc.CreateOffer(nil)
	must(e)
	done := webrtc.GatheringCompletePromise(pc)
	must(pc.SetLocalDescription(offer))
	<-done
	must(ws.WriteJSON(map[string]any{"ID": "av", "Op": "subscribe", "User": "teacher", "SID": "PA_teacher", "Rights": 3, "SDP": pc.LocalDescription().SDP}))
	for {
		var msg struct{ SDP, ID, Error string }
		must(ws.ReadJSON(&msg))
		if msg.ID == "av" {
			if msg.Error != "" {
				panic(msg.Error)
			}
			must(pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: msg.SDP}))
		}
	}
}
func main() {
	dec := json.NewDecoder(os.Stdin)
	var b batch
	must(dec.Decode(&b))
	if len(os.Args) == 2 && os.Args[1] == "publish" {
		publish(b)
		return
	}
	if len(b.Tickets) < 1 || len(b.Tickets) > 58 {
		panic("count")
	}
	peers := make([]counters, len(b.Tickets))
	for i, t := range b.Tickets {
		go connect(b.Port, b.Origin, t.Ticket, &peers[i])
		time.Sleep(12 * time.Millisecond)
	}
	deadline := time.Now().Add(30 * time.Second)
	for i := range peers {
		for peers[i].audio.Load() == 0 || peers[i].video.Load() == 0 {
			if time.Now().After(deadline) {
				panic("missing RTP")
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	fmt.Println("ready")
	var seconds int
	must(dec.Decode(&seconds))
	if seconds < 5 || seconds > 9900 {
		panic("seconds")
	}
	var bytes uint64
	start := time.Now()
	for left := seconds; left > 0; {
		for i := range peers {
			peers[i].audio.Store(0)
			peers[i].video.Store(0)
			peers[i].bytes.Store(0)
		}
		step := min(5, left)
		time.Sleep(time.Duration(step) * time.Second)
		left -= step
		for i := range peers {
			if peers[i].audio.Load() == 0 || peers[i].video.Load() == 0 {
				panic("RTP stalled")
			}
			bytes += peers[i].bytes.Load()
		}
	}
	fmt.Println(float64(bytes) * 8 / time.Since(start).Seconds() / 1e6)
}
