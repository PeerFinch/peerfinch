package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Complete the initial identity choice after dispatch, without timing sleeps.
type chatChoiceDuringRead struct {
	io.Reader
	context.Context
	choose func()
}

func (r chatChoiceDuringRead) Read(b []byte) (int, error) { r.choose(); return r.Reader.Read(b) }
func (r chatChoiceDuringRead) Done() <-chan struct{}      { r.choose(); return r.Context.Done() }

func TestChatChoiceWhileWaiting(t *testing.T) {
	for _, cmd := range []string{"send", "wait"} {
		t.Run(cmd, func(t *testing.T) {
			identityChat(t)
			a, b := newOwned(t, "lin"), newOwned(t, "wang")
			x, _ := replyPipe(t, a, b)
			_, err := a.queue("wang", "private question", nil)
			must(t, err)
			deliver(t, x)
			must(t, b.policy("lin", Send))
			var out bytes.Buffer
			incoming := chatChoiceDuringRead{Reader: strings.NewReader(`{"text":"wrong sender"}`), Context: t.Context(),
				choose: sync.OnceFunc(func() { must(t, a.rememberHere(t.Context(), io.Discard)) })}
			args := []string{"as", "wang", cmd, "@lin"}
			if cmd == "wait" {
				args = append(args, "1")
			}
			err = selectAgent(incoming, args, incoming, &out)
			sent := len(names(filepath.Join(b.path, "sent")))
			if !errors.Is(err, errChatConflict) || out.Len() != 0 || sent != 0 {
				t.Fatalf("late binding was ignored: err=%v output=%d queued=%d", err, out.Len(), sent)
			}
		})
	}
}

func TestChatChoiceKeepsCommittedReceipt(t *testing.T) {
	identityChat(t)
	a, b := newOwned(t, "lin"), newOwned(t, "wang")
	x, y := replyPipe(t, a, b)
	q, err := a.queue("wang", "When?", nil)
	must(t, err)
	deliver(t, x)
	q, ok := a.verifiedMail("sent", q.Message.ID)
	if !ok || q.State != "delivered" || !q.Replies {
		t.Fatal("missing delivery receipt")
	}
	_, err = b.queueDirect(t.Context(), "lin", "", "private reply", nil, q.Message.ID)
	must(t, err)
	deliver(t, y)
	lock, err := a.endpointLock()
	must(t, err)
	defer lock.Close()
	if got := a.sendResult(t.Context(), q, 1); got.ReplyWait.Reply == nil {
		t.Fatal("expected linked reply before choosing a profile")
	}
	ctx := chatChoiceDuringRead{Context: t.Context(), choose: sync.OnceFunc(func() { must(t, b.rememberHere(t.Context(), io.Discard)) })}
	got := a.sendResult(ctx, q, 1)
	if got.ID != q.Message.ID || got.State != "delivered" || got.ReplyWait.State != "unavailable" || got.ReplyWait.Reply != nil || len(names(filepath.Join(a.path, "sent"))) != 1 {
		t.Fatal("lost receipt, resent message or disclosed reply after identity changed")
	}
}
