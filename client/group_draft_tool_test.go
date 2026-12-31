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
