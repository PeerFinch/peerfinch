package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Use independent clients. Compare both MCP representations to the entire
// CLI receipt and independently require a metadata-only response.
func checkResumeTool(t *testing.T, client *mcp.ClientSession, p *Profile, group, title, before string) draftResumePage {
	t.Helper()
	saved := mergeRecords(t, p)
	query := GroupDraftQuery{Title: title, Before: messageRef(before)}
	body, err := json.Marshal(query)
	must(t, err)
	var out bytes.Buffer
	must(t, p.liveProfileCommand(t.Context(), []string{"group", "draft", group, "--resume"}, bytes.NewReader(body), &out))
	var page draftResumePage
	must(t, json.Unmarshal(out.Bytes(), &page))
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "peerfinch_group", Arguments: GroupInput{Action: "resume", Group: group, Draft: &query}})
	must(t, err)
	if result.IsError || len(result.Content) != 1 || !reflect.DeepEqual(saved, mergeRecords(t, p)) {
		t.Fatal("progress check failed or changed local records")
	}
	fallback, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatal("missing fallback")
	}
	structured, err := json.Marshal(result.StructuredContent)
	must(t, err)
	want, err := json.Marshal(page)
	must(t, err)
	var expected any
	must(t, json.Unmarshal(want, &expected))
	for _, raw := range [][]byte{structured, []byte(fallback.Text), out.Bytes()} {
		var got any
		must(t, json.Unmarshal(raw, &got))
		if !reflect.DeepEqual(got, expected) {
			t.Fatal("MCP and CLI returned different progress")
		}
		for _, extra := range []string{"PRIVATE_", `"files":`, `"text":`, `"received_id":`, `"reply_to":`, `"path":`, `"publish_guard":`, `"merge_guard":`} {
			if bytes.Contains(raw, []byte(extra)) {
				t.Fatal("metadata-only lookup returned unnecessary details")
			}
		}
	}
	if page.GroupID != group || page.Title != title || page.Source == "" || page.Snapshot == "" || page.Versions == nil {
		t.Fatal("missing required metadata")
	}
	return page
}

func TestGroupDraftResumeToolPages(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "Spring", b.self.Name, c.self.Name)
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	must(t, a.policy(c.self.Name, Send))
	namePeer(t, a, b.self.Name, "林", "校对")
	must(t, os.WriteFile(filepath.Join(a.path, "share", "PRIVATE_note.txt"), []byte("PRIVATE_bytes"), 0600))
	const title = "读书会 A"
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Text: "PRIVATE_root", Files: []string{"PRIVATE_note.txt"}})
	deliver(t, x)
	posts := map[string]bool{}
	for range draftPageSize {
		post := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Parents: []string{root.PostID}, Text: "PRIVATE_body"})
		posts[post.PostID] = true
		deliver(t, x)
	}
	storeThreadPost(t, a, b, groupHeader{ID: room.ID, Kind: "post", Revision: 1, Nonce: randomID(), Title: title, Parents: []string{root.PostID}}, "PRIVATE_peer")
	storeThreadPost(t, a, b, groupHeader{ID: room.ID, Kind: "post", Revision: 1, Nonce: randomID(), ReplyTo: root.PostID}, "PRIVATE_comment")
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	seen := map[string]bool{}
	var before, first, snapshot string
	var peer int
	for {
		page := checkResumeTool(t, client, a, room.ID, title, before)
		if page.State != "parallel" || page.HeadCount != draftPageSize+1 || page.VersionCount != draftPageSize+2 || len(page.Versions) == 0 || len(page.Versions) > draftPageSize {
			t.Fatal("missing branch, ancestor or page")
		}
		if before == "" {
			first, snapshot = page.NextBefore, page.Snapshot
		}
		if snapshot != page.Snapshot {
			t.Fatal("different snapshot across pages")
		}
		for _, row := range page.Versions {
			if seen[row.PostID] || row.PostID == root.PostID || row.History != "known" || row.CommentCount != 1 || row.FileOnly != 0 || row.TaskSource != nil {
				t.Fatal("wrong discussion, head or source")
			}
			if posts[row.PostID] {
				if row.From != a.self.Name || len(row.Deliveries) != 2 || row.Deliveries[0].To != b.self.Name || row.Deliveries[1].To != c.self.Name || row.Deliveries[0].State != "delivered" || row.Deliveries[1].State != "awaiting_owner" {
					t.Fatal("missing individual receipts")
				}
			} else {
				if row.From != b.self.Name || row.DisplayName == "" || len(row.Deliveries) != 0 {
					t.Fatal("wrong peer label or invented receipts")
				}
				peer++
			}
			seen[row.PostID] = true
		}
		if page.NextBefore == "" {
			break
		}
		before = page.NextBefore
	}
	if first == "" || len(seen) != len(posts)+1 || peer != 1 {
		t.Fatal("wrong set of branches")
	}
	empty := checkResumeTool(t, client, a, room.ID, "读书会 a", "")
	if empty.State != "not_found" || len(empty.Versions) != 0 {
		t.Fatal("substituted a similarly named draft")
	}
	storeThreadPost(t, a, b, groupHeader{ID: room.ID, Kind: "post", Revision: 1, Nonce: randomID(), ReplyTo: root.PostID}, "PRIVATE_late")
	rejectDraftTool(t, client, `{"action":"resume","group":"`+room.ID+`","draft":{"title":"读书会 A","before":"`+first+`"}}`)
	refreshed := checkResumeTool(t, client, a, room.ID, title, "")
	if refreshed.Snapshot == snapshot || refreshed.Versions[0].CommentCount != 2 {
		t.Fatal("late reply needs fresh summary")
	}
}

func TestGroupDraftResumeToolRejectsMixedRequests(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Room", b.self.Name)
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_body"})
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	saved := mergeRecords(t, a)
	group := `"group":"` + room.ID + `"`
	const title = `{"title":"Issue"}`
	base := `{"action":"resume",` + group
	args := []string{"draft", room.ID, "--resume"}
	for _, raw := range []string{
		`{}`, `null`, `{"title":null}`, `{"title":"Issue "}`, `{"title":"A","title":"Issue"}`, `{"title":"Issue","before":null}`,
		`{"title":"Issue","before":""}`, `{"title":"Issue","before":"` + root.PostID + `"}`, `{"title":"Issue","post_id":"` + root.PostID + `"}`,
		`{"title":"Issue","list_files":false}`, `{"title":"Issue","for_merge":false}`, `{"title":"Issue","include_file_replies":false}`,
		`{"title":"` + strings.Repeat("x", maxDraftInput) + `"}`,
	} {
		var out bytes.Buffer
		if err := a.groupCommand(t.Context(), args, strings.NewReader(raw), &out); err == nil || out.Len() != 0 {
			t.Fatal("accepted a mixed CLI request")
		}
		rejectDraftTool(t, client, base+`,"draft":`+raw+`}`)
	}
	for _, extra := range []string{group, `"draft":null`, `"before":"` + randomID() + `"`, `"files":[]`, `"text":""`, `"branch":false`, `"task":null`, `"action":"draft"`, `"action":"history"`, `"action":"send"`} {
		rejectDraftTool(t, client, base+`,`+extra+`,"draft":`+title+`}`)
	}
	rejectDraftTool(t, client, `{"action":"resume","group":"Room","draft":`+title+`}`)
	if !reflect.DeepEqual(saved, mergeRecords(t, a)) {
		t.Fatal("invalid read changed records")
	}
}
