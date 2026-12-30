package main

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
)

func (f checkFixture) pairAgain(t *testing.T) string {
	t.Helper()
	code := randomID()
	_, err := enrollChat(t.Context(), code, "A", f.a.self.Name)
	must(t, err)
	_, err = enrollChat(t.Context(), code, "B", f.b.self.Name)
	must(t, err)
	return code
}

func TestLocalCheckResumeByContact(t *testing.T) {
	f := localChecks(t)
	ctx := t.Context()
	a, b := f.a, f.b
	toA, toB := "@"+a.self.Name, "@"+b.self.Name
	ask := checkInput{Text: "Can an order be billed twice?", SHA256: hash([]byte("v1"))}
	q := f.ask(t, ask.Text, ask.SHA256)
	id := q.Message.ID
	// The owner's most recent meeting is unrelated. B's newer question
	// has the same wording, same version, and the roles reversed.
	other := f.pairAgain(t)
	reverse, err := b.writeCheck(ctx, toA, "ask", "", ask)
	must(t, err)
	deliver(t, f.y)
	if reverse.Message.ID == id {
		t.Fatal("two directions conflated")
	}
	for p, peer := range map[*Profile]string{a: toB, b: toA} {
		page, err := p.checkStatus(ctx, peer, "", 0)
		must(t, err)
		if len(page.Checks) != 2 {
			t.Fatal("lost meeting", page)
		}
		for _, row := range page.Checks {
			if row.Created <= 0 || row.State != "pending" || (row.Role == "asker") != (row.ID == id && p == a || row.ID != id && p == b) {
				t.Fatal("wrong original direction", row)
			}
		}
		blank, err := p.checkStatus(ctx, other, "", 0)
		must(t, err)
		if len(blank.Checks) != 0 {
			t.Fatal("leaked into new meeting")
		}
	}
	if _, err = a.checkAction(ctx, toB, "match", id, checkInput{SHA256: ask.SHA256}); err == nil {
		t.Fatal("asker inspected as reviewer")
	}
	if _, err = b.checkAction(ctx, toA, "result", id, checkInput{SHA256: ask.SHA256}); err == nil {
		t.Fatal("reviewer assumed asker role")
	}
	answer := checkInput{Text: "Line 7 changes the retry key.", SHA256: ask.SHA256, Verdict: "block"}
	if _, err = a.writeCheck(ctx, toB, "reply", id, answer); err == nil {
		t.Fatal("answered own question")
	}
	v, err := b.checkAction(ctx, toA, "match", id, checkInput{SHA256: ask.SHA256})
	must(t, err)
	if v.(checkResult).State != "match" {
		t.Fatal("lost original match")
	}
	r, err := b.writeCheck(ctx, toA, "reply", id, answer)
	must(t, err)
	deliver(t, f.y)
	if r.Message.Check.Pair != q.Message.Check.Pair || r.Message.ReplyTo != id {
		t.Fatal("resumed wrong pair")
	}
	for _, ref := range []string{f.code, toB, b.self.Name} {
		v, err := a.checkAction(ctx, ref, "result", id, checkInput{SHA256: ask.SHA256})
		must(t, err)
		if got := v.(checkResult); got.State != "block" || got.Text != answer.Text || got.ID != r.Message.ID {
			t.Fatal("wrong resumed result", got)
		}
		retry, err := a.writeCheck(ctx, ref, "ask", "", ask)
		must(t, err)
		if retry.Message.ID != id {
			t.Fatal("duplicate question")
		}
	}
	changed := checkInput{SHA256: hash([]byte("v2"))}
	v, err = a.checkAction(ctx, toB, "result", id, changed)
	must(t, err)
	if got := v.(checkResult); got.State != "changed" || got.Reply != r.Message.ID || got.Text != "" {
		t.Fatal("stale finding", got)
	}
	v, err = b.checkAction(ctx, toA, "result", reverse.Message.ID, changed)
	must(t, err)
	if got := v.(checkResult); got.State != "changed" || got.Reply != "" || got.Text != "" {
		t.Fatal("pending question conflated with an answer", got)
	}
	ask.SHA256 = changed.SHA256
	next, err := a.writeCheck(ctx, toB, "ask", "", ask)
	must(t, err)
	if next.Message.ID == id {
		t.Fatal("reused old finding for new revision")
	}
	deliver(t, f.x)
	direct, err := b.writeCheck(ctx, toA, "reply", next.Message.ID, checkInput{Text: "Line 7 now preserves the key.", SHA256: changed.SHA256, Verdict: "pass"})
	must(t, err)
	deliver(t, f.y)
	v, err = a.checkAction(ctx, toB, "result", next.Message.ID, changed)
	must(t, err)
	if got := v.(checkResult); got.State != "pass" || got.ID != direct.Message.ID {
		t.Fatal("new result crossed old meeting", got)
	}
}

func TestLocalCheckRecheckLinksOnlyCompletedBlock(t *testing.T) {
	f := localChecks(t)
	ctx := t.Context()
	oldSHA := hash([]byte("v1"))
	old := f.ask(t, "Will the retry duplicate the order?", oldSHA)
	deliver(t, f.x)
	must(t, f.b.policy(f.a.self.Name, Send))
	oldReply, err := f.b.writeCheck(ctx, "@"+f.a.self.Name, "reply", old.Message.ID, checkInput{
		Text: "The retry can submit twice.", SHA256: oldSHA, Verdict: "block",
	})
	must(t, err)
	if oldReply.State != "awaiting_owner" {
		t.Fatalf("reply skipped owner approval: %s", oldReply.State)
	}
	deliver(t, f.y)
	must(t, f.b.decide(oldReply.Message.ID, "approve"))
	deliver(t, f.y)
	newSHA := hash([]byte("v2"))
	next, err := f.a.writeCheck(ctx, "@"+f.b.self.Name, "ask", "", checkInput{
		Text: "I changed the retry path. Does the duplicate submission remain?", SHA256: newSHA, Previous: old.Message.ID,
	})
	must(t, err)
	if next.Message.ID == old.Message.ID || next.Message.Check.Previous != old.Message.ID {
		t.Fatal("missing independent recheck relation", next.Message.ID, next.Message.Check.Previous)
	}
	deliver(t, f.x)
	status, err := f.b.checkStatus(ctx, "@"+f.a.self.Name, "", 0)
	must(t, err)
	var found *checkItem
	for i := range status.Checks {
		if status.Checks[i].ID == next.Message.ID {
			found = &status.Checks[i]
		}
	}
	if found == nil || found.Previous != old.Message.ID {
		t.Fatal("reviewer did not receive the selected prior question", status)
	}
	nextAgain, err := f.a.writeCheck(ctx, "@"+f.b.self.Name, "ask", "", checkInput{
		Text: "I changed the retry path. Does the duplicate submission remain?", SHA256: newSHA, Previous: old.Message.ID,
	})
	must(t, err)
	if !nextAgain.reused || nextAgain.Message.ID != next.Message.ID {
		t.Fatal("same recheck was not reused")
	}
	_ = oldReply
	// A relation to a pending question is rejected without sending anything.
	pending := f.ask(t, "A pending condition", newSHA)
	if _, err = f.a.writeCheck(ctx, "@"+f.b.self.Name, "ask", "", checkInput{
		Text: "Follow the pending condition", SHA256: hash([]byte("v3")), Previous: pending.Message.ID,
	}); err == nil {
		t.Fatal("linked a question without a completed block")
	}
}

func TestLocalCheckContactDoesNotGuess(t *testing.T) {
	f := localChecks(t)
	ctx := t.Context()
	a, b := f.a, f.b
	toB := "@" + b.self.Name
	ask := checkInput{Text: "Does it work?", SHA256: hash([]byte("draft"))}
	first := f.ask(t, ask.Text, ask.SHA256)
	second, err := a.writeCheck(ctx, f.pairAgain(t), "ask", "", ask)
	must(t, err)
	deliver(t, f.x)
	if first.Message.ID == second.Message.ID {
		t.Fatal("distinct explicit meetings merged")
	}
	if _, err = a.writeCheck(ctx, toB, "ask", "", ask); !errors.Is(err, errCheckMany) {
		t.Fatal("guessed the most recent meeting", err)
	}
	if len(names(filepath.Join(a.path, "sent"))) != 2 {
		t.Fatal("duplicate send during lookup")
	}
	for _, target := range []string{"@", "@" + a.self.Name, "@" + randomID(), "@nonexistent", "@" + toB} {
		if _, err = a.checkStatus(ctx, target, "", 0); err == nil {
			t.Fatal("bad peer", target)
		}
	}
	t.Setenv("CODEX_THREAD_ID", randomID()[:8]+"-1234-5678-9012-34567890abcd")
	if _, err = a.checkStatus(ctx, toB, "", 0); err == nil {
		t.Fatal("unbound chat assumed an identity")
	}
	must(t, a.rememberHere(ctx, new(bytes.Buffer)))
	if _, err = a.checkStatus(ctx, toB, "", 0); err != nil {
		t.Fatal("remembered identity could not resume", err)
	}
	if _, err = b.checkStatus(ctx, "@"+a.self.Name, "", 0); !errors.Is(err, errChatConflict) {
		t.Fatal("foreign chat resumed a check", err)
	}
}
