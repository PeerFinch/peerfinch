package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func reviewPair(t *testing.T, a, b *Profile) string {
	t.Helper()
	code := runReview(t, a, "invite").Code
	runReview(t, b, "accept", code, "--from", a.self.Name)
	return code
}

func reviewMsg(t *testing.T, p *Profile, text string, args ...string) reviewResult {
	t.Helper()
	r, err := parseReview(args)
	must(t, err)
	r.text = text
	v, err := p.reviewAction(t.Context(), r)
	must(t, err)
	return v
}

func TestReviewExchangeReadsOnlyTheApprovedQuestion(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	one, two := reviewPair(t, a, b), reviewPair(t, a, b)
	if runReview(t, a, "status", one).Question != nil {
		t.Fatal("status read content")
	}
	ask := func(code string) reviewResult {
		return reviewMsg(t, a, "Did the save finish?", "ask", code, "--to", b.self.Name)
	}
	q := ask(one).entry.Message.ID
	if q2 := ask(two).entry.Message.ID; q == q2 {
		t.Fatal("different invitations collapsed")
	}
	if runReview(t, b, "read", one).Question != nil {
		t.Fatal("read undelivered question")
	}
	_, err := a.queueDirect(t.Context(), b.self.Name, "", "unrelated", nil, "")
	must(t, err)
	deliver(t, f.x)
	got := runReview(t, b, "read", one)
	if got.Question == nil || got.Question.ID != q || got.Question.Text != "Did the save finish?" || got.Answer != nil || got.SourceNotice == "" {
		t.Fatalf("wrong question: %+v", got)
	}
	wrong, _ := parseReview([]string{"answer", two, "--reply-to", q})
	wrong.text = "wrong"
	if _, err := b.reviewAction(t.Context(), wrong); !errors.Is(err, errReviewUnavailable) {
		t.Fatal(err)
	}
	respond := func() reviewResult {
		return reviewMsg(t, b, "Close during save and reopen.", "answer", one, "--reply-to", q)
	}
	r := respond()
	if r.entry.Message.ReplyTo != q || r.Reused {
		t.Fatal("missing parent")
	}
	retry := respond()
	if !retry.Reused || retry.entry.Message.ID != r.entry.Message.ID {
		t.Fatal("duplicate response")
	}
	if runReview(t, a, "read", one).Answer != nil {
		t.Fatal("read before arrival")
	}
	deliver(t, f.y)
	_, err = b.queueDirect(t.Context(), a.self.Name, "", "unrelated answer", nil, q)
	must(t, err)
	deliver(t, f.y)
	a, err = namedProfile(a.self.Name)
	must(t, err)
	page := runReview(t, a, "read", one)
	if page.Answer == nil || page.Answer.Text != r.entry.Message.Text || page.Answer.ReplyTo != q || page.Answer.ID != r.entry.Message.ID || page.Question.State != "delivered" {
		t.Fatal("wrong saved answer", page)
	}
	if runReview(t, a, "read", two).Answer != nil {
		t.Fatal("leaked to another invitation")
	}
	if s := runReview(t, a, "status", one); s.Question != nil || s.Answer != nil {
		t.Fatal("status disclosed the conversation")
	}
	if next := ask(one); !next.Reused || next.entry.Message.ID != q {
		t.Fatal("retry sent another question")
	}
	book := string(reviewBytes(t, filepath.Join(a.owner, reviewFile)))
	for _, secret := range []string{one, two, page.Question.Text, page.Answer.Text} {
		if strings.Contains(book, secret) {
			t.Fatal("invitation leaked a code or text")
		}
	}
	must(t, b.policy(a.self.Name, Blocked))
	rejectReview(t, a, errReviewUnavailable, "read", one)
	runReview(t, b, "cancel", one)
	rejectReview(t, a, errReviewUnavailable, "read", one)
}

func TestReviewExchangeApprovalAndInterruptedSend(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	code := reviewPair(t, a, b)
	must(t, a.policy(b.self.Name, Send))
	args := []string{"ask", code, "--to", b.self.Name}
	q := reviewMsg(t, a, "ship?", args...)
	if q.entry.State != "awaiting_owner" {
		t.Fatal(q.entry.State)
	}
	id := q.entry.Message.ID
	deliver(t, f.x)
	if runReview(t, b, "read", code).Question != nil {
		t.Fatal("leaked pending text")
	}
	r, _ := parseReview(args)
	r.text = "changed"
	if _, err := a.reviewAction(t.Context(), r); !errors.Is(err, errReviewRecorded) {
		t.Fatal(err)
	}
	r.text = "ship?"
	if !reviewMsg(t, a, r.text, args...).Reused {
		t.Fatal("retry created new approval")
	}
	if len(names(filepath.Join(a.path, "outbox"))) != 1 {
		t.Fatal("extra offer")
	}
	must(t, os.Remove(a.file("outbox", id)))
	if runReview(t, a, "read", code).Question.State != "interrupted" {
		t.Fatal("orphan appears queued")
	}
	if _, err := a.reviewAction(t.Context(), r); !errors.Is(err, errReviewStopped) {
		t.Fatal(err)
	}
	must(t, os.Remove(a.file("sent", id)))
	if _, err := a.reviewAction(t.Context(), r); !errors.Is(err, errReviewStopped) {
		t.Fatal(err)
	}
	if len(names(filepath.Join(a.path, "sent"))) != 0 || len(names(filepath.Join(a.path, "outbox"))) != 0 {
		t.Fatal("reissued missing send")
	}
}

func TestReviewExchangeRace(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	r, err := parseReview([]string{"ask", code, "--to", b.self.Name})
	must(t, err)
	r.text = "deadline?"
	var group sync.WaitGroup
	type result struct {
		v   reviewResult
		err error
	}
	done := make(chan result, 8)
	for i := 0; i < cap(done); i++ {
		p, err := namedProfile(a.self.Name)
		must(t, err)
		group.Go(func() { v, e := p.reviewAction(t.Context(), r); done <- result{v, e} })
	}
	group.Wait()
	close(done)
	id := ""
	created := 0
	for outcome := range done {
		must(t, outcome.err)
		v := outcome.v
		if !v.Reused {
			created++
		}
		if id != "" && v.entry.Message.ID != id {
			t.Fatal("multiple requests")
		}
		id = v.entry.Message.ID
	}
	if created != 1 || len(names(filepath.Join(a.path, "sent"))) != 1 {
		t.Fatal("concurrent send duplicated")
	}
}

func TestReviewExchangeScopedInput(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	ask := []string{"ask", code, "--to", b.self.Name}
	for _, input := range []string{"", `{"text":""}`, `{"text":1}`, `{"text":"ok","text":"again"}`, `{"Text":"wrong"}`, `{"text":"ok","files":[]}`, `{"text":"a"}{}`, `{"text":"` + code + `"}`, `{"text":"` + strings.Repeat("a", MaxText+1) + `"}`} {
		var output bytes.Buffer
		err := a.reviewCommand(t.Context(), ask, strings.NewReader(input), &output)
		if !errors.Is(err, errReviewText) || output.Len() != 0 {
			t.Fatal("invalid input accepted", err)
		}
	}
	if len(names(filepath.Join(a.path, "sent"))) != 0 {
		t.Fatal("invalid message queued")
	}
	must(t, a.policy(b.self.Name, Send))
	var output bytes.Buffer
	must(t, a.reviewCommand(t.Context(), ask, strings.NewReader(`{"text":"明天发版？"}`), &output))
	var v reviewResult
	must(t, json.Unmarshal(output.Bytes(), &v))
	if v.Receipt == nil || v.Receipt.State != "awaiting_owner" || v.Receipt.To != b.self.Name || strings.Contains(output.String(), "明天发版") {
		t.Fatal("unexpected receipt", v)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(b.reviewCommand(ctx, []string{"read", code, "--wait", "1"}, nil, &output), context.Canceled) {
		t.Fatal("cancellation ignored")
	}
}

func TestReviewWaitDoesNotBlockAccept(t *testing.T) {
	a, b := localReviewers(t)
	code := runReview(t, a, "invite").Code
	goAccept := make(chan error, 1)
	go func() {
		time.Sleep(80 * time.Millisecond)
		r, _ := parseReview([]string{"accept", code, "--from", a.self.Name})
		_, e := b.reviewAction(t.Context(), r)
		goAccept <- e
	}()
	got := runReview(t, a, "status", code, "--wait", "3")
	must(t, <-goAccept)
	if got.State != "accepted" || got.Peer != b.self.Name {
		t.Fatal(got)
	}
}

func TestReviewCloseStopsOnlyMyOwnPendingDelivery(t *testing.T) {
	for _, answer := range []bool{false, true} {
		f := localChecks(t)
		code := reviewPair(t, f.a, f.b)
		p, peer := f.a, f.b
		id := reviewMsg(t, p, "Which change?", "ask", code, "--to", peer.self.Name).entry.Message.ID
		if answer {
			deliver(t, f.x)
			p, peer = f.b, f.a
			id = reviewMsg(t, p, "Try a timeout", "answer", code, "--reply-to", id).entry.Message.ID
		}
		normal, err := p.queue(peer.self.Name, "Which change?", nil)
		must(t, err)
		got := runReview(t, p, "cancel", code)
		if got.State != "canceled" || got.OwnDelivery != "cancelled" || got.CancelNotice == "" || got.Peer != "" || got.Question != nil || got.Answer != nil {
			t.Fatal("missing accurate close status", got)
		}
		if !p.isCancelled(id) || p.regularMessage("outbox", id) || p.isCancelled(normal.Message.ID) || !p.regularMessage("outbox", normal.Message.ID) {
			t.Fatal("failed to isolate pending delivery")
		}
		if answer {
			deliver(t, f.y)
		} else {
			deliver(t, f.x)
		}
		if peer.regularMessage("inbox", id) || !peer.regularMessage("inbox", normal.Message.ID) {
			t.Fatal("wrong mail reached peer")
		}
	}
}
func TestReviewCloseDoesNotRecallDeliveredOrSomeoneElsesMail(t *testing.T) {
	f := localChecks(t)
	for _, delivered := range []bool{true, false} {
		code := reviewPair(t, f.a, f.b)
		id := reviewMsg(t, f.a, "One risk?", "ask", code, "--to", f.b.self.Name).entry.Message.ID
		if delivered {
			deliver(t, f.x)
			if out := runReview(t, f.a, "cancel", code); out.OwnDelivery != "delivered" || out.CancelNotice == "" {
				t.Fatal("did not report prior delivery", out)
			}
		} else {
			if out := runReview(t, f.b, "cancel", code); out.OwnDelivery != "" || out.CancelNotice == "" {
				t.Fatal("read another participant's mail", out)
			}
			deliver(t, f.x)
		}
		if f.a.isCancelled(id) || !f.b.regularMessage("inbox", id) {
			t.Fatal("recalled prior delivery")
		}
	}
}
func TestReviewCloseDamagedInvitationNeverCancelsOtherMail(t *testing.T) {
	f := localChecks(t)
	code := reviewPair(t, f.a, f.b)
	other := reviewPair(t, f.a, f.b)
	id := reviewMsg(t, f.a, "One risk?", "ask", other, "--to", f.b.self.Name).entry.Message.ID
	path := filepath.Join(f.a.owner, reviewFile)
	var book reviewBook
	must(t, readJSON(path, &book))
	rec := book.Items[reviewKey(code)]
	rec.Question = id
	book.Items[reviewKey(code)] = rec
	must(t, writeJSON(path, book))
	rejectReview(t, f.a, errReviewData, "read", code)
	rejectReview(t, f.b, errReviewData, "read", code)
	out := runReview(t, f.a, "cancel", code)
	if out.OwnDelivery != "unverified" || out.CancelNotice == "" || f.a.isCancelled(id) || !f.a.regularMessage("outbox", id) {
		t.Fatal("damaged review affected another send", out)
	}
	if got := runReview(t, f.a, "cancel", other); got.OwnDelivery != "cancelled" {
		t.Fatal("failed to cancel true reservation", got)
	}
}
