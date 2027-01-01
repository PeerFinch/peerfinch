//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const twoThirdChat = "acbd0000-aabb-2222-3333-123456789abc"

type twoFixture struct {
	b, c, owner string
	expires     int64
}

func newTwoFixture(t *testing.T) twoFixture {
	t.Helper()
	t.Setenv("CODEX_THREAD_ID", testChatID)
	r := checkOnce(t, "ask --lang zh --two", `{"text":"`+onceTestQuestion+`"}`, nil)
	return inspectTwoReceipt(t, r)
}

func inspectTwoReceipt(t *testing.T, r onceResult) twoFixture {
	t.Helper()
	if r.Invitation != "" || r.Invitations == nil || r.Opinions != nil || !validPatchCode(r.ResultCode, "PFOT-") || r.State != "waiting" {
		t.Fatal("invalid one-question two-opinion receipt")
	}
	invite := func(v string) string {
		codes := regexp.MustCompile(`PFOV-[0-9a-f]{32}-[0-9a-f]{32}`).FindAllString(v, -1)
		if len(codes) != 1 || strings.Contains(v, r.ResultCode) || strings.Contains(v, onceTestQuestion) || strings.ContainsAny(v, "\r\n") {
			t.Fatal("a private invitation must contain only its own code")
		}
		return `{"review_code":"` + codes[0] + `"}`
	}
	b, c := invite(r.Invitations.B), invite(r.Invitations.C)
	if b == c {
		t.Fatal("one code issued twice")
	}
	return twoFixture{b, c, `{"result_code":"` + r.ResultCode + `"}`, r.ExpiresAt}
}

func TestOnceTwoIsolatedClaims(t *testing.T) {
	useHome(t)
	f := newTwoFixture(t)
	g := newTwoFixture(t)
	checkOnce(t, "read", f.b, errOnceLocal)
	checkOnce(t, "next", f.b, errOnceReviewCode)
	checkOnce(t, "result --follow-up", f.owner, errOnceResultCode)
	checkOnce(t, "follow", (oncePairFixture{result: f.owner}).follow("more"), errOnceResultCode)
	t.Setenv("CODEX_THREAD_ID", "")
	checkOnce(t, "read", f.b, errOnceTwoChat)
	checkOnce(t, "result", f.owner, errOnceTwoChat)
	t.Setenv("CODEX_THREAD_ID", twoThirdChat)
	checkOnce(t, "result", f.owner, errOnceLocal)
	checkOnce(t, "forget", f.owner, errOnceLocal)
	c := checkOnce(t, "read", f.c, nil)
	// Knowing the other invitation or reconstructing an answer code cannot
	// replace a read by a separate host session.
	q := onceRequest{op: "read"}
	must(t, q.parse(strings.NewReader(f.b)))
	checkOnce(t, "reply", oncePairReply(q.slotCode, "bad"), errOnceLocal)
	checkOnce(t, "reply", oncePairReply(q.answer, "bad"), errOnceLocal)
	checkOnce(t, "read", f.b, errOnceLocal)
	if checkOnce(t, "read", f.c, nil) != c {
		t.Fatal("read cannot resume")
	}
	checkOnce(t, "reply", oncePairReply(c.AnswerCode, "password: secret"), errOnceText)
	if saved := checkOnce(t, "reply", oncePairReply(c.AnswerCode, onceTestAnswer), nil); saved != (onceResult{State: "answered", Slot: "C"}) || c.Slot != "C" {
		t.Fatal("C needs its own label, without the other opinion")
	}
	checkOnce(t, "reply", oncePairReply(c.AnswerCode, "changed"), errOnceDone)
	t.Setenv("CODEX_THREAD_ID", strings.ToUpper(twoThirdChat))
	checkOnce(t, "read", f.b, errOnceLocal)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	pending := checkOnce(t, "result", f.owner, nil)
	if pending.State != "partial" || pending.Question != "" || pending.Opinions == nil || *pending.Opinions != (onceTwoOpinions{
		B: onceOpinion{State: "waiting"}, C: onceOpinion{"answered", onceTestAnswer}, Answered: 1}) {
		t.Fatal("late B counted as answered")
	}
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	checkOnce(t, "read", f.c, errOnceLocal)
	b := checkOnce(t, "read", f.b, nil)
	if b != (onceResult{Text: onceTestQuestion, State: "question", ExpiresAt: f.expires, AnswerCode: q.slotCode, Slot: "B"}) || b.AnswerCode == c.AnswerCode {
		t.Fatal("reviewer saw another slot")
	}
	checkOnce(t, "reply", oncePairReply(c.AnswerCode, "changed"), errOnceLocal)
	if saved := checkOnce(t, "reply", oncePairReply(b.AnswerCode, onceTestAnswer), nil); saved != (onceResult{State: "answered", Slot: "B"}) {
		t.Fatal("B needs its own label, without the other opinion")
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	complete := checkOnce(t, "result --with-question", f.owner, nil)
	if complete.Slot != "" || complete.Question != onceTestQuestion || complete.State != "answered" || complete.Text != "" || complete.Opinions == nil ||
		*complete.Opinions != (onceTwoOpinions{onceOpinion{"answered", onceTestAnswer}, onceOpinion{"answered", onceTestAnswer}, 2, true}) {
		t.Fatal("same text lost provenance")
	}
	if other := checkOnce(t, "result", g.owner, nil); other.State != "waiting" || other.Opinions.Answered != 0 {
		t.Fatal("unrelated same-text question was merged")
	}
}

func TestOnceTwoApprovalStorageAndFailures(t *testing.T) {
	useHome(t)
	for _, cmd := range []string{
		"ask --lang en --two", "ask --two --lang en --approved", "ask --lang en --two --follow-up --approved",
		"ask --lang en --two --keep-here --keep-here --approved", "ask --lang en --keep-here --two --approved",
		"ask --lang en --follow-up --two --approved", "result --two --approved",
	} {
		if err := onceCommand(t.Context(), strings.Fields(cmd), stagedTrapReader{}, io.Discard); err != errOnceInput {
			t.Fatal("bad options read input")
		}
	}
	checkOnce(t, "ask --lang en --two", `{"text":"ok"}`, errOnceTwoChat)
	if _, err := onceDir(false); err == nil {
		t.Fatal("created a store without a chat")
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	broken := replyWriter(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
	if onceCommand(t.Context(), strings.Fields("ask --lang en --two --approved"), strings.NewReader(`{"text":"ok"}`), broken) != errOnceRemoved {
		t.Fatal("lost invitation should remove the unclaimed record")
	}
	f := newTwoFixture(t)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	first := checkOnce(t, "read", f.b, nil)
	if onceCommand(t.Context(), strings.Fields("reply --approved"), strings.NewReader(oncePairReply(first.AnswerCode, onceTestAnswer)), broken) != errOnceReplied {
		t.Fatal("lost answer receipt")
	}
	checkOnce(t, "reply", oncePairReply(first.AnswerCode, "replace"), errOnceDone)
	dir, err := onceDir(false)
	must(t, err)
	files, err := os.ReadDir(dir)
	must(t, err)
	if len(files) != 2 || files[0].Name() != ".lock" {
		t.Fatal("unexpected index or orphan")
	}
	q := onceRequest{op: "result", dir: dir}
	must(t, q.parse(strings.NewReader(f.owner)))
	raw, err := os.ReadFile(q.recordPath())
	must(t, err)
	for _, v := range []string{"PFOT-", "PFOV-", "PFOX-", testChatID, resumeThread} {
		if strings.Contains(string(raw), v) {
			t.Fatal("stored a raw code or chat ID")
		}
	}
	var r onceRecord
	must(t, json.Unmarshal(raw, &r))
	for _, alter := range []func(*onceRecord){
		func(r *onceRecord) { r.ReviewerC = r.Reviewer },
		func(r *onceRecord) { r.ReviewerC = r.Owner },
		func(r *onceRecord) { r.ReviewerC = patchUnbound },
		func(r *onceRecord) { r.ClaimC = r.ClaimB },
		func(r *onceRecord) { r.AnswerC = "no read" },
		func(r *onceRecord) { r.Pair = true },
		func(r *onceRecord) { r.Owner = patchUnbound },
	} {
		bad := r
		alter(&bad)
		bad.seal(q.answer)
		if bad.valid(q.answer, time.Now().UnixMilli()) {
			t.Fatal("invalid two-opinion record accepted")
		}
	}
}

func TestOnceTwoTimeoutAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		f := newTwoFixture(t)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		b := checkOnce(t, "read", f.b, nil)
		checkOnce(t, "reply", oncePairReply(b.AnswerCode, onceTestAnswer), nil)
		t.Setenv("CODEX_THREAD_ID", twoThirdChat)
		c := checkOnce(t, "read", f.c, nil)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		before := time.Now()
		partial := checkOnce(t, "result --wait 2", f.owner, nil)
		if time.Since(before) < 2*time.Second || partial.State != "partial" || partial.Opinions.C.State != "opened" {
			t.Fatal("wait completed before both replies or forgot the opened slot")
		}
		time.Sleep(time.Until(time.UnixMilli(f.expires).Add(-100 * time.Millisecond)))
		checkOnce(t, "result --wait 1", f.owner, errOnceLocal)
		t.Setenv("CODEX_THREAD_ID", twoThirdChat)
		checkOnce(t, "reply", oncePairReply(c.AnswerCode, onceSecondAnswer), errOnceLocal)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		checkOnce(t, "result --with-question", f.owner, errOnceLocal)
		checkOnce(t, "forget", f.owner, nil)
		checkOnce(t, "result", f.owner, errOnceLocal)
	})
}
func savedTwo(t *testing.T) twoFixture {
	t.Helper()
	t.Setenv("CODEX_THREAD_ID", testChatID)
	r := checkOnce(t, "ask --lang zh --two --keep-here", `{"text":"`+onceTestQuestion+`"}`, nil)
	if r.Invitations == nil || !strings.Contains(r.Invitations.B, "24") || !strings.Contains(r.Invitations.C, "24") {
		t.Fatal("the lookup needs to be visible to both readers")
	}
	return inspectTwoReceipt(t, r)
}

func twoCleanupPreview(t *testing.T, flags string) onceCleanupPreview {
	t.Helper()
	var out bytes.Buffer
	must(t, onceCommand(t.Context(), strings.Fields("cleanup --two "+flags+" --approved"), stagedTrapReader{}, &out))
	var v onceCleanupPreview
	must(t, json.Unmarshal(out.Bytes(), &v))
	if v.State != "cleanup" || len(v.Choices) == 0 || strings.Contains(out.String(), "PFO") || strings.Contains(out.String(), onceTestQuestion) {
		t.Fatal("expected metadata only")
	}
	return v
}

func TestOnceTwoHereOptIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		for _, args := range []string{"ask --lang zh --two --keep-here", "here --two", "forget --here --two", "cleanup --two", "here --two --follow-up --approved", "here --follow-up --two --approved", "forget --two --approved", "cleanup --two --two --approved", "ask --lang en --keep-here --two --approved"} {
			if err := onceCommand(t.Context(), strings.Fields(args), stagedTrapReader{}, io.Discard); err != errOnceInput {
				t.Fatal("invalid request", args, err)
			}
		}
		input := `{"keyword":"` + onceTestQuestion + `"}`
		unlisted := newTwoFixture(t)
		checkOnceHere(t, "--two", input, errOnceHere)
		ordinary := askOnceHere(t, onceTestQuestion, false)
		f := savedTwo(t)
		saved := checkOnceHere(t, "--two", input, nil)
		if saved.Round != 0 || saved.Opinions == nil || saved.Opinions.Answered != 0 || saved.State != "waiting" || saved.Text != "" || saved.Question != "" {
			t.Fatal("wrong initial state")
		}
		preview := twoCleanupPreview(t, "")
		if len(preview.Choices) != 1 || preview.Choices[0].Expired || preview.Choices[0].Ambiguous || preview.Choices[0].Selection == "" {
			t.Fatal("unrelated question in preview")
		}
		old := cleanupJSON(t, preview.Choices[0])
		checkOnce(t, "forget --here", old, errOnceCleanup)
		t.Setenv("CODEX_THREAD_ID", twoThirdChat)
		c := checkOnce(t, "read", f.c, nil)
		checkOnceHere(t, "--two", input, errOnceHere)
		checkOnce(t, "reply", oncePairReply(c.AnswerCode, onceTestAnswer), nil)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		checkOnce(t, "forget --here --two", old, errOnceCleanup)
		got := checkOnceHere(t, "--two --with-question", input, nil)
		direct := checkOnce(t, "result --with-question", f.owner, nil)
		if got.State != "partial" || got.Question != onceTestQuestion || got.Opinions == nil || got.Opinions.Answered != 1 || got.Opinions.C.Text != onceTestAnswer || *got.Opinions != *direct.Opinions {
			t.Fatal("did not restore the late second slot")
		}
		if normal := checkOnceHere(t, "", input, nil); normal.State != "waiting" || normal.Opinions != nil {
			t.Fatal("ordinary question crossed to dual lookup")
		}
		time.Sleep(23 * time.Hour)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		b := checkOnce(t, "read", f.b, nil)
		checkOnce(t, "reply", oncePairReply(b.AnswerCode, onceTestAnswer), nil)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		both := checkOnceHere(t, "--two", input, nil)
		if both.State != "answered" || both.Opinions == nil || !both.Opinions.SameText || both.Opinions.Answered != 2 || both.Question != "" || both.CreatedAt != saved.CreatedAt {
			t.Fatal("lost second answer or duplicated the clock")
		}
		time.Sleep(time.Hour)
		checkOnceHere(t, "--two", input, errOnceHere)
		last := twoCleanupPreview(t, "")
		if !last.Choices[0].Expired {
			t.Fatal("owner cannot see expiry")
		}
		checkOnce(t, "forget --here --two", cleanupJSON(t, last.Choices[0]), nil)
		checkOnce(t, "forget", f.owner, errOnceLocal)
		checkOnce(t, "forget", ordinary.result, nil)
		checkOnce(t, "forget", unlisted.owner, nil)
	})
}

func TestOnceTwoHereSameQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		input := `{"keyword":"` + onceTestQuestion + `"}`
		first := savedTwo(t)
		time.Sleep(time.Millisecond)
		second := savedTwo(t)
		options := checkOnceHere(t, "--two", input, nil)
		if options.State != "ambiguous" || options.Opinions != nil || len(options.Choices) != 2 {
			t.Fatal("guessed between identical questions")
		}
		at := options.Choices[0].CreatedAt
		body, err := json.Marshal(onceHereQuery{Keyword: onceTestQuestion, CreatedAt: at})
		must(t, err)
		saved := checkOnceHere(t, "--two", string(body), nil)
		if saved.CreatedAt != second.expires-patchTTL || saved.State != "waiting" {
			t.Fatal("wrong reply restored")
		}
		third := savedTwo(t)
		if got := checkOnceHere(t, "--two", string(body), nil); got.State != "ambiguous" || got.Opinions != nil {
			t.Fatal("two questions shared a timestamp")
		}
		checkOnce(t, "forget", second.owner, nil)
		checkOnce(t, "forget", third.owner, nil)
		if got := checkOnceHere(t, "--two", input, nil); got.CreatedAt != first.expires-patchTTL {
			t.Fatal("deleted another question")
		}
		checkOnce(t, "forget", first.owner, nil)
		checkOnceHere(t, "--two", input, errOnceHere)
	})
}
