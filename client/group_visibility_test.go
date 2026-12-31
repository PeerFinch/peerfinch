package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func TestGroupMergeGuardLateRoster(t *testing.T) {
	owner, editor, helper := queueFriends(t)
	must(t, editor.add(helper.card()))
	must(t, helper.add(editor.card()))
	must(t, editor.policy(owner.self.Name, Send))
	room := newGroupTest(t, owner, "Room", editor.self.Name, helper.self.Name)

	// A post can arrive before its roster. The editor first learns of the
	// group from revision 2, which no longer includes the helper.
	copyTaskEvent(t, owner, helper, room)
	early := offerChange(t, helper, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "A third version"})
	copyTaskEvent(t, helper, editor, early)
	f := mergeFixture{owner: owner, editor: editor, helper: helper, room: room}
	f.root = f.edit(t, "Issue", "Base")
	f.left = f.edit(t, "Issue", "English", f.root.PostID)
	f.right = f.edit(t, "Issue", "Chinese", f.root.PostID)
	f.roster(t, "remove", helper)
	in := f.approved(t)
	stale, err := editor.findGroup(room.ID)
	must(t, err)
	before := mergeRecords(t, editor)
	unlock, err := editor.lockGroups(t.Context())
	must(t, err)
	defer unlock()
	ctx := &handoffAuditOutboxWait{Context: t.Context(), arrive: func() {
		// Fill the gap after changeGroupLocked selected the recipients.
		// The active group and its latest revision stay unchanged.
		copyTaskEvent(t, owner, editor, room)
	}}
	result, err := editor.changeGroupLocked(ctx, in)
	if !errors.Is(err, errMergeChanged) || len(result.Deliveries) != 0 || !reflect.DeepEqual(before, mergeRecords(t, editor)) {
		t.Fatal("merge omitted the newly visible version", err)
	}
	page, err := editor.groupDraft(t.Context(), stale, GroupDraftQuery{Title: in.Title, ForMerge: true})
	if !errors.Is(err, errMergeChanged) || !reflect.DeepEqual(page, GroupDraftResult{}) {
		t.Fatal("preview used stale membership history", err)
	}
	if current := f.preview(t, ""); current.HeadCount != 3 || current.MergeGuard == "" || current.MergeGuard == string(in.MergeGuard) {
		t.Fatal("fresh preview did not include all three versions")
	}
}

func TestGroupFindFileArrivedAfterRemoval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner, reader, author := queueFriends(t)
		must(t, reader.add(author.card()))
		must(t, author.add(reader.card()))
		room := newGroupTest(t, owner, "Room", reader.self.Name, author.self.Name)
		copyTaskEvent(t, owner, author, room)
		copyTaskEvent(t, owner, reader, room)
		send := func(text string) GroupChange {
			t.Helper()
			must(t, os.WriteFile(filepath.Join(author.path, "share", "brief.txt"), []byte(text), 0600))
			return offerChange(t, author, GroupInput{Action: "send", Group: room.ID, Files: []string{"brief.txt"}})
		}
		saved := send("Earlier file")
		copyTaskEvent(t, author, reader, saved)
		late := send("Later file")
		removed := offerChange(t, owner, GroupInput{Action: "remove", Group: room.ID, Members: []string{reader.self.Name}})

		// groupAction loads the group before groupFind enumerates the
		// posts. Both the removal and the late copy can arrive in that gap.
		stale, err := reader.findGroup(room.ID)
		must(t, err)
		time.Sleep(time.Millisecond)
		copyTaskEvent(t, owner, reader, removed)
		time.Sleep(time.Millisecond)
		copyTaskEvent(t, author, reader, late)
		q := GroupFindQuery{In: "files", Terms: []string{"brief.txt"}}
		result, err := reader.groupFind(t.Context(), stale, q)
		if !errors.Is(err, errGroupState) || !reflect.DeepEqual(result, GroupFindResult{}) {
			t.Fatal("file lookup returned results using stale membership", err)
		}
		current, err := reader.findGroup(room.ID)
		must(t, err)
		fresh, err := reader.groupFind(t.Context(), current, q)
		must(t, err)
		if len(fresh.Messages) != 1 || fresh.Messages[0].ReceivedID != offeredCopy(t, author, saved, reader).Message.ID {
			t.Fatal("only the file received before removal should be visible")
		}
	})
}

func TestGroupMergeGuardReceiverChanged(t *testing.T) {
	f := newMergeFixture(t, false)
	in := f.approved(t)
	editor := f.editor
	g, err := editor.findGroup(in.Group)
	must(t, err)
	before := mergeRecords(t, editor)
	unlock, err := editor.lockGroups(t.Context())
	must(t, err)
	defer unlock()
	path := filepath.Join(editor.path, connectorFile)
	var receiver *os.File
	ctx := &handoffAuditOutboxWait{Context: t.Context(), arrive: func() {
		// The old receiver starts after the initial groupAction check.
		var err error
		receiver, err = editor.endpointLock()
		must(t, err)
		t.Cleanup(func() { receiver.Close() })
		must(t, writeJSON(path, "0.41.0/groups-7"))
	}}
	result, err := editor.changeGroupLocked(ctx, in)
	if !errors.Is(err, errMergeReceiver) || len(result.Deliveries) > 0 || !reflect.DeepEqual(before, mergeRecords(t, editor)) {
		t.Fatal("queued a guarded merge with an older receiver", err)
	}
	must(t, writeJSON(path, connectorMarker))
	must(t, editor.verifyMerge(t.Context(), g, in))
	must(t, receiver.Close())
	// A stopped receiver can leave an old marker behind.
	must(t, writeJSON(path, "0.41.0/groups-7"))
	must(t, editor.verifyMerge(t.Context(), g, in))
}

func TestGroupMergeGuardRosterApprovalExpiry(t *testing.T) {
	for _, state := range []string{"awaiting_owner", "awaiting_peer", "delivered"} {
		t.Run(state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				owner, editor, helper := queueFriends(t)
				room := newGroupTest(t, owner, "Room", editor.self.Name, helper.self.Name)
				send := func(text string, parents ...string) string {
					t.Helper()
					return offerChange(t, owner, GroupInput{Action: "send", Group: room.ID, Title: "Issue",
						Text: text, Parents: parents}).PostID
				}
				root := send("Base")
				left, right := send("English", root), send("Chinese", root)
				syncTaskCopies(t, owner, editor)
				must(t, owner.policy(editor.self.Name, Send))
				rename := offerChange(t, owner, GroupInput{Action: "rename", Group: room.ID, Name: "Revised"})
				if state != "awaiting_owner" {
					id := offeredCopy(t, owner, rename, editor).Message.ID
					must(t, owner.decide(id, "approve"))
					if state == "awaiting_peer" {
						must(t, editor.policy(owner.self.Name, Both))
					}
					deliver(t, historyLink(t, owner, editor, false))
				}
				if got := offeredCopy(t, owner, rename, editor).State; got != state {
					t.Fatalf("expected roster state %s, got %s", state, got)
				}
				q := GroupDraftQuery{Title: "Issue", ForMerge: true}
				g, err := owner.findGroup(room.ID)
				must(t, err)
				page, err := owner.groupDraft(t.Context(), g, q)
				must(t, err)
				in := GroupInput{Action: "send", Group: room.ID, Title: q.Title, Text: "Combined",
					Parents: []string{left, right}, MergeGuard: messageRef(page.MergeGuard)}
				time.Sleep(24*time.Hour - time.Millisecond)
				must(t, owner.verifyMerge(t.Context(), g, in))

				// The approval expires after recipient selection, before queueing.
				before := mergeRecords(t, owner)
				unlock, err := owner.lockGroups(t.Context())
				must(t, err)
				defer unlock()
				ctx := &handoffAuditOutboxWait{Context: t.Context(), arrive: func() { time.Sleep(time.Millisecond) }}
				result, err := owner.changeGroupLocked(ctx, in)
				if state == "delivered" {
					must(t, err)
					if len(result.Deliveries) != 2 {
						t.Fatal("expired approval hid a delivered roster")
					}
					return
				}
				if !errors.Is(err, errMergeChanged) || len(result.Deliveries) != 0 || !reflect.DeepEqual(before, mergeRecords(t, owner)) {
					t.Fatal("published with an expired approval for the current roster", err)
				}
				if stale, err := owner.groupDraft(t.Context(), g, q); !errors.Is(err, errMergeChanged) || !reflect.DeepEqual(stale, GroupDraftResult{}) {
					t.Fatal("expired roster still yielded a merge preview", err)
				}
				// A new roster supersedes the expired copy. Only a fresh
				// selection may be used with it.
				offerChange(t, owner, GroupInput{Action: "sync", Group: room.ID})
				g, err = owner.findGroup(room.ID)
				must(t, err)
				fresh, err := owner.groupDraft(t.Context(), g, q)
				must(t, err)
				if fresh.MergeGuard == "" || fresh.MergeGuard == page.MergeGuard {
					t.Fatal("expected a new guard for the replacement roster")
				}
				in.MergeGuard = messageRef(fresh.MergeGuard)
				_, err = owner.changeGroupLocked(t.Context(), in)
				must(t, err)
			})
		})
	}
}

func TestGroupMergeGuardOneExpiredDraftCopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newMergeFixture(t, true)
		owner := f.owner
		must(t, owner.policy(f.editor.self.Name, Send))
		edit := offerChange(t, owner, GroupInput{Action: "send", Group: f.room.ID, Title: "Issue",
			Text: "Revised", Parents: []string{f.right.PostID}})
		g, err := owner.findGroup(f.room.ID)
		must(t, err)
		page, err := owner.groupDraft(t.Context(), g, GroupDraftQuery{Title: "Issue", ForMerge: true})
		must(t, err)
		in := GroupInput{Action: "send", Group: f.room.ID, Title: "Issue", Text: "Combined",
			Parents: []string{f.left.PostID, edit.PostID}, MergeGuard: messageRef(page.MergeGuard)}
		// The editor's copy expires. The helper's copy is still queued.
		time.Sleep(24 * time.Hour)
		must(t, owner.verifyMerge(t.Context(), g, in))
		if _, err := owner.changeGroup(in); err != nil {
			t.Fatal("a single expired copy hid a viable parent", err)
		}
	})
}

func TestGroupMergeGuardExpiredRosterForDepartedMember(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newMergeFixture(t, true)
		owner, helper := f.owner, f.helper
		must(t, owner.policy(helper.self.Name, Send))
		rename := offerChange(t, owner, GroupInput{Action: "rename", Group: f.room.ID, Name: "Revised"})
		leave := offerChange(t, helper, GroupInput{Action: "leave", Group: f.room.ID})
		copyTaskEvent(t, helper, owner, leave)
		time.Sleep(24 * time.Hour)
		copy := offeredCopy(t, owner, rename, helper)
		if state, err := owner.pendingDeliveryState(copy); err != nil || state != "expired" {
			t.Fatal("expected a pending roster to expire after the helper left", err)
		}
		g, err := owner.findGroup(f.room.ID)
		must(t, err)
		page, err := owner.groupDraft(t.Context(), g, GroupDraftQuery{Title: "Issue", ForMerge: true})
		must(t, err)
		if page.MergeGuard == "" || len(page.Recipients) != 1 || page.Recipients[0] != f.editor.self.Name {
			t.Fatal("former member affected the reviewed audience")
		}
		in := GroupInput{Action: "send", Group: f.room.ID, Title: "Issue", Text: "Combined",
			Parents: []string{f.left.PostID, f.right.PostID}, MergeGuard: messageRef(page.MergeGuard)}
		result, err := owner.changeGroup(in)
		must(t, err)
		if len(result.Deliveries) != 1 || result.Deliveries[0].To != f.editor.self.Name || result.Deliveries[0].ID == "" {
			t.Fatal("expired roster for a departed member blocked the current recipient")
		}
	})
}
