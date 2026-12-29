package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRouteResetAfterAbruptExit(t *testing.T) {
	useHome(t)
	p := newOwned(t, "sender")
	other, err := namedProfile("sender")
	must(t, err)
	lock, err := p.endpointLock()
	must(t, err)
	defer lock.Close()
	// The old process exited without its deferred cleanup. No fresh
	// connection has been established by the new owner of the endpoint.
	path := filepath.Join(p.path, ".routes.json")
	must(t, writeJSON(path, map[string]string{"editor": "relay", "reviewer": "direct", "third": "local"}))
	p.enableConnections()
	for _, name := range []string{"editor", "reviewer", "third"} {
		if got := other.connection(name); got != "waiting" {
			t.Fatalf("stale route for %s survived restart: %s", name, got)
		}
	}
	p.setConnection("editor", "relay")
	p.enableConnections()
	if other.connection("editor") != "relay" || other.connection("third") != "waiting" {
		t.Fatal("new endpoint lost its route or reported an old contact as connected")
	}
}

func TestPendingDeliveryRestartAndLostReceipt(t *testing.T) {
	a, b := friends(t)
	must(t, os.WriteFile(filepath.Join(a.path, "share", "report.txt"), []byte("private fixture"), 0600))
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	var receipt SendOutput
	must(t, invoke(t.Context(), client, "send", SendInput{To: "wang", Text: "private fixture", Files: []string{"report.txt"}}, &receipt))
	id := receipt.ID
	check := func(hint *PendingDelivery, running bool, action string) {
		t.Helper()
		if hint == nil || hint.SenderEndpointRunning == nil || *hint.SenderEndpointRunning != running || hint.NextAction != action {
			t.Fatalf("bad sender hint: %+v", hint)
		}
		if !strings.Contains(hint.Notice, "online at the same time") || !strings.Contains(hint.Notice, "Do not resend") {
			t.Fatal("missing recovery guidance", hint.Notice)
		}
		for _, s := range []string{id, a.path, "private fixture", "report.txt", "wang", "recipient is offline"} {
			if strings.Contains(hint.Notice, s) {
				t.Fatal("hint disclosed mail, a local path or unverified peer status")
			}
		}
	}
	if receipt.State != "queued" {
		t.Fatal("unexpected state", receipt.State)
	}
	check(receipt.PendingDelivery, false, "start_sender")
	before, err := os.ReadFile(a.file("sent", id))
	must(t, err)
	for _, args := range []map[string]any{{"peer": "wang"}, {"peer": "wang", "sent_id": id}, {"peer": "wang", "sent_files": true}} {
		var h History
		must(t, invoke(t.Context(), client, "history", args, &h))
		if len(h.Messages) != 1 || h.Messages[0].ID != id {
			t.Fatal("incorrect history")
		}
		check(h.Messages[0].PendingDelivery, false, "start_sender")
	}
	if _, err = os.Lstat(filepath.Join(a.path, endpointLockFile)); !os.IsNotExist(err) {
		t.Fatal("history created an endpoint lock")
	}
	lock, err := a.endpointLock()
	must(t, err)
	reopened, err := openProfile(a.path)
	must(t, err)
	h, err := reopened.sentFiles("wang")
	must(t, err)
	check(h.Messages[0].PendingDelivery, true, "keep_both_online")
	after, err := os.ReadFile(a.file("sent", id))
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("the hint changed the original record")
	}
	x, _ := pipe(t, a, b, true)
	deliver(t, x)
	must(t, lock.Close())
	h, err = reopened.sentHistory("wang", id)
	must(t, err)
	v := h.Messages[0]
	check(v.PendingDelivery, false, "start_sender")
	if v.State != "awaiting_receipt" || !strings.Contains(v.PendingDelivery.Notice, "may already have saved") {
		t.Fatal("an ambiguous receipt was called a failed delivery")
	}
	x, _ = pipe(t, reopened, b, false)
	deliver(t, x)
	h, err = reopened.sentHistory("wang", id)
	must(t, err)
	incoming := b.log("lin", 20, true)
	if h.Messages[0].State != "delivered" || len(incoming) != 1 || incoming[0].ID != id {
		t.Fatal("receipt recovery lost or duplicated the file")
	}
	for _, m := range []View{h.Messages[0], incoming[0]} {
		data, err := json.Marshal(m)
		must(t, err)
		if bytes.Contains(data, []byte("pending_delivery")) {
			t.Fatal("pending hint survived delivery or reached recipient")
		}
	}
}

func TestPendingDeliveryScope(t *testing.T) {
	a, _ := friends(t)
	e, err := a.queue("wang", "private fixture", nil)
	must(t, err)
	for _, s := range []string{"awaiting_owner", "awaiting_peer", "awaiting_peer_upgrade", "awaiting_storage", "awaiting_top_up", "refused", "cancelled", "expired", "delivered", "received"} {
		row := e
		row.State = s
		if a.sendOutput(row).PendingDelivery != nil || a.localNames().view(a, row).PendingDelivery != nil {
			t.Fatal("overrode more specific state", s)
		}
	}
	group := e
	group.Message.Text = groupPrefix + "private group post"
	if a.pendingDelivery(group) != nil {
		t.Fatal("direct recovery suggested for group or task")
	}
	must(t, os.Mkdir(filepath.Join(a.path, endpointLockFile), 0700))
	hint := a.pendingDelivery(e)
	if hint == nil || hint.NextAction != "check_sender" || hint.SenderEndpointRunning != nil {
		t.Fatal("claimed to know the state of an unavailable sender lock")
	}
	must(t, a.policy("wang", Blocked))
	if a.pendingDelivery(e) != nil {
		t.Fatal("suggested resuming a blocked delivery")
	}
}
