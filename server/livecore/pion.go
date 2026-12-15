package livecore

import (
	"strings"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
)

// Links belong to the room actor. Packet readers use only the atomic gate;
// neither ICE nor RTP blocks the classroom command loop.
type link struct {
	connected bool
	pc        *webrtc.PeerConnection
	track     *webrtc.TrackLocalStaticRTP
	upstream  *link
	source    Rights
	stopped   atomic.Bool
	ssrc      atomic.Uint32
}

const (
	ScreenSound Rights = 16
	CameraLow   Rights = 32
)

func (l *link) audio() bool { return l.source == Mic || l.source == ScreenSound }
func (l *link) required() Rights {
	switch l.source {
	case ScreenSound:
		return Screen
	case CameraLow:
		return Camera
	}
	return l.source
}
func (l *link) stop() {
	if l.stopped.CompareAndSwap(false, true) {
		go l.pc.Close()
	}
}
func (st *state) detach(l *link) {
	l.stop()
	for _, p := range st.people {
		for id, v := range p.links {
			if v == l || v.upstream == l {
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
		_ = l.pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: id}})
	}
}
func (s *Session) offer(c command) (string, error) {
	if !strings.HasPrefix(s.room.key.Lesson, "pion:") || !valid(c.ID) || len(c.SDP) > 32768 || strings.Count("\n"+c.SDP, "\nm=") != 1 {
		return "", ErrInvalid
	}
	var codec webrtc.RTPCodecCapability
	switch c.Rights {
	case Mic, ScreenSound:
		codec = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}
	case Camera, Screen, CameraLow:
		codec = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}
	default:
		return "", ErrInvalid
	}
	kind := "video"
	if c.Rights == Mic || c.Rights == ScreenSound {
		kind = "audio"
	}
	if !strings.Contains(c.SDP, "\nm="+kind+" ") {
		return "", ErrInvalid
	}
	pub := c.Op == "publish"
	if pub && c.User != "" || !pub && c.Op != "subscribe" {
		return "", ErrInvalid
	}
	makePC := webrtc.NewPeerConnection
	if s.network != nil {
		makePC = s.network.api.NewPeerConnection
	}
	pc, err := makePC(webrtc.Configuration{})
	if err != nil {
		return "", err
	}
	l := &link{pc: pc, source: c.Rights}
	if pub {
		l.track, err = webrtc.NewTrackLocalStaticRTP(codec, c.ID, "class")
		if err != nil {
			pc.Close()
			return "", err
		}
	}
	err = s.apply(func(st *state) error {
		if len(s.links) >= 12 || s.links[c.ID] != nil {
			return ErrFull
		}
		if pub {
			if s.member.Rights&l.required() == 0 {
				return ErrDenied
			}
			for _, v := range s.links {
				if v.upstream == nil && v.source == c.Rights {
					return ErrDenied
				}
			}
		} else {
			p := st.people[c.User]
			if p == nil || p == s || p.member.SID != c.SID {
				return ErrDenied
			}
			for _, v := range p.links {
				if v.upstream == nil && v.source == c.Rights {
					l.upstream = v
					l.track = v.track
				}
			}
			if l.upstream == nil {
				return ErrDenied
			}
		}
		if s.links == nil {
			s.links = map[string]*link{}
		}
		s.links[c.ID] = l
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
				st.markMedia(s)
			}
			return nil
		})
		if v == webrtc.PeerConnectionStateFailed {
			cleanup()
		}
		if v == webrtc.PeerConnectionStateConnected && !pub {
			l.upstream.keyframe()
		}
	})
	if pub {
		pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
			if !strings.EqualFold(t.Codec().MimeType, codec.MimeType) || !l.ssrc.CompareAndSwap(0, uint32(t.SSRC())) {
				return
			}
			defer cleanup()
			q := s.capture.start(s.room.key, l)
			if q != nil {
				defer close(q)
			}
			for {
				pkt, _, err := t.ReadRTP()
				if err != nil || l.stopped.Load() {
					return
				}
				if q != nil {
					select {
					case q <- pkt.Clone():
					default:
					}
				}
				_ = l.track.WriteRTP(pkt)
			}
		})
	} else {
		sender, e := pc.AddTrack(l.track)
		if e != nil {
			return "", e
		}
		go func() {
			for {
				packets, _, err := sender.ReadRTCP()
				if err != nil {
					return
				}
				for _, pkt := range packets {
					if _, ok := pkt.(*rtcp.PictureLossIndication); ok {
						l.upstream.keyframe()
					}
				}
			}
		}()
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
