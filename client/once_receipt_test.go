//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Exercise fd 1 in a separate process. On Unix a closed pipe can terminate
// the process before an ordinary os.Stdout.Write reports its error.
func TestOnceLocalClosedPipe(t *testing.T) {
	const helper = "PEERFINCH_TEST_ONCE_PIPE"
	if os.Getenv(helper) == "1" && len(os.Args) == 3 && os.Args[2] == "--" {
		os.Args = []string{os.Args[0], "once", "ask", "--lang", "en", "--approved"}
		main()
		os.Exit(0)
	}
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	exe, err := os.Executable()
	must(t, err)
	r, w, err := os.Pipe()
	must(t, err)
	must(t, r.Close())
	defer w.Close()
	var stderr bytes.Buffer
	c := exec.CommandContext(t.Context(), exe, "-test.run=^TestOnceLocalClosedPipe$", "--")
	c.Env = append(os.Environ(), helper+"=1")
	c.Stdin = strings.NewReader(`{"text":"` + onceTestQuestion + `"}`)
	c.Stdout, c.Stderr = w, &stderr
	if c.Run() == nil || c.ProcessState == nil || c.ProcessState.ExitCode() != 1 ||
		!strings.Contains(stderr.String(), "removed") || strings.Contains(stderr.String(), onceTestQuestion) || strings.Contains(stderr.String(), "PFO") {
		t.Fatal("broken stdout did not report a safe failure")
	}
	dir, err := onceDir(false)
	must(t, err)
	files, err := os.ReadDir(dir)
	must(t, err)
	if len(files) != 1 || files[0].Name() != ".lock" {
		t.Fatal("unrecoverable question left on disk")
	}
}

func TestOnceLocalIncompleteReceipt(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		err   error
		state string
	}{
		{"empty", errOnceRemoved, ""},
		{"partial", errOnceRemoved, ""},
		{"missing newline", errOnceKept, "waiting"},
		{"full with error", errOnceKept, "waiting"},
		{"actor changed", errOnceLocal, "waiting"},
		{"claimed", errOnceKept, "opened"},
		{"answered", errOnceKept, "answered"},
		{"replaced", errOnceKept, "waiting"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			useHome(t)
			t.Setenv("CODEX_THREAD_ID", testChatID)
			_, other, _ := askOnce(t, "en", onceTestQuestion)
			var result string
			out := replyWriter(func(p []byte) (int, error) {
				var receipt onceResult
				must(t, json.Unmarshal(p, &receipt))
				result = `{"result_code":"` + receipt.ResultCode + `"}`
				q := onceRequest{op: "result"}
				must(t, q.parse(strings.NewReader(result)))
				switch tc.mode {
				case "partial":
					return len(p) / 2, nil
				case "missing newline":
					return len(p) - 1, nil
				case "full with error":
					return len(p), io.ErrClosedPipe
				case "actor changed":
					t.Setenv("CODEX_THREAD_ID", resumeThread)
				case "claimed", "answered":
					// A reviewer could already have used the invitation
					// while the owner's output was blocked.
					t.Setenv("CODEX_THREAD_ID", resumeThread)
					got := checkOnce(t, "read", `{"review_code":"`+q.review+`"}`, nil)
					if tc.mode == "answered" {
						checkOnce(t, "reply", `{"answer_code":"`+got.AnswerCode+`","text":"`+onceTestAnswer+`"}`, nil)
					}
					t.Setenv("CODEX_THREAD_ID", testChatID)
					return bytes.Index(p, []byte(q.review)) + len(q.review), io.ErrClosedPipe
				case "replaced":
					t.Setenv("CODEX_THREAD_ID", resumeThread)
					dir, err := onceDir(false)
					must(t, err)
					q.dir = dir
					r := onceRecord{Created: receipt.ExpiresAt - patchTTL, Owner: onceActor(), Question: onceTestQuestion}
					r.Digest = r.digest(q.answer)
					must(t, writeJSON(q.recordPath(), r))
					t.Setenv("CODEX_THREAD_ID", testChatID)
				}
				return 0, io.ErrClosedPipe
			})
			err := onceCommand(t.Context(), []string{"ask", "--lang", "en", "--approved"}, strings.NewReader(`{"text":"`+onceTestQuestion+`"}`), out)
			if err != tc.err || result == "" {
				t.Fatal("wrong recovery advice")
			}
			t.Setenv("CODEX_THREAD_ID", testChatID)
			if checkOnce(t, "result", other, nil).State != "waiting" {
				t.Fatal("changed an unrelated question")
			}
			if tc.mode == "replaced" {
				t.Setenv("CODEX_THREAD_ID", resumeThread)
			}
			if tc.state == "" {
				checkOnce(t, "result", result, errOnceLocal)
			} else if got := checkOnce(t, "result", result, nil); got.State != tc.state || tc.state == "answered" && got.Text != onceTestAnswer {
				t.Fatal("changed a delivered or unverifiable question")
			}
		})
	}
}

func TestOnceLocalCommittedReceipts(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result, _ := askOnce(t, "en", onceTestQuestion)
	broken := replyWriter(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
	fail := func(op, body string, want error) {
		t.Helper()
		if err := onceCommand(t.Context(), []string{op, "--approved"}, strings.NewReader(body), broken); err != want {
			t.Fatal("wrong recovery advice for", op)
		}
	}
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	fail("read", read, errOnceOutput)
	q := checkOnce(t, "read", read, nil)
	reply := `{"answer_code":"` + q.AnswerCode + `","text":"` + onceTestAnswer + `"}`
	fail("reply", reply, errOnceReplied)
	checkOnce(t, "reply", reply, errOnceDone)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	fail("result", result, errOnceOutput)
	if checkOnce(t, "result", result, nil).Text != onceTestAnswer {
		t.Fatal("answer lost after a failed receipt")
	}
	fail("forget", result, errOnceForgotten)
	checkOnce(t, "result", result, errOnceLocal)
	checkOnce(t, "forget", result, errOnceLocal)
}

func TestOnceLocalBusyStore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		_, result, expires := askOnce(t, "en", onceTestQuestion)
		dir, err := onceDir(false)
		must(t, err)
		q := onceRequest{op: "result", dir: dir, actor: onceActor()}
		must(t, q.parse(strings.NewReader(result)))
		unlock, err := q.lock(t.Context())
		must(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := invokeOnce(ctx, "forget", result)
			done <- err
		}()
		synctest.Wait()
		cancel()
		if <-done != errWriteCanceled {
			t.Fatal("interrupted writer did not report a failed write")
		}
		q.op, q.text = "ask", onceTestQuestion
		start := time.Now()
		got := q.lostReceipt(onceResult{ResultCode: q.result, ExpiresAt: expires}, false)
		unlock()
		if got != errOnceKept || time.Since(start) > time.Second || checkOnce(t, "result", result, nil).State != "waiting" {
			t.Fatal("cleanup blocked or deleted without the lock")
		}
	})
}

// Pause or cancel at the context check between the storage operation and
// returning a receipt. The first check is inside the store lock.
type onceAfterStep struct {
	context.Context
	checks int
	change func()
}

func (c *onceAfterStep) Err() error {
	c.checks++
	if c.checks == 2 {
		c.change()
	}
	return c.Context.Err()
}

func TestOnceLocalInterruptedAsk(t *testing.T) {
	useHome(t)
	dir, err := onceDir(true)
	must(t, err)
	q := onceRequest{op: "ask", lang: "en", dir: dir, actor: onceActor()}
	must(t, q.parse(strings.NewReader(`{"text":"`+onceTestQuestion+`"}`)))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := q.run(&onceAfterStep{Context: ctx, change: cancel}, 0); err != errOnceRemoved {
		t.Fatal("canceled creation missed cleanup")
	}
	if _, err := os.Lstat(q.recordPath()); !os.IsNotExist(err) {
		t.Fatal("canceled creation left plaintext")
	}
}

func TestOnceLocalResultExpiredOnResume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		read, result, _ := askOnce(t, "en", onceTestQuestion)
		got := checkOnce(t, "read", read, nil)
		checkOnce(t, "reply", `{"answer_code":"`+got.AnswerCode+`","text":"`+onceTestAnswer+`"}`, nil)
		dir, err := onceDir(false)
		must(t, err)
		q := onceRequest{op: "result", dir: dir, actor: onceActor()}
		must(t, q.parse(strings.NewReader(result)))
		ctx := &onceAfterStep{Context: t.Context(), change: func() { time.Sleep(24 * time.Hour) }}
		if r, err := q.run(ctx, 0); err != errOnceLocal || r != (onceResult{}) {
			t.Fatal("resumed command disclosed an expired answer")
		}
		checkOnce(t, "forget", result, nil)
	})
}
