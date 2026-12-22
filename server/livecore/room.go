// Package livecore owns volatile class state. The admission and media adapters
// are trusted callers; no exported type here is a browser wire format.
package livecore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	MaxPeople  = 220
	MaxChat    = 120
	MaxStrokes = 1600
	MaxPoints  = 96
)

var (
	ErrClosed  = errors.New("room closed")
	ErrDenied  = errors.New("not authorized")
	ErrInvalid = errors.New("invalid command")
	ErrFull    = errors.New("capacity reached")
	ErrSlow    = errors.New("consumer needs a fresh snapshot")
)

type Rights uint8

const (
	Mic Rights = 1 << iota
	Camera
	Screen
	Write
	all = Mic | Camera | Screen | Write
)

type Key struct{ Lesson, Epoch string }

// Admission must originate from a verified portal grant matched to an ACTIVE SFU SID.
type Admission struct {
	Room      Key
	User, SID string
	Staff     bool
	Until     time.Time
	Name      string
	Limit     int
}
type Member struct {
	Excluded  Rights `json:",omitempty"`
	MicSlot   int    `json:",omitempty"`
	Name      string `json:",omitempty"`
	Sources   Rights `json:",omitempty"`
	User, SID string
	Staff     bool
	Rights    Rights
	Joined    time.Time
}
type Point struct{ X, Y uint16 }
type Stroke struct {
	Ink    uint8 `json:",omitempty"`
	User   string
	Points []Point
}
type Message struct{ User, Text string }
type Snapshot struct {
	GroupRights Rights                  `json:",omitempty"`
	Recording   bool                    `json:",omitempty"`
	Levels      map[string]string       `json:",omitempty"`
	Profiles    map[string]VideoProfile `json:",omitempty"`
	Presence    map[string]Presence     `json:",omitempty"`
	Supervised  bool                    `json:",omitempty"`
	View        View
	Teaching    bool   `json:",omitempty"`
	Wake        string `json:",omitempty"`
	Phase       string `json:",omitempty"`
	Page        Page
	Pages       []PageInk
	Room        Key
	Seq         uint64
	People      []Member
	Chat        []Message
	Board       []Stroke
}
type PageInk struct {
	Page  Page
	Board []Stroke
}
type Kind uint8

const (
	Joined Kind = iota + 1
	Left
	Granted
	Posted
	Drawn
	Cleared
	Ended
	Restarted
	MediaUp
	MediaDown
	PageChanged
	SourcesChanged
	Teaching
	Undo
	ViewChanged
	RecordingStarted
	GroupGranted
	QualityLevels
	PhaseChanged
)

type Event struct {
	SessionClock bool `json:",omitempty"`
	boardFrame   []byte
	wire         []byte                  // immutable standard JSON, shared across WebSocket writers
	Supervised   *bool                   `json:",omitempty"`
	Levels       map[string]string       `json:",omitempty"`
	Profiles     map[string]VideoProfile `json:",omitempty"`
	Phase        string                  `json:",omitempty"`
	Presence     *Presence               `json:",omitempty"`
	View         *View                   `json:",omitempty"`
	Enabled      bool                    `json:",omitempty"`
	Ink          uint8                   `json:",omitempty"`
	Page         *Page                   `json:",omitempty"`
	Seq          uint64
	Kind         Kind
	Member       Member
	Text         string
	Points       []Point
	At           time.Time
}

// Class42 status timeline (lesson.php CL_TEACHER_ABANDON): a room that
// loses every staff member enters waiting-teacher and keeps its people,
// board and film for the grace window; past fifteen minutes the bell
// closes itself. The empty phase is the live room — omitted from wire.
const phaseWaiting = "waiting-teacher"

var teacherAbandon = 15 * time.Minute

// Session is an opaque capability, bound to one admission, not just a user ID.
type Session struct {
	screenDemand  chan struct{}
	notice        chan any
	lastDemand    time.Time // room actor only
	quality       atomic.Pointer[linkSample]
	senderBase    atomic.Pointer[senderAnchor]
	compactBoard  atomic.Bool
	minuteFeed    atomic.Bool
	shownMinute   int64
	lastPreview   time.Time
	watching      bool
	online        bool
	network       *pionNetwork
	timelineOwner bool
	capture       *Capture
	links         map[string]*link
	room          *Room
	events        chan Event
	member        Member
	until         time.Time
	reason        error
}

func (s *Session) Events() <-chan Event { return s.events }

// Reason is valid only once Events has closed and drained.
func (s *Session) Reason() error { return s.reason }

type Room struct {
	mediaMu  sync.Mutex
	key      Key
	deadline time.Time
	inbox    chan func(*state)
	done     chan struct{}
}
type state struct {
	sessionClock   bool
	refreshMinutes bool
	groupRights    Rights
	movie          *Capture
	levels         map[string]string
	profiles       map[string]VideoProfile
	// Phase-4 adaptive quality: the staff's original levels are held while
	// the controller forces student sources low, then restored verbatim.
	adaptiveForced bool
	adaptiveSaved  map[string]string
	exclusions     map[string]Rights
	lanes          [voiceSlots]audioLane
	view           View
	teaching       bool
	boardHost      string
	wake           string
	dirty          map[*Session]struct{}
	next           time.Time
	page           Page
	pages          map[Page][]Stroke
	strokes        int
	attendance     Attendance
	log            *journal
	r              *Room
	people         map[string]*Session
	seq            uint64
	lastPost       map[string]time.Time
	chat           []Message
	board          []Stroke
	now            time.Time
	phase          string
	outageSince    time.Time
	ended          bool
	writeFailed    bool
}

func New(key Key, deadline time.Time) (*Room, error) {
	return newRoom(key, deadline, "")
}
func newRoom(key Key, deadline time.Time, dir string) (*Room, error) {
	if !valid(key.Lesson) || !valid(key.Epoch) || !deadline.After(time.Now()) {
		return nil, ErrInvalid
	}
	r := &Room{key: key, deadline: deadline, inbox: make(chan func(*state)), done: make(chan struct{})}
	st := &state{r: r, next: deadline, people: make(map[string]*Session)}
	if err := st.load(dir); err != nil {
		st.log.close()
		return nil, err
	}
	if st.seq > 0 {
		st.now = time.Now()
		st.emit(Event{Kind: Restarted})
		if st.ended {
			st.log.close()
			return nil, ErrClosed
		}
	}
	if st.phase == phaseWaiting && !st.outageSince.IsZero() {
		if until := st.outageSince.Add(teacherAbandon); until.Before(st.next) {
			st.next = until
		}
	}
	go r.run(st)
	return r, nil
}
func valid(s string) bool {
	return len(s) > 0 && len(s) <= 128 && utf8.ValidString(s) && strings.TrimSpace(s) == s
}
func (r *Room) Done() <-chan struct{} { return r.done }

// One timer per room, armed only for an actual expiry. No heartbeat goroutine.
func (r *Room) run(st *state) {
	defer close(r.done)
	defer st.log.close()
	armed := st.next
	timer := time.NewTimer(time.Until(armed))
	defer timer.Stop()
	for !st.ended {
		var op func(*state)
		select {
		case op = <-r.inbox:
		case <-timer.C:
		}
		st.now = time.Now()
		if !st.now.Before(r.deadline) {
			st.end()
		} else if !st.now.Before(st.next) {
			st.next = r.deadline
			st.refreshMinutes = true
			for _, s := range st.people {
				if !st.now.Before(s.until) {
					st.remove(s, ErrDenied)
					st.emit(Event{Kind: Left, Member: s.member})
				} else if s.until.Before(st.next) {
					st.next = s.until
				}
			}
		}
		if op != nil {
			op(st)
		}
		st.reconcilePhase()
		st.flushMedia()
		if !st.ended {
			st.restoreBoard()
		}
		if st.refreshMinutes && !st.ended {
			st.refreshMinutes = false
			st.scheduleMinutes()
		}
		if !st.ended && !st.flushJournal() {
			st.failJournal()
		}
		if !armed.Equal(st.next) {
			armed = st.next
			timer.Reset(time.Until(armed))
		}
	}
}
func (r *Room) do(fn func(*state) error) error {
	return r.doContext(context.Background(), fn)
}

// doContext is the cancellable form used by health and capacity snapshots.
// Once an operation has been queued it may still run in the room actor, but
// its reply is buffered, so returning on cancellation cannot strand a sender.
func (r *Room) doContext(ctx context.Context, fn func(*state) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	reply := make(chan error, 1)
	op := func(st *state) {
		if st.ended {
			reply <- ErrClosed
		} else {
			err := fn(st)
			st.flushMedia()
			if !st.ended {
				st.restoreBoard()
			}
			if !st.flushJournal() {
				st.failJournal()
				err = ErrClosed
			}
			reply <- err
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.done:
		return ErrClosed
	case r.inbox <- op:
	}
	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		// The operation may have completed at the same instant as
		// cancellation; prefer its durable result when one is available.
		select {
		case err := <-reply:
			return err
		default:
			return ctx.Err()
		}
	case <-r.done:
		// st.end closes the room after queueing its reply. Never discard
		// that successful reply merely because done became ready too.
		select {
		case err := <-reply:
			return err
		default:
			return ErrClosed
		}
	}
}

// Only transport transitions and detachments invalidate the media projection.
func (st *state) markMedia(p *Session) {
	if st.dirty == nil {
		st.dirty = make(map[*Session]struct{})
	}
	st.dirty[p] = struct{}{}
}
func (st *state) flushMedia() {
	for !st.ended && len(st.dirty) > 0 {
		for p := range st.dirty {
			delete(st.dirty, p)
			if st.people[p.member.User] != p {
				continue
			}
			online := st.teaching && p.watching
			var sources Rights
			slot := 0
			for _, l := range p.links {
				if l.listen != nil {
					if l.connected && l.camera != nil && !l.camera.stopped.Load() && !l.cameraPaused.Load() {
						online = true
					}
					for _, v := range l.extra {
						src := v.listen.owner.Load()
						if l.connected && src != nil && src.connected && src.peer != p {
							online = true
						}
					}
					src := l.listen.owner.Load()
					if l.connected && src != nil && src.connected && src.peer != p {
						online = true
					}
					continue
				}
				if l.connected && l.source == ArchiveBoard {
					sources |= ArchiveBoard
				}
				if l.connected && l.source != ArchiveBoard {
					online = true
					if l.upstream == nil {
						sources |= l.source
						if l.source == Mic {
							slot = l.slot
						}
					}
				}
			}
			if st.movie != nil {
				st.recordMember(p)
			}
			if sources != p.member.Sources || slot != p.member.MicSlot {
				p.member.MicSlot = slot
				p.member.Sources = sources
				st.emit(Event{Kind: SourcesChanged, Member: p.member})
			}
			if online != p.online {
				p.online = online
				kind := MediaDown
				if online {
					kind = MediaUp
				}
				st.emit(Event{Kind: kind, Member: p.member})
			}
		}
	}
}
func (st *state) hasStaff() bool {
	for _, p := range st.people {
		if p.member.Staff {
			return true
		}
	}
	return false
}

// reconcilePhase applies Class42's teacher-outage timeline on every room
// iteration: no staff stamps waiting-teacher and arms the room timer for
// CL_TEACHER_ABANDON, a returning supervisor clears the outage, and past
// the abandon deadline the bell ends by itself — the eviction that only
// pion-close used to be able to perform.
func (st *state) reconcilePhase() {
	if st.ended {
		return
	}
	if st.hasStaff() {
		if st.phase == phaseWaiting {
			st.phase = ""
			st.outageSince = time.Time{}
			st.emit(Event{Kind: PhaseChanged, Phase: ""})
		}
		return
	}
	if st.phase == "" {
		st.phase = phaseWaiting
		st.outageSince = st.now
		st.emit(Event{Kind: PhaseChanged, Phase: phaseWaiting})
	}
	if until := st.outageSince.Add(teacherAbandon); until.Before(st.next) {
		st.next = until
	}
	if st.now.Sub(st.outageSince) >= teacherAbandon {
		st.end()
	}
}
func (st *state) remove(s *Session, why error) {
	for _, l := range s.links {
		st.detach(l)
	}
	delete(st.people, s.member.User)
	if s.member.Staff && st.teaching && !st.hasStaff() {
		st.teaching = false
		for _, p := range st.people {
			st.markMedia(p)
		}
	}
	s.reason = why
	close(s.events)
}
func (st *state) emit(e Event) {
	// Disconnect backlogged consumers rather than blocking the entire classroom.
	pending := []Event{e}
	for len(pending) > 0 {
		e = pending[0]
		pending = pending[1:]
		st.seq++
		e.Seq = st.seq
		e.At = st.now
		st.observe(e)
		if e.Kind == Joined || e.Kind == Left {
			st.refreshMinutes = true
		}
		if e.Kind == Joined || e.Kind == MediaUp || e.Kind == MediaDown || e.Kind == Left {
			v := st.attendance.presence(e.Member.User, st.now)
			e.Presence = &v
			if e.Member.Staff {
				supervised := st.attendance.staff > 0
				e.Supervised = &supervised
				if e.Kind == Left {
					e.Enabled = st.teaching
				}
			}
		}
		diskEvent := e
		diskEvent.Presence = nil
		diskEvent.Member.Name = ""
		if st.log != nil && st.log.writer.Encode(diskEvent) != nil {
			st.failJournal()
			return
		}
		var frame, wire []byte
		for _, s := range st.people {
			out := e
			if e.Kind == Drawn && s.compactBoard.Load() {
				if frame == nil {
					frame = encodeBoard(e)
				}
				out.Points = nil
				out.boardFrame = frame
			} else {
				out.Points = append([]Point(nil), e.Points...)
				if len(st.people) > 1 {
					if wire == nil {
						wire, _ = json.Marshal(struct{ Event Event }{e})
					}
					out.wire = wire
				}
			}
			select {
			case s.events <- out:
			default:
				st.remove(s, ErrSlow)
				pending = append(pending, Event{Kind: Left, Member: s.member})
			}
		}
	}
}
func (st *state) end() {
	st.ended = true
	if st.now.After(st.r.deadline) {
		st.now = st.r.deadline
	}
	st.emit(Event{Kind: Ended})
	st.publishReport()
	for _, s := range st.people {
		st.remove(s, ErrClosed)
	}
}

// Stop is for the trusted host's shutdown path, not a user command.
func (r *Room) Stop() {
	_ = r.do(func(st *state) error {
		for _, s := range st.people {
			st.remove(s, ErrClosed)
			st.emit(Event{Kind: Left, Member: s.member})
		}
		st.ended = true
		return nil
	})
	<-r.done
}
func (r *Room) Join(a Admission) (s *Session, snap Snapshot, err error) {
	return r.join(a, false)
}
func (r *Room) join(a Admission, reconnect bool) (s *Session, snap Snapshot, err error) {
	err = r.do(func(st *state) error {
		if a.Room != r.key || !a.Until.After(st.now) {
			return ErrDenied
		}
		if !valid(a.User) || !valid(a.SID) {
			return ErrInvalid
		}
		limit := a.Limit
		if limit < 0 || limit > MaxPeople {
			return ErrInvalid
		}
		if limit == 0 {
			limit = MaxPeople
		}
		if len(st.people) >= limit && st.people[a.User] == nil {
			return ErrFull
		}
		for _, p := range st.people {
			if p.member.SID == a.SID && !(reconnect && p.member.User == a.User) {
				return ErrInvalid
			}
		}
		if old := st.people[a.User]; old != nil {
			st.remove(old, ErrDenied)
			st.emit(Event{Kind: Left, Member: old.member})
			if st.ended {
				return ErrClosed
			}
		}
		s = &Session{room: r, screenDemand: make(chan struct{}, 1), notice: make(chan any, 2), events: make(chan Event, 64), member: Member{Excluded: st.exclusions[a.User], Name: a.Name, User: a.User, SID: a.SID, Staff: a.Staff, Joined: st.now}, until: a.Until}
		if a.Staff {
			s.member.Rights = all
		} else {
			s.member.Rights = st.groupRights
			if strings.HasPrefix(a.User, "guest-") {
				// Class42: guests never hold the board pen, whatever the
				// group grant says.
				s.member.Rights &^= Write
			}
		}
		st.emit(Event{Kind: Joined, Member: s.member, SessionClock: strings.HasPrefix(r.key.Lesson, "pion:bell-")})
		if st.ended {
			return ErrClosed
		}
		st.people[a.User] = s
		if st.boardHost == "" {
			st.boardHost = a.User
		}
		if s.until.Before(st.next) {
			st.next = s.until
		}
		snap = Snapshot{GroupRights: st.groupRights, Recording: st.movie != nil, Levels: st.levels, Profiles: st.profiles, View: st.view, Teaching: st.teaching, Wake: st.wake, Phase: st.phase, Page: st.page, Room: r.key, Seq: st.seq, Chat: append([]Message(nil), st.chat...)}
		snap.Supervised = st.attendance.staff > 0
		snap.Presence = map[string]Presence{}
		for _, p := range st.people {
			if !p.member.Staff {
				snap.Presence[p.member.User] = st.attendance.presence(p.member.User, st.now)
			}
			snap.People = append(snap.People, p.member)
		}
		for page, lines := range st.pages {
			ink := PageInk{Page: page}
			for _, line := range lines {
				ink.Board = append(ink.Board, Stroke{line.Ink, line.User, append([]Point(nil), line.Points...)})
			}
			snap.Pages = append(snap.Pages, ink)
		}
		for _, line := range st.board {
			snap.Board = append(snap.Board, Stroke{line.Ink, line.User, append([]Point(nil), line.Points...)})
		}
		return nil
	})
	return
}
func (s *Session) apply(fn func(*state) error) error {
	return s.room.do(func(st *state) error {
		if st.people[s.member.User] != s {
			return ErrDenied
		}
		return fn(st)
	})
}
func (s *Session) Leave() error {
	return s.apply(func(st *state) error { st.remove(s, nil); st.emit(Event{Kind: Left, Member: s.member}); return nil })
}
func (st *state) updateRights(p *Session, r Rights) {
	if p.member.Rights != r {
		for _, l := range p.links {
			if l.listen == nil && l.upstream == nil && l.required()&r == 0 {
				st.detach(l)
			}
		}
		p.member.Rights = r
	}
}
func (st *state) setRights(p *Session, r Rights) {
	if p.member.Rights != r {
		st.updateRights(p, r)
		st.emit(Event{Kind: Granted, Member: p.member})
	}
}
func (s *Session) Grant(user, sid string, rights Rights) error {
	return s.apply(func(st *state) error {
		p := st.people[user]
		if !s.member.Staff || p == nil || p.member.SID != sid || p.member.Staff || rights & ^all != 0 {
			return ErrDenied
		}
		// Class42 cl_set_access: guests may receive mic and camera like any
		// pupil, but never the board pen.
		if rights&Write != 0 && strings.HasPrefix(user, "guest-") {
			return ErrDenied
		}
		// Only the current board presenter may hand out ink; any staff may
		// withdraw an existing grant (cl_controls_board).
		if rights&^p.member.Rights&Write != 0 && s.member.User != st.boardPresenter() {
			return ErrDenied
		}
		st.setRights(p, rights)
		return nil
	})
}

// boardPresenter mirrors cl_board_presenter: whoever opened the room drives
// the board while connected, otherwise the lexicographically first staff
// member in the room. Ink is handed out only by that presenter (Class42
// cl_controls_board); any staff may withdraw a grant.
func (st *state) boardPresenter() string {
	if st.boardHost != "" {
		if p := st.people[st.boardHost]; p != nil && p.member.Staff {
			return st.boardHost
		}
	}
	first := ""
	for id, p := range st.people {
		if p.member.Staff && (first == "" || id < first) {
			first = id
		}
	}
	return first
}

// wake stores the lesson's screen-wake policy and pushes it to everyone in
// the room; late joiners inherit it through their snapshot. The mode is
// room state, exactly like Class42's lesson.wake_mode behind status polls.
func (s *Session) wake(mode string) error {
	return s.apply(func(st *state) error {
		st.wake = mode
		packet := map[string]string{"Wake": mode}
		for _, p := range st.people {
			select {
			case p.notice <- packet:
			default:
			}
		}
		return nil
	})
}
func (s *Session) Post(text string) error {
	if len(text) > 2048 || !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
		return ErrInvalid
	}
	return s.apply(func(st *state) error {
		if strings.HasPrefix(st.r.key.Lesson, "chat:") {
			if st.lastPost == nil {
				st.lastPost = map[string]time.Time{}
			}
			if st.now.Sub(st.lastPost[s.member.User]) < 2*time.Second {
				return ErrDenied
			}
			st.lastPost[s.member.User] = st.now
		}
		st.appendChat(Message{s.member.User, text})
		st.emit(Event{Kind: Posted, Member: s.member, Text: text})
		return nil
	})
}
func (s *Session) Draw(points []Point) error { return s.ink(points, 0, nil) }
func (s *Session) ink(points []Point, ink uint8, page *Page) error {
	if ink > 5 {
		return ErrInvalid
	}
	if len(points) == 0 || len(points) > MaxPoints {
		return ErrInvalid
	}
	return s.apply(func(st *state) error {
		if s.member.Rights&Write == 0 || page != nil && *page != st.page {
			return ErrDenied
		}
		if st.strokes >= MaxStrokes {
			return ErrFull
		}
		line := Stroke{ink, s.member.User, append([]Point(nil), points...)}
		st.strokes++
		st.board = append(st.board, line)
		st.emit(Event{Kind: Drawn, Ink: ink, Member: s.member, Points: line.Points})
		return nil
	})
}
func (s *Session) Clear() error {
	return s.apply(func(st *state) error {
		if !s.member.Staff {
			return ErrDenied
		}
		if len(st.board) > 0 {
			st.strokes -= len(st.board)
			st.board = nil
			st.emit(Event{Kind: Cleared, Member: s.member})
		}
		return nil
	})
}
func (s *Session) End() error {
	return s.apply(func(st *state) error {
		if !s.member.Staff {
			return ErrDenied
		}
		st.end()
		return nil
	})
}

// One immutable WebSocket payload per stroke. Keep the journal and snapshots
// independent of transport negotiation. JSON encodes the byte slice as base64.
func encodeBoard(e Event) []byte {
	data := make([]byte, 0, 4*len(e.Points))
	for _, p := range e.Points {
		data = append(data, byte(p.X>>8), byte(p.X), byte(p.Y>>8), byte(p.Y))
	}
	type member struct{ User string }
	type stroke struct {
		Seq    uint64
		Kind   Kind
		Member member
		Ink    uint8
		XY     []byte
	}
	b, _ := json.Marshal(struct{ Event stroke }{stroke{e.Seq, e.Kind, member{e.Member.User}, e.Ink, data}})
	return b
}

// Previews have no sequence number and are never journalled. Reserve queue
// capacity for durable commands. Each preview replaces the previous path.
func (s *Session) preview(c command) error {
	if !s.compactBoard.Load() || len(c.Points) < 2 || len(c.Points) > MaxPoints || c.Ink > 5 {
		return ErrInvalid
	}
	return s.apply(func(st *state) error {
		if s.member.Rights&Write == 0 || st.page != c.Page || st.now.Sub(s.lastPreview) < 80*time.Millisecond {
			return nil
		}
		s.lastPreview = st.now
		frame := encodeBoard(Event{Member: s.member, Ink: c.Ink, Points: c.Points})
		for _, p := range st.people {
			if p != s && p.compactBoard.Load() && len(p.events) < cap(p.events)/2 {
				select {
				case p.events <- Event{boardFrame: frame}:
				default:
				}
			}
		}
		return nil
	})
}

// Apply the policy and current rights in one room transaction. One event
// avoids overflowing the bounded queues on a full-class permission change.
func (s *Session) grantGroup(bit Rights, enabled bool) error {
	return s.apply(func(st *state) error {
		if !s.member.Staff || (bit != Mic && bit != Camera && bit != Write) {
			return ErrDenied
		}
		// Group ink follows the same presenter rule as a personal grant.
		if bit == Write && enabled && s.member.User != st.boardPresenter() {
			return ErrDenied
		}
		change := func(r Rights) Rights {
			if enabled {
				return r | bit
			}
			return r &^ bit
		}
		st.groupRights = change(st.groupRights)
		for _, p := range st.people {
			if p.member.Staff {
				continue
			}
			if bit == Write && strings.HasPrefix(p.member.User, "guest-") {
				// Guests never hold the board pen (Class42 cl_set_access).
				continue
			}
			st.updateRights(p, change(p.member.Rights))
		}
		st.emit(Event{Kind: GroupGranted, Member: Member{Rights: bit}, Enabled: enabled})
		return nil
	})
}

// Use the existing room timer. Only broadcast changed whole minutes, never
// persist display updates or advance the authoritative attendance reducer.
func (st *state) scheduleMinutes() {
	if !st.sessionClock || st.attendance.staff == 0 {
		return
	}
	var changed map[string]int64
	for id, p := range st.people {
		if !strings.HasPrefix(id, "student-") || p.member.Staff {
			continue
		}
		ms := st.attendance.presence(id, st.now).Millis
		next := st.now.Add(time.Duration(60000-ms%60000) * time.Millisecond)
		if next.Before(st.next) {
			st.next = next
		}
		if m := ms / 60000; m != p.shownMinute {
			if changed == nil {
				changed = make(map[string]int64)
			}
			changed[id] = m
			p.shownMinute = m
		}
	}
	if len(changed) == 0 {
		return
	}
	wire, _ := json.Marshal(struct{ Minutes map[string]int64 }{changed})
	for _, p := range st.people {
		if p.minuteFeed.Load() && len(p.events) < cap(p.events)/2 {
			p.events <- Event{wire: wire}
		}
	}
}
