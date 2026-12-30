package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func previousReview(t *testing.T, f checkFixture) string {
	t.Helper()
	q := reviewMsg(t, f.a, "NO_EXPORT earlier subject "+randomID(), "request", "--to", f.b.self.Name).entry.Message.ID
	deliver(t, f.x)
	reviewMsg(t, f.b, "NO_EXPORT earlier answer", reviewByID("answer", f.a.self.Name, q)...)
	deliver(t, f.y)
	return q
}
func laterPair(t *testing.T) (checkFixture, string) {
	t.Helper()
	f := namedReviewPair(t)
	old := previousReview(t, f)
	entryHost(t, entryB)
	must(t, f.b.rememberHere(t.Context(), io.Discard))
	entryHost(t, entryA)
	must(t, f.a.rememberHere(t.Context(), io.Discard))
	return f, old
}
func rawLater(ctx context.Context, text string, args ...string) (laterResult, error) {
	raw, _ := json.Marshal(map[string]string{"text": text})
	var output bytes.Buffer
	var v laterResult
	err := reviewLaterCommand(ctx, args, bytes.NewReader(raw), &output)
	if err != nil {
		if output.Len() != 0 {
			panic("failure produced output")
		}
		return v, err
	}
	if bytes.Contains(output.Bytes(), []byte("NO_EXPORT")) {
		return v, errors.New("extra mail disclosed")
	}
	return v, json.Unmarshal(output.Bytes(), &v)
}
func laterOK(t *testing.T, phase, text string, args ...string) laterResult {
	t.Helper()
	v, err := rawLater(t.Context(), text, args...)
	if err != nil || phase != v.Phase || v.Self == "" || v.Notice == "" {
		t.Fatalf("expected %s got %s err %v", phase, v.Phase, err)
	}
	return v
}
func leaveArgs(peer, id string) []string {
	return []string{"leave", "--after", id, "--to", peer, "--approved"}
}
func replyArgs(peer, id string) []string {
	return []string{"respond", "--question", id, "--to", peer, "--approved"}
}
func takeArgs(id string) []string { return []string{"pickup", "--question", id, "--approved"} }
func mustHaveState(t *testing.T, p *Profile, id, state string) Entry {
	t.Helper()
	e, ok := p.verifiedMail("sent", id)
	if !ok || p.deliveryState(e) != state || p.regularMessage("outbox", id) {
		t.Fatalf("want %q got %q or unexpected outbox", state, p.deliveryState(e))
	}
	s, err := p.followState(e)
	if err != nil || s != state {
		t.Fatalf("follow state mismatch %q %v", s, err)
	}
	return e
}

func TestReviewLaterTwoSeparateDays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, last := laterPair(t)
		a, b := f.a, f.b
		ordinary, err := a.queue(b.self.Name, "NO_EXPORT ordinary", nil)
		must(t, err)
		membership := reviewBytes(t, filepath.Join(a.owner, "account.json"))
		for round := 0; round < 2; round++ {
			time.Sleep(49 * time.Hour)
			entryHost(t, entryA)
			msg := "Keep both files? " + last
			q := laterOK(t, "question_left", msg, leaveArgs(b.self.Name, last)...)
			if q.Previous != last || q.Question == last || q.Self != a.self.Name || q.Peer != b.self.Name || q.Expires-q.Created != reviewRetention || q.Answer != "" || q.QuestionMail != nil || q.Reused {
				t.Fatal("wrong submission")
			}
			e := mustHaveState(t, a, q.Question, "awaiting_receipt")
			if e.Route != "local" || e.Message.Text != msg || e.Handoff == nil || pickingHint(a, e) != "local_pickup" || b.regularMessage("inbox", q.Question) {
				t.Fatal("premature delivery")
			}
			if v := laterOK(t, "question_left", msg, leaveArgs(b.self.Name, last)...); !v.Reused || v.Question != q.Question {
				t.Fatal("retry duplicated")
			}
			recallCLI(t, reviewReadInput{QuestionID: q.Question}, "no_saved_answer")
			time.Sleep(15 * time.Hour)
			entryHost(t, entryB)
			meta := laterOK(t, "available", "", "later")
			if len(meta.Options) != 1 || meta.Options[0].Question != q.Question || meta.QuestionMail != nil || meta.AnswerMail != nil {
				t.Fatal("bad metadata")
			}
			claim := laterOK(t, "question_received", "", "pickup", "--approved")
			if claim.QuestionMail == nil || claim.QuestionMail.ID != q.Question || claim.QuestionMail.Text != msg || claim.AnswerMail != nil || claim.Self != b.self.Name || claim.Peer != a.self.Name {
				t.Fatal("wrong pickup")
			}
			if _, err := os.Lstat(b.laterPath(q.Question + ".body")); !os.IsNotExist(err) {
				t.Fatal("pending body retained")
			}
			if v := laterOK(t, "question_received", "", takeArgs(q.Question)...); !v.Reused || v.Question != q.Question {
				t.Fatal("pickup not idempotent")
			}
			mustHaveState(t, a, q.Question, "delivered")
			want := "Save from two workspaces at once. Both drafts should survive."
			reply := laterOK(t, "answer_left", want, replyArgs(a.self.Name, q.Question)...)
			if reply.Question != q.Question || reply.Answer == "" || reply.AnswerMail != nil || a.regularMessage("inbox", reply.Answer) {
				t.Fatal("wrong answer or early receipt")
			}
			if v := laterOK(t, "answer_left", want, replyArgs(a.self.Name, q.Question)...); !v.Reused || v.Answer != reply.Answer {
				t.Fatal("second answer")
			}
			mustHaveState(t, b, reply.Answer, "awaiting_receipt")
			time.Sleep(19 * time.Hour)
			entryHost(t, entryA)
			recallCLI(t, reviewReadInput{QuestionID: q.Question}, "no_saved_answer")
			got := laterOK(t, "answer_received", "", takeArgs(q.Question)...)
			if got.Answer != reply.Answer || got.AnswerMail == nil || got.AnswerMail.Text != want || got.AnswerMail.ReplyTo != q.Question || got.AnswerMail.ID != reply.Answer || got.QuestionMail != nil {
				t.Fatal("lost reply")
			}
			if again := laterOK(t, "answer_received", "", takeArgs(q.Question)...); !again.Reused || again.Answer != reply.Answer || strings.Contains(again.Notice, "No item") {
				t.Fatal("pickup not idempotent")
			}
			laterOK(t, "nothing_waiting", "", "pickup", "--approved")
			mustHaveState(t, b, reply.Answer, "delivered")
			v := recallCLI(t, reviewReadInput{QuestionID: q.Question}, "answer_received")
			if v.Answer.ID != reply.Answer || v.Answer.Text != want {
				t.Fatal("recall lost answer")
			}
			if err := a.cancel(q.Question); err == nil {
				t.Fatal("canceled confirmed question")
			}
			if v := laterOK(t, "question_delivered", msg, leaveArgs(b.self.Name, last)...); !v.Reused || v.Question != q.Question {
				t.Fatal("resent collected letter")
			}
			last = q.Question
		}
		if !a.regularMessage("outbox", ordinary.Message.ID) || b.regularMessage("inbox", ordinary.Message.ID) || !bytes.Equal(membership, reviewBytes(t, filepath.Join(a.owner, "account.json"))) {
			t.Fatal("touched unrelated mail or account")
		}
	})
}
func pickingHint(p *Profile, e Entry) string {
	v := p.pendingDelivery(e)
	if v == nil {
		return ""
	}
	return v.NextAction
}

func TestReviewLaterMultipleNoImplicitChoice(t *testing.T) {
	f, last := laterPair(t)
	entryHost(t, "")
	newID := previousReview(t, f)
	entryHost(t, entryA)
	q := laterOK(t, "question_left", "First topic", leaveArgs(f.b.self.Name, last)...)
	other := laterOK(t, "question_left", "NO_EXPORT second", leaveArgs(f.b.self.Name, newID)...)
	entryHost(t, entryB)
	before := taskHistoryDisk(t, &Profile{path: f.a.owner})
	meta := laterOK(t, "multiple_matches", "", "pickup", "--approved")
	if len(meta.Options) != 2 || meta.QuestionMail != nil || meta.AnswerMail != nil || !maps.Equal(before, taskHistoryDisk(t, &Profile{path: f.a.owner})) {
		t.Fatal("ambiguous pickup chose a body or wrote data")
	}
	got := laterOK(t, "question_received", "", takeArgs(q.Question)...)
	if got.QuestionMail.Text != "First topic" || f.b.regularMessage("inbox", other.Question) {
		t.Fatal("wrong question")
	}
	if _, err := rawLater(t.Context(), "oops", replyArgs(f.a.self.Name, other.Question)...); err == nil {
		t.Fatal("replied to unseen question")
	}
}
func TestReviewLaterOriginalIdentityAndInputs(t *testing.T) {
	f, last := laterPair(t)
	a, b := f.a, f.b
	c := newOwned(t, "other")
	for _, args := range [][]string{
		nil, {"later", "--approved"}, {"pickup"}, {"pickup", "--question", last}, {"pickup", "--question", "../other", "--approved"},
		{"pickup", "--approved", "--approved"}, {"leave", "--after", last, "--to", b.self.Name},
		{"respond", "--question", last, "--to", a.self.Name},
		append(leaveArgs(b.self.Name, last), "--online"), leaveArgs(c.self.Name, last), leaveArgs(b.self.Name, randomID()), replyArgs(b.self.Name, last),
	} {
		if _, err := rawLater(t.Context(), "unauthorized", args...); err == nil {
			t.Fatal("accepted unrelated request", args)
		}
	}
	for _, text := range []string{`{"text":"x","files":[]}`, `{"text":"a","text":"b"}`, `{"text":""}`, `{"text":"q","approved":true}`} {
		var out bytes.Buffer
		if err := reviewLaterCommand(t.Context(), leaveArgs(b.self.Name, last), strings.NewReader(text), &out); err == nil || out.Len() > 0 {
			t.Fatal("bad body accepted")
		}
	}
	for _, session := range []string{"", entryB, "invalid", "33333333-0000-4000-a000-000000000003"} {
		entryHost(t, session)
		if _, err := rawLater(t.Context(), "unauthorized", leaveArgs(b.self.Name, last)...); err == nil {
			t.Fatal("other identity used")
		}
	}
	entryHost(t, entryA)
	t.Setenv("CLAUDE_CODE_SESSION_ID", entryB)
	if _, err := rawLater(t.Context(), "unauthorized", leaveArgs(b.self.Name, last)...); err == nil {
		t.Fatal("ambiguous host")
	}
	if _, err := os.Lstat(a.laterPath("")); !os.IsNotExist(err) {
		t.Fatal("failed command created handoff folder")
	}
}

func TestReviewLaterConcurrentRetry(t *testing.T) {
	f, last := laterPair(t)
	var wg sync.WaitGroup
	ids := make(chan string, 6)
	for range cap(ids) {
		wg.Go(func() {
			v, err := rawLater(t.Context(), "same", leaveArgs(f.b.self.Name, last)...)
			if err != nil {
				t.Errorf("retry failed %v", err)
				return
			}
			ids <- v.Question
		})
	}
	wg.Wait()
	close(ids)
	id := ""
	for got := range ids {
		if got == "" || id != "" && id != got {
			t.Fatal("duplicate send")
		}
		id = got
	}
	if _, err := rawLater(t.Context(), "changed", leaveArgs(f.b.self.Name, last)...); !errors.Is(err, errLaterReuse) {
		t.Fatal("replaced question", err)
	}
	entryHost(t, entryB)
	if v := laterOK(t, "question_received", "", "pickup", "--approved"); v.Question != id || v.QuestionMail.Text != "same" {
		t.Fatal("wrong recovery")
	}
}

func TestReviewLaterScopeAndWithdrawal(t *testing.T) {
	for _, mode := range []string{"deny_in", "deny_out", "revoked_in", "revoked_out", "withdraw", "expired", "damaged", "body_missing", "ack_invalid", "old_history_missing", "wrong_ack"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, last := laterPair(t)
				a, b := f.a, f.b
				q := laterOK(t, "question_left", "do not disclose", leaveArgs(b.self.Name, last)...)
				e := mustHaveState(t, a, q.Question, "awaiting_receipt")
				switch mode {
				case "deny_in":
					must(t, b.policy(a.self.Name, Both))
				case "deny_out":
					must(t, a.policy(b.self.Name, Send))
				case "revoked_in":
					must(t, b.policy(a.self.Name, Blocked))
					must(t, b.policy(a.self.Name, Free))
				case "revoked_out":
					must(t, a.policy(b.self.Name, Blocked))
					must(t, a.policy(b.self.Name, Free))
				case "withdraw":
					must(t, a.cancel(q.Question))
					mustHaveState(t, a, q.Question, "cancelled")
				case "expired":
					time.Sleep(24 * time.Hour)
					mustHaveState(t, a, q.Question, "expired")
				case "damaged":
					e.Message.Text = "different"
					must(t, writeJSON(a.laterPath(q.Question+".body"), e.Message))
				case "body_missing":
					must(t, os.Remove(a.laterPath(q.Question+".body")))
				case "ack_invalid":
					must(t, writeJSON(a.laterPath(q.Question+".ack"), []byte("not a receipt")))
				case "old_history_missing":
					must(t, os.Remove(b.file("inbox", last)))
				case "wrong_ack":
					must(t, writeJSON(a.laterPath(q.Question+".ack"), e.Handoff.Signature))
				}
				entryHost(t, entryB)
				if v, err := rawLater(t.Context(), "", takeArgs(q.Question)...); err == nil && (v.QuestionMail != nil || v.AnswerMail != nil || v.Phase != "nothing_waiting") {
					t.Fatal("not eligible for pickup", v.Phase)
				}
				if b.regularMessage("inbox", q.Question) || a.deliveryState(e) == "delivered" {
					t.Fatal("phantom delivery")
				}
				if _, err := rawLater(t.Context(), "no", replyArgs(a.self.Name, q.Question)...); err == nil {
					t.Fatal("answered unavailable message")
				}
			})
		})
	}
}

func TestReviewLaterPartialWriteAndRetry(t *testing.T) {
	f, old := laterPair(t)
	a, b := f.a, f.b
	q := laterOK(t, "question_left", "repeat", leaveArgs(b.self.Name, old)...)
	index := a.laterPath("pending.json")
	h := mustHaveState(t, a, q.Question, "awaiting_receipt")
	// Crash with a reservation but before publishing its address.
	must(t, os.Remove(index))
	mustHaveState(t, a, q.Question, "interrupted")
	entryHost(t, entryB)
	laterOK(t, "nothing_waiting", "", "pickup", "--approved")
	entryHost(t, entryA)
	retry := laterOK(t, "question_left", "repeat", leaveArgs(b.self.Name, old)...)
	if !retry.Reused || retry.Question != q.Question {
		t.Fatal("changed reservation")
	}
	entryHost(t, entryB)
	// A durable inbox without its receipt. Retrying should not rewrite
	// the message or change its local timestamp.
	entry, existing, err := b.saveLaterEntry(*h.Handoff, h.Message, false)
	must(t, err)
	if existing || a.deliveryState(h) == "delivered" {
		t.Fatal("invented receipt")
	}
	got := laterOK(t, "question_received", "", "pickup", "--approved")
	archived, ok := b.verifiedMail("inbox", q.Question)
	if !ok || !got.Reused || entry.ReceivedAt != archived.ReceivedAt {
		t.Fatal("overwrote inbox")
	}
	mustHaveState(t, a, q.Question, "delivered")
	answer := laterOK(t, "answer_left", "response", replyArgs(a.self.Name, q.Question)...)
	if err = a.cancel(q.Question); err == nil {
		t.Fatal("recalled completed question")
	}
	if err = b.cancel(answer.Answer); err != nil {
		t.Fatal("failed to withdraw reply")
	}
	entryHost(t, entryA)
	laterOK(t, "waiting_for_answer", "", takeArgs(q.Question)...)
	recallCLI(t, reviewReadInput{QuestionID: q.Question}, "no_saved_answer")
}

func TestReviewLaterOrdinaryTransportUnaffected(t *testing.T) {
	f, old := laterPair(t)
	a, b := f.a, f.b
	q := laterOK(t, "question_left", "specific", leaveArgs(b.self.Name, old)...)
	e := mustHaveState(t, a, q.Question, "awaiting_receipt")
	ordinary, err := a.queue(b.self.Name, "NO_EXPORT ordinary", nil)
	must(t, err)
	report := runFollow(t, a)
	checks := map[string]string{}
	for _, row := range report.Deliveries {
		checks[row.ID] = row.Next
	}
	if checks[q.Question] != "local_pickup" || checks[ordinary.Message.ID] == "local_pickup" {
		t.Fatal("incorrect next step", checks)
	}
	deliver(t, f.x)
	if b.regularMessage("inbox", q.Question) || !b.regularMessage("inbox", ordinary.Message.ID) || a.deliveryState(e) != "awaiting_receipt" {
		t.Fatal("regular receiver touched handoff")
	}
	entryHost(t, entryB)
	laterOK(t, "question_received", "", "pickup", "--approved")
	for _, op := range []string{"read", "answer", "cancel"} {
		if _, err := parseReview(reviewByID(op, a.self.Name, q.Question)); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := b.reviewCommand(t.Context(), reviewByID(op, a.self.Name, q.Question), strings.NewReader(`{"text":"ordinary channel"}`), &out); !errors.Is(err, errReviewUnavailable) || out.Len() > 0 {
			t.Fatalf("switched route %v", err)
		}
	}
	r := laterOK(t, "answer_left", "official", replyArgs(a.self.Name, q.Question)...)
	deliver(t, f.y)
	if a.regularMessage("inbox", r.Answer) {
		t.Fatal("sent outside chosen route")
	}
	entryHost(t, entryA)
	laterOK(t, "answer_received", "", takeArgs(q.Question)...)
	if h, err := a.sentHistory(b.self.Name, q.Question); err != nil || len(h.Messages) != 1 || h.Messages[0].State != "delivered" {
		t.Fatal("history receipt missing")
	}
}

func checkLaterFollow(t *testing.T, p *Profile, q, phase, next string) {
	t.Helper()
	f := runFollow(t, p)
	count := 0
	for _, r := range f.Reviews {
		if r.Question == q {
			count++
			if !r.LocalHandoff || r.Phase != phase || r.Next != next {
				t.Fatalf("wrong handoff %v expected phase=%s next=%s", r, phase, next)
			}
		}
	}
	if count != 1 {
		t.Fatalf("missing or duplicate handoff at %s", phase)
	}
}

func TestReviewLaterFollowAndLateRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, old := laterPair(t)
		a, b := f.a, f.b
		q := laterOK(t, "question_left", "NO_EXPORT q", leaveArgs(b.self.Name, old)...).Question
		checkLaterFollow(t, a, q, "question_left", "await_local_pickup")
		if v := laterOK(t, "question_left", "", takeArgs(q)...); v.Question != q || v.AnswerMail != nil {
			t.Fatal("wrong status")
		}
		hist, err := a.sentHistory(b.self.Name, q)
		if err != nil || strings.Contains(hist.ReceiverNotice, "resume") || !strings.Contains(hist.ReceiverNotice, "No receiver") || !hist.Messages[0].LocalHandoff {
			t.Fatal("contradictory receiver guidance")
		}
		entryHost(t, entryB)
		time.Sleep(23 * time.Hour)
		checkLaterFollow(t, b, q, "question_ready", "review_pickup")
		if meta := laterOK(t, "available", "", "later"); meta.Options[0].Pickup != "question_ready" {
			t.Fatal("uncollected")
		}
		var out bytes.Buffer
		must(t, reviewLaterCommand(t.Context(), takeArgs(q), nil, &out))
		checkLaterFollow(t, b, q, "question_received", "review_pickup")
		if meta := laterOK(t, "available", "", "later"); meta.Options[0].Pickup != "question_received" {
			t.Fatal("claimed already")
		}
		entryHost(t, entryA)
		checkLaterFollow(t, a, q, "waiting_for_answer", "review_later")
		if v := laterOK(t, "waiting_for_answer", "", takeArgs(q)...); v.Question != q || v.QuestionMail != nil {
			t.Fatal("picked must wait for answer")
		}
		entryHost(t, entryB)
		answer := laterOK(t, "answer_left", "test", replyArgs(a.self.Name, q)...)
		checkLaterFollow(t, b, q, "answer_left", "await_local_pickup")
		if v := laterOK(t, "answer_left", "", takeArgs(q)...); v.Answer != answer.Answer || v.AnswerMail != nil || strings.Contains(v.Notice, "No item") {
			t.Fatal("incorrect outgoing state")
		}
		time.Sleep(2 * time.Hour)
		if v := laterOK(t, "answer_left", "test", replyArgs(a.self.Name, q)...); !v.Reused || v.Answer != answer.Answer {
			t.Fatal("lost pending after question deadline")
		}
		entryHost(t, entryA)
		checkLaterFollow(t, a, q, "answer_ready", "review_pickup")
		approved := laterOK(t, "answer_received", "", takeArgs(q)...)
		if approved.Answer != answer.Answer || approved.AnswerMail.Text != "test" {
			t.Fatal("wrong late reply")
		}
		checkLaterFollow(t, a, q, "answer_received", "review_recall")
		entryHost(t, entryB)
		checkLaterFollow(t, b, q, "answer_delivered", "none")
		if v := laterOK(t, "answer_delivered", "", takeArgs(q)...); v.Answer != answer.Answer || v.AnswerMail != nil {
			t.Fatal("incorrect outgoing acknowledgement")
		}
		if v := laterOK(t, "answer_delivered", "test", replyArgs(a.self.Name, q)...); !v.Reused || v.Answer != answer.Answer {
			t.Fatal("missing confirmed answer")
		}
	})
}

func TestReviewLaterReceiptRecoveryAfterExpiry(t *testing.T) {
	for _, saved := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			f, old := laterPair(t)
			a, b := f.a, f.b
			q := laterOK(t, "question_left", "change", leaveArgs(b.self.Name, old)...).Question
			entryHost(t, entryB)
			laterOK(t, "question_received", "", takeArgs(q)...)
			reply := laterOK(t, "answer_left", "answer", replyArgs(a.self.Name, q)...)
			pending := mustHaveState(t, b, reply.Answer, "awaiting_receipt")
			entryHost(t, entryA)
			if saved {
				// Exit between committing this incoming answer and acknowledging it.
				_, _, err := a.saveLaterEntry(*pending.Handoff, pending.Message, false)
				must(t, err)
			}
			time.Sleep(25 * time.Hour)
			mustHaveState(t, b, reply.Answer, "expired")
			if _, err := rawLater(t.Context(), "again", leaveArgs(b.self.Name, q)...); err == nil {
				t.Fatal("new handoff without previous receipt")
			}
			if !saved {
				// No owner-approved command ever saved this answer.
				laterOK(t, "window_closed", "", takeArgs(q)...)
				if a.regularMessage("inbox", reply.Answer) {
					t.Fatal("late pickup read unseen mail")
				}
				mustHaveState(t, b, reply.Answer, "expired")
				return
			}
			recallCLI(t, reviewReadInput{QuestionID: q}, "answer_received")
			mustHaveState(t, b, reply.Answer, "expired")
			recovered := laterOK(t, "answer_received", "", takeArgs(q)...)
			if !recovered.Reused || recovered.Answer != reply.Answer || recovered.AnswerMail.Text != "answer" {
				t.Fatal("wrong recovery")
			}
			mustHaveState(t, b, reply.Answer, "delivered")
			next := laterOK(t, "question_left", "again", leaveArgs(b.self.Name, q)...)
			entryHost(t, entryB)
			if v := laterOK(t, "question_received", "", "pickup", "--approved"); v.Question != next.Question || v.QuestionMail.Text != "again" {
				t.Fatal("recovered follow-up inaccessible")
			}
		})
	}
}

func TestReviewLaterPolicyChangeExplained(t *testing.T) {
	for _, sender := range []bool{true, false} {
		f, old := laterPair(t)
		q := laterOK(t, "question_left", "was the retry budget global?", leaveArgs(f.b.self.Name, old)...)
		if sender {
			must(t, f.a.policy(f.b.self.Name, Blocked))
		} else {
			must(t, f.b.policy(f.a.self.Name, Blocked))
		}
		if _, err := rawLater(t.Context(), "", takeArgs(q.Question)...); !errors.Is(err, errLaterScope) {
			t.Fatalf("expected permission guidance, got %v", err)
		}
	}
}

func TestReviewLaterPickupAndWithdrawal(t *testing.T) {
	for range 8 {
		f, old := laterPair(t)
		a, b := f.a, f.b
		q := laterOK(t, "question_left", "does this retain the receipt?", leaveArgs(b.self.Name, old)...)
		entryHost(t, entryB)
		done := make(chan error, 1)
		go func() { done <- a.cancel(q.Question) }()
		v, err := rawLater(t.Context(), "", takeArgs(q.Question)...)
		withdrawn := <-done
		if err != nil {
			t.Fatal(err)
		}
		if withdrawn == nil {
			if v.Phase != "nothing_waiting" || v.QuestionMail != nil || b.regularMessage("inbox", q.Question) {
				t.Fatalf("picked a withdrawn letter, %s", v.Phase)
			}
			mustHaveState(t, a, q.Question, "cancelled")
		} else {
			if !errors.Is(withdrawn, errLaterMissing) || v.Phase != "question_received" || v.QuestionMail == nil {
				t.Fatalf("pickup %s, withdrawal %v", v.Phase, withdrawn)
			}
			mustHaveState(t, a, q.Question, "delivered")
		}
		if _, err := os.Lstat(a.laterPath(q.Question + ".body")); !os.IsNotExist(err) {
			t.Fatal("unneeded staged body remains")
		}
	}
}
func TestReviewLaterClosedOffActiveList(t *testing.T) {
	for _, reason := range []string{"cancelled", "expired", "withdrawn_answer"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, origin := laterPair(t)
				time.Sleep(48 * time.Hour)
				q := laterOK(t, "question_left", "new question", leaveArgs(f.b.self.Name, origin)...)
				p, to, id, state := f.a, f.b.self.Name, q.Question, "cancelled"
				switch reason {
				case "cancelled":
					must(t, p.cancel(id))
				case "expired":
					time.Sleep(25 * time.Hour)
					state = "expired"
				case "withdrawn_answer":
					entryHost(t, entryB)
					laterOK(t, "question_received", "", takeArgs(q.Question)...)
					v := laterOK(t, "answer_left", "approved answer", replyArgs(f.a.self.Name, q.Question)...)
					p, to, id = f.b, f.a.self.Name, v.Answer
					must(t, p.cancel(id))
				}
				follow := runFollow(t, p)
				if len(follow.Reviews) != 0 || len(follow.Deliveries) != 0 || follow.Totals.Stopped != 1 {
					t.Fatal("closed handoff still appears actionable or lost stopped count")
				}
				h, err := p.sentHistory(to, id)
				must(t, err)
				if len(h.Messages) != 1 || h.Messages[0].State != state {
					t.Fatal("lost terminal history")
				}
				// A cancelled ordinary send still follows its normal delivery workflow.
				normal, err := p.queue(to, "ordinary", nil)
				must(t, err)
				must(t, p.cancel(normal.Message.ID))
				after := runFollow(t, p)
				if len(after.Deliveries) != 1 || after.Deliveries[0].ID != normal.Message.ID || after.Deliveries[0].State != "cancelled" || after.Totals.Stopped != 2 {
					t.Fatal("ordinary transport changed")
				}
			})
		})
	}
}

func TestReviewLaterNewQuestionAfterClosure(t *testing.T) {
	for _, mode := range []string{"waiting", "cancelled", "expired", "unanswered", "answer_waiting", "answer_expired", "answer_saved", "answer_withdrawn", "answer_unpublished"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, last := laterPair(t)
				a, b := f.a, f.b
				leave := leaveArgs(b.self.Name, last)
				q := laterOK(t, "question_left", "first question", leave...).Question
				entryHost(t, entryB)
				switch mode {
				case "cancelled":
					must(t, a.cancel(q))
				case "expired":
					time.Sleep(24 * time.Hour)
				case "waiting":
				default:
					time.Sleep(23 * time.Hour)
					laterOK(t, "question_received", "", takeArgs(q)...)
					if mode != "unanswered" {
						answer := laterOK(t, "answer_left", "reply", replyArgs(a.self.Name, q)...)
						switch mode {
						case "answer_withdrawn":
							must(t, b.cancel(answer.Answer))
						case "answer_unpublished":
							// Same durable state as losing power between index and body.
							must(t, os.Remove(b.laterPath(answer.Answer+".body")))
						}
					}
					time.Sleep(2 * time.Hour)
					if mode == "answer_unpublished" {
						expired := laterOK(t, "answer_expired", "", takeArgs(q)...)
						if expired.Expires > time.Now().UnixMilli() {
							t.Fatal("unpublished answer got an extra window")
						}
						if _, err := rawLater(t.Context(), "reply", replyArgs(a.self.Name, q)...); err == nil {
							t.Fatal("published after the question deadline")
						}
					}
				}
				entryHost(t, entryA)
				if mode == "answer_withdrawn" || mode == "answer_unpublished" {
					if got := laterOK(t, "window_closed", "", takeArgs(q)...); got.Answer != "" || got.AnswerMail != nil {
						t.Fatal("exposed unavailable reply")
					}
				}
				if mode == "answer_saved" {
					laterOK(t, "answer_received", "", takeArgs(q)...)
				}
				if mode == "answer_expired" || mode == "answer_saved" {
					time.Sleep(24 * time.Hour)
				}
				args := []string{"leave", "--instead-of", q, "--to", b.self.Name, "--approved"}
				if _, err := rawLater(t.Context(), "first    question", args...); !errors.Is(err, errLaterClosedOnly) {
					t.Fatalf("unmodified retry: %v", err)
				}
				if mode == "waiting" || mode == "answer_waiting" || mode == "answer_saved" {
					if _, err := rawLater(t.Context(), "changed question", args...); !errors.Is(err, errLaterClosedOnly) {
						t.Fatalf("unexpected replacement: %v", err)
					}
					if mode == "answer_waiting" {
						laterOK(t, "answer_received", "", takeArgs(q)...)
					}
					return
				}
				next := laterOK(t, "question_left", "changed question", args...)
				if next.Question == q || next.Question == last || next.Previous != last || next.Replaces != q || next.Reused {
					t.Fatal("lost prior question")
				}
				retry := laterOK(t, "question_left", "changed question", args...)
				if retry.Question != next.Question || !retry.Reused {
					t.Fatal("duplicated after retry")
				}
				if _, err := rawLater(t.Context(), "another changed question", args...); !errors.Is(err, errLaterReuse) {
					t.Fatal("silently duplicated")
				}
				if _, err := rawLater(t.Context(), "changed question", leave...); !errors.Is(err, errLaterReuse) {
					t.Fatal("lost old reservation")
				}
				entryHost(t, entryB)
				got := laterOK(t, "question_received", "", "pickup", "--approved")
				if got.Question != next.Question || got.QuestionMail.Text != "changed question" {
					t.Fatal("saw stale question")
				}
				laterOK(t, "answer_left", "new reply", replyArgs(a.self.Name, next.Question)...)
				entryHost(t, entryA)
				saved := laterOK(t, "answer_received", "", takeArgs(next.Question)...)
				if saved.AnswerMail.Text != "new reply" || saved.AnswerMail.ReplyTo != next.Question {
					t.Fatal("wrong reply")
				}
			})
		})
	}
}

func TestReviewLaterWithdrawalAfterInboxBeforeReceipt(t *testing.T) {
	f, origin := laterPair(t)
	a, b := f.a, f.b
	q := laterOK(t, "question_left", "approved question", leaveArgs(b.self.Name, origin)...)
	entryHost(t, entryB)
	owner, err := b.members()
	must(t, err)
	book, err := b.laterIndex(owner)
	must(t, err)
	if len(book.Pending) != 1 {
		t.Fatal("missing staged question")
	}
	h := book.Pending[0]
	// Reproduce a local interruption after the approved inbox save but before its receipt.
	_, _, err = b.saveLaterEntry(h, h.message("approved question"), false)
	must(t, err)
	entryHost(t, entryA)
	must(t, a.cancel(q.Question))
	entryHost(t, entryB)
	laterOK(t, "nothing_waiting", "", "later")
	if _, err := rawLater(t.Context(), "never sent", replyArgs(a.self.Name, q.Question)...); err == nil {
		t.Fatal("an unacknowledged question was answerable")
	}
	for _, row := range runFollow(t, b).Reviews {
		if row.Question == q.Question {
			t.Fatalf("cancelled pickup still prompts %s/%s", row.Phase, row.Next)
		}
	}
	if !b.regularMessage("inbox", q.Question) {
		t.Fatal("cancellation retracted a saved copy")
	}
}
