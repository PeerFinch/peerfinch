package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Check the public CLI result, including its exact field set. A nil reader
// catches an accidental fallthrough to the JSON action path.
func readReceiptTest(t *testing.T, p *Profile, peer, id, until string) privateReceipt {
	t.Helper()
	args := []string{"as", p.self.Name, "task", peer, "--receipt", id}
	keys := "peer task_id state assignee_delivery brief_delivered accepted started result_received updated_at next_action outcome receiver_running"
	if until != "" {
		args = append(args, "--until", until, "--wait", "3")
		keys += " until"
	}
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), args, nil, &out))
	var fields map[string]json.RawMessage
	must(t, json.Unmarshal(out.Bytes(), &fields))
	for _, key := range strings.Fields(keys) {
		if len(fields[key]) == 0 {
			t.Fatalf("missing receipt field %s", key)
		}
		delete(fields, key)
	}
	var r privateReceipt
	must(t, json.Unmarshal(out.Bytes(), &r))
	if r.State == "cancelled" || r.State == "verified" {
		if r.DecisionDelivery == "" {
			t.Fatal("missing decision delivery")
		}
		delete(fields, "decision_delivery")
	}
	if len(fields) != 0 || r.ReceiverRunning == nil || r.TaskID != id || r.Peer != strings.TrimPrefix(peer, "@") ||
		r.Until != until || r.UpdatedAt <= 0 || r.NextAction == "" || r.BriefDelivered != (r.AssigneeDelivery == "delivered") {
		t.Fatal("unexpected receipt fields", r)
	}
	return r
}

func TestPrivateReceiptStorageAndWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chat := identityChat(t)
		a, b := newOwned(t, "lin"), newOwned(t, "wang")
		must(t, chat.saveIdentity(a))
		root := privateSendTest(t, a, "@wang", PrivateTaskInput{Op: "assign", Text: "private assignment"})
		// No listener or receiver. An unrelated inbox record must stay closed.
		must(t, os.WriteFile(a.file("inbox", randomID()), []byte("unrelated mail"), 0600))
		before := taskHistoryDisk(t, a)
		start := time.Now()
		r := readReceiptTest(t, a, "wang", root.TaskID, "")
		if time.Since(start) != 0 || r.Outcome != "snapshot" || r.AssigneeDelivery != "queued" ||
			r.NextAction != "check_local_receiver" || r.State != "waiting_confirmation" || r.Accepted || r.Started || r.ResultReceived || *r.ReceiverRunning {
			t.Fatal("queued snapshot", r)
		}
		r = readReceiptTest(t, a, "@wang", root.TaskID, "delivered")
		if time.Since(start) != 3*time.Second || r.Outcome != "timeout" || r.NextAction != "check_local_receiver" || r.BriefDelivered || !maps.Equal(before, taskHistoryDisk(t, a)) {
			t.Fatal("waiting created state, started a receiver or changed the task", r)
		}
		lost, dst := pipe(t, a, b, true)
		lost.privateTasks, dst.privateTasks = true, true
		deliver(t, lost)
		lost.close()
		dst.close()
		r = readReceiptTest(t, a, "wang", root.TaskID, "delivered")
		if r.AssigneeDelivery != "awaiting_receipt" || r.Outcome != "timeout" || r.BriefDelivered {
			t.Fatal("lost acknowledgement counted as storage", r)
		}
		// An independent receiver obtains the original ACK during the wait.
		start = time.Now()
		done := make(chan error, 1)
		var out bytes.Buffer
		go func() {
			done <- a.privateTaskCommand(t.Context(), []string{"wang", "--receipt", root.TaskID, "--until", "delivered", "--wait", "180"}, nil, &out)
		}()
		synctest.Wait()
		deliverPrivateStep(t, a, b, root)
		must(t, <-done)
		must(t, json.Unmarshal(out.Bytes(), &r))
		if time.Since(start) > 4*time.Second || r.Outcome != "met" || !r.BriefDelivered || r.Accepted || r.Started || r.ResultReceived {
			t.Fatal("missed acknowledgement or inferred work", r)
		}
	})
}

func TestPrivateReceiptMilestones(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, root := privateChats(t)
		id := root.TaskID
		g, err := b.privateChannel("@lead")
		must(t, err)
		accepted, err := b.acceptOn(t.Context(), g.latest.Header.ID, id, true, nil, g)
		must(t, err)
		deliverPrivateStep(t, b.Profile, a.Profile, accepted)
		_, err = b.claimOn(t.Context(), g.latest.Header.ID, id, g)
		must(t, err)
		a.enter(t)
		r := readReceiptTest(t, a.Profile, "worker", id, "started")
		// privateChats copied the brief without acknowledging it. A verified
		// acceptance and even a claim must not substitute for either milestone.
		if r.BriefDelivered || !r.Accepted || r.Started || r.ResultReceived || r.Outcome != "timeout" || !*r.ReceiverRunning {
			t.Fatal("claim counted as work or delivery", r)
		}
		b.enter(t)
		begin := privateSendTest(t, b.Profile, "lead", PrivateTaskInput{Op: "begin", TaskID: id, Text: "private start"})
		deliverPrivateStep(t, b.Profile, a.Profile, begin)
		a.enter(t)
		r = readReceiptTest(t, a.Profile, "@worker", id, "started")
		if r.Outcome != "met" || !r.Started || !r.Accepted || r.ResultReceived || r.BriefDelivered {
			t.Fatal("incorrect start receipt", r)
		}
		b.enter(t)
		complete := privateSendTest(t, b.Profile, "lead", PrivateTaskInput{Op: "complete", TaskID: id, Text: "private result", Evidence: "private evidence"})
		deliverPrivateStep(t, b.Profile, a.Profile, complete)
		a.enter(t)
		ev := groupEvent{Header: groupHeader{Kind: privateKind, ID: g.latest.Header.ID}, InboxID: begin.Deliveries[0].ID}
		must(t, os.Remove(ev.path(a.Profile)))
		r = readReceiptTest(t, a.Profile, "worker", id, "result")
		if r.Outcome != "timeout" || r.NextAction != "wait_for_missing_updates" || r.Started || r.ResultReceived {
			t.Fatal("noncontiguous result", r)
		}
		copyTaskEvent(t, b.Profile, a.Profile, begin)
		before := taskHistoryDisk(t, a.Profile)
		r = readReceiptTest(t, a.Profile, "worker", id, "result")
		if r.State != "completed" || r.Outcome != "met" || !r.Accepted || !r.Started || !r.ResultReceived ||
			r.NextAction != "review_result" || !maps.Equal(before, taskHistoryDisk(t, a.Profile)) {
			t.Fatal("lost result or consumed a preview", r)
		}
		privateSendTest(t, a.Profile, "worker", PrivateTaskInput{Op: "verify", TaskID: id, Text: "private verification"})
		r = readReceiptTest(t, a.Profile, "worker", id, "delivered")
		if r.State != "verified" || r.Outcome != "terminal" || !r.ResultReceived || r.BriefDelivered {
			t.Fatal("verification changed the original delivery", r)
		}
	})
}

func TestPrivateReceiptResultIsOnlyTheCompletion(t *testing.T) {
	pair := handoffAuditStart(t)
	a, b := pair.leader, pair.worker
	_, complete := handoffAuditInputs(t, pair)
	x, y := handoffAuditLink(t, pair, false)
	defer x.close()
	defer y.close()
	deliver(t, x)
	a.enter(t)
	if r := readReceiptTest(t, a.Profile, "lin", pair.task, ""); !r.Started || r.ResultReceived {
		t.Fatal("a file alone counted as completion", r)
	}
	handoffAuditRequire(t, b, "wang", complete)
	deliver(t, x)
	a.enter(t)
	// A missing file makes ordinary full status fail. This command only
	// confirms that the formal completion report itself was received.
	must(t, os.Remove(a.file("inbox", complete.DeliveryID)))
	r := readReceiptTest(t, a.Profile, "lin", pair.task, "result")
	if r.Outcome != "met" || !r.ResultReceived || r.State != "completed" || !r.BriefDelivered {
		t.Fatal("receipt depended on a separate file", r)
	}
}

func TestPrivateReceiptStopsForDecisions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, root := privateChats(t)
		check := func(id, state, outcome, next string) {
			t.Helper()
			a.enter(t)
			start := time.Now()
			r := readReceiptTest(t, a.Profile, "worker", id, "result")
			if time.Since(start) != 0 || r.State != state || r.Outcome != outcome || r.NextAction != next || r.ResultReceived {
				t.Fatal("missed stop condition", r)
			}
		}
		for _, op := range []string{"clarify", "decline"} {
			b.enter(t)
			post := privateSendTest(t, b.Profile, "lead", PrivateTaskInput{Op: op, TaskID: root.TaskID, Text: "private reason"})
			deliverPrivateStep(t, b.Profile, a.Profile, post)
			if op == "clarify" {
				check(root.TaskID, "clarifying", "attention", "review_clarification")
			} else {
				check(root.TaskID, "declined", "terminal", "review_reason")
			}
		}
		other := privateSendTest(t, a.Profile, "worker", PrivateTaskInput{Op: "assign", Text: "other task"})
		privateSendTest(t, a.Profile, "worker", PrivateTaskInput{Op: "cancel", TaskID: other.TaskID, Text: "cancel reason"})
		check(other.TaskID, "cancelled", "terminal", "check_cancellation_delivery")
		must(t, a.policy("worker", Send))
		pending := privateSendTest(t, a.Profile, "worker", PrivateTaskInput{Op: "assign", Text: "pending task"})
		before := taskHistoryDisk(t, a.Profile)
		check(pending.TaskID, "waiting_confirmation", "attention", "review_approval")
		if !maps.Equal(before, taskHistoryDisk(t, a.Profile)) {
			t.Fatal("receipt changed a pending approval")
		}
		must(t, a.decide(pending.Deliveries[0].ID, "deny"))
		check(pending.TaskID, "blocked", "attention", "check_delivery_before_reassigning")
	})
}

func TestPrivateReceiptRejectsInvalidScope(t *testing.T) {
	a, b, root := privateChats(t)
	reject := func(p *Profile, args ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := p.privateTaskCommand(t.Context(), args, nil, &out); err == nil || out.Len() != 0 {
			t.Fatal("returned a receipt outside its scope", args)
		}
	}
	reject(b.Profile, "@lead", "--receipt", root.TaskID) // recipient
	args := []string{"@worker", "--receipt", root.TaskID}
	reject(a.Profile, args...) // wrong chat
	a.enter(t)
	before := taskHistoryDisk(t, a.Profile)
	for _, bad := range [][]string{
		{"--receipt"}, {"worker", "--receipt"}, {"worker", "--receipt", "../task"},
		{"@lead", "--receipt", root.TaskID}, {"@@worker", "--receipt", root.TaskID},
		{"worker", "--receipt", root.Deliveries[0].ID}, {"worker", "--receipt", randomID()},
		{"worker", "--receipt", root.TaskID, "--wait", "1"},
		{"worker", "--receipt", root.TaskID, "--until", "result"},
		{"worker", "--receipt", root.TaskID, "--until", "accepted", "--wait", "1"},
		{"worker", "--receipt", root.TaskID, "--wait", "1", "--until", "started"},
		{"worker", "--receipt", root.TaskID, "--until", "started", "--wait", "1", "--wait", "1"},
	} {
		reject(a.Profile, bad...)
	}
	for _, n := range []string{"0", "-1", "181", "+1", "01", "1.0", " 1", strings.Repeat("9", 28)} {
		reject(a.Profile, "worker", "--receipt", root.TaskID, "--until", "result", "--wait", n)
	}
	t.Setenv("CODEX_THREAD_ID", "")
	reject(a.Profile, args...) // no session
	t.Setenv("CODEX_THREAD_ID", "12341234-1234-1234-1234-123412341234")
	reject(a.Profile, args...) // unbound
	a.enter(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	reject(a.Profile, args...) // ambiguous
	if !maps.Equal(before, taskHistoryDisk(t, a.Profile)) {
		t.Fatal("rejected command changed local state")
	}
}

func TestPrivateReceiptWaitRevalidates(t *testing.T) {
	for _, change := range []string{"binding", "other_chat", "policy", "owner", "original", "duplicate", "cancel"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b, root := privateChats(t)
				a.enter(t)
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				var out bytes.Buffer
				done := make(chan error, 1)
				go func() {
					done <- a.privateTaskCommand(ctx, []string{"worker", "--receipt", root.TaskID, "--until", "result", "--wait", "180"}, nil, &out)
				}()
				synctest.Wait()
				select {
				case err := <-done:
					t.Fatal("did not enter wait", err)
				default:
				}
				switch change {
				case "binding":
					must(t, writeJSON(filepath.Join(a.owner, ".chat-"+a.state.Session+".json"), localActor(b.card())))
				case "other_chat":
					t.Setenv("CODEX_THREAD_ID", "12341234-1234-1234-1234-123412341234")
					next, err := detectChat("")
					must(t, err)
					// A prior remembered chat can still name the same agent.
					must(t, writeJSON(filepath.Join(a.owner, ".chat-"+next.digest()+identitySuffix+".json"), localActor(a.card())))
				case "policy":
					must(t, a.policy("worker", Both))
				case "owner":
					account, err := loadOwner(a.owner)
					must(t, err)
					account.ID = randomID()
					must(t, account.save(a.owner))
				case "original":
					// Even a structurally valid edit with a new digest cannot
					// replace the original brief during a wait.
					id := root.Deliveries[0].ID
					e, ok := a.verifiedMail("sent", id)
					if !ok {
						t.Fatal("missing original")
					}
					e.Message.Text += " replacement"
					body, err := json.Marshal(e.Message)
					must(t, err)
					e.Digest = hash(body)
					must(t, writeJSON(a.file("sent", id), e))
				case "duplicate":
					g, err := a.privateChannel("@worker")
					must(t, err)
					dir := filepath.Join(a.privateDir(g.latest.Header.ID), "posts")
					data := reviewBytes(t, filepath.Join(dir, "out-"+root.TaskID+".json"))
					must(t, os.WriteFile(filepath.Join(dir, "duplicate.json"), data, 0600))
				case "cancel":
					stop()
				}
				start := time.Now()
				err := <-done
				if err == nil || out.Len() != 0 || time.Since(start) > 4*time.Second || change == "cancel" && !errors.Is(err, context.Canceled) {
					t.Fatal("returned stale data or failed to stop", err)
				}
			})
		})
	}
}

func TestPrivateReceiptPinnedContact(t *testing.T) {
	chat := identityChat(t)
	a := newOwned(t, "lead")
	must(t, chat.saveIdentity(a))
	b, err := initProfile(t.TempDir(), "remote")
	must(t, err)
	must(t, a.add(b.card()))
	must(t, b.add(a.card()))
	namePeer(t, a, "remote", "localnote", "private display name")
	root := privateSendTest(t, a, "@remote", PrivateTaskInput{Op: "assign", Text: "private task"})
	deliverPrivateStep(t, a, b, root)
	if r := readReceiptTest(t, a, "@remote", root.TaskID, "delivered"); r.Outcome != "met" || !r.BriefDelivered || r.Accepted {
		t.Fatal("pinned remote contact", r)
	}
	deny := func(peer string) {
		t.Helper()
		var out bytes.Buffer
		if err := a.privateTaskCommand(t.Context(), []string{peer, "--receipt", root.TaskID}, nil, &out); err == nil || out.Len() != 0 {
			t.Fatal("accepted an alias or unavailable pin")
		}
	}
	deny("localnote")
	must(t, a.policy("remote", Blocked))
	deny("remote")
	other, err := initProfile(t.TempDir(), "remote")
	must(t, err)
	must(t, writeJSON(a.file("contacts", "remote"), Contact{other.card(), Free}))
	deny("@remote")
}

func TestPrivateReceiptInterruptedAndExpired(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chat := identityChat(t)
		a := newOwned(t, "lead")
		newOwned(t, "worker")
		must(t, chat.saveIdentity(a))
		root := privateSendTest(t, a, "@worker", PrivateTaskInput{Op: "assign", Text: "interrupted task"})
		must(t, os.Remove(a.file("outbox", root.Deliveries[0].ID)))
		must(t, a.policy("worker", Send))
		pending := privateSendTest(t, a, "@worker", PrivateTaskInput{Op: "assign", Text: "unapproved task"})
		time.Sleep(24 * time.Hour)
		start := time.Now()
		before := taskHistoryDisk(t, a)
		for id, want := range map[string]string{root.TaskID: "interrupted", pending.TaskID: "expired"} {
			r := readReceiptTest(t, a, "@worker", id, "delivered")
			if r.AssigneeDelivery != want || r.BriefDelivered || r.Outcome != "attention" || r.NextAction == "review_approval" {
				t.Fatal("an inactive delivery was treated as active", r)
			}
		}
		if time.Since(start) != 0 || !maps.Equal(before, taskHistoryDisk(t, a)) {
			t.Fatal("waited on or repaired a stopped delivery")
		}
	})
}
