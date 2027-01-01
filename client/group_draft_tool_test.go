package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Keep the public response independent of the implementation. In particular,
// old versions must include current:false, and empty results must include [].
type draftToolPage struct {
	Source       string `json:"source_notice"`
	State        string `json:"state"`
	GroupID      string `json:"group_id"`
	Title        string `json:"title"`
	HeadCount    int    `json:"head_count"`
	VersionCount int    `json:"version_count"`
	NextBefore   string `json:"next_before,omitempty"`
	Versions     []struct {
		DeliveryUncertain bool     `json:"delivery_uncertain,omitempty"`
		PostID            string   `json:"post_id"`
		From              string   `json:"from"`
		DisplayName       string   `json:"display_name,omitempty"`
		Text              string   `json:"text"`
		Parents           []string `json:"parents,omitempty"`
		Current           bool     `json:"current"`
		Created           int64    `json:"created"`
		FileCount         int      `json:"file_count,omitempty"`
	} `json:"versions"`
}

func readDraftTool(t *testing.T, p *Profile, group, title, postID, before string) draftToolPage {
	t.Helper()
	query := map[string]string{"title": title}
	if postID != "" {
		query["post_id"] = postID
	}
	if before != "" {
		query["before"] = before
	}
	body, err := json.Marshal(query)
	must(t, err)
	var out bytes.Buffer
	if p.owner != "" {
		must(t, selectAgent(t.Context(), []string{"as", p.self.Name, "group", "draft", group}, bytes.NewReader(body), &out))
	} else {
		must(t, p.liveProfileCommand(t.Context(), []string{"group", "draft", group}, bytes.NewReader(body), &out))
	}
	client, err := probeClient(t.Context(), p)
	must(t, err)
	defer client.Close()
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "peerfinch_group", Arguments: map[string]any{"action": "draft", "group": group, "draft": query}})
	must(t, err)
	if result.IsError || len(result.Content) != 1 {
		t.Fatal("no MCP draft result", result)
	}
	fallback, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatal("missing MCP text response")
	}
	var page draftToolPage
	must(t, json.Unmarshal(out.Bytes(), &page))
	if page.Source == "" || page.Title != title || page.Versions == nil {
		t.Fatal("missing draft metadata", page)
	}
	// Compare the full JSON objects, including the MCP text fallback, against
	// the public fields. Unknown fields must not leak through either path.
	want, err := json.Marshal(page)
	must(t, err)
	structured, err := json.Marshal(result.StructuredContent)
	must(t, err)
	var expected any
	must(t, json.Unmarshal(want, &expected))
	for _, raw := range [][]byte{out.Bytes(), structured, []byte(fallback.Text)} {
		var got any
		must(t, json.Unmarshal(raw, &got))
		if !reflect.DeepEqual(got, expected) || bytes.Contains(raw, []byte("PRIVATE_")) {
			t.Fatalf("inconsistent or overbroad draft result %s", raw)
		}
	}
	return page
}

func TestGroupDraftToolVersions(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "lead"), newOwned(t, "editor")
	namePeer(t, a, b.self.Name, "编辑", "校对")
	room := newGroupTest(t, a, "Workshop", b.self.Name)
	copyTaskEvent(t, a, b, room)
	const title = "春刊 A"
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Text: "Original"})
	copyTaskEvent(t, a, b, root)
	left := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Text: "First edit", Parents: []string{root.PostID}})
	must(t, os.WriteFile(filepath.Join(b.path, "share", "PRIVATE_notes.txt"), []byte("PRIVATE_bytes"), 0600))
	right := offerChange(t, b, GroupInput{
		Action: "send", Group: room.ID, Title: title, Text: "Second edit <&>\n末段",
		Parents: []string{root.PostID}, Files: []string{"PRIVATE_notes.txt"},
		ReplyTo: root.PostID, Mentions: []string{a.self.Name},
	})
	copyTaskEvent(t, b, a, right)
	offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "春刊 AB", Text: "PRIVATE_other"})
	offerChange(t, a, GroupInput{Action: "send", Group: room.ID, ReplyTo: root.PostID, Text: "PRIVATE_reply 春刊 A"})
	other := newGroupTest(t, a, "Other", b.self.Name)
	offerChange(t, a, GroupInput{Action: "send", Group: other.ID, Title: title, Text: "PRIVATE_foreign"})

	local := readDraftTool(t, b, room.ID, title, "", "")
	if local.State != "single" || local.HeadCount != 1 || local.VersionCount != 2 || len(local.Versions) != 1 || local.Versions[0].PostID != right.PostID {
		t.Fatal("recipient saw an undelivered branch", local)
	}
	page := readDraftTool(t, a, room.Name, title, "", "")
	if page.GroupID != room.ID || page.State != "parallel" || page.HeadCount != 2 || page.VersionCount != 3 || len(page.Versions) != 2 || page.NextBefore != "" {
		t.Fatal("wrong parallel views", page)
	}
	seen := map[string]bool{}
	for _, v := range page.Versions {
		if !v.Current || v.Created <= 0 || !slices.Equal(v.Parents, []string{root.PostID}) || seen[v.PostID] {
			t.Fatal("missing parent or repeated version", v)
		}
		seen[v.PostID] = true
		switch v.PostID {
		case left.PostID:
			if v.Text != "First edit" || v.From != a.self.Name || v.FileCount != 0 {
				t.Fatal("wrong local draft", v)
			}
		case right.PostID:
			if v.Text != "Second edit <&>\n末段" || v.From != b.self.Name || v.DisplayName != "编辑 · 校对" || v.FileCount != 1 {
				t.Fatal("wrong received draft", v)
			}
		default:
			t.Fatal("unexpected version", v)
		}
	}
	old := readDraftTool(t, a, room.ID, title, root.PostID, "")
	if old.State != "parallel" || old.HeadCount != 2 || old.VersionCount != 3 || len(old.Versions) != 1 ||
		old.Versions[0].PostID != root.PostID || old.Versions[0].Current || old.Versions[0].Text != "Original" || old.NextBefore != "" {
		t.Fatal("exact lookup lost the title's state or returned a current draft", old)
	}
	merged := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Text: "Combined", Parents: []string{left.PostID, right.PostID}})
	single := readDraftTool(t, a, room.ID, title, "", "")
	if single.State != "single" || single.HeadCount != 1 || single.VersionCount != 4 || len(single.Versions) != 1 ||
		single.Versions[0].PostID != merged.PostID || !single.Versions[0].Current ||
		!slices.Equal(single.Versions[0].Parents, []string{left.PostID, right.PostID}) {
		t.Fatal("merge did not replace both branches", single)
	}
	for _, absent := range []string{"春刊", "春刊 a", strings.Repeat("文", 32)} {
		empty := readDraftTool(t, a, room.ID, absent, "", "")
		if empty.GroupID != room.ID || empty.State != "not_found" || empty.HeadCount != 0 || empty.VersionCount != 0 || len(empty.Versions) != 0 || empty.NextBefore != "" {
			t.Fatal("title match was not exact", empty)
		}
	}
}

func rejectDraftTool(t *testing.T, client *mcp.ClientSession, raw string) {
	t.Helper()
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "peerfinch_group", Arguments: json.RawMessage(raw)})
	must(t, err)
	data, err := json.Marshal(result)
	must(t, err)
	if !result.IsError || result.StructuredContent != nil || bytes.Contains(data, []byte("PRIVATE_")) {
		t.Fatal("MCP returned data for an invalid request", raw)
	}
}

func TestGroupDraftToolPages(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Room", b.self.Name)
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "Earlier"})
	// All nine branches have the same timestamp. Their IDs break ties.
	var want []string
	for i := 0; i < 9; i++ {
		h := groupHeader{Kind: "post", ID: room.ID, Revision: 1, Nonce: randomID(), Title: "Issue", Parents: []string{root.PostID}}
		want = append(want, storeThreadPost(t, a, b, h, "Edit"))
	}
	slices.Sort(want)
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	one := readDraftTool(t, a, room.ID, "Issue", want[0], "")
	if one.State != "parallel" || one.HeadCount != 9 || one.VersionCount != 10 || one.NextBefore != "" ||
		len(one.Versions) != 1 || one.Versions[0].PostID != want[0] || !one.Versions[0].Current {
		t.Fatal("could not select an older current branch", one)
	}
	var first, before string
	for end := len(want); end > 0; end -= draftPageSize {
		start := max(0, end-draftPageSize)
		page := readDraftTool(t, a, room.ID, "Issue", "", before)
		if page.State != "parallel" || page.HeadCount != 9 || page.VersionCount != 10 || len(page.Versions) != end-start || (page.NextBefore != "") != (start > 0) {
			t.Fatal("invalid draft page", page)
		}
		for i, v := range page.Versions {
			if v.PostID != want[start+i] || !v.Current {
				t.Fatal("missing or repeated draft", v)
			}
		}
		before = page.NextBefore
		if end == len(want) {
			// A different title must not invalidate this page boundary.
			first = before
			offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Another", Text: "PRIVATE_other"})
		}
		if before != "" {
			if !validID.MatchString(before) || slices.Contains(want, before) {
				t.Fatal("expected a scoped cursor")
			}
			rejectDraftTool(t, client, `{"action":"draft","group":"Room","draft":{"title":"Another","before":"`+before+`"}}`)
			rejectDraftTool(t, client, `{"action":"draft","group":"Room","draft":{"title":"Issue","post_id":"`+root.PostID+`","before":"`+before+`"}}`)
		}
	}
	// A new branch invalidates the old snapshot even while its boundary
	// post is still current. Both clients must ask for a fresh first page.
	offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "Later", Parents: []string{root.PostID}})
	stale := `{"title":"Issue","before":"` + first + `"}`
	var out bytes.Buffer
	if a.groupCommand(t.Context(), []string{"draft", room.ID}, strings.NewReader(stale), &out) == nil || out.Len() != 0 {
		t.Fatal("CLI accepted a stale draft page")
	}
	rejectDraftTool(t, client, `{"action":"draft","group":"Room","draft":`+stale+`}`)
}

func TestGroupDraftToolRejectsAmbiguousInput(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Room", b.self.Name)
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_body"})
	wrong := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Other", Text: "PRIVATE_other"})
	plain := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "PRIVATE_ordinary"})
	other := newGroupTest(t, a, "Elsewhere", b.self.Name)
	foreign := offerChange(t, a, GroupInput{Action: "send", Group: other.ID, Title: "Issue", Text: "PRIVATE_foreign"})
	// Hold any accidental send locally, even when testing a broken handler.
	must(t, a.policy(b.self.Name, Send))
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	outbox := names(filepath.Join(a.path, "outbox"))
	rejectCLI := func(raw string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		if a.groupCommand(t.Context(), args, strings.NewReader(raw), &out) == nil || out.Len() != 0 {
			t.Fatal("CLI widened the draft request", args, raw)
		}
	}
	rejectBoth := func(raw string) {
		t.Helper()
		rejectCLI(raw, "draft", "Room")
		rejectDraftTool(t, client, `{"action":"draft","group":"Room","draft":`+raw+`}`)
	}
	for _, id := range []string{wrong.PostID, foreign.PostID, plain.PostID, root.Deliveries[0].ID, randomID()} {
		rejectBoth(`{"title":"Issue","post_id":"` + id + `"}`)
	}
	for _, bad := range []string{
		`null`, `[]`, `{}`, `{"title":null}`, `{"title":false}`, `{"title":""}`, `{"title":" "}`, `{"title":" Issue"}`,
		`{"title":"` + strings.Repeat("文", 33) + `"}`, `{"Title":"Issue"}`, `{"title":"Issue","extra":1}`,
		`{"title":"\uD800"}`, `{"title":"a\u0000b"}`, `{"title":"Cafe\u0301"}`, `{"title":"a--b"}`,
		`{"title":"Other","title":"Issue"}`, `{"title":"Other","t\u0069tle":"Issue"}`,
		`{"title":"Issue","post_id":null}`, `{"title":"Issue","post_id":""}`, `{"title":"Issue","post_id":"../bad"}`,
		`{"title":"Issue","post_id":"` + wrong.PostID + `","post_id":"` + root.PostID + `"}`,
		`{"title":"Issue","before":null}`, `{"title":"Issue","before":""}`, `{"title":"Issue","before":"` + root.PostID + `"}`,
		`{"title":"Issue","post_id":"` + root.PostID + `","before":"` + randomID() + `"}`,
	} {
		rejectBoth(bad)
	}
	const good = `{"title":"Issue"}`
	padded := good + strings.Repeat(" ", maxDraftInput-len(good))
	var out bytes.Buffer
	must(t, a.groupCommand(t.Context(), []string{"draft", "Room"}, strings.NewReader(padded), &out))
	if !bytes.Contains(out.Bytes(), []byte(root.PostID)) {
		t.Fatal("lost a valid draft query at the input limit")
	}
	rejectCLI(padded+" ", "draft", "Room")
	for _, bad := range []string{"", good + "{}", `{"draft":` + good + `}`, `{"title":"` + string([]byte{0xff}) + `"}`} {
		rejectCLI(bad, "draft", "Room")
	}
	if a.groupCommand(t.Context(), []string{"draft", "Room"}, nil, &bytes.Buffer{}) == nil {
		t.Fatal("accepted missing stdin")
	}
	rejectCLI(good, "draft")
	rejectCLI(good, "draft", "Room", root.PostID)
	rejectCLI(`{"text":"never","draft":`+good+`}`, "send", "Room")
	for _, bad := range []string{
		`{"action":"draft","group":"Room"}`, `{"action":"draft","group":"Room","title":"Issue"}`,
		`{"action":"draft","draft":` + good + `}`, `{"action":"draft","group":"","draft":` + good + `}`,
		`{"action":"draft","group":"Elsewhere","group":"Room","draft":` + good + `}`,
		`{"action":"draft","group":"Room","draft":null,"draft":` + good + `}`,
		`{"action":"draft","action":"history","group":"Room"}`, `{"action":"draft","action":"send","group":"Room","text":"never"}`,
		`{"a\u0063tion":"draft","action":"history","group":"Room"}`,
		`{"action":"history","action":"draft","group":"Room","draft":` + good + `}`,
		`{"action":"history","group":"Room","draft":null}`, `{"action":"history","group":"Room","draft":` + good + `}`,
		`{"action":"send","group":"Room","text":"never","draft":null}`, `{"action":"send","group":"Room","text":"never","draft":` + good + `}`,
	} {
		rejectDraftTool(t, client, bad)
	}
	for _, extra := range []string{`"title":"Issue"`, `"post_id":"` + root.PostID + `"`, `"before":"` + randomID() + `"`, `"thread":"` + root.PostID + `"`, `"text":""`, `"files":[]`, `"parents":[]`, `"query":null`, `"task":null`, `"members":[]`, `"mentions":[]`, `"name":""`} {
		rejectDraftTool(t, client, `{"action":"draft","group":"Room","draft":`+good+`,`+extra+`}`)
	}
	var history GroupHistory
	must(t, invoke(t.Context(), client, "group", map[string]string{"action": "history", "group": "Room"}, &history))
	if len(history.Messages) != 3 || !slices.Equal(history.Heads["Issue"], []string{root.PostID}) ||
		!slices.Equal(outbox, names(filepath.Join(a.path, "outbox"))) || len(names(filepath.Join(a.path, "pending"))) != 0 {
		t.Fatal("invalid requests changed history or queued a message")
	}
}

// Exercise the offline example against both send handlers. The fixture has
// two edits by the same author. Both contacts require local owner review.
func TestGroupDraftReviseOne(t *testing.T) {
	const example = `{"title":"Switch chats","text":"FULL NEW TEXT","parents":["POST_ID"]}`
	var guide bytes.Buffer
	must(t, guideCommand([]string{"groups"}, &guide))
	help := cliHelp([]string{"help", "group"})
	if !strings.Contains(help, "peerfinch guide groups") || !strings.Contains(help, example) || !strings.Contains(guide.String(), example) {
		t.Fatal("missing offline single revision example")
	}
	for _, method := range []string{"cli", "mcp"} {
		t.Run(method, func(t *testing.T) {
			f := newMergeFixture(t, true)
			editor, group := f.editor, f.room.ID
			wrong := f.edit(t, "Issue·Art", "Other title")
			client, err := probeClient(t.Context(), editor)
			must(t, err)
			defer client.Close()
			before := mergeRecords(t, editor)
			var history GroupHistory
			must(t, invoke(t.Context(), client, "group", map[string]string{"action": "history", "group": group, "post_id": f.left.PostID}, &history))
			if len(history.Messages) != 1 || !strings.Contains(history.Source, "messages[].post_id") || !strings.Contains(history.Source, "messages[].id") {
				t.Fatal("missing shared post and copy ID guidance")
			}
			row := history.Messages[0]
			page := readDraftTool(t, editor, group, row.Title, row.PostID, "")
			if row.ID == row.PostID || row.PostID != f.left.PostID || page.HeadCount != 2 || len(page.Versions) != 1 || page.Versions[0].Text != "English" || !page.Versions[0].Current {
				t.Fatal("wrong source version", row, page)
			}
			const text = "New first line.\n第二行。"
			send := func(id string) (GroupChange, error) {
				t.Helper()
				var args map[string]any
				must(t, json.Unmarshal([]byte(example), &args))
				args["title"], args["text"], args["parents"] = row.Title, text, []string{id}
				var post GroupChange
				if method == "mcp" {
					args["action"], args["group"] = "send", group
					err := invoke(t.Context(), client, "group", args, &post)
					return post, err
				}
				raw, err := json.Marshal(args)
				must(t, err)
				var out bytes.Buffer
				if err := editor.groupCommand(t.Context(), []string{"send", group}, bytes.NewReader(raw), &out); err != nil {
					return post, err
				}
				must(t, json.Unmarshal(out.Bytes(), &post))
				return post, nil
			}
			for _, id := range []string{row.ID, wrong.PostID} {
				if _, err := send(id); err == nil {
					t.Fatal("accepted a copy ID or different title as parent")
				}
			}
			if !reflect.DeepEqual(before, mergeRecords(t, editor)) {
				t.Fatal("lookup or invalid edit changed mail or approvals")
			}
			post, err := send(page.Versions[0].PostID)
			must(t, err)
			if post.PostID == "" || len(post.Deliveries) != 2 || post.Deliveries[0].ID == post.Deliveries[1].ID || post.Deliveries[0].To == post.Deliveries[1].To {
				t.Fatal("expected two distinct copies of one revision", post)
			}
			for _, d := range post.Deliveries {
				if d.State != "awaiting_owner" || d.To != f.owner.self.Name && d.To != f.helper.self.Name {
					t.Fatal("wrong audience or bypassed recipient policy", d)
				}
			}
			after := readDraftTool(t, editor, group, row.Title, "", "")
			if after.State != "parallel" || after.HeadCount != 2 || after.VersionCount != 4 || len(after.Versions) != 2 {
				t.Fatal("lost a branch or created duplicate edits", after)
			}
			edited, other := after.Versions[0], after.Versions[1]
			if edited.PostID != post.PostID {
				edited, other = other, edited
			}
			if edited.PostID != post.PostID || !slices.Equal(edited.Parents, []string{row.PostID}) || edited.Text != text ||
				other.PostID != f.right.PostID || other.Text != "Chinese" {
				t.Fatal("wrong parent, incomplete text or changed sibling", after)
			}
			old := readDraftTool(t, editor, group, row.Title, row.PostID, "")
			if len(old.Versions) != 1 || old.Versions[0].Current || old.Versions[0].Text != row.Text {
				t.Fatal("rewrote the source", old)
			}
		})
	}
}

func TestGroupDraftFileList(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "News", b.self.Name, c.self.Name)
	for _, p := range []*Profile{b, c} {
		copyTaskEvent(t, a, p, room)
	}
	const name = "撰稿.md"
	post := func(data string, parents ...string) GroupChange {
		t.Helper()
		in := GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "Cover note", Parents: parents}
		if data != "" {
			must(t, os.WriteFile(filepath.Join(a.path, "share", name), []byte(data), 0600))
			in.Files = []string{name}
		}
		change := offerChange(t, a, in)
		for _, p := range []*Profile{b, c} {
			copyTaskEvent(t, a, p, change)
		}
		return change
	}
	initial := post("")
	chosen := post("Draft A", initial.PostID)
	later := post("Draft B", chosen.PostID)
	offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "PRIVATE_TITLE", Text: "Other"})
	for _, p := range []*Profile{a, b, c} {
		before := mergeRecords(t, p)
		// The old exact-title query must keep names and local receipt IDs private.
		readDraftTool(t, p, room.ID, "Issue", chosen.PostID, "")
		client, err := probeClient(t.Context(), p)
		must(t, err)
		defer client.Close()
		for _, change := range []GroupChange{initial, chosen, later} {
			q := GroupDraftQuery{Title: "Issue", PostID: messageRef(change.PostID), ListFiles: true}
			raw, err := json.Marshal(q)
			must(t, err)
			var out bytes.Buffer
			must(t, p.groupCommand(t.Context(), []string{"draft", room.ID}, bytes.NewReader(raw), &out))
			result, err := client.CallTool(t.Context(), &mcp.CallToolParams{
				Name: "peerfinch_group", Arguments: map[string]any{"action": "draft", "group": room.ID, "draft": q},
			})
			must(t, err)
			if result.IsError || len(result.Content) != 1 {
				t.Fatal("missing file list")
			}
			structured, err := json.Marshal(result.StructuredContent)
			must(t, err)
			var page GroupDraftResult
			must(t, json.Unmarshal(out.Bytes(), &page))
			if page.GroupID != room.ID || page.Title != q.Title || page.HeadCount != 1 || page.VersionCount != 3 || len(page.Versions) != 1 {
				t.Fatal("wrong title scope", page)
			}
			row := page.Versions[0]
			if row.PostID != change.PostID || row.From != a.self.Name || row.Current != (change.PostID == later.PostID) || row.Files == nil {
				t.Fatal("wrong version or missing file list", row)
			}
			var received string
			files := []FileView{}
			if change.PostID != initial.PostID {
				data := "Draft A"
				if change.PostID == later.PostID {
					data = "Draft B"
				}
				files = append(files, FileView{Name: name, Size: int64(len(data)), SHA256: hash([]byte(data))})
				if p != a {
					received = offeredCopy(t, a, change, p).Message.ID
				}
			}
			if row.ReceivedID != received || !slices.Equal(row.Files, files) || row.FileCount != len(files) {
				t.Fatal("wrong local receipt or version", row)
			}
			var want any
			must(t, json.Unmarshal(out.Bytes(), &want))
			for _, body := range [][]byte{out.Bytes(), structured, []byte(result.Content[0].(*mcp.TextContent).Text)} {
				var got any
				must(t, json.Unmarshal(body, &got))
				if !reflect.DeepEqual(got, want) {
					t.Fatal("CLI and MCP differ")
				}
				for _, hidden := range []string{"PRIVATE_TITLE", "Cover note", `"text"`, `"bytes"`, `"deliveries"`, `"members"`, `"parents"`, `"merge_guard"`, `"recipients"`} {
					if bytes.Contains(body, []byte(hidden)) {
						t.Fatal("file list exposed", hidden)
					}
				}
			}
		}
		if !reflect.DeepEqual(before, mergeRecords(t, p)) {
			t.Fatal("lookup changed mail, approvals or shared files")
		}
	}
}

func TestGroupDraftFileListRequiresOneVerifiedVersion(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "News", b.self.Name)
	copyTaskEvent(t, a, b, room)
	must(t, os.WriteFile(filepath.Join(a.path, "share", "PRIVATE_file"), []byte("content"), 0600))
	post := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_note", Files: []string{"PRIVATE_file"}})
	copyTaskEvent(t, a, b, post)
	id := post.Deliveries[0].ID
	client, err := probeClient(t.Context(), b)
	must(t, err)
	defer client.Close()
	reject := func(q string) {
		t.Helper()
		var out bytes.Buffer
		if b.groupCommand(t.Context(), []string{"draft", room.ID}, strings.NewReader(q), &out) == nil || out.Len() > 0 {
			t.Fatal("accepted ambiguous file list", q)
		}
		rejectDraftTool(t, client, `{"action":"draft","group":"`+room.ID+`","draft":`+q+`}`)
	}
	prefix := `{"title":"Issue","post_id":"` + post.PostID + `",`
	good := prefix + `"list_files":true}`
	for _, extra := range []string{`"list_files":null`, `"list_files":false`, `"list_files":"true"`, `"LIST_FILES":true`, `"list_files":true,"list_files":true`, `"list_files":true,"for_merge":true`, `"list_files":true,"before":"` + randomID() + `"`} {
		reject(prefix + extra + "}")
	}
	reject(`{"title":"Issue","list_files":true}`)
	reject(strings.Replace(good, "Issue", "Other", 1))
	reject(strings.Replace(good, post.PostID, id, 1))
	path := b.file("inbox", id)
	t.Run("damaged", func(t *testing.T) {
		editGroupDeliveryCopy(t, path, func(e *Entry) { e.Digest = "" })
		reject(good)
	})
	// The roster may change after groupAction resolves the group but before
	// the final lookup returns the local copy ID.
	stale, err := b.findGroup(room.ID)
	must(t, err)
	renamed := offerChange(t, a, GroupInput{Action: "rename", Group: room.ID, Name: "New name"})
	copyTaskEvent(t, a, b, renamed)
	q := GroupDraftQuery{Title: "Issue", PostID: messageRef(post.PostID), ListFiles: true}
	if page, err := b.groupDraft(t.Context(), stale, q); err == nil || !reflect.DeepEqual(page, GroupDraftResult{}) {
		t.Fatal("file list used an outdated group snapshot")
	}
	current, err := b.findGroup(room.ID)
	must(t, err)
	page, err := b.groupDraft(t.Context(), current, q)
	must(t, err)
	if len(page.Versions) != 1 || page.Versions[0].ReceivedID != id {
		t.Fatal("rename lost an earlier attachment")
	}
	// A second copy of the same shared post cannot select an export target.
	var duplicate Entry
	must(t, readJSON(path, &duplicate))
	duplicate.Message.ID = randomID()
	duplicate.ReceivedAt++
	storePageEntry(t, b, "inbox", duplicate)
	must(t, b.indexIncoming(duplicate))
	reject(good)
}

// A request for individual opinions is often a reply to the draft. Reading
// only direct comments misses the replies to that request. Reading only the
// revised draft's ordinary thread also misses the earlier version.
func TestGroupDraftFeedbackTool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		product, dev, ops := newOwned(t, "product"), newOwned(t, "developer"), newOwned(t, "operations")
		room := newGroupTest(t, product, "Launch", dev.self.Name, ops.self.Name)
		for _, peer := range []*Profile{dev, ops} {
			copyTaskEvent(t, product, peer, room)
		}
		const title = "Release"
		send := func(p *Profile, in GroupInput) GroupChange {
			t.Helper()
			in.Action, in.Group = "send", room.ID
			change := offerChange(t, p, in)
			for _, peer := range []*Profile{product, dev, ops} {
				if p != peer {
					copyTaskEvent(t, p, peer, change)
				}
			}
			return change
		}
		root := send(product, GroupInput{Title: title, Text: "PRIVATE_original"})
		ask := send(product, GroupInput{ReplyTo: root.PostID, Mentions: []string{dev.self.Name, ops.self.Name}, Text: "One opinion each?"})
		first := send(dev, GroupInput{ReplyTo: ask.PostID, Text: "Try 5%. Ops says Friday is fine."})
		revised := send(product, GroupInput{Title: title, Parents: []string{root.PostID}, Text: "PRIVATE_revised"})
		sibling := send(dev, GroupInput{Title: title, Parents: []string{root.PostID}, Text: "PRIVATE_parallel"})
		send(ops, GroupInput{ReplyTo: sibling.PostID, Text: "PRIVATE_other opinion"})
		send(ops, GroupInput{Text: "PRIVATE_forwarded"})
		update := send(dev, GroupInput{ReplyTo: revised.PostID, Text: "Add rollback."})
		time.Sleep(25 * time.Hour)
		p, err := namedProfile(product.self.Name)
		must(t, err)
		client, err := probeClient(t.Context(), p)
		must(t, err)
		defer client.Close()
		before := mergeRecords(t, p)
		page := func(action, cursor string) draftCommentsPage {
			t.Helper()
			q := GroupDraftQuery{Title: title, PostID: messageRef(revised.PostID), Before: messageRef(cursor)}
			in, err := json.Marshal(q)
			must(t, err)
			var raw bytes.Buffer
			must(t, p.groupCommand(t.Context(), []string{"draft", room.ID, "--" + action}, bytes.NewReader(in), &raw))
			result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "peerfinch_group", Arguments: GroupInput{Action: action, Group: room.ID, Draft: &q}})
			must(t, err)
			if result.IsError || len(result.Content) != 1 {
				t.Fatal("missing feedback", result)
			}
			structured, err := json.Marshal(result.StructuredContent)
			must(t, err)
			var expected any
			must(t, json.Unmarshal(raw.Bytes(), &expected))
			for _, data := range [][]byte{structured, []byte(result.Content[0].(*mcp.TextContent).Text)} {
				var actual any
				must(t, json.Unmarshal(data, &actual))
				if !reflect.DeepEqual(actual, expected) || bytes.Contains(data, []byte("PRIVATE_")) {
					t.Fatal("MCP broadened or changed the lookup", string(data))
				}
			}
			var out draftCommentsPage
			must(t, json.Unmarshal(raw.Bytes(), &out))
			return out
		}
		early := page("discussion", "")
		if early.CommentCount != 3 || !early.OtherVersions || !early.IncludesReplies || slices.ContainsFunc(early.Comments, func(c draftComment) bool { return c.From == ops.self.Name }) {
			t.Fatal("credited a quote, forward or parallel review to operations", early)
		}
		question := send(ops, GroupInput{ReplyTo: update.PostID, Text: "Who is on call?"})
		late := send(ops, GroupInput{ReplyTo: ask.PostID, Text: "Avoid Friday."})
		current := page("discussion", "")
		if current.Snapshot == early.Snapshot || current.NextBefore == "" || current.CommentCount != 5 {
			t.Fatal("late answer missing", current)
		}
		older := page("discussion", current.NextBefore)
		if current.Snapshot != older.Snapshot || older.NextBefore != "" {
			t.Fatal("mixed pages")
		}
		want := map[string]string{ask.PostID: root.PostID, first.PostID: root.PostID, late.PostID: root.PostID, update.PostID: revised.PostID, question.PostID: revised.PostID}
		for _, c := range append(older.Comments, current.Comments...) {
			if want[c.PostID] != c.VersionPostID || (c.ReplyTo == ask.PostID) != (c.PostID == first.PostID || c.PostID == late.PostID) {
				t.Fatal("wrong version or addressee", c)
			}
			delete(want, c.PostID)
		}
		direct := page("comments", "")
		if len(want) != 0 || direct.IncludesReplies || direct.CommentCount != 2 {
			t.Fatal("lost an opinion or counted indirect replies as direct", want, direct)
		}
		send(dev, GroupInput{ReplyTo: question.PostID, Text: "I am."})
		q := `{"title":"Release","post_id":"` + revised.PostID + `"}`
		prefix := `{"action":"discussion","group":"` + room.ID + `",`
		for _, raw := range []string{
			prefix + `"draft":` + strings.TrimSuffix(q, "}") + `,"before":"` + current.NextBefore + `"}}`,
			prefix + `"draft":{"title":"Release"}}`,
			prefix + `"draft":` + strings.TrimSuffix(q, "}") + `,"list_files":false}}`,
			prefix + `"draft":` + strings.TrimSuffix(q, "}") + `,"title":"Release"}}`,
			prefix + `"draft":` + q + `,"before":"` + current.NextBefore + `"}`,
			prefix + `"action":"history"}`, prefix + `"action":"send","text":"never"}`,
			`{"action":"comments","group":"Launch","draft":` + q + `}`,
			prefix + `"draft":` + strings.Replace(q, revised.PostID, revised.Deliveries[0].ID, 1) + `}`,
		} {
			rejectDraftTool(t, client, raw)
		}
		t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
		rejectDraftTool(t, client, prefix+`"draft":`+q+`}`)
		if !reflect.DeepEqual(before, mergeRecords(t, p)) {
			t.Fatal("feedback lookup changed outgoing records")
		}
	})
}

func TestGroupDraftFileOnlyReplies(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Review", b.self.Name)
	copyTaskEvent(t, a, b, room)
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_body"})
	copyTaskEvent(t, a, b, root)
	const name = "PRIVATE_notes.md"
	must(t, os.WriteFile(filepath.Join(b.path, "share", name), nil, 0600))
	want := map[string]bool{}
	for i := 0; i < draftPageSize+1; i++ {
		post := offerChange(t, b, GroupInput{Action: "send", Group: room.ID, ReplyTo: root.PostID, Files: []string{name}})
		copyTaskEvent(t, b, a, post)
		want[post.PostID] = true
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	before := mergeRecords(t, a)
	q := GroupDraftQuery{Title: "Issue", PostID: messageRef(root.PostID)}
	read := func() draftCommentsPage {
		t.Helper()
		var raw json.RawMessage
		must(t, invoke(t.Context(), client, "group", GroupInput{Action: "discussion", Group: room.ID, Draft: &q}, &raw))
		var result draftCommentsPage
		must(t, json.Unmarshal(raw, &result))
		for _, term := range []string{"PRIVATE_", `"files"`, `"sha256"`, `"received_id"`, `"deliveries"`, `"members"`} {
			if bytes.Contains(raw, []byte(term)) {
				t.Fatal("unrelated data returned", term)
			}
		}
		return result
	}
	plain := read()
	if plain.CommentCount != 0 || plain.FileOnly != len(want) || plain.IncludesFileReplies || plain.NextBefore != "" || len(plain.FileOnlyReplies) != 0 {
		t.Fatal("changed a text-only lookup")
	}
	q.IncludeFileReplies = true
	first := read()
	q.Before = messageRef(first.NextBefore)
	last := read()
	if first.NextBefore == "" || len(first.FileOnlyReplies) != draftPageSize || len(last.FileOnlyReplies) != 1 || last.NextBefore != "" {
		t.Fatal("a page without text must still page file-only replies")
	}
	for _, page := range []draftCommentsPage{first, last} {
		if page.CommentCount != 0 || len(page.Comments) != 0 || !page.IncludesFileReplies || page.FileOnly != plain.FileOnly || page.Snapshot != plain.Snapshot {
			t.Fatal("changed the discussion or combined counts")
		}
		for _, r := range page.FileOnlyReplies {
			if !want[r.PostID] || r.From != b.self.Name || r.VersionPostID != root.PostID || r.ReplyTo != root.PostID || r.Depth != 1 {
				t.Fatal("wrong sender, link or repeated file-only post", r)
			}
			delete(want, r.PostID)
		}
	}
	if len(want) != 0 || !reflect.DeepEqual(before, mergeRecords(t, a)) {
		t.Fatal("missing replies or changed local queue")
	}
	input := `{"action":"discussion","group":"` + room.ID + `","draft":{"title":"Issue","post_id":"` + root.PostID + `","include_file_replies":true}}`
	for _, bad := range []string{
		strings.Replace(input, "discussion", "draft", 1),
		strings.Replace(input, "discussion", "comments", 1),
		strings.Replace(input, "true", "false", 1),
		strings.Replace(input, "true", "null", 1),
		strings.Replace(input, "true", `true,"include_file_replies":true`, 1),
	} {
		rejectDraftTool(t, client, bad)
	}
}
