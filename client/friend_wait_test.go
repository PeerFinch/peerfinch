package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// Requesting a wait records the question even when the current send
// stops for owner approval. It does not authorize either transfer.
func TestFriendWaitWithApproval(t *testing.T) {
	for _, policy := range []string{Send, Both} {
		t.Run(policy, func(t *testing.T) {
			useHome(t)
			a := newOwned(t, "lin")
			b, err := initProfile(t.TempDir(), "wang")
			must(t, err)
			must(t, a.pin(b.card(), policy))
			must(t, b.add(a.card()))
			t.Setenv("PEERFINCH_CONNECT", "http://127.0.0.1:1")
			var out bytes.Buffer
			must(t, a.liveProfileCommand(t.Context(), []string{"send", "@wang"},
				strings.NewReader(`{"text":"Which date?","wait_for_reply":20}`), &out))
			var q SendOutput
			must(t, json.Unmarshal(out.Bytes(), &q))
			if q.State != "awaiting_owner" || q.ReplyWait == nil || q.ReplyWait.State != "delivery_unconfirmed" {
				t.Fatal("expected a held send with no active wait", q)
			}
			held := runFollow(t, a, "@wang", "--questions")
			if len(held.Questions) != 1 || held.Questions[0].SentID != q.ID ||
				held.Questions[0].State != "awaiting_owner" || held.Totals.NoLinkedReply != 0 {
				t.Fatal("held question must remain visible without counting as delivered", held.Questions)
			}
			x, y := replyPipe(t, a, b)
			deliver(t, x)
			if b.regularMessage("inbox", q.ID) {
				t.Fatal("wait bypassed outgoing approval")
			}
			must(t, a.decide(q.ID, "approve"))
			deliver(t, x)
			fresh, err := namedProfile(a.self.Name)
			must(t, err)
			unanswered := runFollow(t, fresh, "@wang", "--questions")
			if unanswered.Totals.NoLinkedReply != 1 || unanswered.Questions[0].SentID != q.ID {
				t.Fatal("missing unanswered question", unanswered)
			}
			answer, err := b.queueDirect(t.Context(), a.self.Name, "", "Friday", nil, q.ID)
			must(t, err)
			deliver(t, y)
			if policy == Both {
				if a.regularMessage("inbox", answer.Message.ID) {
					t.Fatal("wait bypassed incoming approval")
				}
				must(t, a.decide(answer.Message.ID, "approve"))
				deliver(t, y)
			}
			summary := runFollow(t, fresh, "@wang", "--questions")
			c, err := fresh.get("wang")
			must(t, err)
			if c.Policy != policy || summary.Totals.Questions != 1 || summary.Totals.QuestionsWithReply != 1 ||
				summary.Questions[0].LastReply != answer.Message.ID {
				t.Fatal("lost reply or changed permission", summary)
			}
		})
	}
}
