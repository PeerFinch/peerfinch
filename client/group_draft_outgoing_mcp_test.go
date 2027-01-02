package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Compare both representations from the real in-memory MCP server with
// the entire CLI result. Neither fallback text nor structured data may
// include extra fields from a group post or the underlying sent entries.
func checkOutgoingDraftMCP(t *testing.T, client *mcp.ClientSession, p *Profile, group, title, before string) draftOutgoingPage {
	t.Helper()
	page := readOutgoingDraftCLI(t, p, group, title, before)
	saved := mergeRecords(t, p)
	q := GroupDraftQuery{Title: title, Before: messageRef(before)}
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "peerfinch_group", Arguments: GroupInput{Action: "outgoing", Group: group, Draft: &q},
	})
	must(t, err)
	if result.IsError || len(result.Content) != 1 || !reflect.DeepEqual(saved, mergeRecords(t, p)) {
		t.Fatal("MCP lookup failed or changed saved records", result)
	}
	fallback, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatal("missing text response")
	}
	want, err := json.Marshal(page)
	must(t, err)
	structured, err := json.Marshal(result.StructuredContent)
	must(t, err)
	var expected any
	must(t, json.Unmarshal(want, &expected))
	for _, raw := range [][]byte{structured, []byte(fallback.Text)} {
		var got any
		must(t, json.Unmarshal(raw, &got))
		if !reflect.DeepEqual(got, expected) || bytes.Contains(raw, []byte("PRIVATE_")) {
			t.Fatalf("inconsistent or overbroad outgoing response %s", raw)
		}
	}
	return page
}

func TestGroupDraftOutgoingMCPBranches(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "Workshop", b.self.Name, c.self.Name)
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	must(t, a.policy(c.self.Name, Send))
	namePeer(t, a, b.self.Name, "PRIVATE Label", "Office")
	must(t, os.WriteFile(filepath.Join(a.path, "share", "PRIVATE_note.txt"), []byte("PRIVATE_bytes"), 0600))
	const title = "春刊 A"
	root := offerChange(t, a, GroupInput{
		Action: "send", Group: room.ID, Title: title, Text: "PRIVATE_body",
		Files: []string{"PRIVATE_note.txt"}, Mentions: []string{b.self.Name},
	})
	deliver(t, x)
	branches := make(map[string]bool)
	var parents []string
	for range draftPageSize {
		edit := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Parents: []string{root.PostID}, Text: "PRIVATE_edit"})
		branches[edit.PostID] = true
		parents = append(parents, edit.PostID)
	}
	// One version is superseded by a peer. A cancelled merge must leave
	// every other branch current, including versions outside page one.
	storeThreadPost(t, a, b, groupHeader{ID: room.ID, Kind: "post", Revision: 1, Nonce: randomID(), Title: title, Parents: parents[:1]}, "PRIVATE_peer")
	delete(branches, parents[0])
	merge := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Parents: parents, Text: "PRIVATE_merge"})
	for _, d := range merge.Deliveries {
		must(t, a.cancel(d.ID))
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	seen := map[string]bool{}
	var first, before string
	for {
		page := checkOutgoingDraftMCP(t, client, a, room.ID, title, before)
		if page.State != "found" || page.VersionCount != draftPageSize+2 {
			t.Fatal("included peer's version or lost merge", page)
		}
		for _, v := range page.Versions {
			if seen[v.PostID] || v.Current != branches[v.PostID] || v.Unpublished != (v.PostID == merge.PostID) || len(v.Deliveries) != 2 {
				t.Fatal("wrong branch, receipt count or duplicate", v)
			}
			if v.PostID == root.PostID && (v.Deliveries[0].State != "delivered" || v.Deliveries[1].State != "awaiting_owner") {
				t.Fatal("lost per-recipient status", v)
			}
			seen[v.PostID] = true
		}
		if page.NextBefore == "" {
			break
		}
		first, before = page.NextBefore, page.NextBefore
	}
	if first == "" || len(seen) != draftPageSize+2 || !seen[root.PostID] || !seen[merge.PostID] {
		t.Fatal("incomplete outgoing pages")
	}
	empty := checkOutgoingDraftMCP(t, client, a, room.ID, "春刊 a", "")
	if empty.State != "not_found" || len(empty.Versions) != 0 {
		t.Fatal("case insensitive title", empty)
	}
	must(t, a.cancel(root.Deliveries[1].ID))
	rejectDraftTool(t, client, `{"action":"outgoing","group":"`+room.ID+`","draft":{"title":"春刊 A","before":"`+first+`"}}`)
}

func TestGroupDraftOutgoingMCPApprovalClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, c := queueFriends(t)
		room := newGroupTest(t, a, "Workshop", b.self.Name, c.self.Name)
		for _, peer := range []*Profile{b, c} {
			deliver(t, historyLink(t, a, peer, false))
		}
		must(t, a.policy(b.self.Name, Send))
		post := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_body"})
		time.Sleep(23 * time.Hour)
		must(t, a.decide(post.Deliveries[0].ID, "approve"))
		for _, peer := range []*Profile{b, c} {
			deliver(t, historyLink(t, a, peer, true))
		}
		client, err := probeClient(t.Context(), a)
		must(t, err)
		defer client.Close()
		check := func(expired bool) {
			t.Helper()
			page := checkOutgoingDraftMCP(t, client, a, room.ID, "Issue", "")
			v := page.Versions[0]
			if !v.Current || v.Unpublished || v.DeliveryUncertain || len(v.Deliveries) != 2 {
				t.Fatal("lost in-flight revision", v)
			}
			for _, d := range v.Deliveries {
				if d.State != "awaiting_receipt" || d.LocalApprovalExpired != (expired && d.To == b.self.Name) {
					t.Fatal("wrong approval clock for unconfirmed copy", d)
				}
			}
		}
		check(false)
		time.Sleep(time.Hour)
		check(true)
		// A decision for other contents cannot establish expiry.
		path := a.file("decisions", post.Deliveries[0].ID)
		var decision Decision
		must(t, readJSON(path, &decision))
		decision.Digest = hash([]byte("other contents"))
		must(t, writeJSON(path, decision))
		check(false)
	})
}

func TestGroupDraftOutgoingMCPRejectsMixedRequests(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Room", b.self.Name)
	must(t, a.policy(b.self.Name, Send))
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE_body"})
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	saved := mergeRecords(t, a)
	const draft = `{"title":"Issue"}`
	group := `"group":"` + room.ID + `"`
	base := `{"action":"outgoing",` + group
	for _, bad := range []string{
		`null`, `{}`, `{"title":null}`, `{"Title":"Issue"}`, `{"title":" Issue"}`,
		`{"title":"Other","t\u0069tle":"Issue"}`, `{"title":"Issue","before":null}`, `{"title":"Issue","before":""}`,
		`{"title":"Issue","before":"` + root.PostID + `"}`, `{"title":"Issue","post_id":"` + root.PostID + `"}`,
		`{"title":"Issue","list_files":false}`, `{"title":"Issue","for_merge":false}`, `{"title":"Issue","include_file_replies":false}`,
		`{"title":"` + strings.Repeat("a", maxDraftInput) + `"}`,
	} {
		rejectDraftTool(t, client, base+`,"draft":`+bad+`}`)
	}
	for _, extra := range []string{group, `"draft":null`, `"before":"` + randomID() + `"`, `"text":""`, `"files":[]`, `"thread":"` + root.PostID + `"`, `"query":null`, `"task":null`, `"branch":false`} {
		rejectDraftTool(t, client, base+`,`+extra+`,"draft":`+draft+`}`)
	}
	for _, raw := range []string{
		base + `}`, `{"action":"outgoing","group":"Room","draft":` + draft + `}`,
		base + `,"action":"history"}`, base + `,"action":"send","text":"never"}`,
		`{"a\u0063tion":"outgoing","action":"history",` + group + `}`,
		`{"action":"history","action":"outgoing",` + group + `,"draft":` + draft + `}`,
		`{"action":"outgoing","action":"draft",` + group + `,"draft":` + draft + `}`,
	} {
		rejectDraftTool(t, client, raw)
	}
	if !reflect.DeepEqual(saved, mergeRecords(t, a)) {
		t.Fatal("invalid lookup changed saved mail, reviews or outbox")
	}
}
