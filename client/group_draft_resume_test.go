package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func resumeForTest(t *testing.T, p *Profile, g *groupState, title, before string) draftResumePage {
	t.Helper()
	disk := taskHistoryDisk(t, p)
	got, err := p.draftResume(t.Context(), g, GroupDraftQuery{Title: title, Before: messageRef(before)})
	must(t, err)
	if !maps.Equal(disk, taskHistoryDisk(t, p)) {
		t.Fatal("resume changed this profile")
	}
	if got.GroupID != g.latest.Header.ID || got.Title != title || !validID.MatchString(got.Snapshot) || got.Source == "" || got.Versions == nil || len(got.Versions) > draftPageSize {
		t.Fatal("wrong scope or page", got)
	}
	raw, err := json.Marshal(got)
	must(t, err)
	for _, hidden := range []string{"PRIVATE_", hash(p.card().Key)[:24], `"group_name"`, `"text"`, `"files"`, `"sha256"`, `"filename"`, `"route"`, `"mentions"`, `"reply_to"`, `"received_id"`, `"members"`, `"merge_guard"`, `"publish_guard"`, `"policy"`} {
		if strings.Contains(string(raw), hidden) {
			t.Fatal("unexpected private or actionable data", hidden)
		}
	}
	return got
}

func TestGroupDraftResumeBranchesAndDiscussion(t *testing.T) {
	a, b := friends(t)
	namePeer(t, a, b.self.Name, "小王", "编辑")
	room := newGroupTest(t, a, "PRIVATE_Room", b.self.Name)
	copyTaskEvent(t, a, b, room)
	g, err := a.findGroup(room.ID)
	must(t, err)
	const title = "周刊"
	lookup := func() draftResumePage { return resumeForTest(t, a, g, title, "") }
	send := func(p *Profile, in GroupInput) string {
		t.Helper()
		in.Action, in.Group = "send", room.ID
		post := offerChange(t, p, in)
		if p == a {
			copyTaskEvent(t, a, b, post)
		} else {
			copyTaskEvent(t, b, a, post)
		}
		return post.PostID
	}
	draft := func(p *Profile, parents ...string) string {
		return send(p, GroupInput{Title: title, Text: "PRIVATE_body", Parents: parents})
	}
	root := draft(a)
	common := send(b, GroupInput{ReplyTo: root, Text: "PRIVATE_shared"})
	left, right := draft(a, root), draft(b, root)
	must(t, os.WriteFile(filepath.Join(b.path, "share", "PRIVATE_name.txt"), []byte("PRIVATE_attachment"), 0600))
	file := send(b, GroupInput{ReplyTo: common, Files: []string{"PRIVATE_name.txt"}})
	send(a, GroupInput{ReplyTo: file, Text: "PRIVATE_nested"})
	send(b, GroupInput{ReplyTo: left, Text: "PRIVATE_mixed", Files: []string{"PRIVATE_name.txt"}})
	send(b, GroupInput{ReplyTo: left, Files: []string{"PRIVATE_name.txt"}})
	send(b, GroupInput{ReplyTo: right, Text: "PRIVATE_other"})
	send(a, GroupInput{Text: "PRIVATE_unlinked " + root})
	send(a, GroupInput{Title: title + "配图", Text: "PRIVATE_art", ReplyTo: root})
	must(t, os.Remove(filepath.Join(b.path, "share", "PRIVATE_name.txt")))
	page := lookup()
	if page.State != "parallel" || page.HeadCount != 2 || page.VersionCount != 3 || len(page.Versions) != 2 {
		t.Fatal("wrong heads", page)
	}
	for _, row := range page.Versions {
		want, err := a.draftFeedback(t.Context(), g, GroupDraftQuery{Title: title, PostID: messageRef(row.PostID)}, true)
		must(t, err)
		if row.Created <= 0 || row.History != "known" || !slices.Equal(row.Parents, []string{root}) || row.CommentCount != 3 || row.CommentCount != want.CommentCount || row.FileOnly != want.FileOnly || row.TaskSource != nil {
			t.Fatal("wrong discussion", row)
		}
		switch row.PostID {
		case left:
			if row.From != a.self.Name || row.FileOnly != 2 || len(row.Deliveries) != 1 || row.Deliveries[0].To != b.self.Name {
				t.Fatal("wrong outgoing head", row)
			}
		case right:
			if row.From != b.self.Name || row.DisplayName != "小王 · 编辑" || row.FileOnly != 1 || row.Deliveries != nil {
				t.Fatal("wrong incoming head", row)
			}
		default:
			t.Fatal("unexpected head", row)
		}
	}
	if !reflect.DeepEqual(page, lookup()) {
		t.Fatal("repeat read changed snapshot")
	}
	merge := draft(b, left, right)
	got := lookup()
	if got.State != "single" || got.HeadCount != 1 || got.VersionCount != 4 || len(got.Versions) != 1 {
		t.Fatal("lost merge", got)
	}
	row := got.Versions[0]
	if row.PostID != merge || row.CommentCount != 4 || row.FileOnly != 2 || !slices.Equal(row.Parents, []string{left, right}) {
		t.Fatal("double counted shared ancestor", row)
	}
}

func TestGroupDraftResumePartialAndUncertain(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Room", b.self.Name)
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	g, err := a.findGroup(room.ID)
	must(t, err)
	const title = "Issue"
	lookup := func() draftResumePage { return resumeForTest(t, a, g, title, "") }
	other := func(heading, reply string, parents ...string) string {
		return storeThreadPost(t, a, b, groupHeader{Kind: "post", ID: room.ID, Nonce: randomID(), Revision: 1, Title: heading, ReplyTo: reply, Parents: parents}, "PRIVATE_incoming")
	}
	first := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Text: "PRIVATE_cancelled"})
	must(t, a.cancel(first.Deliveries[0].ID))
	if v := lookup(); v.State != "not_found" || v.VersionCount != 0 || v.HeadCount != 0 || len(v.Versions) != 0 {
		t.Fatal("unpublished head leaked", v)
	}
	missing := randomID()
	branch := other(title, "", first.PostID, missing)
	other("", branch)
	other("", first.PostID)
	other("", missing)
	page := lookup()
	row := page.Versions[0]
	if page.State != "single" || page.VersionCount != 1 || row.History != "partial" || row.CommentCount != 1 || row.MissingParentCount != 1 || row.UnpublishedParentCount != 1 || row.TaskSource != nil {
		t.Fatal("unverified history became evidence", row)
	}
	edit := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Text: "PRIVATE_edit", Parents: []string{branch}})
	x, _ = pipe(t, a, b, true)
	deliver(t, x)
	must(t, a.cancel(edit.Deliveries[0].ID))
	row = lookup().Versions[0]
	out, err := a.readDraftOutgoing(t.Context(), g, GroupDraftQuery{Title: title})
	must(t, err)
	i := slices.IndexFunc(out.Versions, func(v draftOutgoingVersion) bool { return v.PostID == edit.PostID })
	if i < 0 || row.PostID != edit.PostID || !row.DeliveryUncertain || row.History != "partial" || row.TaskSource != nil || !slices.Equal(row.Deliveries, out.Versions[i].Deliveries) {
		t.Fatal("lost uncertain delivery", row)
	}
	other(title, "", edit.PostID)
	if row = lookup().Versions[0]; row.DeliveryUncertain || !row.AncestorDeliveryUncertain || row.Deliveries != nil {
		t.Fatal("misattributed earlier uncertainty", row)
	}
}

func TestGroupDraftResumeVerifiedSource(t *testing.T) {
	a, b, _, start, finish := draftTaskRoom(t)
	g, err := a.findGroup(start.ID)
	must(t, err)
	body := readManualTask(t, a, start).Summary.Text
	const title = "Issue"
	post := func(reply, text string, parents ...string) string {
		return storeThreadPost(t, a, b, groupHeader{Kind: "post", ID: start.ID, Nonce: randomID(), Revision: 1, Title: title, ReplyTo: reply, Parents: parents}, text)
	}
	root := post(finish.PostID, body)
	common := post("", "PRIVATE_merged", post("", "PRIVATE_left", root), post("", "PRIVATE_right", root))
	want := &draftTaskSource{TaskID: start.PostID, FirstPostID: root, FinishPostID: finish.PostID}
	lookup := func() draftResumePage { return resumeForTest(t, a, g, title, "") }
	if row := lookup().Versions[0]; row.PostID != common || !reflect.DeepEqual(row.TaskSource, want) {
		t.Fatal("missing unique source", row)
	}
	second := post("", body)
	post(finish.PostID, body, second)
	post(finish.PostID, "PRIVATE_wrong")
	post("", body, common, second)
	if page := lookup(); page.HeadCount != 3 || slices.ContainsFunc(page.Versions, func(row draftResumeVersion) bool { return row.TaskSource != nil }) {
		t.Fatal("guessed from text, later reply or multiple roots", page)
	}
	post(finish.PostID, body)
	for _, d := range finish.Deliveries {
		must(t, a.cancel(d.ID))
	}
	if page := lookup(); slices.ContainsFunc(page.Versions, func(row draftResumeVersion) bool { return row.TaskSource != nil }) {
		t.Fatal("cancelled source attached", page)
	}
}

func TestGroupDraftResumePagesAndStaleEvidence(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Room", b.self.Name)
	g, err := a.findGroup(room.ID)
	must(t, err)
	const title = "Issue"
	post := func(heading, reply string, parents ...string) string {
		return storeThreadPost(t, a, b, groupHeader{Kind: "post", ID: room.ID, Nonce: randomID(), Revision: 1, Title: heading, ReplyTo: reply, Parents: parents}, "PRIVATE_body")
	}
	root := post(title, "")
	var heads []string
	for range 2*draftPageSize + 1 {
		heads = append(heads, post(title, "", root))
	}
	slices.Sort(heads)
	latest := resumeForTest(t, a, g, title, "")
	if latest.NextBefore == "" {
		t.Fatal("missing cursor")
	}
	cursor := ""
	for end := len(heads); end > 0; {
		page := resumeForTest(t, a, g, title, cursor)
		start := max(0, end-draftPageSize)
		if page.Snapshot != latest.Snapshot || page.HeadCount != len(heads) || page.VersionCount != len(heads)+1 || len(page.Versions) != end-start || (page.NextBefore != "") != (start > 0) {
			t.Fatal("wrong page", page)
		}
		for i, v := range page.Versions {
			if v.PostID != heads[start+i] {
				t.Fatal("skipped or repeated head", v.PostID)
			}
		}
		cursor = page.NextBefore
		end = start
	}
	reject := func(name, token string) {
		t.Helper()
		page, err := a.draftResume(t.Context(), g, GroupDraftQuery{Title: name, Before: messageRef(token)})
		if !errors.Is(err, errDraftCursor) || !reflect.DeepEqual(page, draftResumePage{}) {
			t.Fatal("accepted mismatched cursor", err, page)
		}
	}
	reject("issue", latest.NextBefore)
	reject(title, root)
	draft, err := a.groupDraft(t.Context(), g, GroupDraftQuery{Title: title})
	must(t, err)
	reject(title, draft.NextBefore)
	ignored := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Other", Text: "PRIVATE_unrelated"})
	must(t, os.Remove(a.file("sent", ignored.Deliveries[0].ID)))
	post("", "")
	if page := resumeForTest(t, a, g, title, latest.NextBefore); page.Snapshot != latest.Snapshot {
		t.Fatal("off-topic posts changed the snapshot")
	}
	post("", heads[0])
	reject(title, latest.NextBefore)
	page := resumeForTest(t, a, g, title, "")
	namePeer(t, a, b.self.Name, "编辑", "校对")
	reject(title, page.NextBefore)
	page = resumeForTest(t, a, g, title, "")
	// Append a real linked comment after this request captured its index.
	ctx := &groupScanContext{Context: t.Context(), change: func() { post("", root) }}
	if got, err := a.draftResume(ctx, g, GroupDraftQuery{Title: title}); !errors.Is(err, errDraftCursor) || !reflect.DeepEqual(got, draftResumePage{}) {
		t.Fatal("released mixed snapshot", err, got)
	}
	reject(title, page.NextBefore)
}

func TestGroupDraftResumeRefusesAmbiguityAndCorruption(t *testing.T) {
	for _, kind := range []string{"ambiguous", "other title", "cycle", "corrupt reply", "damaged second copy"} {
		t.Run(kind, func(t *testing.T) {
			a, b, c := queueFriends(t)
			room := newGroupTest(t, a, "Room", b.self.Name, c.self.Name)
			g, err := a.findGroup(room.ID)
			must(t, err)
			root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_own"})
			h := groupHeader{Kind: "post", ID: room.ID, Nonce: randomID(), Revision: 1, Title: "Issue"}
			add := func(h groupHeader) string { return storeThreadPost(t, a, b, h, "PRIVATE_incoming") }
			switch kind {
			case "ambiguous":
				add(h)
				h.Title = "Another"
				add(h)
			case "other title":
				other := h
				other.Title = "Another"
				h.Nonce = randomID()
				h.Parents = []string{add(other)}
				add(h)
			case "cycle":
				other := h
				other.Nonce = randomID()
				other.Parents = []string{h.postID(hash(b.card().Key))}
				h.Parents = []string{add(other)}
				add(h)
			case "corrupt reply":
				h.Title = ""
				h.ReplyTo = root.PostID
				id := add(h)
				events, err := a.visibleGroupEvents(g)
				must(t, err)
				e, ok := uniqueGroupPost(events, id)
				if !ok {
					t.Fatal("missing reply")
				}
				must(t, os.Remove(a.file("inbox", e.InboxID)))
			case "damaged second copy":
				mail := offeredCopy(t, a, root, c)
				mail.Message.Text += "corrupt"
				must(t, writeJSON(a.file("sent", mail.Message.ID), mail))
			}
			if got, err := a.draftResume(t.Context(), g, GroupDraftQuery{Title: "Issue"}); err == nil || !reflect.DeepEqual(got, draftResumePage{}) {
				t.Fatal("returned incomplete evidence", err, got)
			}
		})
	}
}

func TestGroupDraftResumeScopeAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := friends(t)
		room := newGroupTest(t, a, "Room", b.self.Name)
		g, err := a.findGroup(room.ID)
		must(t, err)
		type query = GroupDraftQuery
		for _, q := range []query{{}, {Title: "Issue "}, {Title: "Issue", PostID: messageRef(randomID())}, {Title: "Issue", Before: "bad"}, {Title: "Issue", IncludeFileReplies: true}, {Title: "Issue", ListFiles: true}, {Title: "Issue", ForMerge: true}} {
			if got, err := a.draftResume(t.Context(), g, q); !errors.Is(err, errDraftResumeInput) || !reflect.DeepEqual(got, draftResumePage{}) {
				t.Fatal("expanded lookup", q, err, got)
			}
		}
		q := query{Title: "Issue"}
		private, projected := *g, *g
		private.privatePeer = b.self.Name
		projected.taskProjection = func(groupEvent) (GroupMessage, error) {
			t.Fatal("inspected projected mail")
			return GroupMessage{}, nil
		}
		for _, bad := range []*groupState{nil, &private, &projected} {
			if _, err := a.draftResume(t.Context(), bad, q); !errors.Is(err, errDraftResumeInput) {
				t.Fatal("accepted invalid group", err)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := a.draftResume(ctx, g, q); !errors.Is(err, context.Canceled) {
			t.Fatal("ignored cancellation", err)
		}
		must(t, a.policy(b.self.Name, Send))
		first := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_body"})
		if row := resumeForTest(t, a, g, q.Title, "").Versions[0]; row.PostID != first.PostID || row.Deliveries[0].State != "awaiting_owner" {
			t.Fatal("missing queue", row)
		}
		time.Sleep(24 * time.Hour)
		if page := resumeForTest(t, a, g, q.Title, ""); page.State != "not_found" || page.HeadCount != 0 || page.VersionCount != 0 || !a.regularMessage("pending", first.Deliveries[0].ID) {
			t.Fatal("expiry was ignored or mutated", page)
		}
		offerChange(t, a, GroupInput{Action: "rename", Group: room.ID, Name: "Changed"})
		if got, err := a.draftResume(t.Context(), g, q); !errors.Is(err, errGroupState) || !reflect.DeepEqual(got, draftResumePage{}) {
			t.Fatal("reused stale membership", err, got)
		}
	})
}

// The finish can change independently of the title, roster and discussion.
// File size and mtime alone cannot distinguish two candidate originals.
func TestGroupDraftResumeStaleTaskEvidence(t *testing.T) {
	a, b, _, start, finish := draftTaskRoom(t)
	g, err := b.findGroup(start.ID)
	must(t, err)
	text := readManualTask(t, b, start).Summary.Text
	q := GroupDraftQuery{Title: "Issue"}
	for range draftPageSize + 1 {
		storeThreadPost(t, b, a, groupHeader{Kind: "post", ID: start.ID, Revision: 1, Nonce: randomID(), Title: q.Title, ReplyTo: finish.PostID}, text)
	}
	first := resumeForTest(t, b, g, q.Title, "")
	if first.NextBefore == "" || slices.ContainsFunc(first.Versions, func(v draftResumeVersion) bool { return v.TaskSource == nil || v.TaskSource.TaskID != start.PostID }) {
		t.Fatal("missing verified source", first)
	}
	path := b.file("inbox", offeredCopy(t, a, finish, b).Message.ID)
	info, err := os.Stat(path)
	must(t, err)
	bytes, err := os.ReadFile(path)
	must(t, err)
	replaced := strings.Replace(string(bytes), text, strings.Repeat("x", len(text)), 1)
	if replaced == string(bytes) {
		t.Fatal("summary missing from fixture")
	}
	must(t, os.WriteFile(path, []byte(replaced), 0600))
	must(t, os.Chtimes(path, info.ModTime(), info.ModTime()))
	q.Before = messageRef(first.NextBefore)
	if got, err := b.draftResume(t.Context(), g, q); !errors.Is(err, errDraftCursor) || !reflect.DeepEqual(got, draftResumePage{}) {
		t.Fatal("stale task cursor returned a row", err, got)
	}
	changed := resumeForTest(t, b, g, q.Title, "")
	if changed.Snapshot == first.Snapshot || slices.ContainsFunc(changed.Versions, func(v draftResumeVersion) bool { return v.TaskSource != nil }) {
		t.Fatal("invalid finish retained a link", changed)
	}
}

func TestGroupDraftResumeRechecksSupersededReceipts(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Room", b.self.Name)
	g, err := a.findGroup(room.ID)
	must(t, err)
	const title = "Issue"
	base := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Text: "PRIVATE_pending"})
	for range draftPageSize + 1 {
		storeThreadPost(t, a, b, groupHeader{Kind: "post", ID: room.ID, Revision: 1, Nonce: randomID(), Title: title, Parents: []string{base.PostID}}, "PRIVATE_branch")
	}
	before := resumeForTest(t, a, g, title, "")
	if before.NextBefore == "" || before.VersionCount != draftPageSize+2 {
		t.Fatal("missing page", before)
	}
	must(t, a.cancel(base.Deliveries[0].ID))
	got, err := a.draftResume(t.Context(), g, GroupDraftQuery{Title: title, Before: messageRef(before.NextBefore)})
	if !errors.Is(err, errDraftCursor) || !reflect.DeepEqual(got, draftResumePage{}) {
		t.Fatal("accepted stale parent delivery", err, got)
	}
	after := resumeForTest(t, a, g, title, "")
	if after.HeadCount != before.HeadCount || after.VersionCount != before.VersionCount-1 || after.Snapshot == before.Snapshot {
		t.Fatal("did not recheck hidden parent", after)
	}
	for _, row := range after.Versions {
		if row.History != "partial" || row.UnpublishedParentCount != 1 || row.MissingParentCount != 0 || row.Deliveries != nil {
			t.Fatal("missing unpublished ancestor warning", row)
		}
	}
}
