// Independent loopback WebRTC subscribers for a CPU-limited load generator.
// Counts decrypted RTP on each transport, not decoded pictures or sound.
package main

import (
	"crypto/rand"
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
	Group, Password string
	Lanes           bool
	Port            int
	Origin          string
	Tickets         []struct{ Ticket string }
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func connect(b batch, ticket string, c *counters) {
	port, origin := b.Port, b.Origin
	path := "/live/ws"
	if b.Group != "" {
		path = "/ws"
	}
	if b.Group != "" {
		origin = fmt.Sprintf("http://127.0.0.1:%d", port)
	}
	ws, _, e := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d%s", port, path), http.Header{"Origin": {origin}})
	must(e)
	if b.Group == "" {
		must(ws.WriteJSON(map[string]string{"Ticket": ticket}))
		_, _, e = ws.ReadMessage()
		must(e)
	}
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
	if b.Group != "" {
		galene(ws, pc, b)
		return
	}
	kinds := []webrtc.RTPCodecType{webrtc.RTPCodecTypeAudio, webrtc.RTPCodecTypeVideo}
	slot := 0
	if b.Lanes {
		kinds = append([]webrtc.RTPCodecType{webrtc.RTPCodecTypeAudio, webrtc.RTPCodecTypeAudio}, kinds...)
		slot = 1
	}
	for _, k := range kinds {
		_, e = pc.AddTransceiverFromKind(k, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
		must(e)
	}
	offer, e := pc.CreateOffer(nil)
	must(e)
	done := webrtc.GatheringCompletePromise(pc)
	must(pc.SetLocalDescription(offer))
	<-done
	must(ws.WriteJSON(map[string]any{"ID": "av", "Slot": slot, "Op": "subscribe", "User": "teacher", "SID": "PA_teacher", "Rights": 3, "SDP": pc.LocalDescription().SDP}))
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
		go connect(b, t.Ticket, &peers[i])
		time.Sleep(140 * time.Millisecond)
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

// Loopback only. One classroom publisher per group; answer with gathered ICE.
func galene(ws *websocket.Conn, pc *webrtc.PeerConnection, b batch) {
	var nonce [16]byte
	var pending []webrtc.ICECandidateInit
	_, err := rand.Read(nonce[:])
	must(err)
	id := fmt.Sprintf("%x", nonce)
	must(ws.WriteJSON(map[string]any{"type": "handshake", "version": []string{"2"}, "id": id}))
	for {
		var m struct {
			Type, Kind, ID, SDP, Error string
			Candidate                  webrtc.ICECandidateInit
		}
		must(ws.ReadJSON(&m))
		switch m.Type {
		case "handshake":
			must(ws.WriteJSON(map[string]string{"type": "join", "kind": "join", "group": b.Group, "username": id, "password": b.Password}))
		case "joined":
			if m.Kind != "join" {
				panic(m.Error)
			}
			must(ws.WriteJSON(map[string]any{"type": "request", "request": map[string][]string{"": {"audio", "video"}}}))
		case "ping":
			must(ws.WriteJSON(map[string]string{"type": "pong"}))
		case "offer":
			must(pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: m.SDP}))
			for _, c := range pending {
				must(pc.AddICECandidate(c))
			}
			pending = nil
			a, e := pc.CreateAnswer(nil)
			must(e)
			done := webrtc.GatheringCompletePromise(pc)
			must(pc.SetLocalDescription(a))
			<-done
			must(ws.WriteJSON(map[string]string{"type": "answer", "id": m.ID, "sdp": pc.LocalDescription().SDP}))
		case "ice":
			if pc.RemoteDescription() == nil {
				pending = append(pending, m.Candidate)
				continue
			}
			must(pc.AddICECandidate(m.Candidate))
		}
	}
}
