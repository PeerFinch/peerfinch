package main

import (
	"errors"
	"maps"
	"slices"
	"testing"
)

func TestGroupDraftOutgoingSharedAliasAndLateJoin(t *testing.T) {
	useHome(t)
	author := newOwned(t, "editor")
	wang, chen := newOwned(t, "wang"), newOwned(t, "chen")
	const alias, title = "校对", "春刊"
	ownName(t, wang, alias)
	ownName(t, chen, alias)
	room := newGroupTest(t, author, "编辑部", wang.self.Name, chen.self.Name)
	for _, peer := range []*Profile{wang, chen} {
		if !slices.ContainsFunc(room.Members, func(m GroupMemberView) bool {
			return m.Name == peer.self.Name && m.DisplayName == alias
		}) {
			t.Fatal("expected both handles under the same display name", room.Members)
		}
		syncTaskCopies(t, author, peer)
	}
	first := offerChange(t, author, GroupInput{Action: "send", Group: room.ID, Title: title, Text: "PRIVATE_original"})
	for _, peer := range []*Profile{wang, chen} {
		syncTaskCopies(t, author, peer)
	}

	late := newOwned(t, "lin")
	offerChange(t, author, GroupInput{Action: "add", Group: room.ID, Members: []string{late.self.Name}})
	for _, peer := range []*Profile{wang, chen, late} {
		syncTaskCopies(t, author, peer)
	}
	must(t, author.policy(chen.self.Name, Send))
	edit := GroupInput{Action: "prepare", Group: room.ID, Title: title, Text: "新版", Parents: []string{first.PostID}}
	value, err := author.groupAction(t.Context(), edit)
	must(t, err)
	preview := value.(publicationPreview)
	if !slices.Equal(preview.Recipients, []string{wang.self.Name, chen.self.Name, late.self.Name}) {
		t.Fatal("revision preview lost a recipient", preview.Recipients)
	}
	edit.Action, edit.PublishGuard = "publish", messageRef(preview.PublishGuard)
	second := offerChange(t, author, edit)
	for _, peer := range []*Profile{wang, chen, late} {
		syncTaskCopies(t, author, peer)
	}

	client, err := probeClient(t.Context(), author)
	must(t, err)
	defer client.Close()
	page := checkOutgoingDraftMCP(t, client, author, room.ID, title, "")
	if page.VersionCount != 2 || len(page.Versions) != 2 || page.NextBefore != "" {
		t.Fatal("expected both outgoing revisions", page)
	}
	// Select by shared post ID, then match each handle to its own saved copy.
	check := func(post GroupChange, current bool, recipients ...*Profile) {
		t.Helper()
		i := slices.IndexFunc(page.Versions, func(v draftOutgoingVersion) bool { return v.PostID == post.PostID })
		if i < 0 {
			t.Fatal("missing revision", post.PostID)
		}
		row := page.Versions[i]
		if row.Current != current || row.Unpublished || row.DeliveryUncertain || len(row.Deliveries) != len(recipients) {
			t.Fatal("wrong revision or audience", row)
		}
		for _, peer := range recipients {
			id := offeredCopy(t, author, post, peer).Message.ID
			state := "delivered"
			if post.PostID == second.PostID && peer == chen {
				state = "awaiting_owner"
			}
			want := draftOutgoingDelivery{To: peer.self.Name, ID: id, State: state}
			if !slices.Contains(row.Deliveries, want) || peer.regularMessage("inbox", id) != (state == "delivered") {
				t.Fatal("receipt disagrees with selected copy or inbox", want, row)
			}
		}
	}
	check(first, false, wang, chen)
	check(second, true, wang, chen, late)

	before := taskHistoryDisk(t, late)
	visible := readDraftTool(t, late, room.ID, title, "", "")
	if visible.VersionCount != 1 || len(visible.Versions) != 1 || visible.Versions[0].PostID != second.PostID ||
		!visible.Versions[0].Current || !slices.Equal(visible.Versions[0].Parents, []string{first.PostID}) {
		t.Fatal("late joiner should see only the revision", visible)
	}
	query := GroupDraftQuery{Title: title, PostID: messageRef(first.PostID)}
	if _, err := late.groupAction(t.Context(), GroupInput{Action: "draft", Group: room.ID, Draft: &query}); !errors.Is(err, errDraftVersion) {
		t.Fatal("expected an inaccessible original", err)
	}
	next := GroupInput{Action: "prepare", Group: room.ID, Title: title, Text: "续稿", Parents: []string{second.PostID}, VisibleOnly: true}
	value, err = late.groupAction(t.Context(), next)
	must(t, err)
	review := value.(publicationPreview)
	if !review.VisibleOnly || !slices.Equal(review.HistoryGaps, []publicationGap{{first.PostID, "missing"}}) ||
		!maps.Equal(before, taskHistoryDisk(t, late)) {
		t.Fatal("missing history was not disclosed or preview changed the profile", review)
	}
}
