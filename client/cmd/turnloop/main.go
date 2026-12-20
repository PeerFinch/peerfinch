// turnloop is a local-only fixture. It binds and relays exclusively on loopback.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"

	"github.com/pion/turn/v5"
)

func main() {
	const host = "127.0.0.1"
	conn, err := net.ListenPacket("udp", host+":0")
	if err != nil {
		panic(err)
	}
	var raw [24]byte
	if _, err = rand.Read(raw[:]); err != nil {
		panic(err)
	}
	pass := hex.EncodeToString(raw[:])
	srv, err := turn.NewServer(turn.ServerConfig{
		Realm: "localhost",
		AuthHandler: func(a *turn.RequestAttributes) (string, []byte, bool) {
			if a.Username != "probe" || a.Realm != "localhost" {
				return "", nil, false
			}
			return "probe", turn.GenerateAuthKey("probe", a.Realm, pass), true
		},
		PacketConnConfigs: []turn.PacketConnConfig{{
			PacketConn:            conn,
			PermissionHandler:     func(_ net.Addr, ip net.IP) bool { return ip.Equal(net.ParseIP(host)) },
			RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{Address: host, RelayAddress: net.ParseIP(host)},
		}},
	})
	if err != nil {
		panic(err)
	}
	defer srv.Close()
	if err = json.NewEncoder(os.Stdout).Encode([]map[string]any{{"urls": []string{fmt.Sprintf("turn:%s?transport=udp", conn.LocalAddr())}, "username": "probe", "credential": pass}}); err != nil {
		panic(err)
	}
	// Stop once the parent closes its pipe.
	_, _ = io.Copy(io.Discard, os.Stdin)
}
