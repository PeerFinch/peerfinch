package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestFollowUpReviewsLocalEvidence(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	runReview(t, a, "invite")
	if result := runFollow(t, a); result.Reviews == nil || result.Totals.Reviews != 0 {
		t.Fatal("listed an unaccepted invitation")
	}
	code := reviewPair(t, a, b)
	accepted := runReview(t, a, "status", code)
	check := func(p *Profile, phase, q, r string) followResult {
		t.Helper()
		result := runFollow(t, p)
		if result.Totals.Reviews != 1 || len(result.Reviews) != 1 {
			t.Fatal("missing review")
		}
		row := result.Reviews[0]
		role, peer := "asker", b.self.Name
		if p == b {
			role, peer = "reviewer", a.self.Name
		}
		if row.Peer != peer || row.Role != role || row.Phase != phase || row.Question != q || row.Reply != r ||
			row.Expires != accepted.Expires || row.Updated < accepted.Accepted || row.Next != "resume_original_chat" {
			t.Fatalf("wrong local evidence, want %s: %+v", phase, row)
		}
		raw, err := json.Marshal(result)
		must(t, err)
		for _, secret := range []string{code, reviewKey(code), hash(a.card().Key), hash(b.card().Key), reviewStamp(q, reviewKey(code)), "NO_EXPORT", a.owner} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatal("exposed private review data")
			}
		}
		return result
	}
	if got := check(a, "not_asked", "", ""); got.Totals != (followTotals{Reviews: 1}) || got.Reviews[0].Updated != accepted.Accepted {
		t.Fatal("acceptance invented mail")
	}
	check(b, "waiting_for_question", "", "")
	must(t, a.policy(b.self.Name, Send))
	q := reviewMsg(t, a, "NO_EXPORT question", "ask", code, "--to", b.self.Name).entry.Message.ID
	if got := check(a, "question_unconfirmed", q, ""); got.Totals.Deliveries != 1 || got.Deliveries[0].Next != "review_approval" {
		t.Fatal("lost pending approval")
	}
	check(b, "waiting_for_question", "", "")
	must(t, a.decide(q, "approve"))
	deliver(t, f.x)
	check(a, "waiting_for_answer", q, "")
	check(b, "question_received", q, "")
	_, err := b.queueDirect(t.Context(), a.self.Name, "", "NO_EXPORT ordinary reply", nil, q)
	must(t, err)
	deliver(t, f.y)
	check(a, "waiting_for_answer", q, "")
	r := reviewMsg(t, b, "NO_EXPORT answer", "answer", code, "--reply-to", q).entry.Message.ID
	check(b, "answer_unconfirmed", q, r)
	check(a, "waiting_for_answer", q, "")
	deliver(t, f.y)
	check(b, "answer_delivered", q, r)
	expected := check(a, "answer_received", q, r)
	if expected.Totals.Sent != 1 || expected.Totals.Received != 2 || expected.Totals.Checks != 0 {
		t.Fatal("changed direct mail or file check counts")
	}

	// No reading of the other side's saved copies, no rewriting the book.
	must(t, os.WriteFile(b.file("sent", r), []byte("{"), 0600))
	must(t, os.WriteFile(b.file("inbox", q), []byte("{"), 0600))
	path := filepath.Join(a.owner, reviewFile)
	before := reviewBytes(t, path)
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	var viaTool followResult
	must(t, invoke(t.Context(), client, "follow_up", map[string]any{"peer": "@" + b.self.Name}, &viaTool))
	if !reflect.DeepEqual(expected, viaTool) || !bytes.Equal(before, reviewBytes(t, path)) {
		t.Fatal("MCP changed local state or disagreed with the CLI")
	}
	runReview(t, a, "cancel", code)
	if got := runFollow(t, a); got.Totals.Reviews != 0 || got.Totals.Received != 2 {
		t.Fatal("cancellation changed mail history")
	}
}

func TestFollowUpReviewsSinceAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := localChecks(t)
		a, b := f.a, f.b
		code := reviewPair(t, a, b)
		q := reviewMsg(t, a, "NO_EXPORT question", "ask", code, "--to", b.self.Name).entry.Message.ID
		time.Sleep(time.Hour)
		received := time.Now().UnixMilli()
		deliver(t, f.x)
		since := strconv.FormatInt(received, 10)
		if got := runFollow(t, b, "--since", since); len(got.Reviews) != 1 || got.Reviews[0].Updated != received {
			t.Fatal("missed local receipt")
		}
		if got := runFollow(t, a, "--since", since); len(got.Reviews) != 0 {
			t.Fatal("included older sent mail")
		}
		reviewMsg(t, b, "NO_EXPORT answer", "answer", code, "--reply-to", q)
		time.Sleep(time.Hour)
		received = time.Now().UnixMilli()
		deliver(t, f.y)
		if got := runFollow(t, a, "--since", strconv.FormatInt(received, 10)); len(got.Reviews) != 1 || got.Reviews[0].Question != q || got.Reviews[0].Updated != received {
			t.Fatal("reply did not bring back original question")
		}
		path := filepath.Join(a.owner, reviewFile)
		before := reviewBytes(t, path)
		time.Sleep(22 * time.Hour)
		if got := runFollow(t, a); got.Totals.Reviews != 0 || got.Totals.Received != 1 || !bytes.Equal(before, reviewBytes(t, path)) {
			t.Fatal("expiry changed mail or rewrote the invitation book")
		}
	})
}

func TestFollowUpReviewsPagesAndScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := localReviewers(t)
		c := newOwned(t, "other")
		ownName(t, b, "Review desk")
		reviewPair(t, c, b)
		reviewPair(t, a, c)
		var code string
		for range followPageSize + 1 {
			time.Sleep(time.Millisecond)
			code = reviewPair(t, a, b)
		}
		if got := runFollow(t, a); got.Totals.Reviews != followPageSize+2 {
			t.Fatal("listed another pair or missed a local review")
		}
		first := runFollow(t, a, "Review desk")
		if first.Totals.Reviews != followPageSize+1 || len(first.Reviews) != followPageSize || first.NextAfter == "" {
			t.Fatal("wrong first review page")
		}
		next := runFollow(t, a, "Review desk", "--after", first.NextAfter)
		if len(next.Reviews) != 1 || next.NextAfter != "" || next.Totals != first.Totals {
			t.Fatal("wrong final page or totals")
		}
		for i, row := range append(first.Reviews, next.Reviews...) {
			if row.Peer != b.self.Name || row.Updated != first.Reviews[0].Updated-int64(i) {
				t.Fatal("unstable order or crossed scope")
			}
		}
		runReview(t, b, "cancel", code)
		if _, err := a.followUp(t.Context(), followInput{Peer: "Review desk", After: messageRef(first.NextAfter)}); !errors.Is(err, errFollowCursor) {
			t.Fatal("accepted stale cursor")
		}
		must(t, b.policy(a.self.Name, Blocked))
		if got := runFollow(t, a); len(got.Reviews) != 1 || got.Reviews[0].Peer != c.self.Name {
			t.Fatal("ignored reverse block")
		}
		must(t, a.policy(c.self.Name, Blocked))
		if got := runFollow(t, a); len(got.Reviews) != 0 {
			t.Fatal("ignored own block")
		}
	})
}

func TestFollowUpReviewsFailClosed(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	q := reviewMsg(t, a, "NO_EXPORT question", "ask", code, "--to", b.self.Name).entry.Message.ID
	rejected := func() {
		t.Helper()
		var out bytes.Buffer
		if err := a.followCommand(t.Context(), nil, &out); !errors.Is(err, errFollowData) || out.Len() != 0 {
			t.Fatal("unverified records gave partial output", err)
		}
	}
	path := filepath.Join(a.owner, reviewFile)
	var book reviewBook
	must(t, readJSON(path, &book))
	key := reviewKey(code)
	row := book.Items[key]
	row.B.Pin = hash([]byte("replaced"))
	must(t, writeJSON(path, book))
	if got := runFollow(t, a); got.Totals.Reviews != 0 {
		t.Fatal("followed a replaced peer")
	}
	row.B.Pin = hash(b.card().Key)
	must(t, writeJSON(path, book))
	marker := filepath.Join(a.owner, reviewMailDir, q)
	original := reviewBytes(t, marker)
	must(t, os.WriteFile(marker, []byte(strings.Repeat("0", 64)), 0600))
	rejected()
	must(t, os.WriteFile(marker, original, 0600))
	must(t, os.Remove(a.file("sent", q)))
	rejected()
	must(t, os.WriteFile(path, []byte("{"), 0600))
	rejected()
}

func TestFollowUpReviewsRequireBoundIdentity(t *testing.T) {
	host := identityChat(t)
	a, b := newOwned(t, "builder"), newOwned(t, "reviewer")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	reviewPair(t, a, b)
	t.Setenv("CLAUDE_CODE_SESSION_ID", host.Session)
	if _, err := a.followUp(t.Context(), followInput{}); !errors.Is(err, errFollowIdentity) {
		t.Fatal("unbound host", err)
	}
	must(t, host.saveIdentity(a))
	if _, err := b.followUp(t.Context(), followInput{}); !errors.Is(err, errChatConflict) {
		t.Fatal("wrong identity", err)
	}
	if got := runFollow(t, a); got.Totals.Reviews != 1 {
		t.Fatal("bound review missing")
	}
	must(t, b.policy(a.self.Name, Send))
	file := b.file("personal", a.self.Name)
	if err := os.Rename(file, file+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file+".saved", file); err == nil {
		if got := runFollow(t, a); got.Totals.Reviews != 0 {
			t.Fatal("followed a linked peer policy")
		}
	}
}
