package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pion/webrtc/v4"
)

func TestOwnerPermitStaysPrivateAndOriginBound(t *testing.T) {
	a, _ := friends(t)
	private := filepath.Join(t.TempDir(), "owner-access-temp.txt")
	const origin = "https://example.invalid"
	k := hash([]byte(randomID()))
	permit := map[string]string{"origin": origin, "key": k}
	must(t, writeJSON(private, permit))
	got, e := a.ownerKey(private, origin)
	must(t, e)
	if got != k {
		t.Fatal("bad result")
	}
	if _, e = a.ownerKey(private, "https://other.invalid"); e == nil {
		t.Fatal("swapped origin")
	}
	inside := filepath.Join(a.path, "share", "access.txt")
	must(t, writeJSON(inside, permit))
	if _, e = a.ownerKey(inside, origin); e == nil {
		t.Fatal("owner file in share accepted")
	}
	if runtime.GOOS != "windows" {
		alias := filepath.Join(t.TempDir(), "alias")
		must(t, os.Symlink(filepath.Dir(inside), alias))
		if _, e = a.ownerKey(filepath.Join(alias, filepath.Base(inside)), origin); e == nil {
			t.Fatal("symlink to exposed access")
		}
		must(t, os.Chmod(private, 0644))
		if _, e = a.ownerKey(private, origin); e == nil {
			t.Fatal("readable owner file accepted")
		}
	}
}

func TestNoRedirectOrAccessKeyExposure(t *testing.T) {
	var hit atomic.Bool
	trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit.Store(true)
		w.Write([]byte("{}"))
	}))
	defer trap.Close()
	start := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, trap.URL, http.StatusTemporaryRedirect)
	}))
	defer start.Close()
	ctx := context.Background()
	client := signalingClient(ctx, true)
	defer client.CloseIdleConnections()
	if _, err := billingCall(ctx, client, start.URL, hash(nil), "owner/status", struct{}{}); err == nil || hit.Load() {
		t.Fatal("owner authorization followed a redirect")
	}
}

func TestUsageMetadataBoundToDirectionAndMessage(t *testing.T) {
	a, b := friends(t)
	x, y := pipe(t, a, b, false)
	const file = "private-file-name.zip"
	must(t, os.WriteFile(filepath.Join(a.path, "share", file), []byte("Do not route this through the ledger"), 0600))
	item, err := a.queue("wang", "private body", []string{file})
	must(t, err)
	client := signalingClient(context.Background(), true)
	defer client.CloseIdleConnections()
	ta, tb := hash([]byte(randomID())), hash([]byte(randomID()))
	lease := randomID()
	var holds, receipts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var data map[string]any
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || json.Unmarshal(raw, &data) != nil || len(data) != 3 ||
			data["ref"] != hash([]byte(strings.Join([]string{"peerfinch/usage/v1", hash(a.card().Key), hash(b.card().Key), item.Message.ID}, "\n"))) ||
			data["lease"] != lease || data["bytes"] != float64(originalBytes(item.Message)) {
			t.Error("unexpected metadata")
		}
		for _, word := range []string{"private", file, "Do not route", item.Message.ID, item.Digest, "wang", "lin"} {
			if bytes.Contains(raw, []byte(word)) {
				t.Error("content or names exposed")
			}
		}
		auth := r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/api/billing/device/reserve":
			if auth != "Bearer "+ta {
				t.Error("wrong sender")
			}
			holds.Add(1)
			_, _ = io.WriteString(w, `{"state":"reserved","rate":38}`)
		case "/api/billing/device/received":
			if auth != "Bearer "+tb {
				t.Error("wrong recipient")
			}
			if _, e := os.Stat(b.file("inbox", item.Message.ID)); e != nil {
				t.Error("acknowledged before storage")
			}
			receipts.Add(1)
			_, _ = io.WriteString(w, `{"state":"confirmed"}`)
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	link := func(token string) *meteredLink {
		return &meteredLink{ctx: context.Background(), client: client, device: relayDevice{server.URL, token}, lease: lease, rate: 38, relay: true}
	}
	x.billing = link(ta)
	y.billing = link(tb)
	deliver(t, x)
	if holds.Load() != 1 || receipts.Load() != 1 {
		t.Fatal("missing hold or confirmation")
	}
	if !a.log("", 1, false)[0].RelayApproved || !b.log("", 1, true)[0].RelayApproved {
		t.Fatal("missing delivery flag")
	}
	_, err = a.queue("wang", "only text", nil)
	must(t, err)
	deliver(t, x)
	x.billing.relay = false
	y.billing.relay = false
	_, err = a.queue("wang", "direct", []string{file})
	must(t, err)
	deliver(t, x)
	if holds.Load() != 1 || receipts.Load() != 1 {
		t.Fatal("direct or text was metered")
	}
}

func TestDeclinedBudgetDoesNotSendEnvelope(t *testing.T) {
	a, b := friends(t)
	x, _ := pipe(t, a, b, false)
	must(t, os.WriteFile(filepath.Join(a.path, "share", "build"), []byte("owner only"), 0600))
	_, err := a.queue("wang", "not authorized", []string{"build"})
	must(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(403)
		io.WriteString(w, `{"error":"budget_exceeded"}`)
	}))
	defer server.Close()
	client := signalingClient(context.Background(), true)
	x.billing = &meteredLink{ctx: context.Background(), client: client, device: relayDevice{server.URL, hash(nil)}, lease: randomID(), rate: 38, relay: true}
	deliver(t, x)
	if x.hasData() || len(b.log("", 1, true)) != 0 || a.log("", 1, false)[0].State != "awaiting_budget" {
		t.Fatal("sent without budget")
	}
	if _, err := billingCall(context.Background(), client, server.URL, hash(nil), "device/reserve", nil); !errors.Is(err, errNoBudget) {
		t.Fatal(err)
	}
}

func TestSelectedPairAccountsForBothSides(t *testing.T) {
	if _, err := isRelayPair(nil); err == nil {
		t.Fatal("missing route")
	}
	for _, local := range []webrtc.ICECandidateType{webrtc.ICECandidateTypeHost, webrtc.ICECandidateTypeSrflx, webrtc.ICECandidateTypeRelay} {
		for _, remote := range []webrtc.ICECandidateType{webrtc.ICECandidateTypeHost, webrtc.ICECandidateTypeRelay} {
			value, err := isRelayPair(&webrtc.ICECandidatePair{Local: &webrtc.ICECandidate{Typ: local}, Remote: &webrtc.ICECandidate{Typ: remote}})
			must(t, err)
			if value != (local == webrtc.ICECandidateTypeRelay || remote == webrtc.ICECandidateTypeRelay) {
				t.Fatal("wrong payer route")
			}
		}
	}
}
