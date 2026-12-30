package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Read the CLI's public fields. The file and the result are separate messages,
// so either receipt can change independently on the sending side.
type deliveryHistoryView struct {
	State          string           `json:"state"`
	Result         string           `json:"result"`
	ResultDelivery string           `json:"result_delivery"`
	Delivery       *taskFileReceipt `json:"delivery"`
}

func readDeliveryHistory(t *testing.T, chat *taskTestChat, peer, task string) deliveryHistoryView {
	t.Helper()
	chat.enter(t)
	var out bytes.Buffer
	must(t, chat.liveProfileCommand(t.Context(), []string{"history", peer, "--task", task}, bytes.NewReader(nil), &out))
	var h struct {
		Task *deliveryHistoryView `json:"task"`
	}
	must(t, json.Unmarshal(out.Bytes(), &h))
	if h.Task == nil {
		t.Fatal("missing task detail")
	}
	return *h.Task
}

func TestTaskDeliveryRequiresExplicitReceipt(t *testing.T) {
	pair := handoffAuditStart(t)
	w, a := pair.worker, pair.leader
	must(t, a.policy("lin", Both))
	d, c := handoffAuditInputs(t, pair)
	x, y := handoffAuditLink(t, pair, false)
	defer x.close()
	defer y.close()

	// A user may omit the ID before or after the file arrives. Reject
	// before queueing a text-only completion or consuming the grant.
	missing := c
	missing.DeliveryID = ""
	for _, state := range []string{"queued", "awaiting_peer", "delivered"} {
		handoffAuditFile(t, handoffAuditRequire(t, w, "wang", d), c.DeliveryID, state)
		before := names(filepath.Join(w.path, "sent"))
		if _, err := handoffAuditCall(t, w, "wang", missing); !errors.Is(err, errTaskFileMissing) {
			t.Fatal("expected a prompt for the missing file ID", state, err)
		}
		s := privateStatusTest(t, w.Profile, "wang", pair.task)
		if !s.Allowed || s.State != "in_progress" || s.Summary != nil || !slices.Equal(before, names(filepath.Join(w.path, "sent"))) {
			t.Fatal("a rejected completion changed the task or queued a post", state)
		}
		if s.Delivery != nil || len(s.FileAttempts) != 1 || s.FileAttempts[0].ID != c.DeliveryID || s.FileAttempts[0].State != state {
			t.Fatal("could not recover the original file from status", state)
		}
		switch state {
		case "queued":
			deliver(t, x)
		case "awaiting_peer":
			must(t, a.decide(c.DeliveryID, "approve"))
			deliver(t, x)
		}
	}
	// The same completion request ID is still available after correction.
	must(t, a.policy("lin", Free))
	handoffAuditRequire(t, w, "wang", c)
	deliver(t, x)
	r := readDeliveryHistory(t, a, "lin", pair.task)
	if r.Delivery == nil || r.Delivery.ID != c.DeliveryID || r.Result != c.Text {
		t.Fatal("corrected completion lost its file")
	}
}

func TestTaskDeliveryIgnoresOrdinaryMail(t *testing.T) {
	pair := handoffAuditStart(t)
	w, a := pair.worker, pair.leader
	x, y := handoffAuditLink(t, pair, false)
	defer x.close()
	defer y.close()
	_, err := w.queue("wang", "Discussing the draft for task "+pair.task, []string{"brief.md"})
	must(t, err)
	deliver(t, x)
	c := PrivateTaskInput{Op: "complete", TaskID: pair.task, RequestID: randomID(), Text: "Checked the brief.", Evidence: "Compared the two sections."}
	handoffAuditRequire(t, w, "wang", c)
	deliver(t, x)
	for _, side := range []struct {
		chat        *taskTestChat
		peer, state string
	}{{w, "wang", "delivered"}, {a, "lin", "received"}} {
		r := readDeliveryHistory(t, side.chat, side.peer, pair.task)
		if r.State != "completed" || r.Result != c.Text || r.Delivery != nil || r.ResultDelivery != side.state {
			t.Fatal("ordinary attachment changed the text-only result", r)
		}
	}
}

func TestTaskDeliveryExactRevisionAfterReconnect(t *testing.T) {
	pair := handoffAuditStart(t)
	w, a := pair.worker, pair.leader
	d, c := handoffAuditInputs(t, pair)
	before := len(names(filepath.Join(a.path, "inbox")))
	lost, receiver := handoffAuditLink(t, pair, true)
	deliver(t, lost)
	lost.close()
	receiver.close()
	// Equal name and size, different contents. Reopen both saved profiles
	// while keeping the original authorized listener and chat binding.
	path := filepath.Join(w.path, "share", "brief.md")
	revision := bytes.Repeat([]byte("Z"), len(handoffAuditBody))
	must(t, os.WriteFile(path, revision, 0600))
	for _, chat := range []*taskTestChat{w, a} {
		chat.enter(t)
		p, err := namedProfile(chat.self.Name)
		must(t, err)
		chat.Profile = p
	}
	retry := handoffAuditRequire(t, w, "wang", d)
	handoffAuditFile(t, retry, c.DeliveryID, "awaiting_receipt")
	if !retry.Reused {
		t.Fatal("lost ACK led to a new send")
	}
	x, y := handoffAuditLink(t, pair, false)
	defer x.close()
	defer y.close()
	deliver(t, x)
	handoffAuditFile(t, handoffAuditRequire(t, w, "wang", d), c.DeliveryID, "delivered")
	if len(names(filepath.Join(a.path, "inbox"))) != before+1 {
		t.Fatal("duplicate received after reconnect")
	}

	second := d
	second.RequestID = randomID()
	fresh := handoffAuditRequire(t, w, "wang", second)
	if fresh.Reused || fresh.Delivery == nil || fresh.Delivery.ID == c.DeliveryID || len(fresh.Delivery.Files) != 1 || fresh.Delivery.Files[0].SHA256 != hash(revision) {
		t.Fatal("new approval lost the revised file")
	}
	deliver(t, x)
	must(t, os.Remove(path))
	pending := privateStatusTest(t, w.Profile, "wang", pair.task)
	want := map[string]string{c.DeliveryID: hash([]byte(handoffAuditBody)), fresh.Delivery.ID: hash(revision)}
	if pending.Delivery != nil || len(pending.FileAttempts) != len(want) {
		t.Fatal("expected both attempts and no selected file")
	}
	for i, item := range pending.FileAttempts {
		mail, ok := w.verifiedMail("sent", item.ID)
		if !ok || item.Created <= 0 || item.Created != mail.Message.Created || item.State != "delivered" ||
			len(item.Files) != 1 || item.Files[0].Name != "brief.md" || item.Files[0].SHA256 != want[item.ID] {
			t.Fatal("status did not recover the original revision and creation time")
		}
		delete(want, item.ID)
		if i > 0 {
			prev := pending.FileAttempts[i-1]
			if item.Created < prev.Created || item.Created == prev.Created && item.ID <= prev.ID {
				t.Fatal("attempts out of order")
			}
		}
	}
	a.enter(t)
	leader := privateStatusTest(t, a.Profile, "lin", pair.task)
	if leader.Delivery != nil || len(leader.FileAttempts) != 0 {
		t.Fatal("sender's attempts appeared on the other side as a task delivery")
	}
	// Explicitly choose the earlier revision, even with a newer delivered
	// file of the same name for this same task.
	handoffAuditRequire(t, w, "wang", c)
	deliver(t, x)
	s := privateStatusTest(t, w.Profile, "wang", pair.task)
	if len(s.FileAttempts) != 0 || s.Delivery == nil || s.Delivery.ID != c.DeliveryID {
		t.Fatal("completed task retained unselected attempts")
	}
	r := readDeliveryHistory(t, a, "lin", pair.task)
	if r.Delivery == nil || r.Delivery.ID != c.DeliveryID || r.Delivery.Created != s.Delivery.Created || len(r.Delivery.Files) != 1 || r.Delivery.Files[0].SHA256 != hash([]byte(handoffAuditBody)) {
		t.Fatal("selected the newer revision")
	}
	dst := filepath.Join(t.TempDir(), "brief.md")
	must(t, a.export(r.Delivery.ID, "brief.md", dst))
	got, err := os.ReadFile(dst)
	must(t, err)
	if string(got) != handoffAuditBody {
		t.Fatal("export did not match selected revision")
	}
}

func TestTaskDeliveryResultReceiptIndependentOfFile(t *testing.T) {
	pair := handoffAuditStart(t)
	w, a := pair.worker, pair.leader
	_, c := handoffAuditInputs(t, pair)
	// The original task was accepted on a current connection. A subsequent
	// connection without private-task support can only carry ordinary files.
	legacy, receiver := pipe(t, w.Profile, a.Profile, false)
	deliver(t, legacy)
	handoffAuditRequire(t, w, "wang", c)
	checkSender := func(state string) {
		t.Helper()
		r := readDeliveryHistory(t, w, "wang", pair.task)
		if r.Result != c.Text || r.ResultDelivery != state || r.Delivery == nil || r.Delivery.ID != c.DeliveryID || r.Delivery.State != "delivered" {
			t.Fatalf("expected result %s independently of delivered file, got %+v", state, r)
		}
	}
	checkRecipient := func(state string) {
		t.Helper()
		r := readDeliveryHistory(t, a, "lin", pair.task)
		if state == "" {
			if r.State != "in_progress" || r.Result != "" || r.ResultDelivery != "" || r.Delivery != nil {
				t.Fatal("file alone appeared as a completed result", r)
			}
			return
		}
		if r.State != "completed" || r.Result != c.Text || r.ResultDelivery != state || r.Delivery == nil || r.Delivery.ID != c.DeliveryID || r.Delivery.State != "received" {
			t.Fatal("received result lost the original file", r)
		}
	}
	checkSender("queued")
	checkRecipient("")
	deliver(t, legacy)
	legacy.close()
	receiver.close()
	checkSender("awaiting_peer_upgrade")
	checkRecipient("")
	lost, other := handoffAuditLink(t, pair, true)
	deliver(t, lost)
	lost.close()
	other.close()
	checkSender("awaiting_receipt")
	checkRecipient("received")
	x, y := handoffAuditLink(t, pair, false)
	defer x.close()
	defer y.close()
	deliver(t, x)
	checkSender("delivered")
	checkRecipient("received")
}

func TestTaskDeliveryRefusedCompletion(t *testing.T) {
	pair := handoffAuditStart(t)
	w, a := pair.worker, pair.leader
	_, c := handoffAuditInputs(t, pair)
	x, y := handoffAuditLink(t, pair, false)
	defer x.close()
	defer y.close()
	deliver(t, x)

	// Only the completion needs a new decision. Refusal must preserve
	// the stored file receipt without presenting it as a completed task.
	must(t, a.policy("lin", Both))
	posted := handoffAuditRequire(t, w, "wang", c)
	if len(posted.Deliveries) != 1 {
		t.Fatal("missing completion message")
	}
	id := posted.Deliveries[0].ID
	deliver(t, x)
	must(t, a.decide(id, "deny"))
	deliver(t, x)
	retry := handoffAuditRequire(t, w, "wang", c)
	if len(retry.Deliveries) != 1 || retry.Deliveries[0].ID != id || retry.Deliveries[0].State != "refused" {
		t.Fatal("retry replaced a refused result")
	}
	s := privateStatusTest(t, w.Profile, "wang", pair.task)
	if s.State != "in_progress" || s.ManualRetry != "complete" || s.Delivery != nil || len(s.FileAttempts) != 1 ||
		s.FileAttempts[0].ID != c.DeliveryID || s.FileAttempts[0].State != "delivered" {
		t.Fatal("refused completion hid or promoted the original file")
	}
	if len(s.FailedPosts) != 1 || s.FailedPosts[0].Task == nil || s.FailedPosts[0].Task.Evidence != c.Evidence {
		t.Fatal("failed result did not preserve only the human evidence")
	}
	r := readDeliveryHistory(t, a, "lin", pair.task)
	if r.State != "in_progress" || r.Result != "" || r.Delivery != nil || r.ResultDelivery != "" {
		t.Fatal("the recipient saw a refused result")
	}
}
