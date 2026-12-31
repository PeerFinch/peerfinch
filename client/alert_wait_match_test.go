package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

// A resumed wait can race a preview, or start with unrelated unread mail.
// Two independently delivered replies can even have the same parent and
// text. The caller must be able to match exactly one without guessing.
func TestWaitPreviewMatchAcrossReaders(t *testing.T) {
	for _, mode := range []string{"concurrent", "prior_unread", "no_names", "other_chat", "other_filter", "no_reply_filter", "review_policy"} {
		t.Run(mode, func(t *testing.T) {
			f, c := waitChat(t)
			q, got := waitAnswer(t, f)
			first := got.ReplyWait.Reply
			second, err := f.b.queueDirect(t.Context(), c.self.Name, "", first.Text, nil, q.Message.ID)
			must(t, err)
			deliver(t, f.y)
			ids := []string{first.ID, second.Message.ID}
			args := []string{"@" + f.b.self.Name, "1", "--reply-to", q.Message.ID}
			publish := func() { c.state.Arrivals, c.state.Recent = 2, ids; c.save(t) }
			switch mode {
			case "prior_unread":
				publish()
			case "no_names":
				c.state.Names = "off"
				c.save(t)
			case "other_chat":
				t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
			case "other_filter":
				c.state.From, c.state.Pin = "other", hash([]byte("another peer"))
				c.save(t)
			case "no_reply_filter":
				args = args[:2]
			case "review_policy":
				must(t, c.policy(f.b.self.Name, Send))
			}
			var out bytes.Buffer
			writer := replyWriter(func(b []byte) (int, error) {
				if mode == "concurrent" {
					publish()
				}
				return out.Write(b)
			})
			must(t, c.waitCommand(t.Context(), args, writer))
			var response struct {
				Messages []struct {
					ID       string `json:"id"`
					ReplyRef string `json:"reply_ref"`
				} `json:"messages"`
			}
			must(t, json.Unmarshal(out.Bytes(), &response))
			if len(response.Messages) != 1 {
				t.Fatal("missing wait output")
			}
			seen := response.Messages[0]
			if mode != "concurrent" && mode != "prior_unread" {
				if seen.ReplyRef != "" {
					t.Fatal("matched a reply outside an active scoped free wait")
				}
				return
			}
			page := readCodexPreview(t)
			if len(page.Messages) != 2 || page.Messages[0].ReplyRef == page.Messages[1].ReplyRef {
				t.Fatal("another answer was lost")
			}
			expected := c.previewRef(q.PeerFingerprint, seen.ID)
			if seen.ReplyRef != expected || seen.ReplyRef != page.Messages[0].ReplyRef && seen.ReplyRef != page.Messages[1].ReplyRef {
				t.Fatal("cannot match the returned answer to exactly one same-text preview")
			}
		})
	}
}

// A late answer comes through alerts read without its inbox ID. Two answers
// may have the same text and parent. Look up only that question's replies.
// Matching must neither consume the preview nor extend who can see a name.
func TestWaitPreviewIdentifyLateAnswer(t *testing.T) {
	for _, mode := range []string{"active", "other_chat", "filter", "hide_names", "manual", "new_listener"} {
		t.Run(mode, func(t *testing.T) {
			f, c := waitChat(t)
			q, got := waitAnswer(t, f)
			a := got.ReplyWait.Reply
			b, err := f.b.queueDirect(t.Context(), c.self.Name, "", a.Text, nil, q.Message.ID)
			must(t, err)
			deliver(t, f.y)
			c.state.Arrivals, c.state.Recent = 2, []string{a.ID, b.Message.ID}
			switch mode {
			case "other_chat":
				t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
			case "filter":
				c.state.From, c.state.Pin = "other", hash([]byte("other"))
			case "hide_names":
				c.state.Names = "off"
			case "manual":
				must(t, c.policy(f.b.self.Name, Send))
			case "new_listener":
				c.state.Started += 60_000
			}
			c.save(t)
			h, err := c.repliesPage(t.Context(), f.b.self.Name, q.Message.ID, "")
			if mode == "other_chat" {
				if err == nil || len(h.Messages) > 0 {
					t.Fatal("different chat read this agent's answers")
				}
				return
			}
			must(t, err)
			if len(h.Messages) != 2 {
				t.Fatal("lookup missing answers")
			}
			expected := map[string]string{a.ID: a.ReplyRef, b.Message.ID: c.previewRef(q.PeerFingerprint, b.Message.ID)}
			for _, m := range h.Messages {
				if mode == "active" {
					if m.ReplyRef == "" || m.ReplyRef != expected[m.ID] {
						t.Fatal("no exact saved ID for a late preview")
					}
				} else if m.ReplyRef != "" {
					t.Fatal("exposed out-of-scope preview reference")
				}
			}
			if mode != "active" {
				return
			}
			all, err := c.receivedPage(f.b.self.Name, "", false)
			must(t, err)
			for _, m := range all.Messages {
				if m.ReplyRef != "" {
					t.Fatal("unscoped history has a preview reference")
				}
			}
			page := readCodexPreview(t)
			if len(page.Messages) != 2 || page.Messages[0].ReplyRef == page.Messages[1].ReplyRef {
				t.Fatal("lookup consumed or confused a pending preview")
			}
			used := map[string]bool{}
			for _, m := range page.Messages {
				for _, v := range h.Messages {
					if v.ReplyRef == m.ReplyRef {
						used[v.ID] = true
					}
				}
			}
			if len(used) != 2 {
				t.Fatal("same-text replies not uniquely identifiable")
			}
		})
	}
}
