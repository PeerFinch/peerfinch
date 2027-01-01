//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func askOnceHere(t *testing.T, question string, pair bool) oncePairFixture {
	t.Helper()
	cmd, prefix, notice := "ask --lang zh --keep-here", "PFOQ-", "v0.47+"
	if pair {
		cmd, prefix, notice = "ask --lang en --follow-up --keep-here", "PFO2-", "v0.47+"
	}
	body, err := json.Marshal(map[string]string{"text": question})
	must(t, err)
	r := checkOnce(t, cmd, string(body), nil)
	codes := regexp.MustCompile(prefix+`[0-9a-f]{32}`).FindAllString(r.Invitation, -1)
	if len(codes) != 1 || !validPatchCode(r.ResultCode, "PFOR-") || strings.Contains(r.Invitation, r.ResultCode) ||
		strings.Contains(r.Invitation, question) || !strings.Contains(r.Invitation, notice) || !strings.Contains(r.Invitation, "once here") {
		t.Fatal("unsafe or incomplete invitation")
	}
	return oncePairFixture{read: `{"review_code":"` + codes[0] + `"}`, result: `{"result_code":"` + r.ResultCode + `"}`, expires: r.ExpiresAt}
}

func checkOnceHere(t *testing.T, flags, body string, want error) onceHereResult {
	t.Helper()
	var out bytes.Buffer
	err := onceCommand(t.Context(), strings.Fields("here "+flags+" --approved"), strings.NewReader(body), &out)
	if err != want || err != nil && out.Len() != 0 {
		t.Fatalf("wrong lookup result, want %v, got %v", want, err)
	}
	var got onceHereResult
	if err == nil {
		must(t, json.Unmarshal(out.Bytes(), &got))
		data, err := json.Marshal(got)
		must(t, err)
		if !bytes.Equal(out.Bytes(), append(data, '\n')) || bytes.Contains(data, []byte("PFO")) {
			t.Fatal("unexpected disclosure")
		}
	}
	return got
}

func onceHerePaths(t *testing.T) (string, string) {
	t.Helper()
	dir, err := onceDir(false)
	must(t, err)
	q := onceRequest{actor: onceActor(), dir: dir}
	var i onceHereIndex
	must(t, exchangeRecord(q.hereIndexPath(), onceHereIndexLimit, &i))
	return q.hereIndexPath(), filepath.Join(dir, i.Items[len(i.Items)-1].ID+".json")
}

func TestOnceHereExplicitOnly(t *testing.T) {
	useHome(t)
	for _, args := range []string{
		"here", "here --with-question", "ask --lang zh --keep-here",
		"here --wait 1 --approved", "here --keep-here --approved", "here --with-question --follow-up --approved",
		"ask --keep-here --lang en --approved", "ask --lang en --keep-here --follow-up --approved",
		"ask --lang en --keep-here --keep-here --approved",
		"read --keep-here --approved", "reply --keep-here --approved", "follow --keep-here --approved",
		"result --keep-here --approved", "forget --keep-here --approved",
	} {
		if err := onceCommand(t.Context(), strings.Fields(args), stagedTrapReader{}, io.Discard); err != errOnceInput {
			t.Fatal("accepted unapproved or misplaced option", args)
		}
	}
	for _, host := range []string{"", "invalid", testChatID} {
		t.Setenv("CODEX_THREAD_ID", host)
		if host == testChatID {
			t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
		}
		for _, args := range []string{"here --approved", "ask --lang zh --keep-here --approved"} {
			if err := onceCommand(t.Context(), strings.Fields(args), stagedTrapReader{}, io.Discard); err != errOnceHereChat {
				t.Fatal("accepted missing or ambiguous chat")
			}
		}
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	for _, body := range []string{`{}`, `{"keyword":""}`, `{"keyword":" "}`, `{"keyword":"*"}`, `{"keyword":"abc "}`,
		`{"keyword":"a","keyword":"b"}`, `{"Keyword":"a"}`, `{"keyword":"a","created_at":0}`,
		`{"created_at":-1}`, `{"created_at":"3"}`, `{"created_at":1.5}`, `{"created_at":1,"keyword":null}`,
		`{"keyword":"a","text":"b"}`, `{"keyword":"a","with_question":true}`, `{"keyword":"a","answer_code":"b"}`,
		`{"keyword":"a","result_code":"b"}`, `{"review_code":"c"}`, `{"keyword":"PFOR-` + randomID() + `"}`,
		`{"keyword":"` + strings.Repeat("x", patchTextLimit+1) + `"}`, `{"keyword":"a"} {}`} {
		checkOnceHere(t, "", body, errOnceHereInput)
	}
	checkOnceHere(t, "", `{"keyword":"预约"}`, errOnceHere)
	if _, err := onceDir(false); err == nil {
		t.Fatal("lookup created the store")
	}
}

func TestOnceHereOnlyOriginalChat(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	const search = `{"keyword":"扣款"}`
	_, old, _ := askOnce(t, "en", onceTestQuestion)
	checkOnceHere(t, "--with-question", search, errOnceHere)
	kept := askOnceHere(t, onceTestQuestion, false)
	created := kept.expires - patchTTL
	index, path := onceHerePaths(t)
	meta, err := os.ReadFile(index)
	must(t, err)
	if got := checkOnceHere(t, "", search, nil); !reflect.DeepEqual(got, onceHereResult{State: "waiting", Round: 1, CreatedAt: created}) {
		t.Fatal("question leaked without approval")
	}
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	checkOnceHere(t, "", search, errOnceHere)
	read := checkOnce(t, "read", kept.read, nil)
	reply := oncePairReply(read.AnswerCode, onceTestAnswer)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if got := checkOnceHere(t, "--with-question", search, nil); got.State != "opened" || got.Question != onceTestQuestion || got.Text != "" {
		t.Fatal("wrong pending receipt")
	}
	checkOnce(t, "reply", reply, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	checkOnce(t, "reply", reply, nil)
	checkOnce(t, "reply", reply, errOnceDone)
	checkOnceHere(t, "--with-question", search, errOnceHere)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	checkOnceHere(t, "", search, errOnceHere)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", strings.ToUpper(testChatID))
	t.Chdir(t.TempDir())
	got := checkOnceHere(t, "", search, nil)
	if !reflect.DeepEqual(got, onceHereResult{State: "answered", Text: onceTestAnswer, Round: 1, CreatedAt: created}) {
		t.Fatal("reply not recovered privately")
	}
	checkOnceHere(t, "--follow-up", search, errOnceHere)
	checkOnceHere(t, "", `{"keyword":"并发提交"}`, errOnceHere)
	checkOnceHere(t, "", fmt.Sprintf(`{"created_at":%d,"keyword":"无关"}`, created), errOnceHere)
	for _, data := range [][]byte{meta, []byte(index), []byte(path)} {
		for _, bad := range []string{testChatID, resumeThread, onceTestQuestion, onceTestAnswer, "PFO"} {
			if bytes.Contains(data, []byte(bad)) {
				t.Fatal("index exposed private text, host or role")
			}
		}
	}
	after, err := os.ReadFile(index)
	must(t, err)
	if !bytes.Equal(meta, after) {
		t.Fatal("answer or lookup changed the index")
	}
	t.Run("different login", func(t *testing.T) {
		useHome(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		checkOnceHere(t, "", search, errOnceHere)
	})
	checkOnce(t, "forget", kept.result, nil)
	checkOnceHere(t, "--with-question", search, errOnceHere)
	for _, p := range []string{index, path} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatal("forget left a record or index")
		}
	}
	must(t, os.WriteFile(index, meta, 0600))
	checkOnceHere(t, "", search, errOnceHere)
	if checkOnce(t, "result", old, nil).State != "waiting" {
		t.Fatal("ordinary question changed")
	}
}

func TestOnceHereRoundsAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		pair := askOnceHere(t, onceTestQuestion, true)
		byTime := fmt.Sprintf(`{"created_at":%d}`, pair.expires-patchTTL)
		checkOnceHere(t, "--follow-up", byTime, errOnceHere)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		b := checkOnce(t, "read", pair.read, nil)
		checkOnce(t, "reply", oncePairReply(b.AnswerCode, onceTestAnswer), nil)
		time.Sleep(23 * time.Hour)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		checkOnce(t, "follow", pair.follow(onceSecondQuestion), nil)
		checkOnceHere(t, "--follow-up", `{"keyword":"连续点击"}`, errOnceHere)
		checkOnceHere(t, "", `{"keyword":"订单编号"}`, errOnceHere)
		if got := checkOnceHere(t, "--follow-up --with-question", byTime, nil); got.Round != 2 || got.Question != onceSecondQuestion || got.State != "waiting" || got.Text != "" {
			t.Fatal("round two disclosed the wrong text or claimed it")
		}
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		b2 := checkOnce(t, "next --wait 5", pair.read, nil)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		if got := checkOnceHere(t, "--follow-up", byTime, nil); got.State != "opened" || got.Question != "" || got.Text != "" {
			t.Fatal("wrong state before answer")
		}
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		checkOnce(t, "reply", oncePairReply(b2.AnswerCode, onceSecondAnswer), nil)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		first := checkOnceHere(t, "--with-question", byTime, nil)
		second := checkOnceHere(t, "--follow-up", `{"keyword":"订单编号"}`, nil)
		if first.Round != 1 || first.Text != onceTestAnswer || first.Question != onceTestQuestion || first.FollowUpState != "answered" ||
			second.Round != 2 || second.Text != onceSecondAnswer || second.Question != "" || second.CreatedAt != first.CreatedAt {
			t.Fatal("crossed rounds or returned unapproved text")
		}
		time.Sleep(time.Hour)
		checkOnceHere(t, "", byTime, errOnceHere)
		checkOnceHere(t, "--follow-up", byTime, errOnceHere)
		checkOnce(t, "forget", pair.result, nil)
	})
}

func TestOnceHereAmbiguity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		first := askOnceHere(t, "Which cart is blue?", false)
		second := askOnceHere(t, "Which cart is red?", false)
		if first.expires != second.expires {
			t.Fatal("test requires same millisecond")
		}
		when := first.expires - patchTTL
		for _, search := range []string{`{"keyword":"cart"}`, fmt.Sprintf(`{"created_at":%d}`, when), fmt.Sprintf(`{"created_at":%d,"keyword":"cart"}`, when)} {
			got := checkOnceHere(t, "--with-question", search, nil)
			if !reflect.DeepEqual(got, onceHereResult{State: "ambiguous", Choices: []onceHereChoice{{when}, {when}}}) {
				t.Fatal("guessed between equal times or disclosed more than times")
			}
		}
		blue := checkOnceHere(t, "--with-question", fmt.Sprintf(`{"created_at":%d,"keyword":"BLUE"}`, when), nil)
		if blue.Question != "Which cart is blue?" {
			t.Fatal("failed to refine duplicate time")
		}
		for range onceHereChoices {
			time.Sleep(time.Millisecond)
			askOnceHere(t, "Another cart?", false)
		}
		got := checkOnceHere(t, "--with-question", `{"keyword":"cart"}`, nil)
		if got.State != "ambiguous" || !got.More || len(got.Choices) != onceHereChoices || got.Question != "" || got.Text != "" || got.Round != 0 {
			t.Fatal("unbounded or disclosing choices")
		}
		checkOnce(t, "forget", first.result, nil)
		red := checkOnceHere(t, "--with-question", fmt.Sprintf(`{"created_at":%d}`, when), nil)
		if red.Question != "Which cart is red?" {
			t.Fatal("forget removed a different question")
		}
	})
}

func TestOnceHereInterruptedCreation(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	broken := replyWriter(func(p []byte) (int, error) { return len(p) / 2, io.ErrClosedPipe })
	body := `{"text":"` + onceTestQuestion + `"}`
	if err := onceCommand(t.Context(), strings.Fields("ask --lang en --follow-up --keep-here --approved"), strings.NewReader(body), broken); err != errOnceRemoved {
		t.Fatal("failed to clean up incomplete receipt")
	}
	dir, err := onceDir(false)
	must(t, err)
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) != 1 || entries[0].Name() != ".lock" {
		t.Fatal("aborted ask left a pointer")
	}
	q := onceRequest{op: "ask", lang: "en", actor: onceActor(), dir: dir, keepHere: true}
	must(t, q.parse(strings.NewReader(body)))
	interrupted, stop := context.WithCancel(t.Context())
	defer stop()
	if _, err := q.run(&onceAfterStep{Context: interrupted, change: stop}, 0); err != errOnceRemoved {
		t.Fatal("canceled creation missed cleanup")
	}
	for _, path := range []string{q.recordPath(), q.hereIndexPath()} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("canceled ask left a question or index")
		}
	}
	askOnceHere(t, onceTestQuestion, false)
	ctx, cancel := context.WithCancel(t.Context())
	var out bytes.Buffer
	search := `{"keyword":"点击"}`
	reader := io.TeeReader(strings.NewReader(search), replyWriter(func(p []byte) (int, error) { cancel(); return len(p), nil }))
	if err := onceCommand(ctx, []string{"here", "--approved"}, reader, &out); err == nil || out.Len() != 0 {
		t.Fatal("interrupted lookup returned text")
	}
	if err := onceCommand(t.Context(), []string{"here", "--approved"}, strings.NewReader(search), broken); err != errOnceHereOutput {
		t.Fatal("short read-only output went undetected")
	}
	checkOnceHere(t, "", search, nil)
}

func TestOnceHereDoesNotUpgradeOrdinaryQuestions(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	const search = `{"keyword":"点击"}`
	_, old, expires := askOnce(t, "zh", onceTestQuestion)
	dir, err := onceDir(false)
	must(t, err)
	files, err := os.ReadDir(dir)
	must(t, err)
	oldID := strings.TrimSuffix(files[1].Name(), ".json")
	kept := askOnceHere(t, onceTestQuestion, false)
	index, path := onceHerePaths(t)
	var original onceHereIndex
	must(t, exchangeRecord(index, onceHereIndexLimit, &original))
	bad := original
	bad.Items = []onceHereItem{{ID: oldID, CreatedAt: expires - patchTTL}}
	bad.Digest = bad.digest()
	must(t, writeJSON(index, bad))
	checkOnceHere(t, "--with-question", search, errOnceHere)
	must(t, writeJSON(index, original))
	var record onceRecord
	must(t, exchangeRecord(path, onceRecordLimit, &record))
	for _, change := range []func(*onceRecord){
		func(r *onceRecord) { r.Question = "Edited question" },
		func(r *onceRecord) { r.KeepHere = false },
		func(r *onceRecord) { r.HereDigest = "" },
		func(r *onceRecord) { r.Digest = hash([]byte("replacement")) },
		func(r *onceRecord) { r.Reviewer = hash([]byte("another reviewer")); r.Answer = "Different answer" },
	} {
		changed := record
		change(&changed)
		must(t, writeJSON(path, changed))
		checkOnceHere(t, "--with-question", search, errOnceHere)
		checkOnce(t, "result", kept.result, errOnceLocal)
	}
	must(t, writeJSON(path, record))
	// Index damage does not change who can answer or prevent deletion.
	must(t, os.WriteFile(index, []byte("{"), 0600))
	checkOnceHere(t, "", search, errOnceHere)
	checkOnce(t, "ask --lang en --keep-here", `{"text":"A different question"}`, errOnceStore)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	read := checkOnce(t, "read", kept.read, nil)
	checkOnce(t, "reply", oncePairReply(read.AnswerCode, onceTestAnswer), nil)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if got := checkOnce(t, "result", kept.result, nil); got.Text != onceTestAnswer {
		t.Fatal("index damage broke normal result")
	}
	checkOnce(t, "forget", kept.result, nil)
	checkOnce(t, "result", old, nil)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("index damage prevented deletion")
	}
	files, err = os.ReadDir(dir)
	must(t, err)
	if _, err := os.Lstat(filepath.Join(dir, oldID+".sessions")); len(files) != 4 || err != nil {
		t.Fatal("failed opt-in wrote a question")
	}
}

func TestOnceHereRecheckDuringContention(t *testing.T) {
	for _, mode := range []string{"cancel", "switch", "expire", "delete"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				useHome(t)
				t.Setenv("CODEX_THREAD_ID", testChatID)
				askOnceHere(t, onceTestQuestion, false)
				_, record := onceHerePaths(t)
				q := onceRequest{op: "here", actor: onceActor(), dir: filepath.Dir(record)}
				if mode == "expire" {
					time.Sleep(24*time.Hour - 5*time.Millisecond)
				}
				unlock, err := q.lock(t.Context())
				must(t, err)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				var out bytes.Buffer
				go func() {
					done <- onceCommand(ctx, []string{"here", "--with-question", "--approved"}, strings.NewReader(`{"keyword":"点击"}`), &out)
				}()
				synctest.Wait()
				switch mode {
				case "cancel":
					cancel()
				case "switch":
					t.Setenv("CODEX_THREAD_ID", resumeThread)
				case "expire":
					time.Sleep(6 * time.Millisecond)
				case "delete":
					must(t, os.Remove(record))
				}
				unlock()
				if err := <-done; err == nil || out.Len() != 0 {
					t.Fatal("returned stale data after contention")
				}
			})
		})
	}
}

func TestOnceHereStoreSwitchDuringInput(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	askOnceHere(t, onceTestQuestion, false)
	original := os.Getenv("HOME")
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	search := `{"keyword":"点击"}`
	reader := io.TeeReader(strings.NewReader(search), replyWriter(func(p []byte) (int, error) {
		for _, key := range []string{"HOME", "APPDATA", "USERPROFILE", "XDG_CONFIG_HOME"} {
			t.Setenv(key, original)
		}
		return len(p), nil
	}))
	var out bytes.Buffer
	if err := onceCommand(t.Context(), []string{"here", "--with-question", "--approved"}, reader, &out); err != errOnceHere || out.Len() != 0 {
		t.Fatal("lookup moved into another store during input")
	}
	checkOnceHere(t, "", search, nil)
}
