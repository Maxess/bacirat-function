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
var thumbnails = os.Getenv("THUMBNAILS") == "1"
var pairedVideo = os.Getenv("PAIR_VIDEO") == "1"
var adaptive = os.Getenv("CLASS15") == "1"
var timeline = os.Getenv("TIMELINE") == "1"
var classroom = os.Getenv("CLASSROOM") == "1"
var strokes, pages, previews, chats atomic.Int64

func camera(i int) bool { return i == 0 || classroom && i == 7 }

var recoveredAudio, recoveredVideo atomic.Int64
var con, errN, video, audio, total, gaps, duplicate, disco atomic.Int64
var api = w.NewAPI()
var epoch time.Time
var measuring atomic.Bool
var delays [2000]atomic.Int64
var markers = os.Getenv("MARKERS") == "1"
var recording = os.Getenv("RECORD") == "1"
var churn = os.Getenv("CHURN") == "1"
var stable = os.Getenv("STABLE") == "1"
var switches = os.Getenv("SWITCH") == "1"
var grants, revokes, closed, rejoins atomic.Int64
var activePair [9]atomic.Int32
var boot = time.Now()
var hc = http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
	return net.Dial("unix", "/tmp/bench/control.sock")
}}}

func must(e error) {
	if e != nil {
		panic(e)
	}
}

type client struct {
	id, room               string
	ws                     *websocket.Conn
	mu                     sync.Mutex
	pcs                    map[string]*w.PeerConnection
	gotA, gotV             atomic.Int64
	up, archive, tone, low *w.TrackLocalStaticSample
	micSlot                atomic.Int64
	leaving                atomic.Bool
	allowed                atomic.Bool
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
		var missing uint64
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
					bit := uint64(1) << uint(-int(d))
					if missing&bit != 0 {
						missing &^= bit
						if v {
							recoveredVideo.Add(1)
						} else {
							recoveredAudio.Add(1)
						}
					}
					continue
				}
				missing = missing<<uint(d) | ((uint64(1) << uint(d)) - 2)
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
				// In marker mode the Opus padding length identifies the publisher.
				// Ignore queued audio from the previous pair, and exclude warmup.
				if markers {
					if len(pkt.Payload) < 3 || pkt.Payload[1] != 0x41 || ms < 2000 {
						continue
					}
					user := int(pkt.Payload[2])
					if user < 1 || user > 4 || (user-1)/2 != ms/2000%2 {
						continue
					}
				}
				if ms/2000 != prev {
					prev = ms / 2000
					delays[ms%2000].Add(1)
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
	pending := map[string][]w.ICECandidateInit{}
	for {
		var m struct {
			Type, ID, SDP, Error string
			Candidate            w.ICECandidateInit
			Event                struct {
				XY     string
				Kind   int
				Member struct {
					User    string
					Rights  int
					MicSlot int
				}
			}
		}
		if e := c.ws.ReadJSON(&m); e != nil {
			if c.leaving.Load() {
				return
			}
			disco.Add(1)
			return
		}
		if adaptive && m.Event.Kind == 12 && m.Event.Member.User == c.id && m.Event.Member.MicSlot > 0 {
			c.micSlot.Store(int64(m.Event.Member.MicSlot))
		}
		if classroom && m.Event.Kind == 0 && m.Event.XY != "" {
			previews.Add(1)
		}
		if classroom && m.Event.Kind == 4 {
			chats.Add(1)
		}
		if classroom && m.Event.Kind == 5 {
			strokes.Add(1)
		}
		if classroom && m.Event.Kind == 11 {
			pages.Add(1)
		}
		if m.Event.Kind == 3 && m.Event.Member.User == c.id {
			on := m.Event.Member.Rights&1 != 0
			c.allowed.Store(on)
			if on {
				grants.Add(1)
			} else {
				revokes.Add(1)
			}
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
		if m.Type == "ice" && (p == nil || p.RemoteDescription() == nil) {
			pending[m.ID] = append(pending[m.ID], m.Candidate)
			continue
		}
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
		if p != nil && p.RemoteDescription() != nil {
			for _, ice := range pending[m.ID] {
				must(p.AddICECandidate(ice))
			}
			delete(pending, m.ID)
		}
	}
}
func join(r, i int) *client {
	c := &client{id: fmt.Sprintf("%032x", 100*r+i+1), room: fmt.Sprint("r", r), pcs: map[string]*w.PeerConnection{}}
	if classroom && !gal && i > 0 {
		c.id = fmt.Sprintf("student-%d", 100*r+i)
	}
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
		route := "ticket"
		lesson := "pion:" + c.room
		ep := "one"
		if recording || classroom {
			ep = fmt.Sprintf("%024x", r+1)
			lesson = fmt.Sprintf("pion:bell-%d-%s", r+1, ep)
			if timeline && i == 0 || recording && (i == 0 || !switches && i == 1) {
				route = "record-ticket"
			}
		}
		b, _ := json.Marshal(M{"Timeline": timeline && i == 0, "Lesson": lesson, "Epoch": ep, "User": c.id, "SID": "s" + c.id, "Staff": i == 0 || recording && !switches && i == 1, "Deadline": boot.Unix() + 10000})
		resp, e := hc.Post("http://local/"+route, "application/json", bytes.NewReader(b))
		must(e)
		must(json.NewDecoder(resp.Body).Decode(&m))
		resp.Body.Close()
		if classroom {
			m["BoardWire"] = 1
		}
		c.send(m)
		must(c.ws.ReadJSON(&m))
		if m["Snapshot"] == nil {
			panic(m)
		}
	}
	go c.read()
	return c
}
func (c *client) open(src *client, v bool, archive ...bool) {
	id := src.id
	slot := 0
	if adaptive && !v && c != src && src.micSlot.Load() != 0 {
		slot = int(src.micSlot.Load())
		id = fmt.Sprintf("lane%d", slot)
	}
	if stable && !v && c != src {
		slot, _ = strconv.Atoi(src.id)
		id = fmt.Sprintf("lane%d", slot)
	}
	kind, mime, right := w.RTPCodecTypeAudio, w.MimeTypeOpus, 1
	if v {
		kind, mime, right = w.RTPCodecTypeVideo, w.MimeTypeVP8, 2
	}
	if len(archive) == 2 {
		right = 32
		if c == src {
			id = "thumbnail"
		}
	} else if len(archive) > 0 && !v {
		id = "tone"
		right = 16
	} else if len(archive) > 0 {
		id = "archive"
		right = 64
		if timeline && !archive[0] {
			if c != src {
				id = "screen"
			}
			right = 4
		}
	}
	if pairedVideo && id == "screen" {
		right = 6
	}
	multi := slot != 0 && os.Getenv("VOICE_BUNDLE") == "1"
	if multi {
		id = "voice"
		c.mu.Lock()
		exists := c.pcs[id] != nil
		c.mu.Unlock()
		if exists {
			return
		}
		slot = 1
	}
	p := c.peer(id)
	op := "subscribe"
	if c == src {
		op = "publish"
		t, e := w.NewTrackLocalStaticSample(w.RTPCodecCapability{MimeType: mime}, "media", "test")
		must(e)
		if right == 32 {
			c.low = t
		} else if len(archive) > 0 && !v {
			c.tone = t
		} else if len(archive) > 0 {
			c.archive = t
		} else {
			c.up = t
		}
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
		if right == 6 {
			_, e := p.AddTransceiverFromKind(kind, w.RTPTransceiverInit{Direction: w.RTPTransceiverDirectionRecvonly})
			must(e)
		}
		if multi {
			for i := 1; i < 3; i++ {
				_, e := p.AddTransceiverFromKind(kind, w.RTPTransceiverInit{Direction: w.RTPTransceiverDirectionRecvonly})
				must(e)
			}
		}
		_, e := p.AddTransceiverFromKind(kind, w.RTPTransceiverInit{Direction: w.RTPTransceiverDirectionRecvonly})
		must(e)
	}
	s, e := p.CreateOffer(nil)
	must(e)
	sdp := local(p, s)
	if slot != 0 {
		c.send(M{"Op": "subscribe", "ID": id, "Slot": slot, "Rights": 1, "SDP": sdp})
	} else if gal {
		c.send(M{"type": "offer", "source": id, "username": id, "id": id, "label": "camera", "sdp": sdp})
	} else {
		c.send(M{"Composite": recording, "Op": op, "ID": id, "User": map[bool]string{true: "", false: src.id}[c == src], "SID": "s" + src.id, "Rights": right, "SDP": sdp})
	}
}
func main() {
	gal = os.Args[1] == "gal"
	configureLoss()
	n, _ := strconv.Atoi(os.Args[2])
	seconds, _ := strconv.Atoi(os.Args[3])
	if adaptive && (!classroom || gal) || timeline && (!classroom || gal) || stable && !switches || n < 1 || n > 9 || seconds < 1 || seconds > 9000 || gal && (switches || recording || churn) || switches && (recording && !stable || churn) {
		panic("invalid test options")
	}
	for i := range activePair {
		activePair[i].Store(1)
	}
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
	var low [][]byte
	if thumbnails {
		if !adaptive {
			panic("THUMBNAILS needs CLASS15")
		}
		file, err := os.Open("low.ivf")
		must(err)
		defer file.Close()
		reader, _, err := ivfreader.NewWith(file)
		must(err)
		for len(low) < 32 {
			b, _, err := reader.ParseNextFrame()
			must(err)
			low = append(low, b)
		}
	}
	var scene [][]byte
	var mixed [][]byte
	if classroom {
		file, err := os.Open("mixed.ivf")
		must(err)
		defer file.Close()
		reader, _, err := ivfreader.NewWith(file)
		must(err)
		for len(mixed) < 50 {
			b, _, err := reader.ParseNextFrame()
			must(err)
			mixed = append(mixed, b)
		}
	}
	if recording && switches {
		file, err := os.Open("scene.ivf")
		must(err)
		defer file.Close()
		reader, _, err := ivfreader.NewWith(file)
		must(err)
		for len(scene) < 40 {
			b, _, err := reader.ParseNextFrame()
			must(err)
			scene = append(scene, b)
		}
	}
	pubs := 5
	if classroom {
		if stable || churn || switches || recording || markers {
			panic("incompatible mode")
		}
		pubs = 8
	}
	if switches || recording {
		pubs = 3
	}
	profile := os.Getenv("ACTIVITY_PROFILE") == "1"
	distributeScreen := profile || os.Getenv("DISTRIBUTE_SCREEN") == "1"
	if pairedVideo && !distributeScreen || distributeScreen && (!timeline || !classroom || gal) {
		panic("screen distribution requires Pion CLASSROOM and TIMELINE; PAIR_VIDEO requires screen distribution")
	}
	phases := []string{"idle", "board", "one", "three", "camera", "screen", "full", "full", "screen", "camera", "three", "one", "board", "idle"}
	if profile && (gal || !classroom || !timeline || !adaptive || recording || switches || churn || seconds != len(phases)*15) {
		panic("activity profile requires CLASSROOM, TIMELINE, CLASS15, 210s without churn, switches or RECORD")
	}
	var rooms [][]*client
	var users []*client
	for r := 0; r < n; r++ {
		var room []*client
		size := 33
		if os.Getenv("PUPILS300") == "1" {
			size++
		}
		if r < 3 {
			size++
		}
		if os.Getenv("FULL_ROOM") == "1" {
			size = 60
		}
		for i := 0; i < size; i++ {
			c := join(r, i)
			room = append(room, c)
			users = append(users, c)
			if !gal && i > 0 && i < pubs && !(recording && !switches && i == 1) {
				rights := 1
				if camera(i) {
					rights = 2
					if timeline {
						rights |= 4
					}
				}
				room[0].send(M{"Op": "grant", "User": c.id, "SID": "s" + c.id, "Rights": rights})
			}
		}
		rooms = append(rooms, room)
		time.Sleep(60 * time.Millisecond)
		for i, c := range room[:pubs] {
			c.open(c, camera(i))
		}
		if thumbnails {
			room[0].open(room[0], true, false, false)
		}
		if timeline {
			room[0].open(room[0], true, true)
			room[7].open(room[7], true, false)
			room[7].open(room[7], false, true)
		}
		if recording {
			room[0].open(room[0], true, true)
			if switches {
				room[0].open(room[0], false, true)
			}
		}
		time.Sleep(150 * time.Millisecond)
		for j := 0; j < 10; j++ {
			for _, c := range room[1:pubs] {
				if classroom && c == room[7] {
					continue
				}
				must(c.up.WriteSample(media.Sample{Data: a[j], Duration: 20 * time.Millisecond}))
			}
			if j%5 == 0 {
				if classroom {
					must(room[7].up.WriteSample(media.Sample{Data: mixed[j/5], Duration: 100 * time.Millisecond}))
				}
				must(room[0].up.WriteSample(media.Sample{Data: v[j/5], Duration: 100 * time.Millisecond}))
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !gal {
			if adaptive {
				for tries := 0; ; tries++ {
					slots := map[int64]bool{}
					for _, p := range room[1:7] {
						if slot := p.micSlot.Load(); slot > 0 {
							slots[slot] = true
						}
					}
					if len(slots) == 3 {
						break
					}
					if tries >= 200 {
						panic("three slot bindings required")
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			for index, c := range room {
				if stable {
					for _, id := range []string{"1", "2"} {
						c.open(&client{id: id}, false)
					}
				}
				if distributeScreen && c != room[7] {
					// Screen is a separate publication, not room[7]'s camera.
					c.open(room[7], true, false)
				}
				for j, s := range room[:pubs] {
					if pairedVideo && j == 7 {
						continue
					}
					if stable && j > 0 {
						continue
					}
					if thumbnails && j == 0 && index%2 == 1 {
						c.open(s, true, false, false)
					} else if s != c {
						c.open(s, camera(j))
					}
				}
				time.Sleep(18 * time.Millisecond)
			}
		}
		fmt.Println("room", r, con.Load(), errN.Load())
	}
	pair := 1
	var changing atomic.Bool
	var missed atomic.Int64
	// Keep negotiation and warmup identical; vary only samples sent over
	// already established transports during the measurement window.
	activity := "full"
	step := func(i int) {
		for r, room := range rooms {
			if classroom && measuring.Load() {
				time.Sleep(time.Until(epoch.Add(time.Duration(i)*20*time.Millisecond + time.Duration(r)*20*time.Millisecond/time.Duration(len(rooms)))))
			}
			if timeline && activity == "full" {
				must(room[7].tone.WriteSample(media.Sample{Data: a[i%len(a)], Duration: 20 * time.Millisecond}))
				if measuring.Load() && (i == 100 || i == 200 || i == 300 || i == 400) {
					kind := 2
					if i >= 300 {
						kind = 4
					}
					room[0].send(M{"Op": "record-view", "User": room[7].id, "SID": "s" + room[7].id, "Rights": kind, "Enabled": i%200 == 0})
				}
			}
			if (activity == "camera" || activity == "full") && thumbnails && (i*8)%50 < 8 {
				must(room[0].low.WriteSample(media.Sample{Data: low[(i*8/50)%32], Duration: 125 * time.Millisecond}))
			}
			if i%5 == 0 {
				sample := media.Sample{Data: v[i/5%len(v)], Duration: 100 * time.Millisecond}
				if activity == "full" || activity == "camera" {
					must(room[0].up.WriteSample(sample))
				}
				if timeline && activity == "full" {
					must(room[0].archive.WriteSample(sample))
				}
				if timeline && (activity == "screen" || activity == "full") {
					must(room[7].archive.WriteSample(sample))
				}
				if classroom && activity == "full" {
					sample.Data = mixed[i/5%len(mixed)]
					must(room[7].up.WriteSample(sample))
				}
				if recording {
					if switches {
						sample.Data = scene[i/5%40]
					}
					must(room[0].archive.WriteSample(sample))
				}
			}
			if recording && switches {
				// Recording-only reference: white + tone / black + silence.
				data := a[i%len(a)]
				if i/100%2 == 1 {
					data = []byte{0xf8, 0xff, 0xfe}
				}
				must(room[0].tone.WriteSample(media.Sample{Data: data, Duration: 20 * time.Millisecond}))
			}
			first := 1 + (i/100%2)*2
			if switches {
				first = int(activePair[r].Load())
				if first == 0 {
					continue
				}
			}
			if recording && !switches {
				first = 1
			}
			count := 2
			if classroom {
				count = 3
				first = 1 + 3*(i/100%2)
			}
			switch activity {
			case "one":
				first, count = 1, 1
			case "full", "three":
			default:
				count = 0
			}
			for j := first; j < first+count; j++ {
				data := a[(i+j)%len(a)]
				if markers {
					if data[0]&3 != 0 {
						panic("single frame Opus required")
					}
					padded := append([]byte{data[0] | 3, 0x41, byte(j)}, data[1:]...)
					data = append(padded, make([]byte, j)...)
				}
				must(room[j].up.WriteSample(media.Sample{Data: data, Duration: 20 * time.Millisecond}))
			}
		}
	}
	target := len(users) * pubs
	if distributeScreen && !pairedVideo {
		target += len(users) - len(rooms)
	}
	if os.Getenv("VOICE_BUNDLE") == "1" {
		target -= 2*len(users) - 3*len(rooms)
	}
	for i := 0; i < 1500; i++ {
		step(i)
		time.Sleep(20 * time.Millisecond)
		if i >= 399 && con.Load() >= int64(target) {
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
	if classroom && !gal {
		for _, room := range rooms {
			room[0].send(M{"Op": "teach", "Enabled": true})
			for _, c := range room {
				c.send(M{"Op": "watch", "Enabled": true})
			}
		}
	}
	for i := 0; i < seconds*50; i++ {
		time.Sleep(time.Until(epoch.Add(time.Duration(i) * 20 * time.Millisecond)))
		if profile && i%750 == 0 {
			activity = phases[i/750]
			fmt.Println("activity", i/50, activity, audio.Load(), video.Load(), gaps.Load(), strokes.Load(), time.Since(epoch).Milliseconds())
		}
		events := activity == "board" || activity == "full"
		if thumbnails && i%600 == 0 {
			for _, c := range users {
				c.send(M{"Op": "quality", "RTT": 30, "Loss": 0})
			}
		}
		if meter && i%50 == 0 {
			fmt.Println("traffic", i/50, sentBytes.Load(), receivedBytes.Load(), time.Since(epoch).Milliseconds())
		}
		if events && classroom && !gal && i%250 == 0 && os.Getenv("PUPILS300") == "1" {
			for _, room := range rooms {
				room[8+i/250%(len(room)-8)].send(M{"Op": "post", "Text": "تمرین صفحهٔ کتاب"})
			}
		}
		if events && classroom && !gal && i%5 == 0 {
			start := i - i%25
			page := M{"Book": "official", "Number": 1 + start/125%120}
			if i%125 == 0 {
				for _, room := range rooms {
					room[0].send(M{"Op": "page", "Page": page})
				}
			}
			preview := os.Getenv("PREVIEW") == "1"
			phase := i % 25
			if !preview && phase == 0 || preview && phase != 0 {
				op, n := "draw", 48
				if preview && phase < 20 {
					op, n = "preview", 48*phase/20
				}
				if adaptive && op == "preview" {
					n = min(n, 32)
				}
				points := make([]M, n)
				for j := range points {
					k := j
					if adaptive && op == "preview" {
						k = (j*(48*phase/20-1) + (n-1)/2) / (n - 1)
					}
					points[j] = M{"X": k * 1100, "Y": (start*13 + k*k*3) % 65000}
				}
				for _, room := range rooms {
					room[0].send(M{"Op": op, "Points": points, "Ink": start / 25 % 5, "Page": page})
				}
			}
		}
		if switches && i > 0 && i%100 == 0 {
			if changing.CompareAndSwap(false, true) {
				next := 4 - pair
				go func() { switchPair(rooms, pair, next); pair = next; changing.Store(false) }()
			} else {
				missed.Add(1)
			}
		}
		if churn && i > 0 && i%3000 == 0 {
			for r, room := range rooms {
				j := 5 + (i/3000)%(len(room)-5)
				old := room[j]
				old.leave()
				c := join(r, j)
				room[j] = c
				for k, p := range room[:pubs] {
					c.open(p, k == 0)
				}
				rejoins.Add(1)
			}
		}
		step(i)
		if i%1500 == 1499 {
			fmt.Println("progress", (i+1)/50, video.Load(), audio.Load(), gaps.Load(), disco.Load(), "rejoins", rejoins.Load(), "con", con.Load(), "errors", errN.Load())
		}
	}
	time.Sleep(time.Until(epoch.Add(time.Duration(seconds) * time.Second)))
	measuring.Store(false)
	if profile {
		fmt.Println("activity", seconds, "done", audio.Load(), video.Load(), gaps.Load(), strokes.Load(), time.Since(epoch).Milliseconds())
	}
	if adaptive {
		// Do not count more RTP; let the final WebSocket events drain.
		fmt.Println("at-deadline", strokes.Load(), pages.Load(), chats.Load())
		time.Sleep(750 * time.Millisecond)
	}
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
	for i := range hist {
		hist[i] = int(delays[i].Load())
	}
	res, _ := json.Marshal(M{"sentBytes": sentBytes.Load(), "receivedBytes": receivedBytes.Load(), "chatReceipts": chats.Load(), "previewReceipts": previews.Load(), "drawReceipts": strokes.Load(), "pageReceipts": pages.Load(), "video": video.Load(), "audio": audio.Load(), "payload": total.Load(), "seqGaps": gaps.Load(), "late": duplicate.Load(), "recoveredAudio": recoveredAudio.Load(), "recoveredVideo": recoveredVideo.Load(), "events": disco.Load(), "errors": errN.Load(), "minV": minV, "minA": minA, "zeroV": zeroV, "zeroA": zeroA, "missed": missed.Load(), "hist": hist, "grants": grants.Load(), "revokes": revokes.Load(), "closed": closed.Load(), "rejoins": rejoins.Load(), "connections": con.Load(), "injectedDrops": drops.Load(), "impaired": impaired.Load()})
	if classroom && !gal {
		for r := range rooms {
			ep := fmt.Sprintf("%024x", r+1)
			b, _ := json.Marshal(M{"Lesson": fmt.Sprintf("pion:bell-%d-%s", r+1, ep), "Epoch": ep})
			resp, e := hc.Post("http://local/retire", "application/json", bytes.NewReader(b))
			must(e)
			resp.Body.Close()
			if resp.StatusCode != 204 {
				panic(resp.Status)
			}
		}
	}
	fmt.Println(string(res))
}

func (c *client) leave() {
	c.leaving.Store(true)
	c.ws.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.pcs {
		p.Close()
	}
}
func switchPair(rooms [][]*client, old, next int) {
	var wg sync.WaitGroup
	for index, r := range rooms {
		wg.Add(1)
		go func() {
			defer wg.Done()
			activePair[index].Store(0)
			for _, s := range r[old : old+2] {
				r[0].send(M{"Op": "grant", "User": s.id, "SID": "s" + s.id, "Rights": 0})
			}
			for _, s := range r[next : next+2] {
				r[0].send(M{"Op": "grant", "User": s.id, "SID": "s" + s.id, "Rights": 1})
			}
			for _, s := range r[old : old+2] {
				for _, c := range r {
					c.mu.Lock()
					pc := c.pcs[s.id]
					delete(c.pcs, s.id)
					c.mu.Unlock()
					if pc != nil {
						go pc.Close()
						closed.Add(1)
					}
				}
			}
			for _, s := range r[next : next+2] {
				deadline := time.Now().Add(time.Second)
				for !s.allowed.Load() && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				if !s.allowed.Load() {
					panic("microphone grant timed out")
				}
				s.open(s, false)
			}
			// Wait for the publisher SDP answer, not an arbitrary signalling delay.
			activePair[index].Store(int32(next))
			deadline := time.Now().Add(1200 * time.Millisecond)
			for _, s := range r[next : next+2] {
				s.mu.Lock()
				p := s.pcs[s.id]
				s.mu.Unlock()
				for p.RemoteDescription() == nil && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
			}
			if stable {
				return
			}
			for _, c := range r {
				for _, s := range r[next : next+2] {
					if c != s {
						c.open(s, false)
					}
				}
			}
		}()
	}
	wg.Wait()
}
