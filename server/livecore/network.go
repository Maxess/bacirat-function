package livecore

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"github.com/pion/ice/v4"
	"github.com/pion/transport/v5/stdnet"
	"github.com/pion/webrtc/v4"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"
)

// TURN REST credentials are sent only to an admitted browser, never journalled.
type Network struct {
	PublicIP       string
	SharedUDP      uint16
	MinUDP, MaxUDP uint16
	TURN, Secret   string
	RelayOnly      bool
}
type pionNetwork struct {
	api, down, audio *webrtc.API
	cfg              Network
	mux              ice.UDPMux
	// Phase-4 adaptive class mask shared with every egress binding created
	// through this network (nil-safe: tests construct networks without it).
	gates *atomic.Uint32
}

func (g *Gateway) ConfigureNetwork(n Network) error {
	if g.network != nil || n.RelayOnly && n.TURN == "" {
		return ErrInvalid
	}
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
	var mux ice.UDPMux
	if n.SharedUDP != 0 {
		if n.SharedUDP < 1024 || n.MinUDP != 0 || n.MaxUDP != 0 {
			return ErrInvalid
		}
		native, err := stdnet.NewNet()
		if err != nil {
			return err
		}
		shared, err := ice.NewMultiUDPMuxFromPort(int(n.SharedUDP), ice.UDPMuxFromPortWithNetworks(ice.NetworkTypeUDP4), ice.UDPMuxFromPortWithNet(bufferedNet{native}))
		if err != nil {
			return err
		}
		if len(shared.GetListenAddresses()) == 0 {
			shared.Close()
			return ErrInvalid
		}
		mux = shared
		se.SetICEUDPMux(mux)
		se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
		se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	}
	down, err := downstreamAPI(se, true)
	var audio *webrtc.API
	if err == nil {
		audio, err = downstreamAPI(se, false)
	}
	if err != nil {
		if mux != nil {
			mux.Close()
		}
		return err
	}
	g.network = &pionNetwork{api: webrtc.NewAPI(webrtc.WithSettingEngine(se)), down: down, audio: audio, cfg: n, mux: mux, gates: g.gateMask()}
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
