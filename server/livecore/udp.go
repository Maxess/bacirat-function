package livecore

import (
	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
	"log"
	"net"
	"syscall"
)

// Set socket-local queues only. Linux silently clamps SO_RCVBUF to rmem_max
// and returns twice the effective request; log it once per bound address.
type bufferedNet struct{ *stdnet.Net }

const udpReceive = 4 << 20
const udpSend = 2 << 20

func (n bufferedNet) ListenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	c, err := n.Net.ListenUDP(network, addr)
	if err != nil {
		return nil, err
	}
	readErr, writeErr := c.SetReadBuffer(udpReceive), c.SetWriteBuffer(udpSend)
	if readErr != nil || writeErr != nil {
		log.Print("UDP queue resize failed; check socket limits")
	}
	if sock, ok := c.(*net.UDPConn); ok {
		if raw, e := sock.SyscallConn(); e == nil {
			var r, w int
			if raw.Control(func(fd uintptr) {
				r, _ = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF)
				w, _ = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF)
			}) == nil {
				log.Printf("UDP port=%d SO_RCVBUF=%d SO_SNDBUF=%d requested=%d/%d", addr.Port, r, w, udpReceive, udpSend)
			}
		}
	}
	return c, nil
}
