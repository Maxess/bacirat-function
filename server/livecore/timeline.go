package livecore

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtp"
)

// The room actor changes selection. A publisher never waits on disk or FFmpeg.
// Close the segment at each exclusion, even when the publisher goes silent.
const (
	recorderInactive uint32 = iota
	recorderTransition
	recorderActive
)

type trackRecorder struct {
	mu     sync.Mutex
	active atomic.Uint32
	queue  chan arrival
	end    *int64
}

func (l *link) recording(c *Capture) {
	r := &l.recorder
	// Publish the transition before taking the mutex. A packet arriving
	// after this point must wait for the queue state rather than treating a
	// start-in-progress as inactive and skipping the recording boundary.
	if c == nil || !l.stopped.Load() {
		r.active.Store(recorderTransition)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if c == nil {
		if r.queue != nil {
			*r.end = time.Now().UnixMilli()
			close(r.queue)
			r.queue = nil
		}
		r.active.Store(recorderInactive)
	} else if r.queue == nil && !l.stopped.Load() {
		r.end = new(int64)
		r.queue = c.segment(c.Room, l, false, r.end)
		if r.queue != nil {
			r.active.Store(recorderActive)
		} else {
			r.active.Store(recorderInactive)
		}
		if !l.audio() {
			go l.keyframe()
		}
	} else if r.queue != nil {
		r.active.Store(recorderActive)
	} else {
		r.active.Store(recorderInactive)
	}
}

// ReadRTP owns a fresh backing buffer per packet. The recording clock
// rewrites timestamps, never payload bytes. Give it an independent header
// and cap the shared slice so append cannot overwrite trailing packet data.
func recordPacket(p *rtp.Packet) *rtp.Packet {
	return &rtp.Packet{Header: rtp.Header{Version: p.Version, Marker: p.Marker, PayloadType: p.PayloadType, SequenceNumber: p.SequenceNumber, Timestamp: p.Timestamp, SSRC: p.SSRC}, Payload: p.Payload[:len(p.Payload):len(p.Payload)]}
}
func (r *trackRecorder) write(p *rtp.Packet) {
	// Recording is opt-in. Avoid taking the recorder mutex for every RTP
	// packet in ordinary, non-recording classes. The transition state still
	// enters the mutex, so start/stop cannot race a channel send or lose the
	// first packet after the recording queue becomes active.
	if r.active.Load() == recorderInactive {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.queue != nil {
		select {
		case r.queue <- arrival{recordPacket(p), time.Now()}:
		default:
		}
	}
}

func (st *state) recordMember(p *Session) {
	for _, l := range p.links {
		if l.upstream != nil || l.listen != nil || l.source == CameraLow || l.source == ScreenLow {
			continue
		}
		if l.connected && p.member.Excluded&l.source == 0 {
			l.recording(st.movie)
		} else {
			l.recording(nil)
		}
	}
}
func (st *state) otherView(user string, source Rights) bool {
	for _, p := range st.people {
		visible := p.member.Sources & (ArchiveBoard | Camera | Screen) &^ p.member.Excluded
		if p.member.User == user {
			visible &^= source
		}
		if visible != 0 {
			return true
		}
	}
	return false
}
func (st *state) restoreBoard() {
	if st.movie == nil || len(st.exclusions) == 0 || st.otherView("", 0) {
		return
	}
	for _, p := range st.people {
		if p.member.Excluded&ArchiveBoard != 0 {
			p.member.Excluded &^= ArchiveBoard
			st.exclusions[p.member.User] = p.member.Excluded
			st.recordMember(p)
			st.emit(Event{Kind: SourcesChanged, Member: p.member})
		}
	}
}
func (s *Session) selectRecording(c command) error {
	return s.apply(func(st *state) error {
		p := st.people[c.User]
		if !movieRoom.MatchString(st.r.key.Lesson) || !s.member.Staff || p == nil || p.member.SID != c.SID || (c.Rights != Camera && c.Rights != Screen && c.Rights != ArchiveBoard) {
			return ErrDenied
		}
		if c.Rights == ArchiveBoard && (p != s || p.member.Sources&ArchiveBoard == 0) {
			return ErrDenied
		}
		// One picture must stay on at all times — even before the film
		// starts, so a lesson can never be recorded with an empty frame.
		if !c.Enabled && !st.otherView(c.User, c.Rights) && (c.Rights == ArchiveBoard || p.member.Sources&c.Rights != 0) {
			return ErrDenied
		}
		if st.exclusions == nil {
			st.exclusions = make(map[string]Rights)
		}
		if c.Enabled {
			p.member.Excluded &^= c.Rights
		} else {
			p.member.Excluded |= c.Rights
		}
		st.exclusions[c.User] = p.member.Excluded
		if st.movie != nil {
			st.recordMember(p)
		}
		st.emit(Event{Kind: SourcesChanged, Member: p.member})
		return nil
	})
}

// beginRecording opens the film. Toggles made before it started may have
// left every picture excluded — with no movie running the last-source rule
// still refused that, but an empty room could still slip through — so the
// recording restores every source and always opens on a live frame.
func (st *state) beginRecording(c *Capture) {
	if st.movie != nil || c == nil {
		return
	}
	st.movie = c
	if !st.otherView("", 0) {
		for _, p := range st.people {
			if p.member.Excluded&(Camera|Screen|ArchiveBoard) != 0 {
				p.member.Excluded &^= Camera | Screen | ArchiveBoard
				st.exclusions[p.member.User] = p.member.Excluded
				st.emit(Event{Kind: SourcesChanged, Member: p.member})
			}
		}
	}
	for _, p := range st.people {
		st.recordMember(p)
	}
}
