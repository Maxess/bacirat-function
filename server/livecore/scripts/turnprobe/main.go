// Loopback-only TURN REST fixture. No permanent secret or public listener.
package main

import (
	"fmt"
	"github.com/pion/turn/v5"
	"io"
	"net"
	"os"
)

func main() {
	secret := os.Getenv("PROBE_SECRET")
	if len(secret) < 32 {
		panic("missing ephemeral secret")
	}
	ip := net.ParseIP(os.Getenv("PROBE_IP"))
	if (!ip.IsPrivate() && !ip.IsLinkLocalUnicast()) || ip.To4() == nil {
		panic("expected local interface")
	}
	listener, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	server, err := turn.NewServer(turn.ServerConfig{Realm: "baci.test", AuthHandler: turn.LongTermTURNRESTAuthHandler(secret, nil), PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: listener, PermissionHandler: func(_ net.Addr, peer net.IP) bool { return ip.Equal(peer) }, RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{RelayAddress: ip, Address: ip.String()}}}})
	if err != nil {
		panic(err)
	}
	defer server.Close()
	fmt.Println(listener.LocalAddr())
	io.Copy(io.Discard, os.Stdin)
}
