package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestDirectThreadBothEnds(t *testing.T) {
	a, b := friends(t)
	x, y := replyPipe(t, a, b)
	send := func(p *Profile, link *transfer, text, reply string) string {
		t.Helper()
		e, err := p.queueDirect(t.Context(), link.peer.Name, "", text, nil, reply)
		must(t, err)
		deliver(t, link)
		return e.Message.ID
	}
	draft := send(a, x, "Check the headline?", "")
	first := send(b, y, "Shorten it.", draft)
	separate := send(b, y, "Different subject "+draft, "")
	ask := send(a, x, "Which word?", first)
	last := send(b, y, "Drop the third word.", ask)
	branch := send(b, y, "And use a full stop.", draft)
	for _, p := range []*Profile{a, b} {
		peer := "wang"
		if p == b {
			peer = "lin"
		}
		for _, seed := range []string{draft, first, last, branch} {
			h, err := p.directThread(t.Context(), peer, seed, "")
			must(t, err)
			if h.ThreadRoot != draft || h.ThreadCount != 5 || len(h.Messages) != 5 || h.NextBefore != "" {
				t.Fatal(h)
			}
			want := map[string]string{draft: "", first: draft, ask: first, last: ask, branch: draft}
			for _, m := range h.Messages {
				parent, ok := want[m.ID]
				if !ok || m.ReplyTo != parent || m.Direction == "" || m.SenderName == "" || m.ID == separate {
					t.Fatal(m)
				}
				delete(want, m.ID)
			}
		}
	}
	direct, err := a.repliesPage(t.Context(), "wang", draft, "")
	must(t, err)
	if len(direct.Messages) != 2 || direct.ThreadCount != 0 || direct.ThreadRoot != "" {
		t.Fatal("direct replies changed", direct)
	}
}

func TestDirectThreadCLIAndMCP(t *testing.T) {
	a, b := friends(t)
	pin := hash(b.card().Key)
	id := func(i int) string { return fmt.Sprintf("%032x", i) }
	files := func(n int) []Attachment {
		if n == 4 || n == 42 {
			data := bytes.Repeat([]byte{byte(n)}, 163840)
			return []Attachment{{Name: "产品介绍.md", Bytes: data}}
		}
		return nil
	}
	prev := ""
	for i := 1; i <= 43; i++ {
		e := Entry{PeerFingerprint: pin, State: "delivered", Message: Message{ID: id(i), From: "lin", To: "wang", Text: "Version", Created: int64(i), ReplyTo: prev, Files: files(i)}}
		folder := "sent"
		if i%2 == 0 {
			folder = "inbox"
			e.State = "received"
			e.Message.From, e.Message.To = "wang", "lin"
			e.ReceivedAt, e.Message.Created = e.Message.Created, 1000
		}
		if i == 43 {
			e.State = "queued"
		}
		prev = storePageEntry(t, a, folder, e)
		if e.State == "queued" {
			// A resumable send also needs the matching published queue entry.
			must(t, readJSON(a.file("sent", prev), &e))
			q := Pending{prev, e.Message.To, e.Digest, "out", e.Message.Created}
			must(t, writeJSON(a.file("outbox", prev), q))
		}
	}
	for i := 100; i < 155; i++ {
		storePageEntry(t, a, "inbox", Entry{PeerFingerprint: pin, State: "received", Message: Message{ID: id(i), From: "wang", To: "lin", Text: "Other " + prev, Created: int64(i)}})
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	seed := id(42)
	read := func(before string) History {
		t.Helper()
		args := []string{"history", "@wang", "--thread", seed}
		query := map[string]any{"peer": "wang", "thread": seed}
		if before != "" {
			args = append(args, before)
			query["before"] = before
		}
		var out bytes.Buffer
		must(t, a.liveProfileCommand(t.Context(), args, nil, &out))
		var local, remote History
		must(t, json.Unmarshal(out.Bytes(), &local))
		must(t, invoke(t.Context(), client, "history", query, &remote))
		if !reflect.DeepEqual(local, remote) || strings.Contains(out.String(), "Other") || strings.Contains(out.String(), "\"bytes\"") || local.ThreadCount != 43 || local.ThreadRoot != id(1) {
			t.Fatal(local)
		}
		return local
	}
	next := ""
	for _, span := range [][2]int{{24, 43}, {4, 23}, {1, 3}} {
		page := read(next)
		if len(page.Messages) != span[1]-span[0]+1 || (page.NextBefore == "") != (span[0] == 1) {
			t.Fatal(page)
		}
		for j, m := range page.Messages {
			i := span[0] + j
			if m.ID != id(i) || i > 1 && m.ReplyTo != id(i-1) || i == 43 && m.State != "queued" {
				t.Fatal(m)
			}
			if want := files(i); want != nil {
				if len(m.Files) != 1 || m.Files[0].Name != want[0].Name || m.Files[0].SHA256 != hash(want[0].Bytes) {
					t.Fatal(m.Files)
				}
			}
		}
		next = page.NextBefore
		if next != "" {
			for _, other := range []string{id(1), id(120)} {
				if _, e := a.directThread(t.Context(), "wang", other, next); !errors.Is(e, errThreadCursor) {
					t.Fatal(e)
				}
			}
		}
	}
	// A bad off-page link must not contribute a count, body or cursor.
	var damaged Entry
	must(t, readJSON(a.file("inbox", id(4)), &damaged))
	damaged.Message.Files[0].Bytes[3]++
	must(t, writeJSON(a.file("inbox", id(4)), damaged))
	if h, e := a.directThread(t.Context(), "wang", seed, ""); e == nil || !reflect.DeepEqual(h, History{}) {
		t.Fatal(h, e)
	}
}

func TestDirectThreadInputScope(t *testing.T) {
	a, b := friends(t)
	pin := hash(b.card().Key)
	post := func(ref string) string {
		return storePageEntry(t, a, "sent", Entry{State: "delivered", PeerFingerprint: pin, Message: Message{ID: randomID(), From: "lin", To: "wang", Text: "One", ReplyTo: ref}})
	}
	q := post("")
	other := post("")
	for _, args := range [][]string{
		{"history", "wang", "--thread"}, {"history", "wang", "--thread", ""}, {"history", "wang", "--thread", "../invalid"},
		{"history", "wang", "--thread", q, ""}, {"history", "wang", "--thread", q, other}, {"history", "wang", "--thread", q, q, q},
		{"inbox", "wang", "--thread", q},
	} {
		var out bytes.Buffer
		if err := a.liveProfileCommand(t.Context(), args, nil, &out); err == nil || out.Len() != 0 {
			t.Fatal(args)
		}
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	reject := func(tool string, args any) {
		t.Helper()
		if invoke(t.Context(), client, tool, args, new(History)) == nil {
			t.Fatal("accepted", args)
		}
	}
	reject("inbox", map[string]any{"peer": "wang", "thread": q})
	reject("history", map[string]any{"thread": q})
	reject("history", json.RawMessage(fmt.Sprintf("{\"peer\":\"wang\",\"thread\":%q,\"thread\":%q}", q, other)))
	for _, bad := range []any{nil, true, "", 0, "../bad", randomID()} {
		reject("history", map[string]any{"peer": "wang", "thread": bad})
		reject("history", map[string]any{"peer": "wang", "thread": q, "before": bad})
	}
	for field, v := range map[string]any{"sent": true, "sent_files": true, "received_files": true, "outgoing": true, "received": true, "received_id": q, "sent_id": q, "replies_to": q, "reply_to": q, "wake": false, "mine": false, "wait_seconds": 0, "after": q, "limit": 0} {
		reject("history", map[string]any{"peer": "wang", "thread": q, field: v})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.directThread(ctx, "wang", q, ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	noData := func(seed string) {
		t.Helper()
		if h, e := a.directThread(t.Context(), "wang", seed, ""); e == nil || !reflect.DeepEqual(h, History{}) {
			t.Fatal(h, e)
		}
	}
	noData(post(randomID()))
	noData(post(q))
	reply := Entry{State: "received", PeerFingerprint: pin, Message: Message{ID: randomID(), From: "wang", To: "lin", ReplyTo: other, Text: "Yes"}}
	r := storePageEntry(t, a, "inbox", reply)
	must(t, os.Remove(a.file("sent", other)))
	noData(r)
	kept := post("")
	must(t, a.policy("wang", Blocked))
	noData(kept)
	replacement, err := initProfile(t.TempDir(), "wang")
	must(t, err)
	must(t, writeJSON(a.file("contacts", "wang"), Contact{replacement.card(), Free}))
	noData(kept)
}

func TestThreadWalk(t *testing.T) {
	parents := map[string]string{}
	prev := ""
	for i := 1; i <= 20000; i++ {
		id := fmt.Sprintf("%032x", i)
		parents[id] = prev
		prev = id
	}
	first := fmt.Sprintf("%032x", 1)
	root, ids, err := threadIDs(t.Context(), prev, parents)
	must(t, err)
	if root != first || len(ids) != len(parents) {
		t.Fatal(root, len(ids))
	}
	parents[first] = prev
	if _, _, err = threadIDs(t.Context(), prev, parents); !errors.Is(err, errThreadLookup) {
		t.Fatal(err)
	}
}

func TestDirectThreadCheckBeforeAndAfterDelivery(t *testing.T) {
	f := localChecks(t)
	version := hash([]byte("selected changes"))
	q := f.ask(t, "What happens if I close the app?", version)
	reply, err := f.b.writeCheck(t.Context(), f.code, "reply", q.Message.ID, checkInput{Text: "Line 4 skips saving.", SHA256: version, Verdict: "block"})
	must(t, err)
	check := func(p, peer *Profile, seed string) {
		t.Helper()
		h, err := p.directThread(t.Context(), peer.self.Name, seed, "")
		must(t, err)
		if h.ThreadCount != 2 || h.ThreadRoot != q.Message.ID {
			t.Fatal(h)
		}
	}
	check(f.b, f.a, reply.Message.ID)
	deliver(t, f.y)
	check(f.b, f.a, q.Message.ID)
	check(f.a, f.b, reply.Message.ID)
	var e Entry
	must(t, readJSON(f.a.file("inbox", reply.Message.ID), &e))
	e.Message.Check.Version = hash([]byte("different changes"))
	storePageEntry(t, f.a, "inbox", e)
	if h, err := f.a.directThread(t.Context(), f.b.self.Name, q.Message.ID, ""); err == nil || len(h.Messages) != 0 {
		t.Fatal(h, err)
	}
}

func TestDirectThreadAmbiguityIsLocal(t *testing.T) {
	a, b := friends(t)
	pin := hash(b.card().Key)
	store := func(folder, id, parent string) string {
		t.Helper()
		state, from, to := "received", "wang", "lin"
		if folder == "sent" {
			state, from, to = "delivered", to, from
		}
		return storePageEntry(t, a, folder, Entry{State: state, PeerFingerprint: pin, Message: Message{ID: id, From: from, To: to, Text: "Hi", ReplyTo: parent}})
	}
	independent := store("sent", randomID(), "")
	other := store("inbox", randomID(), "")
	root := store("sent", randomID(), "")
	conflict := store("sent", randomID(), other)
	store("inbox", conflict, root)
	for _, seed := range []string{root, other, conflict} {
		h, err := a.directThread(t.Context(), "wang", seed, "")
		if !errors.Is(err, errThreadLookup) || !reflect.DeepEqual(h, History{}) {
			t.Fatal(seed, h, err)
		}
	}
	h, err := a.directThread(t.Context(), "wang", independent, "")
	must(t, err)
	if h.ThreadCount != 1 || h.ThreadRoot != independent || len(h.Messages) != 1 || h.Messages[0].ID != independent {
		t.Fatal(h)
	}
}
