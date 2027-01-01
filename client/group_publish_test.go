package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

func (f mergeFixture) publication(t *testing.T, title string, branch bool, parents ...string) (GroupInput, publicationPreview) {
	t.Helper()
	in := GroupInput{Action: "prepare", Group: f.room.ID, Title: title, Text: "Check-in ends at 5.", Parents: parents, Branch: branch}
	before := mergeRecords(t, f.editor)
	result, err := f.editor.groupAction(t.Context(), in)
	must(t, err)
	preview := result.(publicationPreview)
	if !validHash.MatchString(preview.PublishGuard) || preview.GroupID != in.Group || preview.Title != in.Title || preview.Text != in.Text || preview.Branch != branch || !slices.Equal(preview.Parents, parents) ||
		len(preview.DiscussionSnapshots) != len(parents) || !reflect.DeepEqual(before, mergeRecords(t, f.editor)) {
		t.Fatal("invalid preview or side effect", preview)
	}
	in.Action = "publish"
	in.PublishGuard = messageRef(preview.PublishGuard)
	return in, preview
}

func (f mergeFixture) incomingComment(t *testing.T, target string) string {
	t.Helper()
	note := offerChange(t, f.owner, GroupInput{Action: "send", Group: f.room.ID, Text: "PRIVATE_Note", ReplyTo: target})
	copyTaskEvent(t, f.owner, f.editor, note)
	return note.PostID
}

func TestGroupPublishFirstRevisionAndMerge(t *testing.T) {
	for _, method := range []string{"cli", "mcp"} {
		t.Run(method, func(t *testing.T) {
			f := newMergeFixture(t, true)
			namePeer(t, f.editor, f.helper.self.Name, "PRIVATE_Label", "PRIVATE_Name")
			client, err := probeClient(t.Context(), f.editor)
			must(t, err)
			defer client.Close()
			post := func(title string, parents ...string) GroupChange {
				t.Helper()
				in, preview := f.publication(t, title, false, parents...)
				if !slices.Equal(preview.Recipients, []string{f.owner.self.Name, f.helper.self.Name}) {
					t.Fatal("incomplete roster")
				}
				in.Action, in.PublishGuard = "prepare", ""
				var cli, tool publicationPreview
				var raw bytes.Buffer
				fields := map[string]any{"title": title, "text": in.Text}
				if parents != nil {
					fields["parents"] = parents
				}
				data, err := json.Marshal(fields)
				must(t, err)
				must(t, f.editor.groupCommand(t.Context(), []string{"prepare", in.Group}, bytes.NewReader(data), &raw))
				must(t, json.Unmarshal(raw.Bytes(), &cli))
				must(t, invoke(t.Context(), client, "group", in, &tool))
				if strings.Contains(raw.String(), "PRIVATE_") || !reflect.DeepEqual(cli, tool) || cli.PublishGuard != preview.PublishGuard {
					t.Fatal("preview mismatch", cli, tool)
				}
				f.incomingComment(t, "")
				f.edit(t, "Other "+randomID()[:6], "PRIVATE_OTHER")
				in.Action, in.PublishGuard = "publish", messageRef(preview.PublishGuard)
				var result GroupChange
				if method == "cli" {
					fields["publish_guard"] = preview.PublishGuard
					data, err = json.Marshal(fields)
					must(t, err)
					raw.Reset()
					must(t, f.editor.groupCommand(t.Context(), []string{"publish", in.Group}, bytes.NewReader(data), &raw))
					must(t, json.Unmarshal(raw.Bytes(), &result))
				} else {
					must(t, invoke(t.Context(), client, "group", in, &result))
				}
				if result.PostID == "" || len(result.Deliveries) != 2 {
					t.Fatal("missing approvals", result)
				}
				for _, d := range result.Deliveries {
					if d.State != "awaiting_owner" || !slices.Contains(preview.Recipients, d.To) {
						t.Fatal("unapproved delivery", d)
					}
				}
				f.reject(t, in)
				return result
			}
			first := post("Editor")
			post("Editor", first.PostID)
			f.incomingComment(t, f.left.PostID)
			post("Issue", f.left.PostID, f.right.PostID)
		})
	}
}

func TestGroupPublishRejectsChangedAudience(t *testing.T) {
	for _, action := range []string{"add", "remove", "leave", "rejoin", "rename", "blocked", "closed"} {
		t.Run(action, func(t *testing.T) {
			f := newMergeFixture(t, action != "add")
			v := f.edit(t, "Report", "Original")
			first, _ := f.publication(t, "Fresh", false)
			revision, _ := f.publication(t, "Report", false, v.PostID)
			merge, _ := f.publication(t, "Issue", false, f.left.PostID, f.right.PostID)
			switch action {
			case "rejoin":
				f.roster(t, "remove", f.helper)
				f.roster(t, "add", f.helper)
			case "blocked":
				must(t, f.editor.policy(f.helper.self.Name, Blocked))
			case "closed":
				f.roster(t, "close", nil)
			default:
				f.roster(t, action, f.helper)
			}
			for _, in := range []GroupInput{first, revision, merge} {
				f.reject(t, in)
			}
			if action == "add" || action == "rejoin" {
				legacy := revision
				legacy.Action, legacy.PublishGuard = "send", ""
				f.reject(t, legacy)
				refreshed, view := f.publication(t, "Report", false, v.PostID)
				if !slices.Contains(view.Recipients, f.helper.self.Name) || refreshed.PublishGuard == revision.PublishGuard {
					t.Fatal("missing new member", view)
				}
				_, err := f.editor.groupAction(t.Context(), refreshed)
				must(t, err)
			}
		})
	}
}

func TestGroupPublishLinkedFeedbackDuringWrite(t *testing.T) {
	for _, during := range []string{"ancestor", "nested", "merge", "unrelated"} {
		t.Run(during, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newMergeFixture(t, false)
				root := f.edit(t, "Copy", "Old")
				head := f.edit(t, "Copy", "Current", root.PostID)
				target := root.PostID
				if during == "nested" {
					target = f.incomingComment(t, target)
				}
				if during == "unrelated" {
					target = f.incomingComment(t, "")
				}
				title, parents := "Copy", []string{head.PostID}
				if during == "merge" {
					title, parents = "Issue", []string{f.left.PostID, f.right.PostID}
					target = f.incomingComment(t, f.left.PostID)
				}
				in, _ := f.publication(t, title, false, parents...)
				other, err := openProfile(f.editor.path)
				must(t, err)
				held, err := other.profileLock(".pending.lock")
				must(t, err)
				defer held.Close()
				done := make(chan error, 1)
				go func() { _, e := f.editor.groupAction(t.Context(), in); done <- e }()
				synctest.Wait()
				if len(done) != 0 {
					t.Fatal("writer skipped pending lock")
				}
				if lk, err := other.profileLock(".groups.lock"); !errors.Is(err, errBusy) {
					if lk != nil {
						lk.Close()
					}
					t.Fatal("writer skipped group lock")
				}
				f.incomingComment(t, target)
				before := mergeRecords(t, f.editor)
				must(t, held.Close())
				err = <-done
				if during == "unrelated" {
					must(t, err)
				} else if !errors.Is(err, errPublishChanged) || !reflect.DeepEqual(before, mergeRecords(t, f.editor)) {
					t.Fatal("changed feedback not protected", err)
				}
			})
		})
	}
}

func TestGroupPublishBoundProposalAndBranch(t *testing.T) {
	f := newMergeFixture(t, false)
	in, _ := f.publication(t, "Issue", false, f.left.PostID, f.right.PostID)
	for _, mutate := range []func(*GroupInput){
		func(i *GroupInput) { i.Text += "!" },
		func(i *GroupInput) { i.Parents = []string{f.right.PostID, f.left.PostID} },
		func(i *GroupInput) { i.Title = "Another" },
		func(i *GroupInput) { i.Action = "send" },
		func(i *GroupInput) { i.PublishGuard = "" },
		func(i *GroupInput) { i.Files = []string{"article.md"} },
		func(i *GroupInput) { i.Action = "prepare" },
		func(i *GroupInput) { i.ReplyTo = f.root.PostID },
		func(i *GroupInput) { i.MergeGuard = i.PublishGuard },
		func(i *GroupInput) { i.Branch = true },
	} {
		changed := in
		mutate(&changed)
		f.reject(t, changed)
	}
	for _, source := range []string{f.left.PostID, f.root.PostID} {
		branch, _ := f.publication(t, "Issue", true, source)
		f.reject(t, GroupInput{Action: "prepare", Group: in.Group, Title: "Issue", Text: in.Text, Parents: []string{source}})
		f.edit(t, "Issue", "New parallel version", f.right.PostID)
		f.reject(t, branch)
		fresh, _ := f.publication(t, "Issue", true, source)
		_, err := f.editor.groupAction(t.Context(), fresh)
		must(t, err)
	}
}

func TestGroupPublishStrictToolAndCLI(t *testing.T) {
	f := newMergeFixture(t, false)
	in, _ := f.publication(t, "Index", false)
	before := mergeRecords(t, f.editor)
	client, err := probeClient(t.Context(), f.editor)
	must(t, err)
	defer client.Close()
	raw := `"title":"Index","text":"` + in.Text + `"`
	guard := `"publish_guard":"` + string(in.PublishGuard) + `"`
	prefix := `"group":"` + in.Group + `",`
	for _, body := range []string{
		raw, raw + `,"publish_guard":null`, raw + `,"publish_guard":""`,
		raw + "," + guard + "," + guard, raw + "," + guard + `,"branch":false`, raw + "," + guard + `,"files":[]`,
		raw + "," + guard + `,"mentions":null`, raw + "," + guard + `,"reply_to":""`,
		raw + "," + guard + `,"TITLE":"Index"`, raw + "," + guard + `,"task":{}`, raw + "," + guard + `,"text":"Change"`,
	} {
		var out bytes.Buffer
		if err := f.editor.groupCommand(t.Context(), []string{"publish", in.Group}, strings.NewReader("{"+body+"}"), &out); err == nil || out.Len() != 0 {
			t.Fatal("CLI accepted malformed proposal")
		}
		rejectDraftTool(t, client, "{"+prefix+`"action":"publish",`+body+"}")
	}
	for _, actions := range []string{`"action":"prepare","action":"send"`, `"action":"prepare","action":"publish"`, `"action":"send"`, `"action":"prepare"`} {
		rejectDraftTool(t, client, "{"+prefix+actions+","+raw+","+guard+"}")
	}
	rejectDraftTool(t, client, "{"+prefix+`"action":"prepare","action":"send",`+raw+"}")
	if !reflect.DeepEqual(before, mergeRecords(t, f.editor)) {
		t.Fatal("bad input changed saved mail")
	}
}
