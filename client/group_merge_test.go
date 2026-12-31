package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

type mergeFixture struct {
	owner, editor, helper   *Profile
	room, root, left, right GroupChange
}

// The only transports in these tests are local file fixtures and an
// in-memory MCP session. Real send handlers always stop at owner review.
func newMergeFixture(t *testing.T, expanded bool) mergeFixture {
	t.Helper()
	a, b, c := queueFriends(t)
	must(t, b.add(c.card()))
	must(t, c.add(b.card()))
	must(t, b.policy(a.self.Name, Send))
	must(t, b.policy(c.self.Name, Send))
	names := []string{b.self.Name}
	if expanded {
		names = append(names, c.self.Name)
	}
	f := mergeFixture{owner: a, editor: b, helper: c, room: newGroupTest(t, a, "Launch", names...)}
	copyTaskEvent(t, a, b, f.room)
	if expanded {
		copyTaskEvent(t, a, c, f.room)
	}
	f.root = f.edit(t, "Issue", "Base")
	f.left = f.edit(t, "Issue", "English", f.root.PostID)
	f.right = f.edit(t, "Issue", "Chinese", f.root.PostID)
	return f
}

func (f mergeFixture) edit(t *testing.T, title, text string, parents ...string) GroupChange {
	t.Helper()
	post := offerChange(t, f.owner, GroupInput{Action: "send", Group: f.room.ID, Title: title, Text: text, Parents: parents})
	copyTaskEvent(t, f.owner, f.editor, post)
	return post
}

func (f mergeFixture) preview(t *testing.T, before string) GroupDraftResult {
	t.Helper()
	query := GroupDraftQuery{Title: "Issue", ForMerge: true, Before: messageRef(before)}
	body, err := json.Marshal(query)
	must(t, err)
	var out bytes.Buffer
	must(t, f.editor.groupCommand(t.Context(), []string{"draft", f.room.ID}, bytes.NewReader(body), &out))
	var local, remote GroupDraftResult
	must(t, json.Unmarshal(out.Bytes(), &local))
	client, err := probeClient(t.Context(), f.editor)
	must(t, err)
	defer client.Close()
	must(t, invoke(t.Context(), client, "group", map[string]any{"action": "draft", "group": f.room.ID, "draft": query}, &remote))
	if !reflect.DeepEqual(local, remote) || local.GroupID != f.room.ID || local.Title != "Issue" {
		t.Fatal("different CLI and MCP snapshots")
	}
	for _, forbidden := range []string{hash(f.owner.card().Key)[:24], hash(f.editor.card().Key)[:24], hash(f.helper.card().Key)[:24], "PRIVATE_", "PrivateLabel", "fingerprint", "policy", "bytes"} {
		if strings.Contains(out.String(), forbidden) {
			t.Fatal("draft exposed private fields", forbidden)
		}
	}
	return local
}

func (f mergeFixture) approved(t *testing.T) GroupInput {
	t.Helper()
	v := f.preview(t, "")
	if !validHash.MatchString(v.MergeGuard) || v.GroupName != f.room.Name || v.HeadCount != 2 || len(v.Versions) != 2 || v.NextBefore != "" {
		t.Fatal("incomplete merge preview", v)
	}
	return GroupInput{Action: "send", Group: f.room.ID, Title: "Issue", Text: "English + Chinese", Parents: []string{f.right.PostID, f.left.PostID}, MergeGuard: messageRef(v.MergeGuard)}
}

func mergeRecords(t *testing.T, p *Profile) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, folder := range []string{"outbox", "sent", "pending", "decisions", "cancelled", "share"} {
		dir := filepath.Join(p.path, folder)
		files, err := os.ReadDir(dir)
		must(t, err)
		for _, file := range files {
			path := filepath.Join(dir, file.Name())
			data, err := os.ReadFile(path)
			must(t, err)
			out[path] = hash(data)
		}
	}
	return out
}

func (f mergeFixture) reject(t *testing.T, in GroupInput) {
	t.Helper()
	before := mergeRecords(t, f.editor)
	if result, err := f.editor.groupAction(t.Context(), in); err == nil || result != nil {
		t.Fatal("stale or malformed merge accepted", result, err)
	}
	if !reflect.DeepEqual(before, mergeRecords(t, f.editor)) {
		t.Fatal("rejection changed saved mail, approvals, share or outbox")
	}
}

func TestGroupMergeGuardCommit(t *testing.T) {
	for _, method := range []string{"cli", "mcp"} {
		t.Run(method, func(t *testing.T) {
			f := newMergeFixture(t, true)
			namePeer(t, f.editor, f.helper.self.Name, "PrivateLabel", "Personal")
			namePeer(t, f.editor, f.owner.self.Name, "PrivateLabel", "Work")
			in := f.approved(t)
			f.edit(t, "Issue·Art", "PRIVATE_unrelated")
			page := f.preview(t, "")
			if page.MergeGuard != string(in.MergeGuard) || !slices.Equal(page.Recipients, []string{f.owner.self.Name, f.helper.self.Name}) {
				t.Fatal("unrelated title affected the reviewed audience")
			}
			data := []byte("Selected attachment")
			must(t, os.WriteFile(filepath.Join(f.editor.path, "share", "pf-"+hash(data)+"-brief.md"), data, 0600))
			in.Files = []string{"sha256:" + hash(data) + ":brief.md"}
			var result GroupChange
			if method == "cli" {
				body, err := json.Marshal(groupBody{Title: in.Title, Text: in.Text, Parents: in.Parents, Files: in.Files, MergeGuard: in.MergeGuard})
				must(t, err)
				var out bytes.Buffer
				must(t, f.editor.groupCommand(t.Context(), []string{"send", in.Group}, bytes.NewReader(body), &out))
				must(t, json.Unmarshal(out.Bytes(), &result))
			} else {
				client, err := probeClient(t.Context(), f.editor)
				must(t, err)
				defer client.Close()
				must(t, invoke(t.Context(), client, "group", in, &result))
			}
			if len(result.Deliveries) != 2 || result.PostID == "" {
				t.Fatal("missing recipients", result)
			}
			for _, d := range result.Deliveries {
				if !slices.Contains(page.Recipients, d.To) || d.State != "awaiting_owner" {
					t.Fatal("wrong audience or policy", d)
				}
				var e Entry
				must(t, readJSON(f.editor.file("sent", d.ID), &e))
				h, text, ok := parseGroup(e.Message.Text)
				if !ok || !slices.Equal(h.Parents, in.Parents) || text != in.Text || len(e.Message.Files) != 1 || !bytes.Equal(e.Message.Files[0].Bytes, data) || strings.Contains(e.Message.Text, page.MergeGuard) || strings.Contains(e.Message.Text, "PrivateLabel") {
					t.Fatal("guard, labels or incorrect merge on the wire")
				}
			}
			if after := f.preview(t, ""); after.HeadCount != 1 || after.MergeGuard != "" || len(after.Recipients) != 0 || after.GroupName != "" {
				t.Fatal("replayed merge guard available after commit")
			}
			f.reject(t, in)
		})
	}
}

func (f mergeFixture) roster(t *testing.T, action string, member *Profile) {
	t.Helper()
	in := GroupInput{Action: action, Group: f.room.ID}
	author := f.owner
	switch action {
	case "leave":
		author = member
	case "rename":
		in.Name = "Launch revised"
	case "add", "remove":
		in.Members = []string{member.self.Name}
	}
	change := offerChange(t, author, in)
	copyTaskEvent(t, author, f.editor, change)
}

func TestGroupMergeGuardRosterChanged(t *testing.T) {
	for _, op := range []string{"add", "remove", "leave", "rejoin", "rename", "closed", "removed", "self_left", "blocked"} {
		t.Run(op, func(t *testing.T) {
			f := newMergeFixture(t, op != "add")
			in := f.approved(t)
			switch op {
			case "rejoin":
				f.roster(t, "remove", f.helper)
				f.roster(t, "add", f.helper)
			case "removed":
				f.roster(t, "remove", f.editor)
			case "closed":
				f.roster(t, "close", nil)
			case "self_left":
				offerChange(t, f.editor, GroupInput{Action: "leave", Group: f.room.ID})
			case "blocked":
				must(t, f.editor.policy(f.helper.self.Name, Blocked))
			default:
				f.roster(t, op, f.helper)
			}
			f.reject(t, in)
			if op == "removed" || op == "closed" || op == "self_left" {
				var out bytes.Buffer
				if err := f.editor.groupCommand(t.Context(), []string{"draft", in.Group}, strings.NewReader(`{"title":"Issue","for_merge":true}`), &out); err == nil || out.Len() != 0 {
					t.Fatal("former member saw merge details")
				}
				return
			}
			if op != "blocked" {
				after := f.preview(t, "")
				if !validHash.MatchString(after.MergeGuard) || after.MergeGuard == string(in.MergeGuard) {
					t.Fatal("stale authorization survived membership or name change")
				}
			}
		})
	}
}

func TestGroupMergeGuardOutboxWait(t *testing.T) {
	for _, op := range []string{"branch", "new_member"} {
		t.Run(op, func(t *testing.T) {
			f := newMergeFixture(t, false)
			in := f.approved(t)
			in.Files = []string{"brief.md"}
			must(t, os.WriteFile(filepath.Join(f.editor.path, "share", "brief.md"), []byte("original audience"), 0600))
			before := mergeRecords(t, f.editor)
			unlock, err := f.editor.lockGroups(t.Context())
			must(t, err)
			defer unlock()
			ctx := &handoffAuditOutboxWait{Context: t.Context(), arrive: func() {
				if op == "branch" {
					f.edit(t, "Issue", "Additional correction", f.right.PostID)
				} else {
					f.roster(t, "add", f.helper)
				}
			}}
			got, err := f.editor.changeGroupLocked(ctx, in)
			if !errors.Is(err, errMergeChanged) || len(got.Deliveries) != 0 || !reflect.DeepEqual(before, mergeRecords(t, f.editor)) {
				t.Fatal("merge crossed an update while waiting for the outbox", err)
			}
		})
	}
}

func TestGroupMergeGuardPagesAndParents(t *testing.T) {
	f := newMergeFixture(t, false)
	in := f.approved(t)
	other := f.edit(t, "Issue·Art", "PRIVATE_caption")
	for _, bad := range [][]string{
		nil, {f.left.PostID}, {f.left.PostID, f.left.PostID}, {f.left.PostID, f.root.PostID},
		{f.left.PostID, other.PostID}, {f.left.PostID, f.right.PostID, f.root.PostID},
	} {
		attempt := in
		attempt.Parents = bad
		f.reject(t, attempt)
	}
	bad := in
	bad.Group = f.room.Name
	f.reject(t, bad)
	bad = in
	bad.Title = "Issue·Art"
	f.reject(t, bad)
	// A different writer with the very same local versions and audience
	// cannot use the editor's selection.
	g, err := f.owner.findGroup(f.room.ID)
	must(t, err)
	author, err := f.owner.groupDraft(t.Context(), g, GroupDraftQuery{ForMerge: true, Title: "Issue"})
	must(t, err)
	if author.MergeGuard == string(in.MergeGuard) || !validHash.MatchString(author.MergeGuard) {
		t.Fatal("guard failed to distinguish the writer")
	}
	bad = in
	bad.MergeGuard = messageRef(author.MergeGuard)
	f.reject(t, bad)

	for range 4 {
		f.edit(t, "Issue", "Parallel", f.root.PostID)
	}
	f.reject(t, in)
	page := f.preview(t, "")
	firstCursor := page.NextBefore
	if firstCursor == "" || len(page.Versions) != draftPageSize || page.HeadCount != 6 || !validHash.MatchString(page.MergeGuard) {
		t.Fatal("missing guarded draft page")
	}
	in.MergeGuard = messageRef(page.MergeGuard)
	in.Parents = nil
	for _, m := range page.Versions {
		in.Parents = append(in.Parents, m.PostID)
	}
	f.reject(t, in) // Just the newest page cannot cover all branches.
	plain := readDraftTool(t, f.editor, f.room.ID, "Issue", "", "")
	if plain.NextBefore == "" || plain.NextBefore == firstCursor {
		t.Fatal("plain and guarded cursors must differ")
	}
	f.edit(t, "Issue·Another", "PRIVATE_unrelated")
	more := f.preview(t, firstCursor)
	if more.MergeGuard != page.MergeGuard || len(more.Versions) != 2 || more.NextBefore != "" {
		t.Fatal("different title invalidated guarded page")
	}
	for _, m := range more.Versions {
		in.Parents = append(in.Parents, m.PostID)
	}
	f.roster(t, "add", f.helper)
	f.reject(t, in)
	g, err = f.editor.findGroup(f.room.ID)
	must(t, err)
	for _, q := range []GroupDraftQuery{
		{Title: "Issue", ForMerge: true, Before: messageRef(firstCursor)},
		{Title: "Issue", ForMerge: true, Before: messageRef(plain.NextBefore)},
		{Title: "Issue", Before: messageRef(firstCursor)},
	} {
		if _, err := f.editor.groupDraft(t.Context(), g, q); !errors.Is(err, errDraftCursor) {
			t.Fatal("stale or cross-mode page accepted", err)
		}
	}
	// Plain lookups retain their old cursor when only membership changed.
	readDraftTool(t, f.editor, f.room.ID, "Issue", "", plain.NextBefore)
	newPage := f.preview(t, "")
	in.MergeGuard = messageRef(newPage.MergeGuard)
	if _, err := f.editor.groupAction(t.Context(), in); err != nil {
		t.Fatal("all current parents should allow the reviewed merge", err)
	}
}

func TestGroupMergeGuardPublicationState(t *testing.T) {
	f := newMergeFixture(t, true)
	in := f.approved(t)
	// A queued revision counts. Cancelling just one path does not hide it.
	must(t, f.editor.policy(f.owner.self.Name, Free))
	must(t, f.editor.policy(f.helper.self.Name, Free))
	change := offerChange(t, f.editor, GroupInput{Action: "send", Group: f.room.ID, Title: "Issue", Text: "Updated", Parents: []string{f.right.PostID}})
	for _, copy := range change.Deliveries {
		if copy.State != "queued" {
			t.Fatal("expected a queued copy")
		}
	}
	must(t, f.editor.policy(f.owner.self.Name, Send))
	must(t, f.editor.policy(f.helper.self.Name, Send))
	f.reject(t, in)
	queued := f.preview(t, "")
	if queued.MergeGuard == string(in.MergeGuard) || queued.HeadCount != 2 {
		t.Fatal("queued branch did not replace its parent")
	}
	must(t, f.editor.cancel(change.Deliveries[0].ID))
	partial := f.preview(t, "")
	if partial.MergeGuard != queued.MergeGuard || partial.HeadCount != 2 {
		t.Fatal("one failed recipient hid a viable branch")
	}
	partialInput := in
	partialInput.Parents = []string{f.left.PostID, change.PostID}
	partialInput.MergeGuard = messageRef(partial.MergeGuard)
	must(t, f.editor.cancel(change.Deliveries[1].ID))
	f.reject(t, partialInput)
	if restored := f.preview(t, ""); restored.MergeGuard != string(in.MergeGuard) || restored.VersionCount != 3 {
		t.Fatal("fully unpublished revision replaced an active branch")
	}
}

func TestGroupMergeGuardChangedOriginal(t *testing.T) {
	f := newMergeFixture(t, false)
	in := f.approved(t)
	id := offeredCopy(t, f.owner, f.left, f.editor).Message.ID
	var e Entry
	must(t, readJSON(f.editor.file("inbox", id), &e))
	h, _, ok := parseGroup(e.Message.Text)
	if !ok {
		t.Fatal("bad fixture")
	}
	e.Message.Text = h.encode("Replaced content")
	storePageEntry(t, f.editor, "inbox", e)
	f.reject(t, in)
}

func TestGroupMergeGuardRejectsMalformed(t *testing.T) {
	f := newMergeFixture(t, false)
	in := f.approved(t)
	client, err := probeClient(t.Context(), f.editor)
	must(t, err)
	defer client.Close()
	before := mergeRecords(t, f.editor)
	reject := func(action, raw string) {
		t.Helper()
		var out bytes.Buffer
		if err := f.editor.groupCommand(t.Context(), []string{action, in.Group}, strings.NewReader(raw), &out); err == nil || out.Len() != 0 {
			t.Fatal("CLI accepted malformed request", raw)
		}
		if action == "draft" {
			raw = `{"draft":` + raw + `}`
		}
		rejectDraftTool(t, client, `{"action":"`+action+`","group":"`+in.Group+`",`+raw[1:])
	}
	for _, extra := range []string{
		`"for_merge":null`, `"for_merge":false`, `"for_merge":1`, `"for_merge":"true"`,
		`"for_merge":true,"for_merge":true`, `"for_merge":true,"post_id":"` + f.left.PostID + `"`,
		`"FOR_MERGE":true`, `"merge_guard":"` + string(in.MergeGuard) + `"`,
	} {
		reject("draft", `{"title":"Issue",`+extra+`}`)
	}
	body := `{"title":"Issue","text":"Combined","parents":["` + in.Parents[0] + `","` + in.Parents[1] + `"],`
	guard := `"merge_guard":"` + string(in.MergeGuard) + `"`
	for _, extra := range []string{
		`"merge_guard":null`, `"merge_guard":""`, `"merge_guard":" "`, `"merge_guard":1`, `"merge_guard":true`,
		`"merge_guard":"` + strings.Repeat("f", 64) + `"`, `"merge_guard":"` + strings.ToUpper(string(in.MergeGuard)) + `"`,
		`"MERGE_GUARD":"` + string(in.MergeGuard) + `"`, guard + `,` + guard, `"merge_guard":null,` + guard,
		guard + `,"merge_guard":null`, guard + `,"text":"Replaced"`, guard + `,"files":null`,
		guard + `,"for_merge":true`, guard + `,"title":"Issue"`,
	} {
		reject("send", body+extra+`}`)
	}
	reject("task", `{"op":"list",`+guard+`}`)
	for _, action := range []string{"history", "show", "list", "close", "task", "find", "rename", "draft"} {
		rejectDraftTool(t, client, `{"action":"`+action+`","group":"`+in.Group+`",`+guard+`}`)
	}
	if !reflect.DeepEqual(before, mergeRecords(t, f.editor)) {
		t.Fatal("invalid requests changed saved mail")
	}
}

func TestGroupMergeGuardRestartAndRosterEvidence(t *testing.T) {
	for _, which := range []string{"roster", "departure"} {
		t.Run(which, func(t *testing.T) {
			f := newMergeFixture(t, true)
			if which == "departure" {
				f.roster(t, "leave", f.helper)
			}
			in := f.approved(t)
			fresh, err := openProfile(f.editor.path)
			must(t, err)
			f.editor = fresh
			if after := f.approved(t); !reflect.DeepEqual(in, after) {
				t.Fatal("unchanged profile lost the reviewed versions on reopen")
			}
			g, err := fresh.findGroup(in.Group)
			must(t, err)
			control := g.latest
			if which == "departure" {
				control = g.departures[0]
			}
			must(t, os.Remove(fresh.file("inbox", control.InboxID)))
			f.reject(t, in)
			if result, err := fresh.groupDraft(t.Context(), g, GroupDraftQuery{Title: in.Title, ForMerge: true}); err == nil || len(result.Recipients) > 0 || result.MergeGuard != "" {
				t.Fatal("damaged membership record still yielded an audience")
			}
		})
	}
}

func TestGroupMergeGuardLockOrder(t *testing.T) {
	for _, during := range []string{"outbox", "pending"} {
		t.Run(during, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newMergeFixture(t, false)
				in := GroupInput{Action: "send", Group: f.room.ID, Title: "Issue", Text: "Combined", Parents: []string{f.left.PostID, f.right.PostID}}
				var update GroupChange
				if during == "pending" {
					update = offerChange(t, f.editor, GroupInput{Action: "send", Group: f.room.ID, Title: in.Title, Text: "Replacement", Parents: []string{f.right.PostID}})
					in.Parents[1] = update.PostID
				}
				g, err := f.editor.findGroup(in.Group)
				must(t, err)
				page, err := f.editor.groupDraft(t.Context(), g, GroupDraftQuery{Title: in.Title, ForMerge: true})
				must(t, err)
				in.MergeGuard = messageRef(page.MergeGuard)
				other, err := openProfile(f.editor.path)
				must(t, err)
				held, err := other.profileLock("." + during + ".lock")
				must(t, err)
				defer held.Close()
				done := make(chan error, 1)
				go func() { _, e := f.editor.groupAction(t.Context(), in); done <- e }()
				synctest.Wait()
				if len(done) > 0 {
					t.Fatal("guard did not wait for the expected lock")
				}
				if lk, err := other.profileLock(".groups.lock"); !errors.Is(err, errBusy) {
					if lk != nil {
						lk.Close()
					}
					t.Fatal("merge skipped the group lock")
				}
				if during == "outbox" {
					// The receiver must be able to index a new branch even
					// while a writer holds the group lock and waits to queue.
					if !f.editor.mu.TryLock() {
						t.Fatal("outbox wait blocked incoming mail")
					}
					f.edit(t, in.Title, "New branch", f.left.PostID)
					f.editor.mu.Unlock()
				} else {
					// A rejected draft can stop being a head during a pending
					// capacity check. The final comparison must see the change.
					lk, err := other.profileLock(".draft-index.lock")
					must(t, err) // Leave the receiver free during pending contention.
					must(t, lk.Close())
					must(t, other.cancel(update.Deliveries[0].ID))
				}
				before := mergeRecords(t, f.editor)
				must(t, held.Close())
				if err := <-done; !errors.Is(err, errMergeChanged) || !reflect.DeepEqual(before, mergeRecords(t, f.editor)) {
					t.Fatal("write crossed a stale merge while waiting", err)
				}
			})
		})
	}
}

func TestGroupMergeGuardOtherGroupAndParentLimit(t *testing.T) {
	f := newMergeFixture(t, false)
	in := f.approved(t)
	other := mergeFixture{owner: f.owner, editor: f.editor, helper: f.helper, room: newGroupTest(t, f.owner, "Elsewhere", f.editor.self.Name)}
	copyTaskEvent(t, f.owner, f.editor, other.room)
	other.root = other.edit(t, "Issue", "Base")
	other.left = other.edit(t, "Issue", "English", other.root.PostID)
	other.right = other.edit(t, "Issue", "Chinese", other.root.PostID)
	wrong := other.approved(t)
	wrong.MergeGuard = in.MergeGuard
	other.reject(t, wrong)

	for i := 2; i < maxGroupMembers; i++ {
		f.edit(t, "Issue", "Another edit", f.root.PostID)
	}
	atLimit := f.preview(t, "")
	if atLimit.HeadCount != maxGroupMembers || !validHash.MatchString(atLimit.MergeGuard) {
		t.Fatal("parent limit excluded a valid full merge")
	}
	f.edit(t, "Issue", "One more", f.root.PostID)
	if over := f.preview(t, ""); over.HeadCount != maxGroupMembers+1 || over.MergeGuard != "" || over.GroupName != "" || len(over.Recipients) != 0 {
		t.Fatal("too many parents still yielded a merge guard")
	}
}
