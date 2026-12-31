//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// The owner accepts the displayed version but the local selection changes
// before publication. No success receipt or decision for the replacement.
func changeDuringConfirmation(t *testing.T, a *Profile, id string, change func()) {
	t.Helper()
	called := false
	var out bytes.Buffer
	err := a.confirmSend(t.Context(), confirmArgs(id, "en"), &out, func(context.Context, sendDialog) (bool, error) {
		called = true
		change()
		return true, nil
	})
	if !called || err != errConfirmSend || out.Len() != 0 {
		t.Fatal("accepted a stale confirmation or returned private data", err)
	}
	var d Decision
	if readJSON(a.file("decisions", id), &d) == nil && d.Choice == "approve" {
		t.Fatal("stale confirmation published an approval")
	}
}

func TestConfirmSendRechecksOwnerAndContact(t *testing.T) {
	for _, change := range []string{
		"lost-host", "invalid-host", "two-hosts", "new-chat", "same-agent-different-chat", "switch-profile",
		"damaged-identity", "replaced-account", "removed-member", "revoked-peer", "changed-key",
		"missing-pin", "blocked", "free", "both", "deny", "cancel",
	} {
		t.Run(change, func(t *testing.T) {
			a, b := pendingFriends(t, Send)
			e := queueConfirmation(t, a, b.self.Name, "PRIVATE_SELECTED", "")
			id := e.Message.ID
			changeDuringConfirmation(t, a, id, func() {
				switch change {
				case "lost-host":
					entryHost(t, "")
				case "invalid-host":
					entryHost(t, "malformed")
				case "two-hosts":
					t.Setenv("CODEX_THREAD_ID", entryA)
				case "new-chat", "same-agent-different-chat":
					entryHost(t, entryA)
					if change == "same-agent-different-chat" {
						target, err := detectChat("")
						must(t, err)
						must(t, target.saveIdentity(a))
					}
				case "switch-profile":
					target, err := detectChat("")
					must(t, err)
					other := newOwned(t, "editor")
					must(t, writeJSON(filepath.Join(a.owner, ".chat-"+target.digest()+identitySuffix+".json"), localActor(other.card())))
				case "damaged-identity":
					path := filepath.Join(a.path, "identity.json")
					must(t, os.WriteFile(path, append(reviewBytes(t, path), []byte("{}")...), 0600))
				case "replaced-account", "removed-member", "revoked-peer":
					owner, err := loadOwner(a.owner)
					must(t, err)
					switch change {
					case "replaced-account":
						owner.ID = randomID()
					case "removed-member":
						owner.Removed, owner.Local = owner.Local, nil
					case "revoked-peer":
						owner.Removed = []Card{b.card()}
					}
					must(t, owner.save(a.owner))
				case "changed-key":
					must(t, writeJSON(a.file("contacts", b.self.Name), Contact{cloudCard(t, b.self.Name), Send}))
				case "missing-pin":
					must(t, os.Remove(a.file("contacts", b.self.Name)))
				case Blocked, Free, Both:
					must(t, a.policy(b.self.Name, change))
				case "deny":
					must(t, a.decide(id, "deny"))
				case "cancel":
					must(t, a.cancel(id))
				}
			})
			// Changing to a different policy or key cannot make the original
			// hold eligible by starting a second dialog.
			switch change {
			case "lost-host", "same-agent-different-chat":
			default:
				rejectConfirmation(t, a, confirmArgs(id, "en")...)
			}
		})
	}
}

func TestConfirmSendRechecksMailAndParent(t *testing.T) {
	for _, change := range []string{
		"altered-text", "altered-file", "new-message", "route", "receipt", "delivered", "review",
		"review-parent", "lost-parent", "parent-key", "new-parent-body", "damaged-parent",
		"broken-outbox", "missing-outbox", "different-hold", "ambiguous-pending", "stale-decision",
	} {
		t.Run(change, func(t *testing.T) {
			a, b := pendingFriends(t, Send)
			_, y := replyPipe(t, a, b)
			question, err := b.queue(a.self.Name, "PRIVATE_PARENT", nil)
			must(t, err)
			deliver(t, y)
			parent := question.Message.ID
			must(t, os.WriteFile(filepath.Join(a.path, "share", "draft"), []byte("PRIVATE_BYTES"), 0600))
			e := queueConfirmation(t, a, b.self.Name, "PRIVATE_SELECTED", parent, "draft")
			id := e.Message.ID
			var q Pending
			must(t, readJSON(a.file("pending", id), &q))
			updateDigest := func(e *Entry) {
				body, err := json.Marshal(e.Message)
				must(t, err)
				e.Digest = hash(body)
			}
			changeDuringConfirmation(t, a, id, func() {
				switch change {
				case "altered-text", "altered-file", "new-message", "route", "receipt", "delivered":
					switch change {
					case "altered-text":
						e.Message.Text = "changed"
					case "altered-file":
						e.Message.Files[0].Bytes[0]++
					case "new-message":
						e.Message.Text = "a different internally consistent draft"
						updateDigest(&e)
						q.Digest = e.Digest
						must(t, writeJSON(a.file("pending", id), q))
						must(t, writeJSON(a.file("outbox", id), a.ownerSendRecord(q, a.sendOwnerID(), e.PeerFingerprint, Send)))
					case "route":
						e.Route = "relay"
					case "receipt":
						e.RelayReceipt = true
					case "delivered":
						e.State = "delivered"
					}
					must(t, writeJSON(a.file("sent", id), e))
				case "review":
					must(t, a.markReviewMail(id, hash(nil)))
				case "review-parent":
					must(t, a.markReviewMail(parent, hash(nil)))
				case "lost-parent":
					must(t, os.Remove(a.file("inbox", parent)))
				case "parent-key", "new-parent-body", "damaged-parent":
					var received Entry
					must(t, readJSON(a.file("inbox", parent), &received))
					if change == "parent-key" {
						received.PeerFingerprint = hash(nil)
					} else {
						received.Message.Text = "different"
						if change == "new-parent-body" {
							updateDigest(&received)
						}
					}
					must(t, writeJSON(a.file("inbox", parent), received))
				case "broken-outbox":
					must(t, os.WriteFile(a.file("outbox", id), []byte("{"), 0600))
				case "missing-outbox":
					must(t, os.Remove(a.file("outbox", id)))
				case "different-hold":
					q.FirstSeen--
					must(t, writeJSON(a.file("pending", id), q))
				case "ambiguous-pending":
					path := a.file("pending", id)
					must(t, os.WriteFile(path, append([]byte(`{"id":"other",`), reviewBytes(t, path)[1:]...), 0600))
				case "stale-decision":
					must(t, writeJSON(a.file("decisions", id), Decision{q, "deny"}))
				}
			})
			if change != "new-message" && change != "new-parent-body" {
				rejectConfirmation(t, a, confirmArgs(id, "en")...)
			}
		})
	}
}

func TestConfirmSendDeadlineAndUIFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := pendingFriends(t, Both)
		e := queueConfirmation(t, a, b.self.Name, "PRIVATE_HELD", "")
		id := e.Message.ID
		before := taskHistoryDisk(t, a)
		for _, kind := range []string{"unknown", "error-with-yes", "cancel", "timeout", "expiry"} {
			ctx, stop := context.WithCancel(t.Context())
			want := 2 * time.Minute
			if kind == "expiry" {
				want = time.Second
				time.Sleep(time.Until(time.UnixMilli(e.Message.Created).Add(24*time.Hour - want)))
			}
			var out bytes.Buffer
			err := a.confirmSend(ctx, confirmArgs(id, "en"), &out, func(ctx context.Context, s sendDialog) (bool, error) {
				until, ok := ctx.Deadline()
				if !ok || time.Until(until) != want {
					t.Fatal("wrong dialog timeout")
				}
				switch kind {
				case "unknown", "error-with-yes":
					return kind == "error-with-yes", errors.New("PRIVATE_PLATFORM_ERROR")
				case "cancel":
					stop()
				default:
					<-ctx.Done()
				}
				return true, nil
			})
			stop()
			if err != errConfirmDialog || out.Len() != 0 || !maps.Equal(before, taskHistoryDisk(t, a)) {
				t.Fatalf("%s allowed an indeterminate response to change the hold: %v", kind, err)
			}
		}
		rejectConfirmation(t, a, confirmArgs(id, "en")...)
		if !a.regularMessage("pending", id) || !inspectPending(t, a, id).Expired {
			t.Fatal("an expired hold was removed or reopened")
		}
	})
}

func TestConfirmSendRequiresOriginalOwnerHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := pendingFriends(t, Free)
		x, y := replyPipe(t, a, b)
		q, err := b.queue(a.self.Name, "A direct question", nil)
		must(t, err)
		deliver(t, y)
		automatic, err := a.queueDirectMode(t.Context(), b.self.Name, "", "automatic", nil, q.Message.ID, messageMode{replyOnce: true, chatSend: true})
		must(t, err)
		unheld := queueConfirmation(t, a, b.self.Name, "free", "")
		must(t, a.policy(b.self.Name, Send))
		deliver(t, x)
		// A policy change can create a pending row in the same millisecond
		// as the original free send. Timestamps cannot establish its origin.
		for _, e := range []Entry{automatic, unheld} {
			row := inspectPending(t, a, e.Message.ID)
			if row.FirstSeen != e.Message.Created || row.Review.State != "awaiting_owner" {
				t.Fatal("missing same-timestamp deferred approval")
			}
			rejectConfirmation(t, a, confirmArgs(row.ID, "en")...)
		}
		// A new receiver reading an older outbox must retain the original
		// manual approval path, without deriving permission for a dialog.
		legacy := queueConfirmation(t, a, b.self.Name, "legacy", "")
		id := legacy.Message.ID
		must(t, writeJSON(a.file("outbox", id), inspectPending(t, a, id).Pending))
		rejectConfirmation(t, a, confirmArgs(id, "zh")...)
		must(t, a.decide(id, "approve"))
		must(t, a.authorize(b.self.Name, id, legacy.Digest, "out"))
	})
}

func TestConfirmSendExcludesSpecialMessagesAndMembers(t *testing.T) {
	a, b := pendingFriends(t, Free)
	room := newGroupTest(t, a, "News", b.self.Name)
	must(t, a.policy(b.self.Name, Send))
	group := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "PRIVATE_GROUP"})
	task := privateSendTest(t, a, b.self.Name, PrivateTaskInput{Op: "assign", Text: "PRIVATE_TASK"})
	for _, file := range []string{"x", "y"} {
		must(t, os.WriteFile(filepath.Join(a.path, "share", file), []byte("content"), 0600))
	}
	multiple := queueConfirmation(t, a, b.self.Name, "two files", "", "x", "y")
	member := newOwned(t, "editor")
	must(t, a.policy(member.self.Name, Send))
	own := queueConfirmation(t, a, member.self.Name, "own account", "")
	for _, id := range []string{group.Deliveries[0].ID, task.Deliveries[0].ID, multiple.Message.ID, own.Message.ID} {
		rejectConfirmation(t, a, confirmArgs(id, "en")...)
	}
	for _, mode := range []messageMode{
		{chatSend: true, foreground: true}, {chatSend: true, namedReview: true},
		{chatSend: true, check: &checkBinding{Pair: hash(nil), Version: hash(nil)}},
	} {
		review, err := a.queueDirectMode(t.Context(), b.self.Name, "", "review", nil, "", mode)
		must(t, err)
		rejectConfirmation(t, a, confirmArgs(review.Message.ID, "en")...)
	}
}

func TestConfirmSendExcludesDirectoryGrants(t *testing.T) {
	a, b := pendingFriends(t, Send)
	grant := cloudCard(t, "directory")
	readyRemoteDirectory(t, a, cloudCard(t, "remote"), func(s *serverDirectory) {
		s.Friends = []Card{grant}
		s.Grants = []cloudGrant{{a.card().Key, grant.Key, Send}}
	})
	id := queueConfirmation(t, a, grant.Name, "directory only", "").Message.ID
	if inspectPending(t, a, id).Peer != grant.Name {
		t.Fatal("missing held directory grant")
	}
	rejectConfirmation(t, a, confirmArgs(id, "en")...)
	// A later private pin cannot upgrade a hold of a different origin.
	must(t, writeJSON(a.file("contacts", grant.Name), Contact{grant, Send}))
	rejectConfirmation(t, a, confirmArgs(id, "en")...)
	other := queueConfirmation(t, a, b.self.Name, "private", "")
	confirmChoice(t, a, other.Message.ID, "en", false, nil)
}

func TestConfirmSendRejectsCopiedMarker(t *testing.T) {
	a, b := pendingFriends(t, Send)
	first := queueConfirmation(t, a, b.self.Name, "same text", "")
	second := queueConfirmation(t, a, b.self.Name, first.Message.Text, "")
	var original, changed queuedOwnerSend
	must(t, readJSON(a.file("outbox", first.Message.ID), &original))
	file := a.file("outbox", second.Message.ID)
	must(t, readJSON(file, &changed))
	if !validHash.MatchString(original.OriginalHold) || changed.OriginalHold == original.OriginalHold {
		t.Fatal("new holds were not bound to distinct IDs")
	}
	changed.OriginalHold = original.OriginalHold
	must(t, writeJSON(file, changed))
	rejectConfirmation(t, a, confirmArgs(second.Message.ID, "en")...)
	confirmChoice(t, a, first.Message.ID, "en", false, nil)
}

func TestConfirmSendChecksStreamedBytes(t *testing.T) {
	a, b := pendingFriends(t, Send)
	must(t, writeJSON(filepath.Join(a.path, "storage.json"), storagePolicy{Bytes: decimalGB}))
	const size = MaxFileBytes + 37
	path := filepath.Join(a.path, "share", "large.bin")
	must(t, os.WriteFile(path, nil, 0600))
	must(t, os.Truncate(path, size))
	e := queueConfirmation(t, a, b.self.Name, "one snapshot", "", "large.bin")
	id := e.Message.ID
	must(t, os.Remove(path))
	if !e.Message.streamed() {
		t.Fatal("did not create an independent snapshot")
	}
	file := a.blobPath("out", id)
	setByte := func(value byte) {
		f, err := os.OpenFile(file, os.O_WRONLY, 0)
		must(t, err)
		_, err = f.WriteAt([]byte{value}, size-1)
		must(t, err)
		must(t, f.Close())
	}
	changeDuringConfirmation(t, a, id, func() { setByte(1) })
	rejectConfirmation(t, a, confirmArgs(id, "en")...)
	setByte(0)
	index := reviewBytes(t, a.indexPath(id))
	must(t, os.WriteFile(a.indexPath(id), make([]byte, len(index)), 0600))
	rejectConfirmation(t, a, confirmArgs(id, "en")...)
	must(t, os.WriteFile(a.indexPath(id), index, 0600))
	confirmChoice(t, a, id, "en", true, func(_ context.Context, s sendDialog) {
		if s.Filename != "large.bin" || s.Size != size || s.SHA256 != hash(make([]byte, size)) {
			t.Fatal("streamed file metadata does not describe the verified bytes")
		}
	})
}

func TestConfirmSendWaitsForDecisionLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := pendingFriends(t, Send)
		e := queueConfirmation(t, a, b.self.Name, "PRIVATE_SELECTED", "")
		id := e.Message.ID
		// Another owner command holds the pending lock after the dialog.
		// During its wait this command must release the other locks, then
		// re-read the complete draft after acquiring the pending lock.
		unlock, err := a.tryLockPending()
		must(t, err)
		result := make(chan error, 1)
		var out bytes.Buffer
		go func() {
			result <- a.confirmSend(t.Context(), confirmArgs(id, "en"), &out, func(context.Context, sendDialog) (bool, error) {
				return true, nil
			})
		}()
		synctest.Wait()
		select {
		case <-result:
			unlock()
			t.Fatal("did not wait for the existing decision lock")
		default:
		}
		for _, lock := range []string{".contacts.lock", ".outbox.lock"} {
			f, err := a.profileLock(lock)
			must(t, err)
			must(t, f.Close())
		}
		e.Message.Text = "different"
		must(t, writeJSON(a.file("sent", id), e))
		unlock()
		if err := <-result; err != errConfirmSend || out.Len() != 0 || a.regularMessage("decisions", id) {
			t.Fatal("accepted a stale preview after lock contention", err)
		}
	})
}

func TestConfirmSendConcurrentOwnerChoices(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := pendingFriends(t, Send)
		id := queueConfirmation(t, a, b.self.Name, "PRIVATE_QUESTION", "").Message.ID
		var output [2]bytes.Buffer
		var result [2]error
		seen := make(chan struct{}, 2)
		proceed := make(chan struct{})
		for i := range result {
			go func() {
				result[i] = a.confirmSend(t.Context(), confirmArgs(id, "en"), &output[i], func(context.Context, sendDialog) (bool, error) {
					seen <- struct{}{}
					<-proceed
					return true, nil
				})
			}()
		}
		synctest.Wait()
		if len(seen) != 2 {
			close(proceed)
			t.Fatal("missing independent previews")
		}
		close(proceed)
		// Finish lock contention, including waitWriteLock's bounded backoff.
		time.Sleep(time.Second)
		synctest.Wait()
		if result[0] != nil {
			result[0], result[1] = result[1], result[0]
			output[0], output[1] = output[1], output[0]
		}
		if result[0] != nil || result[1] != errConfirmSend || output[0].Len() == 0 || output[1].Len() != 0 ||
			a.regularMessage("pending", id) || !a.regularMessage("decisions", id) {
			t.Fatal("two approvals bypassed the original owner's decision lock")
		}
	})
}
