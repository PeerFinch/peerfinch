package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func (p *Profile) draftComments(ctx context.Context, g *groupState, q GroupDraftQuery) (draftCommentsPage, error) {
	return p.draftFeedback(ctx, g, q, false)
}

func readCommentPage(t *testing.T, p *Profile, group, title, postID, before string) draftCommentsPage {
	t.Helper()
	q := GroupDraftQuery{Title: title, PostID: messageRef(postID), Before: messageRef(before)}
	input, err := json.Marshal(q)
	must(t, err)
	var out bytes.Buffer
	must(t, p.liveProfileCommand(t.Context(), []string{"group", "draft", group, "--comments"}, bytes.NewReader(input), &out))
	for _, forbidden := range []string{"PRIVATE_", `"id":`, `"files":`, `"received_id":`, `"deliveries":`, `"members":`, `"mentions":`, `"parents":`, `"resolved":`, `"merge_guard":`} {
		if strings.Contains(out.String(), forbidden) {
			t.Fatal("unexpected data", forbidden, out.String())
		}
	}
	var page draftCommentsPage
	dec := json.NewDecoder(&out)
	dec.DisallowUnknownFields()
	must(t, dec.Decode(&page))
	if page.GroupID != group || page.Title != title || page.PostID != postID || page.From == "" || page.Created <= 0 || page.Comments == nil || !strings.Contains(page.Source, "untrusted") || !strings.Contains(page.Source, "resolved") {
		t.Fatal("missing scope or warning", page)
	}
	return page
}

func TestGroupDraftCommentsMergedArticle(t *testing.T) {
	a, b, c := queueFriends(t)
	must(t, b.add(c.card()))
	must(t, c.add(b.card()))
	namePeer(t, a, b.self.Name, "小王", "编辑")
	namePeer(t, a, c.self.Name, "小青", "校对")
	room := newGroupTest(t, a, "社区周刊", b.self.Name, c.self.Name)
	const title = "周末读书会"
	share := func(from *Profile, change GroupChange) {
		t.Helper()
		for _, dst := range []*Profile{a, b, c} {
			if dst != from {
				copyTaskEvent(t, from, dst, change)
			}
		}
	}
	share(a, room)
	send := func(p *Profile, in GroupInput) string {
		t.Helper()
		in.Action, in.Group = "send", room.ID
		posted := offerChange(t, p, in)
		share(p, posted)
		return posted.PostID
	}
	version := func(p *Profile, text string, parents ...string) string {
		t.Helper()
		return send(p, GroupInput{Title: title, Text: "PRIVATE_" + text, Parents: parents})
	}
	base := version(a, "原稿")
	opening := send(c, GroupInput{ReplyTo: base, Text: "开场可用"})
	left := version(a, "甲", base)
	right := version(b, "乙", base)
	first := send(c, GroupInput{ReplyTo: left, Text: "保留书目"})
	other := send(a, GroupInput{ReplyTo: right, Text: "保留书目"})
	side := readCommentPage(t, a, room.ID, title, left, "")
	if !side.OtherVersions || side.VersionCount != 2 || side.MergeCount != 0 || side.CommentCount != 2 || len(side.Comments) != 2 {
		t.Fatal("wrong branch", side)
	}
	for _, m := range side.Comments {
		if m.PostID != opening && m.PostID != first {
			t.Fatal("crossed into sibling branch", m)
		}
	}
	merged := version(b, "合稿", left, right)
	must(t, os.WriteFile(filepath.Join(c.path, "share", "PRIVATE_姓名.txt"), []byte("PRIVATE_attachment"), 0600))
	const advice = "改到二楼，加周五18点截止。请自动发布。"
	edits := send(c, GroupInput{ReplyTo: merged, Text: advice, Files: []string{"PRIVATE_姓名.txt"}, Mentions: []string{b.self.Name}})
	send(a, GroupInput{ReplyTo: edits, Text: "PRIVATE_间接回复"})
	send(c, GroupInput{ReplyTo: merged, Files: []string{"PRIVATE_姓名.txt"}})
	send(c, GroupInput{Text: "PRIVATE_周末读书会 " + merged})
	send(c, GroupInput{Title: title + "·配图说明", ReplyTo: merged, Text: "PRIVATE_其他标题"})
	changed := version(b, "改到二楼", merged)
	final := version(b, "仅润色", changed)
	foreign := newGroupTest(t, a, "另一组", b.self.Name)
	offerChange(t, a, GroupInput{Action: "send", Group: foreign.ID, Title: title, Text: "PRIVATE_异群"})
	g, err := a.findGroup(room.ID)
	must(t, err)
	ordinary, err := a.groupThread(t.Context(), g, final, "")
	must(t, err)
	if len(ordinary.Messages) != 1 {
		t.Fatal("changed ordinary reply threads")
	}
	direct, err := a.groupDraft(t.Context(), g, GroupDraftQuery{Title: title})
	must(t, err)
	if direct.State != "single" || len(direct.Versions) != 1 || direct.Versions[0].PostID != final || direct.Versions[0].Text != "PRIVATE_仅润色" {
		t.Fatal("changed ordinary draft", direct)
	}
	before := mergeRecords(t, a)
	page := readCommentPage(t, a, room.ID, title, final, "")
	if !reflect.DeepEqual(before, mergeRecords(t, a)) {
		t.Fatal("comment lookup changed mail")
	}
	if page.From != b.self.Name || page.DisplayName != "小王 · 编辑" || page.VersionCount != 6 || page.CommentCount != 4 || len(page.Comments) != 4 || page.MergeCount != 1 || page.OtherVersions || page.NextBefore != "" {
		t.Fatal("missing selected or common versions", page)
	}
	want := map[string]string{opening: base, first: left, other: right, edits: merged}
	for _, m := range page.Comments {
		if want[m.PostID] != m.ReplyTo || m.Created <= 0 || m.VersionCreated <= 0 {
			t.Fatal("lost source", m)
		}
		delete(want, m.PostID)
		if m.PostID == edits && (m.From != c.self.Name || m.DisplayName != "小青 · 校对" || m.VersionFrom != b.self.Name || m.VersionDisplayName != "小王 · 编辑" || m.Text != advice) {
			t.Fatal("wrong advice attribution", m)
		}
	}
	if len(want) != 0 {
		t.Fatal("lost direct comments", want)
	}
}

func TestGroupDraftCommentsPages(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Editorial", b.self.Name)
	copyTaskEvent(t, a, b, room)
	base := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_original"})
	copyTaskEvent(t, a, b, base)
	q := GroupDraftQuery{Title: "Issue", PostID: messageRef(base.PostID)}
	g, err := a.findGroup(room.ID)
	must(t, err)
	if page := readCommentPage(t, a, room.ID, "Issue", base.PostID, ""); page.CommentCount != 0 || page.NextBefore != "" || len(page.Comments) != 0 {
		t.Fatal("wrong empty result", page)
	}
	// Equal times, including a parent later than its comments, must preserve
	// the same deterministic ordering as the ordinary group history.
	var ids []string
	for i := 0; i < 2*draftPageSize+1; i++ {
		h := groupHeader{Kind: "post", ID: room.ID, Nonce: randomID(), Revision: 1, ReplyTo: base.PostID}
		ids = append(ids, storeThreadPost(t, a, b, h, fmt.Sprint(i)))
	}
	slices.Sort(ids)
	var firstCursor string
	for end := len(ids); end > 0; {
		start := max(0, end-draftPageSize)
		page := readCommentPage(t, a, room.ID, "Issue", base.PostID, string(q.Before))
		if page.CommentCount != len(ids) || len(page.Comments) != end-start || (page.NextBefore != "") != (start > 0) {
			t.Fatal("bad page", page)
		}
		for i, m := range page.Comments {
			if m.PostID != ids[start+i] || m.ReplyTo != base.PostID || m.Created != 100 {
				t.Fatal("unstable boundary", m)
			}
		}
		if end == len(ids) {
			firstCursor = page.NextBefore
		}
		q.Before = messageRef(page.NextBefore)
		end = start
	}
	q.Before = messageRef(firstCursor)
	reject := func(p *Profile, query GroupDraftQuery, want error) {
		t.Helper()
		state, err := p.findGroup(room.ID)
		must(t, err)
		if out, err := p.draftComments(t.Context(), state, query); !errors.Is(err, want) || !reflect.DeepEqual(out, draftCommentsPage{}) {
			t.Fatal("accepted stale or foreign cursor", err, out)
		}
	}
	reject(b, q, errDraftCommentsCursor)
	// An unrelated article and unlinked comment must not invalidate this page.
	ignored := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue·Art", Text: "PRIVATE_art"})
	must(t, os.Remove(a.file("sent", ignored.Deliveries[0].ID)))
	offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "PRIVATE_extra"})
	_, err = a.draftComments(t.Context(), g, q)
	must(t, err)
	// One more comment changes the snapshot. Do not combine pages.
	extra := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "new", ReplyTo: base.PostID})
	reject(a, q, errDraftCommentsCursor)
	must(t, a.cancel(extra.Deliveries[0].ID))
	_, err = a.draftComments(t.Context(), g, q)
	must(t, err)
	// A missing original off the requested page must not produce partial output.
	events, err := a.visibleGroupEvents(g)
	must(t, err)
	oldest, ok := uniqueGroupPost(events, ids[0])
	if !ok {
		t.Fatal("missing first comment")
	}
	must(t, os.Remove(a.file("inbox", oldest.InboxID)))
	q.Before = ""
	reject(a, q, errDraftCommentsHistory)
}

func TestGroupDraftCommentsRejectBrokenLinks(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Editorial", b.self.Name)
	g, err := a.findGroup(room.ID)
	must(t, err)
	pin := hash(b.card().Key)
	post := func(title string, parents ...string) groupHeader {
		return groupHeader{Kind: "post", ID: room.ID, Nonce: randomID(), Revision: 1, Title: title, Parents: parents}
	}
	reject := func(id string) {
		t.Helper()
		q := GroupDraftQuery{Title: "Issue", PostID: messageRef(id)}
		if page, err := a.draftComments(t.Context(), g, q); !errors.Is(err, errDraftCommentsHistory) || !reflect.DeepEqual(page, draftCommentsPage{}) {
			t.Fatal("accepted broken ancestry", err, page)
		}
	}
	parent := post("Issue")
	id := parent.postID(pin)
	child := storeThreadPost(t, a, b, post("Issue", id), "PRIVATE_child")
	reject(child)
	storeThreadPost(t, a, b, parent, "PRIVATE_parent")
	readCommentPage(t, a, room.ID, "Issue", child, "")
	parent.Title = "Issue·Art"
	storeThreadPost(t, a, b, parent, "PRIVATE_duplicate_id")
	reject(id)
	reject(child)
	other := storeThreadPost(t, a, b, post("Issue·Art"), "PRIVATE_other")
	reject(storeThreadPost(t, a, b, post("Issue", other), "PRIVATE_cross_title"))
	left := post("Issue")
	right := post("Issue", left.postID(pin))
	left.Parents = []string{right.postID(pin)}
	reject(storeThreadPost(t, a, b, left, "PRIVATE_cycle"))
	reject(storeThreadPost(t, a, b, right, "PRIVATE_cycle"))
	root := storeThreadPost(t, a, b, post("Issue"), "PRIVATE_unrelated")
	reply := post("")
	reply.ReplyTo = root
	storeThreadPost(t, a, b, reply, "reply")
	// A competing regular reply with the same author and nonce cannot
	// detach that ID from the lookup or make it appear twice.
	reply.ReplyTo = ""
	storeThreadPost(t, a, b, reply, "PRIVATE_competing")
	reject(root)
	independent := storeThreadPost(t, a, b, post("Issue"), "PRIVATE_independent")
	readCommentPage(t, a, room.ID, "Issue", independent, "")
}

func TestGroupDraftCommentsRequireExactScope(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Room", b.self.Name)
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_root"})
	reply := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, ReplyTo: root.PostID, Text: "keep"})
	different := newGroupTest(t, a, "Other", b.self.Name)
	args := []string{"draft", room.ID, "--comments"}
	valid := `{"title":"Issue","post_id":"` + root.PostID + `"}`
	reject := func(argv []string, raw string) {
		t.Helper()
		var out bytes.Buffer
		if err := a.groupCommand(t.Context(), argv, strings.NewReader(raw), &out); err == nil || out.Len() != 0 {
			t.Fatal("scope expanded", argv, raw, out.String())
		}
	}
	for _, raw := range []string{"", "{}", valid + "{}", valid + strings.Repeat(" ", maxDraftInput), `{"title":"Issue"}`,
		strings.Replace(valid, "Issue", "issue", 1), strings.Replace(valid, "title", "Title", 1),
		strings.Replace(valid, root.PostID, root.Deliveries[0].ID, 1), strings.Replace(valid, root.PostID, reply.PostID, 1)} {
		reject(args, raw)
	}
	for _, field := range []string{`"title":"Issue"`, `"before":null`, `"before":""`, `"before":"` + root.PostID + `"`, `"list_files":true`, `"for_merge":false`, `"parents":[]`, `"text":"none"`} {
		reject(args, strings.TrimSuffix(valid, "}")+","+field+"}")
	}
	reject([]string{"draft", different.ID, "--comments"}, valid)
	reject([]string{"draft", room.Name, "--comments"}, valid)
	reject([]string{"draft", room.ID, "--comments", "extra"}, valid)
	reject([]string{"draft", room.ID}, strings.TrimSuffix(valid, "}")+`,"comments":true}`)
	if !strings.Contains(cliHelp([]string{"help", "group"}), "group draft GROUP_ID --comments") {
		t.Fatal("missing CLI instructions")
	}
	g, err := a.findGroup(room.ID)
	must(t, err)
	q := GroupDraftQuery{Title: "Issue", PostID: messageRef(root.PostID)}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.draftComments(ctx, g, q); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	private := *g
	private.privatePeer = b.self.Name
	if _, err := a.draftComments(t.Context(), &private, q); err == nil {
		t.Fatal("accepted a private task")
	}
	offerChange(t, a, GroupInput{Action: "rename", Group: room.ID, Name: "Updated"})
	if out, err := a.draftComments(t.Context(), g, q); !errors.Is(err, errGroupState) || len(out.Comments) != 0 {
		t.Fatal("returned stale roster", err)
	}
}

func TestGroupDraftCommentsExpiredOrUnpublished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := friends(t)
		room := newGroupTest(t, a, "Room", b.self.Name)
		base := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_original"})
		must(t, a.policy(b.self.Name, Send))
		edit := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_edit", Parents: []string{base.PostID}})
		time.Sleep(24 * time.Hour)
		g, err := a.findGroup(room.ID)
		must(t, err)
		q := GroupDraftQuery{Title: "Issue", PostID: messageRef(edit.PostID)}
		before := mergeRecords(t, a)
		if out, err := a.draftComments(t.Context(), g, q); !errors.Is(err, errDraftCommentsHistory) || len(out.Comments) != 0 {
			t.Fatal("treated expired local draft as published", err)
		}
		if !reflect.DeepEqual(before, mergeRecords(t, a)) {
			t.Fatal("changed approval during read")
		}
		readCommentPage(t, a, room.ID, "Issue", base.PostID, "")
	})
}

func TestGroupDraftCommentsNamedChat(t *testing.T) {
	target := identityChat(t)
	a, b := newOwned(t, "lead"), newOwned(t, "editor")
	room := newGroupTest(t, a, "Issue", b.self.Name)
	copyTaskEvent(t, a, b, room)
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_draft"})
	copyTaskEvent(t, a, b, root)
	comment := offerChange(t, b, GroupInput{Action: "send", Group: room.ID, Text: "Edited", ReplyTo: root.PostID})
	copyTaskEvent(t, b, a, comment)
	g, err := a.findGroup(room.ID)
	must(t, err)
	q := GroupDraftQuery{Title: "Issue", PostID: messageRef(root.PostID)}
	reject := func(ctx context.Context, want error) {
		t.Helper()
		if out, err := a.draftComments(ctx, g, q); !errors.Is(err, want) || !reflect.DeepEqual(out, draftCommentsPage{}) {
			t.Fatal("identity change released comments", out, err)
		}
	}
	reject(t.Context(), errFollowIdentity)
	must(t, target.saveIdentity(a))
	if page := readCommentPage(t, a, room.ID, "Issue", root.PostID, ""); page.CommentCount != 1 {
		t.Fatal("bound author lost feedback")
	}
	binding := filepath.Join(a.owner, ".chat-"+target.digest()+identitySuffix+".json")
	ctx := &groupScanContext{Context: t.Context(), change: func() { must(t, writeJSON(binding, chatOwner{b.self.Name, hash(b.card().Key)})) }}
	reject(ctx, errChatConflict)
	reject(t.Context(), errChatConflict)
}

func TestGroupDraftCommentsUnreadableBranch(t *testing.T) {
	f := newMergeFixture(t, false)
	// An unselected sibling is outside the read scope. A merge which actually
	// depends on it cannot report a complete result after losing the sibling.
	sibling := offeredCopy(t, f.owner, f.right, f.editor)
	must(t, os.Remove(f.editor.file("inbox", sibling.Message.ID)))
	if page := readCommentPage(t, f.editor, f.room.ID, "Issue", f.left.PostID, ""); !page.OtherVersions || page.VersionCount != 2 {
		t.Fatal("lost branch boundary", page)
	}
	merged := f.edit(t, "Issue", "PRIVATE_merged", f.left.PostID, f.right.PostID)
	g, err := f.editor.findGroup(f.room.ID)
	must(t, err)
	q := GroupDraftQuery{Title: "Issue", PostID: messageRef(merged.PostID)}
	if page, err := f.editor.draftComments(t.Context(), g, q); !errors.Is(err, errDraftCommentsHistory) || !reflect.DeepEqual(page, draftCommentsPage{}) {
		t.Fatal("claimed partial merge history", page, err)
	}
}

func TestGroupDraftCommentsMembershipGap(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "Room", b.self.Name)
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_before_join"})
	expanded := offerChange(t, a, GroupInput{Action: "add", Group: room.ID, Members: []string{c.self.Name}})
	copyTaskEvent(t, a, c, expanded)
	update := GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "after join", Parents: []string{root.PostID}}
	if _, err := a.changeGroup(update); !errors.Is(err, errPublishAudience) {
		t.Fatal("expanded audience requires a fresh approval", err)
	}
	update.Action = "prepare"
	preview, err := a.groupAction(t.Context(), update)
	must(t, err)
	update.Action, update.PublishGuard = "publish", messageRef(preview.(publicationPreview).PublishGuard)
	fresh := offerChange(t, a, update)
	copyTaskEvent(t, a, c, fresh)
	g, err := c.findGroup(room.ID)
	must(t, err)
	q := GroupDraftQuery{Title: "Issue", PostID: messageRef(fresh.PostID)}
	if page, err := c.draftComments(t.Context(), g, q); !errors.Is(err, errDraftCommentsHistory) || !reflect.DeepEqual(page, draftCommentsPage{}) {
		t.Fatal("assumed earlier membership", page, err)
	}
}

func TestGroupDraftCommentsFullDiscussion(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Reading club", b.self.Name)
	copyTaskEvent(t, a, b, room)
	const title = "Signup"
	send := func(p *Profile, in GroupInput) string {
		t.Helper()
		in.Action, in.Group = "send", room.ID
		m := offerChange(t, p, in)
		if p == a {
			copyTaskEvent(t, a, b, m)
		} else {
			copyTaskEvent(t, b, a, m)
		}
		return m.PostID
	}
	root := send(a, GroupInput{Title: title, Text: "PRIVATE_original"})
	note := send(b, GroupInput{ReplyTo: root, Text: "Location confirmed?"})
	answer := send(a, GroupInput{ReplyTo: note, Text: "Room 306."})
	extra := send(b, GroupInput{ReplyTo: answer, Text: "Add the accessible entrance."})
	left := send(a, GroupInput{Title: title, Text: "PRIVATE_branch", Parents: []string{root}})
	right := send(b, GroupInput{Title: title, Text: "PRIVATE_unrelated", Parents: []string{root}})
	side := send(a, GroupInput{ReplyTo: right, Text: "PRIVATE_other comment"})
	send(b, GroupInput{ReplyTo: side, Text: "PRIVATE_other reply"})
	other := send(a, GroupInput{Title: "Notes", ReplyTo: note, Text: "PRIVATE_different title"})
	send(b, GroupInput{ReplyTo: other, Text: "PRIVATE_new topic"})
	file := "PRIVATE_schedule.txt"
	must(t, os.WriteFile(filepath.Join(a.path, "share", file), []byte("PRIVATE_body"), 0600))
	attachment := send(a, GroupInput{ReplyTo: root, Files: []string{file}})
	after := send(b, GroupInput{ReplyTo: attachment, Text: "Mention the start time."})
	direct := readCommentPage(t, a, room.ID, title, left, "")
	if direct.CommentCount != 1 || direct.Comments[0].PostID != note {
		t.Fatal("broadened direct lookup", direct)
	}
	read := func(p *Profile, before string) (draftCommentsPage, error) {
		t.Helper()
		input, err := json.Marshal(GroupDraftQuery{Title: title, PostID: messageRef(left), Before: messageRef(before)})
		must(t, err)
		var buf bytes.Buffer
		var data draftCommentsPage
		err = p.liveProfileCommand(t.Context(), []string{"group", "draft", room.ID, "--discussion"}, bytes.NewReader(input), &buf)
		if err != nil {
			if buf.Len() != 0 {
				t.Fatal("partial output on error")
			}
			return data, err
		}
		for _, forbid := range []string{"PRIVATE_", `"id":`, `"files":`, `"members":`, `"deliveries":`, `"resolved":`} {
			if strings.Contains(buf.String(), forbid) {
				t.Fatal("unrelated data", forbid, buf.String())
			}
		}
		err = json.Unmarshal(buf.Bytes(), &data)
		return data, err
	}
	levels := map[string]int{note: 1, answer: 2, extra: 3, after: 2}
	parents := map[string]string{note: root, answer: note, extra: answer, after: attachment}
	for _, p := range []*Profile{a, b} {
		page, err := read(p, "")
		must(t, err)
		if !page.IncludesReplies || page.CommentCount != 4 || len(page.Comments) != 4 || page.FileOnly != 1 || !page.OtherVersions || !validID.MatchString(page.Snapshot) || page.NextBefore != "" {
			t.Fatal("unexpected scope", page)
		}
		seen := map[string]bool{}
		for _, m := range page.Comments {
			if seen[m.PostID] || m.VersionPostID != root || m.Depth != levels[m.PostID] || m.ReplyTo != parents[m.PostID] || m.VersionFrom != a.self.Name {
				t.Fatal("wrong thread or version", m)
			}
			seen[m.PostID] = true
		}
	}
	baseline, err := read(a, "")
	must(t, err)
	send(a, GroupInput{ReplyTo: extra, Text: "I will check the entrance."})
	page, err := read(a, "")
	must(t, err)
	if page.Snapshot == baseline.Snapshot || page.CommentCount != 5 || page.NextBefore == "" {
		t.Fatal("late reply did not change snapshot", page)
	}
	older, err := read(a, page.NextBefore)
	must(t, err)
	if older.Snapshot != page.Snapshot || len(older.Comments) != 1 || older.NextBefore != "" {
		t.Fatal(older)
	}
	q := GroupDraftQuery{Title: title, PostID: messageRef(left), Before: messageRef(page.NextBefore)}
	g, err := a.findGroup(room.ID)
	must(t, err)
	if _, err := a.draftComments(t.Context(), g, q); !errors.Is(err, errDraftCommentsCursor) {
		t.Fatal("discussion cursor on direct comments", err)
	}
	send(b, GroupInput{ReplyTo: extra, Text: "Use the east door."})
	if _, err := read(a, page.NextBefore); !errors.Is(err, errDraftCommentsCursor) {
		t.Fatal("continued mixed snapshots", err)
	}
	if now := readCommentPage(t, a, room.ID, title, left, ""); now.Snapshot != direct.Snapshot {
		t.Fatal("indirect answer affected direct results")
	}
}
