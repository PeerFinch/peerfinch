package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"testing"
	"time"
)

// Pause after the normal inbox write but before indexIncoming, as can
// happen when a receiver exits just before acknowledging a control packet.
func TestFollowUnindexedMembership(t *testing.T) {
	for _, action := range []string{"remove_reader", "remove_sender", "close", "leave"} {
		t.Run(action, func(t *testing.T) {
			owner, sender, reader, room, send := followRoom(t)
			send(sender, GroupInput{Text: "NO_EXPORT first", Mentions: []string{reader.self.Name}})
			assignment := func(group string) GroupChange {
				t.Helper()
				task := offerChange(t, sender, GroupInput{Action: "task", Group: group, Task: &GroupTaskInput{Op: "assign", Assignee: reader.self.Name, Text: "NO_EXPORT work"}})
				copyTaskEvent(t, sender, reader, task)
				return task
			}
			assignment(room.ID)
			other := newGroupTest(t, owner, "NO_EXPORT second", sender.self.Name, reader.self.Name)
			copyTaskEvent(t, owner, sender, other)
			copyTaskEvent(t, owner, reader, other)
			active := offerChange(t, sender, GroupInput{Action: "send", Group: other.ID, Text: "NO_EXPORT next", Mentions: []string{reader.self.Name}})
			copyTaskEvent(t, sender, reader, active)
			work := assignment(other.ID)
			private := privateSendTest(t, sender, "@"+reader.self.Name, PrivateTaskInput{Op: "assign", Text: "NO_EXPORT private"})
			copyTaskEvent(t, sender, reader, private)
			late := offerChange(t, sender, GroupInput{Action: "send", Group: room.ID, Text: "NO_EXPORT late", Mentions: []string{reader.self.Name}})
			peer := "@" + sender.self.Name
			if first := runFollow(t, reader, peer); first.Totals.GroupPosts != 2 || first.Totals.Tasks != 3 {
				t.Fatalf("initial state %+v", first.Totals)
			}
			from := owner
			input := GroupInput{Action: action, Group: room.ID}
			switch action {
			case "remove_reader":
				input.Action, input.Members = "remove", []string{reader.self.Name}
			case "remove_sender":
				input.Action, input.Members = "remove", []string{sender.self.Name}
			case "leave":
				from = sender
			}
			control := offerChange(t, from, input)
			e := offeredCopy(t, from, control, reader)
			e.State, e.ReceivedAt, e.PeerFingerprint = "received", time.Now().UnixMilli(), hash(from.card().Key)
			must(t, writeJSON(reader.file("inbox", e.Message.ID), e))
			if _, ok := reader.verifiedMail("inbox", e.Message.ID); !ok {
				t.Fatal("invalid synthetic receipt")
			}
			time.Sleep(2 * time.Millisecond)
			copyTaskEvent(t, sender, reader, late)
			disk := &Profile{path: reader.owner}
			prior := taskHistoryDisk(t, disk)
			checkOverview := func(revoked bool) {
				t.Helper()
				v, err := reader.groupTaskOverview(t.Context(), room.ID, "")
				if revoked {
					if !errors.Is(err, errGroupState) || v.Self != "" {
						t.Errorf("stale membership exposed %d checks, %d waiting, %d results (error %v)", len(v.Check), len(v.Waiting), len(v.Results), err)
					}
				} else if err != nil || v.GroupID != room.ID || len(v.Check)+len(v.Waiting)+len(v.Results) != 0 {
					t.Error("active member should see an empty overview after roster change", err)
				}
				v, err = reader.groupTaskOverview(t.Context(), other.ID, "")
				must(t, err)
				if len(v.Check) != 1 || v.Check[0].ID != work.TaskID {
					t.Fatal("lost unaffected group task")
				}
			}
			check := func(args ...string) {
				t.Helper()
				got := runFollow(t, reader, args...)
				if got.Totals.GroupPosts != 1 || len(got.GroupPosts) != 1 || got.GroupPosts[0].PostID != active.PostID || got.Totals.Tasks != 2 || len(got.Tasks) != 2 {
					t.Fatalf("group not isolated %+v", got.Totals)
				}
				foundPrivate, foundGroup := false, false
				for _, item := range got.Tasks {
					if item.ID == private.TaskID && item.Kind == "private_task" {
						foundPrivate = true
					}
					if item.ID == work.TaskID && item.GroupID == other.ID {
						foundGroup = true
					}
				}
				if !foundPrivate || !foundGroup {
					t.Fatal("lost unaffected work")
				}
			}
			checkOverview(true)
			check()
			check(peer)
			if current := runFollow(t, reader, peer, "--since", fmt.Sprint(e.ReceivedAt+1)); current.Totals.GroupPosts != 0 {
				t.Error("out-of-window membership change bypassed")
			}
			if !maps.Equal(prior, taskHistoryDisk(t, disk)) {
				t.Fatal("progress read wrote to disk")
			}
			must(t, reader.indexIncoming(e))
			checkOverview(action == "remove_reader" || action == "close")
			check()
			check(peer)
		})
	}
}

// A valid leave in an earlier membership epoch, or management mail
// delivered to someone else, must not suppress the current conversation.
func TestFollowMembershipRecipientAndEpoch(t *testing.T) {
	owner, sender, reader, room, _ := followRoom(t)
	left := offerChange(t, sender, GroupInput{Action: "leave", Group: room.ID})
	copyTaskEvent(t, sender, owner, left)
	add := offerChange(t, owner, GroupInput{Action: "add", Group: room.ID, Members: []string{sender.self.Name}})
	copyTaskEvent(t, owner, sender, add)
	copyTaskEvent(t, owner, reader, add)
	post := offerChange(t, sender, GroupInput{Action: "send", Group: room.ID, Text: "NO_EXPORT new", Mentions: []string{reader.self.Name}})
	copyTaskEvent(t, sender, reader, post)
	check := func() {
		t.Helper()
		_, err := reader.groupTaskOverview(t.Context(), room.ID, "")
		must(t, err)
		v := runFollow(t, reader)
		if len(v.GroupPosts) != 1 || v.GroupPosts[0].PostID != post.PostID {
			t.Fatal("valid activity from the new membership disappeared")
		}
	}
	save := func(from, to *Profile, change GroupChange) Entry {
		t.Helper()
		e := offeredCopy(t, from, change, to)
		e.State, e.ReceivedAt, e.PeerFingerprint = "received", time.Now().UnixMilli(), hash(from.card().Key)
		must(t, writeJSON(reader.file("inbox", e.Message.ID), e))
		return e
	}
	check()
	old := save(sender, reader, left)
	check()
	must(t, reader.indexIncoming(old))
	check()
	closeGroup := offerChange(t, owner, GroupInput{Action: "close", Group: room.ID})
	save(owner, sender, closeGroup)
	check()
}

// Interleave actual receipts between the two read phases. A new membership
// packet may be durable while the receiver hasn't published its index yet.
func TestFollowMembershipDuringRead(t *testing.T) {
	for _, change := range []string{"remove", "close", "leave", "indexed", "ordinary", "missing", "blocked"} {
		t.Run(change, func(t *testing.T) {
			owner, sender, reader, room, _ := followRoom(t)
			post := offerChange(t, sender, GroupInput{Action: "send", Group: room.ID, Text: "NO_EXPORT tag", Mentions: []string{reader.self.Name}})
			task := offerChange(t, sender, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "assign", Assignee: reader.self.Name, Text: "NO_EXPORT work"}})
			late := change == "remove" || change == "leave"
			deliver := func() { copyTaskEvent(t, sender, reader, post); copyTaskEvent(t, sender, reader, task) }
			if !late {
				deliver()
			}
			ctx := t.Context()
			members, peer, _, err := reader.activityScope("@" + sender.self.Name)
			must(t, err)
			var result followResult
			changes := new(followMemberships)
			_, err = reader.followMail(ctx, members, peer, &result, changes)
			must(t, err)

			switch change {
			case "ordinary":
				storedAlert(t, reader, sender, true)
			case "indexed":
				next := offerChange(t, owner, GroupInput{Action: "rename", Group: room.ID, Name: "Updated"})
				copyTaskEvent(t, owner, reader, next)
			case "missing":
				id := offeredCopy(t, sender, post, reader).Message.ID
				must(t, os.Remove(reader.file("inbox", id)))
			case "blocked":
				must(t, reader.policy(peer, Blocked))
			default:
				from := owner
				input := GroupInput{Action: change, Group: room.ID}
				if change == "remove" {
					input.Members = []string{reader.self.Name}
				}
				if change == "leave" {
					from = sender
				}
				packet := offeredCopy(t, from, offerChange(t, from, input), reader)
				packet.State, packet.ReceivedAt, packet.PeerFingerprint = "received", time.Now().UnixMilli(), hash(from.card().Key)
				must(t, writeJSON(reader.file("inbox", packet.Message.ID), packet))
			}
			if late {
				deliver()
			}
			rows, err := reader.followWork(ctx, peer, &result, changes)
			switch change {
			case "ordinary", "indexed":
				must(t, err)
				// An indexed rename advances the task floor. Follow the
				// current roster instead of carrying an old task forward.
				current, err := reader.followTasks(ctx, peer)
				must(t, err)
				if len(rows) != len(current) || len(result.GroupPosts) != 1 || result.GroupPosts[0].PostID != post.PostID {
					t.Fatal("unrelated or already indexed receipt suppressed active work")
				}
			case "blocked":
				if len(rows) != 0 || len(result.GroupPosts) != 0 {
					t.Fatal("revoked access exposed work")
				}
			default:
				if !errors.Is(err, errFollowTask) {
					t.Fatal("accepted an inconsistent group snapshot", err)
				}
			}
		})
	}
}
