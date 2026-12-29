package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMailProjectionRestoredProfile(t *testing.T) {
	a, b := friends(t)
	data := bytes.Repeat([]byte("x"), 8192)
	// Sender's clock disagrees with receipt order; all mtimes are identical.
	store := func(n string, sent, got int64, pretty bool) Entry {
		m := Message{ID: strings.Repeat(n, 32), From: b.self.Name, To: a.self.Name, Created: sent, Text: `A ] and ,"files":[ are just text`,
			Files: []Attachment{{Name: "a].txt", Bytes: data}, {Name: "b.txt", Bytes: []byte("ok")}}}
		body, err := json.Marshal(m)
		must(t, err)
		e := Entry{Message: m, Digest: hash(body), PeerFingerprint: hash(b.card().Key), ReceivedAt: got, State: "received"}
		file := a.file("inbox", m.ID)
		if pretty {
			raw, err := json.MarshalIndent(e, "", "  ")
			must(t, err)
			must(t, os.WriteFile(file, raw, 0600))
		} else {
			must(t, writeJSON(file, e))
		}
		must(t, os.Chtimes(file, time.Unix(1, 0), time.Unix(1, 0)))
		return e
	}
	first := store("1", 50, 0, false) // older record without received_at
	middle := store("2", 49, 51, true)
	last := store("3", 48, 51, false)
	header, ok := a.mailHeader("inbox", last.Message.ID)
	if !ok || len(header.Message.Files) != 0 {
		t.Fatal("candidate decoded the attachment")
	}
	// A corrupt attachment can leave a plausible header. Never render it or
	// let it hide valid mail further down the list.
	broken := store("4", 52, 52, false)
	file := a.file("inbox", broken.Message.ID)
	raw, err := os.ReadFile(file)
	must(t, err)
	raw[5000] = '!'
	must(t, os.WriteFile(file, raw, 0600))
	// A valid base64 substitution still parses and has the original size.
	// A missing digest cannot establish the integrity of a stored record.
	altered := store("5", 53, 53, false)
	altered.Message.Files[0].Bytes = bytes.Clone(data)
	altered.Message.Files[0].Bytes[100] ^= 1
	must(t, writeJSON(a.file("inbox", altered.Message.ID), altered))
	missing := store("6", 54, 54, false)
	missing.Digest = ""
	must(t, writeJSON(a.file("inbox", missing.Message.ID), missing))
	for _, inbox := range []bool{true, false} {
		items := a.log(b.self.Name, 2, inbox)
		if len(items) != 2 || items[0].ID != middle.Message.ID || items[1].ID != last.Message.ID || len(items[1].Files) != 2 || items[1].Files[0].SHA256 != hash(data) {
			t.Fatal("bad page or partial attachment metadata", items)
		}
	}
	for _, check := range []struct{ after, id string }{{"", last.Message.ID}, {first.Message.ID, middle.Message.ID}, {middle.Message.ID, last.Message.ID}} {
		result, err := a.awaitMail(t.Context(), b.self.Name, false, check.after, 1)
		must(t, err)
		if len(result.Messages) != 1 || result.Messages[0].ID != check.id || len(result.Messages[0].Files) != 2 {
			t.Fatal("unexpected wait result", result)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.awaitMail(ctx, b.self.Name, false, "", 30); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled wait", err)
	}
}

func TestMailProjectionLongAndEscapedText(t *testing.T) {
	a, b := friends(t)
	for _, text := range []string{strings.Repeat("a", 5000), strings.Repeat("<", MaxText), strings.Repeat("测", 4000)} {
		m := Message{ID: randomID(), From: b.self.Name, To: a.self.Name, Text: text,
			Files: []Attachment{{Name: "mail.txt", Bytes: bytes.Repeat([]byte("x"), 128<<10)}}, ReplyTo: randomID()}
		body, err := json.Marshal(m)
		must(t, err)
		e := Entry{Message: m, Digest: hash(body), PeerFingerprint: hash(b.card().Key), State: "received", Replies: true}
		must(t, writeJSON(a.file("inbox", m.ID), e))
		h, ok := a.mailHeader("inbox", m.ID)
		if !ok || h.Message.Text != text || h.Message.ReplyTo != m.ReplyTo || h.Digest != e.Digest || len(h.Message.Files) != 0 {
			t.Fatal("long header forced attachment decode or lost a reply")
		}
	}
}

func TestDamagedAttachmentNotListedOrCounted(t *testing.T) {
	a, b := friends(t)
	x, y := replyPipe(t, a, b)
	send := func(p *Profile, link *transfer, reply string) string {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(p.path, "share", "draft.txt"), bytes.Repeat([]byte{'x'}, 8192), 0600))
		e, err := p.queueDirect(t.Context(), link.peer.Name, "", "Attached", []string{"draft.txt"}, reply)
		must(t, err)
		deliver(t, link)
		return e.Message.ID
	}
	q := send(a, x, "")
	r := send(b, y, q)
	change := func(folder, id string) {
		t.Helper()
		var e Entry
		path := a.file(folder, id)
		must(t, readJSON(path, &e))
		e.Message.Files[0].Bytes[100] ^= 1
		must(t, writeJSON(path, e))
	}
	page, err := a.sentPage("wang", "", false)
	must(t, err)
	if len(page.Messages) != 1 || *page.Messages[0].LinkedReplyCount != 1 {
		t.Fatal("missing original link", page)
	}
	change("inbox", r)
	page, err = a.sentPage("wang", "", false)
	must(t, err)
	if len(page.Messages) != 1 || *page.Messages[0].LinkedReplyCount != 0 || len(a.log("wang", 20, true)) != 0 {
		t.Fatal("reported a changed answer", page)
	}
	change("sent", q)
	page, err = a.sentFiles("wang")
	must(t, err)
	if len(page.Messages) != 0 || len(a.log("wang", 20, false)) != 0 {
		t.Fatal("reported a changed file as a valid delivery", page)
	}
	if _, err = a.sentHistory("wang", q); !errors.Is(err, errSentLookup) {
		t.Fatal("accepted a changed direct receipt", err)
	}
}
