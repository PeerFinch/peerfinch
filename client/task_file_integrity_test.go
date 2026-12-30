package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Use independent saved profiles, the normal in-memory transfer and fresh
// connections for receipt retries. No background connector or host is started.
type handoffAuditPair struct {
	worker, leader      *taskTestChat
	task, assign, begin string
}

const handoffAuditBody = "Synthetic result, seven lines checked."

func handoffAuditLink(t *testing.T, pair handoffAuditPair, dropAck bool) (*transfer, *transfer) {
	t.Helper()
	x, y := pipe(t, pair.worker.Profile, pair.leader.Profile, dropAck)
	for _, link := range []*transfer{x, y} {
		link.privateTasks, link.replies, link.via = true, true, "local"
	}
	return x, y
}

func handoffAuditStart(t *testing.T) handoffAuditPair {
	t.Helper()
	useHome(t)
	worker, leader := newOwned(t, "lin"), newOwned(t, "wang")
	pair := handoffAuditPair{
		worker: bindTaskChat(t, worker, testChatID),
		leader: bindTaskChat(t, leader, "abcdeabc-aabb-1111-2233-0123456789ab"),
	}
	pair.worker.state.Dispatch = true
	pair.worker.save(t)
	x, y := handoffAuditLink(t, pair, false)
	root := privateSendTest(t, leader, "@lin", PrivateTaskInput{Op: "assign", Text: "Check the brief and return it."})
	deliver(t, y)
	pair.task, pair.assign = root.TaskID, root.Deliveries[0].ID
	pair.worker.enter(t)
	g, err := worker.privateChannel("@wang")
	must(t, err)
	r, err := worker.acceptOn(t.Context(), g.latest.Header.ID, pair.task, true, nil, g)
	must(t, err)
	if r.Launch != "here" {
		t.Fatal("missing local acceptance")
	}
	deliver(t, x)
	claim, err := worker.claimOn(t.Context(), g.latest.Header.ID, pair.task, g)
	must(t, err)
	if !claim.Claimed {
		t.Fatal("no local claim")
	}
	begin := privateSendTest(t, worker, "@wang", PrivateTaskInput{Op: "begin", TaskID: pair.task, Text: "Checked the title."})
	pair.begin = begin.Deliveries[0].ID
	deliver(t, x)
	must(t, os.WriteFile(filepath.Join(worker.path, "share", "brief.md"), []byte(handoffAuditBody), 0600))
	return pair
}

// Check the JSON exposed to the caller, including the distinction between
// the ordinary file receipt and the delivery of the task completion itself.
type handoffAuditReply struct {
	State      string          `json:"state"`
	Reused     bool            `json:"reused"`
	Deliveries []GroupDelivery `json:"deliveries"`
	Delivery   *struct {
		ID    string     `json:"id"`
		State string     `json:"state"`
		Files []FileView `json:"files"`
	} `json:"delivery"`
}

func handoffAuditCall(t *testing.T, chat *taskTestChat, peer string, in PrivateTaskInput) (handoffAuditReply, error) {
	t.Helper()
	chat.enter(t)
	// No receiver is pumping frames until the test explicitly calls deliver.
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	v, err := chat.privateTaskAction(ctx, peer, in)
	var out handoffAuditReply
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			t.Fatal("unexpected timeout", in.Op, err)
		}
		return out, err
	}
	raw, err := json.Marshal(v)
	must(t, err)
	for _, private := range []string{chat.path, handoffAuditBody, base64.StdEncoding.EncodeToString([]byte(handoffAuditBody))} {
		if strings.Contains(string(raw), private) {
			t.Fatal("file content or local path disclosed by", in.Op)
		}
	}
	must(t, json.Unmarshal(raw, &out))
	return out, nil
}

func handoffAuditRequire(t *testing.T, chat *taskTestChat, peer string, in PrivateTaskInput) handoffAuditReply {
	t.Helper()
	r, err := handoffAuditCall(t, chat, peer, in)
	must(t, err)
	return r
}

func handoffAuditFile(t *testing.T, r handoffAuditReply, id, state string) {
	t.Helper()
	want := []FileView{{Name: "brief.md", Size: int64(len(handoffAuditBody)), SHA256: hash([]byte(handoffAuditBody))}}
	if r.Delivery == nil || !validID.MatchString(r.Delivery.ID) || id != "" && id != r.Delivery.ID ||
		r.Delivery.State != state || !slices.Equal(r.Delivery.Files, want) {
		t.Fatalf("missing or altered original file metadata for state %q", state)
	}
}

func handoffAuditInputs(t *testing.T, pair handoffAuditPair) (PrivateTaskInput, PrivateTaskInput) {
	t.Helper()
	d := PrivateTaskInput{Op: "deliver", TaskID: pair.task, Files: []string{"brief.md"}, Approved: true, RequestID: randomID()}
	first := handoffAuditRequire(t, pair.worker, "@wang", d)
	handoffAuditFile(t, first, "", "queued")
	if first.Reused {
		t.Fatal("new file marked as reused")
	}
	fileID := first.Delivery.ID
	e, ok := pair.worker.directRecord("sent", fileID, "wang", hash(pair.leader.card().Key))
	if !ok || !strings.Contains(e.Message.Text, pair.task) || e.Message.ReplyTo != "" || e.Message.Check != nil || e.Message.NamedReview {
		t.Fatal("expected an ordinary private file message naming the exact task")
	}
	c := PrivateTaskInput{Op: "complete", TaskID: pair.task, DeliveryID: fileID, RequestID: randomID(), Text: "Checked the brief.", Evidence: "Compared seven lines with the source."}
	return d, c
}

func TestPrivateHandoffReceiptsAndReplay(t *testing.T) {
	pair := handoffAuditStart(t)
	w, a := pair.worker, pair.leader
	d, c := handoffAuditInputs(t, pair)
	// A change in share/ must not replace the approved snapshot on a retry.
	must(t, os.WriteFile(filepath.Join(w.path, "share", "brief.md"), []byte("different revision"), 0600))
	reuse := handoffAuditRequire(t, w, "@wang", d)
	handoffAuditFile(t, reuse, c.DeliveryID, "queued")
	if !reuse.Reused || len(names(filepath.Join(w.path, "outbox"))) != 1 {
		t.Fatal("duplicate file queued")
	}
	x, _ := handoffAuditLink(t, pair, true)
	deliver(t, x)
	if _, ok := a.directRecord("inbox", c.DeliveryID, "lin", hash(w.card().Key)); !ok {
		t.Fatal("file was not stored")
	}
	waiting := handoffAuditRequire(t, w, "@wang", d)
	handoffAuditFile(t, waiting, c.DeliveryID, "awaiting_receipt")
	if !waiting.Reused {
		t.Fatal("queued another file while waiting for a receipt")
	}
	if _, err := handoffAuditCall(t, w, "@wang", c); err == nil {
		t.Fatal("complete accepted a missing receipt")
	}
	if len(names(filepath.Join(w.path, "outbox"))) != 1 {
		t.Fatal("completion queued before file receipt")
	}
	x, y := handoffAuditLink(t, pair, false)
	deliver(t, x)
	reuse = handoffAuditRequire(t, w, "@wang", d)
	handoffAuditFile(t, reuse, c.DeliveryID, "delivered")
	if !reuse.Reused {
		t.Fatal("lost original file receipt")
	}
	posted := handoffAuditRequire(t, w, "@wang", c)
	if len(posted.Deliveries) != 1 {
		t.Fatal("wrong completion audience")
	}
	cid := posted.Deliveries[0].ID
	entry, ok := w.verifiedMail("sent", cid)
	if !ok || cid == c.DeliveryID || len(entry.Message.Files) != 0 {
		t.Fatal("completion must be a separate text post")
	}
	h, _, ok := parseGroup(entry.Message.Text)
	if !ok || h.Kind != privateKind || h.Task == nil || h.Task.Op != "complete" || !strings.Contains(h.Task.Evidence, c.DeliveryID) || !strings.Contains(h.Task.Evidence, c.Evidence) {
		t.Fatal("missing completion evidence or message ID")
	}
	// Repeat the same request after losing the *completion* ACK. Queuing
	// complete has already consumed the grant. Only lookup should succeed.
	lost, _ := handoffAuditLink(t, pair, true)
	deliver(t, lost)
	pending := handoffAuditRequire(t, w, "@wang", c)
	if len(pending.Deliveries) != 1 || pending.Deliveries[0].ID != cid || pending.Deliveries[0].State != "awaiting_receipt" {
		t.Fatal("lost completion receipt replaced or marked delivered")
	}
	deliver(t, x)
	retry := handoffAuditRequire(t, w, "@wang", c)
	if len(retry.Deliveries) != 1 || retry.Deliveries[0].ID != cid || retry.Deliveries[0].State != "delivered" || len(names(filepath.Join(w.path, "outbox"))) != 0 {
		t.Fatal("duplicate or undelivered completion")
	}
	c.DeliveryID = randomID()
	if _, err := handoffAuditCall(t, w, "@wang", c); err == nil {
		t.Fatal("reused completion request with changed file")
	}
	status := PrivateTaskInput{Op: "status", TaskID: pair.task}
	for _, state := range []string{"completed", "verified"} {
		sent := handoffAuditRequire(t, w, "@wang", status)
		received := handoffAuditRequire(t, a, "@lin", status)
		if sent.State != state || received.State != state {
			t.Fatal("task states disagree", sent.State, received.State)
		}
		handoffAuditFile(t, sent, reuse.Delivery.ID, "delivered")
		handoffAuditFile(t, received, reuse.Delivery.ID, "received")
		if state == "completed" {
			handoffAuditRequire(t, a, "@lin", PrivateTaskInput{Op: "verify", TaskID: pair.task, Text: "Compared with the approved source."})
			deliver(t, y)
		}
	}
}

// Corrupt one saved original at a time, restoring it for each case. A task
// index can remain well formed even when the entry it points to is unusable.
func TestPrivateHandoffIntegrity(t *testing.T) {
	pair := handoffAuditStart(t)
	w, a := pair.worker, pair.leader
	_, c := handoffAuditInputs(t, pair)
	x, _ := handoffAuditLink(t, pair, false)
	deliver(t, x)
	completed := handoffAuditRequire(t, w, "@wang", c)
	if len(completed.Deliveries) != 1 {
		t.Fatal("missing completion")
	}
	cid, fid := completed.Deliveries[0].ID, c.DeliveryID
	deliver(t, x)
	// Never fall back to the most recent same-name file if the original
	// receipt disappears or no longer matches the saved task.
	must(t, os.WriteFile(filepath.Join(w.path, "share", "brief.md"), []byte("unrelated document"), 0600))
	_, err := w.queue("wang", "An unrelated later file.", []string{"brief.md"})
	must(t, err)
	deliver(t, x)
	status := PrivateTaskInput{Op: "status", TaskID: pair.task}
	verify := PrivateTaskInput{Op: "verify", TaskID: pair.task, Text: "Checked against source."}
	handoffAuditFile(t, handoffAuditRequire(t, a, "@lin", status), fid, "received")
	handoffAuditFile(t, handoffAuditRequire(t, w, "@wang", status), fid, "delivered")
	badDigest := func(e *Entry) { e.Digest = hash([]byte("mismatched original")) }
	badPin := func(e *Entry) { e.PeerFingerprint = hash([]byte("other contact")) }
	historical := func(e *Entry) { e.Historical = true }
	state := func(value string) func(*Entry) { return func(e *Entry) { e.State = value } }
	// Recompute the normal message digest for well-formed but unrelated
	// messages. A digest check alone must not make them part of the task.
	changed := func(edit func(*Message)) func(*Entry) {
		return func(e *Entry) {
			edit(&e.Message)
			body, _ := json.Marshal(e.Message)
			e.Digest = hash(body)
		}
	}
	for _, tc := range []struct {
		name       string
		chat       *taskTestChat
		folder, id string
		edit       func(*Entry)
	}{
		{"assignment_digest", a, "sent", pair.assign, badDigest},
		{"assignment_index", a, "sent", pair.assign, changed(func(m *Message) {
			h, body, _ := parseGroup(m.Text)
			h.Nonce = randomID()
			m.Text = h.encode(body)
		})},
		{"assignment_pin", a, "sent", pair.assign, badPin},
		{"assignment_no_state", a, "sent", pair.assign, state("")},
		{"assignment_received", a, "sent", pair.assign, state("received")},
		{"assignment_unknown_state", a, "sent", pair.assign, state("unknown")},
		{"begin_digest", a, "inbox", pair.begin, badDigest},
		{"begin_receipt_time", a, "inbox", pair.begin, func(e *Entry) { e.ReceivedAt++ }},
		{"complete_digest", a, "inbox", cid, badDigest},
		{"complete_missing", a, "inbox", cid, nil},
		{"complete_index", a, "inbox", cid, changed(func(m *Message) {
			h, body, _ := parseGroup(m.Text)
			h.Task.Evidence = "Unrelated evidence."
			m.Text = h.encode(body)
		})},
		{"file_missing", a, "inbox", fid, nil},
		{"file_bytes", a, "inbox", fid, func(e *Entry) { e.Message.Files[0].Bytes = []byte("unapproved revision") }},
		{"file_pin", a, "inbox", fid, badPin},
		{"file_history", a, "inbox", fid, historical},
		{"file_state", a, "inbox", fid, state("delivered")},
		{"file_id", a, "inbox", fid, changed(func(m *Message) { m.ID = randomID() })},
		{"file_sender", a, "inbox", fid, changed(func(m *Message) { m.From = "other" })},
		{"file_recipient", a, "inbox", fid, changed(func(m *Message) { m.To = "other" })},
		{"file_wrong_task", a, "inbox", fid, changed(func(m *Message) { m.Text = strings.ReplaceAll(m.Text, pair.task, randomID()) })},
		{"file_missing_task", a, "inbox", fid, changed(func(m *Message) { m.Text = "An unrelated attachment." })},
		{"file_no_attachments", a, "inbox", fid, changed(func(m *Message) { m.Files = nil })},
		{"file_lookalike", a, "inbox", fid, changed(func(m *Message) { m.Text = "Quoted text: " + m.Text })},
		{"file_invalid_name", a, "inbox", fid, changed(func(m *Message) { m.Files[0].Name = "../brief.md" })},
		{"file_renamed", a, "inbox", fid, changed(func(m *Message) { m.Files[0].Name = "other.md" })},
		{"file_substituted", a, "inbox", fid, changed(func(m *Message) { m.Files[0].Bytes = []byte(strings.Repeat("X", len(handoffAuditBody))) })},
		{"worker_assignment_digest", w, "inbox", pair.assign, badDigest},
		{"worker_complete_pin", w, "sent", cid, badPin},
		{"worker_complete_digest", w, "sent", cid, badDigest},
		{"worker_complete_history", w, "sent", cid, historical},
		{"worker_complete_no_state", w, "sent", cid, state("")},
		{"worker_complete_received", w, "sent", cid, state("received")},
		{"worker_complete_unknown_state", w, "sent", cid, state("unknown")},
		{"worker_file_pin", w, "sent", fid, badPin},
		{"worker_file_digest", w, "sent", fid, badDigest},
		{"worker_file_missing", w, "sent", fid, nil},
		{"worker_file_state", w, "sent", fid, state("awaiting_receipt")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.chat.file(tc.folder, tc.id)
			var e Entry
			must(t, readJSON(path, &e))
			original, err := os.ReadFile(path)
			must(t, err)
			t.Cleanup(func() { must(t, os.WriteFile(path, original, 0600)) })
			if tc.edit == nil {
				must(t, os.Remove(path))
			} else {
				tc.edit(&e)
				must(t, writeJSON(path, e))
			}
			peer := "@lin"
			if tc.chat == w {
				peer = "@wang"
			}
			if r, err := handoffAuditCall(t, tc.chat, peer, status); err == nil && r.Delivery != nil {
				t.Error("unverifiable file still linked to task")
			}
			if tc.chat == a {
				if _, err := handoffAuditCall(t, a, peer, verify); err == nil || len(names(filepath.Join(a.path, "outbox"))) != 0 {
					t.Fatal("authorized verification with an invalid original")
				}
			}
		})
	}
	handoffAuditFile(t, handoffAuditRequire(t, a, "@lin", status), fid, "received")
	handoffAuditFile(t, handoffAuditRequire(t, w, "@wang", status), fid, "delivered")
}

func TestPrivateHandoffLegacyText(t *testing.T) {
	pair := handoffAuditStart(t)
	w, a := pair.worker, pair.leader
	x, _ := handoffAuditLink(t, pair, false)
	e, err := w.queue("wang", "An ordinary file for discussion of "+pair.task, []string{"brief.md"})
	must(t, err)
	deliver(t, x)
	// An older sender can mention task and transport IDs in ordinary prose.
	// No explicit attachment link was submitted with this completion.
	in := PrivateTaskInput{Op: "complete", TaskID: pair.task, Text: "Brief checked.", Evidence: "Reviewed the PeerFinch delivery history. A separate message was " + e.Message.ID + "."}
	privateSendTest(t, w.Profile, "@wang", in)
	deliver(t, x)
	s := handoffAuditRequire(t, a, "@lin", PrivateTaskInput{Op: "status", TaskID: pair.task})
	if s.State != "completed" || s.Delivery != nil {
		t.Fatal("inferred a file from old plain text")
	}
	handoffAuditRequire(t, a, "@lin", PrivateTaskInput{Op: "verify", TaskID: pair.task, Text: "Reviewed the result."})
}

// stageTaskFiles checks the task, then starts the bounded wait for the
// outbox lock. Deliver a pending cancellation at that boundary without
// sleeping or depending on the scheduler or the size of the attachment.
type handoffAuditOutboxWait struct {
	context.Context
	once   sync.Once
	arrive func()
}

func (w *handoffAuditOutboxWait) Deadline() (time.Time, bool) {
	w.once.Do(w.arrive)
	return w.Context.Deadline()
}

func TestPrivateHandoffCancellationDuringReplay(t *testing.T) {
	pair := handoffAuditStart(t)
	leader, worker := pair.leader, pair.worker
	leader.enter(t)
	cancel := privateSendTest(t, leader.Profile, "@lin", PrivateTaskInput{Op: "cancel", TaskID: pair.task, Text: "Stop the work."})
	worker.enter(t)
	g, err := worker.privateChannel("@wang")
	must(t, err)
	unlock, err := worker.lockGroups(t.Context())
	must(t, err)
	defer unlock()
	ctx := &handoffAuditOutboxWait{Context: t.Context(), arrive: func() {
		copyTaskEvent(t, leader.Profile, worker.Profile, cancel)
	}}
	files := PrivateTaskInput{Op: "deliver", TaskID: pair.task, Files: []string{"brief.md"}, Approved: true, RequestID: randomID()}
	before := len(names(filepath.Join(worker.path, "sent")))
	_, _, sendErr := worker.stageTaskFiles(ctx, g, files)
	status, err := worker.taskStatus(g, pair.task)
	must(t, err)
	if status.State != "cancelled" {
		t.Fatal("missing cancellation")
	}
	id, err := worker.fileReservation(g, files.RequestID)
	must(t, err)
	if sendErr == nil || id != "" || len(names(filepath.Join(worker.path, "sent"))) != before || len(names(filepath.Join(worker.path, "outbox"))) != 0 {
		t.Fatal("reserved or queued a file after cancellation")
	}
}

// Simulate an interruption after saving the sent entry but before publishing
// the corresponding outbox row. Retrying must not read a replacement file or
// silently reconstruct an outgoing request.
func TestPrivateHandoffInterruptedDelivery(t *testing.T) {
	pair := handoffAuditStart(t)
	w := pair.worker
	d, c := handoffAuditInputs(t, pair)
	original, err := os.ReadFile(w.file("sent", c.DeliveryID))
	must(t, err)
	count := len(names(filepath.Join(w.path, "sent")))
	must(t, os.Remove(w.file("outbox", c.DeliveryID)))
	must(t, os.Remove(filepath.Join(w.path, "share", "brief.md")))
	retry := handoffAuditRequire(t, w, "@wang", d)
	handoffAuditFile(t, retry, c.DeliveryID, "interrupted")
	if !retry.Reused {
		t.Fatal("interrupted delivery was replaced")
	}
	if _, err := handoffAuditCall(t, w, "@wang", c); err == nil {
		t.Fatal("completed with a missing outbox entry")
	}
	now, err := os.ReadFile(w.file("sent", c.DeliveryID))
	must(t, err)
	if !slices.Equal(original, now) || len(names(filepath.Join(w.path, "sent"))) != count || len(names(filepath.Join(w.path, "outbox"))) != 0 {
		t.Fatal("a lookup changed or requeued the interrupted delivery")
	}
}
