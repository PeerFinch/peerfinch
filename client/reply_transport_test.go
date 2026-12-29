package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReplyTransportNegotiation(t *testing.T) {
	a, b := friends(t)
	for _, tc := range []struct {
		name, protocol string
		oldClient      bool
	}{
		{"current", replyProtocol, false},
		{"task_client", privateTaskProtocol, true},
		{"task_server", privateTaskProtocol, false},
		{"original_client", friendProtocol, true},
		{"original_server", friendProtocol, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, r := net.Pipe()
			defer l.Close()
			defer r.Close()
			left, err := friendTLSConfig(a, b.card(), true)
			must(t, err)
			right, err := friendTLSConfig(b, a.card(), false)
			must(t, err)
			limited := right
			if tc.oldClient {
				limited = left
			}
			switch tc.protocol {
			case privateTaskProtocol:
				limited.NextProtos = []string{privateTaskProtocol, friendProtocol}
			case friendProtocol:
				limited.NextProtos = []string{friendProtocol}
			}
			ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
			defer stop()
			x, y := tls.Client(l, left), tls.Server(r, right)
			done := make(chan error, 1)
			go func() { done <- y.HandshakeContext(ctx) }()
			must(t, x.HandshakeContext(ctx))
			must(t, <-done)
			for _, end := range []*tls.Conn{x, y} {
				stream := messageFeatures(end).stream(nil, Contact{}, "local", nil)
				if end.ConnectionState().NegotiatedProtocol != tc.protocol ||
					stream.replies != (tc.protocol == replyProtocol) ||
					stream.privateTasks != (tc.protocol != friendProtocol) {
					t.Fatal("unexpected negotiated features", messageFeatures(end))
				}
			}
		})
	}
}

func queueTransportReply(t *testing.T, a, b *Profile) Entry {
	t.Helper()
	question, err := b.queue("lin", "Any risks?", nil)
	must(t, err)
	_, y := pipe(t, a, b, false)
	deliver(t, y)
	must(t, os.WriteFile(filepath.Join(a.path, "share", "risk.txt"), []byte("notes"), 0600))
	reply, err := a.queueDirect(t.Context(), "wang", "", "See notes", []string{"risk.txt"}, question.Message.ID)
	must(t, err)
	return reply
}

func TestReplyTransportWaitsForUpgrade(t *testing.T) {
	a, b := friends(t)
	reply := queueTransportReply(t, a, b)
	for _, tasks := range []bool{false, true} {
		x, y := pipe(t, a, b, false)
		x.privateTasks, y.privateTasks = tasks, tasks
		must(t, b.policy("lin", Both))
		deliver(t, x)
		deliver(t, x)
		var sent Entry
		must(t, readJSON(a.file("sent", reply.Message.ID), &sent))
		if sent.State != "awaiting_peer_upgrade" || sent.Digest != reply.Digest ||
			len(names(filepath.Join(b.path, "pending"))) != 0 || len(b.log("", 20, true)) != 0 {
			t.Fatal("old peer received an offer or queued reply changed")
		}
	}
	must(t, b.policy("lin", Free))
	_, err := a.queue("wang", "ordinary message", nil)
	must(t, err)
	x, _ := pipe(t, a, b, false)
	x.privateTasks = true
	deliver(t, x)
	if rows := b.log("", 20, true); len(rows) != 1 || rows[0].Text != "ordinary message" || rows[0].Replies {
		t.Fatal("pending reply held up regular mail", rows)
	}
	// A reconnect after an upgrade also recovers a lost delivery receipt.
	var sent, received Entry
	for _, drop := range []bool{true, false} {
		x, y := pipe(t, a, b, drop)
		x.replies, y.replies = true, true
		deliver(t, x)
		must(t, readJSON(a.file("sent", reply.Message.ID), &sent))
		if !sent.Replies || drop && sent.State != "awaiting_receipt" {
			t.Fatal("missing negotiated reply capability", sent.State)
		}
	}
	must(t, readJSON(b.file("inbox", reply.Message.ID), &received))
	if sent.State != "delivered" || !received.Replies || len(b.log("", 20, true)) != 2 ||
		received.Message.ReplyTo != reply.Message.ReplyTo || received.Digest != reply.Digest ||
		len(received.Message.Files) != 1 || string(received.Message.Files[0].Bytes) != "notes" {
		t.Fatal("reply lost, altered, or delivered twice after reconnect")
	}
}

func TestReplyTransportOrdinaryMessagesOnly(t *testing.T) {
	a, b := friends(t)
	x, y := pipe(t, a, b, false)
	x.replies, y.replies, x.privateTasks, y.privateTasks = true, true, true, true
	question, err := a.queue("wang", "Check totals?", nil)
	must(t, err)
	deliver(t, x)
	task := privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: "Check totals"})
	deliver(t, x)
	for _, test := range []struct {
		id      string
		replies bool
	}{{question.Message.ID, true}, {task.Deliveries[0].ID, false}} {
		var sent, received Entry
		must(t, readJSON(a.file("sent", test.id), &sent))
		must(t, readJSON(b.file("inbox", test.id), &received))
		if sent.Replies != test.replies || received.Replies != test.replies {
			t.Fatal("incorrect local reply capability", sent.Replies, received.Replies)
		}
	}
}

func TestReplyTransportRequiresNegotiation(t *testing.T) {
	a, b := friends(t)
	reply := queueTransportReply(t, a, b)
	for _, streamed := range []bool{false, true} {
		_, y := pipe(t, a, b, false)
		m := reply.Message
		finish := "finish"
		if streamed {
			m.Files = []Attachment{{Name: "risk.txt", Size: MaxFileBytes + 1, SHA256: hash(nil), Blocks: hash(nil)}}
			finish = "manifest"
		}
		must(t, validate(m))
		body, err := json.Marshal(m)
		must(t, err)
		y.incoming = frame{Type: "offer", ID: m.ID, Digest: hash(body)}
		y.recv.Write(body)
		if err := y.receive(y.incoming.as(finish)); !errors.Is(err, errProtocol) || y.rxFile.file != nil || len(b.log("", 20, true)) > 0 {
			t.Fatal("accepted unnegotiated reply", finish, err)
		}
	}
}

func TestReplyTransportPackDowngrade(t *testing.T) {
	a, b := friends(t)
	reply := queueTransportReply(t, a, b)
	x, y := pipe(t, a, b, false)
	x.hold = reply.Message
	x.body, _ = json.Marshal(x.hold)
	x.outgoing = frame{Type: "ready", ID: x.hold.ID, Digest: reply.Digest}
	y.incoming = x.outgoing.as("offer")
	l, r := net.Pipe()
	defer l.Close()
	defer r.Close()
	done := make(chan error, 1)
	go func() { _, _, err := y.pipe(r, false); done <- err }()
	finished, retry, err := x.pipe(l, true)
	must(t, err)
	must(t, <-done)
	if finished || !retry || len(b.log("", 20, true)) != 0 || len(names(filepath.Join(a.path, "outbox"))) != 1 {
		t.Fatal("incompatible file transfer should abort and keep queued reply")
	}
}

func TestReplyReceiptKeepsOriginalNegotiation(t *testing.T) {
	for _, original := range []bool{false, true} {
		a, b := friends(t)
		x, y := pipe(t, a, b, true) // drop the first receipt
		x.replies, y.replies = original, original
		q, err := a.queue("wang", "Review?", nil)
		must(t, err)
		deliver(t, x)
		a, err = openProfile(a.path)
		must(t, err)
		b, err = openProfile(b.path)
		must(t, err)
		x, y = pipe(t, a, b, false)
		x.replies, y.replies = !original, !original
		deliver(t, x)
		sent, got := a.log("wang", 20, false), b.log("lin", 20, true)
		if len(sent) != 1 || len(got) != 1 || sent[0].State != "delivered" ||
			sent[0].ID != q.Message.ID || got[0].ID != q.Message.ID ||
			sent[0].Replies != original || got[0].Replies != original {
			t.Fatal("lost receipt changed the original exchange", original, sent, got)
		}
	}
}
