package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func unansweredPickup(t *testing.T) (checkFixture, Entry, questionPickup) {
	t.Helper()
	f := localChecks(t)
	ctx := t.Context()
	pending, err := tryOnce(ctx, f.a, SendInput{To: "@" + f.b.self.Name, Text: "Which retry could lose a photo?", WaitForReply: 1})
	must(t, err)
	if got := f.a.offerPickup(ctx, pending); got != nil {
		t.Fatal("unconfirmed delivery offered", got)
	}
	deliver(t, f.x)
	id := pending.Message.ID
	h, err := f.a.repliesPage(ctx, f.b.self.Name, id, "")
	must(t, err)
	row, ok := f.a.verifiedMail("sent", id)
	if !ok || row.State != "delivered" || h.Pickup == nil {
		t.Fatalf("missing pickup %v state=%v replies=%v parent=%+v", ok, row.State, row.Replies, h.ParentDelivery)
	}
	if h.Pickup.From != f.a.self.Name || h.Pickup.To != f.b.self.Name || len(h.Messages) > 0 {
		t.Fatal("wrong pair", h)
	}
	for _, line := range []string{h.Pickup.PasteEN, h.Pickup.PasteZH} {
		if strings.ContainsAny(line, "\r\n") || strings.Count(line, "@"+f.a.self.Name) != 1 ||
			strings.Count(line, h.Pickup.Code) != 1 || !strings.HasSuffix(line, " https://peerfinch.com/answer.md") {
			t.Fatal("reminder must be ready to paste in the recipient chat")
		}
	}
	serialized, err := json.Marshal(h)
	must(t, err)
	if bytes.Contains(serialized, []byte(row.Message.Text)) || bytes.Contains(serialized, []byte(row.PeerFingerprint)) || bytes.Contains(serialized, []byte(row.Digest)) {
		t.Fatal("private details in pickup")
	}
	return f, row, *h.Pickup
}

func TestPickupReadAndSingleAnswer(t *testing.T) {
	f, e, offer := unansweredPickup(t)
	ctx := t.Context()
	target := "@" + offer.From
	before, err := f.b.readPickup(ctx, target, offer.Code)
	must(t, err)
	if len(before.Messages) != 1 || before.Messages[0].ID != e.Message.ID || before.Messages[0].Text != e.Message.Text || before.Question.State != "open" || before.Question.AnswerRef == "" {
		t.Fatal("wrong question", before)
	}
	in := SendInput{To: target, Text: "Retry after losing the receipt.", ReplyTo: messageRef(before.Question.AnswerRef)}
	again, err := f.b.readPickup(ctx, target, offer.Code)
	must(t, err)
	if again.Question.AnswerRef != before.Question.AnswerRef {
		t.Fatal("changed answer reference")
	}
	sent, err := tryOnce(ctx, f.b, in)
	must(t, err)
	if sent.Message.ReplyTo != e.Message.ID || sent.State != "queued" || sent.Message.Text != in.Text {
		t.Fatal(sent)
	}
	for i := 0; i < 2; i++ {
		if i == 1 {
			deliver(t, f.y)
		}
		if _, err = tryOnce(ctx, f.b, in); !errors.Is(err, errOnceAnswered) {
			t.Fatal("second reply", err)
		}
		h, err := f.b.readPickup(ctx, target, offer.Code)
		must(t, err)
		if h.Question.State != "answered" || h.Question.AnswerRef != "" || len(h.Messages) != 0 {
			t.Fatal("answered prompt still open", h)
		}
	}
	got, err := f.a.repliesPage(ctx, f.b.self.Name, e.Message.ID, "")
	must(t, err)
	if got.Pickup != nil || len(got.Messages) != 1 || got.Messages[0].ID != sent.Message.ID {
		t.Fatal("answer did not close pickup", got)
	}
}

func TestPickupAndPreviewCompete(t *testing.T) {
	f, _, id, automatic := previewQuestion(t)
	row, ok := f.b.verifiedMail("inbox", id)
	if !ok {
		t.Fatal("missing inbox")
	}
	code := pickupCode(row, hash(f.a.card().Key), hash(f.b.card().Key))
	h, err := f.b.readPickup(t.Context(), automatic.To, code)
	must(t, err)
	manual := SendInput{To: automatic.To, Text: "Check retry IDs.", ReplyTo: messageRef(h.Question.AnswerRef)}
	const count = 8
	ch := make(chan error, count)
	release := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		p, err := namedProfile(f.b.self.Name)
		must(t, err)
		wg.Go(func() {
			<-release
			req := []SendInput{manual, automatic}[i%2]
			req.Text = fmt.Sprint(i)
			_, err := tryOnce(t.Context(), p, req)
			ch <- err
		})
	}
	close(release)
	wg.Wait()
	close(ch)
	winners := 0
	for err := range ch {
		if err == nil {
			winners++
		} else if err != errOnceAnswered {
			t.Fatal(err)
		}
	}
	if winners != 1 || len(names(filepath.Join(f.b.path, "sent"))) != 1 {
		t.Fatal("duplicate answer", winners)
	}
}

func TestPickupClosedContexts(t *testing.T) {
	f, _, offer := unansweredPickup(t)
	ctx := t.Context()
	peer := "@" + offer.From
	h, err := f.b.readPickup(ctx, peer, offer.Code)
	must(t, err)
	in := SendInput{To: peer, Text: "answer", ReplyTo: messageRef(h.Question.AnswerRef)}
	for _, code := range []string{"", "pfq1.", randomID(), offer.Code + "a", strings.ToUpper(offer.Code), h.Question.AnswerRef, "pfq1.../sent"} {
		if _, err = f.b.readPickup(ctx, peer, code); err == nil {
			t.Fatal("bad code", code)
		}
	}
	if _, err = f.a.readPickup(ctx, "@"+offer.To, offer.Code); err == nil {
		t.Fatal("wrong direction")
	}
	invalid := in
	invalid.ReplyTo = messageRef(offer.Code)
	if _, err = tryOnce(ctx, f.b, invalid); err == nil {
		t.Fatal("code authorized a send")
	}
	for _, fragment := range []string{",\"reply_once\":false", ",\"text\":\"answer\"", ",\"foo\":true", ",\"files\":[]", ",\"wait_for_reply\":1"} {
		raw, err := json.Marshal(in)
		must(t, err)
		msg := append(raw[:len(raw)-1], fragment+"}"...)
		if _, err = f.b.queueSend(ctx, in, msg, false); err == nil {
			t.Fatal("extra argument", fragment)
		}
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = f.b.readPickup(done, peer, offer.Code); err == nil {
		t.Fatal("cancelled")
	}
	unknown := filepath.Join(f.b.path, "sent", randomID()+".json")
	must(t, os.WriteFile(unknown, []byte("{"), 0600))
	if _, err = tryOnce(ctx, f.b, in); err == nil {
		t.Fatal("incomplete history")
	}
	must(t, os.Remove(unknown))
	_, err = f.b.queue(offer.From, "A separate answer", nil)
	must(t, err)
	unlinked, err := f.b.readPickup(ctx, peer, offer.Code)
	must(t, err)
	if unlinked.Question.State != "check_outgoing" || len(unlinked.Messages) > 0 || unlinked.Question.AnswerRef != "" {
		t.Fatal("unlinked mail ignored")
	}
	if _, err = tryOnce(ctx, f.b, in); err != errCheckOutgoing {
		t.Fatal("question should be on hold", err)
	}
}

// The sender's pointer and the reader's reply reference are local lookups.
// Neither is sufficient after the contact, question or chat changes.
func TestPickupRevokedAndChangedQuestion(t *testing.T) {
	for _, kind := range []string{"blocked", "restricted", "other identity", "body", "review", "file", "handoff", "check", "reply", "historical", "ambiguous", "other profile", "missing", "incomplete receipt", "old receiver"} {
		t.Run(kind, func(t *testing.T) {
			f, original, offer := unansweredPickup(t)
			id, ctx, peer := original.Message.ID, t.Context(), offer.From
			before, err := f.b.readPickup(ctx, "@"+peer, offer.Code)
			must(t, err)
			row, ok := f.b.verifiedMail("inbox", id)
			if !ok {
				t.Fatal("no question")
			}
			in := SendInput{To: "@" + peer, Text: "do not send", ReplyTo: messageRef(before.Question.AnswerRef)}
			switch kind {
			case "blocked":
				must(t, f.b.policy(peer, Blocked))
			case "restricted":
				must(t, f.b.policy(peer, Both))
			case "other identity":
				must(t, writeJSON(f.b.file("contacts", peer), Contact{cloudCard(t, peer), Free}))
			case "body":
				row.Message.Text = "different"
				must(t, writeJSON(f.b.file("inbox", id), row))
			case "review", "file", "check", "reply", "historical", "handoff", "incomplete receipt":
				switch kind {
				case "review":
					row.Message.NamedReview = true
				case "file":
					row.Message.Files = []Attachment{{Name: "file.txt", Bytes: []byte("body")}}
				case "check":
					row.Message.Check = &checkBinding{}
				case "reply":
					row.Message.ReplyTo = randomID()
				case "historical":
					row.Historical = true
				case "handoff":
					row.Handoff = &laterHeader{}
				case "incomplete receipt":
					row.Replies = false
				}
				storePageEntry(t, f.b, "inbox", row)
				row, ok = f.b.verifiedMail("inbox", id)
				if ok {
					offer.Code = pickupCode(row, hash(f.a.card().Key), hash(f.b.card().Key))
				}
			case "ambiguous":
				must(t, writeJSON(f.b.file("sent", id), original))
			case "other profile":
				bindCheckChat(t, f.a, testChatID)
			case "missing":
				must(t, os.Remove(f.b.file("inbox", id)))
			case "old receiver":
				must(t, writeJSON(filepath.Join(f.b.path, connectorFile), "old"))
			}
			if h, err := f.b.readPickup(ctx, "@"+peer, offer.Code); kind != "old receiver" && (err == nil || len(h.Messages) > 0 || h.Question != nil) {
				t.Fatalf("read after %s: %v / %v", kind, h, err)
			}
			if _, err := tryOnce(ctx, f.b, in); err == nil || len(names(filepath.Join(f.b.path, "outbox"))) != 0 {
				t.Fatal("answer authorized after", kind)
			}
		})
	}
}

func TestPickupRequiresWaitMarker(t *testing.T) {
	f, row, offer := unansweredPickup(t)
	ctx := t.Context()
	a := f.a
	before, err := a.filteredRepliesPage(ctx, offer.To, row.Message.ID, "", true)
	must(t, err)
	if before.Pickup != nil {
		t.Fatal("file-only query offered an answer")
	}
	must(t, os.Remove(a.file(questionFolder, row.Message.ID)))
	if a.offerPickup(ctx, row) != nil {
		t.Fatal("pickup without a wait")
	}
	h, err := a.repliesPage(ctx, offer.To, row.Message.ID, "")
	must(t, err)
	if h.Pickup != nil {
		t.Fatal("history synthesized a wait")
	}
}
