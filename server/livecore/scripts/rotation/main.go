// Local WebRTC SFU benchmark. One camera and two alternating pairs of audio publishers per room.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/gorilla/websocket"
	w "github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/pion/webrtc/v4/pkg/media/ivfreader"
	"github.com/pion/webrtc/v4/pkg/media/oggreader"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type M = map[string]any

var gal bool
var con, errN, video, audio, total, gaps, duplicate, disco atomic.Int64
var api = w.NewAPI()
var epoch time.Time
var measuring atomic.Bool
var delays = make(chan int, 100000)
var hc = http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
	return net.Dial("unix", "/tmp/bench/control.sock")
}}}

func must(e error) {
	if e != nil {
		panic(e)
	}
}

type client struct {
	id, room   string
	ws         *websocket.Conn
	mu         sync.Mutex
	pcs        map[string]*w.PeerConnection
	gotA, gotV atomic.Int64
	up         *w.TrackLocalStaticSample
}

func (c *client) send(m M) { c.mu.Lock(); defer c.mu.Unlock(); must(c.ws.WriteJSON(m)) }
func (c *client) peer(id string) *w.PeerConnection {
	p, e := api.NewPeerConnection(w.Configuration{})
	must(e)
	c.mu.Lock()
	c.pcs[id] = p
	c.mu.Unlock()
	p.OnConnectionStateChange(func(s w.PeerConnectionState) {
		if s == w.PeerConnectionStateConnected {
			con.Add(1)
		}
		if s == w.PeerConnectionStateFailed || s == w.PeerConnectionStateDisconnected {
			disco.Add(1)
		}
	})
	p.OnTrack(func(t *w.TrackRemote, _ *w.RTPReceiver) {
		v := t.Kind() == w.RTPCodecTypeVideo
		var last uint16
		first := true
		prev := -1
		for {
			pkt, _, e := t.ReadRTP()
			if e != nil {
				return
			}
			if !measuring.Load() {
				continue
			}
			if !first {
				d := int16(pkt.SequenceNumber - last)
				if d <= 0 {
					duplicate.Add(1)
					continue
				}
				gaps.Add(int64(d - 1))
			}
			first = false
			last = pkt.SequenceNumber
			total.Add(int64(len(pkt.Payload)))
			if v {
				video.Add(1)
				c.gotV.Add(1)
			} else {
				audio.Add(1)
				c.gotA.Add(1)
				ms := int(time.Since(epoch).Milliseconds())
				if ms/2000 != prev {
					prev = ms / 2000
					delays <- ms % 2000
				}
			}
		}
	})
	return p
}
func local(p *w.PeerConnection, s w.SessionDescription) string {
	done := w.GatheringCompletePromise(p)
	must(p.SetLocalDescription(s))
	<-done
	return p.LocalDescription().SDP
}
func (c *client) read() {
	for {
		var m struct {
			Type, ID, SDP, Error string
			Candidate            w.ICECandidateInit
		}
		if e := c.ws.ReadJSON(&m); e != nil {
			disco.Add(1)
			return
		}
		if m.Error != "" || m.Type == "abort" || m.Type == "close" {
			if errN.Add(1) < 6 {
				fmt.Println("error", m.Type, m.Error, m.ID)
			}
			continue
		}
		if m.Type == "ping" {
			c.send(M{"type": "pong"})
			continue
		}
		if m.ID == "" {
			continue
		}
		c.mu.Lock()
		p := c.pcs[m.ID]
		c.mu.Unlock()
		if m.Type == "offer" {
			if p == nil {
				p = c.peer(m.ID)
			}
			must(p.SetRemoteDescription(w.SessionDescription{Type: w.SDPTypeOffer, SDP: m.SDP}))
			s, e := p.CreateAnswer(nil)
			must(e)
			c.send(M{"type": "answer", "id": m.ID, "sdp": local(p, s)})
		} else if p != nil && m.Type == "ice" {
			must(p.AddICECandidate(m.Candidate))
		} else if p != nil && m.SDP != "" {
			must(p.SetRemoteDescription(w.SessionDescription{Type: w.SDPTypeAnswer, SDP: m.SDP}))
		}
	}
}
func join(r, i int) *client {
	c := &client{id: fmt.Sprintf("%032x", 100*r+i+1), room: fmt.Sprint("r", r), pcs: map[string]*w.PeerConnection{}}
	path := "live/ws"
	if gal {
		path = "ws"
	}
	var e error
	c.ws, _, e = websocket.DefaultDialer.Dial("ws://127.0.0.1:19182/"+path, map[bool]http.Header{false: {"Origin": {"https://lab.example.test"}}}[gal])
	must(e)
	var m M
	if gal {
		c.send(M{"type": "handshake", "version": []string{"2"}, "id": c.id})
		must(c.ws.ReadJSON(&m))
		c.send(M{"type": "join", "kind": "join", "group": c.room, "username": c.id, "password": "localtest"})
		for {
			must(c.ws.ReadJSON(&m))
			if m["type"] == "joined" {
				if m["kind"] != "join" {
					panic(m)
				}
				break
			}
		}
		c.send(M{"type": "request", "request": M{"": []string{"audio", "video"}}})
	} else {
		b, _ := json.Marshal(M{"Lesson": "pion:" + c.room, "Epoch": "one", "User": c.id, "SID": "s" + c.id, "Staff": i == 0, "Deadline": epoch.Unix() + 900})
		resp, e := hc.Post("http://local/ticket", "application/json", bytes.NewReader(b))
		must(e)
		must(json.NewDecoder(resp.Body).Decode(&m))
		resp.Body.Close()
		c.send(m)
		must(c.ws.ReadJSON(&m))
		if m["Snapshot"] == nil {
			panic(m)
		}
	}
	go c.read()
	return c
}
func (c *client) open(src *client, v bool) {
	id := src.id
	kind, mime, right := w.RTPCodecTypeAudio, w.MimeTypeOpus, 1
	if v {
		kind, mime, right = w.RTPCodecTypeVideo, w.MimeTypeVP8, 2
	}
	p := c.peer(id)
	op := "subscribe"
	if c == src {
		op = "publish"
		t, e := w.NewTrackLocalStaticSample(w.RTPCodecCapability{MimeType: mime}, "media", "test")
		must(e)
		c.up = t
		s, e := p.AddTrack(t)
		must(e)
		go func() {
			for {
				if _, _, e := s.ReadRTCP(); e != nil {
					return
				}
			}
		}()
	} else {
		_, e := p.AddTransceiverFromKind(kind, w.RTPTransceiverInit{Direction: w.RTPTransceiverDirectionRecvonly})
		must(e)
	}
	s, e := p.CreateOffer(nil)
	must(e)
	sdp := local(p, s)
	if gal {
		c.send(M{"type": "offer", "source": id, "username": id, "id": id, "label": "camera", "sdp": sdp})
	} else {
		c.send(M{"Op": op, "ID": id, "User": map[bool]string{true: "", false: id}[c == src], "SID": "s" + id, "Rights": right, "SDP": sdp})
	}
}
func main() {
	gal = os.Args[1] == "gal"
	n, _ := strconv.Atoi(os.Args[2])
	seconds, _ := strconv.Atoi(os.Args[3])
	epoch = time.Now()
	var a, v [][]byte
	f, _ := os.Open("clip.ivf")
	iv, _, e := ivfreader.NewWith(f)
	must(e)
	for {
		b, _, e := iv.ParseNextFrame()
		if e != nil {
			break
		}
		v = append(v, b)
	}
	f, _ = os.Open("clip.ogg")
	og, _, e := oggreader.NewWith(f)
	must(e)
	for {
		b, _, e := og.ParseNextPage()
		if e != nil {
			break
		}
		if len(b) > 0 && !bytes.HasPrefix(b, []byte("Opus")) {
			a = append(a, b)
		}
	}
	var rooms [][]*client
	var users []*client
	for r := 0; r < n; r++ {
		var room []*client
		size := 33
		if r < 3 {
			size++
		}
		for i := 0; i < size; i++ {
			c := join(r, i)
			room = append(room, c)
			users = append(users, c)
			if !gal && i > 0 && i <= 4 {
				room[0].send(M{"Op": "grant", "User": c.id, "SID": "s" + c.id, "Rights": 1})
			}
		}
		rooms = append(rooms, room)
		time.Sleep(60 * time.Millisecond)
		for i, c := range room[:5] {
			c.open(c, i == 0)
		}
		time.Sleep(150 * time.Millisecond)
		for j := 0; j < 10; j++ {
			for _, c := range room[1:5] {
				must(c.up.WriteSample(media.Sample{Data: a[j], Duration: 20 * time.Millisecond}))
			}
			if j%5 == 0 {
				must(room[0].up.WriteSample(media.Sample{Data: v[j/5], Duration: 100 * time.Millisecond}))
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !gal {
			for _, c := range room {
				for j, s := range room[:5] {
					if s != c {
						c.open(s, j == 0)
					}
				}
				time.Sleep(18 * time.Millisecond)
			}
		}
		fmt.Println("room", r, con.Load(), errN.Load())
	}
	step := func(i int) {
		for _, room := range rooms {
			if i%5 == 0 {
				must(room[0].up.WriteSample(media.Sample{Data: v[i/5%len(v)], Duration: 100 * time.Millisecond}))
			}
			for j := 1 + (i/100%2)*2; j <= 2+(i/100%2)*2; j++ {
				must(room[j].up.WriteSample(media.Sample{Data: a[(i+j)%len(a)], Duration: 20 * time.Millisecond}))
			}
		}
	}
	for i := 0; i < 1500; i++ {
		step(i)
		time.Sleep(20 * time.Millisecond)
		if i >= 399 && con.Load() >= int64(len(users)*5) {
			break
		}
		if i%250 == 0 {
			fmt.Println("warming", con.Load(), errN.Load())
		}
	}
	time.Sleep(200 * time.Millisecond)
	fmt.Println("READY", len(users), con.Load(), disco.Load(), errN.Load())
	epoch = time.Now()
	measuring.Store(true)
	for i := 0; i < seconds*50; i++ {
		time.Sleep(time.Until(epoch.Add(time.Duration(i) * 20 * time.Millisecond)))
		step(i)
		if i%1500 == 1499 {
			fmt.Println("progress", (i+1)/50, video.Load(), audio.Load(), gaps.Load(), disco.Load())
		}
	}
	time.Sleep(time.Until(epoch.Add(time.Duration(seconds) * time.Second)))
	measuring.Store(false)
	var minV, minA int64 = 1 << 60, 1 << 60
	zeroV, zeroA := 0, 0
	for _, r := range rooms {
		for i, c := range r {
			if i != 0 {
				minV = min(minV, c.gotV.Load())
				if c.gotV.Load() == 0 {
					zeroV++
				}
			}
			minA = min(minA, c.gotA.Load())
			if c.gotA.Load() == 0 {
				zeroA++
			}
		}
	}
	hist := make([]int, 2000)
	for len(delays) > 0 {
		hist[<-delays]++
	}
	res, _ := json.Marshal(M{"video": video.Load(), "audio": audio.Load(), "payload": total.Load(), "seqGaps": gaps.Load(), "late": duplicate.Load(), "events": disco.Load(), "errors": errN.Load(), "minV": minV, "minA": minA, "zeroV": zeroV, "zeroA": zeroA, "hist": hist})
	fmt.Println(string(res))
}
