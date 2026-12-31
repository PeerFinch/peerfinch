package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// Switch permission at the second row's cancellation check. The first row
// matched a free contact, but the batch is now under a different policy.
func TestLateReplyReferenceScopeChanged(t *testing.T) {
	for _, mode := range []string{"review_send", "review_both", "blocked", "connector", "listener"} {
		t.Run(mode, func(t *testing.T) {
			f, c := waitChat(t)
			q, got := waitAnswer(t, f)
			first := got.ReplyWait.Reply
			second, err := f.b.queueDirect(t.Context(), c.self.Name, "", first.Text, nil, q.Message.ID)
			must(t, err)
			deliver(t, f.y)
			c.state.Recent, c.state.Arrivals = []string{first.ID, second.Message.ID}, 2
			c.save(t)
			peer, pin := f.b.self.Name, q.PeerFingerprint
			h, err := c.receivedPage(peer, "", false)
			must(t, err)
			if len(h.Messages) != 2 {
				t.Fatal("missing replies")
			}
			ctx := &groupScanContext{Context: t.Context(), change: func() {
				switch mode {
				case "review_send":
					must(t, c.policy(peer, Send))
				case "review_both":
					must(t, c.policy(peer, Both))
				case "blocked":
					must(t, c.policy(peer, Blocked))
				case "connector":
					must(t, writeJSON(filepath.Join(c.path, connectorFile), "old"))
				case "listener":
					c.state.ID = randomID()
					c.save(t)
				}
			}}
			c.attachReplyRefs(ctx, peer, pin, q.Message.ID, &h)
			if ctx.checks < 2 {
				t.Fatal("did not change scope during lookup")
			}
			for _, m := range h.Messages {
				if m.ReplyRef != "" {
					t.Fatal("returned a stale preview reference after scope changed")
				}
			}
			if strings.Contains(h.Source, "reply_ref") {
				t.Fatal("incorrectly advertised matching")
			}
		})
	}
}
