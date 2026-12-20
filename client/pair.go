package main

// Manual LAN diagnostic. It does not use a standing profile, the remote Worker,
// a shell, STUN, TURN, mDNS, a model or a user-supplied file. Only setup and a
// final synchronization flag pass over TLS. Data goes over the normal channel.
import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const pairDomain = "pair.peerfinch.invalid"
const pairFile = "network-test.zip"
const pairReply = "Local test ZIP verified."
const pairNote = "PeerFinch two-device connectivity test."
const pairLifetime = 3 * time.Minute

type pairIPs struct{ local, remote net.IP }

func (p pairIPs) valid() bool {
	return p.local.To4() != nil && p.remote.To4() != nil &&
		((p.local.IsPrivate() && p.remote.IsPrivate()) || (p.local.IsLoopback() && p.remote.IsLoopback()))
}

type adapter struct {
	name    string
	ip      net.IP
	network *net.IPNet
}

func localAdapters() []adapter {
	var out []adapter
	interfaces, _ := net.Interfaces()
	for _, i := range interfaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, addr := range addrs {
			n, ok := addr.(*net.IPNet)
			if !ok || n.IP.To4() == nil || !n.IP.IsPrivate() {
				continue
			}
			ones, bits := n.Mask.Size()
			if bits != 32 || ones < 8 || ones > 30 {
				continue
			}
			out = append(out, adapter{i.Name, n.IP.To4(), n})
		}
	}
	return out
}

type pairInvite struct {
	Host  string `json:"ip"`
	Port  int    `json:"port"`
	Token string `json:"ticket"`
	DER   []byte `json:"certificate"`
}

func (i pairInvite) encode() string {
	data, _ := json.Marshal(i)
	return "pf-lan1." + base64.RawURLEncoding.EncodeToString(data)
}
func parsePairInvite(raw string) (pairInvite, error) {
	var i pairInvite
	if len(raw) > 2048 || !strings.HasPrefix(raw, "pf-lan1.") {
		return i, errProtocol
	}
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, "pf-lan1."))
	if err != nil || json.Unmarshal(data, &i) != nil || !validID.MatchString(i.Token) || i.Port < 1024 || i.Port > 65535 || i.encode() != raw {
		return i, errProtocol
	}
	ip := net.ParseIP(i.Host)
	if ip.To4() == nil || !ip.IsPrivate() || ip.String() != i.Host {
		return i, errProtocol
	}
	if _, err = i.clientTLS(); err != nil {
		return i, errProtocol
	}
	return i, nil
}
func (i pairInvite) clientTLS() (*tls.Config, error) {
	cert, err := x509.ParseCertificate(i.DER)
	if err != nil || cert.IsCA || cert.PublicKeyAlgorithm != x509.Ed25519 || cert.VerifyHostname(pairDomain) != nil || time.Now().After(cert.NotAfter) {
		return nil, errProtocol
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: pairDomain,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) != 1 || !bytes.Equal(cs.PeerCertificates[0].Raw, i.DER) {
				return errProtocol
			}
			return nil
		}}, nil
}
func pairListener(a adapter) (net.Listener, pairInvite, error) {
	var i pairInvite
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, i, err
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-5 * time.Minute), NotAfter: now.Add(pairLifetime),
		DNSNames: []string{pairDomain}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		return nil, i, err
	}
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: a.ip})
	if err != nil {
		return nil, i, err
	}
	if err = ln.SetDeadline(cert.NotAfter); err != nil {
		ln.Close()
		return nil, i, err
	}
	i = pairInvite{a.ip.String(), ln.Addr().(*net.TCPAddr).Port, randomID(), der}
	return tls.NewListener(ln, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}), i, nil
}

func pairJoin(ctx context.Context, i pairInvite, a adapter) (net.Conn, error) {
	cfg, err := i.clientTLS()
	if err != nil {
		return nil, err
	}
	ip := net.ParseIP(i.Host)
	if !a.network.Contains(ip) || !(pairIPs{a.ip, ip}).valid() {
		return nil, errProtocol
	}
	dial := tls.Dialer{Config: cfg, NetDialer: &net.Dialer{Timeout: 12 * time.Second, LocalAddr: &net.TCPAddr{IP: a.ip}}}
	return dial.DialContext(ctx, "tcp4", net.JoinHostPort(i.Host, strconv.Itoa(i.Port)))
}

func pairZIP() ([]byte, error) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.CreateHeader(&zip.FileHeader{Name: "synthetic.bin", Method: zip.Store})
	if err != nil {
		return nil, err
	}
	data := make([]byte, 128<<10)
	for i := range data {
		data[i] = byte((i*13 + i/257) % 251)
	}
	if _, err = f.Write(data); err != nil {
		return nil, err
	}
	if err = w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

type pairHello struct{ Ticket, Public string }

func pairRun(parent context.Context, conn net.Conn, host bool, token string, out io.Writer) error {
	defer conn.Close()
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	ips := pairIPs{conn.LocalAddr().(*net.TCPAddr).IP, conn.RemoteAddr().(*net.TCPAddr).IP}
	if !ips.valid() || !validID.MatchString(token) {
		return errProtocol
	}
	me, other := "lin", "wang"
	if !host {
		me, other = other, me
	}
	temp, err := os.MkdirTemp("", "peerfinch-lan-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	p, err := initProfile(temp, me)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(conn)
	dec := json.NewDecoder(io.LimitReader(conn, 64<<10))
	dec.DisallowUnknownFields()
	var hello pairHello
	if host {
		if err = dec.Decode(&hello); err != nil || hello.Ticket != token {
			return errProtocol
		}
		if err = enc.Encode(pairHello{Public: p.card().encode()}); err != nil {
			return err
		}
	} else {
		if err = enc.Encode(pairHello{token, p.card().encode()}); err != nil {
			return err
		}
		if err = dec.Decode(&hello); err != nil || hello.Ticket != "" {
			return errProtocol
		}
	}
	c, err := decodeCard(hello.Public)
	if err != nil || c.Name != other {
		return errProtocol
	}
	if err = p.add(c); err != nil {
		return err
	}
	peer, err := p.get(other)
	if err != nil {
		return err
	}
	link, err := newEndpoint(ctx, p, peer, routeConfig{mode: "direct", testPair: &ips}, nil)
	if err != nil {
		return err
	}
	defer link.close()
	fmt.Fprintln(out, "1/3  Paired. Setting up the direct WebRTC channel.")
	for _, send := range []bool{link.first, !link.first} {
		if send {
			sig, err := link.localSignal(ctx, token)
			if err != nil {
				return err
			}
			if err = enc.Encode(sig); err != nil {
				return err
			}
		} else {
			var sig signal
			if err = dec.Decode(&sig); err != nil {
				return err
			}
			if err = link.remoteSignal(sig, token); err != nil {
				return err
			}
		}
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = link.run(); cancel() }()
	defer func() { link.close(); <-done }()
	f, err := pairZIP()
	if err != nil {
		return err
	}
	if err = pairTransfer(ctx, p, host, f); err != nil {
		return err
	}
	fmt.Fprintln(out, "2/3  ZIP verified byte for byte. Reply and receipt confirmed.")
	// Both endpoints must see their own final receipt before closing WebRTC.
	if err = enc.Encode("complete"); err != nil {
		return err
	}
	var sync string
	if err = dec.Decode(&sync); err != nil || sync != "complete" {
		return errProtocol
	}
	fmt.Fprintf(out, "3/3  PASS   %s/%s   LAN direct   %d bytes   ZIP + reply\n", runtime.GOOS, runtime.GOARCH, len(f))
	fmt.Fprintln(out, "Temporary test only. No agent or automatic wake was tested.")
	return nil
}
func pairTransfer(ctx context.Context, p *Profile, host bool, data []byte) error {
	client, err := demoClient(ctx, p)
	if err != nil {
		return err
	}
	defer client.Close()
	send := func(s SendInput) error {
		var result SendOutput
		if err := invoke(ctx, client, "send", s, &result); err != nil {
			return err
		}
		_, err := waitFor(ctx, client, result.ID)
		return err
	}
	if host {
		if err = os.WriteFile(filepath.Join(p.path, "share", pairFile), data, 0600); err != nil {
			return err
		}
		if err = send(SendInput{"wang", pairNote, []string{pairFile}}); err != nil {
			return err
		}
	}
	var h History
	for {
		if err = invoke(ctx, client, "inbox", Filter{Limit: 2}, &h); err != nil {
			return err
		}
		if len(h.Messages) > 0 {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(65 * time.Millisecond):
		}
	}
	if len(h.Messages) != 1 {
		return errProtocol
	}
	m := h.Messages[0]
	if host {
		if m.Text != pairReply || len(m.Files) != 0 {
			return errProtocol
		}
		return nil
	}
	if m.Text != pairNote || len(m.Files) != 1 || m.Files[0].Name != pairFile || m.Files[0].SHA256 != hash(data) {
		return errProtocol
	}
	path := filepath.Join(p.path, "verified.bin")
	if err = p.export(m.ID, pairFile, path); err != nil {
		return err
	}
	saved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(saved, data) {
		return errProtocol
	}
	return send(SendInput{To: "lin", Text: pairReply})
}

func line(r *bufio.Scanner) string {
	if !r.Scan() {
		return ""
	}
	return strings.TrimSpace(r.Text())
}
func chooseAdapter(in *bufio.Scanner, out io.Writer, choices []adapter) (adapter, error) {
	if len(choices) == 0 {
		return adapter{}, errors.New("no matching private IPv4 network. Check Wi-Fi, Ethernet and VPN local access")
	}
	if len(choices) == 1 {
		return choices[0], nil
	}
	fmt.Fprintln(out, "Choose the home Wi-Fi or Ethernet adapter. Skip virtual adapters.")
	for i, a := range choices {
		fmt.Fprintf(out, "  %d  %s  %s\n", i+1, a.name, a.ip)
	}
	fmt.Fprint(out, "> ")
	n, err := strconv.Atoi(line(in))
	if err != nil || n < 1 || n > len(choices) {
		return adapter{}, errors.New("no adapter chosen")
	}
	return choices[n-1], nil
}
func pairMenu(ctx context.Context, input io.Reader, out io.Writer, live ...func(context.Context, io.Writer) error) error {
	in := bufio.NewScanner(input)
	in.Buffer(make([]byte, 256), 4096)
	fmt.Fprintf(out, "PeerFinch   %s   %s/%s   private two-device test\n", version, runtime.GOOS, runtime.GOARCH)
	_, codexErr := codexBinary()
	_, claudeErr := exec.LookPath("claude")
	fmt.Fprintf(out, "  Codex CLI found: %t\n  claude on PATH: %t\n", codexErr == nil, claudeErr == nil)
	fmt.Fprintln(out, "Options 1–3 need no model or personal files. Keep your VPN settings as they are.")
	fmt.Fprintln(out, "1  Start on this computer (temporary listener on one private IPv4 address)")
	fmt.Fprintln(out, "2  Join from the second computer using the private invitation")
	fmt.Fprintln(out, "3  Test only this computer without a LAN connection")
	if len(live) > 0 {
		fmt.Fprintln(out, "4  Optional Codex wake test on this computer (two real model turns)")
	}
	fmt.Fprint(out, "> ")
	var conn net.Conn
	var i pairInvite
	var err error
	choice := line(in)
	switch choice {
	case "1":
		a, e := chooseAdapter(in, out, localAdapters())
		if e != nil {
			return e
		}
		ln, ticket, e := pairListener(a)
		if e != nil {
			return errors.New("could not open a temporary private test listener")
		}
		defer ln.Close()
		i = ticket
		stop := context.AfterFunc(ctx, func() { ln.Close() })
		defer stop()
		fmt.Fprintln(out, "Copy the whole line to the other computer privately. Expires in 3 minutes. Do not post it.")
		fmt.Fprintln(out, i.encode())
		conn, err = ln.Accept()
		ln.Close()
		if err != nil {
			return errors.New("pairing expired or stopped. Start a new invitation")
		}
		if !a.network.Contains(conn.RemoteAddr().(*net.TCPAddr).IP) {
			conn.Close()
			return errProtocol
		}
	case "2":
		fmt.Fprintln(out, "Paste the invitation from your own first computer and press Enter.")
		i, err = parsePairInvite(line(in))
		if err != nil {
			return errors.New("invalid or expired local invitation")
		}
		var choices []adapter
		for _, a := range localAdapters() {
			if a.network.Contains(net.ParseIP(i.Host)) && a.ip.String() != i.Host {
				choices = append(choices, a)
			}
		}
		a, e := chooseAdapter(in, out, choices)
		if e != nil {
			return e
		}
		conn, err = pairJoin(ctx, i, a)
		if err != nil {
			return errors.New("local connection failed. Check LAN access and retry with a fresh invitation")
		}
	case "3":
		return demo(ctx, out)
	case "4":
		if len(live) != 1 {
			return errors.New("use the separate device test kit")
		}
		fmt.Fprintln(out, "This starts your signed-in Codex in a temporary directory. It uses model quota.")
		fmt.Fprintln(out, "Two synthetic prompts and the test conversation may stay in your Codex history.")
		if runtime.GOOS == "darwin" {
			fmt.Fprintln(out, "If no proxy is set in this terminal, the test can use your Mac's enabled loopback HTTPS proxy.")
		}
		fmt.Fprint(out, "Type TEST to continue or press Enter to cancel: ")
		if line(in) != "TEST" {
			return errors.New("test cancelled")
		}
		return live[0](ctx, out)
	default:
		return errors.New("test cancelled")
	}
	if err = pairRun(ctx, conn, choice == "1", i.Token, out); err != nil {
		return errors.New("pair did not complete. Check private-network access and local UDP. Keep system protections enabled")
	}
	return nil
}
