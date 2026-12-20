package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestIdentityBinding(t *testing.T) {
	a, b := friends(t)
	x, first := pairID(a.card(), b.card())
	y, second := pairID(b.card(), a.card())
	if x != y || first == second {
		t.Fatal("match inconsistency")
	}
	nonce := randomID()
	msg := signal{Type: "offer", SDP: "test description"}
	msg.Proof = base64.RawURLEncoding.EncodeToString(ed25519.Sign(a.self.Key, msg.payload(x, nonce)))
	must(t, msg.verify(a.card(), y, nonce, "offer"))
	if msg.verify(b.card(), y, nonce, "offer") == nil || msg.verify(a.card(), x, "wrong", "offer") == nil ||
		msg.verify(a.card(), x, nonce, "answer") == nil || msg.verify(a.card(), "wrong", nonce, "offer") == nil {
		t.Fatal("accepted description from another identity, role or connection")
	}
	msg.SDP = "modified"
	if msg.verify(a.card(), x, nonce, "offer") == nil {
		t.Fatal("modified description accepted")
	}
}
func TestOriginAndICEValidation(t *testing.T) {
	for _, bad := range []string{"https://example.com?q=x", "https://example.com/path", "file:///path", "http://localhost.test", "http://test.example", "ws://localhost", "https://user@example.test", "https://example.org/#id"} {
		if _, err := route(bad, "direct", strings.Repeat("a", 32)); err == nil {
			t.Fatalf("accepted origin %s", bad)
		}
	}
	if _, err := route("https://example.org", "auto", ""); err == nil {
		t.Fatal("remote pilot without credentials")
	}
	cfg, err := route("http://127.0.0.1:8787/", "auto", "")
	must(t, err)
	if !cfg.local {
		t.Fatal("incorrect local route")
	}
	a, b := friends(t)
	c, err := a.get(b.self.Name)
	must(t, err)
	if e, err := newEndpoint(t.Context(), a, c, cfg, []webrtc.ICEServer{{URLs: []string{"turn:remote.example:5678"}}}); err == nil {
		e.close()
		t.Fatal("unexpected remote ICE address in loopback mode")
	}
}
func TestLocalMCPDemo(t *testing.T) {
	var out bytes.Buffer
	must(t, demo(t.Context(), &out))
	if !strings.Contains(out.String(), "PASS") {
		t.Fatal("incomplete demo")
	}
}
func TestDuplexTransfer(t *testing.T) {
	if testing.Short() {
		t.Skip("duplex transfer")
	}
	a, b := friends(t)
	want := bytes.Repeat([]byte{1, 2, 3, 4}, MaxFileBytes/4)
	for _, p := range []*Profile{a, b} {
		must(t, os.WriteFile(filepath.Join(p.path, "share", "build.bin"), want, 0600))
	}
	first, err := a.queue("wang", "from A", []string{"build.bin"})
	must(t, err)
	second, err := b.queue("lin", "from B", []string{"build.bin"})
	must(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	x, y, err := loopPair(ctx, a, b)
	must(t, err)
	stopped := make(chan error, 2)
	go func() { stopped <- x.run() }()
	go func() { stopped <- y.run() }()
	defer func() { x.close(); y.close() }()
loop:
	for {
		select {
		case e := <-stopped:
			t.Fatal(e)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
			_, aErr := os.Stat(a.file("outbox", first.Message.ID))
			_, bErr := os.Stat(b.file("outbox", second.Message.ID))
			if os.IsNotExist(aErr) && os.IsNotExist(bErr) {
				break loop
			}
		}
	}
	cancel()
	<-stopped
	<-stopped
	for _, p := range []*Profile{a, b} {
		received := p.log("", 10, true)
		if len(received) != 1 || len(received[0].Files) != 1 || received[0].Files[0].SHA256 != hash(want) {
			t.Fatal("duplex data mismatch")
		}
		if n := len(p.log("", 10, false)); n != 2 {
			t.Fatalf("%d entries, expected 2", n)
		}
	}
}
