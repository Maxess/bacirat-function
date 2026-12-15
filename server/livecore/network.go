package livecore

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"github.com/pion/webrtc/v4"
	"net/netip"
	"strings"
	"time"
)

// TURN REST credentials are sent only to an admitted browser, never journalled.
type Network struct {
	PublicIP       string
	MinUDP, MaxUDP uint16
	TURN, Secret   string
}
type pionNetwork struct {
	api *webrtc.API
	cfg Network
}

func (g *Gateway) ConfigureNetwork(n Network) error {
	var se webrtc.SettingEngine
	if n.PublicIP != "" {
		ip, e := netip.ParseAddr(n.PublicIP)
		if e != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
			return ErrInvalid
		}
		se.SetNAT1To1IPs([]string{ip.String()}, webrtc.ICECandidateTypeHost)
	}
	if n.MinUDP != 0 || n.MaxUDP != 0 {
		if n.MinUDP < 1024 || n.MaxUDP < n.MinUDP {
			return ErrInvalid
		}
		if err := se.SetEphemeralUDPPortRange(n.MinUDP, n.MaxUDP); err != nil {
			return err
		}
	}
	if n.TURN != "" && (!(strings.HasPrefix(n.TURN, "turn:") || strings.HasPrefix(n.TURN, "turns:")) || len(n.Secret) < 32 || strings.ContainsAny(n.TURN, "@ \r\n")) {
		return ErrInvalid
	}
	g.network = &pionNetwork{webrtc.NewAPI(webrtc.WithSettingEngine(se)), n}
	return nil
}
func (n Network) ice(until time.Time) []webrtc.ICEServer {
	if n.TURN == "" {
		return nil
	}
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil
	}
	username := fmt.Sprintf("%d:%x", until.Unix(), id)
	h := hmac.New(sha1.New, []byte(n.Secret))
	h.Write([]byte(username))
	return []webrtc.ICEServer{{URLs: []string{n.TURN}, Username: username, Credential: base64.StdEncoding.EncodeToString(h.Sum(nil))}}
}
