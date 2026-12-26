package livecore

import (
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"slices"
	"testing"
	"time"
)

func TestStableAudioHandover(t *testing.T) {
	st := &state{people: map[string]*Session{}}
	a, b := &Session{}, &Session{}
	x, y, z := &link{source: Mic}, &link{source: Mic}, &link{source: Mic}
	st.attachMic(a, x)
	st.attachMic(b, y)
	third := &link{source: Mic}
	st.attachMic(&Session{}, third)
	st.attachMic(a, z)
	if x.slot != 1 || y.slot != 2 || third.slot != 3 || z.slot != 0 {
		t.Fatal("three slots plus legacy overflow expected")
	}
	lane := x.publish
	tr, _ := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus}, "voice", "lab")
	self, other := &link{track: tr, peer: a}, &link{track: tr, peer: b}
	lane.listeners.Store(&[]*link{self, other})
	now := time.Now()
	p := &rtp.Packet{Header: rtp.Header{Timestamp: 50000, SequenceNumber: 65535}}
	lane.forward(x, p, now)
	if self.voiceSeq != 0 || other.voiceSeq != 1 {
		t.Fatal("self audio")
	}
	x.stopped.Store(true)
	lane.owner.Store(nil)
	st.attachMic(b, z)
	lane.listeners.Store(&[]*link{self, other})
	lane.forward(x, p, now.Add(time.Second))
	p.Timestamp = 20
	lane.forward(z, p, now.Add(20*time.Millisecond))
	if lane.stamp != 50960 || self.voiceSeq != 1 || other.voiceSeq != 1 || p.Timestamp != 20 {
		t.Fatal("stale owner or clock discontinuity", lane.stamp)
	}
}
func TestReorderDeadline(t *testing.T) {
	var got []uint16
	r := reorder{wait: 55 * time.Millisecond, limit: 6, emit: func(p *rtp.Packet) { got = append(got, p.SequenceNumber) }}
	now := time.Now()
	send := func(seq uint16) { r.push(arrival{&rtp.Packet{Header: rtp.Header{SequenceNumber: seq}}, now}, now) }
	for _, s := range []uint16{65534, 0, 0, 65535, 2, 3} {
		send(s)
	}
	if r.drain(now.Add(50*time.Millisecond), false) != 5*time.Millisecond {
		t.Fatal("sliding deadline")
	}
	r.drain(now.Add(55*time.Millisecond), false)
	send(1)
	if !slices.Equal(got, []uint16{65534, 65535, 0, 2, 3}) {
		t.Fatal(got)
	}
}

func TestBundleListenersAndPresence(t *testing.T) {
	p := &Session{links: map[string]*link{}, member: Member{User: "listener"}, events: make(chan Event, 8)}
	st := &state{people: map[string]*Session{"listener": p}}
	l := &link{peer: p, listen: &st.lanes[0], connected: true}
	p.links["voice"] = l
	for i := 1; i < voiceSlots; i++ {
		l.extra = append(l.extra, &link{peer: p, listen: &st.lanes[i]})
	}
	l.subscribeLanes(true)
	for i := range st.lanes {
		st.lanes[i].notify(st)
		if len(*st.lanes[i].listeners.Load()) != 1 {
			t.Fatal(i)
		}
	}
	st.lanes[2].owner.Store(&link{connected: true, peer: p})
	st.flushMedia()
	if p.online {
		t.Fatal("self counted as a remote speaker")
	}
	for _, v := range l.extra {
		v.stopped.Store(true)
	}
	l.stopped.Store(true)
	st.detach(l)
	for i := range st.lanes {
		if len(*st.lanes[i].listeners.Load()) != 0 {
			t.Fatal("stale listener", i)
		}
	}
}

func TestVoiceMembershipSnapshot(t *testing.T) {
	var lane audioLane
	a, b := &link{peer: &Session{}}, &link{peer: &Session{}}
	lane.membership(a, true)
	lane.membership(b, true)
	before := lane.listeners.Load()
	st := &state{}
	lane.notify(st)
	if lane.listeners.Load() != before || len(st.dirty) != 2 {
		t.Fatal("speaker change rebuilt listeners or skipped attendance")
	}
	lane.membership(a, false)
	lane.membership(b, true)
	if !slices.Equal(*before, []*link{a, b}) || !slices.Equal(*lane.listeners.Load(), []*link{b}) {
		t.Fatal("membership snapshot")
	}
}

func BenchmarkVoiceNotification(b *testing.B) {
	st := &state{people: make(map[string]*Session)}
	var lane audioLane
	for i := 0; i < 59; i++ {
		p := &Session{links: make(map[string]*link)}
		st.people[string(rune(i))] = p
		for j := 0; j < 6; j++ {
			p.links[string(rune(j))] = &link{peer: p}
		}
		l := &link{peer: p, listen: &lane}
		p.links["mic"] = l
		lane.membership(l, true)
	}
	for _, mode := range []string{"scan", "snapshot"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				clear(st.dirty)
				if mode == "snapshot" {
					lane.notify(st)
					continue
				}
				var out []*link
				for _, p := range st.people {
					for _, l := range p.links {
						if l.listen == &lane && !l.stopped.Load() {
							out = append(out, l)
							st.markMedia(p)
						}
					}
				}
				lane.listeners.Store(&out)
			}
		})
	}
}

func BenchmarkLanePacket(b *testing.B) {
	a := &audioLane{}
	pub := &link{peer: &Session{}, generation: 1}
	a.owner.Store(pub)
	var list []*link
	for i := 0; i < 59; i++ {
		p := &voiceProbe{id: "listener"}
		v := &voiceTrack{TrackLocalStaticRTP: newVoiceTest(b, p)}
		if _, err := v.Bind(p); err != nil {
			b.Fatal(err)
		}
		list = append(list, &link{peer: &Session{}, track: v})
	}
	a.listeners.Store(&list)
	pkt := &rtp.Packet{Payload: make([]byte, 100)}
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pkt.Timestamp += 960
		a.forward(pub, pkt, now)
	}
}
