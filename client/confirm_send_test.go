//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Synthetic private friends only. Use the normal direct send path without
// invoking a receiver, a host UI or a network operation.
func queueConfirmation(t *testing.T, p *Profile, peer, text, parent string, files ...string) Entry {
	t.Helper()
	in := SendInput{To: "@" + peer, Text: text, ReplyTo: messageRef(parent), Files: files}
	e, err := p.queueSend(t.Context(), in, nil, true)
	must(t, err)
	return e
}

func confirmArgs(id, lang string) []string {
	return []string{id, "--show", "--lang", lang}
}

func confirmChoice(t *testing.T, p *Profile, id, lang string, yes bool, check func(context.Context, sendDialog)) {
	t.Helper()
	calls := 0
	var out bytes.Buffer
	err := p.confirmSend(t.Context(), confirmArgs(id, lang), &out, func(ctx context.Context, s sendDialog) (bool, error) {
		calls++
		if s.Lang != lang || s.ID != id {
			t.Fatal("wrong message or language")
		}
		if check != nil {
			check(ctx, s)
		}
		return yes, nil
	})
	must(t, err)
	want := "left_pending"
	if yes {
		want = "approved"
	}
	if calls != 1 || out.String() != fmt.Sprintf("{\"state\":%q,\"id\":%q}\n", want, id) {
		t.Fatal("wrong or excessive receipt")
	}
}

func rejectConfirmation(t *testing.T, p *Profile, args ...string) {
	t.Helper()
	var out bytes.Buffer
	err := p.confirmSend(t.Context(), args, &out, func(context.Context, sendDialog) (bool, error) {
		t.Fatal("ineligible request opened an approval dialog")
		return true, nil
	})
	if err != errConfirmSendUse && err != errConfirmSend || out.Len() != 0 {
		t.Fatal("refusal returned data or an unexpected error", err)
	}
}

func TestConfirmSendOneExactReply(t *testing.T) {
	for _, mode := range []string{Send, Both} {
		t.Run(mode, func(t *testing.T) {
			a, b := pendingFriends(t, mode)
			x, y := replyPipe(t, a, b)
			question, err := b.queue(a.self.Name, "PRIVATE_PARENT", nil)
			must(t, err)
			deliver(t, y)
			parent := question.Message.ID
			if mode == Both {
				rejectConfirmation(t, a, confirmArgs(parent, "en")...)
				must(t, a.decide(parent, "approve"))
				deliver(t, y)
			}
			rejectConfirmation(t, a, confirmArgs(parent, "en")...)
			const file = "审阅.txt"
			data := []byte("PRIVATE_FILE_BYTES")
			path := filepath.Join(a.path, "share", file)
			must(t, os.WriteFile(path, data, 0600))
			const text = "One reply.\n只发一次。\n\"quoted\" \u200b\x00"
			e := queueConfirmation(t, a, b.self.Name, text, parent, file)
			id := e.Message.ID
			must(t, os.WriteFile(path, []byte("changed after queuing"), 0600))
			other := queueConfirmation(t, a, b.self.Name, "PRIVATE_OTHER", "")
			// The old receiver still sees its original Pending record and
			// wire message. Neither contains the local eligibility marker.
			var q, legacy Pending
			must(t, readJSON(a.file("pending", id), &q))
			must(t, readJSON(a.file("outbox", id), &legacy))
			body, err := json.Marshal(e.Message)
			must(t, err)
			if legacy != q || legacy.Digest != hash(body) || legacy.Direction != "out" ||
				!bytes.Contains(reviewBytes(t, a.file("outbox", id)), []byte("original_hold")) {
				t.Fatal("incompatible local queue record")
			}
			for _, dir := range []string{"pending", "sent"} {
				if bytes.Contains(reviewBytes(t, a.file(dir, id)), []byte("original_hold")) {
					t.Fatal("private marker escaped the outbox")
				}
			}
			before := taskHistoryDisk(t, a)
			check := func(ctx context.Context, s sendDialog) {
				want := sendDialog{Lang: "zh", Self: a.self.Name, Peer: b.self.Name, ID: id, ReplyTo: parent,
					Text: text, Fingerprint: hash(b.card().Key)[:24], Filename: file, Size: int64(len(data)),
					SHA256: hash(data), Expires: time.UnixMilli(q.FirstSeen).Add(24 * time.Hour).UnixMilli()}
				if s != want {
					t.Fatal("wrong snapshot, fingerprint or original deadline")
				}
				if until, ok := ctx.Deadline(); !ok || time.Until(until) > 2*time.Minute {
					t.Fatal("dialog lifetime was unbounded")
				}
				// A user may take time to respond. No transaction lock is held.
				unlock, err := a.trySendDecisionLocks()
				must(t, err)
				unlock()
			}
			confirmChoice(t, a, id, "zh", false, check)
			if !maps.Equal(before, taskHistoryDisk(t, a)) {
				t.Fatal("leaving pending changed local state")
			}
			confirmChoice(t, a, id, "zh", true, check)
			var d Decision
			must(t, readJSON(a.file("decisions", id), &d))
			if d != (Decision{q, "approve"}) || a.regularMessage("pending", id) || !a.regularMessage("outbox", id) ||
				b.regularMessage("inbox", id) || !errors.Is(a.authorize(b.self.Name, other.Message.ID, other.Digest, "out"), errApproval) {
				t.Fatal("wrong decision, direct delivery or release of other mail")
			}
			rejectConfirmation(t, a, confirmArgs(id, "zh")...)
			// A separately invoked transport can now deliver the original
			// immutable message, using exactly the legacy outbox fields.
			deliver(t, x)
			received, ok := b.verifiedMail("inbox", id)
			if !ok || received.Digest != e.Digest || received.Message.Text != text ||
				!bytes.Equal(received.Message.Files[0].Bytes, data) || b.regularMessage("inbox", other.Message.ID) {
				t.Fatal("transfer changed the approved message or sent a neighbor")
			}
			rejectConfirmation(t, a, confirmArgs(id, "en")...)
			must(t, a.decide(other.Message.ID, "deny"))
			if !a.isCancelled(other.Message.ID) {
				t.Fatal("legacy denial lost its cancellation")
			}
		})
	}
}

func TestConfirmSendExactArgumentsAndNoFallback(t *testing.T) {
	a, b := pendingFriends(t, Send)
	e := queueConfirmation(t, a, b.self.Name, "PRIVATE_DRAFT", "")
	id := e.Message.ID
	before := taskHistoryDisk(t, a)
	for _, args := range [][]string{
		{}, {id}, {id, "--show"}, {id, "--lang", "en", "--show"}, {id, "--show", "--lang", "EN"},
		{id, "--show", "--lang", ""}, {id, "--yes", "--lang", "en"}, {id, "--approved", "--lang", "zh"},
		{id, "--show", "--lang", "en", "--approved"}, {id, "--show", "--lang", "zh", id},
		{randomID(), "--show", "--lang", "zh"}, {"../" + id, "--show", "--lang", "en"},
		{strings.Repeat("F", 32), "--show", "--lang", "en"}, {id[:31], "--show", "--lang", "en"},
	} {
		rejectConfirmation(t, a, args...)
	}
	// The real CLI must never treat input from an agent as a desktop action.
	t.Setenv("SSH_CONNECTION", "synthetic")
	input := strings.NewReader("yes\n{\"approved\":true}\n")
	size := input.Len()
	var out bytes.Buffer
	args := append([]string{"as", a.self.Name, "confirm-send"}, confirmArgs(id, "en")...)
	err := selectAgent(t.Context(), args, input, &out)
	if err != errConfirmDialog || out.Len() != 0 || input.Len() != size || !maps.Equal(before, taskHistoryDisk(t, a)) {
		t.Fatal("dialog failure triggered a prompt fallback or changed the hold", err)
	}
}

func TestConfirmSendUnboundAndLostReceipt(t *testing.T) {
	a, b := pendingFriends(t, Send)
	entryHost(t, "")
	const name = "empty.txt"
	must(t, os.WriteFile(filepath.Join(a.path, "share", name), nil, 0600))
	e := queueConfirmation(t, a, b.self.Name, "", "", name)
	id := e.Message.ID
	confirmChoice(t, a, id, "en", false, func(_ context.Context, s sendDialog) {
		if s.Text != "" || s.Filename != name || s.Size != 0 || s.SHA256 != hash(nil) || s.ReplyTo != "" {
			t.Fatal("empty file confused with no file")
		}
	})
	reader, writer := io.Pipe()
	must(t, reader.Close())
	defer writer.Close()
	for _, accept := range []bool{false, true} {
		err := a.confirmSend(t.Context(), confirmArgs(id, "en"), writer, func(context.Context, sendDialog) (bool, error) {
			return accept, nil
		})
		if accept && err != errConfirmResult || !accept && err != errConfirmSend ||
			a.regularMessage("pending", id) == accept || a.regularMessage("decisions", id) != accept {
			t.Fatal("ambiguous owner decision after lost receipt", err)
		}
	}
	rejectConfirmation(t, a, confirmArgs(id, "en")...)
}

type shortSendReceipt struct{}

func (shortSendReceipt) Write(data []byte) (int, error) { return len(data) - 1, nil }

func TestConfirmSendTruncatedReceipt(t *testing.T) {
	a, b := pendingFriends(t, Send)
	id := queueConfirmation(t, a, b.self.Name, "PRIVATE_DRAFT", "").Message.ID
	err := a.confirmSend(t.Context(), confirmArgs(id, "en"), shortSendReceipt{}, func(context.Context, sendDialog) (bool, error) {
		return true, nil
	})
	if err != errConfirmResult || !a.regularMessage("decisions", id) {
		t.Fatal("short receipt treated as success or safe to retry", err)
	}
	rejectConfirmation(t, a, confirmArgs(id, "en")...)
}
