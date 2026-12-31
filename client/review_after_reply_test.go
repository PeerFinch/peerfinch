package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func afterReplyArgs(peer, id string) []string {
	return []string{"leave", "--after-reply", id, "--to", peer, "--approved"}
}

// Commit the ordinary round through the actual transfer and receipt handlers,
// then use only the two original bindings. Neither endpoint is running.
func directLaterPair(t *testing.T) (a, b *Profile, q, r string) {
	t.Helper()
	a, b = localReviewers(t)
	ca, err := a.get(b.self.Name)
	must(t, err)
	cb, err := b.get(a.self.Name)
	must(t, err)
	features := linkFeatures{replies: true}
	x, y := features.stream(a, ca, "local", nil), features.stream(b, cb, "local", nil)
	x.send, y.send = y.receive, x.receive
	entryHost(t, entryA)
	must(t, a.rememberHere(t.Context(), io.Discard))
	q = askWithWait(t, a, b, "").Message.ID
	deliver(t, &x)
	entryHost(t, entryB)
	must(t, b.rememberHere(t.Context(), io.Discard))
	answer, err := b.queueDirect(t.Context(), a.self.Name, "", "NO_EXPORT old answer", nil, q)
	must(t, err)
	deliver(t, &y)
	entryHost(t, entryA)
	return a, b, q, answer.Message.ID
}

func TestReviewAfterReplyRoundTrip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, old, r := directLaterPair(t)
		originals := map[string][]byte{}
		for _, path := range []string{a.file("sent", old), a.file("inbox", r), b.file("inbox", old), b.file("sent", r), a.file(questionFolder, old), filepath.Join(a.owner, "account.json")} {
			originals[path] = reviewBytes(t, path)
		}
		time.Sleep(72 * time.Hour)
		args := afterReplyArgs(b.self.Name, r)
		if _, err := rawLater(t.Context(), "formal only", leaveArgs(b.self.Name, old)...); err == nil {
			t.Fatal("ordinary question accepted as a completed review")
		}
		question := "New edit: will both names survive?"
		left := laterOK(t, "question_left", question, args...)
		q := left.Question
		if left.Previous != old || left.PreviousAnswer != r || left.Answer != "" || q == old || q == r ||
			!strings.Contains(left.Notice, "pickup --question "+q) || !strings.Contains(left.Notice, "cancel") || left.Reused ||
			b.regularMessage("inbox", q) || left.Expires-left.Created != reviewRetention {
			t.Fatal("incorrect new handoff", left)
		}
		e := mustHaveState(t, a, q, "awaiting_receipt")
		if !e.Message.NamedReview || e.Message.ReplyTo != "" || e.Handoff == nil || e.Handoff.Previous != old || e.Handoff.PreviousAnswer != r ||
			pickingHint(a, e) != "local_pickup" || !e.Handoff.verified(a.card()) {
			t.Fatal("new exchange left ordinary route open")
		}
		d := reviewBytes(t, a.laterPath(q+".origin"))
		var nonce string
		if len(d) != 34 || json.Unmarshal(d, &nonce) != nil || !validID.MatchString(nonce) {
			t.Fatal("unexpected origin metadata")
		}
		if first := laterOK(t, "question_left", question, args...); first.Question != q || !first.Reused {
			t.Fatal("duplicate question")
		}
		if _, err := rawLater(t.Context(), "another change", args...); !errors.Is(err, errLaterReuse) {
			t.Fatal("changed question reused slot", err)
		}
		checkLaterFollow(t, a, q, "question_left", "await_local_pickup")
		entryHost(t, entryB)
		time.Sleep(18 * time.Hour)
		meta := laterOK(t, "available", "", "later")
		if len(meta.Options) != 1 || meta.Options[0].Question != q || meta.QuestionMail != nil || meta.AnswerMail != nil {
			t.Fatal("wrong metadata", meta)
		}
		checkLaterFollow(t, b, q, "question_ready", "review_pickup")
		if _, err := rawLater(t.Context(), "not picked", replyArgs(a.self.Name, q)...); err == nil {
			t.Fatal("answered without pickup")
		}
		got := laterOK(t, "question_received", "", takeArgs(q)...)
		if got.QuestionMail == nil || got.QuestionMail.Text != question || got.Peer != a.self.Name {
			t.Fatal("wrong question")
		}
		checkLaterFollow(t, b, q, "question_received", "review_pickup")
		reply := laterOK(t, "answer_left", "test both", replyArgs(a.self.Name, q)...)
		if reply.Answer == "" || a.regularMessage("inbox", reply.Answer) {
			t.Fatal("reply delivered without pickup")
		}
		if retry := laterOK(t, "answer_left", "test both", replyArgs(a.self.Name, q)...); !retry.Reused || retry.Answer != reply.Answer {
			t.Fatal("duplicated response")
		}
		if _, err := rawLater(t.Context(), "different", replyArgs(a.self.Name, q)...); !errors.Is(err, errLaterReuse) {
			t.Fatal("accepted second response")
		}
		checkLaterFollow(t, b, q, "answer_left", "await_local_pickup")
		entryHost(t, entryA)
		time.Sleep(18 * time.Hour)
		checkLaterFollow(t, a, q, "answer_ready", "review_pickup")
		got = laterOK(t, "answer_received", "", takeArgs(q)...)
		if got.AnswerMail == nil || got.Answer != reply.Answer || got.AnswerMail.Text != "test both" || got.AnswerMail.ReplyTo != q {
			t.Fatal("wrong answer", got)
		}
		checkLaterFollow(t, a, q, "answer_received", "review_recall")
		page, err := a.recentReviews(t.Context(), "")
		must(t, err)
		if len(page.Reviews) != 1 || page.Reviews[0].QuestionID != q || page.Reviews[0].ReviewAnswerID != reply.Answer || page.Reviews[0].State != "delivered" || !page.Reviews[0].LocalHandoff {
			t.Fatal("review recent confused ordinary history", page)
		}
		if recallCLI(t, reviewReadInput{QuestionID: q}, "answer_received").Answer.ID != reply.Answer {
			t.Fatal("lost formal result")
		}
		if again := laterOK(t, "question_delivered", question, args...); !again.Reused || again.Question != q {
			t.Fatal("reopened a completed question")
		}
		entryHost(t, entryB)
		checkLaterFollow(t, b, q, "answer_delivered", "none")
		entryHost(t, entryA)
		if _, err := rawLater(t.Context(), "incorrect", afterReplyArgs(b.self.Name, reply.Answer)...); err == nil {
			t.Fatal("formal reply treated as ordinary")
		}
		laterOK(t, "question_left", "Next review", leaveArgs(b.self.Name, q)...)
		for path, original := range originals {
			if !bytes.Equal(original, reviewBytes(t, path)) {
				t.Fatal("changed original mail or membership")
			}
		}
		if a.running() || b.running() || len(names(filepath.Join(a.path, "outbox"))) != 0 || len(names(filepath.Join(b.path, "outbox"))) != 0 {
			t.Fatal("started transport or queued mail")
		}
	})
}

func TestReviewAfterReplyConcurrent(t *testing.T) {
	a, b, old, r := directLaterPair(t)
	args := afterReplyArgs(b.self.Name, r)
	var wg sync.WaitGroup
	ids := make(chan string, 6)
	for range cap(ids) {
		wg.Go(func() {
			got, err := rawLater(t.Context(), "same change", args...)
			if err != nil || got.Previous != old {
				t.Errorf("concurrent leave: %v", err)
				return
			}
			ids <- got.Question
		})
	}
	wg.Wait()
	close(ids)
	one := ""
	for id := range ids {
		if id == "" || one != "" && id != one {
			t.Fatal("duplicate reservation")
		}
		one = id
	}
	if len(names(filepath.Join(a.path, "sent"))) != 2 {
		t.Fatal("wrong number of sends")
	}
	if all, err := filepath.Glob(a.laterPath("*.origin")); err != nil || len(all) != 1 {
		t.Fatal("duplicate nonce")
	}
	must(t, a.cancel(one))
	if _, err := rawLater(t.Context(), "same change", args...); err == nil {
		t.Fatal("revived cancelled question")
	}
	entryHost(t, entryB)
	laterOK(t, "nothing_waiting", "", "pickup", "--approved")
	entryHost(t, entryA)
	replacement := laterOK(t, "question_left", "new version", "leave", "--instead-of", one, "--to", b.self.Name, "--approved")
	if replacement.Question == one || replacement.Previous != old || replacement.Replaces != one {
		t.Fatal("wrong replacement")
	}
	entryHost(t, entryB)
	laterOK(t, "question_received", "", takeArgs(replacement.Question)...)
}

func TestReviewAfterReplyMissingOrigin(t *testing.T) {
	a, b, _, r := directLaterPair(t)
	args := afterReplyArgs(b.self.Name, r)
	left := laterOK(t, "question_left", "new", args...)
	q := left.Question
	name := a.laterPath(q + ".origin")
	nonce, err := a.laterNonce(q)
	must(t, err)
	entryHost(t, entryB)
	must(t, os.Remove(name))
	if _, err := rawLater(t.Context(), "", takeArgs(q)...); err == nil {
		t.Fatal("picked up without original evidence")
	}
	must(t, writeJSON(name, randomID()))
	if _, err := rawLater(t.Context(), "", takeArgs(q)...); err == nil || b.regularMessage("inbox", q) {
		t.Fatal("picked up with changed nonce")
	}
	entryHost(t, entryA)
	if _, err := rawLater(t.Context(), "new", args...); err == nil {
		t.Fatal("replaced nonce on retry")
	}
	must(t, writeJSON(name, nonce))
	if recovered := laterOK(t, "question_left", "new", args...); !recovered.Reused || recovered.Question != q {
		t.Fatal("retry duplicated")
	}
	entryHost(t, entryB)
	laterOK(t, "question_received", "", takeArgs(q)...)
}

func TestReviewAfterReplyRejectsInvalidRound(t *testing.T) {
	for _, reason := range []string{"wrong_peer", "wrong_reply", "unlinked", "missing_wait", "missing_chat", "wrong_chat", "two_hosts", "not_local", "not_local_reply", "unconfirmed", "no_receipt", "no_reply_capability", "file", "group", "task", "check", "formal", "old_review_marker", "pending", "queued", "cancelled", "approval", "pin", "policy", "revoked", "duplicate", "duplicate_file", "ambiguous_id", "bad_header"} {
		t.Run(reason, func(t *testing.T) {
			a, b, old, answer := directLaterPair(t)
			peer, id := b.self.Name, answer
			q, qOK := a.verifiedMail("sent", old)
			r, rOK := a.verifiedMail("inbox", answer)
			if !qOK || !rOK {
				t.Fatal("invalid test pair")
			}
			switch reason {
			case "wrong_peer":
				peer = newOwned(t, "third").self.Name
			case "wrong_reply":
				id = old
			case "unlinked":
				r.Message.ReplyTo = ""
			case "missing_wait":
				must(t, os.Remove(a.file(questionFolder, old)))
			case "missing_chat":
				entryHost(t, "")
			case "wrong_chat":
				entryHost(t, entryB)
			case "two_hosts":
				t.Setenv("CLAUDE_CODE_SESSION_ID", entryB)
			case "not_local":
				q.Route = "relay"
			case "not_local_reply":
				r.Route = ""
			case "unconfirmed":
				q.State = "awaiting_receipt"
			case "no_receipt":
				r.ReceivedAt = 0
			case "no_reply_capability":
				r.Replies = false
			case "file":
				r.Message.Files = []Attachment{{Name: "test.md", Bytes: []byte("not text")}}
			case "group":
				r.Message.Text = groupPrefix + "invalid"
			case "task":
				r.Historical = true
			case "check":
				r.Message.Check = &checkBinding{}
			case "formal":
				r.Message.NamedReview = true
			case "old_review_marker":
				must(t, a.markReviewMail(answer, hash([]byte("legacy"))))
			case "pending", "cancelled":
				must(t, writeJSON(a.file(reason, old), true))
			case "queued":
				must(t, writeJSON(a.file("outbox", old), true))
			case "approval":
				must(t, writeJSON(a.file("decisions", old), Decision{Pending{old, peer, q.Digest, "out", q.Message.Created}, "approve"}))
			case "pin":
				r.PeerFingerprint = hash(a.card().Key)
			case "policy":
				must(t, b.policy(a.self.Name, Both))
			case "revoked":
				must(t, a.policy(peer, Blocked))
				must(t, a.policy(peer, Free))
			case "duplicate", "duplicate_file":
				second := followPost(t, a, b, 2, 3, old, func(e *Entry) {
					if reason == "duplicate_file" {
						e.Message.Files = []Attachment{{Name: "extra", Bytes: []byte("more")}}
					}
				})
				if _, err := rawLater(t.Context(), "new", afterReplyArgs(peer, second)...); err == nil {
					t.Fatal("accepted other answer")
				}
			case "ambiguous_id":
				must(t, writeJSON(a.file("sent", answer), r))
			case "bad_header":
				must(t, writeJSON(a.file("inbox", randomID()), false))
			}
			storePageEntry(t, a, "sent", q)
			storePageEntry(t, a, "inbox", r)
			if _, err := rawLater(t.Context(), "new", afterReplyArgs(peer, id)...); err == nil {
				t.Fatal("accepted ineligible round")
			}
			if _, err := os.Lstat(a.laterPath("")); !os.IsNotExist(err) {
				t.Fatal("reserved work on failure")
			}
		})
	}
}

func TestReviewAfterReplyRecipientProof(t *testing.T) {
	for _, reason := range []string{"no_question", "no_answer", "changed_question", "changed_answer", "unconfirmed", "wrong_route", "approval", "second_queued", "revoked", "after_pickup", "after_response"} {
		t.Run(reason, func(t *testing.T) {
			a, b, old, answer := directLaterPair(t)
			left := laterOK(t, "question_left", "new review", afterReplyArgs(b.self.Name, answer)...)
			q := left.Question
			entryHost(t, entryB)
			if reason == "after_pickup" || reason == "after_response" {
				laterOK(t, "question_received", "", takeArgs(q)...)
			}
			if reason == "after_response" {
				reply := laterOK(t, "answer_left", "review result", replyArgs(a.self.Name, q)...)
				entryHost(t, entryA)
				must(t, os.Remove(a.file(questionFolder, old)))
				if _, err := rawLater(t.Context(), "", takeArgs(q)...); err == nil || a.regularMessage("inbox", reply.Answer) {
					t.Fatal("accepted with lost wait marker")
				}
				return
			}
			r, ok := b.verifiedMail("sent", answer)
			if !ok {
				t.Fatal("invalid test answer")
			}
			switch reason {
			case "no_question":
				must(t, os.Remove(b.file("inbox", old)))
			case "no_answer":
				must(t, os.Remove(b.file("sent", answer)))
			case "changed_question":
				e, _ := b.verifiedMail("inbox", old)
				e.Message.Text = "another question"
				storePageEntry(t, b, "inbox", e)
			case "changed_answer":
				r.Message.Text = "different"
				storePageEntry(t, b, "sent", r)
			case "unconfirmed":
				r.State = "awaiting_receipt"
				storePageEntry(t, b, "sent", r)
			case "wrong_route":
				r.Route = "direct"
				storePageEntry(t, b, "sent", r)
			case "approval":
				must(t, writeJSON(b.file("decisions", answer), true))
			case "second_queued", "after_pickup":
				_, err := b.queueDirect(t.Context(), a.self.Name, "", "not yet delivered", nil, old)
				must(t, err)
			case "revoked":
				must(t, a.policy(b.self.Name, Send))
			}
			if reason == "after_pickup" {
				if _, err := rawLater(t.Context(), "new answer", replyArgs(a.self.Name, q)...); err == nil {
					t.Fatal("lost original evidence before respond")
				}
				return
			}
			got, err := rawLater(t.Context(), "", takeArgs(q)...)
			if err == nil && got.QuestionMail != nil || b.regularMessage("inbox", q) {
				t.Fatal("accepted wrong local history")
			}
			if _, err := os.Lstat(b.laterPath(q + ".ack")); !os.IsNotExist(err) {
				t.Fatal("issued unverified receipt")
			}
		})
	}
}

func TestReviewAfterReplyInput(t *testing.T) {
	a, b, _, answer := directLaterPair(t)
	valid := afterReplyArgs(b.self.Name, answer)
	for _, args := range [][]string{valid[:5], append(append([]string{}, valid...), "--approved"), afterReplyArgs("@"+b.self.Name, answer),
		afterReplyArgs(a.self.Name, answer), afterReplyArgs(b.self.Name, "../bad"), {"respond", "--after-reply", answer, "--to", b.self.Name, "--approved"}} {
		if _, err := rawLater(t.Context(), "new", args...); err == nil {
			t.Fatal("accepted invalid args", args)
		}
	}
	for _, body := range []string{`{"text":"x","files":[]}`, `{"text":"a","text":"b"}`, `{"text":" "}`, `{"text":"x","reply_to":"id"}`, `{"text":"x"}{}`} {
		var out bytes.Buffer
		if err := reviewLaterCommand(t.Context(), valid, strings.NewReader(body), &out); err == nil || out.Len() != 0 {
			t.Fatal("accepted invalid input")
		}
	}
	if _, err := os.Lstat(a.laterPath("")); !os.IsNotExist(err) {
		t.Fatal("created reservation")
	}
}

func TestReviewAfterReplyRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, _, answer := directLaterPair(t)
		args := afterReplyArgs(b.self.Name, answer)
		left := laterOK(t, "question_left", "new edit", args...)
		q := left.Question
		// Simulate an interrupted publication between index and body.
		must(t, os.Remove(a.laterPath(q+".body")))
		entryHost(t, entryB)
		laterOK(t, "nothing_waiting", "", "pickup", "--approved")
		entryHost(t, entryA)
		if retry := laterOK(t, "question_left", "new edit", args...); !retry.Reused || retry.Question != q {
			t.Fatal("lost reservation")
		}
		entryHost(t, entryB)
		laterOK(t, "question_received", "", takeArgs(q)...)
		reply := laterOK(t, "answer_left", "test recovery", replyArgs(a.self.Name, q)...)
		sent := mustHaveState(t, b, reply.Answer, "awaiting_receipt")
		entryHost(t, entryA)
		// The approved local inbox write succeeded. Its receipt did not.
		_, _, err := a.saveLaterEntry(*sent.Handoff, sent.Message, false)
		must(t, err)
		time.Sleep(25 * time.Hour)
		mustHaveState(t, b, reply.Answer, "expired")
		nonce, err := a.laterNonce(q)
		must(t, err)
		must(t, os.Remove(a.laterPath(q+".origin")))
		if _, err := rawLater(t.Context(), "", takeArgs(q)...); err == nil {
			t.Fatal("issued receipt despite lost provenance")
		}
		mustHaveState(t, b, reply.Answer, "expired")
		must(t, writeJSON(a.laterPath(q+".origin"), nonce))
		got := laterOK(t, "answer_received", "", takeArgs(q)...)
		if !got.Reused || got.Answer != reply.Answer || got.AnswerMail.Text != "test recovery" {
			t.Fatal("lost saved answer")
		}
		mustHaveState(t, b, reply.Answer, "delivered")
	})
}

func TestReviewAfterReplyWithdrawalAndExpiry(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			a, b, _, answer := directLaterPair(t)
			args := afterReplyArgs(b.self.Name, answer)
			q := laterOK(t, "question_left", "new edit", args...).Question
			if cancel {
				// Even with a missing nonce, earlier clients and this sender
				// can still stop the exact old reservation without resending.
				must(t, os.Remove(a.laterPath(q+".origin")))
				must(t, a.cancel(q))
				mustHaveState(t, a, q, "cancelled")
			} else {
				time.Sleep(24 * time.Hour)
				mustHaveState(t, a, q, "expired")
			}
			if _, err := rawLater(t.Context(), "new edit", args...); err == nil {
				t.Fatal("renewed closed question")
			}
			entryHost(t, entryB)
			laterOK(t, "nothing_waiting", "", "pickup", "--approved")
			if b.regularMessage("inbox", q) {
				t.Fatal("claimed after closure")
			}
		})
	}
}

func TestReviewAfterReplySerializeAnswer(t *testing.T) {
	a, b, _, answer := directLaterPair(t)
	q := laterOK(t, "question_left", "new edit", afterReplyArgs(b.self.Name, answer)...).Question
	entryHost(t, entryB)
	laterOK(t, "question_received", "", takeArgs(q)...)
	args := replyArgs(a.self.Name, q)
	release, err := b.tryLockOutbox()
	must(t, err)
	_, err = rawLater(t.Context(), "new result", args...)
	release()
	if err == nil {
		t.Fatal("raced another reply")
	}
	// A queued direct answer must not be duplicated on the local handoff.
	_, err = b.queueDirect(t.Context(), a.self.Name, "", "already answered", nil, q)
	must(t, err)
	if _, err := rawLater(t.Context(), "new result", args...); err == nil {
		t.Fatal("answered twice")
	}
	if _, err := os.Lstat(filepath.Join(b.path, ".review-reply-"+q+".json")); !os.IsNotExist(err) {
		t.Fatal("reserved second answer")
	}
}

func TestReviewAfterReplyDoesNotDowngradeReview(t *testing.T) {
	f, prior := laterPair(t)
	prev, err := f.a.recentReviews(t.Context(), "")
	must(t, err)
	if len(prev.Reviews) != 1 || prev.Reviews[0].QuestionID != prior || prev.Reviews[0].ReviewAnswerID == "" {
		t.Fatal("missing formal review fixture")
	}
	if _, err := rawLater(t.Context(), "wrong type", afterReplyArgs(f.b.self.Name, prev.Reviews[0].ReviewAnswerID)...); err == nil {
		t.Fatal("accepted formal answer")
	}
	q := laterOK(t, "question_left", "proper continuation", leaveArgs(f.b.self.Name, prior)...).Question
	// A nonce alone does not change the authenticated type of this exchange.
	must(t, writeJSON(f.a.laterPath(q+".origin"), randomID()))
	entryHost(t, entryB)
	if _, err := rawLater(t.Context(), "", takeArgs(q)...); err == nil || f.b.regularMessage("inbox", q) {
		t.Fatal("downgraded a formal continuation")
	}
	must(t, os.Remove(f.b.laterPath(q+".origin")))
	laterOK(t, "question_received", "", takeArgs(q)...)
}
