package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

const protocol = "peerfinch/1"

type readySignal struct {
	Billing *relayLease        `json:"billing,omitempty"`
	Type    string             `json:"type"`
	Mode    string             `json:"mode"`
	Nonce   string             `json:"nonce"`
	ICE     []webrtc.ICEServer `json:"iceServers"`
}
type signal struct {
	Type  string `json:"type"`
	SDP   string `json:"sdp"`
	Proof string `json:"proof"`
}
type routeConfig struct {
	friends   bool
	origin    string
	mode      string
	pilot     string
	local     bool
	testPair  *pairIPs
	allRoutes bool
}

var cloudICE = regexp.MustCompile(`^(stun:stun|turns?:turn)\.cloudflare\.com:[0-9]{1,5}(\?transport=(udp|tcp))?$`)
var localICE = regexp.MustCompile(`^turn:127\.0\.0\.1:[0-9]{1,5}\?transport=udp$`)

func route(origin, mode, pilot string) (routeConfig, error) {
	if origin == "" {
		origin = "http://127.0.0.1:8787"
	}
	if mode == "" {
		mode = "auto"
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.ForceQuery {
		return routeConfig{}, errors.New("expected a signaling origin only")
	}
	local := u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"
	if u.Scheme != "https" && !(local && u.Scheme == "http") {
		return routeConfig{}, errors.New("HTTPS required for remote signaling")
	}
	if !local && len(pilot) < 32 {
		return routeConfig{}, errors.New("missing PEERFINCH_PILOT for remote signaling")
	}
	if mode != "direct" && mode != "relay" && mode != "auto" {
		return routeConfig{}, errors.New("unknown PEERFINCH_ROUTE")
	}
	return routeConfig{origin: u.Scheme + "://" + u.Host, mode: mode, pilot: pilot, local: local}, nil
}
func pairID(a, b Card) (string, bool) {
	left, right := a.encode(), b.encode()
	first := left < right
	if !first {
		left, right = right, left
	}
	return hash([]byte(protocol + "\n" + left + "\n" + right)), first
}
func (s signal) payload(room, nonce string) []byte {
	return []byte(strings.Join([]string{protocol, room, nonce, s.Type, s.SDP}, "\n"))
}
func (s signal) verify(friend Card, room, nonce, expected string) error {
	proof, err := base64.RawURLEncoding.DecodeString(s.Proof)
	if err != nil || s.Type != expected || len(s.SDP) > 24<<10 || !ed25519.Verify(friend.Key, s.payload(room, nonce), proof) {
		return errors.New("contact signature did not match")
	}
	return nil
}

type endpoint struct {
	via     string
	billing *meteredLink
	p       *Profile
	peer    Contact
	room    string
	first   bool
	pc      *webrtc.PeerConnection
	dc      *webrtc.DataChannel
	frames  chan []byte
	open    chan struct{}
	done    <-chan struct{}
	stop    context.CancelFunc
	ctx     context.Context
	gather  *iceGather
}

func newEndpoint(ctx context.Context, p *Profile, c Contact, r routeConfig, iceList []webrtc.ICEServer) (*endpoint, error) {
	settings := webrtc.SettingEngine{}
	settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	settings.SetSCTPMaxReceiveBufferSize(1 << 20)
	if r.testPair != nil {
		// Only the two IPs of the pinned local TLS connection can be used.
		if len(iceList) != 0 || r.mode != "direct" || !r.testPair.valid() {
			return nil, errors.New("invalid test network")
		}
		settings.SetIncludeLoopbackCandidate(r.testPair.local.IsLoopback())
		settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
		settings.SetIPFilter(r.testPair.local.Equal)
		settings.SetRemoteIPFilter(r.testPair.remote.Equal)
	} else if r.local {
		settings.SetIncludeLoopbackCandidate(true)
		settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
		settings.SetIPFilter(net.IP.IsLoopback)
		settings.SetRemoteIPFilter(net.IP.IsLoopback)
	} else if runtime.GOOS == "linux" && r.mode != "relay" {
		settings.SetInterfaceFilter(usableInterface)
	}
	for _, server := range iceList {
		for _, raw := range server.URLs {
			if !(r.local && localICE.MatchString(raw) || !r.local && cloudICE.MatchString(raw)) {
				return nil, errors.New("invalid ICE endpoint")
			}
		}
	}
	if !r.local && !r.allRoutes && r.mode != "direct" {
		iceList = preferredServers(iceList)
	}
	cfg := webrtc.Configuration{ICEServers: iceList}
	if r.mode == "relay" {
		if !hasRelay(iceList) {
			return nil, errors.New("missing TURN server")
		}
		cfg.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	}
	impl := webrtc.NewAPI(webrtc.WithSettingEngine(settings))
	pc, err := impl.NewPeerConnection(cfg)
	if err != nil {
		return nil, err
	}
	id, negotiated := uint16(0), true
	dc, err := pc.CreateDataChannel(protocol, &webrtc.DataChannelInit{ID: &id, Negotiated: &negotiated})
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	room, first := pairID(p.card(), c.Card)
	linked, cancel := context.WithCancel(ctx)
	e := &endpoint{gather: newICEGather(pc, r, iceList), p: p, peer: c, first: first, room: room, pc: pc, dc: dc, frames: make(chan []byte, 32), open: make(chan struct{}), done: linked.Done(), stop: cancel, ctx: linked}
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		switch s {
		case webrtc.PeerConnectionStateDisconnected, webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			cancel()
		}
	})
	dc.OnOpen(func() { close(e.open) })
	dc.OnClose(cancel)
	dc.OnError(func(_ error) { cancel() })
	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		if msg.IsString || len(msg.Data) > 16<<10 {
			cancel()
			return
		}
		select {
		case e.frames <- msg.Data:
		case <-linked.Done():
		}
	})
	return e, nil
}
func (e *endpoint) close() { e.stop(); _ = e.pc.Close() }
func (e *endpoint) localSignal(ctx context.Context, nonce string) (signal, error) {
	return e.gatherSignal(ctx, nonce, false)
}

func (e *endpoint) gatherSignal(ctx context.Context, nonce string, partial bool) (signal, error) {
	var d webrtc.SessionDescription
	var err error
	if e.first {
		d, err = e.pc.CreateOffer(nil)
	} else {
		d, err = e.pc.CreateAnswer(nil)
	}
	if err != nil {
		return signal{}, err
	}
	wait := webrtc.GatheringCompletePromise(e.pc)
	if err = e.pc.SetLocalDescription(d); err != nil {
		return signal{}, err
	}
	// Do not throw away a usable LAN address when a STUN server times out.
	// Only the signed friend negotiation supports this partial result.
	if err = e.gather.wait(ctx, wait); err != nil && !(partial && errors.Is(err, context.DeadlineExceeded) && e.ctx.Err() == nil) {
		return signal{}, err
	}
	local := e.pc.LocalDescription()
	if local == nil || (partial && !strings.Contains(local.SDP, "a=candidate:")) {
		return signal{}, errors.New("no direct candidate")
	}
	s := signal{Type: d.Type.String(), SDP: local.SDP}
	if e.gather != nil && e.gather.mode == "relay" && !strings.Contains(s.SDP, " typ relay") {
		return signal{}, errors.New("no TURN candidate")
	}
	s.Proof = base64.RawURLEncoding.EncodeToString(ed25519.Sign(e.p.self.Key, s.payload(e.room, nonce)))
	return s, nil
}
func (e *endpoint) remoteSignal(s signal, nonce string) error {
	expected := "offer"
	if e.first {
		expected = "answer"
	}
	if err := s.verify(e.peer.Card, e.room, nonce, expected); err != nil {
		return err
	}
	return e.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.NewSDPType(s.Type), SDP: s.SDP})
}
func encodeFrame(f frame) ([]byte, error) {
	if f.Type == "binary" {
		if len(f.Data) == 0 || len(f.Data) > binaryChunk {
			return nil, errProtocol
		}
		return append([]byte{0}, f.Data...), nil
	}
	b, err := json.Marshal(f)
	if err != nil || len(b) > 16<<10 {
		return nil, errProtocol
	}
	return b, nil
}
func (e *endpoint) send(f frame) error {
	b, err := encodeFrame(f)
	if err != nil {
		return err
	}
	return e.dc.Send(b)
}
func (e *endpoint) run() error {
	select {
	case <-e.done:
		return e.ctx.Err()
	case <-time.After(30 * time.Second):
		return errors.New("WebRTC timeout")
	case <-e.open:
	}
	if e.billing != nil {
		selected, err := e.selectedRelay()
		if err != nil {
			return err
		}
		e.billing.relay = selected
		e.pc.SCTP().Transport().ICETransport().OnSelectedCandidatePairChange(func(pair *webrtc.ICECandidatePair) {
			next, err := isRelayPair(pair)
			if err != nil || next != selected {
				e.stop()
			}
		})
		// A route changed between reading the pair and installing the callback.
		if again, err := e.selectedRelay(); err != nil || again != selected {
			return errLease
		}
	}
	stream := transfer{via: e.via, p: e.p, peer: e.peer, send: e.send, billing: e.billing}
	defer stream.close()
	tick := time.NewTicker(750 * time.Millisecond)
	defer tick.Stop()
	if err := stream.offer(); err != nil {
		return err
	}
	// Pump both directions with bounded buffering so simultaneous deliveries
	// cannot block each other.
	var wake <-chan time.Time
	for {
		if stream.hasData() {
			for n := 0; n < 12 && stream.hasData() && e.dc.BufferedAmount() < 256<<10; n++ {
				if err := stream.sendPart(); err != nil {
					return err
				}
			}
			if stream.hasData() && wake == nil {
				wake = time.After(time.Millisecond)
			}
		}
		select {
		case <-e.done:
			return e.ctx.Err()
		case <-wake:
			wake = nil
		case <-tick.C:
			c, err := e.p.get(e.peer.Name)
			if err != nil || c.Policy == Blocked || !c.Key.Equal(e.peer.Key) {
				return errBlocked
			}
			if err = stream.offer(); err != nil {
				return err
			}
		case raw := <-e.frames:
			if err := stream.acceptPacket(raw); err != nil {
				return err
			}
		}
	}
}
func (stream *transfer) acceptPacket(raw []byte) error {
	if len(raw) == 0 || len(raw) > 16<<10 {
		return errProtocol
	}
	if raw[0] == 0 {
		return stream.receiveBinary(raw[1:])
	}
	var f frame
	if json.Unmarshal(raw, &f) != nil {
		return errProtocol
	}
	canonical, _ := json.Marshal(f)
	if !bytes.Equal(canonical, raw) {
		return errProtocol
	}
	return stream.receive(f)
}

func link(ctx context.Context, p *Profile, friend Contact, r routeConfig, client *http.Client) error {
	if r.friends {
		if p.owner != "" {
			a, err := p.members()
			if err != nil {
				return err
			}
			card, local := a.find(friend.Name)
			if local {
				if !card.Key.Equal(friend.Key) {
					return errMembership
				}
				return localLink(ctx, p, friend)
			}
		}
		return onlineLink(ctx, p, friend, r, client)
	}
	room, first := pairID(p.card(), friend.Card)
	role := "receiver"
	if first {
		role = "sender"
	}
	headers := http.Header{"Origin": {r.origin}, "X-Role": {role}, "X-Route": {r.mode}}
	if r.pilot != "" {
		headers.Set("Authorization", "Bearer "+r.pilot)
	}
	var device relayDevice
	if r.mode != "direct" {
		d, err := p.device(r.origin)
		if err == nil {
			device = d
			headers.Set("X-PeerFinch-Device", device.Token)
			headers.Set("X-PeerFinch-Contact", hash(friend.Key))
		} else if !os.IsNotExist(err) && r.mode == "relay" {
			return err
		}
	}
	dial, stopDial := context.WithTimeout(ctx, 10*time.Second)
	defer stopDial()
	ws, resp, err := websocket.Dial(dial, "ws"+strings.TrimPrefix(r.origin, "http")+"/api/match/"+room, &websocket.DialOptions{HTTPHeader: headers, HTTPClient: client})
	if err != nil {
		if resp != nil {
			return fmt.Errorf("match failed, status %d", resp.StatusCode)
		}
		return errors.New("signaling unavailable")
	}
	defer ws.CloseNow()
	ws.SetReadLimit(24 << 10)
	var ready readySignal
	wait, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err = wsjson.Read(wait, ws, &ready); err != nil {
		return errors.New("peer not available")
	}
	if ready.Type != "ready" || ready.Mode != r.mode || len(ready.Nonce) != 36 || strings.Contains(ready.Nonce, "\n") {
		return errProtocol
	}
	e, err := newEndpoint(ctx, p, friend, r, ready.ICE)
	if err != nil {
		return err
	}
	defer e.close()
	if ready.Billing != nil {
		if device.Token == "" || !validID.MatchString(ready.Billing.Lease) || ready.Billing.Rate < 1 || ready.Billing.Rate > 999 {
			return errProtocol
		}
		e.billing = &meteredLink{ctx: e.ctx, client: client, device: device, lease: ready.Billing.Lease, rate: ready.Billing.Rate}
	} else if device.Token != "" && hasRelay(ready.ICE) {
		return errLease
	}
	phase, stop := context.WithTimeout(ctx, 35*time.Second)
	defer stop()
	write := func() error {
		s, err := e.localSignal(phase, ready.Nonce)
		if err != nil {
			return err
		}
		return wsjson.Write(phase, ws, s)
	}
	read := func() error {
		var s signal
		if err := wsjson.Read(phase, ws, &s); err != nil {
			return err
		}
		return e.remoteSignal(s, ready.Nonce)
	}
	if first {
		err = write()
		if err == nil {
			err = read()
		}
	} else {
		err = read()
		if err == nil {
			err = write()
		}
	}
	if err != nil {
		return errors.New("signaling or authentication failed")
	}
	_ = ws.Close(websocket.StatusNormalClosure, "paired")
	return e.run()
}
func (p *Profile) serve(ctx context.Context, r routeConfig) {
	if r.friends {
		p.enableConnections()
		if p.owner != "" {
			clearVersion := p.markVersion()
			defer clearVersion()
			refresh, stop := context.WithCancel(ctx)
			done := make(chan struct{})
			defer func() { stop(); <-done }()
			go func() { defer close(done); maintainCloud(refresh, p.owner) }()
		}
	}
	client := signalingClient(ctx, r.local)
	defer client.CloseIdleConnections()
	live := map[string]context.CancelFunc{}
	identities := map[string]string{}
	var links sync.WaitGroup
	defer func() {
		for _, cancel := range live {
			cancel()
		}
		links.Wait()
	}()
	for {
		enabled := map[string]bool{}
		for _, c := range p.contacts() {
			if c.Policy == Blocked {
				continue
			}
			enabled[c.Name] = true
			if cancel, ok := live[c.Name]; ok {
				if identities[c.Name] == string(c.Key) {
					continue
				}
				cancel()
			}
			identities[c.Name] = string(c.Key)
			sub, stop := context.WithCancel(ctx)
			live[c.Name] = stop
			links.Add(1)
			go func() {
				defer links.Done()
				base, maximum := time.Second, 18*time.Second
				if _, local := p.relation(c.Card); local {
					base = 180 * time.Millisecond
					maximum = 800 * time.Millisecond
				}
				delay := base
				attempt := r
				for sub.Err() == nil {
					start := time.Now()
					err := link(sub, p, c, attempt, client)
					if r.friends && err != nil && sub.Err() == nil {
						p.setConnection(c.Name, "retrying")
					}
					// A restricted network may only permit an alternate TURN port.
					attempt.allRoutes = !attempt.allRoutes
					if time.Since(start) > 15*time.Second {
						delay = base
					}
					select {
					case <-sub.Done():
						return
					case <-time.After(delay):
					}
					delay = min(delay*2, maximum)
				}
			}()
		}
		for name, cancel := range live {
			if !enabled[name] {
				cancel()
				delete(live, name)
				delete(identities, name)
				if r.friends {
					p.setConnection(name, "")
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(650 * time.Millisecond):
		}
	}
}
