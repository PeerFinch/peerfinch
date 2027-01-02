package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func readOutgoingDraftCLI(t *testing.T, p *Profile, group, title, before string) draftOutgoingPage {
	t.Helper()
	raw, err := json.Marshal(GroupDraftQuery{Title: title, Before: messageRef(before)})
	must(t, err)
	saved := mergeRecords(t, p)
	var out bytes.Buffer
	must(t, p.liveProfileCommand(t.Context(), []string{"group", "draft", group, "--outgoing"}, bytes.NewReader(raw), &out))
	if !reflect.DeepEqual(saved, mergeRecords(t, p)) {
		t.Fatal("lookup changed mail, approvals, share or outbox")
	}
	for _, secret := range []string{"PRIVATE", hash(p.card().Key)[:24], "display_name", "route", "filename", "fingerprint", "group_name", "policy", "reply_to", "mentions", "sha256"} {
		if strings.Contains(out.String(), secret) {
			t.Fatal("outgoing draft exposed", secret)
		}
	}
	var page draftOutgoingPage
	decoder := json.NewDecoder(&out)
	decoder.DisallowUnknownFields()
	must(t, decoder.Decode(&page))
	if decoder.Decode(new(any)) != io.EOF || page.GroupID != group || page.Title != title || page.Source == "" || page.Versions == nil {
		t.Fatal("missing outgoing draft fields", page)
	}
	return page
}

func TestGroupDraftOutgoingOwnRevisions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, c := queueFriends(t)
		room := newGroupTest(t, a, "PRIVATE Room", b.self.Name, c.self.Name)
		x, _ := pipe(t, a, b, false)
		deliver(t, x)
		namePeer(t, a, b.self.Name, "PRIVATE Label", "Office")
		must(t, a.policy(c.self.Name, Blocked))
		must(t, os.WriteFile(filepath.Join(a.path, "share", "PRIVATE.txt"), []byte("PRIVATE attachment"), 0600))
		const title = "昨日稿件"
		root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Text: "PRIVATE root", Files: []string{"PRIVATE.txt"}})
		deliver(t, x)
		got := readOutgoingDraftCLI(t, a, room.ID, title, "")
		if got.State != "found" || got.VersionCount != 1 || len(got.Versions) != 1 || got.NextBefore != "" {
			t.Fatal("missing first draft", got)
		}
		first := got.Versions[0]
		want := []draftOutgoingDelivery{
			{To: b.self.Name, ID: root.Deliveries[0].ID, State: "delivered"},
			{To: c.self.Name, State: "unavailable"},
		}
		if first.PostID != root.PostID || !first.Current || first.Unpublished || first.DeliveryUncertain || first.Created != time.Now().UnixMilli() ||
			first.Parents == nil || len(first.Parents) != 0 || !slices.Equal(first.Deliveries, want) {
			t.Fatal("wrong receipts", first)
		}
		if got := readOutgoingDraftCLI(t, b, room.ID, title, ""); got.State != "not_found" || got.VersionCount != 0 || len(got.Versions) != 0 {
			t.Fatal("recipient got the author's version", got)
		}
		time.Sleep(time.Millisecond)
		other := storeThreadPost(t, a, b, groupHeader{Kind: "post", ID: room.ID, Revision: 1, Nonce: randomID(), Title: title, Parents: []string{root.PostID}}, "PRIVATE peer edit")
		if got := readOutgoingDraftCLI(t, a, room.ID, title, ""); got.VersionCount != 1 || got.Versions[0].Current {
			t.Fatal("peer edit did not supersede my version", got)
		}
		edit := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Text: "PRIVATE edit", Parents: []string{other}})
		deliver(t, x)
		offerChange(t, a, GroupInput{Action: "send", Group: room.ID, ReplyTo: root.PostID, Text: "PRIVATE comment"})
		unrelated := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title + "二", Text: "PRIVATE elsewhere"})
		offerChange(t, a, GroupInput{Action: "close", Group: room.ID})
		must(t, os.Remove(a.file("sent", unrelated.Deliveries[0].ID)))
		got = readOutgoingDraftCLI(t, a, room.ID, title, "")
		if got.VersionCount != 2 || len(got.Versions) != 2 || got.Versions[0].PostID != edit.PostID || !got.Versions[0].Current ||
			!slices.Equal(got.Versions[0].Parents, []string{other}) || got.Versions[1].PostID != root.PostID || got.Versions[1].Current {
			t.Fatal("closed group mixed versions", got)
		}
	})
}

func TestGroupDraftOutgoingNewestFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := friends(t)
		room := newGroupTest(t, a, "News", b.self.Name)
		other := newGroupTest(t, a, "Travel", b.self.Name)
		var revisions []GroupChange
		for i := 0; i < 2*draftPageSize+1; i++ {
			send := GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE"}
			if i != 0 {
				send.Parents = []string{revisions[i-1].PostID}
			}
			revisions = append(revisions, offerChange(t, a, send))
			time.Sleep(time.Millisecond)
		}
		var cursor, first string
		for end := len(revisions); end > 0; end -= draftPageSize {
			page := readOutgoingDraftCLI(t, a, room.ID, "Issue", cursor)
			if page.VersionCount != len(revisions) || len(page.Versions) != min(end, draftPageSize) || (end > draftPageSize) != (page.NextBefore != "") {
				t.Fatal("wrong page bounds", page)
			}
			for i, row := range page.Versions {
				j := end - 1 - i
				if row.PostID != revisions[j].PostID || row.Current != (j == len(revisions)-1) || len(row.Deliveries) != 1 ||
					row.Deliveries[0].ID != revisions[j].Deliveries[0].ID || row.Deliveries[0].State != "queued" {
					t.Fatal("wrong page order or receipt", row)
				}
			}
			if cursor == "" {
				first = page.NextBefore
			}
			cursor = page.NextBefore
		}
		reject := func(group, title, before string) {
			t.Helper()
			raw, err := json.Marshal(GroupDraftQuery{Title: title, Before: messageRef(before)})
			must(t, err)
			var out bytes.Buffer
			err = a.groupCommand(t.Context(), []string{"draft", group, "--outgoing"}, bytes.NewReader(raw), &out)
			if !errors.Is(err, errDraftCursor) || out.Len() != 0 {
				t.Fatal("accepted mismatched page", err)
			}
		}
		reject(room.ID, "issue", first)
		reject(other.ID, "Issue", first)
		reject(room.ID, "Issue", revisions[0].PostID)
		must(t, a.cancel(revisions[0].Deliveries[0].ID))
		reject(room.ID, "Issue", first)
	})
}

func TestGroupDraftOutgoingInputContract(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "News", b.self.Name)
	args := []string{"draft", room.ID, "--outgoing"}
	body := `{"title":"Issue"}`
	check := func(args []string, in io.Reader) {
		t.Helper()
		var out bytes.Buffer
		if err := a.groupCommand(t.Context(), args, in, &out); err == nil || out.Len() != 0 {
			t.Fatal("accepted malformed request", args)
		}
	}
	check(args, nil)
	check([]string{"draft", room.Name, "--outgoing"}, strings.NewReader(body))
	check(append(args, "extra"), strings.NewReader(body))
	for _, raw := range []string{
		"", "null", "{}", "[]", body + body, `{"title":null}`, `{"title":"Issue "}`, `{"Title":"Issue"}`,
		`{"title":"Issue","title":"Other"}`, `{"title":"Issue","before":null}`, `{"title":"Issue","before":""}`,
		`{"title":"Issue","before":17}`, `{"title":"Issue","before":"wrong"}`, `{"title":"Issue","list_files":false}`,
		`{"title":"Issue","post_id":"` + randomID() + `"}`, `{"title":"Issue","for_merge":true}`,
		`{"title":"Issue","include_file_replies":false}`, `{"title":"Issue","text":"PRIVATE"}`,
		body + strings.Repeat(" ", maxDraftInput), string([]byte{0xff}),
	} {
		check(args, strings.NewReader(raw))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	if err := a.groupCommand(ctx, args, strings.NewReader(body), &out); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatal("cancelled lookup produced output", err)
	}
}

func TestGroupDraftOutgoingVerifySecondaryCopy(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "News", b.self.Name, c.self.Name)
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE first"})
	other := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Other", Text: "PRIVATE second"})
	g, err := a.findGroup(room.ID)
	must(t, err)
	events, err := a.visibleGroupEvents(g)
	must(t, err)
	e, ok := uniqueGroupPost(events, root.PostID)
	if !ok {
		t.Fatal("missing first post")
	}
	check := func(copies []GroupDelivery) {
		t.Helper()
		bad := e
		bad.Deliveries = copies
		must(t, writeJSON(e.path(a), bad))
		var out bytes.Buffer
		if err := a.groupCommand(t.Context(), []string{"draft", room.ID, "--outgoing"}, strings.NewReader(`{"title":"Issue"}`), &out); err == nil || out.Len() != 0 {
			t.Fatal("reported incomplete or mismatched copies", err)
		}
	}
	check(e.Deliveries[:1])
	check([]GroupDelivery{e.Deliveries[0], e.Deliveries[0]})
	check([]GroupDelivery{e.Deliveries[0], other.Deliveries[1]})
}

func TestGroupDraftOutgoingRosterAndTimestampTies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, c := queueFriends(t)
		room := newGroupTest(t, a, "News", b.self.Name, c.self.Name)
		copyTaskEvent(t, a, c, room)
		send := GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE first"}
		first := offerChange(t, a, send)
		exit := offerChange(t, c, GroupInput{Action: "leave", Group: room.ID})
		copyTaskEvent(t, c, a, exit)
		send.Parents = []string{first.PostID}
		ids := []string{first.PostID}
		for i := 0; i < draftPageSize; i++ {
			ids = append(ids, offerChange(t, a, send).PostID)
		}
		slices.Sort(ids)
		slices.Reverse(ids)
		page := readOutgoingDraftCLI(t, a, room.ID, "Issue", "")
		last := readOutgoingDraftCLI(t, a, room.ID, "Issue", page.NextBefore)
		rows := append(page.Versions, last.Versions...)
		if len(rows) != len(ids) {
			t.Fatal("missing tied versions", rows)
		}
		for i, row := range rows {
			count := 1
			if row.PostID == first.PostID {
				count = 2
			}
			if row.PostID != ids[i] || len(row.Deliveries) != count || row.Current != (row.PostID != first.PostID) {
				t.Fatal("wrong order, roster or branch", row)
			}
		}
	})
}

// Check four is immediately before the second recipient, after the first
// receipt has been read. The only possible states are both queued, just B
// delivered, or both delivered. C alone must never be reported as delivered.
func TestGroupDraftOutgoingConcurrentReceipts(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "News", b.self.Name, c.self.Name)
	for _, peer := range []*Profile{b, c} {
		deliver(t, historyLink(t, a, peer, false))
	}
	post := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE first"})
	changed := false
	ctx := &receiptArrivalContext{Context: t.Context(), remaining: 4, arrive: func() {
		for _, peer := range []*Profile{b, c} {
			deliver(t, historyLink(t, a, peer, false))
			if offeredCopy(t, a, post, peer).State != "delivered" {
				t.Fatal("failed to deliver during lookup")
			}
		}
		changed = true
	}}
	var out bytes.Buffer
	err := a.groupCommand(ctx, []string{"draft", room.ID, "--outgoing"}, strings.NewReader(`{"title":"Issue"}`), &out)
	if !changed || !errors.Is(err, errDraftCursor) || out.Len() != 0 {
		t.Fatal("mixed two incompatible receipt snapshots", err, out.String())
	}
	page := readOutgoingDraftCLI(t, a, room.ID, "Issue", "")
	for _, d := range page.Versions[0].Deliveries {
		if d.State != "delivered" {
			t.Fatal("fresh lookup did not see both receipts", d)
		}
	}
}

func TestGroupDraftOutgoingChangedDuringRead(t *testing.T) {
	for _, change := range []string{"cancel", "approve", "expire", "approval expired in flight", "peer revision", "changed parents", "removed post", "other title"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b, c := queueFriends(t)
				room := newGroupTest(t, a, "News", b.self.Name, c.self.Name)
				deliver(t, historyLink(t, a, b, false))
				must(t, a.policy(b.self.Name, Send))
				post := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "PRIVATE first"})
				id := post.Deliveries[0].ID
				if change == "approval expired in flight" {
					time.Sleep(23 * time.Hour)
					must(t, a.decide(id, "approve"))
					deliver(t, historyLink(t, a, b, true))
				}
				ctx := &receiptArrivalContext{Context: t.Context(), remaining: 4, arrive: func() {
					switch change {
					case "cancel":
						must(t, a.cancel(id))
					case "approve":
						must(t, a.decide(id, "approve"))
					case "expire":
						time.Sleep(24 * time.Hour)
					case "approval expired in flight":
						time.Sleep(time.Hour)
					case "changed parents", "removed post":
						posts, err := readGroupEvents(a.groupDir(room.ID), room.ID, true)
						must(t, err)
						original := posts[0]
						if change == "removed post" {
							must(t, os.Remove(original.path(a)))
						} else {
							original.Header.Parents = []string{randomID()}
							must(t, writeJSON(original.path(a), original))
						}
					default:
						h := groupHeader{Kind: "post", ID: room.ID, Revision: 1, Nonce: randomID(), Title: "Issue", Parents: []string{post.PostID}}
						if change == "other title" {
							h.Title, h.Parents = "Other", nil
						}
						storeThreadPost(t, a, b, h, "PRIVATE peer edit")
					}
				}}
				g, err := a.findGroup(room.ID)
				must(t, err)
				page, err := a.readDraftOutgoing(ctx, g, GroupDraftQuery{Title: "Issue"})
				if ctx.remaining > 0 {
					t.Fatal("expected a change during the lookup")
				}
				if change == "other title" {
					must(t, err)
					if len(page.Versions) != 1 || !page.Versions[0].Current {
						t.Fatal("unrelated edit changed current version", page)
					}
				} else if !errors.Is(err, errDraftCursor) || !reflect.DeepEqual(page, draftOutgoingPage{}) {
					t.Fatal("published a stale snapshot", change, err, page)
				}
			})
		})
	}
}
