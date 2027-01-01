//go:build !devicecheck

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const (
	onceSecondQuestion = "改成按订单编号去重，哪种重试还可能有风险？"
	onceSecondAnswer   = "并发提交相同订单编号，检查最终只有一笔扣款。"
)

type oncePairFixture struct {
	read, result string
	expires      int64
}

func (p oncePairFixture) follow(text string) string {
	return strings.TrimSuffix(p.result, "}") + `,"text":"` + text + `"}`
}

func oncePairReply(code, text string) string {
	return `{"answer_code":"` + code + `","text":"` + text + `"}`
}

func newOncePair(t *testing.T, lang, question string) oncePairFixture {
	t.Helper()
	t.Setenv("CODEX_THREAD_ID", testChatID)
	got := checkOnce(t, "ask --lang "+lang+" --follow-up", `{"text":"`+question+`"}`, nil)
	code := regexp.MustCompile(`PFO2-[0-9a-f]{32}`).FindString(got.Invitation)
	if code == "" || !validPatchCode(got.ResultCode, "PFOR-") ||
		got != (onceResult{State: "waiting", Invitation: oncePairInvitation(lang, code), ResultCode: got.ResultCode, ExpiresAt: got.ExpiresAt}) ||
		!strings.Contains(got.Invitation, "https://peerfinch.com/once-pair.md") ||
		strings.Contains(got.Invitation, question) || strings.Contains(got.Invitation, got.ResultCode) {
		t.Fatal("missing or ambiguous two-question invitation")
	}
	return oncePairFixture{
		read: `{"review_code":"` + code + `"}`, result: `{"result_code":"` + got.ResultCode + `"}`, expires: got.ExpiresAt,
	}
}

func answeredOncePair(t *testing.T) oncePairFixture {
	t.Helper()
	p := newOncePair(t, "zh", onceTestQuestion)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	first := checkOnce(t, "read", p.read, nil).AnswerCode
	checkOnce(t, "reply", oncePairReply(first, onceTestAnswer), nil)
	return p
}

func TestOncePairExplicitApproval(t *testing.T) {
	useHome(t)
	for _, args := range []string{
		"ask --lang zh --follow-up", "ask --follow-up --lang zh --approved", "follow", "next",
		"next --wait 0 --approved", "next --wait 61 --approved", "next --wait 01 --approved",
		"next --follow-up --approved", "result --wait 3 --follow-up --approved",
		"result --follow-up --wait 301 --approved", "follow --wait 1 --approved", "reply --follow-up --approved",
	} {
		if err := onceCommand(t.Context(), strings.Fields(args), stagedTrapReader{}, io.Discard); err != errOnceInput {
			t.Fatal("accepted malformed flags or missing approval", args)
		}
	}
	checkOnce(t, "ask --lang zh --follow-up", `{"text":"question"}`, errOncePairChat)
	if _, err := onceDir(false); err == nil {
		t.Fatal("unidentified asker created state")
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	for _, bad := range []string{
		`{"text":"question"}`, `{"result_code":"PFOR-` + randomID() + `","text":"question","text":"different"}`,
		`{"result_code":"PFOR-` + randomID() + `","text":"question","files":[]}`,
	} {
		checkOnce(t, "follow", bad, errOnceInput)
	}
	for _, bad := range []string{"PFOB-" + randomID(), "PFOB-" + randomID() + "-abc", "PFOA-" + randomID() + "-" + randomID()} {
		checkOnce(t, "reply", oncePairReply(bad, "ok"), errOnceInput)
	}
	// A normal receipt must never silently acquire a second round.
	read, result, _ := askOnce(t, "zh", onceTestQuestion)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	substituted := strings.Replace(read, "PFOQ-", "PFO2-", 1)
	checkOnce(t, "read", substituted, errOnceLocal)
	first := checkOnce(t, "read", read, nil)
	checkOnce(t, "reply", oncePairReply(first.AnswerCode, onceTestAnswer), nil)
	checkOnce(t, "next --wait 1", read, errOnceReviewCode)
	checkOnce(t, "next --wait 1", substituted, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	checkOnce(t, "follow", (oncePairFixture{result: result}).follow(onceSecondQuestion), errOncePair)
	checkOnce(t, "result --follow-up", result, errOncePair)
	if checkOnce(t, "result", result, nil).Text != onceTestAnswer {
		t.Fatal("attempted upgrade changed the original record")
	}
}

func TestOncePairOriginalActorsAndReceipts(t *testing.T) {
	useHome(t)
	p := newOncePair(t, "en", onceTestQuestion)
	follow := p.follow(onceSecondQuestion)
	checkOnce(t, "follow", follow, errOncePair)
	checkOnce(t, "result --follow-up", p.result, errOncePair)
	checkOnce(t, "read", p.read, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", "")
	checkOnce(t, "read", p.read, errOncePairChat)
	t.Setenv("CODEX_THREAD_ID", strings.ToUpper(testChatID))
	checkOnce(t, "read", p.read, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	checkOnce(t, "read", strings.Replace(p.read, "PFO2-", "PFOQ-", 1), errOnceLocal)
	first := checkOnce(t, "read", p.read, nil)
	checkOnce(t, "next", p.read, errOncePair)
	checkOnce(t, "follow", follow, errOnceLocal)
	checkOnce(t, "reply", oncePairReply(first.AnswerCode, onceTestAnswer), nil)
	if checkOnce(t, "next", p.read, nil) != (onceResult{State: "waiting"}) {
		t.Fatal("manual check disclosed data or consumed the wait")
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	checkOnce(t, "result --follow-up", p.result, errOncePair)
	for _, text := range []string{" ", `two\nlines`, "/private/file", first.AnswerCode, "密钥：私有", strings.Repeat("问", 1366)} {
		checkOnce(t, "follow", p.follow(text), errOnceText)
	}
	if checkOnce(t, "follow", follow, nil) != (onceResult{State: "waiting", ExpiresAt: p.expires}) {
		t.Fatal("follow-up issued a new invitation or lease")
	}
	checkOnce(t, "follow", p.follow("replacement"), errOnceDuplicate)
	checkOnce(t, "next", p.read, errOnceLocal)
	if checkOnce(t, "result", p.result, nil) != (onceResult{Round: 1, State: "answered", Text: onceTestAnswer, FollowUpState: "waiting"}) ||
		checkOnce(t, "result --follow-up", p.result, nil) != (onceResult{Round: 2, State: "waiting"}) {
		t.Fatal("first answer confused with second")
	}
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
	checkOnce(t, "next", p.read, errOnceLocal)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	checkOnce(t, "next", p.read, errOncePairChat)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	checkOnce(t, "read", p.read, errOnceFirstDone)
	checkOnce(t, "reply", oncePairReply(first.AnswerCode, "again"), errOnceDone)
	checkOnce(t, "reply", oncePairReply("PFOB-"+first.AnswerCode[5:]+"-"+randomID(), "before read"), errOnceLocal)
	second := checkOnce(t, "next --wait 60", p.read, nil)
	if second != (onceResult{State: "question", Text: onceSecondQuestion, AnswerCode: second.AnswerCode, ExpiresAt: p.expires}) ||
		!regexp.MustCompile(`^PFOB-[0-9a-f]{32}-[0-9a-f]{32}$`).MatchString(second.AnswerCode) ||
		checkOnce(t, "next", p.read, nil) != second {
		t.Fatal("second claim missing, unstable or misdirected")
	}
	checkOnce(t, "reply", oncePairReply(first.AnswerCode, "stale"), errOnceDone)
	checkOnce(t, "reply", oncePairReply(second.AnswerCode[:38]+randomID(), "mismatched"), errOnceLocal)
	checkOnce(t, "reply", oncePairReply(second.AnswerCode, first.AnswerCode), errOnceText)
	reply := oncePairReply(second.AnswerCode, onceSecondAnswer)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	checkOnce(t, "reply", reply, errOnceLocal)
	if checkOnce(t, "result", p.result, nil) != (onceResult{Round: 1, State: "answered", Text: onceTestAnswer, FollowUpState: "opened"}) ||
		checkOnce(t, "result --follow-up", p.result, nil) != (onceResult{Round: 2, State: "opened"}) {
		t.Fatal("second read was not recorded")
	}
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	checkOnce(t, "result --follow-up", p.result, errOnceLocal)
	checkOnce(t, "forget", p.result, errOnceLocal)
	if checkOnce(t, "reply", reply, nil) != (onceResult{State: "answered"}) {
		t.Fatal("second reply disclosed data")
	}
	checkOnce(t, "next", p.read, errOnceFollowDone)
	checkOnce(t, "reply", reply, errOnceFollowDone)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if checkOnce(t, "result", p.result, nil) != (onceResult{Round: 1, State: "answered", Text: onceTestAnswer, FollowUpState: "answered"}) ||
		checkOnce(t, "result --follow-up --wait 300", p.result, nil) != (onceResult{Round: 2, State: "answered", Text: onceSecondAnswer}) {
		t.Fatal("rounds crossed")
	}
	checkOnce(t, "follow", follow, errOnceDuplicate)
	checkOnce(t, "forget", p.result, nil)
	checkOnce(t, "result", p.result, errOnceLocal)
	checkOnce(t, "result --follow-up", p.result, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	checkOnce(t, "next", p.read, errOnceLocal)
	checkOnce(t, "reply", reply, errOnceLocal)
}

func TestOncePairWaitAndManualPickup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		p := answeredOncePair(t)
		start := time.Now()
		if checkOnce(t, "next --wait 60", p.read, nil) != (onceResult{State: "waiting"}) || time.Since(start) != time.Minute {
			t.Fatal("reviewer wait disclosed data or did not end on time")
		}
		checkOnce(t, "next --wait 1", p.read, errOnceWaited)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		checkOnce(t, "follow", p.follow(onceSecondQuestion), nil)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		checkOnce(t, "next --wait 1", p.read, errOnceWaited)
		if checkOnce(t, "next", p.read, nil).Text != onceSecondQuestion {
			t.Fatal("timed-out wait consumed the question")
		}
	})
}

func TestOncePairQuestionInLastPollInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		p := answeredOncePair(t)
		done := make(chan onceResult, 1)
		go func() {
			got, err := invokeOnce(t.Context(), "next --wait 1", p.read)
			if err != nil {
				t.Error(err)
			}
			done <- got
		}()
		synctest.Wait()
		time.Sleep(950 * time.Millisecond)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		checkOnce(t, "follow", p.follow(onceSecondQuestion), nil)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		if got := <-done; got.State != "question" || got.Text != onceSecondQuestion {
			t.Fatal("missed a follow-up saved before the deadline")
		}
	})
}

func TestOncePairLateQuestionStaysUnopened(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		p := answeredOncePair(t)
		dir, err := onceDir(false)
		must(t, err)
		// Simulate a final poll that was delayed while a late writer held the lock.
		q := onceRequest{op: "next", dir: dir, actor: onceActor(), nextUntil: time.Now().Add(time.Second), startWait: true}
		must(t, q.parse(strings.NewReader(p.read)))
		if _, err := q.step(t.Context()); err != nil {
			t.Fatal(err)
		}
		q.startWait = false
		time.Sleep(time.Second + time.Millisecond)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		checkOnce(t, "follow", p.follow(onceSecondQuestion), nil)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		if got, err := q.step(t.Context()); err != nil || got.State != "waiting" || got.Text != "" || got.AnswerCode != "" {
			t.Fatal("final poll exposed a late question")
		}
		t.Setenv("CODEX_THREAD_ID", testChatID)
		if checkOnce(t, "result --follow-up", p.result, nil).State != "waiting" {
			t.Fatal("late question claimed without consent")
		}
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		checkOnce(t, "next", p.read, nil)
	})
}

func TestOncePairConcurrentWrites(t *testing.T) {
	useHome(t)
	p := answeredOncePair(t)
	type attempt struct {
		text string
		err  error
	}
	race := func(op string, body func(string) string, duplicate error) string {
		t.Helper()
		const n = 4
		done := make(chan attempt, n)
		for _, s := range []string{"north", "east", "south", "west"} {
			go func() {
				_, err := invokeOnce(t.Context(), op, body(s))
				done <- attempt{s, err}
			}()
		}
		var winner string
		for range n {
			got := <-done
			if got.err == nil && winner == "" {
				winner = got.text
			} else if got.err != duplicate {
				t.Error("expected exactly one successful", op)
			}
		}
		if winner == "" {
			t.Fatal("all writes failed", op)
		}
		return winner
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	question := race("follow", p.follow, errOnceDuplicate)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	got := checkOnce(t, "next", p.read, nil)
	if got.Text != question {
		t.Fatal("concurrent follow replaced the question")
	}
	answer := race("reply", func(text string) string { return oncePairReply(got.AnswerCode, text) }, errOnceFollowDone)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if checkOnce(t, "result --follow-up", p.result, nil).Text != answer || checkOnce(t, "result", p.result, nil).Text != onceTestAnswer {
		t.Fatal("concurrent replies corrupted the pair")
	}
}

func TestOncePairOneForegroundWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		p := answeredOncePair(t)
		start := time.Now()
		done := make(chan error, 1)
		go func() {
			got, err := invokeOnce(t.Context(), "next --wait 60", p.read)
			if err == nil && got.Text != onceSecondQuestion {
				t.Error("wait picked up the wrong round")
			}
			done <- err
		}()
		synctest.Wait()
		checkOnce(t, "next --wait 1", p.read, errOnceWaited)
		// While the reviewer is blocked between polls, switch to the author.
		t.Setenv("CODEX_THREAD_ID", testChatID)
		checkOnce(t, "follow", p.follow(onceSecondQuestion), nil)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		must(t, <-done)
		if time.Since(start) > time.Second {
			t.Fatal("reviewer did not return promptly")
		}
	})
}

func TestOncePairCanceledWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		p := answeredOncePair(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := invokeOnce(ctx, "next --wait 60", p.read)
			done <- err
		}()
		synctest.Wait()
		cancel()
		if <-done != context.Canceled {
			t.Fatal("canceled wait did not stop")
		}
		checkOnce(t, "next --wait 1", p.read, errOnceWaited)
		checkOnce(t, "next", p.read, nil)
	})
}

func TestOncePairOriginalExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		start := time.Now()
		p := answeredOncePair(t)
		if p.expires != start.Add(24*time.Hour).UnixMilli() {
			t.Fatal("unexpected first deadline")
		}
		time.Sleep(24*time.Hour - time.Second)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		if checkOnce(t, "follow", p.follow(onceSecondQuestion), nil).ExpiresAt != p.expires {
			t.Fatal("late follow-up renewed access")
		}
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		second := checkOnce(t, "next", p.read, nil)
		reply := oncePairReply(second.AnswerCode, onceSecondAnswer)
		checkOnce(t, "reply", reply, nil)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		if checkOnce(t, "result --follow-up", p.result, nil).Text != onceSecondAnswer {
			t.Fatal("valid second answer unavailable")
		}
		time.Sleep(time.Second)
		checkOnce(t, "result --follow-up", p.result, errOnceLocal)
		checkOnce(t, "result", p.result, errOnceLocal)
		checkOnce(t, "follow", p.follow(onceSecondQuestion), errOnceLocal)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		checkOnce(t, "read", p.read, errOnceLocal)
		checkOnce(t, "next", p.read, errOnceLocal)
		checkOnce(t, "reply", reply, errOnceLocal)
		checkOnce(t, "forget", p.result, errOnceLocal)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		checkOnce(t, "forget", p.result, nil)
		checkOnce(t, "forget", p.result, errOnceLocal)
	})
}

func TestOncePairCommittedReceipts(t *testing.T) {
	useHome(t)
	broken := replyWriter(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
	fail := func(op, body string, want error) {
		t.Helper()
		if err := onceCommand(t.Context(), strings.Fields(op+" --approved"), strings.NewReader(body), broken); err != want {
			t.Fatal("wrong recovery after a lost receipt", op, err)
		}
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	fail("ask --lang zh --follow-up", `{"text":"approved"}`, errOnceRemoved)
	dir, err := onceDir(false)
	must(t, err)
	files, err := os.ReadDir(dir)
	must(t, err)
	if len(files) != 1 || files[0].Name() != ".lock" {
		t.Fatal("incomplete pair invitation left a record")
	}
	p := answeredOncePair(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	fail("follow", p.follow(onceSecondQuestion), errOnceFollowed)
	checkOnce(t, "follow", p.follow("replace"), errOnceDuplicate)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	fail("next --wait 1", p.read, errOnceNext)
	checkOnce(t, "next --wait 1", p.read, errOnceWaited)
	question := checkOnce(t, "next", p.read, nil)
	reply := oncePairReply(question.AnswerCode, onceSecondAnswer)
	fail("reply", reply, errOnceFollowReply)
	checkOnce(t, "reply", reply, errOnceFollowDone)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	fail("result --follow-up", p.result, errOnceFollowResult)
	if question.Text != onceSecondQuestion || checkOnce(t, "result --follow-up", p.result, nil).Text != onceSecondAnswer {
		t.Fatal("lost a committed follow-up")
	}
	fail("forget", p.result, errOnceForgotten)
	checkOnce(t, "result --follow-up", p.result, errOnceLocal)
}

func TestOncePairMaximumEscapedText(t *testing.T) {
	useHome(t)
	line := strings.Repeat("&", patchTextLimit)
	p := newOncePair(t, "zh", line)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	first := checkOnce(t, "read", p.read, nil)
	checkOnce(t, "reply", oncePairReply(first.AnswerCode, line), nil)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	checkOnce(t, "follow", p.follow(line), nil)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	second := checkOnce(t, "next", p.read, nil)
	checkOnce(t, "reply", oncePairReply(second.AnswerCode, line), nil)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if checkOnce(t, "result --follow-up", p.result, nil).Text != line {
		t.Fatal("escaped record truncated")
	}
	q := onceRequest{op: "result"}
	must(t, q.parse(strings.NewReader(p.result)))
	dir, err := onceDir(false)
	must(t, err)
	q.dir = dir
	saved, err := os.ReadFile(q.recordPath())
	must(t, err)
	var r onceRecord
	must(t, json.Unmarshal(saved, &r))
	if !r.valid(q.answer, time.Now().UnixMilli()) || strings.Contains(string(saved), "PFO") {
		t.Fatal("invalid record or stored receipt")
	}
	checkOnce(t, "forget", p.result, nil)
}

func TestOncePairRecoveryHints(t *testing.T) {
	useHome(t)
	hint := func(cmd, body string, fragments ...string) {
		t.Helper()
		_, err := invokeOnce(t.Context(), cmd, body)
		if err == nil {
			t.Fatal("expected private refusal", cmd)
		}
		for _, fragment := range fragments {
			if !strings.Contains(err.Error(), fragment) {
				t.Errorf("%s missing recovery guidance %q", cmd, fragment)
			}
		}
		for _, private := range []string{"PFO", testChatID, resumeThread, onceTestQuestion, onceTestAnswer, onceSecondQuestion, onceSecondAnswer} {
			if strings.Contains(err.Error(), private) {
				t.Fatal("private information in refusal")
			}
		}
	}
	hint("ask --lang zh --follow-up", `{"text":"question"}`, "chat ID")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
	hint("ask --lang zh --follow-up", `{"text":"question"}`, "chat ID")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	p := newOncePair(t, "zh", onceTestQuestion)
	hint("result", strings.Replace(p.read, "review_code", "result_code", 1), "result_code", "guide once-here", "Do not repeat ask")
	t.Setenv("CODEX_THREAD_ID", "")
	hint("read", p.read, "chat ID")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	body, err := json.Marshal(map[string]string{"review_code": oncePairInvitation("zh", "PFO2-"+randomID())})
	must(t, err)
	hint("read", string(body), "review_code", "invitation")
	first := checkOnce(t, "read", p.read, nil)
	checkOnce(t, "reply", oncePairReply(first.AnswerCode, onceTestAnswer), nil)
	hint("read", p.read, "once next", "without --wait")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	checkOnce(t, "follow", p.follow(onceSecondQuestion), nil)
	checkOnce(t, "read", p.read, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	hint("read", p.read, "once next", "without --wait")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if got := checkOnce(t, "result --follow-up", p.result, nil); got.State != "waiting" {
		t.Fatal("a recovery hint opened the follow-up")
	}
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	second := checkOnce(t, "next", p.read, nil)
	checkOnce(t, "reply", oncePairReply(second.AnswerCode, onceSecondAnswer), nil)
	hint("next", p.read, "once result --follow-up", "asking chat")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if got := checkOnce(t, "result --follow-up", p.result, nil); got.Round != 2 || got.Text != onceSecondAnswer {
		t.Fatal("recovery lost the follow-up")
	}
}
