package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestReceivedPageReceiptOrder(t *testing.T) {
	for _, filesOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("filesOnly=%t", filesOnly), func(t *testing.T) {
			a, b := friends(t)
			id := func(i int) string { return fmt.Sprintf("%032x", i) }
			save := func(i int, sent, received int64) {
				t.Helper()
				storePageEntry(t, a, "inbox", Entry{State: "received", PeerFingerprint: hash(b.card().Key), ReceivedAt: received,
					Message: Message{ID: id(i), From: "wang", To: "lin", Created: sent, Text: "Same note",
						Files: []Attachment{{Name: "report.txt", Bytes: bytes.Repeat([]byte("x"), 8192)}}}})
			}
			// Sender time runs backwards. All 40 arrivals tie at the page boundary.
			for i := 1; i <= 40; i++ {
				save(i, int64(1000-i), 100)
			}
			save(97, 2000, 90)
			save(98, 80, 0) // Legacy receipt without a local timestamp.
			page := func(before string, start, end int, next string) {
				t.Helper()
				h, err := a.receivedPage("wang", before, filesOnly)
				must(t, err)
				if h.Source != Notice || h.Messages == nil || len(h.Messages) != end-start+1 || h.NextBefore != next {
					t.Fatalf("wrong page after %q: %+v", before, h)
				}
				for i, v := range h.Messages {
					if v.ID != id(start+i) || v.Created != 100 || len(v.Files) != 1 || v.LinkedReplyCount != nil ||
						(filesOnly && v.Text != "") || (!filesOnly && v.Text != "Same note") {
						t.Fatal("incorrect local order, time or file projection", v)
					}
				}
			}
			page("", 21, 40, id(21))
			save(41, 1, 101)
			save(42, 2, 100)
			page(id(21), 1, 20, id(1))
			h, err := a.receivedPage("wang", id(1), filesOnly)
			must(t, err)
			if len(h.Messages) != 2 || h.NextBefore != "" || h.Messages[0].ID != id(98) || h.Messages[0].Created != 80 ||
				h.Messages[1].ID != id(97) || h.Messages[1].Created != 90 {
				t.Fatal("missed the earliest receipts", h)
			}
			page(id(98), 1, 0, "")
			// Projected headers can look legitimate even if the attachment changed.
			// Neither a damaged cursor nor a phantom next page may be returned.
			for _, i := range []int{97, 98} {
				path := a.file("inbox", id(i))
				var e Entry
				must(t, readJSON(path, &e))
				e.Message.Files[0].Bytes[4000] ^= 1
				must(t, writeJSON(path, e))
				if _, err := a.receivedPage("wang", id(i), filesOnly); !errors.Is(err, errReceivedCursor) {
					t.Fatal("accepted a damaged cursor", err)
				}
				if _, err := a.receivedHistory("wang", id(i)); !errors.Is(err, errReceivedLookup) {
					t.Fatal("returned damaged attachment metadata", err)
				}
			}
			page(id(21), 1, 20, "")
		})
	}
}

func TestReceivedHistoryPreservesReplies(t *testing.T) {
	a, b := friends(t)
	x, y := replyPipe(t, a, b)
	q, err := a.queue("wang", "Send the report?", nil)
	must(t, err)
	deliver(t, x)
	must(t, os.WriteFile(filepath.Join(b.path, "share", "report.txt"), []byte("synthetic"), 0600))
	reply, err := b.queueDirect(t.Context(), "lin", "", "Keep this note out of file lists.", []string{"report.txt"}, q.Message.ID)
	must(t, err)
	deliver(t, y)
	plain, err := b.queue("lin", "Any changes?", nil)
	must(t, err)
	deliver(t, y)
	want := a.log("wang", 20, true)
	before := len(a.wakes)
	h, err := a.receivedPage("wang", "", false)
	must(t, err)
	if h.Source != Notice || len(h.Messages) != 2 || !reflect.DeepEqual(want, h.Messages) {
		t.Fatal("received history changed the original inbox presentation", h)
	}
	one, err := a.receivedHistory("wang", reply.Message.ID)
	must(t, err)
	if len(one.Messages) != 1 || one.NextBefore != "" || one.Source != Notice {
		t.Fatal("unexpected exact lookup", one)
	}
	v := one.Messages[0]
	if v.ID != reply.Message.ID || v.ReplyTo != q.Message.ID || !v.Replies || v.Direction != "incoming" || v.State != "received" ||
		v.Notice != Notice || v.Text != reply.Message.Text || v.LinkedReplyCount != nil || len(v.Files) != 1 {
		t.Fatal("lost direct reply fields", v)
	}
	files, err := a.receivedPage("wang", "", true)
	must(t, err)
	v.Text = ""
	if len(files.Messages) != 1 || !reflect.DeepEqual(files.Messages[0], v) || files.NextBefore != "" {
		t.Fatal("file list lost reply metadata or displayed a comment", files)
	}
	if _, err := a.receivedPage("wang", plain.Message.ID, true); !errors.Is(err, errReceivedCursor) {
		t.Fatal("accepted a text-only cursor for files", err)
	}
	if !reflect.DeepEqual(want, a.log("wang", 20, true)) || len(a.wakes) != before ||
		len(names(filepath.Join(a.path, "outbox"))) != 0 || len(names(filepath.Join(a.path, "pending"))) != 0 {
		t.Fatal("looking up received mail consumed, queued or announced mail")
	}
	// Losing our original question does not delete the incoming attachment.
	must(t, os.Remove(a.file("sent", q.Message.ID)))
	files, err = a.receivedPage("wang", "", true)
	must(t, err)
	if len(files.Messages) != 1 || files.Messages[0].ID != reply.Message.ID || files.Messages[0].Text != "" || files.Messages[0].ReplyTo != "" {
		t.Fatal("unresolved parent exposed as a valid link", files)
	}
}

func TestReceivedPageKeepsCheckEvidence(t *testing.T) {
	f := localChecks(t)
	sha := hash([]byte("fixture"))
	q := f.ask(t, "Is the retry safe?", sha)
	id := q.Message.ID
	in := checkInput{Text: "Line 2 changes the key.", Verdict: "block", SHA256: sha}
	reply, err := f.b.writeCheck(t.Context(), f.code, "reply", id, in)
	must(t, err)
	deliver(t, f.y)
	h, err := f.a.receivedHistory(f.b.self.Name, reply.Message.ID)
	must(t, err)
	if len(h.Messages) != 1 || !h.Messages[0].LocalCheck || h.Messages[0].ReplyTo != id || h.Messages[0].Verdict != "block" {
		t.Fatal("check reply lost its original identity", h)
	}
	page, err := f.b.receivedPage(f.a.self.Name, "", false)
	must(t, err)
	if len(page.Messages) != 1 || !page.Messages[0].LocalCheck || page.Messages[0].ID != id {
		t.Fatal("lost the incoming check", page)
	}
	raw, err := json.Marshal([]History{h, page})
	must(t, err)
	for _, secret := range []string{sha, f.code, q.Message.Check.Pair, q.Message.Check.Version} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("exposed check internals")
		}
	}
}

func TestReceivedPageRejectsOtherContexts(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, b, "Release", "lin")
	copyTaskEvent(t, b, a, room)
	must(t, os.WriteFile(filepath.Join(b.path, "share", "team.txt"), []byte("group"), 0600))
	post, err := b.changeGroup(GroupInput{Action: "send", Group: room.ID, Text: "Group update", Files: []string{"team.txt"}})
	must(t, err)
	copyTaskEvent(t, b, a, post)
	task := privateSendTest(t, b, "lin", PrivateTaskInput{Op: "assign", Text: "Separate assignment"})
	copyTaskEvent(t, b, a, task)
	bad := []string{"../invalid", randomID(), room.Deliveries[0].ID, post.Deliveries[0].ID, task.Deliveries[0].ID}
	base := Entry{PeerFingerprint: hash(b.card().Key), State: "received",
		Message: Message{From: "wang", To: "lin", ID: randomID(), Text: "Direct",
			Files: []Attachment{{Name: "plan.txt", Bytes: []byte("draft")}}}}
	only := storePageEntry(t, a, "inbox", base)
	for _, change := range []func(*Entry){
		func(e *Entry) { e.Message.From = "other" },
		func(e *Entry) { e.Message.To = "other" },
		func(e *Entry) { e.PeerFingerprint = "" },
		func(e *Entry) { e.PeerFingerprint = hash([]byte("former key")) },
		func(e *Entry) { e.Message.From, e.Message.To = "lin", "wang" },
		func(e *Entry) { e.State = "awaiting_owner" },
		func(e *Entry) { e.Historical = true },
		func(e *Entry) { e.Message.Text = groupPrefix + "unrecognized" },
	} {
		e := base
		e.Message.ID = randomID()
		change(&e)
		bad = append(bad, storePageEntry(t, a, "inbox", e))
	}
	// A plausible header alone does not establish a valid original message.
	for _, data := range []string{"{", "{}"} {
		id := randomID()
		must(t, os.WriteFile(a.file("inbox", id), []byte(data), 0600))
		bad = append(bad, id)
	}
	missing := base
	missing.Message.ID = randomID()
	must(t, writeJSON(a.file("inbox", missing.Message.ID), missing))
	bad = append(bad, missing.Message.ID)
	wrongName := randomID()
	original, err := os.ReadFile(a.file("inbox", only))
	must(t, err)
	must(t, os.WriteFile(a.file("inbox", wrongName), original, 0600))
	bad = append(bad, wrongName)
	for _, id := range bad {
		if _, err := a.receivedHistory("wang", id); !errors.Is(err, errReceivedLookup) {
			t.Fatal("accepted unrelated or invalid ID", id, err)
		}
	}
	for _, filesOnly := range []bool{false, true} {
		for _, id := range bad {
			if _, err := a.receivedPage("wang", id, filesOnly); !errors.Is(err, errReceivedCursor) {
				t.Fatal("accepted unrelated or invalid cursor", id, err)
			}
		}
		h, err := a.receivedPage("wang", "", filesOnly)
		must(t, err)
		if len(h.Messages) != 1 || h.Messages[0].ID != only || h.NextBefore != "" {
			t.Fatal("leaked a non-direct or damaged record", h)
		}
	}
}

func TestReceivedPageSameDisplayName(t *testing.T) {
	target := identityChat(t)
	a, b, c := newOwned(t, "builder"), newOwned(t, "review"), newOwned(t, "another")
	must(t, target.saveIdentity(a))
	ownName(t, b, "复核")
	ownName(t, c, "复核")
	if _, err := a.resolvePeer("复核"); !errors.Is(err, errAmbiguous) {
		t.Fatal("two local contacts share a name", err)
	}
	store := func(from, to *Profile) string {
		return storePageEntry(t, to, "inbox", Entry{State: "received", PeerFingerprint: hash(from.card().Key),
			Message: Message{ID: randomID(), From: from.self.Name, To: to.self.Name, Text: "Ready?"}})
	}
	want, other, foreign := store(b, a), store(c, a), store(b, c)
	h, err := a.receivedPage("review", "", false)
	must(t, err)
	if len(h.Messages) != 1 || h.Messages[0].ID != want || h.Messages[0].DisplayName != "复核" || h.Messages[0].From != "review" {
		t.Fatal("mixed identities sharing a display name", h)
	}
	for _, id := range []string{other, foreign} {
		if _, err := a.receivedHistory("review", id); !errors.Is(err, errReceivedLookup) {
			t.Fatal("accepted another contact or profile", id, err)
		}
		if _, err := a.receivedPage("review", id, false); !errors.Is(err, errReceivedCursor) {
			t.Fatal("accepted a cursor from another contact or profile", id, err)
		}
	}
}

func TestReceivedPageRechecksPermission(t *testing.T) {
	a, b := friends(t)
	pin := hash(b.card().Key)
	id := storePageEntry(t, a, "inbox", Entry{State: "received", PeerFingerprint: pin,
		Message: Message{ID: randomID(), From: "wang", To: "lin", Text: "Ready?"}})
	// Simulate the policy changing after the scan, before returning the page.
	scanned, err := a.receivedHistory("wang", id)
	must(t, err)
	scanned.NextBefore = id
	rejected := func() {
		t.Helper()
		if h, err := a.confirmReceived("wang", pin, scanned); !errors.Is(err, errReceivedLookup) || !reflect.DeepEqual(h, History{}) {
			t.Fatal("returned stale messages or cursor", h, err)
		}
		if _, err := a.receivedHistory("wang", id); !errors.Is(err, errReceivedLookup) {
			t.Fatal("exact lookup disclosed the previous conversation", err)
		}
	}
	must(t, a.policy("wang", Blocked))
	rejected()
	if _, err := a.receivedPage("wang", "", false); !errors.Is(err, errReceivedLookup) {
		t.Fatal("listed a blocked peer", err)
	}
	replacement, err := initProfile(t.TempDir(), "wang")
	must(t, err)
	must(t, writeJSON(a.file("contacts", "wang"), Contact{replacement.card(), Free}))
	rejected()
	h, err := a.receivedPage("wang", "", false)
	must(t, err)
	if len(h.Messages) != 0 || h.NextBefore != "" {
		t.Fatal("matched the handle but not the key", h)
	}
	if _, err := a.receivedPage("wang", id, false); !errors.Is(err, errReceivedCursor) {
		t.Fatal("accepted a cursor from the former key", err)
	}
}

func TestReceivedPageUnavailableFolder(t *testing.T) {
	a, b := friends(t)
	id := storePageEntry(t, a, "inbox", Entry{State: "received", PeerFingerprint: hash(b.card().Key),
		Message: Message{ID: randomID(), From: "wang", To: "lin", Text: "Ready?"}})
	dir := filepath.Join(a.path, "inbox")
	must(t, os.Rename(dir, dir+".old"))
	unavailable := func() {
		t.Helper()
		if _, err := a.receivedPage("wang", "", false); err == nil || strings.Contains(err.Error(), a.path) {
			t.Fatal("unavailable inbox treated as empty or leaked local path", err)
		}
		if _, err := a.receivedHistory("wang", id); err == nil || strings.Contains(err.Error(), a.path) {
			t.Fatal("followed an unavailable inbox", err)
		}
	}
	unavailable()
	if os.Symlink(dir+".old", dir) == nil {
		unavailable()
		must(t, os.Remove(dir))
	}
	must(t, os.Mkdir(dir, 0700))
	if os.Symlink(filepath.Join(dir+".old", id+".json"), a.file("inbox", id)) == nil {
		if _, err := a.receivedHistory("wang", id); !errors.Is(err, errReceivedLookup) {
			t.Fatal("followed a symlinked message", err)
		}
		h, err := a.receivedPage("wang", "", false)
		must(t, err)
		if len(h.Messages) != 0 {
			t.Fatal("listed a symlinked message")
		}
	}
}

func TestReceivedHistoryCLIAndMCP(t *testing.T) {
	a, b := friends(t)
	id := func(i int) string { return fmt.Sprintf("%032x", i) }
	pin := hash(b.card().Key)
	parent := storePageEntry(t, a, "sent", Entry{PeerFingerprint: pin, State: "delivered",
		Message: Message{ID: randomID(), From: "lin", To: "wang", Text: "Ready?"}})
	for i := 1; i <= 22; i++ {
		m := Message{ID: id(i), From: "wang", To: "lin", Created: 42, Text: fmt.Sprintf("Private note %d", i)}
		if i <= 21 {
			m.Files = []Attachment{{Name: "draft.txt", Bytes: []byte("file content")}}
		}
		if i == 1 {
			m.ReplyTo = parent
		}
		storePageEntry(t, a, "inbox", Entry{PeerFingerprint: pin, State: "received", ReceivedAt: 100, Message: m})
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	read := func(args []string, query map[string]any) History {
		t.Helper()
		var out bytes.Buffer
		must(t, a.liveProfileCommand(t.Context(), append([]string{"history", "@wang"}, args...), nil, &out))
		query["peer"] = "wang"
		var cli, remote History
		must(t, json.Unmarshal(out.Bytes(), &cli))
		must(t, invoke(t.Context(), client, "history", query, &remote))
		if !reflect.DeepEqual(cli, remote) || cli.Source != Notice {
			t.Fatal("CLI and MCP disagree", cli, remote)
		}
		return cli
	}
	for _, mode := range []struct {
		flag, field string
		last        int
	}{
		{"--received", "received", 22},
		{"--received-files", "received_files", 21},
	} {
		newer := read([]string{mode.flag}, map[string]any{mode.field: true})
		if len(newer.Messages) != 20 || newer.NextBefore != id(mode.last-19) {
			t.Fatal("wrong first page", mode, newer)
		}
		older := read([]string{mode.flag, newer.NextBefore}, map[string]any{mode.field: true, "before": newer.NextBefore})
		if len(older.Messages) != mode.last-20 || older.NextBefore != "" {
			t.Fatal("wrong second page", mode, older)
		}
		for i, v := range append(older.Messages, newer.Messages...) {
			if v.ID != id(i+1) || v.Created != 100 || v.Direction != "incoming" || v.LinkedReplyCount != nil {
				t.Fatal("lost, duplicated or misclassified a message", v)
			}
			if mode.field == "received_files" {
				if v.Text != "" || len(v.Files) != 1 || v.Files[0].Name != "draft.txt" {
					t.Fatal("file list revealed text or dropped metadata", v)
				}
			} else if v.Text != fmt.Sprintf("Private note %d", i+1) {
				t.Fatal("missing original text", v)
			}
		}
		if older.Messages[0].ReplyTo != parent {
			t.Fatal("lost the attachment reply", older)
		}
	}
	one := read([]string{"--received-id", id(1)}, map[string]any{"received_id": id(1)})
	if len(one.Messages) != 1 || one.NextBefore != "" || one.Messages[0].Text != "Private note 1" ||
		one.Messages[0].ID != id(1) || one.Messages[0].ReplyTo != parent || len(one.Messages[0].Files) != 1 {
		t.Fatal("could not recover the earlier message and its comment", one)
	}
}

func TestReceivedHistoryInvalidOptions(t *testing.T) {
	a, b := friends(t)
	pin := hash(b.card().Key)
	sent := storePageEntry(t, a, "sent", Entry{State: "delivered", PeerFingerprint: pin,
		Message: Message{ID: randomID(), From: "lin", To: "wang", Text: "Sent"}})
	note := storePageEntry(t, a, "inbox", Entry{State: "received", PeerFingerprint: pin,
		Message: Message{ID: randomID(), From: "wang", To: "lin", Text: "Received"}})
	for _, args := range [][]string{
		{"history", "--received"}, {"history", "--received-files"}, {"history", "--received-id", note},
		{"history", "wang", "--received", ""}, {"history", "wang", "--received-files", ""},
		{"history", "wang", "--received-id"}, {"history", "wang", "--received-id", ""},
		{"history", "wang", "--received-id", sent}, {"history", "wang", "--received-id", note, note},
		{"history", "wang", "--received", sent}, {"history", "wang", "--received-files", note},
		{"history", "wang", "--received", "--sent"}, {"history", "wang", "--received-files", "--received"},
		{"history", "wang", "--sent-files", "--received-files"}, {"history", "wang", note},
		{"history", "wang", note, "--received"}, {"history", "wang", "--received", note, note},
		{"inbox", "wang", "--received"}, {"inbox", "wang", "--received-files"}, {"inbox", "wang", "--received-id", note},
	} {
		var out bytes.Buffer
		if err := a.liveProfileCommand(t.Context(), args, nil, &out); err == nil || out.Len() != 0 {
			t.Errorf("accepted invalid CLI query or returned partial mail: %v", args)
		}
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	reject := func(tool string, args map[string]any) {
		t.Helper()
		var out History
		if err := invoke(t.Context(), client, tool, args, &out); err == nil || len(out.Messages) != 0 {
			t.Errorf("accepted invalid MCP query: %s %v", tool, args)
		}
	}
	for _, args := range []map[string]any{
		{"peer": "wang", "receivedFiles": true}, {"peer": "wang", "receivedId": note},
		{"peer": "wang", "received_id": ""}, {"peer": "wang", "received_id": nil},
		{"peer": "wang", "received_id": sent}, {"peer": "wang", "received_id": note, "before": note},
		{"peer": "wang", "received": true, "received_files": true}, {"peer": "wang", "received_files": true, "before": note},
	} {
		reject("history", args)
	}
	for filter, value := range map[string]any{"received": true, "received_files": true, "received_id": note} {
		reject("inbox", map[string]any{"peer": "wang", filter: value})
		reject("history", map[string]any{filter: value})
		for _, invalid := range []any{nil, false, "true", 1} {
			reject("history", map[string]any{"peer": "wang", filter: invalid})
		}
		for extra, v := range map[string]any{
			"sent": true, "sent_files": true, "sent_id": sent, "after": note, "reply_to": sent,
			"limit": 0, "mine": false, "wake": false, "wait_seconds": 0,
		} {
			reject("history", map[string]any{"peer": "wang", filter: value, extra: v})
		}
		if filter != "received_id" {
			reject("history", map[string]any{"peer": "wang", filter: true, "received_id": note})
			for _, cursor := range []any{"", nil, sent, "../bad", randomID()} {
				reject("history", map[string]any{"peer": "wang", filter: true, "before": cursor})
			}
		}
	}
}
