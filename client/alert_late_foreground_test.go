package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A foreground exchange has its own durable transport flag. Loss of both
// legacy lookup records must not make its answer an ordinary reply.
func TestLateReplyForegroundMetadata(t *testing.T) {
	x := reviewAlertPair(t)
	c := bindCheckChat(t, x.a, testChatID)
	c.state.ID, c.state.Started, c.state.Version = randomID(), time.Now().UnixMilli(), version
	x.answer(t)
	a, ok := c.verifiedMail("inbox", x.row.Answer)
	if !ok {
		t.Fatal("missing review answer")
	}
	a.Foreground = true
	must(t, writeJSON(c.file("inbox", x.row.Answer), a))
	must(t, os.Remove(filepath.Join(c.owner, reviewFile)))
	must(t, os.Remove(filepath.Join(c.owner, reviewMailDir, x.row.Answer)))
	c.state.Arrivals, c.state.Recent = 1, []string{x.row.Answer}
	c.save(t)
	page := readCodexPreview(t)
	if len(page.Messages) != 1 || page.Messages[0].Text != a.Message.Text {
		t.Fatal("lost saved text")
	}
	if m := page.Messages[0]; m.ReplyRef != "" || m.ReplyPolicy != "" || m.CanReplyOnce || m.ReviewRef != nil {
		t.Error("unindexed foreground answer became ordinary mail")
	}
	h, err := c.repliesPage(t.Context(), x.b.self.Name, x.row.Question, "")
	must(t, err)
	if len(h.Messages) != 1 || h.Messages[0].ReplyRef != "" {
		t.Error("ordinary matching offered for a scoped answer")
	}

	// The reviewer must not be offered an automatic private reply either.
	b := bindCheckChat(t, x.b, "11111111-aabb-1111-2233-0123456789ab")
	q, ok := b.verifiedMail("inbox", x.row.Question)
	if !ok {
		t.Fatal("missing review question")
	}
	q.Foreground = true
	must(t, writeJSON(b.file("inbox", x.row.Question), q))
	must(t, os.Remove(filepath.Join(b.owner, reviewMailDir, x.row.Question)))
	b.state.ID, b.state.Started, b.state.Version = randomID(), q.ReceivedAt, version
	b.state.Arrivals, b.state.Recent = 1, []string{x.row.Question}
	b.save(t)
	review := readCodexPreview(t)
	if len(review.Messages) != 1 || review.Messages[0].Text != q.Message.Text {
		t.Fatal("lost saved question")
	}
	if m := review.Messages[0]; m.CanReplyOnce || m.ReplyRef != "" || m.ReplyPolicy != "" || m.ReviewRef != nil {
		t.Errorf("unindexed foreground question offered ordinary replies: can_reply_once=%v", m.CanReplyOnce)
	}
}
