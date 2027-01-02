package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func readPrivateReceiptsTest(t *testing.T, p *Profile, since, before int64, after string) privateReceiptsPage {
	t.Helper()
	args := []string{"as", p.self.Name, "task", "--receipts", "--since", strconv.FormatInt(since, 10), "--before", strconv.FormatInt(before, 10)}
	if after != "" {
		args = append(args, "--after", after)
	}
	var out bytes.Buffer
	// No JSON stdin. A lookup must never enter a posting path.
	must(t, selectAgent(t.Context(), args, nil, &out))
	var page privateReceiptsPage
	must(t, json.Unmarshal(out.Bytes(), &page))
	if page.Self != p.self.Name || page.Since != since || page.Before != before || page.Receipts == nil ||
		!strings.Contains(page.Source, "this chat") || !strings.Contains(page.Source, "private assignments") ||
		!strings.Contains(page.Source, "Never resend") || strings.Contains(out.String(), "PRIVATE_") {
		t.Fatalf("incomplete or unscoped receipt page %s", out.String())
	}
	check := func(data []byte, fields string) map[string]json.RawMessage {
		t.Helper()
		var v map[string]json.RawMessage
		must(t, json.Unmarshal(data, &v))
		if len(v) != len(strings.Fields(fields)) {
			t.Fatalf("wrong fields in %s", data)
		}
		for _, name := range strings.Fields(fields) {
			if v[name] == nil {
				t.Fatalf("missing %s in %s", name, data)
			}
		}
		return v
	}
	keys := "self source_notice since before totals receipts"
	if page.NextAfter != "" {
		keys += " next_after"
	}
	if page.DirectoryUnverified {
		keys += " directory_unverified"
	}
	if page.ReceiverRunning != nil {
		keys += " receiver_running"
	}
	if strings.Contains(page.Source, "Local receiver stopped") != (page.ReceiverRunning != nil && !*page.ReceiverRunning) ||
		strings.Contains(page.Source, "Local receiver state unknown") != (page.ReceiverRunning == nil) {
		t.Fatal("receiver guidance does not match this page's local status", page)
	}
	fields := check(out.Bytes(), keys)
	check(fields["totals"], "check results waiting closed")
	var rows []json.RawMessage
	must(t, json.Unmarshal(fields["receipts"], &rows))
	for i, r := range page.Receipts {
		keys := "section assigned_at peer task_id state assignee_delivery brief_delivered accepted started result_received updated_at next_action"
		if r.State == "cancelled" || r.State == "verified" {
			keys += " decision_delivery"
		}
		check(rows[i], keys)
		if r.AssignedAt < since || r.AssignedAt >= before || r.UpdatedAt < r.AssignedAt || r.NextAction == "" ||
			r.BriefDelivered != (r.AssigneeDelivery == "delivered") || !validID.MatchString(r.TaskID) {
			t.Fatalf("inconsistent receipt %+v", r)
		}
	}
	return page
}

func requireNoPrivateReceipts(t *testing.T, p *Profile) {
	t.Helper()
	page := readPrivateReceiptsTest(t, p, 1, time.Now().UnixMilli()+1, "")
	if len(page.Receipts) != 0 || page.NextAfter != "" || page.Totals != (privateReceiptTotals{}) {
		t.Fatal("count or metadata escaped the requested scope", page)
	}
}

// A transfer offers a single queued item at a time. Tied creation times
// deliberately leave transport order independent of the receipt list.
func deliverReceiptBatch(t *testing.T, a, b *Profile, count int) {
	t.Helper()
	x, y := pipe(t, a, b, false)
	defer x.close()
	defer y.close()
	x.privateTasks, y.privateTasks = true, true
	for range count {
		deliver(t, x)
	}
}

func TestPrivateReceiptsWindowAndLaterReports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chat := identityChat(t)
		a, b, c := newOwned(t, "lin"), newOwned(t, "wang"), newOwned(t, "qing")
		must(t, chat.saveIdentity(a))
		namePeer(t, a, "wang", "local", "PRIVATE_ALIAS")
		requireNoPrivateReceipts(t, a)
		older := privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: "PRIVATE_OLDER"})
		time.Sleep(time.Millisecond)
		since := time.Now().UnixMilli()
		first := privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: "PRIVATE_BRIEF"})
		time.Sleep(time.Millisecond)
		next := privateSendTest(t, a, "qing", PrivateTaskInput{Op: "assign", Text: "PRIVATE_OTHER"})
		time.Sleep(time.Millisecond)
		before := time.Now().UnixMilli()
		privateSendTest(t, a, "qing", PrivateTaskInput{Op: "assign", Text: "PRIVATE_BOUNDARY"})
		// Later updates to the older job do not bring it into this window.
		time.Sleep(15 * time.Hour)
		deliverReceiptBatch(t, a, b, 2)
		for _, root := range []GroupChange{first, older} {
			question := privateSendTest(t, b, "lin", PrivateTaskInput{Op: "clarify", TaskID: root.TaskID, Text: "PRIVATE_QUESTION"})
			deliverPrivateStep(t, b, a, question)
		}
		incoming := privateSendTest(t, c, "lin", PrivateTaskInput{Op: "assign", Text: "PRIVATE_INCOMING"})
		copyTaskEvent(t, c, a, incoming)
		// Keep an unreadable unrelated message out of the task lookup.
		must(t, os.WriteFile(a.file("inbox", randomID()), []byte("PRIVATE_MAIL"), 0600))
		state, other := taskHistoryDisk(t, a), taskHistoryDisk(t, b)
		page := readPrivateReceiptsTest(t, a, since, before, "")
		if page.ReceiverRunning == nil || *page.ReceiverRunning || page.NextAfter != "" || len(page.Receipts) != 2 ||
			page.Totals != (privateReceiptTotals{Check: 2}) {
			t.Fatal("wrong scope or local state", page)
		}
		q, w := page.Receipts[0], page.Receipts[1]
		if q.TaskID != next.TaskID || q.Peer != "qing" || q.AssigneeDelivery != "queued" || q.NextAction != "check_delivery" ||
			w.TaskID != first.TaskID || w.Peer != "wang" || w.AssignedAt != since || w.UpdatedAt < before ||
			!w.BriefDelivered || w.Accepted || w.Started || w.State != "clarifying" || w.NextAction != "review_clarification" {
			t.Fatal("lost original time or next-day question", page)
		}
		if !maps.Equal(state, taskHistoryDisk(t, a)) || !maps.Equal(other, taskHistoryDisk(t, b)) {
			t.Fatal("read changed mail, a task, an approval or a listener")
		}
	})
}

func TestPrivateReceiptsOriginalChatAndLegacyReplay(t *testing.T) {
	chat := identityChat(t)
	a, b := newOwned(t, "lin"), newOwned(t, "wang")
	// This unbound send predates the remembered identity. Replaying it
	// in a bound chat must not claim the original for that chat.
	legacy := PrivateTaskInput{Op: "assign", Text: "PRIVATE_OLD", RequestID: randomID()}
	older := privateSendTest(t, a, "wang", legacy)
	must(t, chat.saveIdentity(a))
	if repeated := privateSendTest(t, a, "wang", legacy); repeated.TaskID != older.TaskID {
		t.Fatal("changed legacy assignment")
	}
	requireNoPrivateReceipts(t, a)
	if single := readReceiptTest(t, a, "wang", older.TaskID, ""); single.TaskID != older.TaskID {
		t.Fatal("old exact receipt unavailable")
	}
	request := PrivateTaskInput{Op: "assign", Text: "PRIVATE_NEW", RequestID: randomID()}
	first := privateSendTest(t, a, "wang", request)
	g, err := a.privateChannel("wang")
	must(t, err)
	path := filepath.Join(a.privateDir(g.latest.Header.ID), "posts", "out-"+first.TaskID+".json")
	var root groupEvent
	must(t, readJSON(path, &root))
	if root.Assignment == nil || strings.Contains(string(reviewBytes(t, path)), chat.Session) ||
		strings.Contains(string(reviewBytes(t, path)), chat.digest()) {
		t.Fatal("missing origin or reusable chat identifier on disk")
	}
	// The older decoder ignores new local event fields. There must be no
	// corresponding wire field for the strict message and header decoders.
	var old struct {
		Header     groupHeader     `json:"header"`
		Deliveries []GroupDelivery `json:"deliveries"`
	}
	must(t, readJSON(path, &old))
	if old.Header.encode(request.Text) != root.Header.encode(request.Text) || len(old.Deliveries) != 1 {
		t.Fatal("old reader cannot reconstruct assignment")
	}
	deliverReceiptBatch(t, a, b, 2)
	id := first.Deliveries[0].ID
	recipient := groupEvent{Header: root.Header, InboxID: id}
	for _, file := range []string{a.file("sent", id), b.file("inbox", id), recipient.path(b)} {
		raw := string(reviewBytes(t, file))
		if strings.Contains(raw, "assignment_origin") || strings.Contains(raw, root.Assignment.Scope) || strings.Contains(raw, chat.digest()) {
			t.Fatal("local origin left the assigning profile")
		}
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "12341234-1234-1234-1234-123412341234")
	second, err := localChat(true)
	must(t, err)
	must(t, second.saveIdentity(a))
	if repeated := privateSendTest(t, a, "wang", request); repeated.TaskID != first.TaskID {
		t.Fatal("request replay created a second task")
	}
	requireNoPrivateReceipts(t, a)
	other := privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: request.Text})
	one := func(want string) {
		t.Helper()
		page := readPrivateReceiptsTest(t, a, 1, time.Now().UnixMilli()+1, "")
		if len(page.Receipts) != 1 || page.Receipts[0].TaskID != want || page.Totals.Closed != 0 {
			t.Fatal("same profile mixed two conversations", page)
		}
	}
	one(other.TaskID)
	t.Setenv("CLAUDE_CODE_SESSION_ID", chat.Session)
	one(first.TaskID)
	// A damaged body in another chat should never be loaded here.
	must(t, os.Remove(a.file("sent", other.Deliveries[0].ID)))
	one(first.TaskID)
}

func TestPrivateReceiptsLostACKAndDecision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, root := receiptOrderPair(t, true)
		from := time.Now().UnixMilli()
		until := from + 1
		get := func(section, next string) privateReceiptRow {
			t.Helper()
			a.enter(t)
			disk := taskHistoryDisk(t, a.Profile)
			page := readPrivateReceiptsTest(t, a.Profile, from, until, "")
			if len(page.Receipts) != 1 || page.Receipts[0].Section != section || page.Receipts[0].NextAction != next ||
				page.Receipts[0].BriefDelivered || !maps.Equal(disk, taskHistoryDisk(t, a.Profile)) {
				t.Fatal("wrong lost-ACK projection or modified files", page)
			}
			return page.Receipts[0]
		}
		if r := get("check", "check_delivery"); r.AssigneeDelivery != "awaiting_receipt" || r.Started {
			t.Fatal("lost ACK overstated delivery")
		}
		must(t, a.cancelByOwner(t.Context(), root.Deliveries[0].ID))
		time.Sleep(12 * time.Hour)
		accepted := receiptOrderStart(t, a, b, root.TaskID)
		if r := get("waiting", "wait_for_result"); !r.Accepted || !r.Started || r.AssigneeDelivery != "cancelled" {
			t.Fatal("stopped retries obscured the start report")
		}
		b.enter(t)
		done := privateSendTest(t, b.Profile, "lin", PrivateTaskInput{Op: "complete", TaskID: root.TaskID, Text: "PRIVATE_RESULT", Evidence: "PRIVATE_EVIDENCE"})
		deliverPrivateStep(t, b.Profile, a.Profile, done)
		g, err := a.privateChannel("wang")
		must(t, err)
		path := filepath.Join(a.privateDir(g.latest.Header.ID), "posts", "in-"+accepted.Deliveries[0].ID+".json")
		must(t, os.Rename(path, path+".late"))
		if r := get("waiting", "wait_for_missing_updates"); r.Accepted || r.Started || r.ResultReceived {
			t.Fatal("noncontiguous updates counted as a result")
		}
		must(t, os.Rename(path+".late", path))
		if r := get("results", "review_result"); !r.ResultReceived || r.UpdatedAt < until || r.AssignedAt != from {
			t.Fatal("later completion missing from original day")
		}
		must(t, a.policy("wang", Send))
		decision := privateSendTest(t, a.Profile, "wang", PrivateTaskInput{Op: "verify", TaskID: root.TaskID, Text: "PRIVATE_DECISION"})
		if r := get("check", "review_verification_approval"); !r.ResultReceived || r.DecisionDelivery != "awaiting_owner" {
			t.Fatal("pending verification hidden")
		}
		must(t, a.decide(decision.Deliveries[0].ID, "approve"))
		get("check", "check_verification_delivery")
		deliverPrivateStep(t, a.Profile, b.Profile, decision)
		if r := get("closed", "none"); !r.ResultReceived || r.DecisionDelivery != "delivered" || r.State != "verified" {
			t.Fatal("verification receipt conflated with brief")
		}
	})
}

func TestPrivateReceiptsPagesAndRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chat := identityChat(t)
		a, b := newOwned(t, "lin"), newOwned(t, "wang")
		newOwned(t, "qing")
		must(t, chat.saveIdentity(a))
		since := time.Now().UnixMilli()
		before := since + 1
		var want []string
		var last GroupChange
		for i := 0; i < 2*followPageSize+1; i++ {
			peer := []string{"wang", "qing"}[i%2]
			last = privateSendTest(t, a, peer, PrivateTaskInput{Op: "assign", Text: "PRIVATE_IDENTICAL"})
			want = append(want, peer+"/"+last.TaskID)
		}
		slices.Sort(want)
		first := readPrivateReceiptsTest(t, a, since, before, "")
		if first.NextAfter == "" || first.Totals != (privateReceiptTotals{Check: len(want)}) || *first.ReceiverRunning {
			t.Fatal("incomplete first page", first)
		}
		reject := func(from, to int64, after string) {
			t.Helper()
			page, err := a.privateReceipts(t.Context(), from, to, after)
			if !errors.Is(err, errPrivateReceiptsCursor) || page.Receipts != nil || page.Totals != (privateReceiptTotals{}) {
				t.Fatalf("stale continuation exposed data %#v %v", page, err)
			}
		}
		_, stamp, _ := strings.Cut(first.NextAfter, ".")
		for _, bad := range []string{"24." + stamp, "012." + stamp, "+12." + stamp, "0." + stamp, "12." + randomID(), "junk"} {
			reject(since, before, bad)
		}
		reject(since-1, before, first.NextAfter)
		reject(since, before+1, first.NextAfter)
		// A new post in another remembered chat changes neither totals nor
		// the continuation of this chat, even inside the same millisecond.
		t.Setenv("CLAUDE_CODE_SESSION_ID", "99991234-1234-1234-1234-123412341234")
		other, err := localChat(true)
		must(t, err)
		must(t, other.saveIdentity(a))
		reject(since, before, first.NextAfter)
		privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: "PRIVATE_UNRELATED"})
		t.Setenv("CLAUDE_CODE_SESSION_ID", chat.Session)
		lock, err := a.endpointLock()
		must(t, err)
		second := readPrivateReceiptsTest(t, a, since, before, first.NextAfter)
		must(t, lock.Close())
		third := readPrivateReceiptsTest(t, a, since, before, second.NextAfter)
		if len(first.Receipts) != followPageSize || len(second.Receipts) != followPageSize || len(third.Receipts) != 1 ||
			!*second.ReceiverRunning || *third.ReceiverRunning || third.NextAfter != "" || second.Totals != first.Totals || third.Totals != first.Totals {
			t.Fatal("page drift on receiver restart")
		}
		var got []string
		for _, page := range []privateReceiptsPage{first, second, third} {
			for _, r := range page.Receipts {
				got = append(got, r.Peer+"/"+r.TaskID)
			}
		}
		if !slices.Equal(want, got) {
			t.Fatal("lost, reordered or doubled tied receipt", got, want)
		}
		must(t, a.policy("wang", Both))
		reject(since, before, first.NextAfter)
		must(t, a.policy("wang", Free))
		deliverReceiptBatch(t, a, b, 14)
		reject(since, before, second.NextAfter)
		page := readPrivateReceiptsTest(t, a, since, before, "")
		if page.Totals != (privateReceiptTotals{Check: 12, Waiting: 13}) {
			t.Fatal("a moving receipt was lost", page)
		}
		time.Sleep(10 * time.Minute)
		reject(since, before, page.NextAfter)
	})
}

func TestPrivateReceiptsOptionsAndBinding(t *testing.T) {
	chat := identityChat(t)
	a := newOwned(t, "lead")
	newOwned(t, "worker")
	must(t, chat.saveIdentity(a))
	privateSendTest(t, a, "worker", PrivateTaskInput{Op: "assign", Text: "PRIVATE_TEST"})
	before := taskHistoryDisk(t, a)
	reject := func(ctx context.Context, args ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := a.privateTaskCommand(ctx, args, nil, &out); err == nil || out.Len() != 0 {
			t.Fatal("unexpected receipt for invalid or unbound request", args)
		}
	}
	args := []string{"--receipts", "--since", "1", "--before", "2"}
	for _, bad := range [][]string{
		{"--receipts"}, {"--receipts", "--since", "1"}, {"worker", "--receipts"},
		{"--receipts", "--before", "2", "--since", "1"},
		{"--receipts", "--since", "1", "--since", "2"},
		{"--receipts", "--since", "2", "--before", "2"},
		{"--receipts", "--since", "3", "--before", "2"},
		append(args, "--after"), append(args, "--after", ""), append(args, "--after", strings.Repeat("0", 81)),
		append(args, "--after", "bad"), append(args, "--wait", "1"), append(args, "--approved"),
	} {
		reject(t.Context(), bad...)
	}
	for _, bad := range []string{"", "+1", "01", "1.0", "-1", "0", " 1", "1 ", "9223372036854775808"} {
		reject(t.Context(), "--receipts", "--since", bad, "--before", "20")
		reject(t.Context(), "--receipts", "--since", "1", "--before", bad)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	reject(ctx, args...)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	reject(t.Context(), args...)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	reject(t.Context(), args...)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "11112222-3333-4444-5555-444433332222")
	reject(t.Context(), args...)
	if !maps.Equal(before, taskHistoryDisk(t, a)) {
		t.Fatal("invalid list wrote to the profile")
	}
}

func TestPrivateReceiptsPinnedGrant(t *testing.T) {
	chat := identityChat(t)
	a := newOwned(t, "lead")
	must(t, chat.saveIdentity(a))
	b, err := initProfile(t.TempDir(), "worker")
	must(t, err)
	must(t, a.add(b.card()))
	root := privateSendTest(t, a, "worker", PrivateTaskInput{Op: "assign", Text: "PRIVATE_PINNED"})
	seen := func(id string) {
		t.Helper()
		page := readPrivateReceiptsTest(t, a, 1, time.Now().UnixMilli()+1, "")
		if len(page.Receipts) != 1 || page.Receipts[0].TaskID != id {
			t.Fatal("missing or foreign assignment", page)
		}
	}
	seen(root.TaskID)
	must(t, a.policy("worker", Blocked))
	requireNoPrivateReceipts(t, a)
	other, err := initProfile(t.TempDir(), "worker")
	must(t, err)
	must(t, writeJSON(a.file("contacts", "worker"), Contact{other.card(), Free}))
	requireNoPrivateReceipts(t, a)
	must(t, os.Remove(a.file("contacts", "worker")))
	requireNoPrivateReceipts(t, a)
	remote := cloudCard(t, "remote")
	d := readyRemoteDirectory(t, a, remote, nil)
	linked := privateSendTest(t, a, "remote", PrivateTaskInput{Op: "assign", Text: "PRIVATE_LINKED"})
	seen(linked.TaskID)
	clock, device := d.Synced, d.Device
	for _, change := range []string{"expired", "device", "signed out"} {
		d.Synced, d.Device = clock, device
		switch change {
		case "expired":
			d.Synced -= cloudLease.Milliseconds() + 1
		case "device":
			d.Device = randomID()
		case "signed out":
			must(t, os.Remove(filepath.Join(a.owner, credentialPath)))
		}
		must(t, writeJSON(filepath.Join(a.owner, directoryPath), d))
		requireNoPrivateReceipts(t, a)
	}
	// Same name and key under a distinct directory account and device.
	readyRemoteDirectory(t, a, remote, nil)
	requireNoPrivateReceipts(t, a)
}

func TestPrivateReceiptsOriginalIntegrity(t *testing.T) {
	chat := identityChat(t)
	a := newOwned(t, "lead")
	newOwned(t, "worker")
	must(t, chat.saveIdentity(a))
	root := privateSendTest(t, a, "worker", PrivateTaskInput{Op: "assign", Text: "PRIVATE_ORIGINAL"})
	g, err := a.privateChannel("worker")
	must(t, err)
	path := filepath.Join(a.privateDir(g.latest.Header.ID), "posts", "out-"+root.TaskID+".json")
	var event groupEvent
	must(t, readJSON(path, &event))
	mailPath := a.file("sent", root.Deliveries[0].ID)
	var sent Entry
	must(t, readJSON(mailPath, &sent))
	reject := func() {
		t.Helper()
		var out bytes.Buffer
		if err := a.privateTaskCommand(t.Context(), []string{"--receipts", "--since", "1", "--before", strconv.FormatInt(time.Now().UnixMilli()+1, 10)}, nil, &out); err == nil || out.Len() != 0 {
			t.Fatal("invalid local proof exposed a partial page or counts")
		}
	}
	// The signed index time cannot be moved just outside the window.
	bad := event
	bad.At += time.Hour.Milliseconds()
	must(t, writeJSON(path, bad))
	reject()
	bad = event
	m := *bad.Assignment
	m.Signature = []byte("not a valid marker")
	bad.Assignment = &m
	must(t, writeJSON(path, bad))
	reject()
	must(t, writeJSON(path, event))
	// A replacement brief with a new, internally consistent digest cannot
	// substitute for the one assigned from this particular conversation.
	replacement := sent
	replacement.Message.Text += " replacement"
	data, err := json.Marshal(replacement.Message)
	must(t, err)
	replacement.Digest = hash(data)
	must(t, writeJSON(mailPath, replacement))
	reject()
	must(t, writeJSON(mailPath, sent))
	duplicate := filepath.Join(filepath.Dir(path), "duplicate.json")
	must(t, writeJSON(duplicate, event))
	reject()
	must(t, os.Remove(duplicate))
	must(t, os.Remove(mailPath))
	reject()
}

func TestPrivateReceiptsChangedDuringRead(t *testing.T) {
	for _, change := range []string{"chat", "policy", "owner", "blocked", "contact"} {
		t.Run(change, func(t *testing.T) {
			chat := identityChat(t)
			a := newOwned(t, "lead")
			must(t, chat.saveIdentity(a))
			peer, err := initProfile(t.TempDir(), "worker")
			must(t, err)
			must(t, a.add(peer.card()))
			privateSendTest(t, a, "worker", PrivateTaskInput{Op: "assign", Text: "PRIVATE_ASSIGNED"})
			var changed bool
			ctx := &receiptArrivalContext{Context: t.Context(), remaining: 5, arrive: func() {
				changed = true
				switch change {
				case "chat":
					t.Setenv("CLAUDE_CODE_SESSION_ID", "12341234-1234-1234-1234-123412341234")
					other, err := localChat(true)
					must(t, err)
					must(t, other.saveIdentity(a))
				case "policy":
					must(t, a.policy("worker", Send))
				case "owner":
					account, err := loadOwner(a.owner)
					must(t, err)
					account.ID = randomID()
					must(t, account.save(a.owner))
				case "blocked":
					must(t, a.policy("worker", Blocked))
				case "contact":
					must(t, os.Remove(a.file("contacts", "worker")))
				}
			}}
			page, err := a.privateReceipts(ctx, 1, time.Now().UnixMilli()+1, "")
			if !changed || err == nil || page.Receipts != nil || page.Totals != (privateReceiptTotals{}) {
				t.Fatal("read crossed a change of scope", page, err)
			}
		})
	}
}

func TestPrivateReceiptsApprovalExpiryAndInterruptedQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chat := identityChat(t)
		a := newOwned(t, "lead")
		newOwned(t, "worker")
		must(t, chat.saveIdentity(a))
		start := time.Now().UnixMilli()
		lost := privateSendTest(t, a, "worker", PrivateTaskInput{Op: "assign", Text: "PRIVATE_INTERRUPTED"})
		must(t, os.Remove(a.file("outbox", lost.Deliveries[0].ID)))
		must(t, a.policy("worker", Send))
		time.Sleep(time.Millisecond)
		pending := privateSendTest(t, a, "worker", PrivateTaskInput{Op: "assign", Text: "PRIVATE_APPROVAL"})
		stop := time.Now().UnixMilli() + 1
		for _, state := range []string{"awaiting_owner", "expired"} {
			if state == "expired" {
				time.Sleep(24 * time.Hour)
			}
			old := taskHistoryDisk(t, a)
			page := readPrivateReceiptsTest(t, a, start, stop, "")
			if page.Totals != (privateReceiptTotals{Check: 2}) || len(page.Receipts) != 2 ||
				page.Receipts[0].TaskID != pending.TaskID || page.Receipts[0].AssigneeDelivery != state ||
				(page.Receipts[0].NextAction == "review_approval") != (state == "awaiting_owner") ||
				page.Receipts[1].AssigneeDelivery != "interrupted" || page.Receipts[1].BriefDelivered ||
				!maps.Equal(old, taskHistoryDisk(t, a)) {
				t.Fatal("inactive approvals or queues were actionable or changed", page)
			}
		}
	})
}

func TestPrivateReceiptsUseCommittedSendTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chat := identityChat(t)
		a := newOwned(t, "lead")
		newOwned(t, "worker")
		must(t, chat.saveIdentity(a))
		g, err := a.privateChannel("worker")
		must(t, err)
		input, err := (PrivateTaskInput{Op: "assign", Text: "PRIVATE_WAITING"}).task("worker")
		must(t, err)
		release, err := a.tryLockOutbox()
		must(t, err)
		begin := time.Now().UnixMilli()
		var root GroupChange
		done := make(chan error, 1)
		go func() {
			var err error
			root, err = a.privatePost(t.Context(), g, input, "")
			done <- err
		}()
		synctest.Wait()
		time.Sleep(2 * time.Second)
		release()
		must(t, <-done)
		sent, ok := a.verifiedMail("sent", root.Deliveries[0].ID)
		if !ok || sent.Message.Created <= begin {
			t.Fatal("fixture did not span a write delay")
		}
		at := sent.Message.Created
		early := readPrivateReceiptsTest(t, a, begin, at, "")
		actual := readPrivateReceiptsTest(t, a, at, at+1, "")
		if len(early.Receipts) != 0 || len(actual.Receipts) != 1 || actual.Receipts[0].AssignedAt != at || actual.Receipts[0].UpdatedAt != at {
			t.Fatal("queued assignment used the pre-lock time", early, actual)
		}
	})
}

func TestPrivateReceiptsACKDuringRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chat := identityChat(t)
		a, b := newOwned(t, "lin"), newOwned(t, "wang")
		must(t, chat.saveIdentity(a))
		job := privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: "PRIVATE_ASSIGNMENT"})
		// The receiver replaces the queued copy after it was projected by
		// the reducer but before the exact receipt is checked.
		var arrived bool
		ctx := &receiptArrivalContext{Context: t.Context(), remaining: 6, arrive: func() {
			deliverPrivateStep(t, a, b, job)
			arrived = true
		}}
		page, err := a.privateReceipts(ctx, 1, time.Now().UnixMilli()+1, "")
		must(t, err)
		if !arrived || page.Totals != (privateReceiptTotals{Waiting: 1}) || len(page.Receipts) != 1 ||
			!page.Receipts[0].BriefDelivered || page.Receipts[0].NextAction != "wait_for_confirmation" {
			t.Fatal("mixed a fresh ACK with stale delivery metadata", page)
		}
	})
}

func TestPrivateReceiptsAfterOvernightShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chat := identityChat(t)
		lead := newOwned(t, "lead")
		newOwned(t, "localdesk")
		must(t, chat.saveIdentity(lead))
		check := func(warning bool, count int) {
			t.Helper()
			reopened, err := namedProfile("lead")
			must(t, err)
			page := readPrivateReceiptsTest(t, reopened, 1, time.Now().UnixMilli()+1, "")
			if page.DirectoryUnverified != warning || strings.Contains(page.Source, "Entire cross-device assignments may be missing") != warning ||
				len(page.Receipts) != count || page.Totals != (privateReceiptTotals{Check: count}) {
				t.Fatalf("directory warning=%v, count=%d, got %+v", warning, count, page)
			}
			if warning {
				for _, r := range page.Receipts {
					if r.Peer != "localdesk" {
						t.Fatal("stale assignment exposed")
					}
				}
			}
		}
		check(false, 0)
		lock := filepath.Join(lead.path, endpointLockFile)
		must(t, os.Mkdir(lock, 0700))
		if page := readPrivateReceiptsTest(t, lead, 1, time.Now().UnixMilli()+1, ""); page.ReceiverRunning != nil {
			t.Fatal("unavailable receiver status reported as known")
		}
		must(t, os.Remove(lock))
		remote := cloudCard(t, "remotedesk")
		d := readyRemoteDirectory(t, lead, remote, nil)
		privateSendTest(t, lead, "remotedesk", PrivateTaskInput{Op: "assign", Text: "PRIVATE_REMOTE"})
		check(false, 1)
		time.Sleep(15 * time.Hour)
		check(true, 0)
		privateSendTest(t, lead, "localdesk", PrivateTaskInput{Op: "assign", Text: "PRIVATE_LOCAL"})
		check(true, 1)
		d.Synced = time.Now().UnixMilli()
		must(t, writeJSON(filepath.Join(lead.owner, directoryPath), d))
		check(false, 2)
	})
}
