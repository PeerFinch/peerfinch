package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnlyFileBytesCount(t *testing.T) {
	a, b := friends(t)
	if originalBytes(Message{}) != 0 {
		t.Fatal("charged text")
	}
	if deliveryRef(a.card().Key, b.card().Key, "same") == deliveryRef(b.card().Key, a.card().Key, "same") {
		t.Fatal("direction")
	}
	x, y := pipe(t, a, b, false)
	x.jobs = &packJobs{supported: true}
	y.jobs = &packJobs{supported: true}
	must(t, os.WriteFile(filepath.Join(a.path, "share", "release"), []byte("free"), 0600))
	m, err := a.queue("wang", "delivery", []string{"release"})
	must(t, err)
	if originalBytes(m.Message) != 4 {
		t.Fatal("envelope added to total")
	}
	deliver(t, x)
	if x.jobs.sending || y.jobs.receiving || a.log("", 1, false)[0].State != "delivered" {
		t.Fatal("unapproved metered route")
	}
}

func TestPackPipe(t *testing.T) {
	for _, streamed := range []bool{true, false} {
		t.Run(fmt.Sprint(streamed), func(t *testing.T) {
			a, b := friends(t)
			setSpace(t, a, 1)
			setSpace(t, b, 1)
			var e Entry
			var file []byte
			if streamed {
				e, file = queueStream(t, a)
			} else {
				file = bytes.Repeat([]byte("payload"), 220000)
				must(t, os.WriteFile(filepath.Join(a.path, "share", "a"), file, 0600))
				var err error
				e, err = a.queue("wang", "hello", []string{"a"})
				must(t, err)
			}
			x, y := pipe(t, a, b, false)
			id := randomID()
			ref := deliveryRef(a.card().Key, b.card().Key, e.Message.ID)
			receipts := make(chan int, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/billing/received" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
					t.Error("receiver credentials disclosed")
				}
				var signed struct {
					ID, Ref   string
					Bytes     int64
					Signature []byte
				}
				raw, _ := io.ReadAll(r.Body)
				if json.Unmarshal(raw, &signed) != nil || signed.ID != id || signed.Ref != ref || signed.Bytes != originalBytes(e.Message) || !ed25519.Verify(b.card().Key, []byte(fmt.Sprintf("PeerFinch prepaid receipt v1\n%s\n%s\n%d", id, ref, signed.Bytes)), signed.Signature) {
					t.Error("invalid receipt")
				}
				if strings.Contains(string(raw), e.Message.ID) || strings.Contains(string(raw), e.Digest) {
					t.Error("message metadata disclosed")
				}
				if _, err := os.Stat(b.file("inbox", e.Message.ID)); err != nil {
					t.Error("receipt before save")
				}
				receipts <- 1
				fmt.Fprint(w, `{"state":"used"}`)
			}))
			defer server.Close()
			t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", server.URL)
			x.hold = e.Message
			x.body, _ = json.Marshal(e.Message)
			x.outgoing = frame{Type: "ready", ID: e.Message.ID, Digest: e.Digest}
			y.incoming = x.outgoing.as("offer")
			x.packID, y.packID = id, id
			x.via, y.via = "prepaid", "prepaid"
			c, d := net.Pipe()
			defer c.Close()
			defer d.Close()
			done := make(chan error, 1)
			go func() { defer d.Close(); _, _, err := y.pipe(d, false); done <- err }()
			finished, retry, err := x.pipe(c, true)
			must(t, err)
			must(t, <-done)
			if !finished || retry || len(receipts) != 1 || a.log("", 1, false)[0].State != "delivered" {
				t.Fatal("missing delivery")
			}
			path := filepath.Join(t.TempDir(), "out")
			must(t, b.export(e.Message.ID, "a", path))
			got, err := os.ReadFile(path)
			must(t, err)
			if !bytes.Equal(got, file) {
				t.Fatal("file mismatch")
			}
		})
	}
}

func TestNoCrossOriginReceipt(t *testing.T) {
	for _, url := range []string{"https://example.org", "http://localhost:42/suffix", "https://peerfinch.com@evil.org"} {
		t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", url)
		if _, err := cloudOrigin(); err == nil {
			t.Fatal("untrusted origin")
		}
	}
}
