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
	"testing/synctest"
	"time"
)

func recallCLI(t *testing.T, query reviewReadInput, phase string) reviewResult {
	t.Helper()
	params := map[string]string{}
	for key, value := range map[string]string{"topic": query.Topic, "question_id": query.QuestionID, "previous_question_id": query.Previous, "before": query.Before} {
		if value != "" {
			params[key] = value
		}
	}
	raw, err := json.Marshal(params)
	must(t, err)
	var b bytes.Buffer
	must(t, reviewRecallCommand(t.Context(), bytes.NewReader(raw), &b))
	var v reviewResult
	must(t, json.Unmarshal(b.Bytes(), &v))
	if v.Phase != phase || v.State != "history" || v.Role != "asker" || v.Reviews == nil || v.Question != nil || v.Code != "" || v.Receipt != nil || v.SourceNotice == "" || (v.Answer != nil) != (phase == "answer_received") || bytes.Contains(b.Bytes(), []byte("NO_EXPORT")) {
		t.Fatal("incorrect history scope or disclosure", v.Phase)
	}
	return v
}

func TestReviewRecallAfterExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := namedReviewPair(t)
		a, b := f.a, f.b
		code := reviewPair(t, a, b)
		question := "NO_EXPORT 结算重试怎么测？ Café"
		q := reviewMsg(t, a, question, "ask", code, "--to", b.self.Name).entry.Message.ID
		deliver(t, f.x)
		answer := "重放同一笔结算，只应入账一次。"
		r := reviewMsg(t, b, answer, "answer", code, "--reply-to", q).entry.Message.ID
		deliver(t, f.y)
		ordinary, err := a.queue(b.self.Name, "NO_EXPORT 结算重试 仅私信", nil)
		must(t, err)
		deliver(t, f.x)
		_, err = b.queueDirect(t.Context(), a.self.Name, "", "NO_EXPORT later ordinary answer", nil, q)
		must(t, err)
		deliver(t, f.y)
		// The same profile can answer other people's reviews. That stamped
		// outgoing reply must neither match nor invalidate our own lookup.
		reverse := reviewMsg(t, b, "NO_EXPORT 结算重试", "request", "--to", a.self.Name).entry.Message.ID
		deliver(t, f.y)
		sentReply := reviewMsg(t, a, "NO_EXPORT 结算重试", reviewByID("answer", b.self.Name, reverse)...).entry.Message.ID
		deliver(t, f.x)
		_, err = a.editAlias(t.Context(), AliasEdit{Action: "set", Handle: b.self.Name, Agent: "NO_EXPORT"})
		must(t, err)
		time.Sleep(25 * time.Hour)
		ownName(t, b, "结算复核")
		t.Setenv("CODEX_THREAD_ID", testChatID)
		must(t, a.rememberHere(t.Context(), io.Discard))
		root := &Profile{path: a.owner}
		before := taskHistoryDisk(t, root)
		for _, query := range []reviewReadInput{{Topic: "结算重试"}, {Topic: " CAFE\u0301 "}, {QuestionID: q}} {
			got := recallCLI(t, query, "answer_received")
			if !strings.Contains(got.SourceNotice, "previous_question_id") {
				t.Fatal("missing follow-up guidance for a unique earlier question")
			}
			if len(*got.Reviews) != 1 || got.Self != a.self.Name || (*got.Reviews)[0].Peer != b.self.Name || (*got.Reviews)[0].QuestionID != q || got.Answer.ID != r || got.Answer.ReplyTo != q || got.Answer.Text != answer {
				t.Fatal("did not retrieve the original formal answer")
			}
			if row := (*got.Reviews)[0]; row.SharedAlias != "结算复核" || row.DisplayName != "" || row.PeerRunning != nil || got.Running != nil {
				t.Fatal("expected only the reviewer's current shared name, no private notes or background checks")
			}
		}
		for _, query := range []reviewReadInput{{Topic: "仅私信"}, {Topic: "重放同一笔"}, {QuestionID: ordinary.Message.ID}, {QuestionID: sentReply}, {QuestionID: r}} {
			if got := recallCLI(t, query, "not_found"); len(*got.Reviews) != 0 {
				t.Fatal("ordinary mail or answer selected as question")
			}
		}
		if !maps.Equal(before, taskHistoryDisk(t, root)) {
			t.Fatal("recall wrote local state")
		}
	})
}

func TestReviewRecallIdentityAndScope(t *testing.T) {
	f := namedReviewPair(t)
	a, b := f.a, f.b
	q := reviewMsg(t, a, "NO_EXPORT settlement", "request", "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	r := reviewMsg(t, b, "settlement answer", reviewByID("answer", a.self.Name, q)...).entry.Message.ID
	deliver(t, f.y)
	x, y := reviewClient(t, a, true), reviewClient(t, b, true)
	input := reviewReadInput{Op: "recall", Topic: "settlement"}
	reject := func() {
		t.Helper()
		var out bytes.Buffer
		if reviewRecallCommand(t.Context(), strings.NewReader(`{"topic":"settlement"}`), &out) == nil || out.Len() != 0 || invoke(t.Context(), x, "review_read", input, new(reviewResult)) == nil {
			t.Fatal("unverified chat returned history")
		}
	}
	reject()
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	reject()
	must(t, a.rememberHere(t.Context(), io.Discard))
	if invoke(t.Context(), y, "review_read", input, new(reviewResult)) == nil {
		t.Fatal("MCP tool read another profile")
	}
	v := callReviewRead(t, x, input)
	if v.Answer == nil || v.Answer.ID != r || v.Question != nil || v.Phase != "answer_received" {
		t.Fatal("wrong named answer")
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	reject()
	t.Setenv("CODEX_THREAD_ID", "")
	must(t, b.policy(a.self.Name, Blocked))
	reject()
	must(t, b.policy(a.self.Name, Free))
	must(t, os.Remove(a.file("inbox", r)))
	recallCLI(t, reviewReadInput{QuestionID: q}, "no_saved_answer")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if v, err := reviewHistory(ctx, a, input); !errors.Is(err, context.Canceled) || v.Reviews != nil || v.Answer != nil {
		t.Fatal("canceled query disclosed history")
	}
}

func TestReviewRecallBeforePaging(t *testing.T) {
	f := namedReviewPair(t)
	a, b, c := f.a, f.b, newOwned(t, "third")
	ownName(t, b, "编辑")
	ownName(t, c, "编辑")
	q := reviewMsg(t, a, "NO_EXPORT 结算重试", "request", "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	r := reviewMsg(t, b, "original", reviewByID("answer", a.self.Name, q)...).entry.Message.ID
	deliver(t, f.y)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	must(t, a.rememberHere(t.Context(), io.Discard))
	save := func(n int, topic string) string {
		id := fmt.Sprintf("%032x", n)
		e := Entry{State: "delivered", Route: "local", Replies: true, PeerFingerprint: hash(c.card().Key), Message: Message{
			ID: id, From: a.self.Name, To: c.self.Name, Created: time.Now().UnixMilli() + int64(n+1), Text: "NO_EXPORT " + topic, NamedReview: true,
		}}
		storePageEntry(t, a, "sent", e)
		must(t, a.markReviewMail(id, namedReviewKey(id)))
		return id
	}
	var unrelated string
	for n := 1; n <= 15; n++ {
		unrelated = save(n, "other")
	}
	query := reviewReadInput{Topic: "结算重试"}
	if v := recallCLI(t, query, "answer_received"); v.Answer.ID != r {
		t.Fatal("missed old match")
	}
	pending := save(16, query.Topic)
	v := recallCLI(t, query, "multiple_matches")
	if len(*v.Reviews) != 2 || v.NextBefore != "" {
		t.Fatal("unanswered second match discarded")
	}
	recallCLI(t, reviewReadInput{QuestionID: pending}, "no_saved_answer")
	for n := 17; n <= 27; n++ {
		save(n, query.Topic)
	}
	v = recallCLI(t, query, "multiple_matches")
	if len(*v.Reviews) != 12 || v.NextBefore != pending {
		t.Fatal("wrong filtered pagination")
	}
	v = recallCLI(t, reviewReadInput{Topic: query.Topic, Before: v.NextBefore}, "multiple_matches")
	if len(*v.Reviews) != 1 || (*v.Reviews)[0].QuestionID != q || v.NextBefore != "" {
		t.Fatal("lost older match")
	}
	if v := recallCLI(t, reviewReadInput{QuestionID: q}, "answer_received"); v.Answer.ID != r {
		t.Fatal("wrong disambiguated answer")
	}
	var out bytes.Buffer
	if err := reviewRecallCommand(t.Context(), strings.NewReader(`{"topic":"结算重试","before":"`+unrelated+`"}`), &out); !errors.Is(err, errReviewRecentCursor) || out.Len() != 0 {
		t.Fatal("accepted unrelated cursor", err)
	}
}

func TestReviewRecallIncomplete(t *testing.T) {
	f := namedReviewPair(t)
	a, b := f.a, f.b
	q := reviewMsg(t, a, "a retry?", "request", "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	reviewMsg(t, b, "real reply", reviewByID("answer", a.self.Name, q)...)
	deliver(t, f.y)
	other := reviewMsg(t, a, "NO_EXPORT another retry?", "request", "--to", b.self.Name).entry.Message.ID
	must(t, os.WriteFile(a.file("sent", other), []byte("{"), 0600))
	t.Setenv("CODEX_THREAD_ID", testChatID)
	must(t, a.rememberHere(t.Context(), io.Discard))
	var out bytes.Buffer
	if err := reviewRecallCommand(t.Context(), strings.NewReader(`{"topic":"retry"}`), &out); !errors.Is(err, errFollowData) || out.Len() != 0 {
		t.Fatal("partial scan returned a seemingly unique answer", err)
	}
	recallCLI(t, reviewReadInput{QuestionID: q}, "answer_received")
}

func TestReviewRecallInput(t *testing.T) {
	for _, item := range []string{
		`"topic":""`, `"topic":"  "`, `"Topic":"a"`, `"topic":"a","topic":"b"`, `"topic":"a","peer":"editor"`, `"topic":"a","question_id":""`,
		`"topic":"a","before":""`, `"topic":"a","text":"send"`, `"topic":"a","wait_seconds":1`, `"question_id":"bad"`, `"topic":null`, `"question_id":"` + randomID() + `","before":"` + randomID() + `"`,
		`"topic":"` + strings.Repeat("a", 129) + `"`, `"topic":"x","approved":false`, `"topic":"x","op":"recall"`,
		`"previous_question_id":"../bad"`, `"previous_question_id":null`, `"previous_question_id":"` + randomID() + `","before":""`,
		`"previous_question_id":"` + randomID() + `","topic":""`, `"previous_question_id":"` + randomID() + `","question_id":"` + randomID() + `"`,
		`"previous_question_id":"` + randomID() + `","previous_question_id":"` + randomID() + `"`,
	} {
		if _, err := parseReviewRead([]byte(`{"op":"recall",` + item + "}")); err != errReviewReadInput {
			t.Fatal("accepted invalid MCP input")
		}
		var out bytes.Buffer
		if err := reviewRecallCommand(t.Context(), strings.NewReader("{"+item+"}"), &out); err != errRecallInput || out.Len() != 0 {
			t.Fatal("accepted invalid CLI input", err)
		}
	}
}

func TestReviewRecallFollowUpAfterPickup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, pickup := laterPair(t)
		entryHost(t, "")
		parcel := previousReview(t, f)
		entryHost(t, entryA)
		time.Sleep(25 * time.Hour)
		const question = "Do client order IDs prevent retries?"
		one := laterOK(t, "question_left", question, leaveArgs(f.b.self.Name, pickup)...)
		two := laterOK(t, "question_left", question, leaveArgs(f.b.self.Name, parcel)...)
		query := reviewReadInput{Previous: pickup}
		waiting := recallCLI(t, query, "no_saved_answer")
		if len(*waiting.Reviews) != 1 || (*waiting.Reviews)[0].QuestionID != one.Question || (*waiting.Reviews)[0].State != "awaiting_receipt" {
			t.Fatal("pending question confused with a delivered answer")
		}
		entryHost(t, entryB)
		time.Sleep(14 * time.Hour)
		for _, q := range []string{one.Question, two.Question} {
			laterOK(t, "question_received", "", takeArgs(q)...)
		}
		want := laterOK(t, "answer_left", "Try two customers with the same local ID.", replyArgs(f.a.self.Name, one.Question)...)
		other := laterOK(t, "answer_left", "Check a change of address.", replyArgs(f.a.self.Name, two.Question)...)
		entryHost(t, entryA)
		time.Sleep(16 * time.Hour)
		disk := &Profile{path: f.a.owner}
		before := taskHistoryDisk(t, disk)
		recallCLI(t, query, "no_saved_answer")
		if !maps.Equal(before, taskHistoryDisk(t, disk)) || f.a.regularMessage("inbox", want.Answer) {
			t.Fatal("read-only lookup picked up an unseen answer")
		}
		laterOK(t, "answer_received", "", takeArgs(one.Question)...)
		laterOK(t, "answer_received", "", takeArgs(two.Question)...)
		time.Sleep(49 * time.Hour)
		laterOK(t, "nothing_waiting", "", "later")
		before = taskHistoryDisk(t, disk)
		matches := recallCLI(t, reviewReadInput{Topic: question}, "multiple_matches")
		if len(*matches.Reviews) != 2 || (*matches.Reviews)[0].Previous != "" || !strings.Contains(matches.SourceNotice, "previous_question_id") {
			t.Fatal("expected an ambiguity hint without disclosing prior IDs")
		}
		v := recallCLI(t, query, "answer_received")
		rows := *v.Reviews
		if len(rows) != 1 || rows[0].Previous != pickup || rows[0].PreviousAnswer == "" ||
			rows[0].QuestionID != one.Question || rows[0].ReviewAnswerID != want.Answer || rows[0].Peer != f.b.self.Name ||
			v.Answer.ID != want.Answer || v.Answer.ReplyTo != one.Question || v.Answer.Text != "Try two customers with the same local ID." {
			t.Fatal("recalled the wrong branch")
		}
		raw, _ := json.Marshal(v)
		for _, hidden := range []string{question, parcel, two.Question, other.Answer, "change of address"} {
			if bytes.Contains(raw, []byte(hidden)) {
				t.Fatal("unrequested content disclosed")
			}
		}
		recallCLI(t, reviewReadInput{Previous: one.Question}, "not_found")
		if !maps.Equal(before, taskHistoryDisk(t, disk)) {
			t.Fatal("recall wrote to the mailbox")
		}
		next := laterOK(t, "question_left", "Now check concurrent requests.", leaveArgs(f.b.self.Name, one.Question)...)
		v = recallCLI(t, reviewReadInput{Previous: one.Question}, "no_saved_answer")
		if len(*v.Reviews) != 1 || (*v.Reviews)[0].QuestionID != next.Question || (*v.Reviews)[0].PreviousAnswer != want.Answer {
			t.Fatal("third round did not refer to the second round")
		}
		if recallCLI(t, query, "answer_received").Answer.ID != want.Answer {
			t.Fatal("skipped a round")
		}
	})
}

func TestReviewRecallFollowUpReplacements(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, parent := laterPair(t)
		q := laterOK(t, "question_left", "original", leaveArgs(f.b.self.Name, parent)...).Question
		first := q
		for i := range reviewRecentLimit {
			time.Sleep(time.Second)
			must(t, f.a.cancel(q))
			if i == 0 {
				closed := recallCLI(t, reviewReadInput{Previous: parent}, "no_saved_answer")
				if (*closed.Reviews)[0].State != "cancelled" || strings.Contains(closed.SourceNotice, "review pickup") {
					t.Fatal("suggested picking up a withdrawn question")
				}
			}
			q = laterOK(t, "question_left", fmt.Sprintf("replacement %d", i), "leave", "--instead-of", q, "--to", f.b.self.Name, "--approved").Question
		}
		entryHost(t, entryB)
		laterOK(t, "question_received", "", takeArgs(q)...)
		result := laterOK(t, "answer_left", "answer only on the last question", replyArgs(f.a.self.Name, q)...)
		entryHost(t, entryA)
		laterOK(t, "answer_received", "", takeArgs(q)...)
		query := reviewReadInput{Previous: parent}
		page := recallCLI(t, query, "multiple_matches")
		if len(*page.Reviews) != reviewRecentLimit || page.NextBefore == "" || (*page.Reviews)[0].ReviewAnswerID != result.Answer {
			t.Fatal("missing first page or final answer reference")
		}
		query.Before = page.NextBefore
		page = recallCLI(t, query, "multiple_matches")
		if len(*page.Reviews) != 1 || (*page.Reviews)[0].QuestionID != first || (*page.Reviews)[0].State != "cancelled" || page.NextBefore != "" {
			t.Fatal("missing withdrawn question or wrong page")
		}
		var out bytes.Buffer
		input := strings.NewReader(`{"previous_question_id":"` + parent + `","before":"` + parent + `"}`)
		if err := reviewRecallCommand(t.Context(), input, &out); err != errReviewRecentCursor || out.Len() != 0 {
			t.Fatal("unrelated cursor accepted")
		}
	})
}

func TestReviewRecallFollowUpIntegrity(t *testing.T) {
	f, parent := laterPair(t)
	q := laterOK(t, "question_left", "check", leaveArgs(f.b.self.Name, parent)...).Question
	entryHost(t, entryB)
	laterOK(t, "question_received", "", takeArgs(q)...)
	r := laterOK(t, "answer_left", "reply", replyArgs(f.a.self.Name, q)...)
	entryHost(t, entryA)
	laterOK(t, "answer_received", "", takeArgs(q)...)
	// Both readers must work even without the reviewer's copies.
	must(t, os.Remove(f.b.file("inbox", q)))
	must(t, os.Remove(f.b.file("sent", r.Answer)))
	params := reviewReadInput{Op: "recall", Previous: parent}
	tool := reviewClient(t, f.a, true)
	if got := callReviewRead(t, tool, params); got.Phase != "answer_received" || got.Answer == nil || got.Answer.ID != r.Answer {
		t.Fatal("MCP did not retrieve the exact follow-up")
	}
	deny := func() {
		t.Helper()
		var out bytes.Buffer
		err := reviewRecallCommand(t.Context(), strings.NewReader(`{"previous_question_id":"`+parent+`"}`), &out)
		if err == nil || out.Len() != 0 || invoke(t.Context(), tool, "review_read", params, new(reviewResult)) == nil {
			t.Fatal("unverified history was disclosed")
		}
	}
	entryHost(t, "")
	deny()
	entryHost(t, entryA)
	reservation := filepath.Join(f.a.path, ".review-after-"+parent+".json")
	cycle := filepath.Join(f.a.path, ".review-instead-of-"+q+".json")
	must(t, os.WriteFile(cycle, reviewBytes(t, reservation), 0600))
	deny()
	must(t, os.Remove(cycle))
	saved := recallCLI(t, params, "answer_received")
	parentAnswer := (*saved.Reviews)[0].PreviousAnswer
	for _, path := range []string{reservation, f.a.file("sent", q), f.a.laterPath(r.Answer + ".ack"), f.a.file("inbox", parentAnswer)} {
		before := reviewBytes(t, path)
		must(t, os.WriteFile(path, []byte("{}"), 0600))
		deny()
		must(t, os.WriteFile(path, before, 0600))
	}
	must(t, f.b.policy(f.a.self.Name, Blocked))
	deny()
	must(t, f.b.policy(f.a.self.Name, Free))
	deny()
}

func TestReviewRecallFollowUpExcludesOrdinaryMail(t *testing.T) {
	_, b, q, answer := directLaterPair(t)
	laterOK(t, "question_left", "new formal question", afterReplyArgs(b.self.Name, answer)...)
	recallCLI(t, reviewReadInput{Previous: q}, "not_found")
}

func TestReviewRecallClosedHandoffSelectors(t *testing.T) {
	for _, state := range []string{"expired", "cancelled"} {
		t.Run(state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, parent := laterPair(t)
				const topic = "Check the release date"
				q := laterOK(t, "question_left", topic, leaveArgs(f.b.self.Name, parent)...).Question
				if state == "cancelled" {
					must(t, f.a.cancel(q))
				} else {
					time.Sleep(24 * time.Hour)
				}
				disk := &Profile{path: f.a.owner}
				before := taskHistoryDisk(t, disk)
				for _, selector := range []reviewReadInput{{QuestionID: q}, {Topic: topic}, {Previous: parent}} {
					v := recallCLI(t, selector, "no_saved_answer")
					rows := *v.Reviews
					if len(rows) != 1 || !rows[0].LocalHandoff || rows[0].QuestionID != q || rows[0].State != state ||
						strings.Contains(v.SourceNotice, "review pickup") || !strings.Contains(v.SourceNotice, "Do not retry pickup or resend") {
						t.Errorf("closed handoff via %+v: %s", selector, v.SourceNotice)
					}
				}
				if !maps.Equal(before, taskHistoryDisk(t, disk)) {
					t.Fatal("read-only lookup changed mail")
				}
			})
		})
	}
}
