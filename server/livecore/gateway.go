package livecore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

// Gateway has two trust boundaries. Control is ONLY for a filesystem-protected
// Unix socket. Public sockets cannot specify identities, roles or room names.
type Gateway struct {
	load    loadWindow
	network *pionNetwork
	Capture *Capture
	Movies  string
	SFU     interface {
		grantLegacy(*Session, string, bool, string, string, Rights) error
	}
	ScreenAudio bool
	Origin      string
	// QualityConfig supplies the admin's per-source quality defaults
	// (features.quality) when set-quality resolves its profiles.
	QualityConfig func() map[string]string
	// sampleHook runs after each successful capacity sample. Native Core uses
	// it as a progress heartbeat for systemd's watchdog.
	sampleHook   func()
	sampleHookMu sync.RWMutex
	core         Core
	mu           sync.Mutex
	pending      map[string]ticket
	closed       map[Key]time.Time
	// Phase-4 adaptive capacity controller (never nil after NewGateway).
	adaptive *Adaptive
}

func NewGateway(origin, dir string) *Gateway {
	g := &Gateway{Origin: origin}
	g.core.JournalDir = dir
	g.adaptive = NewAdaptive(DefaultAdaptiveConfig(), dir, g.applyAdaptiveState)
	return g
}

// SetSampleHook installs the optional native lifecycle heartbeat. It is set
// before sampling starts and is safe to replace while a sample is in flight.
func (g *Gateway) SetSampleHook(hook func()) {
	g.sampleHookMu.Lock()
	g.sampleHook = hook
	g.sampleHookMu.Unlock()
}

func (g *Gateway) sampleProgress() {
	g.sampleHookMu.RLock()
	hook := g.sampleHook
	g.sampleHookMu.RUnlock()
	if hook != nil {
		hook()
	}
}

type ticket struct {
	timeline bool
	capture  *Capture
	a        Admission
	expires  time.Time
}
type Request struct {
	Timeline                 bool
	Lesson, Epoch, User, SID string
	Staff                    bool
	Deadline                 int64
	Name                     string
	Limit                    int
}

func (g *Gateway) issue(req Request) (string, error) {
	return g.issueWithCapture(req, nil)
}
func (g *Gateway) issueWithCapture(req Request, capture *Capture) (string, error) {
	now := time.Now()
	until := time.Unix(req.Deadline, 0)
	k := Key{req.Lesson, req.Epoch}
	if len(req.Name) > 512 || !valid(req.User) || !valid(req.SID) || !until.After(now) || until.After(now.Add(3*time.Hour)) {
		return "", ErrInvalid
	}
	var nonce [32]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return "", e
	}
	key := hex.EncodeToString(nonce[:])
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending == nil {
		g.pending = map[string]ticket{}
		g.closed = map[Key]time.Time{}
	}
	for name, v := range g.pending {
		if !v.expires.After(now) || (v.a.Room == k && v.a.User == req.User) {
			delete(g.pending, name)
		}
	}
	for name, d := range g.closed {
		if !d.After(now) {
			delete(g.closed, name)
		}
	}
	if _, ended := g.closed[k]; ended {
		return "", ErrClosed
	}
	if len(g.pending) >= 2048 {
		return "", ErrFull
	}
	// Adaptive admission (Phase 4): every mode records the verdict; only
	// ModeEnforce changes the outcome. Joins to existing classrooms are
	// never blocked by state — established rooms stay intact.
	kind := "join"
	if !g.core.hasRoom(k) {
		kind = "new_room"
	}
	if req.Timeline && capture != nil {
		kind = "recording"
	}
	if g.adaptive != nil {
		if verdict, _ := g.adaptive.admitTicket(kind, float64(time.Now().UnixMilli())/1000); verdict == VerdictDeferred || verdict == VerdictRejected {
			return "", ErrFull
		}
	}
	if _, err := g.core.Open(k, until); err != nil {
		return "", err
	}
	g.pending[key] = ticket{req.Timeline && capture != nil, capture, Admission{k, req.User, req.SID, req.Staff, until, req.Name, req.Limit}, now.Add(15 * time.Second)}
	return key, nil
}
func (g *Gateway) consume(key string) (*Session, Snapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.pending[key]
	delete(g.pending, key)
	if !ok || !time.Now().Before(t.expires) {
		return nil, Snapshot{}, ErrDenied
	}
	// A new portal-confirmed ticket can replace a lost socket on the same media SID.
	s, snap, err := g.core.join(t.a, true)
	if err == nil {
		if t.timeline {
			s.timelineOwner = true
			err = s.apply(func(st *state) error {
				if st.movie == nil {
					st.beginRecording(t.capture)
					st.emit(Event{Kind: RecordingStarted, Member: s.member})
				}
				return nil
			})
		} else {
			s.capture = t.capture
		}
	}
	return s, snap, err
}
func (g *Gateway) Stop() {
	g.core.Stop()
	if g.network != nil && g.network.mux != nil {
		g.network.mux.Close()
	}
}
func (g *Gateway) Control(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == "POST" && r.URL.Path == "/health" {
		g.health(w, r)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/credit" {
		creditHandler(w, r)
		return
	}
	if r.Method != "POST" || (r.URL.Path != "/ticket" && r.URL.Path != "/record-ticket" && r.URL.Path != "/retire" && r.URL.Path != "/leave" && r.URL.Path != "/report") {
		http.NotFound(w, r)
		return
	}
	var req Request
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "invalid", 400)
		return
	}
	if r.URL.Path == "/report" {
		report, err := g.readReport(Key{req.Lesson, req.Epoch}, req.Deadline)
		if err != nil {
			http.Error(w, "not finalized", 409)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(report)
		return
	}
	if r.URL.Path != "/ticket" && r.URL.Path != "/record-ticket" {
		if err := g.retire(req, r.URL.Path == "/retire"); err != nil && err != ErrClosed {
			http.Error(w, "invalid", 400)
			return
		}
		w.WriteHeader(204)
		return
	}
	var capture *Capture
	if r.URL.Path == "/record-ticket" {
		var e error
		capture, e = g.recording(req)
		if e != nil {
			http.Error(w, "recording unavailable", 403)
			return
		}
	}
	token, err := g.issueWithCapture(req, capture)
	if err != nil {
		http.Error(w, "denied", 403)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"ticket": token})
}

type command struct {
	Media                 *mediaRates
	Speaking              *bool
	NoLossData            bool
	RTT, Loss             int
	ReceiveLoss, SendLoss *int
	Slot                  int
	Composite             bool
	View                  View
	Enabled               bool
	Ink                   uint8
	Page                  Page
	ID, SDP               string
	Op, User, SID, Text   string
	Mode                  string
	Rights                Rights
	Levels                map[string]string
	Points                []Point
}

func (g *Gateway) execute(s *Session, c command) error {
	if strings.HasPrefix(s.room.key.Lesson, "chat:") {
		if c.Op != "post" {
			return ErrDenied
		}
		if utf8.RuneCountInString(c.Text) > 600 {
			return ErrInvalid
		}
		c.Text = strings.Map(func(ch rune) rune {
			if (ch < 32 && ch != '\n' && ch != '\t' && ch != '\r') || ch == 127 || ch >= 0x202A && ch <= 0x202E || ch >= 0x2066 && ch <= 0x2069 {
				return -1
			}
			return ch
		}, c.Text)
	}
	switch c.Op {
	case "quality":
		if m := c.Media; m != nil {
			for _, v := range []int{m.Audio, m.Video, m.Frames, m.SendKbps, m.ReceiveKbps, m.Retries, m.Flows, m.Stalls} {
				if v < 0 || v > 1000000 {
					return ErrInvalid
				}
			}
		}
		if c.RTT < 0 || c.RTT > 60000 || c.Loss < 0 || c.Loss > 1000 {
			return ErrInvalid
		}
		for _, loss := range []*int{c.ReceiveLoss, c.SendLoss} {
			if loss != nil {
				if *loss < 0 || *loss > 1000 {
					return ErrInvalid
				}
				c.Loss = max(c.Loss, *loss)
			}
		}
		if last := s.quality.Load(); last == nil || time.Since(last.at) >= 5*time.Second {
			s.quality.Store(&linkSample{c.Media, c.Speaking, time.Now(), c.RTT, c.Loss, c.ReceiveLoss, c.SendLoss, c.NoLossData && c.Loss == 0 && c.ReceiveLoss == nil && c.SendLoss == nil})
			if c.Enabled {
				return s.requestScreenLayer()
			}
		}
		return nil
	case "record-view":
		return s.selectRecording(c)
	case "bundle-video":
		return s.bundleVideo(c.ID, c.Enabled)
	case "post":
		return s.Post(c.Text)
	case "view":
		return s.SetView(c.Page, c.View)
	case "page":
		return s.Show(c.Page)
	case "preview":
		return s.preview(c)
	case "draw":
		if strings.HasPrefix(s.room.key.Lesson, "pion:bell-") {
			return s.ink(c.Points, c.Ink, &c.Page)
		}
		return s.ink(c.Points, c.Ink, nil)
	case "undo":
		return s.undo()
	case "teach", "watch":
		return s.boardMode(c.Op == "teach", c.Enabled)
	case "clear":
		return s.Clear()
	case "group-grant":
		if !strings.HasPrefix(s.room.key.Lesson, "pion:") {
			return ErrDenied
		}
		return s.grantGroup(c.Rights, c.Enabled)
	case "grant":
		if strings.HasPrefix(s.room.key.Lesson, "media:") {
			transport := strings.TrimPrefix(s.room.key.Lesson, "media:")
			if g.SFU == nil || !strings.HasSuffix(transport, "-"+s.room.key.Epoch) {
				return ErrDenied
			}
			return g.SFU.grantLegacy(s, transport, g.ScreenAudio, c.User, c.SID, c.Rights)
		}
		return s.Grant(c.User, c.SID, c.Rights)
	case "wake":
		// Class42 cl_set_wake: the lesson's staff pick live/idle/system and
		// every device in the room follows the acknowledged state.
		if !s.member.Staff {
			return ErrDenied
		}
		if c.Mode != "live" && c.Mode != "idle" && c.Mode != "system" {
			return ErrInvalid
		}
		return s.wake(c.Mode)
	case "end":
		if strings.HasPrefix(s.room.key.Lesson, "pion:bell-") {
			return ErrDenied
		} // close through locked timetable adapter
		g.mu.Lock()
		defer g.mu.Unlock()
		if err := s.End(); err != nil {
			return err
		}
		g.closed[s.room.key] = s.room.deadline
		return nil
	case "leave":
		// Class42 cl_leave_lesson: an announced exit. The member steps
		// out on purpose while the bell keeps its room, board and film
		// for everyone else; only pion-close (or the locked timetable)
		// ends the class, never a leave — by the button or by a dying
		// connection.
		return s.Leave()
	case "set-quality":
		// Class42 cl_set_quality: staff pick the four per-source levels
		// (CL_QUALITY_FIELDS); the admin config resolves them into the
		// profiles the whole room follows.
		if err := validateLevels(c.Levels); err != nil {
			return err
		}
		var cfg map[string]string
		if g.QualityConfig != nil {
			cfg = g.QualityConfig()
		}
		return s.setQuality(c.Levels, resolveQuality(cfg, c.Levels))
	default:
		return ErrInvalid
	}
}
func send(ws *websocket.Conn, v any) error {
	ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return ws.WriteJSON(v)
}
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/live/ws" || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	up := websocket.Upgrader{HandshakeTimeout: 5 * time.Second, CheckOrigin: func(r *http.Request) bool { return g.Origin != "" && r.Header.Get("Origin") == g.Origin }}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	ws.SetReadLimit(8192)
	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var hello struct {
		Ticket       string
		ChatWire     int
		BoardWire    int
		MinuteFeed   bool
		ScreenLayers bool
	}
	if ws.ReadJSON(&hello) != nil {
		return
	}
	s, snap, err := g.consume(hello.Ticket)
	if err != nil {
		return
	}
	defer s.Leave()
	s.compactBoard.Store(hello.BoardWire == 1)
	s.minuteFeed.Store(hello.MinuteFeed)
	pionRoom := strings.HasPrefix(s.room.key.Lesson, "pion:")
	if pionRoom {
		ws.SetReadLimit(49152)
	}
	answers := make(chan map[string]string, 4)
	welcome := map[string]any{"Snapshot": snap}
	if pionRoom {
		welcome["bundleAV"] = true
		welcome["dualVideo"] = true
		welcome["linkHealth"] = true
		welcome["screenLayers"] = hello.ScreenLayers
		welcome["audioSlots"] = voiceSlots
		welcome["voiceBundle"] = true
		welcome["laneVideo"] = true
		s.network = g.network
		if s.capture == nil {
			s.capture = g.Capture
		}
		if g.network != nil {
			welcome["iceServers"] = g.network.cfg.ice(s.until)
			welcome["relayOnly"] = g.network.cfg.RelayOnly
		}
	}
	if send(ws, welcome) != nil {
		return
	}
	ws.SetReadDeadline(time.Now().Add(18 * time.Second))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(18 * time.Second)) })
	done := make(chan struct{})
	stop := make(chan struct{})
	defer close(stop)
	reject := make(chan string, 4)
	// One reader and one writer. Neither ever runs on the room owner goroutine.
	go func() {
		defer close(done)
		tokens := 40.0
		last := time.Now()
		for {
			var c command
			if ws.ReadJSON(&c) != nil {
				return
			}
			now := time.Now()
			tokens = min(40, tokens+now.Sub(last).Seconds()*20)
			last = now
			if tokens < 1 {
				return
			}
			tokens--
			select {
			case <-stop:
				return
			default:
			}
			if pionRoom && (c.Op == "publish" || c.Op == "subscribe" || c.Op == "detach") {
				var err error
				reply := map[string]string{"ID": c.ID}
				if c.Op == "detach" {
					err = s.unpublish(c.ID)
				} else {
					reply["SDP"], err = s.offer(c)
				}
				if err != nil {
					reply["error"] = "media denied"
				}
				select {
				case answers <- reply:
				case <-stop:
					return
				}
				continue
			}
			if err := g.execute(s, c); err != nil {
				if errors.Is(err, ErrClosed) {
					return
				}
				msg := err.Error()
				if c.Op == "record-view" {
					msg = "record-view denied"
				}
				select {
				case reject <- msg:
				default:
					return
				}
			}
		}
	}()
	ping := time.NewTicker(6 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-done:
			return
		case <-ping.C:
			if ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(3*time.Second)) != nil {
				return
			}
		case <-s.screenDemand:
			if hello.ScreenLayers && send(ws, map[string]bool{"screenDemand": true}) != nil {
				return
			}
		case n := <-s.notice:
			if send(ws, n) != nil {
				return
			}
		case reply := <-answers:
			if send(ws, reply) != nil {
				return
			}
		case msg := <-reject:
			if send(ws, map[string]string{"error": msg}) != nil {
				return
			}
		case e, ok := <-s.Events():
			if !ok {
				return
			}
			if e.boardFrame != nil {
				ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if ws.WriteMessage(websocket.TextMessage, e.boardFrame) != nil {
					return
				}
				continue
			}
			if hello.ChatWire == 1 && e.Kind == Posted {
				if send(ws, [4]any{e.Seq, e.Member.User, e.Text, e.At.UnixMilli()}) != nil {
					return
				}
				continue
			}
			if e.wire != nil {
				ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if ws.WriteMessage(websocket.TextMessage, e.wire) != nil {
					return
				}
				continue
			}
			if send(ws, struct{ Event Event }{e}) != nil {
				return
			}
		}
	}
}
