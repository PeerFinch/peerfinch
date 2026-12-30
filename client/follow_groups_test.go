package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"
)

func followRoom(t *testing.T) (a, b, c *Profile, g GroupChange, post func(*Profile, GroupInput) GroupChange) {
	t.Helper()
	useHome(t)
	a, b, c = newOwned(t, "lead"), newOwned(t, "worker"), newOwned(t, "helper")
	g = newGroupTest(t, a, "NO_EXPORT project", "worker", "helper")
	copyTaskEvent(t, a, b, g)
	copyTaskEvent(t, a, c, g)
	post = func(from *Profile, in GroupInput) GroupChange {
		t.Helper()
		in.Action, in.Group = "send", g.ID
		change, err := from.changeGroup(in)
		must(t, err)
		for _, dst := range []*Profile{a, b, c} {
			if dst != from {
				copyTaskEvent(t, from, dst, change)
			}
		}
		return change
	}
	return
}

func TestFollowGroupRepliesAndMentions(t *testing.T) {
	a, b, c, g, send := followRoom(t)
	root := send(a, GroupInput{Text: "NO_EXPORT question"})
	time.Sleep(3 * time.Millisecond)
	since := strconv.FormatInt(time.Now().UnixMilli(), 10)
	must(t, os.WriteFile(filepath.Join(b.path, "share", "NO_EXPORT.txt"), []byte("NO_EXPORT bytes"), 0600))
	hit := send(b, GroupInput{Text: "NO_EXPORT answer", ReplyTo: root.PostID, Mentions: []string{"lead"}, Files: []string{"NO_EXPORT.txt"}})
	send(c, GroupInput{Text: "NO_EXPORT @lead", ReplyTo: hit.PostID})
	for j := 0; j < 25; j++ {
		send(c, GroupInput{Text: fmt.Sprintf("unrelated %d", j)})
	}
	v := runFollow(t, a, "--since", since)
	if v.Totals.GroupPosts != 1 || len(v.GroupPosts) != 1 || v.Totals.Received != 0 || v.Totals.Tasks != 0 || len(v.Contacts) != 1 || v.Contacts[0].Peer != "worker" {
		t.Fatalf("wrong scope %+v", v)
	}
	h := v.GroupPosts[0]
	if h.Peer != "worker" || h.GroupID != g.ID || h.PostID != hit.PostID || h.ReplyToSelf != root.PostID || !h.Mentioned || h.Files != 1 || h.Updated == 0 {
		t.Fatalf("lost reply or tag %+v", h)
	}
	if r := runFollow(t, a, "@helper"); len(r.GroupPosts) != 0 {
		t.Fatal("unrelated sender", r)
	}
	if r := runFollow(t, a, "@worker"); !reflect.DeepEqual(v.GroupPosts, r.GroupPosts) {
		t.Fatal("lost scoped result", r)
	}
	if r := runFollow(t, c); len(r.GroupPosts) != 0 {
		t.Fatal("unrelated viewer", r)
	}
	tag := send(c, GroupInput{Text: "NO_EXPORT hey", Mentions: []string{"lead"}})
	reply := send(c, GroupInput{ReplyTo: root.PostID, Text: "NO_EXPORT reply"})
	r := runFollow(t, a, "@helper")
	if r.Totals.GroupPosts != 2 || len(r.GroupPosts) != 2 {
		t.Fatal(r)
	}
	for _, post := range r.GroupPosts {
		switch post.PostID {
		case reply.PostID:
			if post.Mentioned || post.ReplyToSelf != root.PostID {
				t.Fatal(post)
			}
		case tag.PostID:
			if !post.Mentioned || post.ReplyToSelf != "" {
				t.Fatal(post)
			}
		default:
			t.Fatal("unexpected", post)
		}
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	var result json.RawMessage
	must(t, invoke(t.Context(), client, "follow_up", map[string]any{"peer": "@helper"}, &result))
	var m followResult
	must(t, json.Unmarshal(result, &m))
	if !reflect.DeepEqual(r.GroupPosts, m.GroupPosts) || r.Totals != m.Totals {
		t.Fatal(string(result))
	}
}

func TestFollowGroupPages(t *testing.T) {
	a, b, _, _, send := followRoom(t)
	want := map[string]bool{}
	for i := 0; i < followPageSize+3; i++ {
		e := send(b, GroupInput{Text: "NO_EXPORT tagged", Mentions: []string{"lead"}})
		want[e.PostID] = true
	}
	page := runFollow(t, a)
	if page.NextAfter == "" || len(page.GroupPosts) != followPageSize || page.Totals.GroupPosts != len(want) {
		t.Fatal(page)
	}
	page2 := runFollow(t, a, "--after", page.NextAfter)
	if page2.NextAfter != "" || len(page2.GroupPosts) != 3 || page2.Totals.GroupPosts != len(want) {
		t.Fatal(page2)
	}
	for _, row := range append(page.GroupPosts, page2.GroupPosts...) {
		if !want[row.PostID] {
			t.Error("duplicate or unknown", row)
		}
		delete(want, row.PostID)
	}
	if len(want) != 0 {
		t.Fatal(want)
	}
	send(b, GroupInput{Text: "NO_EXPORT new", Mentions: []string{"lead"}})
	if result, err := a.followUp(t.Context(), followInput{After: messageRef(page.NextAfter)}); !errors.Is(err, errFollowCursor) || result.Self != "" {
		t.Fatal("old page", err, result)
	}
}

func TestFollowGroupReceiptAndScope(t *testing.T) {
	a, b, _, g, send := followRoom(t)
	e := send(b, GroupInput{Text: "NO_EXPORT", Mentions: []string{"lead"}})
	var id string
	for _, d := range e.Deliveries {
		if d.To == "lead" {
			id = d.ID
		}
	}
	var orig Entry
	must(t, readJSON(a.file("inbox", id), &orig))
	broken := orig
	broken.ReceivedAt++
	must(t, writeJSON(a.file("inbox", id), broken))
	if v, err := a.followUp(t.Context(), followInput{}); err == nil || v.Self != "" {
		t.Fatal(err, v)
	}
	must(t, writeJSON(a.file("inbox", id), orig))
	if v := runFollow(t, a); len(v.GroupPosts) != 1 {
		t.Fatal(v)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.followUp(ctx, followInput{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	_, err := a.changeGroup(GroupInput{Action: "close", Group: g.ID})
	must(t, err)
	if v := runFollow(t, a); len(v.GroupPosts) != 0 {
		t.Fatal("closed room", v)
	}
}

func TestFollowGroupRequiresStoredRoster(t *testing.T) {
	a, b, _, room, send := followRoom(t)
	send(a, GroupInput{Text: "NO_EXPORT", Mentions: []string{"worker"}})
	if v := runFollow(t, b); len(v.GroupPosts) != 1 {
		t.Fatal(v)
	}
	for _, d := range room.Deliveries {
		if d.To == "worker" {
			must(t, os.Remove(b.file("inbox", d.ID)))
		}
	}
	if v, err := b.followUp(t.Context(), followInput{}); err == nil || v.Self != "" || len(v.GroupPosts) > 0 {
		t.Fatal("missing roster receipt", v, err)
	}
}

func TestFollowExplicitCurrentGroupLabels(t *testing.T) {
	a, b, _, g, send := followRoom(t)
	for range followPageSize + 1 {
		send(b, GroupInput{Text: "NO_EXPORT body", Mentions: []string{"lead"}})
	}
	// A whole thread can survive a rename. Only the latest verified label
	// should be returned, with neither its roster nor the original title.
	offerChange(t, a, GroupInput{Action: "rename", Group: g.ID, Name: "发布验收"})
	ordinary := runFollow(t, a, "@worker")
	named := runFollow(t, a, "@worker", "--group-names")
	if ordinary.NextAfter == "" || ordinary.GroupPosts[0].GroupName != "" || named.NextAfter == ordinary.NextAfter || named.Totals != ordinary.Totals {
		t.Fatal(ordinary, named)
	}
	for _, post := range named.GroupPosts {
		if post.GroupID != g.ID || post.GroupName != "发布验收" {
			t.Fatal(post)
		}
	}
	tail := runFollow(t, a, "@worker", "--after", named.NextAfter, "--group-names")
	if len(tail.GroupPosts) != 1 || tail.GroupPosts[0].GroupName != "发布验收" {
		t.Fatal(tail)
	}
	for _, q := range []followInput{
		{Peer: "@worker", After: messageRef(named.NextAfter)},
		{Peer: "@worker", After: messageRef(ordinary.NextAfter), GroupNames: true},
	} {
		if got, err := a.followUp(t.Context(), q); !errors.Is(err, errFollowCursor) || got.Self != "" {
			t.Fatal("reused different disclosure scope", err, got)
		}
	}
	if got := runFollow(t, a, "@helper", "--group-names"); len(got.GroupPosts) > 0 || len(got.Tasks) > 0 {
		t.Fatal("unrelated member", got)
	}
	offerChange(t, a, GroupInput{Action: "rename", Group: g.ID, Name: "发布回归"})
	if got, err := a.followUp(t.Context(), followInput{Peer: "@worker", After: messageRef(named.NextAfter), GroupNames: true}); !errors.Is(err, errFollowCursor) || got.Self != "" {
		t.Fatal("renamed label", err, got)
	}
	if got := runFollow(t, a, "--group-names"); got.GroupPosts[0].GroupName != "发布回归" {
		t.Fatal(got)
	}
	offerChange(t, a, GroupInput{Action: "close", Group: g.ID})
	if got := runFollow(t, a, "--group-names"); len(got.GroupPosts) > 0 || len(got.Tasks) > 0 {
		t.Fatal("closed", got)
	}
}

func TestFollowGroupLabelsStayScopedToActiveTasks(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "lead"), newOwned(t, "worker")
	g := newGroupTest(t, a, "设计复核", "worker")
	change := offerChange(t, a, GroupInput{Action: "task", Group: g.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "NO_EXPORT task"}})
	copyTaskEvent(t, a, b, g)
	copyTaskEvent(t, a, b, change)
	pvt := privateSendTest(t, a, "@worker", PrivateTaskInput{Op: "assign", Text: "NO_EXPORT private"})
	copyTaskEvent(t, a, b, pvt)
	plain := runFollow(t, b)
	named := runFollow(t, b, "--group-names")
	if len(named.Tasks) != 2 || len(plain.Tasks) != 2 {
		t.Fatal(named, plain)
	}
	for i, row := range named.Tasks {
		if plain.Tasks[i].GroupName != "" || row.ID != plain.Tasks[i].ID {
			t.Fatal("unexpected default label", row)
		}
		if row.GroupID == g.ID {
			if row.GroupName != "设计复核" {
				t.Fatal(row)
			}
		} else if row.GroupID != "" || row.GroupName != "" || row.Kind != "private_task" {
			t.Fatal("private task exposed unrelated group", row)
		}
	}
}
