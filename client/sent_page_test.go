package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSentPageResumesWithoutIDs(t *testing.T) {
	a, b := friends(t)
	x, y := replyPipe(t, a, b)
	send := func(p *Profile, link *transfer, text, reply string) string {
		t.Helper()
		e, err := p.queueDirect(t.Context(), link.peer.Name, "", text, nil, reply)
		must(t, err)
		deliver(t, link)
		return e.Message.ID
	}
	q1 := send(a, x, "Room A?", "")
	q2 := send(a, x, "Room B?", "")
	other := send(b, y, "Print the agenda?", "")
	send(b, y, "First linked answer", q2)
	send(a, x, "My own answer", other)
	send(b, y, "Second linked answer", q2)
	for range 21 {
		send(b, y, "No link here: "+q1, "")
	}
	a, err := openProfile(a.path)
	must(t, err)
	var out bytes.Buffer
	must(t, a.liveProfileCommand(t.Context(), []string{"history", "@wang", "--sent"}, nil, &out))
	var h History
	must(t, json.Unmarshal(out.Bytes(), &h))
	if len(h.Messages) != 2 || h.NextBefore != "" || strings.Contains(out.String(), "answer") || !strings.Contains(h.Source, "plain reply") {
		t.Fatal("lost an original message or exposed a reply", h)
	}
	want := map[string]int{q1: 0, q2: 2}
	for _, v := range h.Messages {
		if n, ok := want[v.ID]; !ok || v.LinkedReplyCount == nil || *v.LinkedReplyCount != n || v.Direction != "outgoing" ||
			v.State != "delivered" || v.ReplyTo != "" || !v.Replies {
			t.Fatal("wrong outgoing message or reply count", v)
		}
		delete(want, v.ID)
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	var remote History
	must(t, invoke(t.Context(), client, "history", map[string]any{"peer": "wang", "sent": true}, &remote))
	if !reflect.DeepEqual(h, remote) {
		t.Fatal("MCP differs from CLI", remote)
	}
	linked, err := a.awaitInbox(t.Context(), "wang", false, "", q2, 1)
	must(t, err)
	if len(linked.Messages) != 1 || linked.Messages[0].ReplyTo != q2 || linked.Messages[0].LinkedReplyCount != nil {
		t.Fatal("lost reply or changed the existing wait format", linked)
	}
	if len(names(filepath.Join(a.path, "outbox"))) != 0 || len(names(filepath.Join(a.path, "sent"))) != 3 || len(names(filepath.Join(a.path, "inbox"))) != 24 {
		t.Fatal("reading changed local mail")
	}
}

// Save controlled message timestamps, including ties at page boundaries.
func storePageEntry(t *testing.T, p *Profile, folder string, e Entry) string {
	t.Helper()
	raw, err := json.Marshal(e.Message)
	must(t, err)
	e.Digest = hash(raw)
	must(t, writeJSON(p.file(folder, e.Message.ID), e))
	return e.Message.ID
}

func TestSentPageCursor(t *testing.T) {
	t.Run("messages", func(t *testing.T) { testSentPageCursor(t, "--sent", "sent") })
	t.Run("files", func(t *testing.T) { testSentPageCursor(t, "--sent-files", "sent_files") })
}

func testSentPageCursor(t *testing.T, flag, filterName string) {
	a, b := friends(t)
	id := func(n int) string { return fmt.Sprintf("%032x", n) }
	save := func(n int, when int64) {
		storePageEntry(t, a, "sent", Entry{PeerFingerprint: hash(b.card().Key), State: "delivered",
			Message: Message{ID: id(n), Created: when, From: "lin", To: "wang", Text: "Same text",
				Files: []Attachment{{Name: "plan.txt", Bytes: []byte("v1")}}}})
	}
	for i := 1; i <= 40; i++ {
		save(i, 100)
	}
	save(99, 90) // Clock order takes precedence over the message ID.
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	page := func(before string, start, end int, next string) {
		t.Helper()
		args := []string{"history", "wang", flag}
		filter := map[string]any{"peer": "@wang", filterName: true}
		if before != "" {
			args = append(args, before)
			filter["before"] = before
		}
		var out bytes.Buffer
		must(t, a.liveProfileCommand(t.Context(), args, nil, &out))
		var h, remote History
		must(t, json.Unmarshal(out.Bytes(), &h))
		must(t, invoke(t.Context(), client, "history", filter, &remote))
		if !reflect.DeepEqual(h, remote) || h.NextBefore != next || len(h.Messages) != end-start+1 {
			t.Fatalf("bad page for cursor %q: %+v", before, h)
		}
		for i, v := range h.Messages {
			if v.ID != id(start+i) || v.Replies || len(v.Files) != 1 {
				t.Fatal("wrong order, file or legacy capability", v)
			}
			if flag == "--sent-files" {
				if v.Text != "" || v.LinkedReplyCount != nil {
					t.Fatal("unexpected message data in the file list", v)
				}
			} else if v.Text != "Same text" || v.LinkedReplyCount == nil || *v.LinkedReplyCount != 0 {
				t.Fatal("wrong order, link count or legacy capability", v)
			}
		}
	}
	page("", 21, 40, id(21))
	save(41, 101) // New mail cannot shift older pages.
	page(id(21), 1, 20, id(1))
	page(id(1), 99, 99, "")
	page(id(99), 1, 0, "")
	// An altered file cannot create a phantom next page or serve as a cursor.
	var damaged Entry
	must(t, readJSON(a.file("sent", id(99)), &damaged))
	damaged.Message.Files[0].Bytes[1] = '2'
	must(t, writeJSON(a.file("sent", id(99)), damaged))
	if _, err := a.sentPage("wang", id(99), flag == "--sent-files"); !errors.Is(err, errSentCursor) {
		t.Fatal("accepted damaged cursor", err)
	}
	page(id(21), 1, 20, "")
}

func TestSentPageRejectsOtherContexts(t *testing.T) {
	a, b := friends(t)
	pin := hash(b.card().Key)
	room := newGroupTest(t, a, "Team", "wang")
	post, err := a.changeGroup(GroupInput{Action: "send", Group: room.ID, Text: "Group question"})
	must(t, err)
	task := privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: "Separate assignment"})
	root := Entry{PeerFingerprint: pin, State: "delivered", Message: Message{From: "lin", To: "wang", ID: randomID(), Text: "Question"}}
	q := storePageEntry(t, a, "sent", root)
	reply := Entry{PeerFingerprint: pin, State: "received", Message: Message{From: "wang", To: "lin", ID: randomID(), Text: "Answer", ReplyTo: q,
		Files: []Attachment{{Name: "private.txt", Bytes: bytes.Repeat([]byte("x"), 8192)}}}}
	r := storePageEntry(t, a, "inbox", reply)
	for _, edit := range []func(*Entry){
		func(e *Entry) { e.Message.From = "other" },
		func(e *Entry) { e.Message.To = "other" },
		func(e *Entry) { e.PeerFingerprint = hash([]byte("former key")) },
		func(e *Entry) { e.Historical = true },
		func(e *Entry) { e.Message.Text = groupPrefix + "reserved" },
	} {
		for folder, e := range map[string]Entry{"sent": root, "inbox": reply} {
			e.Message.ID = randomID()
			edit(&e)
			bad := storePageEntry(t, a, folder, e)
			if _, err := a.sentPage("wang", bad, false); !errors.Is(err, errSentCursor) {
				t.Fatal("accepted unrelated cursor", folder, bad, err)
			}
		}
	}
	reply.Message.ID, reply.State = randomID(), "awaiting_owner"
	storePageEntry(t, a, "inbox", reply)
	reply.Message.ID, reply.State = randomID(), "received"
	reply.Digest = hash([]byte("wrong digest"))
	must(t, writeJSON(a.file("inbox", reply.Message.ID), reply))
	// File replies belong in --sent-files even if their parent is missing.
	root.Message.ReplyTo, root.Message.ID = randomID(), randomID()
	root.Message.Files = []Attachment{{Name: "report.txt", Bytes: []byte("draft")}}
	ownReply := storePageEntry(t, a, "sent", root)
	for _, bad := range []string{r, ownReply, post.Deliveries[0].ID, task.Deliveries[0].ID, randomID(), "../invalid"} {
		if _, err := a.sentPage("wang", bad, false); !errors.Is(err, errSentCursor) {
			t.Fatal("bad cursor", bad, err)
		}
	}
	h, err := a.sentPage("wang", "", false)
	must(t, err)
	if len(h.Messages) != 1 || h.Messages[0].ID != q || h.Messages[0].LinkedReplyCount == nil || *h.Messages[0].LinkedReplyCount != 1 || len(h.Messages[0].Files) != 0 {
		t.Fatal("misattributed an answer or included an unrelated message", h)
	}
	files, err := a.sentFiles("wang")
	must(t, err)
	if len(files.Messages) != 1 || files.Messages[0].ID != ownReply || files.Messages[0].Text != "" || files.Messages[0].LinkedReplyCount != nil || files.NextBefore != "" {
		t.Fatal("changed file receipts", files)
	}
	must(t, a.policy("wang", Blocked))
	if _, err := a.sentPage("wang", "", false); !errors.Is(err, errSentLookup) {
		t.Fatal("listed a blocked peer", err)
	}
}

func TestSentPageBadOptions(t *testing.T) {
	a, _ := friends(t)
	e, err := a.queue("wang", "Question", nil)
	must(t, err)
	q := e.Message.ID
	for _, args := range [][]string{
		{"history", "--sent"}, {"inbox", "wang", "--sent"}, {"history", "wang", "--sent", ""},
		{"history", "--sent-files"}, {"inbox", "wang", "--sent-files"}, {"history", "wang", "--sent-files", ""},
		{"history", "wang", "--sent-files", "--sent"}, {"history", "wang", "--sent-files", q, q},
		{"history", "wang", "--sent", "--sent-files"}, {"history", "wang", "--sent-files", q},
		{"history", "wang", q, "--sent"}, {"history", "wang", "--sent", q, q},
	} {
		if a.liveProfileCommand(t.Context(), args, nil, io.Discard) == nil {
			t.Fatal("unexpected query accepted", args)
		}
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	var h History
	for _, bad := range []map[string]any{
		{"peer": ""}, {"peer": nil}, {"after": ""}, {"peer": "wang", "sentFiles": true},
		{"peer": "wang", "before": q}, {"peer": "wang", "before": ""}, {"peer": "wang", "before": nil},
		{"peer": "wang", "sent_id": q, "limit": 0}, {"peer": "wang", "sent_id": q, "before": q}, {"peer": "wang", "sent_files": true, "before": q},
		{"peer": "wang", "sent": true, "sent_files": true},
	} {
		if invoke(t.Context(), client, "history", bad, &h) == nil {
			t.Errorf("ignored invalid history options %v", bad)
		}
	}
	for _, bad := range []map[string]any{{"peer": ""}, {"after": ""}} {
		if invoke(t.Context(), client, "inbox", bad, &h) == nil {
			t.Errorf("ignored empty inbox filter %v", bad)
		}
	}
	for _, filter := range []string{"sent", "sent_files"} {
		for _, bad := range []map[string]any{
			{"peer": "wang", filter: false}, {"peer": "wang", filter: nil}, {"peer": "wang", filter: "true"},
			{filter: true}, {"peer": "", filter: true}, {"peer": nil, filter: true},
			{"peer": "wang", filter: true, "sent_id": q}, {"peer": "wang", filter: true, "before": nil},
			{"peer": "wang", filter: true, "before": ""}, {"peer": "wang", filter: true, "before": randomID()},
			{"peer": "wang", filter: true, "limit": 5}, {"peer": "wang", filter: true, "reply_to": q},
			{"peer": "wang", filter: true, "wait_seconds": 1}, {"peer": "wang", filter: true, "wake": true},
			{"peer": "wang", filter: true, "after": q}, {"peer": "wang", filter: true, "mine": true},
			{"peer": "wang", filter: true, "limit": 0}, {"peer": "wang", filter: true, "wait_seconds": 0},
			{"peer": "wang", filter: true, "mine": false}, {"peer": "wang", filter: true, "wake": false},
		} {
			if invoke(t.Context(), client, "history", bad, &h) == nil {
				t.Errorf("ignored invalid history options %v", bad)
			}
		}
		if invoke(t.Context(), client, "inbox", map[string]any{"peer": "wang", filter: true}, &h) == nil {
			t.Errorf("inbox accepted %s", filter)
		}
	}
}

func savedFileConversation(t *testing.T) (*Profile, string) {
	t.Helper()
	a, b := friends(t)
	pin := hash(b.card().Key)
	q := storePageEntry(t, a, "sent", Entry{PeerFingerprint: pin, State: "delivered",
		Message: Message{ID: randomID(), From: "lin", To: "wang", Created: 10, Text: "comment",
			Files: []Attachment{{Name: "plan.txt", Bytes: []byte("draft")}}}})
	storePageEntry(t, a, "inbox", Entry{PeerFingerprint: pin, State: "received",
		Message: Message{ID: randomID(), From: "wang", To: "lin", Created: 20, Text: "private reply", ReplyTo: q}})
	return a, q
}

// Older hosts omit unused fields and read the same receipt, inbox and history shapes.
func TestSentHistoryLegacyMCP(t *testing.T) {
	a, q := savedFileConversation(t)
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	for _, tc := range []struct {
		name string
		args map[string]any
		want []string
	}{
		{"history", map[string]any{}, []string{"comment", "private reply"}},
		{"history", map[string]any{"peer": "@wang", "limit": 1}, []string{"private reply"}},
		{"history", map[string]any{"peer": "wang", "sent_id": q}, []string{"comment"}},
		{"history", map[string]any{"peer": "wang", "sent_files": true}, []string{""}},
		{"inbox", map[string]any{"peer": "wang", "wait_seconds": 1, "reply_to": q}, []string{"private reply"}},
	} {
		var raw json.RawMessage
		must(t, invoke(t.Context(), client, tc.name, tc.args, &raw))
		var h History
		must(t, json.Unmarshal(raw, &h))
		if len(h.Messages) != len(tc.want) || bytes.Contains(raw, []byte("linked_reply_count")) || bytes.Contains(raw, []byte("next_before")) {
			t.Fatal("changed legacy history shape", tc, string(raw))
		}
		for i, text := range tc.want {
			if h.Messages[i].Text != text {
				t.Fatal("changed legacy history", tc, h)
			}
		}
	}
}

func TestSentPageUnavailableFolder(t *testing.T) {
	a, _ := savedFileConversation(t)
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	for _, folder := range []string{"inbox", "sent"} {
		dir := filepath.Join(a.path, folder)
		must(t, os.Rename(dir, dir+".offline"))
		var out bytes.Buffer
		err = a.liveProfileCommand(t.Context(), []string{"history", "@wang", "--sent"}, nil, &out)
		if err == nil || strings.Contains(err.Error(), a.path) || out.Len() != 0 {
			t.Errorf("reported incomplete history or exposed path for missing %s", folder)
		}
		var h History
		if invoke(t.Context(), client, "history", Filter{Peer: "wang", Sent: true}, &h) == nil {
			t.Errorf("MCP treated missing %s as empty", folder)
		}
		files, err := a.sentFiles("wang")
		if folder == "inbox" && (err != nil || len(files.Messages) != 1) || folder == "sent" && err == nil {
			t.Errorf("file list depends on the wrong folder for missing %s", folder)
		}
		must(t, os.Rename(dir+".offline", dir))
	}
}
