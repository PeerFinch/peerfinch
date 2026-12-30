package main

import (
	"testing"
)

func TestPrivateSequenceRetryIdentity(t *testing.T) {
	pair := handoffAuditStart(t)
	w, a := pair.worker, pair.leader
	x, y := handoffAuditLink(t, pair, false)
	defer x.close()
	defer y.close()
	prior := PrivateTaskInput{Op: "progress", TaskID: pair.task, RequestID: randomID(), Text: "File review in progress."}
	privateSendTest(t, w.Profile, "wang", prior)
	deliver(t, x)
	must(t, a.policy("lin", Both))
	denied := prior
	denied.RequestID = randomID()
	rejected := privateSendTest(t, w.Profile, "wang", denied)
	id := rejected.Deliveries[0].ID
	deliver(t, x)
	must(t, a.decide(id, "deny"))
	deliver(t, x)
	replacement := prior
	replacement.RetryOf, replacement.Approved = id, true
	r, err := handoffAuditCall(t, w, "wang", replacement)
	if err == nil {
		t.Fatalf("another progress post was returned as a successful replacement: %s", r.Deliveries[0].State)
	}
	replacement.RequestID = denied.RequestID
	if _, err := handoffAuditCall(t, w, "wang", replacement); err == nil {
		t.Fatal("replacement reused the refused request")
	}
	replacement.RequestID = randomID()
	newPost := handoffAuditRequire(t, w, "wang", replacement)
	deliver(t, x)
	must(t, a.decide(newPost.Deliveries[0].ID, "approve"))
	deliver(t, x)
	if got := handoffAuditRequire(t, w, "wang", replacement); got.Deliveries[0].ID != newPost.Deliveries[0].ID || got.Deliveries[0].State != "delivered" {
		t.Fatal("lost replacement")
	}
	replacement.RetryOf = randomID()
	if _, err := handoffAuditCall(t, w, "wang", replacement); err == nil {
		t.Fatal("reuse with a different refused post matched a previous receipt")
	}
}
