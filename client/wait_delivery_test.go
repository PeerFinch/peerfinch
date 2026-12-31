package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestWaitReplyDeliveryAfterRestart(t *testing.T) {
	a, b := friends(t)
	must(t, os.WriteFile(filepath.Join(a.path, "share", "private.txt"), []byte("private bytes"), 0600))
	q, err := a.queue("wang", "private question", []string{"private.txt"})
	must(t, err)
	id := q.Message.ID
	a, err = openProfile(a.path)
	must(t, err)
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()

	check := func(state, action, answer string, running bool) {
		t.Helper()
		before := taskHistoryDisk(t, a)
		var out bytes.Buffer
		must(t, a.waitCommand(t.Context(), []string{"@wang", "1", "--reply-to", id}, &out))
		var cli, remote History
		must(t, json.Unmarshal(out.Bytes(), &cli))
		must(t, invoke(t.Context(), client, "inbox", Filter{Peer: "@wang", WaitSeconds: 1, ReplyTo: messageRef(id)}, &remote))
		if !reflect.DeepEqual(cli, remote) || !reflect.DeepEqual(before, taskHistoryDisk(t, a)) ||
			strings.Contains(out.String(), "private") || strings.Contains(out.String(), a.path) {
			t.Fatal("waits differ, changed saved mail or exposed the original question")
		}
		if cli.Running == nil || *cli.Running != running || cli.ReceiverNotice == "" {
			t.Fatalf("missing local receiver status: %+v", cli)
		}
		if answer == "" && len(cli.Messages) != 0 || answer != "" && (len(cli.Messages) != 1 || cli.Messages[0].ID != answer || cli.Messages[0].ReplyTo != id) {
			t.Fatal("receipt changed the linked reply")
		}
		parent := cli.ParentDelivery
		if state == "" {
			if parent != nil || !strings.Contains(cli.ReceiverNotice, "Do not resend") {
				t.Fatal("invented an unverified receipt or missed the warning")
			}
			return
		}
		if parent == nil || parent.ID != id || parent.To != "wang" || parent.State != state {
			t.Fatalf("wrong original receipt: %+v", parent)
		}
		hint := parent.PendingDelivery
		if action == "" && hint != nil || action != "" && (hint == nil || hint.NextAction != action) {
			t.Fatalf("wrong recovery guidance: %+v", hint)
		}
	}
	check("queued", "start_sender", "", false)

	// The answer can arrive while the original acknowledgement is missing.
	lost, back := pipe(t, a, b, true)
	lost.replies, back.replies = true, true
	deliver(t, lost)
	reply, err := b.queueDirect(t.Context(), "lin", "", "Test retries.", nil, id)
	must(t, err)
	x, y := replyPipe(t, a, b)
	deliver(t, y)
	lock, err := a.endpointLock()
	must(t, err)
	check("awaiting_receipt", "keep_both_online", reply.Message.ID, true)
	must(t, lock.Close())

	// A corrupt status record does not invalidate the verified answer.
	path := a.file("decisions", id)
	must(t, os.Mkdir(path, 0700))
	check("", "", reply.Message.ID, false)
	must(t, os.Remove(path))
	deliver(t, x)
	check("delivered", "", reply.Message.ID, false)

	var plain History
	must(t, invoke(t.Context(), client, "inbox", Filter{Peer: "wang", WaitSeconds: 1}, &plain))
	if len(plain.Messages) != 1 || plain.ParentDelivery != nil || plain.Running != nil || plain.ReceiverNotice != "" {
		t.Fatal("an ordinary inbox wait gained a receipt")
	}
}

func TestWaitReplyDeliveryRechecksOriginal(t *testing.T) {
	a, id := savedFileConversation(t)
	// Simulate a different saved question under the original ID while waiting.
	ctx := chatChoiceDuringRead{Context: t.Context(), choose: sync.OnceFunc(func() {
		row, ok := a.verifiedMail("sent", id)
		if !ok {
			t.Fatal("missing original")
		}
		row.Message.Text = "Changed question"
		storePageEntry(t, a, "sent", row)
	})}
	var out bytes.Buffer
	if err := a.waitCommand(ctx, []string{"wang", "1", "--reply-to", id}, &out); !errors.Is(err, errReplyWait) || out.Len() != 0 {
		t.Fatal("reported an answer to a replaced question", err)
	}
}
