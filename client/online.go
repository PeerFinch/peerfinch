package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/pion/webrtc/v4"
)

const friendOrigin = "https://connect.peerfinch.com"
const friendProtocol = "peerfinch-friends/1"

// ALPN also covers local peers, which do not exchange an online hello.
// Older clients negotiate their highest shared protocol and keep ordinary mail.
// Never extend their strictly canonical message frames with unknown fields.
const privateTaskProtocol = "peerfinch-friends/2"
const replyProtocol = "peerfinch-friends/3"
const localCheckProtocol = "peerfinch-local/1"

// A stopped reviewer may restart with an older connector. A named request
// or answer must wait in the original queue until both releases match.
const namedReviewProtocol = "peerfinch-local-review/" + version

func supportsPrivateTasks(tunnel *tls.Conn) bool {
	version := tunnel.ConnectionState().NegotiatedProtocol
	return version == privateTaskProtocol || version == replyProtocol || version == localCheckProtocol || version == namedReviewProtocol
}

func supportsReplies(tunnel *tls.Conn) bool {
	protocol := tunnel.ConnectionState().NegotiatedProtocol
	return protocol == replyProtocol || protocol == localCheckProtocol || protocol == namedReviewProtocol
}

func messageFeatures(tunnel *tls.Conn) linkFeatures {
	protocol := tunnel.ConnectionState().NegotiatedProtocol
	return linkFeatures{privateTasks: supportsPrivateTasks(tunnel), replies: supportsReplies(tunnel),
		checks: protocol == localCheckProtocol || protocol == namedReviewProtocol, namedReviews: protocol == namedReviewProtocol}
}

func friendRoute(origin, mode string) (routeConfig, error) {
	if origin == "" {
		origin = friendOrigin
	}
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || origin != u.Scheme+"://"+u.Host || u.User != nil {
		return routeConfig{}, errors.New("expected a trusted PeerFinch connection origin")
	}
	loop := u.Hostname() == "127.0.0.1"
	if u.Scheme != "https" && !(loop && u.Scheme == "http") {
		return routeConfig{}, errors.New("HTTPS required")
	}
	if mode == "" {
		mode = "auto"
	}
	if mode != "auto" && mode != "relay" && mode != "direct" {
		return routeConfig{}, errors.New("expected auto, direct or relay")
	}
	return routeConfig{origin: origin, mode: mode, local: loop, friends: true}, nil
}

// The outer WebSocket ends at the coordinator. The inner TLS session is
// exclusively between the two card owners, including when exchanging SDP.
// Public CAs cannot authenticate a friend's key. Use a pinned trust root.
func friendTLSConfig(p *Profile, friend Card, leader bool) (*tls.Config, error) {
	return peerTLSConfig(p, friend, leader, false)
}

func peerTLSConfig(p *Profile, friend Card, leader, local bool) (*tls.Config, error) {
	protocols := []string{replyProtocol, privateTaskProtocol, friendProtocol}
	if local {
		protocols = append([]string{namedReviewProtocol, localCheckProtocol}, protocols...)
	}
	return pinnedPeerTLSConfig(p, friend, leader, protocols)
}

// Both general and scoped local connections use exactly the same pinned TLS checks.
func pinnedPeerTLSConfig(p *Profile, friend Card, leader bool, protocols []string) (*tls.Config, error) {
	if friend.Key.Equal(p.card().Key) || len(friend.Key) != ed25519.PublicKeySize {
		return nil, errProtocol
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: now.Add(-24 * time.Hour), NotAfter: now.Add(48 * time.Hour),
		DNSNames: []string{pairDomain}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, p.card().Key, p.self.Key)
	if err != nil {
		return nil, err
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13, SessionTicketsDisabled: true, NextProtos: protocols,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: p.self.Key}},
		VerifyConnection: func(cs tls.ConnectionState) error {
			if !slices.Contains(protocols, cs.NegotiatedProtocol) || len(cs.PeerCertificates) != 1 {
				return errProtocol
			}
			leaf := cs.PeerCertificates[0]
			key, ok := leaf.PublicKey.(ed25519.PublicKey)
			if !ok || !friend.Key.Equal(key) || leaf.IsCA {
				return errors.New("peer does not match pinned contact")
			}
			if err := leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature); err != nil {
				return err
			}
			roots := x509.NewCertPool()
			roots.AddCert(leaf)
			usage := x509.ExtKeyUsageClientAuth
			if leader {
				usage = x509.ExtKeyUsageServerAuth
			}
			_, err := leaf.Verify(x509.VerifyOptions{DNSName: pairDomain, Roots: roots, KeyUsages: []x509.ExtKeyUsage{usage}})
			return err
		},
	}
	if leader {
		// Replace the default public PKI check with the mandatory card verification above.
		cfg.InsecureSkipVerify = true
	} else {
		cfg.ClientAuth = tls.RequireAnyClientCert
	}
	return cfg, nil
}

func friendTLS(ctx context.Context, conn net.Conn, p *Profile, friend Card, leader bool) (*tls.Conn, error) {
	return peerTLS(ctx, conn, p, friend, leader, false)
}

func peerTLS(ctx context.Context, conn net.Conn, p *Profile, friend Card, leader, local bool) (*tls.Conn, error) {
	cfg, err := peerTLSConfig(p, friend, leader, local)
	if err != nil {
		return nil, err
	}
	return handshakePeerTLS(ctx, conn, cfg, leader)
}

func handshakePeerTLS(ctx context.Context, conn net.Conn, cfg *tls.Config, leader bool) (*tls.Conn, error) {
	var tunnel *tls.Conn
	if leader {
		tunnel = tls.Client(conn, cfg)
	} else {
		tunnel = tls.Server(conn, cfg)
	}
	if err := tunnel.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	return tunnel, nil
}

// TLS is a byte stream. Bound each packet before allocating or decoding it.
func putPacket(conn io.Writer, b []byte) error {
	if len(b) == 0 || len(b) > 32768 {
		return errProtocol
	}
	data := make([]byte, 2+len(b))
	binary.BigEndian.PutUint16(data, uint16(len(b)))
	copy(data[2:], b)
	n, err := conn.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}
func getPacket(conn io.Reader) ([]byte, error) {
	var header [2]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint16(header[:])
	if size == 0 || size > 32768 {
		return nil, errProtocol
	}
	data := make([]byte, size)
	_, err := io.ReadFull(conn, data)
	return data, err
}
func putJSON(conn io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return putPacket(conn, data)
}
func readPacketJSON(conn io.Reader, out any) error {
	b, err := getPacket(conn)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
func exchange(conn io.ReadWriter, leader bool, mine, other any) error {
	if leader {
		if err := putJSON(conn, mine); err != nil {
			return err
		}
		return readPacketJSON(conn, other)
	}
	if err := readPacketJSON(conn, other); err != nil {
		return err
	}
	return putJSON(conn, mine)
}

type onlineHello struct {
	Protocol    string `json:"protocol"`
	Room        string `json:"room"`
	Nonce       string `json:"nonce"`
	Mode        string `json:"mode"`
	Relay       bool   `json:"relay"`
	Packs       bool   `json:"packs,omitempty"`
	Names       bool   `json:"names,omitempty"`
	SignedNames bool   `json:"signed_names,omitempty"`
}

func chooseRoute(a, b onlineHello) (direct, relay bool) {
	if a.Nonce != b.Nonce || a.Room != b.Room || a.Protocol != friendProtocol || a.Protocol != b.Protocol {
		return
	}
	valid := func(mode string) bool { return mode == "direct" || mode == "auto" || mode == "relay" }
	if !valid(a.Mode) || !valid(b.Mode) {
		return
	}
	return a.Mode != "relay" && b.Mode != "relay", a.Mode != "direct" && b.Mode != "direct" && a.Relay && b.Relay
}

// Exchange a signed data-channel description in each direction. The two
// clients explicitly agree on the result, so asymmetric timeouts fall back
// together. Invalid signatures or authentication failures always abort.
func tryDirect(ctx context.Context, tunnel io.ReadWriter, p *Profile, c Contact, r routeConfig, nonce string, leader bool) (*endpoint, error) {
	var servers []webrtc.ICEServer
	if !r.local {
		servers = []webrtc.ICEServer{{URLs: []string{"stun:stun.cloudflare.com:3478"}}}
	}
	e, err := newEndpoint(ctx, p, c, routeConfig{mode: "direct", local: r.local, friends: true}, servers)
	keep := false
	defer func() {
		if e != nil && !keep {
			e.close()
		}
	}()
	// A machine without UDP may still use the TLS path.
	active := err == nil
	describe := func() error {
		var s signal
		if active {
			gather, cancel := context.WithTimeout(ctx, 2200*time.Millisecond)
			defer cancel()
			d, err := e.gatherSignal(gather, nonce, true)
			if err == nil {
				s = d
			} else {
				active = false
			}
		}
		if !active {
			s = signal{Type: "unavailable"}
		}
		return putJSON(tunnel, s)
	}
	accept := func() error {
		var s signal
		if err := readPacketJSON(tunnel, &s); err != nil {
			return err
		}
		if s.Type == "unavailable" && s.Proof == "" && s.SDP == "" {
			active = false
			return nil
		}
		if !active {
			if !leader {
				room, _ := pairID(p.card(), c.Card)
				return s.verify(c.Card, room, nonce, "offer")
			}
			return errProtocol
		}
		return e.remoteSignal(s, nonce)
	}
	if leader {
		if err = describe(); err != nil {
			return nil, err
		}
		if err = accept(); err != nil {
			return nil, err
		}
	} else {
		if err = accept(); err != nil {
			return nil, err
		}
		if err = describe(); err != nil {
			return nil, err
		}
	}
	if active {
		select {
		case <-e.open:
		case <-e.done:
			active = false
		case <-time.After(4500 * time.Millisecond):
			active = false
		}
	}
	var remote bool
	if err = exchange(tunnel, leader, active, &remote); err != nil {
		return nil, err
	}
	if active && remote {
		keep = true
		return e, nil
	}
	return nil, nil
}

func onlineLink(ctx context.Context, p *Profile, c Contact, r routeConfig, client *http.Client) error {
	room, leader := pairID(p.card(), c.Card)
	role := "b"
	if leader {
		role = "a"
	}
	hdr := http.Header{"Origin": {r.origin}, "X-Peerfinch": {"1"}, "X-Peerfinch-Pair": {room}, "X-Peerfinch-Role": {role}}
	dial, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ws, resp, err := websocket.Dial(dial, "ws"+strings.TrimPrefix(r.origin, "http")+"/v1/link", &websocket.DialOptions{HTTPHeader: hdr, HTTPClient: client})
	if err != nil {
		if resp != nil {
			return fmt.Errorf("coordination unavailable (%d)", resp.StatusCode)
		}
		return errors.New("coordination unavailable")
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1024)
	var ready struct {
		Type, Nonce string
		Relay       bool
	}
	wait, done := context.WithTimeout(ctx, 14*time.Minute)
	defer done()
	if err = wsjson.Read(wait, ws, &ready); err != nil {
		return errors.New("friend not connected")
	}
	if ready.Type != "paired" || len(ready.Nonce) != 36 || strings.ContainsAny(ready.Nonce, "\n\r") {
		return errProtocol
	}
	phase, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	tunnelCtx, shutdown := context.WithCancel(ctx)
	defer shutdown()
	network := websocket.NetConn(tunnelCtx, ws, websocket.MessageBinary)
	ws.SetReadLimit(64 << 10)
	if err = network.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return err
	}
	tunnel, err := friendTLS(phase, network, p, c.Card, leader)
	if err != nil {
		return errors.New("friend authentication failed")
	}
	mine := onlineHello{Protocol: friendProtocol, Room: room, Nonce: ready.Nonce, Mode: r.mode,
		Relay: ready.Relay, Packs: r.mode != "direct" && ready.Relay, Names: true, SignedNames: true}
	var other onlineHello
	if err = exchange(tunnel, leader, mine, &other); err != nil {
		return err
	}
	direct, relay := chooseRoute(mine, other)
	features := messageFeatures(tunnel)
	features.packs = mine.Packs && other.Packs
	features.names = mine.Names && other.Names
	features.signedNames = mine.SignedNames && other.SignedNames
	if direct {
		e, err := tryDirect(ctx, tunnel, p, c, r, ready.Nonce, leader)
		if err != nil {
			return err
		}
		if e != nil {
			defer e.close()
			e.via = "direct"
			_ = ws.CloseNow()
			shutdown()
			stop()
			p.setConnection(c.Name, "direct")
			defer p.setConnection(c.Name, "")
			e.features = features
			return e.run()
		}
	}
	if !relay {
		return errors.New("no mutually permitted route")
	}
	if err = tunnel.SetDeadline(time.Time{}); err != nil {
		return err
	}
	stop()
	p.setConnection(c.Name, "relay")
	defer p.setConnection(c.Name, "")
	return runFramed(ctx, tunnel, p, c, "relay", features)
}
