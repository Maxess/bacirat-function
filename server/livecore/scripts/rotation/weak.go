package main

import (
	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
	w "github.com/pion/webrtc/v4"
	"math/rand/v2"
	"net"
	"os"
	"sync/atomic"
	"time"
)

var drops, impaired, sentBytes, receivedBytes atomic.Int64
var meter = os.Getenv("METER") == "1"
var lossy = os.Getenv("WEAK") == "1"

// Client-side IPv4 estimates include UDP/IP headers, ICE, SRTP and RTCP.
func (c weakUDP) ReadFrom(b []byte) (int, net.Addr, error) {
	n, a, e := c.UDPConn.ReadFrom(b)
	if meter && measuring.Load() && n > 0 {
		receivedBytes.Add(int64(n + 28))
	}
	return n, a, e
}

type weakNet struct{ *stdnet.Net }
type weakUDP struct{ transport.UDPConn }

func (n weakNet) ListenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	c, e := n.Net.ListenUDP(network, addr)
	if e != nil {
		return nil, e
	}
	return weakUDP{c}, nil
}
func (c weakUDP) WriteTo(b []byte, a net.Addr) (int, error) {
	if meter && measuring.Load() {
		sentBytes.Add(int64(len(b) + 28))
	}
	// Affect only outgoing SRTP after warmup. No system networking changes.
	if !lossy || !measuring.Load() || len(b) < 12 || b[0]>>6 != 2 || (b[1] >= 192 && b[1] <= 223) {
		return c.UDPConn.WriteTo(b, a)
	}
	impaired.Add(1)
	if rand.IntN(100) < 3 {
		drops.Add(1)
		return len(b), nil
	}
	pkt := append([]byte(nil), b...)
	time.AfterFunc(time.Duration(50+rand.IntN(61))*time.Millisecond, func() { _, _ = c.UDPConn.WriteTo(pkt, a) })
	return len(b), nil
}
func configureLoss() {
	if lossy || meter {
		n, e := stdnet.NewNet()
		must(e)
		var se w.SettingEngine
		se.SetNet(weakNet{n})
		api = w.NewAPI(w.WithSettingEngine(se))
	}
}
