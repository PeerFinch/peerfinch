package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// A local question with no alerts on the asking side. The CLI waits for
// receipt and reply as usual. Only the two transport pipes are simulated.
func TestAskHereLastArrival(t *testing.T) {
	for _, mode := range []string{"original", "new_chat", "shutdown", "shutdown_early", "cancel", "restricted", "blocked", "rebound", "unrelated", "missing"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b, s, chosen := reviewerFixture(t)
				storedReviewer(t, s, chosen)
				var lock *os.File
				if mode != "original" {
					a = newOwned(t, "builder2")
					entryHost(t, testChatID)
					must(t, a.rememberHere(t.Context(), io.Discard))
					var err error
					lock, err = a.endpointLock()
					must(t, err)
					defer lock.Close()
					defer a.markVersion()()
					if _, err := a.queueHere(t.Context(), chosen.Peer, hereQuestion{Pair: chosen.Pair, Text: "wrong approval", Wait: 1}); !errors.Is(err, errAskHereUnavailable) {
						t.Fatal("new chat reused the older pair")
					}
					noQuestionQueued(t, a)
				}
				r, err := s.apply(t.Context(), "show", "", "", true)
				must(t, err)
				if a.alertRunning() || r.State != "ready" || r.Self != a.self.Name || r.Peer != b.self.Name {
					t.Fatal("expected the same reviewer and no sender alerts")
				}
				ca, err := a.get(r.Peer)
				must(t, err)
				cb, err := b.get(r.Self)
				must(t, err)
				x, y := &transfer{p: a, peer: ca, replies: true}, &transfer{p: b.Profile, peer: cb, replies: true}
				x.send, y.send = y.receive, x.receive
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var out bytes.Buffer
				done := make(chan error, 1)
				body := `{"pair":"` + r.Pair + `","text":"Which case needs a check?","wait_for_reply":1}`
				go func() {
					done <- selectAgent(ctx, []string{"as", r.Self, "ask", r.To, "--approved"}, strings.NewReader(body), &out)
				}()
				synctest.Wait()
				queued := names(filepath.Join(a.path, "outbox"))
				if len(queued) != 1 {
					t.Fatal("expected exactly one question")
				}
				id := queued[0]
				deliver(t, x)
				time.Sleep(120 * time.Millisecond) // first delivery receipt check
				synctest.Wait()
				started := time.Now()
				// Arrive after the 900 ms poll, still inside the one second wait.
				if mode == "shutdown_early" {
					time.Sleep(50 * time.Millisecond)
				} else {
					time.Sleep(950 * time.Millisecond)
				}
				_, err = b.queueDirect(ctx, r.Self, "", "UNRELATED", nil, "")
				must(t, err)
				deliver(t, y)
				var reply Entry
				if mode != "unrelated" {
					reply, err = b.queueDirect(ctx, r.Self, "", "Check the staged version.", nil, id)
					must(t, err)
					deliver(t, y)
				}
				switch mode {
				case "shutdown", "shutdown_early":
					must(t, lock.Close())
				case "cancel":
					cancel()
				case "restricted":
					must(t, a.policy(r.Peer, Send))
				case "blocked":
					must(t, a.policy(r.Peer, Blocked))
				case "rebound":
					entryHost(t, entryA)
				case "missing":
					must(t, os.Remove(a.file("sent", id)))
				}
				before := taskHistoryDisk(t, a)
				must(t, <-done)
				if time.Since(started) > time.Second || !maps.Equal(before, taskHistoryDisk(t, a)) {
					t.Fatal("extended the wait or changed saved records")
				}
				var got SendOutput
				must(t, json.Unmarshal(out.Bytes(), &got))
				if got.State != "delivered" || got.ID != id || got.To != r.Peer || got.ReplyWait == nil || strings.Contains(out.String(), "UNRELATED") {
					t.Fatal("wrong receipt or exposed unrelated mail")
				}
				w := got.ReplyWait
				switch mode {
				case "original", "new_chat", "shutdown", "shutdown_early":
					if w.State != "received" || w.Pickup != nil || w.Reply == nil || w.Reply.ID != reply.Message.ID ||
						w.Reply.ReplyTo != id || w.Reply.From != r.Peer || w.Reply.Text != reply.Message.Text ||
						w.Reply.ReplyRef != a.previewRef(r.PeerPin, reply.Message.ID) {
						t.Fatalf("saved linked answer was missed: state=%s pickup=%t", w.State, w.Pickup != nil)
					}
				case "unrelated":
					if w.State != "timeout" || w.Reply != nil || w.Pickup == nil {
						t.Fatal("ordinary timeout or manual pickup changed")
					}
				default:
					if w.Reply != nil || w.Pickup != nil || w.State == "received" || mode == "cancel" && w.State != "cancelled" {
						t.Fatalf("returned mail without a valid wait: %s", w.State)
					}
				}
			})
		})
	}
}

// The same linked wait is used by standalone CLI waits and both MCP paths.
// Neither the lookup nor the final read needs another receiver or send.
func TestLinkedWaitLastArrival(t *testing.T) {
	for _, mode := range []string{"cli_wait", "mcp_inbox", "mcp_send"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := friends(t)
				x, y := replyPipe(t, a, b)
				client, err := probeClient(t.Context(), a)
				must(t, err)
				defer client.Close()
				var h History
				var sent SendOutput
				var id string
				done := make(chan error, 1)
				if mode == "mcp_send" {
					lock, err := a.endpointLock()
					must(t, err)
					defer lock.Close()
					go func() {
						done <- invoke(t.Context(), client, "send", SendInput{To: "@wang", Text: "Which case?", WaitForReply: 1}, &sent)
					}()
					synctest.Wait()
					ids := names(filepath.Join(a.path, "outbox"))
					if len(ids) != 1 {
						t.Fatal("expected one MCP send")
					}
					id = ids[0]
					deliver(t, x)
					time.Sleep(120 * time.Millisecond)
				} else {
					q, err := a.queue("wang", "Which case?", nil)
					must(t, err)
					id = q.Message.ID
					deliver(t, x)
					go func() {
						if mode == "mcp_inbox" {
							done <- invoke(t.Context(), client, "inbox", Filter{Peer: "@wang", WaitSeconds: 1, ReplyTo: messageRef(id)}, &h)
							return
						}
						var out bytes.Buffer
						err := a.waitCommand(t.Context(), []string{"@wang", "1", "--reply-to", id}, &out)
						if err == nil {
							err = json.Unmarshal(out.Bytes(), &h)
						}
						done <- err
					}()
				}
				synctest.Wait()
				time.Sleep(950 * time.Millisecond)
				reply, err := b.queueDirect(t.Context(), "lin", "", "Check the staged version.", nil, id)
				must(t, err)
				deliver(t, y)
				must(t, <-done)
				if mode == "mcp_send" {
					if sent.ID != id || sent.ReplyWait == nil || sent.ReplyWait.State != "received" ||
						sent.ReplyWait.Reply == nil || sent.ReplyWait.Reply.ID != reply.Message.ID {
						t.Fatal("MCP send missed the reply")
					}
				} else if h.ParentDelivery == nil || h.ParentDelivery.ID != id || h.Running == nil || *h.Running ||
					len(h.Messages) != 1 || h.Messages[0].ID != reply.Message.ID || h.Messages[0].ReplyTo != id {
					t.Fatal("resumed wait missed the saved reply or started a receiver")
				}
			})
		})
	}
}

// Advance the fake clock after indexing the one inbox row, either before
// the next directory batch or after the scan just before loading its body.
func TestLinkedWaitInterruptedScan(t *testing.T) {
	for _, phase := range []string{"during_scan", "before_load", "damaged", "blocked", "cancelled"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b, y, q := waitQuestionPair(t)
				reply, err := b.queueDirect(t.Context(), "lin", "", "Check the staged version.", nil, q.Message.ID)
				must(t, err)
				deliver(t, y)
				lock, err := a.endpointLock()
				must(t, err)
				defer lock.Close()
				life, cancel := context.WithCancel(t.Context())
				defer cancel()
				steps := 0
				ctx := chatChoiceDuringRead{Context: life, choose: func() {
					steps++
					if phase == "during_scan" && steps == 2 || phase != "during_scan" && steps == 3 {
						time.Sleep(time.Second)
						switch phase {
						case "damaged":
							must(t, os.WriteFile(a.file("inbox", reply.Message.ID), []byte("{"), 0600))
						case "blocked":
							must(t, a.policy("wang", Blocked))
						case "cancelled":
							cancel()
						}
					}
				}}
				started := time.Now()
				got := a.sendResult(ctx, q, 1)
				if time.Since(started) != time.Second || got.ID != q.Message.ID || got.ReplyWait == nil {
					t.Fatal("did not reach the cutoff with the original receipt")
				}
				w := got.ReplyWait
				if phase == "during_scan" || phase == "before_load" {
					if w.State != "received" || w.Reply == nil || w.Reply.ID != reply.Message.ID {
						t.Fatal("lost the indexed reply at the cutoff")
					}
				} else if w.Reply != nil || w.State == "received" {
					t.Fatal("showed an unverified or unauthorized answer")
				}
			})
		})
	}
}

func TestLinkedWaitLastScanBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, _, q := waitQuestionPair(t)
		for range 300 {
			storePageEntry(t, a, "inbox", Entry{PeerFingerprint: hash(b.card().Key), State: "received",
				Message: Message{ID: randomID(), Created: 1, From: "wang", To: "lin", Text: "Other topic"}})
		}
		// A slow reader should time out before finishing a growing inbox.
		ctx := chatChoiceDuringRead{Context: t.Context(), choose: func() { time.Sleep(5 * time.Millisecond) }}
		started := time.Now()
		h, err := a.awaitInbox(ctx, "wang", false, "", q.Message.ID, 1)
		must(t, err)
		if elapsed := time.Since(started); elapsed < time.Second || elapsed > time.Second+100*time.Millisecond ||
			len(h.Messages) > 0 || h.ParentDelivery == nil || h.ParentDelivery.ID != q.Message.ID {
			t.Fatalf("unbounded or incorrect final lookup: elapsed %v", elapsed)
		}
	})
}
