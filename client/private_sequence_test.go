package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPrivateSequenceDeliveryAndReplacement(t *testing.T) {
	pair := handoffAuditStart(t)
	w, a := pair.worker, pair.leader
	must(t, a.policy("lin", Both))
	x, y := handoffAuditLink(t, pair, false)
	defer x.close()
	defer y.close()
	progress := PrivateTaskInput{Op: "progress", TaskID: pair.task, Text: "Checked the first half.", RequestID: randomID()}
	original := privateSendTest(t, w.Profile, "wang", progress)
	pid := original.Deliveries[0].ID
	deliver(t, x)
	// A pending progress message and an ordinary file require independent
	// decisions. Receiving the file must not release the next task step.
	d, c := handoffAuditInputs(t, pair)
	deliver(t, x)
	must(t, a.decide(c.DeliveryID, "approve"))
	for range 3 {
		deliver(t, x)
	}
	handoffAuditFile(t, handoffAuditRequire(t, w, "wang", d), c.DeliveryID, "delivered")
	status := privateStatusTest(t, w.Profile, "wang", pair.task)
	if status.PendingUpdate == nil || status.PendingUpdate.ID != pid || status.PendingUpdate.State != "awaiting_peer" || status.NextAction != "check_previous_delivery" {
		t.Fatal("missing first unconfirmed step", status.PendingUpdate, status.NextAction)
	}
	before := len(names(filepath.Join(w.path, "sent")))
	for _, in := range []PrivateTaskInput{
		{Op: "progress", TaskID: pair.task, Text: "Next update", RequestID: randomID()},
		{Op: "block", TaskID: pair.task, Text: "Missing item."}, c,
	} {
		if _, err := handoffAuditCall(t, w, "wang", in); !errors.Is(err, errTaskUpdateWait) {
			t.Fatal("overtook pending progress", in.Op, err)
		}
	}
	if len(names(filepath.Join(w.path, "sent"))) != before {
		t.Fatal("unexpected post")
	}
	must(t, a.decide(pid, "deny"))
	deliver(t, x)
	status = privateStatusTest(t, w.Profile, "wang", pair.task)
	if status.RetryableID != pid || status.ManualRetry != "progress" || status.Allowed || status.PendingUpdate != nil {
		t.Fatal("unexpected refusal state", status)
	}
	replacement := PrivateTaskInput{Op: "progress", TaskID: pair.task, Text: "Revised update.", RetryOf: pid, Approved: true, RequestID: randomID()}
	for _, change := range []func(*PrivateTaskInput){
		func(in *PrivateTaskInput) { in.RetryOf = ""; in.Approved = false },
		func(in *PrivateTaskInput) { in.RetryOf = randomID() },
		func(in *PrivateTaskInput) { in.Approved = false },
		func(in *PrivateTaskInput) { in.RequestID = "" },
		func(in *PrivateTaskInput) { in.Op = "begin" },
		func(in *PrivateTaskInput) { in.Op = "block" },
	} {
		bad := replacement
		change(&bad)
		if _, err := handoffAuditCall(t, w, "wang", bad); err == nil {
			t.Fatal("replaced a refused update without its approval")
		}
	}
	if len(names(filepath.Join(w.path, "sent"))) != before {
		t.Fatal("unexpected replacement")
	}
	raw, err := json.Marshal(replacement)
	must(t, err)
	var out bytes.Buffer
	ctx, stop := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer stop()
	must(t, w.privateTaskCommand(ctx, []string{"@wang"}, bytes.NewReader(raw), &out))
	var posted privateTaskChange
	must(t, json.Unmarshal(out.Bytes(), &posted))
	if len(posted.Deliveries) != 1 || posted.Deliveries[0].ID == pid {
		t.Fatal("failed to issue a new message")
	}
	fresh := posted.Deliveries[0].ID
	deliver(t, x)
	if _, ok := a.verifiedMail("inbox", fresh); ok {
		t.Fatal("replacement bypassed peer approval")
	}
	if _, err := handoffAuditCall(t, w, "wang", c); !errors.Is(err, errTaskUpdateWait) {
		t.Fatal("overtook replacement", err)
	}
	must(t, a.decide(fresh, "approve"))
	deliver(t, x)
	r := handoffAuditRequire(t, w, "wang", replacement)
	if len(r.Deliveries) != 1 || r.Deliveries[0].ID != fresh || r.Deliveries[0].State != "delivered" {
		t.Fatal("duplicate replacement")
	}
	previous := handoffAuditRequire(t, w, "wang", progress)
	if previous.Deliveries[0].State != "refused" || previous.Deliveries[0].ID != pid {
		t.Fatal("original refusal rewritten")
	}
	if _, ok := a.verifiedMail("inbox", pid); ok {
		t.Fatal("refused original arrived")
	}
	must(t, a.policy("lin", Free))
	handoffAuditRequire(t, w, "wang", c)
	deliver(t, x)
	h := readDeliveryHistory(t, a, "lin", pair.task)
	if h.State != "completed" || h.Result != c.Text || h.Delivery == nil || h.Delivery.ID != c.DeliveryID {
		t.Fatal("the sequence did not recover", h)
	}
}

func TestPrivateSequenceLostReceipt(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		pair := handoffAuditStart(t)
		w, a := pair.worker, pair.leader
		p := PrivateTaskInput{Op: "progress", TaskID: pair.task, RequestID: randomID(), Text: "Proof read."}
		post := privateSendTest(t, w.Profile, "wang", p)
		pid := post.Deliveries[0].ID
		lost, other := handoffAuditLink(t, pair, true)
		deliver(t, lost)
		lost.close()
		other.close()
		before := len(names(filepath.Join(a.path, "inbox")))
		block := PrivateTaskInput{Op: "block", TaskID: pair.task, Text: "Missing item."}
		if _, err := handoffAuditCall(t, w, "wang", block); !errors.Is(err, errTaskUpdateWait) {
			t.Fatal("lost ACK was treated as delivered")
		}
		if cancel {
			must(t, w.cancel(pid))
		}
		s := privateStatusTest(t, w.Profile, "wang", pair.task)
		if s.RetryableID != "" {
			t.Fatal("unconfirmed delivery became replaceable")
		}
		retry := p
		retry.RetryOf, retry.RequestID, retry.Approved = pid, randomID(), true
		if _, err := handoffAuditCall(t, w, "wang", retry); err == nil {
			t.Fatal("replaced a possibly received update")
		}
		if cancel {
			continue
		}
		x, y := handoffAuditLink(t, pair, false)
		deliver(t, x)
		if len(names(filepath.Join(a.path, "inbox"))) != before {
			t.Fatal("duplicate on ACK recovery")
		}
		handoffAuditRequire(t, w, "wang", block)
		deliver(t, x)
		x.close()
		y.close()
	}
}

func TestPrivateSequenceChecksAllPriorUpdates(t *testing.T) {
	pair := handoffAuditStart(t)
	w := pair.worker
	in := PrivateTaskInput{Op: "progress", TaskID: pair.task, RequestID: randomID(), Text: "First update."}
	post := privateSendTest(t, w.Profile, "wang", in)
	id := post.Deliveries[0].ID
	lost, other := handoffAuditLink(t, pair, true)
	deliver(t, lost)
	lost.close()
	other.close()
	// Reproduce a legacy owner's pending earlier ACK with a later delivered
	// step. Save the actual pending records rather than inventing a receipt.
	read := func(folder string) []byte { raw, err := os.ReadFile(w.file(folder, id)); must(t, err); return raw }
	sent, outbox := read("sent"), read("outbox")
	x, y := handoffAuditLink(t, pair, false)
	defer x.close()
	defer y.close()
	deliver(t, x)
	second := privateSendTest(t, w.Profile, "wang", PrivateTaskInput{Op: "progress", TaskID: pair.task, Text: "Second update."})
	deliver(t, x)
	must(t, os.WriteFile(w.file("sent", id), sent, 0600))
	must(t, os.WriteFile(w.file("outbox", id), outbox, 0600))
	s := privateStatusTest(t, w.Profile, "wang", pair.task)
	if s.LastUpdate == nil || s.LastUpdate.ID != second.Deliveries[0].ID || s.PendingUpdate == nil || s.PendingUpdate.ID != id || s.PendingUpdate.State != "awaiting_receipt" {
		t.Fatal("lost earlier pending update")
	}
	c := PrivateTaskInput{Op: "complete", TaskID: pair.task, RequestID: randomID(), Text: "Done.", Evidence: "Checked both steps."}
	if _, err := handoffAuditCall(t, w, "wang", c); !errors.Is(err, errTaskUpdateWait) {
		t.Fatal("skipped earlier unconfirmed message", err)
	}
	deliver(t, x)
	handoffAuditRequire(t, w, "wang", c)
	deliver(t, x)
}
