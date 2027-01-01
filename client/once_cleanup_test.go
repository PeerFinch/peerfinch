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
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func cleanupPreview(t *testing.T, want error) []onceCleanupChoice {
	t.Helper()
	return cleanupPage(t, 0, want).Choices
}

func cleanupPage(t *testing.T, before int64, want error) onceCleanupPreview {
	t.Helper()
	args := []string{"cleanup"}
	if before != 0 {
		args = append(args, "--before", fmt.Sprint(before))
	}
	var out bytes.Buffer
	err := onceCommand(t.Context(), append(args, "--approved"), stagedTrapReader{}, &out)
	if err != want || err != nil && out.Len() != 0 {
		t.Fatalf("cleanup: got %v, want %v", err, want)
	}
	if err != nil {
		return onceCleanupPreview{}
	}
	var v onceCleanupPreview
	must(t, json.Unmarshal(out.Bytes(), &v))
	clean, err := json.Marshal(v)
	must(t, err)
	if v.State != "cleanup" || v.Choices == nil || !bytes.Equal(out.Bytes(), append(clean, '\n')) {
		t.Fatal("unexpected metadata in cleanup preview")
	}
	for _, s := range []string{onceTestQuestion, onceTestAnswer, onceSecondQuestion, onceSecondAnswer, testChatID, resumeThread, "PFO", "here-", ".json", onceActor()} {
		if bytes.Contains(out.Bytes(), []byte(s)) {
			t.Fatal("private content in preview")
		}
	}
	if len(v.Choices) > 8 || v.NextBefore != 0 && (len(v.Choices) != 8 || v.NextBefore != v.Choices[7].CreatedAt) {
		t.Fatal("invalid page size or cursor")
	}
	return v
}

func cleanupJSON(t *testing.T, c onceCleanupChoice) string {
	t.Helper()
	data, err := json.Marshal(c)
	must(t, err)
	return string(data)
}

func singleCleanup(t *testing.T) onceCleanupChoice {
	t.Helper()
	list := cleanupPreview(t, nil)
	if len(list) != 1 || list[0].Ambiguous || list[0].Selection == "" {
		t.Fatal("expected one exact choice")
	}
	return list[0]
}

func confirmCleanup(t *testing.T, c onceCleanupChoice, want error) {
	t.Helper()
	got := checkOnce(t, "forget --here", cleanupJSON(t, c), want)
	if want == nil && got != (onceResult{State: "forgotten"}) {
		t.Fatal("unexpected deletion result")
	}
}

func TestOnceCleanupExplicitOnly(t *testing.T) {
	useHome(t)
	for _, args := range []string{"cleanup", "forget --here", "forget-here --approved", "cleanup --here --approved", "cleanup --with-question --approved", "cleanup --follow-up --approved", "cleanup --wait 1 --approved", "cleanup --approved x", "forget --approved --here", "forget --here --here --approved", "forget --here --all --approved", "forget --here --follow-up --approved", "forget --here --with-question --approved"} {
		if err := onceCommand(t.Context(), strings.Fields(args), stagedTrapReader{}, io.Discard); err != errOnceInput {
			t.Fatal("malformed flags accepted", args)
		}
	}
	for _, host := range []string{"", "bad host", testChatID} {
		t.Setenv("CODEX_THREAD_ID", host)
		if host == testChatID {
			t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
		}
		for _, args := range []string{"cleanup --approved", "forget --here --approved"} {
			if err := onceCommand(t.Context(), strings.Fields(args), stagedTrapReader{}, io.Discard); err != errOnceHereChat {
				t.Fatal("unverified chat")
			}
		}
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	cleanupPreview(t, errOnceCleanup)
	if _, err := onceDir(false); err == nil {
		t.Fatal("cleanup created a store")
	}
	f := askOnceHere(t, onceTestQuestion, false)
	choice := singleCleanup(t)
	row := cleanupJSON(t, choice)
	for _, body := range []string{
		"", "null", "{}", "[]", "[" + row + "]", row + row, row + " garbage", f.result, f.read,
		`{"created_at":1,"expired":false}`, `{"created_at":1,"selection":"x"}`, `{"expired":false,"selection":"x"}`,
		`{"keyword":"test"}`, `{"created_at":1,"expired":false,"selection":""}`,
		strings.Replace(row, "created_at", "Created_at", 1), strings.Replace(row, "false", "null", 1),
		strings.Replace(row, "false", `"false"`, 1), strings.Replace(row, "false", `false,"expired":false`, 1),
		strings.Replace(row, "false", `false,"\u0065xpired":false`, 1), strings.Replace(row, "false", `false,"keyword":"abc"`, 1),
		strings.Replace(row, "false", `false,"ambiguous":false`, 1), strings.Replace(row, "false", `false,"result_code":"x"`, 1),
		strings.Replace(row, "false", `false,"all":true`, 1), row + strings.Repeat(" ", 1024),
		strings.Replace(row, "false", "\xff", 1),
	} {
		checkOnce(t, "forget --here", body, errOnceCleanupInput)
	}
	for _, bad := range []onceCleanupChoice{
		{CreatedAt: choice.CreatedAt, Expired: !choice.Expired, Selection: choice.Selection},
		{CreatedAt: choice.CreatedAt + 1, Selection: choice.Selection},
		{CreatedAt: choice.CreatedAt, Selection: choice.Selection + "a"},
		{CreatedAt: choice.CreatedAt, Selection: "000" + choice.Selection},
		{CreatedAt: choice.CreatedAt, Selection: "-1.x"},
	} {
		confirmCleanup(t, bad, errOnceCleanup)
	}
	checkOnce(t, "forget", row, errOnceInput)
	checkOnce(t, "result", row, errOnceInput)
	checkOnce(t, "follow", row, errOnceInput)
	checkOnce(t, "reply", row, errOnceInput)
	checkOnce(t, "result", f.result, nil)
	confirmCleanup(t, choice, nil)
	confirmCleanup(t, choice, errOnceCleanup)
	if len(cleanupPreview(t, nil)) != 0 {
		t.Fatal("deleted entry still offered")
	}
}

func TestOnceCleanupAfterExpiryAndNewAsk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		_, ordinary, _ := askOnce(t, "zh", onceTestQuestion)
		if len(cleanupPreview(t, nil)) != 0 {
			t.Fatal("ordinary question listed")
		}
		old := askOnceHere(t, onceTestQuestion, false)
		_, oldPath := onceHerePaths(t)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		b := checkOnce(t, "read", old.read, nil)
		checkOnce(t, "reply", oncePairReply(b.AnswerCode, onceTestAnswer), nil)
		if len(cleanupPreview(t, nil)) != 0 {
			t.Fatal("reviewer listed question")
		}
		other := askOnceHere(t, onceTestQuestion, false)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		time.Sleep(24*time.Hour - time.Millisecond)
		active := singleCleanup(t)
		time.Sleep(time.Millisecond)
		confirmCleanup(t, active, errOnceCleanup)
		fresh := askOnceHere(t, onceSecondQuestion, false)
		list := cleanupPreview(t, nil)
		if len(list) != 2 || list[0].CreatedAt != fresh.expires-patchTTL || list[0].Expired || list[1].CreatedAt != old.expires-patchTTL || !list[1].Expired || list[1].Selection == "" {
			t.Fatal("wrong cleanup list after expiry")
		}
		checkOnceHere(t, "--with-question", `{"keyword":"连续点击"}`, errOnceHere)
		checkOnceHere(t, "--with-question", fmt.Sprintf(`{"created_at":%d}`, list[1].CreatedAt), errOnceHere)
		checkOnce(t, "result", old.result, errOnceLocal)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		confirmCleanup(t, list[1], errOnceCleanup)
		t.Setenv("CODEX_THREAD_ID", "")
		t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
		confirmCleanup(t, list[1], errOnceCleanup)
		t.Setenv("CLAUDE_CODE_SESSION_ID", "")
		t.Setenv("CODEX_THREAD_ID", strings.ToUpper(testChatID))
		confirmCleanup(t, list[1], nil)
		if _, err := os.Lstat(oldPath); !os.IsNotExist(err) {
			t.Fatal("expired plaintext still present")
		}
		if only := singleCleanup(t); only.CreatedAt != list[0].CreatedAt {
			t.Fatal("wrong item deleted")
		}
		checkOnce(t, "result", fresh.result, nil)
		checkOnce(t, "forget", ordinary, nil)
		checkOnce(t, "forget", fresh.result, nil)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		if !singleCleanup(t).Expired {
			t.Fatal("cross-chat cleanup")
		}
		checkOnce(t, "forget", other.result, nil)
	})
}

func TestOnceCleanupSameMillisecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		first := askOnceHere(t, onceTestQuestion, false)
		original := singleCleanup(t)
		second := askOnceHere(t, onceSecondQuestion, false)
		if first.expires != second.expires {
			t.Fatal("test requires collision")
		}
		for round := 0; round < 2; round++ {
			list := cleanupPreview(t, nil)
			if len(list) != 1 || !list[0].Ambiguous || list[0].Selection != "" || list[0].Expired != (round == 1) {
				t.Fatal("indistinguishable items selectable")
			}
			confirmCleanup(t, list[0], errOnceCleanupInput)
			confirmCleanup(t, original, errOnceCleanup)
			if round == 0 {
				checkOnce(t, "forget", first.result, nil)
				confirmCleanup(t, original, errOnceCleanup)
				checkOnce(t, "result", second.result, nil)
				first = askOnceHere(t, onceTestQuestion, false)
				time.Sleep(24 * time.Hour)
			}
		}
		checkOnce(t, "forget", first.result, nil)
		current := singleCleanup(t)
		if current.CreatedAt != original.CreatedAt || current.Selection == original.Selection || !current.Expired {
			t.Fatal("selection not bound to record")
		}
		confirmCleanup(t, current, nil)
	})
}

func TestOnceCleanupInvalidatedByRecordChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		pair := askOnceHere(t, onceTestQuestion, true)
		choice := singleCleanup(t)
		changed := func() {
			t.Helper()
			t.Setenv("CODEX_THREAD_ID", testChatID)
			confirmCleanup(t, choice, errOnceCleanup)
			current := singleCleanup(t)
			if choice.Selection == current.Selection {
				t.Fatal("record changed without invalidation")
			}
			choice = current
		}
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		opened := checkOnce(t, "read", pair.read, nil)
		changed()
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		checkOnce(t, "reply", oncePairReply(opened.AnswerCode, onceTestAnswer), nil)
		changed()
		checkOnce(t, "follow", pair.follow(onceSecondQuestion), nil)
		changed()
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		next := checkOnce(t, "next", pair.read, nil)
		changed()
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		checkOnce(t, "reply", oncePairReply(next.AnswerCode, onceSecondAnswer), nil)
		changed()
		checkOnce(t, "result --follow-up", pair.result, nil)
		confirmCleanup(t, choice, nil)
		checkOnce(t, "result", pair.result, errOnceLocal)
		checkOnce(t, "result --follow-up", pair.result, errOnceLocal)
	})
}

func TestOnceCleanupAfterLock(t *testing.T) {
	for _, mode := range []string{"canceled", "session", "time", "removed", "store"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				useHome(t)
				t.Setenv("CODEX_THREAD_ID", testChatID)
				f := askOnceHere(t, onceTestQuestion, false)
				_, path := onceHerePaths(t)
				original := os.Getenv("HOME")
				row := cleanupJSON(t, singleCleanup(t))
				if mode == "time" {
					time.Sleep(5*time.Minute - 3*time.Millisecond)
				}
				req := onceRequest{op: "here", actor: onceActor(), dir: filepath.Dir(path)}
				unlock, err := req.lock(t.Context())
				must(t, err)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				var output bytes.Buffer
				go func() {
					done <- onceCommand(ctx, []string{"forget", "--here", "--approved"}, strings.NewReader(row), &output)
				}()
				synctest.Wait()
				switch mode {
				case "canceled":
					cancel()
				case "session":
					t.Setenv("CODEX_THREAD_ID", resumeThread)
				case "time":
					time.Sleep(3 * time.Millisecond)
				case "removed":
					must(t, os.Remove(path))
				case "store":
					useHome(t)
					t.Setenv("CODEX_THREAD_ID", testChatID)
				}
				unlock()
				if err := <-done; err == nil || output.Len() != 0 {
					t.Fatal("delete accepted after invalidation")
				}
				if mode != "removed" {
					t.Setenv("CODEX_THREAD_ID", testChatID)
					for _, key := range []string{"HOME", "APPDATA", "USERPROFILE", "XDG_CONFIG_HOME"} {
						t.Setenv(key, original)
					}
					checkOnce(t, "result", f.result, nil)
					confirmCleanup(t, singleCleanup(t), nil)
				}
			})
		})
	}
}

func TestOnceCleanupInvalidPreviewAndReceiptFailure(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	f := askOnceHere(t, onceTestQuestion, false)
	row := cleanupJSON(t, singleCleanup(t))
	bad := replyWriter(func(p []byte) (int, error) { return len(p) / 2, io.ErrClosedPipe })
	if err := onceCommand(t.Context(), []string{"cleanup", "--approved"}, stagedTrapReader{}, bad); err != errOnceCleanupOutput {
		t.Fatal("preview failure")
	}
	checkOnce(t, "result", f.result, nil)
	if err := onceCommand(t.Context(), []string{"forget", "--here", "--approved"}, strings.NewReader(row), bad); err != errOnceForgotten {
		t.Fatal("delete receipt failure")
	}
	checkOnce(t, "result", f.result, errOnceLocal)
	checkOnce(t, "forget --here", row, errOnceCleanup)
}

func TestOnceCleanupConcurrentConfirmation(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	f := askOnceHere(t, onceTestQuestion, false)
	body := cleanupJSON(t, singleCleanup(t))
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, err := invokeOnce(t.Context(), "forget --here", body)
			results <- err
		}()
	}
	close(start)
	one, two := <-results, <-results
	if one != nil && two != nil || one == nil && two == nil || one != nil && one != errOnceCleanup || two != nil && two != errOnceCleanup {
		t.Fatal("two confirmations did not commit exactly once", one, two)
	}
	checkOnce(t, "result", f.result, errOnceLocal)
}

func TestOnceCleanupOnlyOwnValidRecord(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	other := askOnceHere(t, onceSecondQuestion, false)
	_, otherPath := onceHerePaths(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	own := askOnceHere(t, onceTestQuestion, false)
	index, path := onceHerePaths(t)
	row := singleCleanup(t)
	var r onceRecord
	var i onceHereIndex
	must(t, exchangeRecord(path, onceRecordLimit, &r))
	must(t, exchangeRecord(index, onceHereIndexLimit, &i))
	must(t, os.WriteFile(index, []byte("{"), 0600))
	cleanupPreview(t, errOnceCleanup)
	confirmCleanup(t, row, errOnceCleanup)
	bad := i
	bad.Items = []onceHereItem{{ID: strings.TrimSuffix(filepath.Base(otherPath), ".json"), CreatedAt: other.expires - patchTTL}}
	bad.Digest = bad.digest()
	must(t, writeJSON(index, bad))
	cleanupPreview(t, errOnceCleanup)
	confirmCleanup(t, row, errOnceCleanup)
	must(t, writeJSON(index, i))
	for _, change := range []func(*onceRecord){
		func(v *onceRecord) { v.KeepHere = false }, func(v *onceRecord) { v.Owner = "" },
		func(v *onceRecord) { v.Answer = onceTestAnswer }, func(v *onceRecord) { v.Question = onceSecondQuestion },
		func(v *onceRecord) { v.Created++ }, func(v *onceRecord) { v.HereDigest = "" },
	} {
		modified := r
		change(&modified)
		must(t, writeJSON(path, modified))
		cleanupPreview(t, errOnceCleanup)
		confirmCleanup(t, row, errOnceCleanup)
	}
	must(t, writeJSON(path, r))
	// A bad index cannot take away the original holder's ability to forget.
	must(t, os.WriteFile(index, []byte("{"), 0600))
	checkOnce(t, "forget", own.result, nil)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	checkOnce(t, "result", other.result, nil)
	confirmCleanup(t, singleCleanup(t), nil)
}

func TestOnceCleanupInputCannotSwitchStores(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	f := askOnceHere(t, onceTestQuestion, false)
	row := cleanupJSON(t, singleCleanup(t))
	first := os.Getenv("HOME")
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	askOnceHere(t, onceTestQuestion, false)
	stream := io.TeeReader(strings.NewReader(row), replyWriter(func(b []byte) (int, error) {
		for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA", "USERPROFILE"} {
			t.Setenv(key, first)
		}
		return len(b), nil
	}))
	var receipt bytes.Buffer
	err := onceCommand(t.Context(), []string{"forget", "--here", "--approved"}, stream, &receipt)
	if err != errOnceCleanup || receipt.Len() != 0 {
		t.Fatal("store changed while reading confirmation")
	}
	checkOnce(t, "result", f.result, nil)
}

func TestOnceCleanupBeforeFlags(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	for _, arg := range []string{"0", "-1", "+1", "01", "1.0", "1e3", "x", " 1", "1 ", "1\x00", "99999999999999999999999", fmt.Sprint(time.Now().Add(time.Hour).UnixMilli())} {
		var out bytes.Buffer
		args := []string{"cleanup", "--before", arg, "--approved"}
		if err := onceCommand(t.Context(), args, stagedTrapReader{}, &out); err != errOnceInput || out.Len() != 0 {
			t.Fatal("accepted invalid cursor")
		}
	}
	for _, raw := range []string{"cleanup --before", "cleanup --before --approved", "cleanup --before 1", "cleanup --approved --before 1", "cleanup --before 1 --before 2 --approved", "cleanup --before 1 x --approved", "forget --here --before 1 --approved", "here --before 1 --approved"} {
		var out bytes.Buffer
		if err := onceCommand(t.Context(), strings.Fields(raw), stagedTrapReader{}, &out); err != errOnceInput || out.Len() != 0 {
			t.Fatal("unexpected cursor flags")
		}
	}
	if _, err := onceDir(false); err == nil {
		t.Fatal("malformed cursor created a store")
	}
}

func TestOnceCleanupPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		var times []int64
		for n := range 18 {
			if n == 8 {
				time.Sleep(25 * time.Hour)
			}
			r := askOnceHere(t, onceTestQuestion, false)
			times = append(times, r.expires-patchTTL)
			// Equal timestamps at the end of page one and start of page two.
			if n == 9 || n == 10 {
				askOnceHere(t, onceSecondQuestion, false)
			}
			time.Sleep(time.Millisecond)
		}
		// Keep valid pointers but scramble their order, including equal times.
		path, _ := onceHerePaths(t)
		var index onceHereIndex
		must(t, exchangeRecord(path, onceHereIndexLimit, &index))
		index.Items[0], index.Items[10] = index.Items[10], index.Items[0]
		index.Items[1], index.Items[12] = index.Items[12], index.Items[1]
		index.Digest = index.digest()
		must(t, writeJSON(path, index))
		pos, before := 17, int64(0)
		for _, size := range []int{8, 8, 2} {
			page := cleanupPage(t, before, nil)
			if len(page.Choices) != size {
				t.Fatal("wrong page length")
			}
			for _, row := range page.Choices {
				ambiguous := pos == 9 || pos == 10
				if row.CreatedAt != times[pos] || row.Expired != (pos < 8) || row.Ambiguous != ambiguous || (row.Selection == "") != ambiguous {
					t.Fatal("out of order or unsafe choice", pos)
				}
				pos--
			}
			before = page.NextBefore
			if (before == 0) != (pos < 0) {
				t.Fatal("early stop or trailing cursor")
			}
		}
		if page := cleanupPage(t, times[0], nil); len(page.Choices) != 0 || page.NextBefore != 0 {
			t.Fatal("out-of-range data")
		}
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		if page := cleanupPage(t, times[10], nil); len(page.Choices) != 0 || page.NextBefore != 0 {
			t.Fatal("cross-chat data")
		}
		t.Setenv("CODEX_THREAD_ID", "")
		cleanupPage(t, times[10], errOnceHereChat)
	})
}

func TestOnceCleanupCursorSurvivesBoundaryRemoval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		var oldest oncePairFixture
		for n := range 9 {
			f := askOnceHere(t, onceTestQuestion, false)
			if n == 0 {
				oldest = f
			}
			if n == 7 {
				if page := cleanupPage(t, 0, nil); len(page.Choices) != 8 || page.NextBefore != 0 {
					t.Fatal("exactly eight must not require another request")
				}
			}
			time.Sleep(time.Millisecond)
		}
		first := cleanupPage(t, 0, nil)
		if first.NextBefore == 0 {
			t.Fatal("no next page")
		}
		confirmCleanup(t, first.Choices[7], nil)
		replacement := askOnceHere(t, onceSecondQuestion, false)
		last := cleanupPage(t, first.NextBefore, nil)
		if len(last.Choices) != 1 || last.NextBefore != 0 || last.Choices[0].CreatedAt != oldest.expires-patchTTL {
			t.Fatal("cursor skipped or repeated a question")
		}
		confirmCleanup(t, last.Choices[0], nil)
		checkOnce(t, "result", oldest.result, errOnceLocal)
		checkOnce(t, "result", replacement.result, nil)
	})
}
