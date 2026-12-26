package livecore

import (
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"testing"
	"time"
)

func negotiate(t *testing.T, s *Session, pc *webrtc.PeerConnection, c command) error {
	t.Helper()
	o, e := pc.CreateOffer(nil)
	if e != nil {
		t.Fatal(e)
	}
	done := webrtc.GatheringCompletePromise(pc)
	if e = pc.SetLocalDescription(o); e != nil {
		t.Fatal(e)
	}
	<-done
	c.SDP = pc.LocalDescription().SDP
	answer, e := s.offer(c)
	if e != nil {
		return e
	}
	return pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer})
}
func TestPionRelay(t *testing.T)        { testRelay(t, false) }
func TestVoiceBundleRelay(t *testing.T) { testRelay(t, true) }
func testRelay(t *testing.T, bundled bool) {
	for _, source := range []Rights{Mic, Camera, Screen, ScreenSound, CameraLow, ScreenLow} {
		if bundled && source != Mic {
			continue
		}
		t.Run(map[Rights]string{Mic: "opus", Camera: "camera", Screen: "screen", ScreenSound: "sound", CameraLow: "low", ScreenLow: "screenLow"}[source], func(t *testing.T) {
			r, e := New(Key{"pion:lab", "one"}, time.Now().Add(time.Minute))
			if e != nil {
				t.Fatal(e)
			}
			defer r.Stop()
			teacher, _ := join(t, r, "teacher", "T", true)
			pupil, _ := join(t, r, "student", "P", false)
			newPC := func() *webrtc.PeerConnection {
				pc, e := webrtc.NewPeerConnection(webrtc.Configuration{})
				if e != nil {
					t.Fatal(e)
				}
				t.Cleanup(func() { pc.Close() })
				return pc
			}
			up, down := newPC(), newPC()
			mime := webrtc.MimeTypeOpus
			kind := webrtc.RTPCodecTypeAudio
			data := []byte{0xf8, 0xff, 0xfe}
			if source != Mic && source != ScreenSound {
				mime = webrtc.MimeTypeVP8
				kind = webrtc.RTPCodecTypeVideo
				data = []byte{0x10, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
			}
			track, e := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: mime}, "test", "lab")
			if e != nil {
				t.Fatal(e)
			}
			if _, e = up.AddTrack(track); e != nil {
				t.Fatal(e)
			}
			publish := command{Op: "publish", ID: "up", Rights: source}
			if e = negotiate(t, pupil, up, publish); e != ErrDenied {
				t.Fatalf("ungranted %v", e)
			}
			if e = teacher.Grant("student", "P", (&link{source: source}).required()); e != nil {
				t.Fatal(e)
			}
			publish.SDP = up.LocalDescription().SDP
			answer, e := pupil.offer(publish)
			if e != nil {
				t.Fatal(e)
			}
			if e = up.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); e != nil {
				t.Fatal(e)
			}
			got := make(chan bool, 128)
			down.OnTrack(func(remote *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
				for {
					p, _, e := remote.ReadRTP()
					if e != nil {
						return
					}
					got <- len(p.Payload) > 0 && remote.Kind() == kind
				}
			})
			if _, e = down.AddTransceiverFromKind(kind, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); e != nil {
				t.Fatal(e)
			}
			sub := command{Op: "subscribe", ID: "down", User: "student", SID: "P", Rights: source}
			if bundled {
				sub.User, sub.SID, sub.Slot = "", "", 1
				for i := 1; i < voiceSlots; i++ {
					if _, e = down.AddTransceiverFromKind(kind, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); e != nil {
						t.Fatal(e)
					}
				}
			}
			if e = negotiate(t, teacher, down, sub); e != nil {
				t.Fatal(e)
			}
			tick := time.NewTicker(20 * time.Millisecond)
			defer tick.Stop()
			limit := time.After(6 * time.Second)
			write := func() { _ = track.WriteSample(media.Sample{Data: data, Duration: 20 * time.Millisecond}) }
		loop:
			for {
				select {
				case <-tick.C:
					write()
				case ok := <-got:
					if !ok {
						t.Fatal("payload")
					}
					break loop
				case <-limit:
					t.Fatal("no RTP", up.ConnectionState(), down.ConnectionState())
				}
			}
			if e = teacher.Grant("student", "P", 0); e != nil {
				t.Fatal(e)
			}
			time.Sleep(80 * time.Millisecond)
			for len(got) > 0 {
				<-got
			}
			for i := 0; i < 6; i++ {
				write()
				<-tick.C
			}
			if len(got) != 0 {
				t.Fatal("media after revoke")
			}
			if e = pupil.Post("still here"); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestBundleRequiresBothSources(t *testing.T) {
	r, err := New(Key{"pion:lab", "one"}, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	host, _ := join(t, r, "host", "T", true)
	pupil, _ := join(t, r, "pupil", "P", false)
	c := command{Op: "publish", ID: "bad", Rights: Mic | Camera, SDP: "v=0\r\nm=audio 9 RTP/AVP 111\r\n"}
	if _, e := host.offer(c); e != ErrInvalid {
		t.Fatal("combined publish", e)
	}
	c.Op = "subscribe"
	c.User = "host"
	c.SID = "T"
	c.SDP += "m=video 9 RTP/AVP 96\r\n"
	if _, e := pupil.offer(c); e != ErrDenied {
		t.Fatal("absent sources", e)
	}
	c.Rights = Camera | Screen
	if _, e := pupil.offer(c); e != ErrInvalid {
		t.Fatal("dual video with audio", e)
	}
	c.SDP = "v=0\r\nm=video 9 RTP/AVP 96\r\nm=video 9 RTP/AVP 96\r\n"
	if _, e := pupil.offer(c); e != ErrDenied {
		t.Fatal("dual video missing sources", e)
	}
	if err := pupil.bundleVideo("bad", true); err != ErrDenied {
		t.Fatal("missing subscription", err)
	}
}

func TestBundleRevocation(t *testing.T) {
	for _, revoked := range []Rights{Camera, Mic, Screen} {
		mk := func() *link {
			pc, e := webrtc.NewPeerConnection(webrtc.Configuration{})
			if e != nil {
				t.Fatal(e)
			}
			t.Cleanup(func() { pc.Close() })
			return &link{pc: pc}
		}
		mic, cam, pair := mk(), mk(), mk()
		mic.source = Mic
		if revoked == Screen {
			mic.source = Screen
		}
		cam.source = Camera
		pair.upstream = mic
		pair.camera = cam
		host := &Session{links: map[string]*link{"m": mic, "c": cam}}
		pupil := &Session{links: map[string]*link{"av": pair}}
		st := state{people: map[string]*Session{"host": host, "pupil": pupil}}
		if revoked == Camera {
			st.detach(cam)
		} else {
			st.detach(mic)
		}
		if !pair.stopped.Load() || len(pupil.links) != 0 || len(host.links) != 1 {
			t.Fatal("stale subscription")
		}
	}
}

func TestLaneCameraWithdrawalKeepsAudio(t *testing.T) {
	pc, e := webrtc.NewPeerConnection(webrtc.Configuration{})
	if e != nil {
		t.Fatal(e)
	}
	defer pc.Close()
	cam := &link{source: Camera, pc: pc}
	st := state{}
	mixed := &link{source: Camera | Mic, listen: &st.lanes[0], camera: cam}
	listener := &Session{links: map[string]*link{"mixed": mixed}}
	st.people = map[string]*Session{"listener": listener, "publisher": {links: map[string]*link{"video": cam}}}
	st.detach(cam)
	if !cam.stopped.Load() || mixed.stopped.Load() || listener.links["mixed"] != mixed {
		t.Fatal("lost audio or stale camera")
	}
}
