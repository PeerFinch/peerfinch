package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The three profiles have separate receipts. Only historyLink pumps frames,
// so a saved file and its acknowledgement can be observed independently.
type groupDeliveryCase struct {
	lead, worker, reader *Profile
	job, file            GroupChange
}

const groupDeliveryBody = "Synthetic document A.\n"
const groupDeliveryReaderThread = "34561234-aabb-1111-2233-0123456789ab"

func startGroupDelivery(t *testing.T) groupDeliveryCase {
	t.Helper()
	useHome(t)
	a, b, c := newOwned(t, "lead"), newOwned(t, "worker"), newOwned(t, "reader")
	room := newGroupTest(t, a, "Checks", "worker", "reader")
	syncTaskCopies(t, a, b)
	syncTaskCopies(t, a, c)
	job := offerChange(t, a, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{
		Op: "assign", Assignee: "worker", Text: "Check both columns."}})
	syncTaskCopies(t, a, b)
	syncTaskCopies(t, a, c)
	t.Setenv("CODEX_THREAD_ID", groupDeliveryReaderThread)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	readerChat, err := detectChat("")
	must(t, err)
	must(t, readerChat.remember(c))
	chat := bindTaskChat(t, b, testChatID)
	chat.state.Dispatch = true
	chat.save(t)
	_, err = b.acceptDispatch(t.Context(), job.ID, job.TaskID, true, nil)
	must(t, err)
	claim, err := b.claimDispatch(t.Context(), job.ID, job.TaskID)
	must(t, err)
	if !claim.Claimed {
		t.Fatal("missing dispatch claim")
	}
	manualTaskStep(t, b, job, "begin", nil)
	syncTaskCopies(t, b, a)
	syncTaskCopies(t, b, c)
	if readManualTask(t, c, job).State != "in_progress" {
		t.Fatal("reader did not receive the work updates")
	}
	must(t, os.WriteFile(filepath.Join(b.path, "share", "totals.md"), []byte(groupDeliveryBody), 0600))
	file := offerChange(t, b, GroupInput{Action: "send", Group: room.ID, ReplyTo: job.PostID, Text: "Candidate", Files: []string{"totals.md"}})
	deliver(t, historyLink(t, b, a, false))
	if offeredCopy(t, b, file, a).State != "delivered" {
		t.Fatal("leader must already have the file")
	}
	return groupDeliveryCase{a, b, c, job, file}
}

func (f groupDeliveryCase) completion() GroupTaskInput {
	return GroupTaskInput{Op: "complete", TaskID: f.job.TaskID, Text: "Totals match.",
		Evidence: "Both columns add up to 42.", DeliveryPostID: messageRef(f.file.PostID)}
}

func (f groupDeliveryCase) reject(t *testing.T) {
	t.Helper()
	in := f.completion()
	must(t, in.validate())
	before := names(filepath.Join(f.worker.path, "sent"))
	out, err := f.worker.changeGroup(GroupInput{Action: "task", Group: f.job.ID, Task: &in})
	if err == nil || len(out.Deliveries) != 0 || !slices.Equal(before, names(filepath.Join(f.worker.path, "sent"))) {
		t.Fatal("published a completion without a verified receipt for each copy")
	}
	if s := readManualTask(t, f.worker, f.job); s.State != "in_progress" || s.Summary != nil {
		t.Fatal("failed reference closed the task")
	}
}

// Read the public status shape without relying on its internal representation.
type groupDeliveryView struct {
	State          string        `json:"state"`
	Reason         string        `json:"reason"`
	Summary        *GroupMessage `json:"summary"`
	DeliveryNotice string        `json:"delivery_notice"`
	Delivery       *struct {
		PostID     string          `json:"post_id"`
		ID         string          `json:"id"`
		State      string          `json:"state"`
		Files      []FileView      `json:"files"`
		Deliveries []GroupDelivery `json:"deliveries"`
	} `json:"delivery"`
}

func (f groupDeliveryCase) status(t *testing.T, p *Profile) groupDeliveryView {
	t.Helper()
	if p == f.reader {
		t.Setenv("CODEX_THREAD_ID", groupDeliveryReaderThread)
		defer t.Setenv("CODEX_THREAD_ID", testChatID)
	}
	v, err := p.localTask(t.Context(), f.job.ID, GroupTaskInput{Op: "status", TaskID: f.job.TaskID})
	must(t, err)
	data, err := json.Marshal(v)
	must(t, err)
	var view groupDeliveryView
	must(t, json.Unmarshal(data, &view))
	if bytes.Contains(data, []byte(p.path)) || bytes.Contains(data, []byte(`"bytes":`)) || bytes.Contains(data, []byte("Synthetic document A.")) {
		t.Fatal("status disclosed a path or attachment contents")
	}
	return view
}

func TestGroupDeliveryNeedsEveryReceipt(t *testing.T) {
	for _, state := range []string{"queued", "awaiting_receipt", "awaiting_owner", "awaiting_peer", "refused"} {
		t.Run(state, func(t *testing.T) {
			f := startGroupDelivery(t)
			w, r := f.worker, f.reader
			switch state {
			case "awaiting_receipt":
				deliver(t, historyLink(t, w, r, true))
			case "awaiting_owner":
				must(t, w.policy(r.self.Name, Send))
				deliver(t, historyLink(t, w, r, false))
				// Restore authority to report work without approving this pending transfer.
				must(t, w.policy(r.self.Name, Free))
			case "awaiting_peer", "refused":
				must(t, r.policy(w.self.Name, Both))
				link := historyLink(t, w, r, false)
				deliver(t, link)
				if state == "refused" {
					must(t, r.decide(offeredCopy(t, w, f.file, r).Message.ID, "deny"))
					deliver(t, link)
				}
			}
			if got := offeredCopy(t, w, f.file, r).State; got != state {
				t.Fatalf("receipt state = %s, want %s", got, state)
			}
			f.reject(t)
			if state == "refused" {
				return
			}
			if state == "awaiting_owner" {
				must(t, w.decide(offeredCopy(t, w, f.file, r).Message.ID, "approve"))
			}
			if state == "awaiting_peer" {
				must(t, r.decide(offeredCopy(t, w, f.file, r).Message.ID, "approve"))
			}
			deliver(t, historyLink(t, w, r, false))
			in := f.completion()
			offerChange(t, w, GroupInput{Action: "task", Group: f.job.ID, Task: &in})
			d := f.status(t, w).Delivery
			if d == nil || d.ID != "" || d.PostID != f.file.PostID || d.State != "delivered" || len(d.Deliveries) != 2 {
				t.Fatal("missing group receipts after the outstanding copy settled")
			}
		})
	}
}

func TestGroupDeliveryAudienceGrewBeforeCompletion(t *testing.T) {
	f := startGroupDelivery(t)
	deliver(t, historyLink(t, f.worker, f.reader, false))
	later := newOwned(t, "later")
	offerChange(t, f.lead, GroupInput{Action: "add", Group: f.job.ID, Members: []string{later.self.Name}})
	syncTaskCopies(t, f.lead, f.worker)
	// Every original copy has a receipt. A new audience has not received the file.
	f.reject(t)
	manualTaskStep(t, f.worker, f.job, "progress", nil)
}

func TestGroupDeliveryWaitsForCompleteSequence(t *testing.T) {
	f := startGroupDelivery(t)
	w, r := f.worker, f.reader
	deliver(t, historyLink(t, w, r, false))
	progress := manualTaskStep(t, w, f.job, "progress", nil)
	in := f.completion()
	done := offerChange(t, w, GroupInput{Action: "task", Group: f.job.ID, Task: &in})
	copyTaskEvent(t, w, r, done)
	if s := f.status(t, r); s.State != "in_progress" || s.Reason != "missing_updates" || s.Delivery != nil || s.Summary != nil {
		t.Fatal("an out-of-order completion exposed a result")
	}
	copyTaskEvent(t, w, r, progress)
	view := f.status(t, r)
	if view.State != "completed" || view.Delivery == nil || view.Delivery.ID != offeredCopy(t, w, f.file, r).Message.ID {
		t.Fatal("missing update did not restore the selected file")
	}
}

func TestGroupDeliveryExactOriginal(t *testing.T) {
	f := startGroupDelivery(t)
	w, r := f.worker, f.reader
	deliver(t, historyLink(t, w, r, false))
	fileID := offeredCopy(t, w, f.file, r).Message.ID
	// The same name, size and local storage order cannot select the result.
	must(t, os.WriteFile(filepath.Join(w.path, "share", "totals.md"), []byte("Synthetic document B.\n"), 0600))
	offerChange(t, w, GroupInput{Action: "send", Group: f.job.ID, ReplyTo: f.job.PostID, Text: "Candidate", Files: []string{"totals.md"}})
	syncTaskCopies(t, w, f.lead)
	syncTaskCopies(t, w, r)

	// A valid digest for a different message must not count as this copy.
	for _, tc := range []struct {
		name string
		edit func(*Entry)
	}{
		{"other_recipient", func(e *Entry) { e.Message.To = f.lead.self.Name }},
		{"different_contents", func(e *Entry) { e.Message.Files[0].Bytes = []byte("Synthetic document B.\n") }},
		{"missing_pin", func(e *Entry) { e.PeerFingerprint = "" }},
		{"missing_original", nil},
		{"missing_digest", func(e *Entry) { e.Digest = "" }},
	} {
		t.Run("sent_"+tc.name, func(t *testing.T) {
			editGroupDeliveryCopy(t, w.file("sent", fileID), tc.edit)
			f.reject(t)
		})
	}
	in := f.completion()
	done := offerChange(t, w, GroupInput{Action: "task", Group: f.job.ID, Task: &in})
	syncTaskCopies(t, w, r)
	// The worker's active chat cannot read the reader's own receipt.
	if _, err := r.localTask(t.Context(), f.job.ID, GroupTaskInput{Op: "status", TaskID: f.job.TaskID}); err == nil {
		t.Fatal("linked file read from a different chat")
	}
	want := []FileView{{Name: "totals.md", Size: int64(len(groupDeliveryBody)), SHA256: hash([]byte(groupDeliveryBody))}}
	check := func() {
		t.Helper()
		s := f.status(t, r)
		d := s.Delivery
		if s.State != "completed" || s.DeliveryNotice != "" || d == nil || d.State != "received" || d.ID != fileID || d.PostID != f.file.PostID || len(d.Deliveries) != 0 || !slices.Equal(d.Files, want) {
			t.Fatal("reader lost the exact local file receipt")
		}
	}
	check()
	for _, tc := range []struct {
		name string
		edit func(*Entry)
	}{
		{"missing_original", nil},
		{"missing_digest", func(e *Entry) { e.Digest = "" }},
		{"other_recipient", func(e *Entry) { e.Message.To = f.lead.self.Name }},
		{"different_contents", func(e *Entry) { e.Message.Files[0].Bytes = []byte("Synthetic document B.\n") }},
		{"other_sender_pin", func(e *Entry) { e.PeerFingerprint = hash(f.lead.card().Key) }},
		{"unrelated_task", func(e *Entry) {
			h, body, _ := parseGroup(e.Message.Text)
			h.ReplyTo = randomID()
			e.Message.Text = h.encode(body)
		}},
	} {
		t.Run("received_"+tc.name, func(t *testing.T) {
			editGroupDeliveryCopy(t, r.file("inbox", fileID), tc.edit)
			s := f.status(t, r)
			if s.State != "completed" || s.Summary == nil || s.Summary.PostID != done.PostID || s.Summary.Text != in.Text {
				t.Fatal("unavailable file erased the saved text result")
			}
			if d := s.Delivery; s.DeliveryNotice == "" || d != nil && (d.ID != "" || len(d.Files) != 0 || len(d.Deliveries) != 0 || d.State == "received" || d.State == "delivered") {
				t.Fatal("unverified file or another same-name copy exposed as the result")
			}
		})
	}
	check()
}

func editGroupDeliveryCopy(t *testing.T, path string, edit func(*Entry)) {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	t.Cleanup(func() { must(t, os.WriteFile(path, data, 0600)) })
	if edit == nil {
		must(t, os.Remove(path))
		return
	}
	var entry Entry
	must(t, json.Unmarshal(data, &entry))
	edit(&entry)
	if entry.Digest != "" {
		body, err := json.Marshal(entry.Message)
		must(t, err)
		entry.Digest = hash(body)
	}
	must(t, writeJSON(path, entry))
}

func TestGroupDeliveryInputAndPlainText(t *testing.T) {
	f := startGroupDelivery(t)
	deliver(t, historyLink(t, f.worker, f.reader, false))
	in := f.completion()
	for _, op := range []string{"progress", "block", "finish", "cancel", "assist", "status", "claim"} {
		bad := in
		bad.Op, bad.Evidence = op, ""
		if op == "status" || op == "claim" {
			bad.Text = ""
		}
		if bad.validate() == nil {
			t.Fatal("unexpected file reference on", op)
		}
	}
	reject := func(raw string) {
		t.Helper()
		var out bytes.Buffer
		if err := f.worker.groupCommand(t.Context(), []string{"task", f.job.ID}, strings.NewReader(raw), &out); err == nil || out.Len() != 0 {
			t.Fatal("invalid reference became a completion")
		}
	}
	for _, value := range []string{`""`, `null`, `42`, `"not-an-id"`} {
		reject(`{"op":"complete","text":"Done","evidence":"Checked","task_id":"` + in.TaskID + `","delivery_post_id":` + value + `}`)
	}
	// Pasting a genuine file reference in evidence cannot replace selecting
	// the post explicitly. Appending it must also respect the evidence limit.
	files, err := json.Marshal(offeredCopy(t, f.worker, f.file, f.reader).view().Files)
	must(t, err)
	quoted := in
	quoted.DeliveryPostID = ""
	quoted.Evidence += "\n[PeerFinch group file v1] " + f.file.PostID + " " + hash(files)
	tooLong := in
	tooLong.Evidence = strings.Repeat("x", 2048)
	for _, bad := range []GroupTaskInput{quoted, tooLong} {
		data, err := json.Marshal(bad)
		must(t, err)
		reject(string(data))
	}
	in.DeliveryPostID = ""
	in.Evidence += " Compared totals.md in post " + f.file.PostID + "."
	offerChange(t, f.worker, GroupInput{Action: "task", Group: f.job.ID, Task: &in})
	syncTaskCopies(t, f.worker, f.reader)
	if s := f.status(t, f.reader); s.State != "completed" || s.Delivery != nil {
		t.Fatal("inferred a file from a filename or a post ID in ordinary evidence")
	}
}

func TestGroupDeliverySearch(t *testing.T) {
	f := startGroupDelivery(t)
	w, r := f.worker, f.reader
	deliver(t, historyLink(t, w, r, false))
	q := GroupFindQuery{In: "deliveries", Terms: []string{"TOTals.md"}}
	find := func(p *Profile) []GroupFindMessage {
		t.Helper()
		if p == r {
			t.Setenv("CODEX_THREAD_ID", groupDeliveryReaderThread)
			defer t.Setenv("CODEX_THREAD_ID", testChatID)
		}
		return runGroupFind(t, p, f.job.ID, q).Messages
	}
	// Same filename and size, but the chosen file also has a sibling which
	// must remain out of a targeted lookup.
	share := filepath.Join(w.path, "share")
	chosen := []byte("Synthetic document B.\n")
	must(t, os.WriteFile(filepath.Join(share, "totals.md"), chosen, 0600))
	must(t, os.WriteFile(filepath.Join(share, "PRIVATE_second.csv"), []byte("PRIVATE_1"), 0600))
	f.file = offerChange(t, w, GroupInput{Action: "send", Group: f.job.ID, ReplyTo: f.job.PostID, Text: "PRIVATE_caption", Files: []string{"totals.md", "PRIVATE_second.csv"}})
	must(t, os.WriteFile(filepath.Join(share, "totals.md"), []byte("Synthetic document C.\n"), 0600))
	offerChange(t, w, GroupInput{Action: "send", Group: f.job.ID, ReplyTo: f.job.PostID, Text: "Later draft", Files: []string{"totals.md"}})
	syncTaskCopies(t, w, f.lead)
	syncTaskCopies(t, w, r)
	if len(find(r)) != 0 || len(find(w)) != 0 {
		t.Fatal("draft presented as the assignment result")
	}
	in := f.completion()
	in.Evidence = "PRIVATE_proof"
	offerChange(t, w, GroupInput{Action: "task", Group: f.job.ID, Task: &in})
	syncTaskCopies(t, w, r)
	fileID := offeredCopy(t, w, f.file, r).Message.ID
	for _, p := range []*Profile{w, r} {
		hits := find(p)
		if len(hits) != 1 || hits[0].PostID != f.file.PostID || hits[0].ReplyTo != f.job.TaskID || len(hits[0].Files) != 1 ||
			hits[0].Files[0].SHA256 != hash(chosen) || hits[0].Files[0].Name != "totals.md" {
			t.Fatal("missing selected copy, leaked sibling or matched a different draft")
		}
		if p == w && (hits[0].ReceivedID != "" || len(hits[0].Deliveries) != 2) ||
			p == r && (hits[0].ReceivedID != fileID || len(hits[0].Deliveries) != 0) {
			t.Fatal("lookup must use receipts local to this member")
		}
	}
	if _, err := r.groupAction(t.Context(), GroupInput{Action: "find", Group: f.job.ID, Query: &q}); err == nil {
		t.Fatal("another chat could search for the reader's copy")
	}
	editGroupDeliveryCopy(t, r.file("inbox", fileID), nil)
	if len(find(r)) != 0 {
		t.Fatal("missing selected receipt silently replaced with a draft")
	}
}

// Compare the original task and the filename lookup under the same identity.
func (f groupDeliveryCase) lookup(t *testing.T, p *Profile) (groupDeliveryView, []GroupFindMessage) {
	t.Helper()
	if p != f.reader && p != f.worker {
		thread := "45671234-aabb-1111-2233-0123456789ab"
		if p == f.lead {
			thread = "56781234-aabb-1111-2233-0123456789ab"
		}
		t.Setenv("CODEX_THREAD_ID", thread)
		defer t.Setenv("CODEX_THREAD_ID", testChatID)
		target, err := detectChat("")
		must(t, err)
		must(t, target.remember(p))
	}
	view := f.status(t, p)
	if p == f.reader {
		t.Setenv("CODEX_THREAD_ID", groupDeliveryReaderThread)
		defer t.Setenv("CODEX_THREAD_ID", testChatID)
	}
	g, err := p.findGroup(f.job.ID)
	must(t, err)
	out, err := p.groupFind(t.Context(), g, GroupFindQuery{In: "deliveries", Terms: []string{"totals.md"}})
	must(t, err)
	return view, out.Messages
}

func TestGroupDeliveryAfterLateMemberLeaves(t *testing.T) {
	for _, phase := range []string{"completed", "in_progress"} {
		for _, action := range []string{"leave", "remove"} {
			t.Run(phase+"/"+action, func(t *testing.T) {
				f := startGroupDelivery(t)
				a, b, c := f.lead, f.worker, f.reader
				deliver(t, historyLink(t, b, c, false))
				if phase == "completed" {
					in := f.completion()
					offerChange(t, b, GroupInput{Action: "task", Group: f.job.ID, Task: &in})
					syncTaskCopies(t, b, a)
					syncTaskCopies(t, b, c)
				}
				later := newOwned(t, "later")
				offerChange(t, a, GroupInput{Action: "add", Group: f.job.ID, Members: []string{later.self.Name}})
				for _, dst := range []*Profile{b, c, later} {
					syncTaskCopies(t, a, dst)
				}
				syncTaskCopies(t, b, later)
				if s, hits := f.lookup(t, later); s.State != phase || s.Delivery != nil || len(hits) != 0 {
					t.Fatal("new member should only see the earlier task text")
				}
				if action == "leave" {
					leave := offerChange(t, later, GroupInput{Action: "leave", Group: f.job.ID})
					for _, dst := range []*Profile{a, b, c} {
						copyTaskEvent(t, later, dst, leave)
					}
				} else {
					remove := offerChange(t, a, GroupInput{Action: "remove", Group: f.job.ID, Members: []string{later.self.Name}})
					for _, dst := range []*Profile{b, c, later} {
						copyTaskEvent(t, a, dst, remove)
					}
				}
				// Changes to the audience stop work without authorizing another post
				// or turning a prior, fully delivered result into an unfinished task.
				manualTaskStep(t, b, f.job, "progress", errTaskPhase)
				if _, err := b.claimDispatch(t.Context(), f.job.ID, f.job.TaskID); err == nil {
					t.Fatal("dispatch claim revived")
				}
				if s, hits := f.lookup(t, later); s.Delivery != nil || len(hits) != 0 {
					t.Fatal("departed member gained a file")
				}
				for _, p := range []*Profile{a, b, c} {
					s, hits := f.lookup(t, p)
					if phase == "in_progress" {
						if s.State != "blocked" || s.Reason != "roster_changed" || s.Delivery != nil || len(hits) != 0 {
							t.Error(p.self.Name, "open assignment survived the roster change", s.State, s.Reason)
						}
						continue
					}
					d := s.Delivery
					if s.State != "completed" || d == nil || d.PostID != f.file.PostID || len(hits) != 1 || hits[0].PostID != d.PostID || hits[0].ReplyTo != f.job.TaskID {
						t.Error(p.self.Name, "lost completed assignment", s.State, s.Reason, "hits", len(hits))
					} else if p == b {
						if d.ID != "" || len(d.Deliveries) != 2 || len(hits[0].Deliveries) != 2 {
							t.Error("original audience changed")
						}
					} else if d.ID != offeredCopy(t, b, f.file, p).Message.ID || hits[0].ReceivedID != d.ID {
						t.Error(p.self.Name, "selected a different receipt")
					}
				}
			})
		}
	}
}

// A valid file and final post cannot stand in for a missing checksum on an
// earlier dispatch step. Restoring the saved entry must restore both views.
func TestGroupDeliveryRequiresVerifiedUpdates(t *testing.T) {
	f := startGroupDelivery(t)
	w, r := f.worker, f.reader
	deliver(t, historyLink(t, w, r, false))
	manualTaskStep(t, w, f.job, "progress", nil)
	in := f.completion()
	done := offerChange(t, w, GroupInput{Action: "task", Group: f.job.ID, Task: &in})
	syncTaskCopies(t, w, r)
	g, err := r.findGroup(f.job.ID)
	must(t, err)
	history, err := r.groupHistory(g, "")
	must(t, err)
	ids := map[string]string{}
	for _, m := range history.Messages {
		if m.Task != nil && m.Task.TaskID == f.job.TaskID {
			ids[m.Task.Op] = m.ID
		}
	}
	for _, op := range []string{"accept", "begin", "progress"} {
		if ids[op] == "" {
			t.Fatal("missing fixture update", op)
		}
		t.Run(op, func(t *testing.T) {
			editGroupDeliveryCopy(t, r.file("inbox", ids[op]), func(e *Entry) { e.Digest = "" })
			s, hits := f.lookup(t, r)
			if s.State != "completed" || s.Summary == nil || s.Summary.PostID != done.PostID || s.DeliveryNotice == "" || s.Delivery != nil || len(hits) != 0 {
				t.Fatal("unverified update must hide the file and preserve the saved completion text", s.State, "file", s.Delivery != nil, "hits", len(hits))
			}
		})
		if s, hits := f.lookup(t, r); s.Delivery == nil || s.Delivery.PostID != f.file.PostID || len(hits) != 1 || hits[0].ReceivedID != s.Delivery.ID {
			t.Fatal("restored update did not restore both views", op)
		}
	}
}

// Retrying one logical update under another transport ID must not make
// status and a filename search disagree about a verifiable file.
func TestGroupDeliveryRepeatedUpdates(t *testing.T) {
	f := startGroupDelivery(t)
	w, r := f.worker, f.reader
	deliver(t, historyLink(t, w, r, false))
	manualTaskStep(t, w, f.job, "progress", nil)
	in := f.completion()
	done := offerChange(t, w, GroupInput{Action: "task", Group: f.job.ID, Task: &in})
	syncTaskCopies(t, w, r)
	g, err := r.findGroup(f.job.ID)
	must(t, err)
	events, err := r.visibleGroupEvents(g)
	must(t, err)
	updates := map[string]groupEvent{}
	for _, e := range events {
		if e.Header.Task != nil && e.Header.ReplyTo == f.job.TaskID {
			updates[e.Header.Task.Op] = e
		}
	}
	for _, op := range []string{"accept", "begin", "progress", "complete"} {
		e := updates[op]
		if e.InboxID == "" {
			t.Fatal("missing fixture update", op)
		}
		t.Run(op, func(t *testing.T) {
			var copy Entry
			must(t, readJSON(r.file("inbox", e.InboxID), &copy))
			copy.Message.ID, copy.ReceivedAt = randomID(), copy.ReceivedAt+1
			body, err := json.Marshal(copy.Message)
			must(t, err)
			copy.Digest = hash(body)
			e.InboxID = copy.Message.ID
			path := r.file("inbox", e.InboxID)
			must(t, writeJSON(path, copy))
			must(t, r.indexIncoming(copy))
			t.Cleanup(func() {
				must(t, os.Remove(e.path(r)))
				must(t, os.Remove(path))
			})
			s, hits := f.lookup(t, r)
			if s.State != "completed" || s.Summary == nil || s.Summary.PostID != done.PostID || s.DeliveryNotice == "" || s.Delivery != nil || len(hits) != 0 {
				t.Fatal("ambiguous update must preserve the completion and hide the file in both views", s.State, "file", s.Delivery != nil, "hits", len(hits))
			}
		})
		if s, hits := f.lookup(t, r); s.Delivery == nil || s.Delivery.PostID != f.file.PostID || len(hits) != 1 || hits[0].ReceivedID != s.Delivery.ID {
			t.Fatal("lost the verified original after removing duplicate", op)
		}
	}
}

// A new member receives no earlier file. A new post delivered to the
// wider audience can be selected. Assistance is outside the work sequence.
func TestGroupDeliveryWithAssistant(t *testing.T) {
	f := startGroupDelivery(t)
	a, b, c, helper := f.lead, f.worker, f.reader, newOwned(t, "later")
	deliver(t, historyLink(t, b, c, false))
	offerChange(t, a, GroupInput{Action: "add", Group: f.job.ID, Members: []string{helper.self.Name}})
	for _, p := range []*Profile{b, c, helper} {
		syncTaskCopies(t, a, p)
	}
	syncTaskCopies(t, b, helper)
	f.reject(t)
	assist := manualTaskStep(t, helper, f.job, "assist", nil)
	for _, p := range []*Profile{a, b, c} {
		syncTaskCopies(t, helper, p)
	}
	f.file = offerChange(t, b, GroupInput{Action: "send", Group: f.job.ID, ReplyTo: f.job.TaskID, Text: "Updated after assistance", Files: []string{"totals.md"}})
	for _, p := range []*Profile{a, c, helper} {
		syncTaskCopies(t, b, p)
	}
	in := f.completion()
	offerChange(t, b, GroupInput{Action: "task", Group: f.job.ID, Task: &in})
	check := func(p *Profile) {
		t.Helper()
		s, hits := f.lookup(t, p)
		if s.State != "completed" || s.Delivery == nil || s.Delivery.PostID != f.file.PostID || len(hits) != 1 || hits[0].PostID != f.file.PostID {
			t.Fatal(p.self.Name, "lost the selection after assistance", s.State, "file", s.Delivery != nil, "hits", len(hits))
		}
		if p != b && (hits[0].ReceivedID != s.Delivery.ID || s.Delivery.ID != offeredCopy(t, b, f.file, p).Message.ID) {
			t.Fatal(p.self.Name, "wrong receipt")
		}
	}
	for _, p := range []*Profile{a, c, helper} {
		syncTaskCopies(t, b, p)
		check(p)
	}
	check(b)
	var replay Entry
	must(t, readJSON(c.file("inbox", offeredCopy(t, helper, assist, c).Message.ID), &replay))
	replay.Message.ID, replay.ReceivedAt = randomID(), replay.ReceivedAt+1
	body, err := json.Marshal(replay.Message)
	must(t, err)
	replay.Digest = hash(body)
	must(t, writeJSON(c.file("inbox", replay.Message.ID), replay))
	must(t, c.indexIncoming(replay))
	check(c)
}
