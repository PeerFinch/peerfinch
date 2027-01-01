//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const (
	onceTestQuestion = "连续点击两次，会重复扣款吗？"
	onceTestAnswer   = "可能。并发提交同一笔交易，检查只扣款一次。"
)

func invokeOnce(ctx context.Context, cmd, body string) (onceResult, error) {
	var out bytes.Buffer
	err := onceCommand(ctx, strings.Fields(cmd+" --approved"), strings.NewReader(body), &out)
	if err != nil {
		if out.Len() != 0 {
			return onceResult{}, errors.New("partial output on failure")
		}
		return onceResult{}, err
	}
	var got onceResult
	if json.Unmarshal(out.Bytes(), &got) != nil {
		return onceResult{}, errors.New("invalid once receipt")
	}
	raw, _ := json.Marshal(got)
	if !bytes.Equal(out.Bytes(), append(raw, '\n')) {
		return onceResult{}, errors.New("unexpected receipt fields")
	}
	return got, nil
}

func checkOnce(t *testing.T, cmd, body string, want error) onceResult {
	t.Helper()
	got, err := invokeOnce(t.Context(), cmd, body)
	if err != want {
		t.Fatalf("%s: got %v, want %v", cmd, err, want)
	}
	return got
}

func askOnce(t *testing.T, lang, text string) (read, result string, expires int64) {
	t.Helper()
	start := time.Now().UnixMilli()
	data, err := json.Marshal(map[string]string{"text": text})
	must(t, err)
	got := checkOnce(t, "ask --lang "+lang, string(data), nil)
	codes := regexp.MustCompile(`PFOQ-[0-9a-f]{32}`).FindAllString(got.Invitation, -1)
	if len(codes) != 1 || !validPatchCode(got.ResultCode, "PFOR-") ||
		!strings.Contains(got.Invitation, "https://peerfinch.com/once-review.md") ||
		strings.ContainsAny(got.Invitation, "\r\n") || strings.Contains(got.Invitation, text) ||
		strings.Contains(got.Invitation, got.ResultCode[5:]) || got.ExpiresAt < start+86400000 ||
		got.ExpiresAt > time.Now().UnixMilli()+86400000 ||
		got != (onceResult{State: "waiting", Invitation: onceInvitation(lang, codes[0]), ResultCode: got.ResultCode, ExpiresAt: got.ExpiresAt}) {
		t.Fatal("invalid question receipt or invitation disclosed private data")
	}
	return `{"review_code":"` + codes[0] + `"}`, `{"result_code":"` + got.ResultCode + `"}`, got.ExpiresAt
}

func TestOnceLocalBoundChats(t *testing.T) {
	useHome(t)
	t.Setenv("PATH", t.TempDir())
	t.Chdir(os.Getenv("HOME"))
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result, expires := askOnce(t, "zh", onceTestQuestion)
	if checkOnce(t, "result", result, nil) != (onceResult{State: "waiting"}) {
		t.Fatal("waiting disclosed a question")
	}
	checkOnce(t, "read", read, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", strings.ToUpper(testChatID))
	checkOnce(t, "read", read, errOnceLocal)
	t.Chdir(t.TempDir())
	t.Setenv("CODEX_THREAD_ID", "")
	checkOnce(t, "result", result, errOnceLocal)
	t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
	checkOnce(t, "result", result, errOnceLocal)
	checkOnce(t, "forget", result, errOnceLocal)
	// Even knowledge of the narrower answer code cannot replace a read.
	req := onceRequest{op: "read"}
	must(t, req.parse(strings.NewReader(read)))
	reply := `{"answer_code":"` + req.answer + `","text":"` + onceTestAnswer + `"}`
	checkOnce(t, "reply", reply, errOnceLocal)
	want := onceResult{State: "question", Text: onceTestQuestion, AnswerCode: req.answer, ExpiresAt: expires}
	for range 2 {
		if checkOnce(t, "read", read, nil) != want || !validPatchCode(req.answer, "PFOA-") {
			t.Fatal("wrong question or unstable receipt")
		}
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	checkOnce(t, "reply", reply, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	checkOnce(t, "read", read, errOnceLocal)
	checkOnce(t, "reply", reply, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if checkOnce(t, "result", result, nil) != (onceResult{State: "opened"}) {
		t.Fatal("missing read claim")
	}
	checkOnce(t, "reply", reply, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
	if checkOnce(t, "reply", reply, nil) != (onceResult{State: "answered"}) {
		t.Fatal("reply echoed private data")
	}
	checkOnce(t, "reply", reply, errOnceDone)
	checkOnce(t, "read", read, errOnceDone)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if checkOnce(t, "result --wait 300", result, nil) != (onceResult{State: "answered", Text: onceTestAnswer}) {
		t.Fatal("wrong result")
	}
	if checkOnce(t, "forget", result, nil) != (onceResult{State: "forgotten"}) {
		t.Fatal("wrong deletion receipt")
	}
	checkOnce(t, "result", result, errOnceLocal)
	checkOnce(t, "forget", result, errOnceLocal)
}

func TestOnceLocalInput(t *testing.T) {
	useHome(t)
	for _, cmd := range []string{
		"", "ask --approved", "ask --lang zh", "ask --lang zh --approved extra", "ask --lang fr --approved",
		"read PFOQ-private --approved", "read --wait 1 --approved", "reply --approved --approved",
		"result --wait 0 --approved", "result --wait 301 --approved", "result --wait +1 --approved",
		"result --wait 01 --approved", "forget --lang en --approved", "list --approved",
	} {
		if err := onceCommand(t.Context(), strings.Fields(cmd), stagedTrapReader{}, io.Discard); err != errOnceInput {
			t.Fatal("accepted malformed flags or missing approval")
		}
	}
	for _, body := range []string{
		"", `null`, `{}`, `{"Text":"a"}`, `{"text":"a","text":"b"}`, `{"text":"a","\u0074ext":"b"}`,
		`{"text":"a"}{}`, `{"text":"a","files":[]}`, `{"text":"a","peer":"x"}`, `{"text":null}`,
		`{"text":["a"]}`, `{"text":1}`, "{\"text\":\"\xff\"}", strings.Repeat(" ", 32768),
	} {
		checkOnce(t, "ask --lang en", body, errOnceInput)
	}
	for _, text := range []string{
		"", "  ", "a\tb", "a\nb", "a\rb", "a\x00b", "a\x1bb", "a\u0085b", "x\u202ey", "x\ufffdy",
		"API_KEY = private", "Authorization: Bearer private", "password: private", "密钥：私有", "-----BEGIN PRIVATE KEY-----",
		"PFH-ABCD-ABCD-ABCD", "PFOR-" + randomID(), "PFOQ-" + randomID(), "PFOA-" + randomID(), "PFR-" + randomID(),
		"/home/private", "C:\\private", testChatID, "diff --git a b", strings.Repeat("问", 1365) + "AB",
	} {
		data, err := json.Marshal(map[string]string{"text": text})
		must(t, err)
		checkOnce(t, "ask --lang en", string(data), errOnceText)
	}
	checkOnce(t, "read", `{"review_code":"PFOR-`+randomID()+`"}`, errOnceReviewCode)
	for _, cmd := range []string{"result", "result --follow-up", "forget"} {
		checkOnce(t, cmd, `{"result_code":"PFOQ-`+randomID()+`"}`, errOnceResultCode)
	}
	checkOnce(t, "follow", `{"result_code":"PFO2-`+randomID()+`","text":"question"}`, errOnceResultCode)
	for _, tc := range []struct{ cmd, body string }{
		{"reply", `{"answer_code":"PFOA-` + randomID() + `","text":"ok","text":"no"}`},
		{"forget", `{"result_code":"PFOR-` + randomID() + `","text":"ok"}`},
	} {
		checkOnce(t, tc.cmd, tc.body, errOnceInput)
	}
	t.Setenv("CODEX_THREAD_ID", "invalid")
	checkOnce(t, "ask --lang zh", `{"text":"a"}`, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
	checkOnce(t, "ask --lang zh", `{"text":"a"}`, errOnceLocal)
	path, err := defaultPath()
	must(t, err)
	if _, err := os.Lstat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("invalid request created storage")
	}
}

func TestOnceLocalUnboundAndConcurrent(t *testing.T) {
	useHome(t)
	text := strings.Repeat("问", 1365) + "?"
	read, result, _ := askOnce(t, "en", text)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	checkOnce(t, "result", result, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", "")
	got := checkOnce(t, "read", read, nil)
	if got.Text != text {
		t.Fatal("4096-byte question did not round trip")
	}
	reply := `{"answer_code":"` + got.AnswerCode + `","text":"`
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	checkOnce(t, "reply", reply+`other"}`, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", "")
	checkOnce(t, "reply", reply+`secret=private"}`, errOnceText)
	type attempt struct {
		text string
		err  error
	}
	done := make(chan attempt, 4)
	for _, answer := range []string{"first", "second", "first", "second"} {
		go func() {
			_, err := invokeOnce(t.Context(), "reply", reply+answer+`"}`)
			done <- attempt{answer, err}
		}()
	}
	var winner string
	for range 4 {
		got := <-done
		if got.err == nil && winner == "" {
			winner = got.text
		} else if got.err != errOnceDone {
			t.Fatal("expected a single committed answer")
		}
	}
	if winner == "" || checkOnce(t, "result", result, nil) != (onceResult{State: "answered", Text: winner}) {
		t.Fatal("concurrent reply changed the result")
	}
}

func TestOnceLocalWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		read, result, _ := askOnce(t, "en", onceTestQuestion)
		start := time.Now()
		if checkOnce(t, "result --wait 1", result, nil) != (onceResult{State: "waiting"}) || time.Since(start) != time.Second {
			t.Fatal("wait did not honor the timeout")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		defer cancel()
		if _, err := invokeOnce(ctx, "result --wait 300", result); err != context.DeadlineExceeded {
			t.Fatal("wait ignored context cancellation")
		}
		done := make(chan error, 1)
		go func() {
			got, err := invokeOnce(t.Context(), "result --wait 300", result)
			if err == nil && got != (onceResult{State: "answered", Text: onceTestAnswer}) {
				err = errors.New("wait returned before the answer")
			}
			done <- err
		}()
		synctest.Wait()
		q := checkOnce(t, "read", read, nil)
		time.Sleep(time.Second)
		reply := `{"answer_code":"` + q.AnswerCode + `","text":"` + onceTestAnswer + `"}`
		checkOnce(t, "reply", reply, nil)
		must(t, <-done)
		if time.Since(start) > 3*time.Second {
			t.Fatal("waiting held the store lock or missed the answer")
		}
		time.Sleep(24 * time.Hour)
		checkOnce(t, "read", read, errOnceLocal)
		checkOnce(t, "reply", reply, errOnceLocal)
		checkOnce(t, "result", result, errOnceLocal)
		checkOnce(t, "forget", result, nil)
	})
}

func TestOnceLocalPrivateStore(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result, _ := askOnce(t, "en", onceTestQuestion)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	q := checkOnce(t, "read", read, nil)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	dir, err := onceDir(false)
	must(t, err)
	roots, err := os.ReadDir(filepath.Dir(dir))
	must(t, err)
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(roots) != 1 || roots[0].Name() != "once-v1" || len(entries) != 3 ||
		entries[0].Name() != ".lock" || !validHash.MatchString(strings.TrimSuffix(entries[1].Name(), ".json")) ||
		entries[2].Name() != strings.TrimSuffix(entries[1].Name(), ".json")+".sessions" {
		t.Fatal("created unrelated state or exposed a code in the filename")
	}
	path := filepath.Join(dir, entries[1].Name())
	saved, err := os.ReadFile(path)
	must(t, err)
	markerPath := filepath.Join(dir, entries[2].Name())
	marker, err := os.ReadFile(markerPath)
	must(t, err)
	if bytes.Contains(marker, []byte(onceTestQuestion)) || len(marker) > 512 {
		t.Fatal("session file retained content")
	}
	for _, secret := range []string{"PFOQ-", "PFOR-", q.AnswerCode, testChatID, resumeThread, os.Getenv("HOME")} {
		if bytes.Contains(saved, []byte(secret)) || bytes.Contains(marker, []byte(secret)) {
			t.Fatal("stored a code, raw host session or path")
		}
	}
	for _, bad := range [][]byte{
		bytes.Replace(saved, []byte(onceTestQuestion), []byte("edited"), 1),
		append([]byte(`{"extra":true,`), saved[1:]...),
		append([]byte(`{"created":1,`), saved[1:]...),
	} {
		must(t, os.WriteFile(path, bad, 0600))
		checkOnce(t, "result", result, errOnceLocal)
		checkOnce(t, "forget", result, errOnceLocal)
	}
	must(t, os.WriteFile(path, saved, 0600))
	_, other, _ := askOnce(t, "en", "Another question?")
	checkOnce(t, "forget", result, nil)
	if _, err := os.Lstat(markerPath); !os.IsNotExist(err) {
		t.Fatal("session digests not removed")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) || checkOnce(t, "result", other, nil).State != "waiting" {
		t.Fatal("forget did not remove exactly one record")
	}
	lockPath := filepath.Join(dir, ".lock")
	must(t, os.Remove(lockPath))
	checkOnce(t, "result", other, errOnceStore)
	if _, err := os.Lstat(lockPath); !os.IsNotExist(err) {
		t.Fatal("result recreated a missing lock")
	}
}

func TestOnceLocalWaitRevoked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		_, result, _ := askOnce(t, "en", onceTestQuestion)
		dir, err := onceDir(false)
		must(t, err)
		lock := onceRequest{op: "result", dir: dir}
		unlock, err := lock.lock(t.Context())
		must(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		wait := func(ctx context.Context) {
			_, err := invokeOnce(ctx, "result --wait 300", result)
			done <- err
		}
		go wait(ctx)
		synctest.Wait()
		cancel()
		if <-done != context.Canceled {
			t.Fatal("busy lock ignored cancellation")
		}
		unlock()
		go wait(t.Context())
		synctest.Wait()
		t.Setenv("CODEX_THREAD_ID", testChatID)
		if <-done != errOnceLocal {
			t.Fatal("a wait continued after the chat changed")
		}
		t.Setenv("CODEX_THREAD_ID", "")
		go wait(t.Context())
		synctest.Wait()
		checkOnce(t, "forget", result, nil)
		if <-done != errOnceLocal {
			t.Fatal("a wait disclosed a forgotten record")
		}
	})
}

func TestOnceLocalIO(t *testing.T) {
	useHome(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := onceCommand(ctx, []string{"read", "--approved"}, stagedTrapReader{}, io.Discard); err != context.Canceled {
		t.Fatal("canceled command read stdin")
	}
	read, result, _ := askOnce(t, "en", onceTestQuestion)
	reader := io.TeeReader(strings.NewReader(read), replyWriter(func(p []byte) (int, error) {
		t.Setenv("CODEX_THREAD_ID", testChatID)
		return len(p), nil
	}))
	var out bytes.Buffer
	if err := onceCommand(t.Context(), []string{"read", "--approved"}, reader, &out); err != errOnceLocal || out.Len() != 0 {
		t.Fatal("session changed while reading input")
	}
	t.Setenv("CODEX_THREAD_ID", "")
	if checkOnce(t, "result", result, nil).State != "waiting" {
		t.Fatal("a failed read claimed the question")
	}
	broken := replyWriter(func(p []byte) (int, error) { return 0, errors.New(onceTestQuestion) })
	if err := onceCommand(t.Context(), []string{"read", "--approved"}, strings.NewReader(read), broken); err != errOnceOutput {
		t.Fatal("output error exposed private text")
	}
	if checkOnce(t, "read", read, nil).Text != onceTestQuestion {
		t.Fatal("lost the read receipt after an output failure")
	}
}

func TestOnceLocalWithQuestion(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	const otherQuestion = "同一笔退款重试，会重复退款吗？"
	const answer = "并发重试，核对流水只有一条。"
	const cmd = "result --with-question"
	read, result, _ := askOnce(t, "zh", onceTestQuestion)
	otherRead, other, _ := askOnce(t, "zh", otherQuestion)
	if checkOnce(t, cmd, result, nil) != (onceResult{State: "waiting", Question: onceTestQuestion}) {
		t.Fatal("could not recover the unopened question")
	}
	checkOnce(t, cmd, read, errOnceInput)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	for _, input := range []string{read, otherRead} {
		claim := checkOnce(t, "read", input, nil)
		checkOnce(t, "reply", oncePairReply(claim.AnswerCode, answer), nil)
	}
	checkOnce(t, cmd, result, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", "")
	checkOnce(t, cmd, result, errOnceLocal)
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	checkOnce(t, cmd, result, errOnceLocal)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	t.Chdir(t.TempDir())
	for code, question := range map[string]string{result: onceTestQuestion, other: otherQuestion} {
		if checkOnce(t, "result", code, nil) != (onceResult{State: "answered", Text: answer}) ||
			checkOnce(t, cmd, code, nil) != (onceResult{State: "answered", Text: answer, Question: question}) {
			t.Fatal("a resumed result missed or mixed up the approved question")
		}
		checkOnce(t, "forget", code, nil)
		checkOnce(t, cmd, code, errOnceLocal)
	}
}

func TestOnceLocalWithQuestionExplicit(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	for _, args := range []string{
		"result --with-question", "result --with-question --follow-up --approved",
		"result --with-question --with-question --approved", "result --wait 1 --with-question --approved",
		"result --with-question --wait 301 --approved", "next --with-question --approved",
		"ask --lang en --with-question --approved", "forget --with-question --approved",
	} {
		if onceCommand(t.Context(), strings.Fields(args), stagedTrapReader{}, io.Discard) != errOnceInput {
			t.Fatal("accepted malformed flags or missing approval")
		}
	}
	t.Setenv("CODEX_THREAD_ID", "")
	read, result, _ := askOnce(t, "zh", onceTestQuestion)
	claim := checkOnce(t, "read", read, nil)
	checkOnce(t, "reply", oncePairReply(claim.AnswerCode, onceTestAnswer), nil)
	if checkOnce(t, "result", result, nil) != (onceResult{State: "answered", Text: onceTestAnswer}) {
		t.Fatal("changed unbound result")
	}
	checkOnce(t, "result --with-question", result, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	checkOnce(t, "result --with-question", result, errOnceLocal)
}

func TestOnceLocalWithQuestionRoundAndLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		p := answeredOncePair(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		const first = "result --with-question"
		const second = "result --follow-up --with-question"
		checkOnce(t, second, p.result, errOncePair)
		checkOnce(t, "follow", p.follow(onceSecondQuestion), nil)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		claim := checkOnce(t, "next", p.read, nil)
		checkOnce(t, second, p.result, errOnceLocal)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		if checkOnce(t, second, p.result, nil) != (onceResult{State: "opened", Round: 2, Question: onceSecondQuestion}) {
			t.Fatal("open follow-up exposed a prior answer")
		}
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		checkOnce(t, "reply", oncePairReply(claim.AnswerCode, onceSecondAnswer), nil)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		if checkOnce(t, first, p.result, nil) != (onceResult{State: "answered", Round: 1, Question: onceTestQuestion, Text: onceTestAnswer, FollowUpState: "answered"}) ||
			checkOnce(t, second+" --wait 1", p.result, nil) != (onceResult{State: "answered", Round: 2, Question: onceSecondQuestion, Text: onceSecondAnswer}) {
			t.Fatal("a round disclosed the other question or answer")
		}
		time.Sleep(24 * time.Hour)
		checkOnce(t, first, p.result, errOnceLocal)
		checkOnce(t, second, p.result, errOnceLocal)
		checkOnce(t, "forget", p.result, nil)
	})
}

func TestOnceHelpReturnRoutes(t *testing.T) {
	first, review := strings.Index(usage, "peerfinch help once"), strings.Index(usage, "peerfinch help review")
	if first < 0 || review < 0 || first > review {
		t.Fatal("show the no-profile option before identity-based review")
	}
	for _, args := range [][]string{{"help", "once"}, {"once", "--help"}} {
		help := strings.ReplaceAll(cliHelp(args), "\n", "\r\n")
		for _, part := range []string{"result_code", "review_code", "state=question", "answer_code", "once next without --wait", "check once result --follow-up"} {
			if !strings.Contains(help[:min(2048, len(help))], part) {
				t.Errorf("missing %q from first 2 KiB of help", part)
			}
		}
	}
}

func TestReadyFromOnce(t *testing.T) {
	a, b := readyQuestionChats(t)
	expected, err := json.Marshal(readyQuestionCLI(t, "ready"))
	must(t, err)
	query := []string{"ready", "--from-once", "--approved"}
	probe := func(input string, ok bool, args ...string) {
		t.Helper()
		if len(args) == 0 {
			args = query
		}
		var out bytes.Buffer
		err := selectAgent(t.Context(), args, strings.NewReader(input), &out)
		if ok {
			must(t, err)
			if !bytes.Equal(out.Bytes(), append(expected, '\n')) {
				t.Fatal("wrong route or additional information exposed")
			}
		} else if err == nil || out.Len() != 0 || (len(args) == len(query) && err != errReadyFromOnce) {
			t.Fatal("unverified route or leaked information")
		}
	}
	read, result, _ := askOnce(t, "zh", onceTestQuestion)
	probe(result, false)
	entryHost(t, entryB)
	opened := checkOnce(t, "read", read, nil)
	entryHost(t, entryA)
	probe(result, false)
	entryHost(t, entryB)
	checkOnce(t, "reply", `{"answer_code":"`+opened.AnswerCode+`","text":"`+onceTestAnswer+`"}`, nil)
	for _, session := range []string{entryB, "", testChatID} {
		entryHost(t, session)
		probe(result, false)
	}
	entryHost(t, entryA)
	probe(result, false, "ready", "--from-once")
	probe(result, false, "as", a.self.Name, "ready", "--from-once", "--approved")
	probe(read, false)
	probe(result+result, false)
	probe(result[:len(result)-1]+`,"peer":"editor"}`, false)
	probe(strings.Replace(result, "PFOR-", "PFOT-", 1), false)
	probe(result, true)

	// The original pointer survives, but the same agent listens in a new chat.
	// A direct check by handle is valid. A check by receipt must now refuse.
	initial := b.state
	entryHost(t, testChatID)
	other, err := detectChat("")
	must(t, err)
	must(t, other.remember(b.Profile))
	b.state.Session = other.digest()
	b.save(t)
	entryHost(t, entryA)
	readyQuestionCLI(t, "ready")
	probe(result, false)
	b.state = initial
	b.state.Preview = "off"
	b.save(t)
	probe(result, false)
	b.state = initial
	b.save(t)
	must(t, b.policy(a.self.Name, Blocked))
	probe(result, false)
	must(t, b.policy(a.self.Name, Free))
	probe(result, true)

	q := onceRequest{op: "result"}
	q.dir, err = onceDir(false)
	must(t, err)
	must(t, q.parse(strings.NewReader(result)))
	var original onceRecord
	must(t, exchangeRecord(q.recordPath(), onceRecordLimit, &original))
	for _, change := range []func(*onceRecord){
		func(r *onceRecord) { r.Created -= patchTTL },
		func(r *onceRecord) { r.Reviewer = patchUnbound },
		func(r *onceRecord) { r.Owner = patchUnbound },
		func(r *onceRecord) { r.Reviewer = r.Owner },
	} {
		modified := original
		change(&modified)
		modified.seal(q.answer)
		must(t, writeJSON(q.recordPath(), modified))
		probe(result, false)
	}
	must(t, writeJSON(q.recordPath(), original))
	probe(result, true)
	checkOnce(t, "forget", result, nil)
	probe(result, false)
}
