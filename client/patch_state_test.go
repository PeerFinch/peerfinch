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
	"testing"
	"testing/synctest"
	"time"
)

func patchLocation(t *testing.T, read patchInput) (string, string) {
	t.Helper()
	dir, err := patchDir(false)
	must(t, err)
	answer := patchAnswerCode(read.ReviewCode)
	return patchPath(dir, answer), answer
}

func TestPatchStoreChecks(t *testing.T) {
	ask := patchFixture(t)
	read, result := askPatch(t, ask)
	path, key := patchLocation(t, read)
	original, err := os.ReadFile(path)
	must(t, err)
	var record patchRecord
	must(t, json.Unmarshal(original, &record))
	other, _ := askPatch(t, ask)
	otherPath, _ := patchLocation(t, other)
	swapped, err := os.ReadFile(otherPath)
	must(t, err)
	for _, bad := range [][]byte{
		[]byte("{"), swapped,
		append([]byte(`{"extra":0,`), original[1:]...),
		append([]byte(`{"digest":"duplicate",`), original[1:]...),
		bytes.Replace(original, []byte(patchQuestionText), []byte("edited"), 1),
	} {
		must(t, os.WriteFile(path, bad, 0600))
		refusePatch(t, read, "read", errPatchUnavailable)
		refusePatch(t, patchInput{ResultCode: result.ResultCode}, "forget", errPatchUnavailable)
	}
	// Invalid transitions or dates are refused even with a consistent checksum.
	for _, change := range []func(*patchRecord){
		func(r *patchRecord) { r.Question.Created++; r.Question.Expires += 2 },
		func(r *patchRecord) { r.Question.Created += patchTTL; r.Question.Expires += patchTTL },
		func(r *patchRecord) { r.Question.Selection = "x" },
		func(r *patchRecord) { r.Question.Owner = "x" },
		func(r *patchRecord) { r.Text = "answer without a verdict" },
		func(r *patchRecord) { r.Text = "answer without a read"; r.Verdict = "pass" },
		func(r *patchRecord) { r.Reviewer = "x" },
		func(r *patchRecord) { r.Question.Owner = hash([]byte("chat")); r.Reviewer = r.Question.Owner },
	} {
		edited := record
		change(&edited)
		edited.Digest = edited.digest(key)
		must(t, writeJSON(path, edited))
		refusePatch(t, read, "read", errPatchUnavailable)
	}
	expired := record
	expired.Question.Created = time.Now().UnixMilli() - patchTTL - 1
	expired.Question.Expires = expired.Question.Created + patchTTL
	expired.Digest = expired.digest(key)
	must(t, writeJSON(path, expired))
	refusePatch(t, read, "read", errPatchUnavailable)
	refusePatch(t, result, "result", errPatchUnavailable)
	// Forget needs the original directory and role but never invokes Git.
	t.Setenv("PATH", t.TempDir())
	expectPatch(t, patchInput{ResultCode: result.ResultCode}, patchResult{State: "forgotten"}, "forget")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("expired review survived deletion")
	}
	remaining, err := os.ReadFile(otherPath)
	must(t, err)
	if !bytes.Equal(remaining, swapped) {
		t.Fatal("unrelated record changed")
	}
}

func TestPatchWorkspaceAndChat(t *testing.T) {
	ask := patchFixture(t)
	ask.Files = append(ask.Files, patchNeighbor)
	read, result := askPatch(t, ask)
	read.Files = []string{patchNeighbor, patchDoc}
	readPatch(t, read)
	result.Files = []string{patchDoc}
	expectPatch(t, result, patchResult{State: "changed"}, "result", "--wait", "1")
	result.Files = ask.Files
	t.Setenv("CODEX_THREAD_ID", testChatID)
	refusePatch(t, read, "read", errPatchUnavailable)
	refusePatch(t, result, "result", errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", "invalid")
	refusePatch(t, ask, "ask", errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", "")
	data, err := json.Marshal(result)
	must(t, err)
	reader := io.TeeReader(bytes.NewReader(data), replyWriter(func(b []byte) (int, error) {
		t.Setenv("CODEX_THREAD_ID", testChatID)
		return len(b), nil
	}))
	var out bytes.Buffer
	if err := patchCommand(t.Context(), []string{"result", "--approved"}, reader, &out); err != errPatchUnavailable || out.Len() != 0 {
		t.Fatal("session changed during input")
	}
	t.Setenv("CODEX_THREAD_ID", "")
	t.Chdir(t.TempDir())
	refusePatch(t, read, "read", errPatchUnavailable)
	refusePatch(t, result, "result", errPatchUnavailable)
	refusePatch(t, patchInput{ResultCode: result.ResultCode}, "forget", errPatchUnavailable)
}

func TestPatchStoreOutsideCheckout(t *testing.T) {
	ask := patchFixture(t)
	cwd, err := os.Getwd()
	must(t, err)
	use := func(path string) {
		for _, key := range []string{"HOME", "APPDATA", "USERPROFILE", "XDG_CONFIG_HOME"} {
			t.Setenv(key, path)
		}
		refusePatch(t, ask, "ask", errPatchStore)
	}
	nested := filepath.Join(cwd, "nested")
	use(filepath.Join(nested, "private"))
	if _, err := os.Lstat(nested); !os.IsNotExist(err) {
		t.Fatal("created configuration inside checkout")
	}
	link := filepath.Join(t.TempDir(), "config")
	if os.Symlink(cwd, link) == nil {
		use(filepath.Join(link, "nested"))
		if _, err := os.Lstat(nested); !os.IsNotExist(err) {
			t.Fatal("created linked configuration inside checkout")
		}
	}
}

func TestPatchLinkedWorktree(t *testing.T) {
	ask := patchFixture(t)
	read, result := askPatch(t, ask)
	main, err := os.Getwd()
	must(t, err)
	linked := filepath.Join(t.TempDir(), "other checkout")
	stagedGit(t, "worktree", "add", "--detach", "-q", linked, "HEAD")
	t.Chdir(linked)
	stagedWrite(t, patchDoc, "NO_EXPORT staged\n")
	stagedGit(t, "add", "--", patchDoc)
	// Even the same project and staged blobs need their own local review.
	refusePatch(t, read, "read", errPatchUnavailable)
	refusePatch(t, result, "result", errPatchUnavailable)
	separate, _ := askPatch(t, ask)
	readPatch(t, separate)
	admin := filepath.Join(main, ".git")
	t.Run("config", func(t *testing.T) {
		for _, key := range []string{"HOME", "APPDATA", "USERPROFILE", "XDG_CONFIG_HOME"} {
			t.Setenv(key, admin)
		}
		refusePatch(t, ask, "ask", errPatchStore)
		if _, err := os.Lstat(filepath.Join(admin, "peerfinch")); !os.IsNotExist(err) {
			t.Fatal("created local configuration in shared Git storage")
		}
	})
	t.Run("temporary files", func(t *testing.T) {
		for _, key := range []string{"TMPDIR", "TEMP", "TMP"} {
			t.Setenv(key, admin)
		}
		refusePatch(t, ask, "ask", errPatchGit)
	})
}

type patchCall struct {
	result patchResult
	err    error
}

func asyncPatch(ctx context.Context, in patchInput, args ...string) <-chan patchCall {
	done := make(chan patchCall, 1)
	go func() {
		r, err := invokePatch(ctx, in, args...)
		done <- patchCall{r, err}
	}()
	return done
}

func TestPatchConcurrentAnswerAndWait(t *testing.T) {
	read, result := askPatch(t, patchFixture(t))
	reply := readPatch(t, read)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	waiting := asyncPatch(ctx, result, "result", "--wait", "300")
	other := reply
	other.Verdict, other.Text = "pass", "Looks correct."
	inputs := []patchInput{reply, other, reply, other}
	replies := make([]<-chan patchCall, len(inputs))
	for i, in := range inputs {
		replies[i] = asyncPatch(ctx, in, "reply")
	}
	answer := <-waiting
	must(t, answer.err)
	if answer.result.State != "answered" || answer.result.Verdict != reply.Verdict && answer.result.Verdict != other.Verdict {
		t.Fatal("wait blocked a concurrent answer")
	}
	for i, call := range replies {
		x := <-call
		if inputs[i].Verdict == answer.result.Verdict {
			must(t, x.err)
			if x.result.State != "answered" || answer.result.Text != inputs[i].Text {
				t.Fatal("lost idempotent response")
			}
		} else if x.err != errPatchDone {
			t.Fatal("conflicting answer was accepted")
		}
	}
}

func TestPatchWaitRechecksAndCancellation(t *testing.T) {
	synctest.Test(t, patchWaitRechecks)
}

func patchWaitRechecks(t *testing.T) {
	_, result := askPatch(t, patchFixture(t))
	start := time.Now()
	waiting := asyncPatch(t.Context(), result, "result", "--wait", "1")
	synctest.Wait()
	stagedWrite(t, patchDoc, "restaged\n")
	stagedGit(t, "add", "--", patchDoc)
	answer := <-waiting
	must(t, answer.err)
	if answer.result.State != "changed" || answer.result.Text != "" || answer.result.Verdict != "" || time.Since(start) != time.Second {
		t.Fatal("used a pre-wait snapshot")
	}
	for _, locked := range []bool{false, true} {
		if locked {
			dir, err := patchDir(false)
			must(t, err)
			unlock, err := patchLock(t.Context(), dir)
			must(t, err)
			defer unlock()
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		_, err := invokePatch(ctx, result, "result", "--wait", "300")
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("did not cancel the wait")
		}
	}
}

func TestPatchWaitAnswerRestagedBeforePickup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		read, result := askPatch(t, patchFixture(t))
		reply := readPatch(t, read)
		waiting := asyncPatch(t.Context(), result, "result", "--wait", "300")
		synctest.Wait()
		expectPatch(t, reply, patchResult{State: "answered"}, "reply")
		// B saw a matching version. Before A polls again a new version is staged.
		stagedWrite(t, patchDoc, "after reply\n")
		stagedGit(t, "add", "--", patchDoc)
		start := time.Now()
		answer := <-waiting
		must(t, answer.err)
		if answer.result.State != "changed" || answer.result.Text != "" || answer.result.Verdict != "" || time.Since(start) > time.Second {
			t.Fatal("wait released an answer for the old version")
		}
	})
}

func TestPatchWaitRevocation(t *testing.T) {
	for _, reason := range []string{"forget", "session", "expiry"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, result := askPatch(t, patchFixture(t))
				if reason == "expiry" {
					time.Sleep(24*time.Hour - time.Second)
				}
				t.Setenv("PATH", t.TempDir()) // Any early Git read would fail.
				waiting := asyncPatch(t.Context(), result, "result", "--wait", "300")
				synctest.Wait()
				switch reason {
				case "forget":
					expectPatch(t, patchInput{ResultCode: result.ResultCode}, patchResult{State: "forgotten"}, "forget")
				case "session":
					t.Setenv("CODEX_THREAD_ID", testChatID)
				}
				start := time.Now()
				if answer := <-waiting; answer.err != errPatchUnavailable || time.Since(start) > time.Second {
					t.Fatal("wait survived the loss of the original review, role or expiry")
				}
			})
		})
	}
}

func TestPatchFailureOutput(t *testing.T) {
	ask := patchFixture(t)
	_, result := askPatch(t, ask)
	body, err := json.Marshal(result)
	must(t, err)
	fail := replyWriter(func([]byte) (int, error) { return 0, errors.New("NO_EXPORT private output failure") })
	if err := patchCommand(t.Context(), []string{"result", "--approved"}, bytes.NewReader(body), fail); err != errPatchOutput {
		t.Fatal("reflected private output error")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := patchCommand(ctx, []string{"result", "--approved"}, stagedTrapReader{}, io.Discard); err != context.Canceled {
		t.Fatal("read after cancellation")
	}
	stagedWrite(t, ".git/config", "[broken\n")
	refusePatch(t, result, "result", errPatchGit)
	refusePatch(t, ask, "ask", errPatchGit)
}

func TestPatchDiscardCaptureAfterContention(t *testing.T) {
	for _, op := range []string{"result", "reply", "read", "invite", "compare"} {
		t.Run(op, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				read, result := askPatch(t, patchFixture(t))
				in := result
				switch op {
				case "read":
					in = read
				case "reply":
					in = readPatch(t, read)
				case "result", "compare":
					expectPatch(t, readPatch(t, read), patchResult{State: "answered"}, "reply")
				}
				_, workspace, err := handoffFolder()
				must(t, err)
				dir, err := patchDir(false)
				must(t, err)
				s := patchScope{workspace: workspace, actor: patchActor(), dir: dir, answer: patchAnswerCode(read.ReviewCode)}
				before, err := s.selectRecord(t.Context(), op, patchSelection(in.Files), 0)
				must(t, err)

				// After authorizing, the second store lock comes after the Git
				// read. Let that read finish, then restage during the lock wait.
				unlock, err := patchLock(t.Context(), dir)
				must(t, err)
				done := make(chan patchCall, 1)
				go func() {
					value, err := s.afterSelection(t.Context(), op, in, before)
					done <- patchCall{value, err}
				}()
				synctest.Wait()
				stagedWrite(t, patchDoc, "different version\n")
				stagedGit(t, "add", "--", patchDoc)
				unlock()
				out := <-done
				must(t, out.err)
				data, err := json.Marshal(out.result)
				must(t, err)
				if string(data) != `{"state":"changed"}` {
					t.Fatal("old snapshot was used after waiting for a writer")
				}
				stagedWrite(t, patchDoc, "NO_EXPORT staged\n")
				stagedGit(t, "add", "--", patchDoc)
				current, err := s.load(t.Context(), op)
				must(t, err)
				if current != before {
					t.Fatal("restoring the reviewed bytes revealed a stale claim or reply")
				}
			})
		})
	}
}

func TestPatchWaitLimitIncludesBusyWriter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, result := askPatch(t, patchFixture(t))
		dir, err := patchDir(false)
		must(t, err)
		unlock, err := patchLock(t.Context(), dir)
		must(t, err)
		defer unlock()
		start := time.Now()
		_, err = invokePatch(t.Context(), result, "result", "--wait", "1")
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != time.Second {
			t.Fatal("a busy review store extended the requested wait")
		}
	})
}
