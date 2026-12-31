package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"
)

// Only saved local records and an isolated chat. No sender, receiver or host.
func savedWaitingQuestion(t *testing.T, state string, age time.Duration) (*Profile, *Profile, string, int64) {
	t.Helper()
	target := identityChat(t)
	a := newOwned(t, "writer")
	b, err := initProfile(t.TempDir(), "reviewer")
	must(t, err)
	must(t, a.add(b.card()))
	must(t, target.saveIdentity(a))
	stamp := time.Now().Add(-age).UnixMilli()
	id := followPost(t, a, b, stamp, 0, "", func(e *Entry) {
		e.State = state
		if state != "awaiting_receipt" {
			e.Route = ""
			e.Replies = false
		}
	})
	e, ok := a.verifiedMail("sent", id)
	if !ok {
		t.Fatal("invalid saved question")
	}
	_, err = a.recordQuestion(e)
	must(t, err)
	q := Pending{id, b.self.Name, e.Digest, "out", stamp}
	must(t, writeJSON(a.file("outbox", id), q))
	if state == "awaiting_owner" {
		must(t, a.policy(b.self.Name, Send))
		must(t, writeJSON(a.file("pending", id), q))
	}
	return a, b, id, stamp
}

// An unbound chat cannot read the previous agent until the owner confirms it.
func reopenQuestionChat(t *testing.T, a *Profile) *Profile {
	t.Helper()
	t.Setenv("CLAUDE_CODE_SESSION_ID", "22334455-1234-5678-9012-34567890abcd")
	if _, err := a.followUp(t.Context(), followInput{Questions: true}); !errors.Is(err, errFollowIdentity) {
		t.Fatal("unbound chat read saved work", err)
	}
	must(t, selectAgent(t.Context(), []string{"as", a.self.Name, "remember"}, nil, io.Discard))
	if fields := currentFields(t); fields["name"] != a.self.Name || fields["endpoint_running"] != false || fields["alerts_active"] != false {
		t.Fatal("wrong identity or receiver", fields)
	}
	p, err := namedProfile(a.self.Name)
	must(t, err)
	return p
}

func TestDirectRestartLateReplyAfterStoppingRetries(t *testing.T) {
	for _, state := range []string{"cancelled", "interrupted"} {
		t.Run(state, func(t *testing.T) {
			a, b, id, stamp := savedWaitingQuestion(t, "awaiting_receipt", 25*time.Hour)
			// The original receipt was lost. Stopping retries cannot retract a copy
			// already at the recipient. The answer arrives after the interruption.
			if state == "cancelled" {
				must(t, a.cancel(id))
			} else {
				must(t, os.Remove(a.file("outbox", id)))
			}
			reply := followPost(t, a, b, stamp+1, stamp+2, id)
			file := followPost(t, a, b, stamp+3, stamp+4, id, func(e *Entry) {
				e.Message.Files = []Attachment{{Name: "NO_EXPORT.txt", Bytes: []byte("NO_EXPORT")}}
			})
			fresh := reopenQuestionChat(t, a)
			before := taskHistoryDisk(t, fresh)
			got := runFollow(t, fresh, "--questions")
			client, err := probeClient(t.Context(), fresh)
			must(t, err)
			defer client.Close()
			var tool followResult
			must(t, invoke(t.Context(), client, "follow_up", map[string]any{"questions": true}, &tool))
			if !reflect.DeepEqual(got, tool) {
				t.Fatal("CLI and MCP disagree")
			}
			if got.Totals.Questions != 1 || got.Totals.QuestionsWithReply != 1 || got.Totals.NoLinkedReply != 0 ||
				got.Totals.Stopped != 1 || got.Totals.Sent != 0 || got.Totals.Unconfirmed != 0 ||
				got.Questions[0].State != state || got.Questions[0].SentID != id || got.Questions[0].LinkedReplies != 2 || got.Questions[0].LastReply != file {
				t.Fatal("lost an answer or changed the original delivery", got)
			}
			late := runFollow(t, fresh, "@reviewer", "--since", strconv.FormatInt(stamp+1, 10), "--questions")
			for _, page := range []followResult{got, late} {
				if page.Totals.Received != 2 || page.Totals.RepliedSends != 1 || page.Totals.LinkedReplies != 1 ||
					page.RepliedSends[0].SentID != id || page.RepliedSends[0].LastReply != reply || page.RepliedSends[0].Earlier != (page.Since != 0) {
					t.Fatal("a narrower date range changed the linked text replies", page)
				}
			}
			if late.Totals.Questions != 0 || late.Totals.Stopped != 0 {
				t.Fatal("older send counted again")
			}
			exact, err := fresh.repliesPage(t.Context(), b.self.Name, id, "")
			must(t, err)
			if len(exact.Messages) != 2 || exact.ParentDelivery == nil || exact.ParentDelivery.State != state || exact.ParentDelivery.PendingDelivery != nil ||
				!reflect.DeepEqual(before, taskHistoryDisk(t, fresh)) {
				t.Fatal("reading replies changed the queue or the original status")
			}
		})
	}
}

func TestDirectRestartNoAnswerToUnsentQuestion(t *testing.T) {
	for _, state := range []string{"queued", "awaiting_owner", "awaiting_peer"} {
		t.Run(state, func(t *testing.T) {
			a, b, id, stamp := savedWaitingQuestion(t, state, 25*time.Hour)
			followPost(t, a, b, stamp+1, stamp+2, id)
			check := func() {
				v := runFollow(t, a, "--questions")
				if v.Totals.Questions != 1 || v.Totals.QuestionsWithReply != 0 || v.Totals.RepliedSends != 0 || v.Questions[0].LinkedReplies != 0 || v.Questions[0].LastReply != "" {
					t.Fatal("attached a reply to an unsent question", v)
				}
			}
			check()
			must(t, a.cancel(id))
			check()
		})
	}
}

func TestDirectRestartLateReplyContactScope(t *testing.T) {
	a, b, id, stamp := savedWaitingQuestion(t, "awaiting_receipt", 25*time.Hour)
	must(t, a.cancel(id))
	other := newOwned(t, "another")
	followPost(t, a, other, stamp+1, stamp+2, id)
	followPost(t, a, b, stamp+1, stamp+2, id, func(e *Entry) { e.PeerFingerprint = hash(other.card().Key) })
	if v := runFollow(t, a, "--questions"); v.Totals.QuestionsWithReply != 0 || v.Totals.RepliedSends != 0 {
		t.Fatal("cross-contact link")
	}
	followPost(t, a, b, stamp+1, stamp+2, id)
	if v := runFollow(t, a, "--questions"); v.Totals.QuestionsWithReply != 1 || v.Totals.RepliedSends != 1 {
		t.Fatal("missing verified link")
	}
	must(t, a.policy(b.self.Name, Blocked))
	hidden := func() {
		v := runFollow(t, a, "--questions")
		if v.Totals.Questions != 0 || v.Totals.RepliedSends != 0 || v.Totals.Stopped != 0 {
			t.Fatal("previous identity's activity returned", v)
		}
		if _, err := a.repliesPage(t.Context(), b.self.Name, id, ""); err == nil {
			t.Fatal("read an unavailable contact's replies")
		}
	}
	hidden()
	must(t, os.Remove(a.file("contacts", b.self.Name)))
	hidden()
	replacement, err := initProfile(t.TempDir(), b.self.Name)
	must(t, err)
	must(t, a.add(replacement.card()))
	followPost(t, a, replacement, stamp+1, stamp+2, id)
	hidden()
}

func TestDirectRestartApprovalAcrossReads(t *testing.T) {
	for _, tc := range []struct {
		age     time.Duration
		state   string
		expired bool
	}{{23 * time.Hour, "awaiting_owner", false}, {25 * time.Hour, "expired", true}} {
		t.Run(tc.state, func(t *testing.T) {
			a, _, id, _ := savedWaitingQuestion(t, "awaiting_owner", tc.age)
			fresh := reopenQuestionChat(t, a)
			before := taskHistoryDisk(t, fresh)
			got := runFollow(t, fresh, "--questions")
			if got.Totals.Questions != 1 || got.Questions[0].State != tc.state || got.Totals.Deliveries != 1 ||
				got.Deliveries[0].State != tc.state || (got.Deliveries[0].Next == "review_approval") == tc.expired {
				t.Fatal("wrong approval guidance", got)
			}
			found := runFind(t, fresh, map[string]any{"text": "sent", "terms": []string{"identical"}})
			if len(found.Messages) != 1 || found.Messages[0].State != tc.state {
				t.Fatal("wrong search status", found)
			}
			pending, err := pendingRows(fresh, time.Now())
			must(t, err)
			if len(pending) != 1 || pending[0].Expired != tc.expired || pending[0].Closed != tc.expired || pending[0].Review == nil || pending[0].Review.State != tc.state {
				t.Fatal("wrong pending status", pending)
			}
			client, err := probeClient(t.Context(), fresh)
			must(t, err)
			defer client.Close()
			for _, query := range []struct {
				args   []string
				filter Filter
			}{
				{[]string{id}, Filter{SentID: messageRef(id)}},
				{[]string{"--thread", id}, Filter{Thread: messageRef(id)}},
				{[]string{"--sent"}, Filter{Sent: true}},
				{[]string{"--outgoing"}, Filter{Outgoing: true}},
				{[]string{"--replies-to", id}, Filter{RepliesTo: messageRef(id)}},
			} {
				query.filter.Peer = "@reviewer"
				var out bytes.Buffer
				must(t, selectAgent(t.Context(), append([]string{"as", fresh.self.Name, "history", query.filter.Peer}, query.args...), nil, &out))
				var cli, tool History
				must(t, json.Unmarshal(out.Bytes(), &cli))
				must(t, invoke(t.Context(), client, "history", query.filter, &tool))
				if !reflect.DeepEqual(cli, tool) {
					t.Fatal("CLI and MCP disagree", query.args)
				}
				if query.filter.RepliesTo != "" {
					if len(cli.Messages) != 0 || cli.ParentDelivery == nil || cli.ParentDelivery.State != tc.state || cli.ParentDelivery.PendingDelivery != nil {
						t.Fatal("incorrect parent delivery", query.args)
					}
				} else if len(cli.Messages) != 1 || cli.Messages[0].State != tc.state || cli.Messages[0].PendingDelivery != nil {
					t.Fatal("incorrect saved status", query.args, cli)
				}
			}
			if !reflect.DeepEqual(before, taskHistoryDisk(t, fresh)) {
				t.Fatal("approval lookup changed saved work")
			}
		})
	}
}

func TestDirectRestartApprovalRequiresExactRecord(t *testing.T) {
	a, _, id, _ := savedWaitingQuestion(t, "awaiting_owner", 25*time.Hour)
	var original Pending
	must(t, readJSON(a.file("pending", id), &original))
	for _, edit := range []func(*Pending){
		func(q *Pending) { q.ID = randomID() }, func(q *Pending) { q.Digest = hash([]byte("different")) },
		func(q *Pending) { q.Direction = "in" }, func(q *Pending) { q.Peer = "another" },
	} {
		q := original
		edit(&q)
		must(t, writeJSON(a.file("pending", id), q))
		if _, err := a.followUp(t.Context(), followInput{Questions: true}); !errors.Is(err, errFollowData) {
			t.Fatal("accepted unrelated approval", err)
		}
		h, err := a.sentHistory("reviewer", id)
		must(t, err)
		if h.Messages[0].State == "expired" {
			t.Fatal("borrowed an unrelated deadline")
		}
	}
}
