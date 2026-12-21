package livecore

import (
	"context"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// Links belong to the room actor. Packet readers use only the atomic gate;
// neither ICE nor RTP blocks the classroom command loop.
type link struct {
	cameraPaused    atomic.Bool
	extra           []*link // additional Opus tracks sharing this transport
	mediaClock      mediaClock
	recorder        trackRecorder
	generation      uint64
	voiceSeq        uint16
	listen, publish *audioLane
	slot            int
	peer            *Session
	connected       bool
	pc              *webrtc.PeerConnection
	track           interface {
		webrtc.TrackLocal
		WriteRTP(*rtp.Packet) error
	}
	upstream    *link
	camera      *link // second dependency for a bundled microphone/screen + camera
	videoSender *webrtc.RTPSender
	source      Rights
	stopped     atomic.Bool
	ssrc        atomic.Uint32
	lastPLI     atomic.Int64
	inDrops     atomic.Uint64 // ingress queue overflows (reader goroutine only)
}

const (
	ScreenLow    Rights = 128 // optional receiver layer; never recorded
	ScreenSound  Rights = 16
	CameraLow    Rights = 32
	ArchiveBoard Rights = 64 // recording-only; never subscribed or counted as attendance
)

func (l *link) audio() bool { return l.source == Mic || l.source == ScreenSound }
func (l *link) required() Rights {
	switch l.source {
	case ScreenSound, ScreenLow:
		return Screen
	case ArchiveBoard:
		return Write
	case CameraLow:
		return Camera
	}
	return l.source
}
func (l *link) stop() {
	if l.stopped.CompareAndSwap(false, true) {
		for _, v := range l.extra {
			v.stopped.Store(true)
		}
		l.recording(nil)
		go l.pc.Close()
	}
}
func (st *state) detach(l *link) {
	l.stop()
	if a := l.publish; a != nil && a.owner.CompareAndSwap(l, nil) {
		a.notify(st)
	}
	if l.listen != nil {
		l.subscribeLanes(false)
	}
	for _, p := range st.people {
		for id, v := range p.links {
			// A camera source is immutable and stops emitting on revocation.
			// Keep the three independent audio slots alive on that transport.
			if v.camera == l && v.listen != nil {
				st.markMedia(p)
				continue
			}
			if v == l || v.upstream == l || v.camera == l {
				v.stop()
				delete(p.links, id)
				if v.connected {
					st.markMedia(p)
				}
			}
		}
	}
}
func (s *Session) unpublish(id string) error {
	return s.apply(func(st *state) error {
		if l := s.links[id]; l != nil {
			st.detach(l)
		}
		return nil
	})
}
func (l *link) keyframe() {
	if id := l.ssrc.Load(); id != 0 && !l.audio() && !l.stopped.Load() {
		// Coalesce join storms and simultaneous subscriber PLI feedback.
		now := time.Now().UnixMilli()
		last := l.lastPLI.Load()
		if now-last < 150 || !l.lastPLI.CompareAndSwap(last, now) {
			return
		}
		_ = l.pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: id}})
	}
}
func (s *Session) offer(c command) (string, error) {
	dualVideo := c.Rights == Camera|Screen
	bundle := c.Rights == Mic|Camera || dualVideo
	if bundle && c.Op != "subscribe" {
		return "", ErrInvalid
	}
	multi := c.Slot == 1 && strings.Count(c.SDP, "\nm=audio ") == voiceSlots
	laneVideo := multi && c.Rights == Mic|Camera
	lines := 1
	if multi {
		lines = voiceSlots
	}
	if bundle {
		lines++
		if !strings.Contains(c.SDP, "\nm=video ") || dualVideo && strings.Count(c.SDP, "\nm=video ") != 2 {
			return "", ErrInvalid
		}
	}
	if !strings.HasPrefix(s.room.key.Lesson, "pion:") || !valid(c.ID) || len(c.SDP) > 32768 || strings.Count("\n"+c.SDP, "\nm=") != lines {
		return "", ErrInvalid
	}
	var codec webrtc.RTPCodecCapability
	switch c.Rights {
	case Mic, ScreenSound, Mic | Camera:
		codec = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}
	case Camera, Screen, CameraLow, ScreenLow, ArchiveBoard, Camera | Screen:
		codec = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}
	default:
		return "", ErrInvalid
	}
	kind := "video"
	if (bundle && !dualVideo) || c.Rights == Mic || c.Rights == ScreenSound {
		kind = "audio"
	}
	if !strings.Contains(c.SDP, "\nm="+kind+" ") {
		return "", ErrInvalid
	}
	pub := c.Op == "publish"
	if c.Slot != 0 && (pub || c.Slot < 1 || c.Slot > voiceSlots || (!laneVideo && (c.Rights != Mic || c.User != "" || c.SID != ""))) {
		return "", ErrInvalid
	}
	if pub && c.User != "" || !pub && c.Op != "subscribe" {
		return "", ErrInvalid
	}
	makePC := webrtc.NewPeerConnection
	if s.network != nil {
		makePC = s.network.api.NewPeerConnection
		if !pub {
			makePC = s.network.down.NewPeerConnection
			if !bundle && (c.Rights == Mic || c.Rights == ScreenSound) {
				makePC = s.network.audio.NewPeerConnection
			}
		}
	}
	pc, err := makePC(webrtc.Configuration{})
	if err != nil {
		return "", err
	}
	l := &link{pc: pc, source: c.Rights}
	if pub || c.Slot != 0 {
		if c.Slot != 0 {
			// A lane listener owns a dedicated voice track: async bounded
			// queue inside voiceTrack so a stalled socket cannot hold the
			// lane clock.
			t, e := webrtc.NewTrackLocalStaticRTP(codec, c.ID, "class")
			if e != nil {
				pc.Close()
				return "", e
			}
			l.track = &voiceTrack{TrackLocalStaticRTP: t}
		} else {
			// Publisher track shared by every subscriber of this source:
			// per-binding bounded egress instead of a synchronous fanout.
			l.track = newEgressTrack(codec, c.ID, "class", l.keyframe, gatesOf(s.network))
		}
	}
	err = s.apply(func(st *state) error {
		if c.Rights == ArchiveBoard && (!pub || !s.member.Staff || (s.capture == nil && !s.timelineOwner)) {
			return ErrDenied
		}
		// Reserve four additional transports for sending and receiving a
		// screen with audio, even when cameras occupy the regular budget.
		limit := 12
		if c.Rights == Screen || c.Rights == ScreenSound || c.Rights == ScreenLow {
			limit = 16
		}
		if len(s.links) >= limit || s.links[c.ID] != nil {
			return ErrFull
		}
		if pub {
			if s.member.Rights&l.required() == 0 {
				return ErrDenied
			}
			for _, v := range s.links {
				if v.listen == nil && v.upstream == nil && v.source == c.Rights {
					return ErrDenied
				}
			}
			if l.source == Mic {
				st.attachMic(s, l)
			}
		} else if c.Slot != 0 {
			if laneVideo {
				p := st.people[c.User]
				if p == nil || p == s || p.member.SID != c.SID {
					return ErrDenied
				}
				for _, v := range p.links {
					if v.listen == nil && v.upstream == nil && v.source == Camera && !v.stopped.Load() {
						l.camera = v
						break
					}
				}
				if l.camera == nil {
					return ErrDenied
				}
			}
			l.listen = &st.lanes[c.Slot-1]
			if multi {
				for i := 1; i < voiceSlots; i++ {
					t, e := webrtc.NewTrackLocalStaticRTP(codec, c.ID+"-"+strconv.Itoa(i+1), "class")
					if e != nil {
						return e
					}
					l.extra = append(l.extra, &link{track: &voiceTrack{TrackLocalStaticRTP: t}, peer: s, listen: &st.lanes[i], source: Mic})
				}
			}
			l.peer = s
			for _, v := range s.links {
				if v.listen == l.listen || len(v.extra) > 0 || multi && v.listen != nil {
					return ErrDenied
				}
			}
		} else {
			primary := c.Rights
			if dualVideo {
				primary = Screen
			} else if bundle {
				primary = Mic
			}
			p := st.people[c.User]
			if p == nil || p == s || p.member.SID != c.SID {
				return ErrDenied
			}
			for _, v := range p.links {
				if v.listen != nil {
					continue
				}
				if bundle && v.upstream == nil && v.source == Camera {
					l.camera = v
				}
				if v.upstream == nil && v.source == primary {
					l.upstream = v
					l.track = v.track
				}
			}
			if l.upstream == nil || bundle && l.camera == nil {
				return ErrDenied
			}
		}
		if s.links == nil {
			s.links = map[string]*link{}
		}
		s.links[c.ID] = l
		if l.listen != nil {
			l.subscribeLanes(true)
			st.markMedia(s)
		}
		return nil
	})
	if err != nil {
		pc.Close()
		return "", err
	}
	cleanup := func() {
		s.room.do(func(st *state) error {
			if s.links[c.ID] == l {
				st.detach(l)
			}
			return nil
		})
	}
	success := false
	defer func() {
		if !success {
			cleanup()
		}
	}()
	pc.OnConnectionStateChange(func(v webrtc.PeerConnectionState) {
		s.apply(func(st *state) error {
			if s.links[c.ID] != l {
				return nil
			}
			connected := v == webrtc.PeerConnectionStateConnected
			if connected != l.connected {
				l.connected = connected
				if l.publish != nil {
					l.publish.notify(st)
				}
				st.markMedia(s)
			}
			return nil
		})
		if v == webrtc.PeerConnectionStateFailed {
			cleanup()
		}
		if v == webrtc.PeerConnectionStateConnected && !pub {
			if l.upstream != nil {
				l.upstream.keyframe()
			}
			if l.camera != nil {
				l.camera.keyframe()
			}
		}
	})
	if pub {
		pc.OnTrack(func(t *webrtc.TrackRemote, receiver *webrtc.RTPReceiver) {
			if !strings.EqualFold(t.Codec().MimeType, codec.MimeType) || !l.ssrc.CompareAndSwap(0, uint32(t.SSRC())) {
				return
			}
			defer cleanup()
			go s.reports(l, receiver)
			q := s.capture.start(s.room.key, l, c.Composite)
			defer q.Close() // nil-safe: unselected publishers drain nothing
			pprof.Do(context.Background(), pprof.Labels("lesson", s.room.key.Lesson, "source", strconv.Itoa(int(l.source))), func(context.Context) { l.receive(t, q) })

		})
	} else {
		// Phase-4: each subscription carries its sheddable class (student
		// camera / student screen) into the binding; teacher content and
		// audio stay unclassed and can never be gated.
		sender, e := pc.AddTrack(classedTrack(l.track, subVideoClass(s, l.upstream)))
		if e != nil {
			return "", e
		}
		go handleFeedback(sender, l.upstream)
		for _, v := range l.extra {
			tx, e := pc.AddTrack(classedTrack(v.track, subVideoClass(s, v)))
			if e != nil {
				return "", e
			}
			go handleFeedback(tx, nil)
		}
		if bundle {
			l.videoSender, e = pc.AddTrack(classedTrack(l.camera.track, subVideoClass(s, l.camera)))
			if e != nil {
				return "", e
			}
			go handleFeedback(l.videoSender, l.camera)
		}
	}
	if err = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: c.SDP}); err != nil {
		return "", err
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return "", err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err = pc.SetLocalDescription(answer); err != nil {
		return "", err
	}
	select {
	case <-gathered:
	case <-time.After(4 * time.Second):
		return "", ErrClosed
	}
	if l.stopped.Load() {
		return "", ErrDenied
	}
	success = true
	return pc.LocalDescription().SDP, nil
}

func handleFeedback(sender *webrtc.RTPSender, source *link) {
	// The NACK interceptor has already decoded compound RTCP. Reuse its
	// packet list and keep one read buffer per sender instead of per report.
	buf := make([]byte, 1500)
	for {
		n, attrs, err := sender.Read(buf)
		if err != nil {
			return
		}
		if source == nil || source.audio() {
			continue
		}
		packets, err := attrs.GetRTCPPackets(buf[:n])
		if err != nil {
			return
		}
		for _, pkt := range packets {
			switch pkt.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				source.keyframe()
			}
		}
	}
}

// Serialized by the socket reader after negotiation. Never call Pion under
// the room actor lock; the immutable dependency cannot switch to a new SID.
func (s *Session) bundleVideo(id string, on bool) error {
	var l *link
	if err := s.apply(func(st *state) error {
		l = s.links[id]
		if l == nil || l.camera == nil {
			return ErrDenied
		}
		return nil
	}); err != nil {
		return err
	}
	if l.videoSender == nil || l.stopped.Load() || l.camera.stopped.Load() {
		return ErrDenied
	}
	if !on {
		err := l.videoSender.ReplaceTrack(nil)
		if err == nil {
			l.cameraPaused.Store(true)
		}
		return err
	}
	if err := l.videoSender.ReplaceTrack(l.camera.track); err != nil {
		return err
	}
	l.cameraPaused.Store(false)
	l.camera.keyframe()
	return nil
}
