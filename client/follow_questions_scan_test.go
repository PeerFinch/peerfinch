package main

import (
	"errors"
	"testing"
)

func TestFollowQuestionsConcurrentPublication(t *testing.T) {
	a, b := localReviewers(t)
	followPost(t, a, b, 100, 110, "")
	writer, err := openProfile(a.path)
	must(t, err)
	// Publish the first question through another profile handle during
	// the inbox scan. A snapshot that sees the send must see its marker.
	var id string
	ctx := &groupScanContext{Context: t.Context(), change: func() {
		id = askWithWait(t, writer, b, "").Message.ID
	}}
	v, err := a.followUp(ctx, followInput{Questions: true})
	must(t, err)
	if id == "" || len(v.Deliveries) != 1 || v.Deliveries[0].ID != id || len(v.Questions) != 1 ||
		v.Questions[0].SentID != id || v.Questions[0].State != "queued" {
		t.Fatal("inconsistent delivery and question snapshots")
	}
}

func TestFollowQuestionsVerifyOnlyRelevantEarlyReplies(t *testing.T) {
	a, b := localReviewers(t)
	old := savedAsked(t, a, b, 199)
	current := savedAsked(t, a, b, 200)
	reply := followPost(t, a, b, 210, 100, current)
	archived := followPost(t, a, b, 199, 100, old, func(e *Entry) {
		e.Message.Files = []Attachment{{Name: "earlier.txt", Bytes: []byte("original")}}
	})
	// An unreadable older file must not break a later question's lookup.
	path := a.file("inbox", archived)
	var e Entry
	must(t, readJSON(path, &e))
	e.Message.Files[0].Bytes = []byte("changed")
	must(t, writeJSON(path, e))

	v, err := a.followUp(t.Context(), followInput{Since: 200, Questions: true})
	must(t, err)
	if len(v.Questions) != 1 || v.Questions[0].SentID != current || v.Questions[0].LastReply != reply || v.Totals.Received != 0 {
		t.Fatal("lost a relevant answer after clock correction")
	}
	if _, err := a.followUp(t.Context(), followInput{Since: 199, Questions: true}); !errors.Is(err, errFollowData) {
		t.Fatal("failed to verify the older attachment when its question was in scope", err)
	}
}
