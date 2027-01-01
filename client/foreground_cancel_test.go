//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestForegroundLocalInterrupted(t *testing.T) {
	useHome(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct{ command, hint string }{
		{"once next --wait 60", "once next without --wait"},
		{"once result --wait 20", "once result without --wait"},
		{"once result --follow-up --with-question --wait 20", "once result --follow-up without --wait"},
		{"patch next --wait 20", "patch status"},
		{"patch result --wait 20", "patch result for the same round without --wait"},
		{"once follow", "before retrying"},
		{"patch recheck", "before retrying"},
	} {
		err := runCLI(ctx, strings.Fields(tc.command+" --approved"))
		if err == nil || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), tc.hint) {
			t.Fatalf("no actionable failure for %s", tc.command)
		}
	}
	if err := runCLI(ctx, []string{"once", "next"}); err != errOnceInput {
		t.Fatal("cancellation hid missing approval")
	}
}

// Wait for the on-disk marker before signaling the child. A tool timeout
// can spend the single foreground wait but must leave both rounds usable.
func TestForegroundLocalSIGTERM(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGTERM is unavailable on Windows")
	}
	const helper = "PEERFINCH_TEST_FOREGROUND_TERM"
	if os.Getenv(helper) == "1" && len(os.Args) == 3 && os.Args[2] == "--" {
		os.Args = []string{os.Args[0], "once", "next", "--wait", "30", "--approved"}
		main()
		os.Exit(0)
	}
	useHome(t)
	pair := answeredOncePair(t)
	dir, err := onceDir(false)
	must(t, err)
	q := onceRequest{op: "next", dir: dir}
	must(t, q.parse(strings.NewReader(pair.read)))
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestForegroundLocalSIGTERM$", "--")
	cmd.Env = append(os.Environ(), helper+"=1")
	var out, stderr bytes.Buffer
	cmd.Stdin = strings.NewReader(pair.read)
	cmd.Stdout, cmd.Stderr = &out, &stderr
	must(t, cmd.Start())
	for ctx.Err() == nil {
		var record onceRecord
		if exchangeRecord(q.recordPath(), onceRecordLimit, &record) == nil && record.Waited {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	signalErr := cmd.Process.Signal(syscall.SIGTERM)
	err = cmd.Wait()
	must(t, signalErr)
	if err == nil || cmd.ProcessState.ExitCode() != 1 || out.Len() != 0 ||
		!strings.Contains(stderr.String(), "next without --wait") || strings.Contains(stderr.String(), "PFO") {
		t.Fatal("canceled wait did not report safe recovery")
	}
	checkOnce(t, "next --wait 1", pair.read, errOnceWaited)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if got := checkOnce(t, "result", pair.result, nil); got.Text != onceTestAnswer {
		t.Fatal("first answer lost after cancellation")
	}
	checkOnce(t, "follow", pair.follow(onceSecondQuestion), nil)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	if got := checkOnce(t, "next", pair.read, nil); got.Text != onceSecondQuestion {
		t.Fatal("manual pickup failed after cancellation")
	}
}
