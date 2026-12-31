package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func askWithWait(t *testing.T, a, b *Profile, after string) Entry {
	t.Helper()
	in := SendInput{To: "@" + b.self.Name, Text: "NO_EXPORT what should we test", WaitForReply: 1, FollowUpTo: messageRef(after)}
	raw, err := json.Marshal(in)
	must(t, err)
	e, err := a.queueSend(t.Context(), in, raw, false)
	must(t, err)
	return e
}

func TestFollowQuestionsFromAnotherDay(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	ctx := t.Context()
	q := askWithWait(t, a, b, "")
	waiting := runFollow(t, a, "--questions")
	if len(waiting.Questions) != 1 || waiting.Questions[0].State != "queued" || waiting.Totals.NoLinkedReply != 0 {
		t.Fatal("unsent question should not count as delivered", waiting)
	}
	deliver(t, f.x)
	// A question mark and identical words aren't enough. No requested wait.
	_, err := a.queue(b.self.Name, q.Message.Text+"?", nil)
	must(t, err)
	deliver(t, f.x)
	if got := runFollow(t, a); len(got.Questions) != 0 || got.Totals.Questions != 0 ||
		got.Totals.NoLinkedReply != 0 || strings.Contains(got.Source, "The questions list") {
		t.Fatal("question lookup should be opt-in")
	}
	// An unrelated note with the same text and another peer's direct link
	// must not complete this question.
	_, err = b.queue(a.self.Name, q.Message.Text, nil)
	must(t, err)
	deliver(t, f.y)
	c := newOwned(t, "third")
	followPost(t, a, c, 10, 11, q.Message.ID)
	other := runFollow(t, a, "--questions", "--group-names")
	if other.Totals.Questions != 1 || other.Totals.NoLinkedReply != 1 || other.Questions[0].LinkedReplies != 0 {
		t.Fatal("misattributed separate reply", other)
	}
	answer, err := b.queueDirect(ctx, a.self.Name, "", "NO_EXPORT linked", nil, q.Message.ID)
	must(t, err)
	if got := runFollow(t, a, "--questions"); got.Totals.NoLinkedReply != 1 {
		t.Fatal("read mail still waiting on another profile")
	}
	deliver(t, f.y)
	child := askWithWait(t, a, b, answer.Message.ID)
	deliver(t, f.x)
	fresh, err := namedProfile(a.self.Name)
	must(t, err)
	observed := runFollow(t, fresh, "@"+b.self.Name, "--questions")
	table := map[string]followWaitedQuestion{}
	for _, r := range observed.Questions {
		table[r.SentID] = r
	}
	if observed.Totals.Questions != 2 || observed.Totals.QuestionsWithReply != 1 || observed.Totals.NoLinkedReply != 1 ||
		table[q.Message.ID].LastReply != answer.Message.ID || table[q.Message.ID].LastReplyAt <= 0 ||
		table[child.Message.ID].State != "delivered" || table[child.Message.ID].LinkedReplies != 0 ||
		observed.Totals.LinkedReplies != 1 || observed.Totals.Sent != 3 {
		t.Fatal("lost a round or counted a reply twice", observed)
	}
	if got := runFollow(t, b, "--questions"); got.Totals.Questions != 0 {
		t.Fatal("question index reached remote profile")
	}
	if _, err := os.Stat(filepath.Join(b.path, questionFolder)); !os.IsNotExist(err) {
		t.Fatal("created remote index")
	}
	session, err := probeClient(ctx, fresh)
	must(t, err)
	defer session.Close()
	var tool followResult
	must(t, invoke(ctx, session, "follow_up", map[string]any{"peer": "@" + b.self.Name, "questions": true}, &tool))
	if !reflect.DeepEqual(observed, tool) {
		t.Fatal("tool and CLI disagree", tool, observed)
	}
	for _, args := range []map[string]any{{"questions": nil}, {"questions": "true"}, {"questions": 1}, {"Questions": true}} {
		if invoke(ctx, session, "follow_up", args, new(followResult)) == nil {
			t.Fatal("accepted malformed query", args)
		}
	}
	var out bytes.Buffer
	if err := a.followCommand(ctx, []string{"--questions", "--questions"}, &out); !errors.Is(err, errFollowUse) || out.Len() > 0 {
		t.Fatal("accepted duplicate option")
	}
}

func savedAsked(t *testing.T, a, b *Profile, stamp int64) string {
	t.Helper()
	id := followPost(t, a, b, stamp, 0, "")
	e, ok := a.verifiedMail("sent", id)
	if !ok {
		t.Fatal("invalid fixture")
	}
	_, err := a.recordQuestion(e)
	must(t, err)
	return id
}

func TestFollowQuestionsClockAndAttachment(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "a"), newOwned(t, "b")
	old := savedAsked(t, a, b, 199)
	q := savedAsked(t, a, b, 200)
	// Its local arrival appears earlier than the saved send after a clock
	// correction. Do not label the question unanswered, or count old mail
	// as a recent arrival.
	r := followPost(t, a, b, 500, 100, q)
	followPost(t, a, b, 500, 210, old)
	one := runFollow(t, a, "--since", "200", "--questions")
	if len(one.Questions) != 1 || one.Questions[0].LastReply != r || one.Questions[0].LastReplyAt != 100 ||
		one.Totals.NoLinkedReply != 0 || one.Totals.Received != 1 || one.Totals.RepliedSends != 1 || one.RepliedSends[0].SentID != old {
		t.Fatal("lost a historical link or changed window counts", one)
	}
	file := followPost(t, a, b, 301, 211, q, func(e *Entry) { e.Message.Files = []Attachment{{Name: "NO_EXPORT.pdf", Bytes: []byte("NO_EXPORT")}} })
	two := runFollow(t, a, "--questions", "--since", "200")
	if two.Questions[0].LastReply != file || two.Questions[0].LinkedReplies != 2 || two.Totals.QuestionsWithReply != 1 || two.Totals.Deliveries != 1 || two.Totals.LinkedReplies != 1 {
		t.Fatal("file shouldn't be a second text answer", two)
	}
}
func TestFollowQuestionsPagingAndChange(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "a"), newOwned(t, "b")
	var ids []string
	for i := 0; i < 2*followPageSize+1; i++ {
		ids = append(ids, savedAsked(t, a, b, 100))
	}
	slices.Sort(ids)
	first := runFollow(t, a, "--questions")
	var actual []string
	for page := first; ; page = runFollow(t, a, "--questions", "--after", page.NextAfter) {
		if page.Totals != first.Totals || page.Totals.NoLinkedReply != len(ids) || len(page.Questions) > followPageSize {
			t.Fatal("page totals", page)
		}
		for _, q := range page.Questions {
			actual = append(actual, q.SentID)
		}
		if page.NextAfter == "" {
			break
		}
	}
	if !slices.Equal(ids, actual) || first.NextAfter == "" {
		t.Fatal("overlap or gap", actual)
	}
	cursor := messageRef(first.NextAfter)
	check := func(f followInput) {
		if _, err := a.followUp(t.Context(), f); !errors.Is(err, errFollowCursor) {
			t.Fatal("stale cursor", err)
		}
	}
	check(followInput{After: cursor})
	followPost(t, a, b, 101, 102, ids[0])
	check(followInput{Questions: true, After: cursor})
}

func TestFollowQuestionsMissingOrChangedIndex(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "a"), newOwned(t, "b")
	if got := runFollow(t, a, "--questions"); got.Totals.Questions != 0 {
		t.Fatal("inferred questions")
	}
	dir := filepath.Join(a.path, questionFolder)
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("query wrote index")
	}
	id := savedAsked(t, a, b, 100)
	// A receipt update from an older client need not know about the index.
	e, ok := a.verifiedMail("sent", id)
	if !ok {
		t.Fatal("invalid fixture")
	}
	e.Route = "direct"
	must(t, writeJSON(a.file("sent", id), e))
	if got := runFollow(t, a, "--questions"); got.Totals.Questions != 1 {
		t.Fatal("receipt update erased question")
	}
	e.Message.Text += " changed"
	storePageEntry(t, a, "sent", e)
	if _, err := a.followUp(t.Context(), followInput{Questions: true}); !errors.Is(err, errFollowData) {
		t.Fatal("accepted a changed question", err)
	}
	if got := runFollow(t, a); got.Totals.Sent != 1 {
		t.Fatal("optional metadata broke a normal read")
	}
}
