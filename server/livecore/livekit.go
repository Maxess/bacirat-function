package livecore

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"
)

// LiveKit is deliberately local: no proxy, redirects, or caller-controlled URL.
type LiveKit struct {
	apiKey, secret string
	client         *http.Client
}

func NewLiveKit(key, secret string) *LiveKit {
	return &LiveKit{key, secret, &http.Client{Timeout: 1200 * time.Millisecond, Transport: &http.Transport{IdleConnTimeout: 30 * time.Second}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (l *LiveKit) token(room string) string {
	enc := base64.RawURLEncoding.EncodeToString
	now := time.Now().Unix()
	claims, _ := json.Marshal(map[string]any{"iss": l.apiKey, "nbf": now - 5, "exp": now + 30, "video": map[string]any{"room": room, "roomAdmin": true}})
	data := enc([]byte(`{"alg":"HS256","typ":"JWT"}`)) + "." + enc(claims)
	h := hmac.New(sha256.New, []byte(l.secret))
	h.Write([]byte(data))
	return data + "." + enc(h.Sum(nil))
}

type permission struct {
	Subscribe bool     `json:"canSubscribe"`
	Publish   bool     `json:"canPublish"`
	Data      bool     `json:"canPublishData"`
	Sources   []string `json:"canPublishSources"`
}

func policy(r Rights, audio bool) permission {
	p := permission{Subscribe: true, Data: r&Write != 0, Sources: []string{}}
	if r&Camera != 0 {
		p.Sources = append(p.Sources, "CAMERA")
	}
	if r&Mic != 0 {
		p.Sources = append(p.Sources, "MICROPHONE")
	}
	if r&Screen != 0 {
		p.Sources = append(p.Sources, "SCREEN_SHARE")
		if audio {
			p.Sources = append(p.Sources, "SCREEN_SHARE_AUDIO")
		}
	}
	p.Publish = len(p.Sources) > 0
	return p
}

type peer struct {
	Identity, SID, State string
	Permission           permission
	Tracks               []struct{ Source string }
}

func (p peer) matches(user, sid string, want permission) bool {
	a := p.Permission
	if p.Identity != user || p.SID != sid || p.State != "ACTIVE" || !a.Subscribe || a.Publish != want.Publish || a.Data != want.Data || len(a.Sources) != len(want.Sources) {
		return false
	}
	for _, src := range want.Sources {
		if !slices.Contains(a.Sources, src) {
			return false
		}
	}
	for _, track := range p.Tracks {
		if !slices.Contains(want.Sources, track.Source) {
			return false
		}
	}
	return true
}
func (l *LiveKit) call(room, user string, p *permission) (peer, error) {
	var out peer
	if l.apiKey == "" || l.secret == "" || !valid(room) || !valid(user) {
		return out, ErrInvalid
	}
	method := "GetParticipant"
	args := map[string]any{"room": room, "identity": user}
	if p != nil {
		method = "UpdateParticipant"
		args["permission"] = p
	}
	body, _ := json.Marshal(args)
	req, err := http.NewRequest("POST", "http://127.0.0.1:7880/twirp/livekit.RoomService/"+method, bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+l.token(room))
	resp, err := l.client.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return out, ErrDenied
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 128<<10)).Decode(&out)
	return out, err
}

var ErrMediaUnconfirmed = errors.New("media reset unconfirmed; reconcile before granting")

// One controller per transport generation, created by the trusted admission layer.
// Never block the room event loop on SFU traffic.
type MediaController struct {
	Room        *Room
	Transport   string
	SFU         *LiveKit
	ScreenAudio bool
}

func (m *MediaController) Grant(actor *Session, user, sid string, r Rights) error {
	if m.Room == nil {
		return ErrDenied
	}
	m.Room.mediaMu.Lock()
	defer m.Room.mediaMu.Unlock()
	if actor == nil || actor.room != m.Room || m.SFU == nil || r & ^all != 0 {
		return ErrDenied
	}
	var target *Session
	check := func(st *state) error {
		p := st.people[user]
		if !actor.member.Staff || p == nil || p.member.Staff || p.member.SID != sid || target != nil && p != target {
			return ErrDenied
		}
		for _, other := range st.people {
			if other != p && !other.member.Staff && other.member.Rights&r&(Screen|Write) != 0 {
				return ErrDenied
			}
		}
		target = p
		return nil
	}
	if err := actor.apply(check); err != nil {
		return err
	}
	for _, member := range []*Session{actor, target} {
		p, err := m.SFU.call(m.Transport, member.member.User, nil)
		if err != nil || p.Identity != member.member.User || p.SID != member.member.SID || p.State != "ACTIVE" {
			return ErrDenied
		}
	}
	if err := actor.apply(check); err != nil {
		return err
	}
	want := policy(r, m.ScreenAudio)
	p, err := m.SFU.call(m.Transport, user, &want)
	if err == nil && p.matches(user, sid, want) {
		err = actor.apply(func(st *state) error {
			if e := check(st); e != nil {
				return e
			}
			st.setRights(target, r)
			return nil
		})
		if err == nil {
			return nil
		}
	}
	// UpdateParticipant targets an identity. An ambiguous timeout or SID change
	// requires compensating even if the original caller has disconnected.
	deny := policy(0, false)
	p, err = m.SFU.call(m.Transport, user, &deny)
	m.Room.do(func(st *state) error {
		if cur := st.people[user]; cur != nil && !cur.member.Staff {
			st.setRights(cur, 0)
		}
		return nil
	})
	if err != nil || !valid(p.SID) || !p.matches(user, p.SID, deny) {
		return ErrMediaUnconfirmed
	}
	return ErrDenied
}

func (l *LiveKit) grantLegacy(s *Session, transport string, audio bool, user, sid string, r Rights) error {
	controller := MediaController{Room: s.room, Transport: transport, SFU: l, ScreenAudio: audio}
	return controller.Grant(s, user, sid, r)
}
