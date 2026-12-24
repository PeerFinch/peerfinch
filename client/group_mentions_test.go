package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGroupMentionFanoutAndReaderLabels(t *testing.T) {
	a, b, c := queueFriends(t)
	namePeer(t, a, "wang", "老王", "文稿")
	group := newGroupTest(t, a, "Write", "wang", "qing")
	// Keep both transfers local and use a different contact policy for
	// posts so the CLI must defer to owner approval even for a tagged peer.
	send := func(dst *Profile) {
		t.Helper()
		to, err := a.get(dst.self.Name)
		must(t, err)
		from, err := dst.get(a.self.Name)
		must(t, err)
		tx, rx := &transfer{p: a, peer: to}, &transfer{p: dst, peer: from}
		tx.send, rx.send = rx.receive, tx.receive
		deliver(t, tx)
	}
	for _, dst := range []*Profile{b, c} {
		send(dst)
		must(t, a.policy(dst.self.Name, Send))
	}
	var result bytes.Buffer
	const text = "看看这段 @qing 的引文"
	must(t, a.groupCommand(t.Context(), []string{"send", group.ID},
		strings.NewReader(`{"text":"`+text+`","mentions":["老王/文稿"]}`), &result))
	var post GroupChange
	must(t, json.Unmarshal(result.Bytes(), &post))
	if len(post.Deliveries) != 2 || post.Deliveries[0].To != "wang" || post.Deliveries[1].To != "qing" {
		t.Fatal("mention changed the recipients", post.Deliveries)
	}
	var wire string
	for i, d := range post.Deliveries {
		var e Entry
		must(t, readJSON(a.file("sent", d.ID), &e))
		if d.State != "awaiting_owner" || i > 0 && wire != e.Message.Text {
			t.Fatal("changed policy or different posts", d)
		}
		wire = e.Message.Text
		must(t, a.decide(d.ID, "approve"))
	}
	h, body, ok := parseGroup(wire)
	if !ok || body != text || strings.Contains(wire, "老王") || strings.Contains(wire, "文稿") ||
		!slices.Equal(h.Mentions, []groupMember{{"wang", hash(b.card().Key), 1}}) {
		t.Fatal("private alias or unintended metadata on the wire", wire)
	}
	check := func(reader *Profile, want GroupMentionView) {
		t.Helper()
		g, err := reader.findGroup(group.ID)
		must(t, err)
		history, err := reader.groupHistory(g, post.PostID)
		must(t, err)
		if len(history.Messages) != 1 || history.Messages[0].Text != text ||
			!slices.Equal(history.Messages[0].Mentions, []GroupMentionView{want}) {
			t.Fatal("wrong history", history.Messages)
		}
		if reader == a {
			return
		}
		opts := alertOptions{Mode: "next", Names: "on", Preview: "text"}
		ids := []string{history.Messages[0].ID}
		page, _, err := reader.previewPage(opts, ids, true)
		must(t, err)
		if len(page.Messages) != 1 || page.Messages[0].Group == nil || page.Messages[0].Text != text ||
			!slices.Equal(page.Messages[0].Group.Mentions, []GroupMentionView{want}) {
			t.Fatal("wrong alert", page)
		}
		raw, err := json.Marshal(page)
		must(t, err)
		if !bytes.Contains(raw, []byte(`"mentions":[{"name":"wang"`)) || bytes.Contains(raw, []byte(h.Mentions[0].Pin)) || bytes.Contains(raw, []byte("老王")) {
			t.Fatal("incorrect public JSON", string(raw))
		}
		opts.Names = "off"
		hidden, _, err := reader.previewPage(opts, ids, true)
		must(t, err)
		if len(hidden.Messages) != 1 || hidden.Messages[0].Group != nil || hidden.Messages[0].Text != text {
			t.Fatal("hidden names setting ignored", hidden)
		}
	}
	check(a, GroupMentionView{Name: "wang", DisplayName: "老王 · 文稿"})
	send(b)
	send(c)
	check(b, GroupMentionView{Name: "wang", Self: true})
	check(c, GroupMentionView{Name: "wang"})
	if _, err := c.get("wang"); err == nil {
		t.Fatal("tag silently added a new contact")
	}
	must(t, c.add(b.card()))
	namePeer(t, c, "wang", "", "审稿人")
	check(c, GroupMentionView{Name: "wang", DisplayName: "审稿人"})
}

func TestGroupMentionInput(t *testing.T) {
	a, b, c := queueFriends(t)
	group := newGroupTest(t, a, "Review", "wang", "qing")
	namePeer(t, a, "wang", "好友", "文稿")
	namePeer(t, a, "qing", "好友", "排版")
	g, err := a.findGroup(group.ID)
	must(t, err)
	tags, err := a.resolveGroupMentions(g, []string{"@qing", "wang"})
	must(t, err)
	if !slices.Equal(tags, []groupMember{g.active[2], g.active[1]}) {
		t.Fatal("wrong mention order", tags)
	}
	tags, err = a.resolveGroupMentions(g, []string{"@好友/排版", "@文稿"})
	must(t, err)
	if !slices.Equal(tags, []groupMember{g.active[2], g.active[1]}) {
		t.Fatal("missed @alias", tags)
	}
	for _, queries := range [][]string{{""}, {"@"}, {"@@wang"}, {"@好友"}, {"@lin"}, {"@other"}, {"好友"}, {"wang", "文稿"}, {"wang", "@wang"}, make([]string, maxGroupMembers)} {
		if _, err := a.changeGroup(GroupInput{Action: "send", Group: group.ID, Text: "x", Mentions: queries}); err == nil {
			t.Fatal("accepted invalid mentions", queries)
		}
	}
	if _, err := a.groupAction(t.Context(), GroupInput{Action: "show", Group: group.ID, Mentions: []string{"wang"}}); err == nil {
		t.Fatal("accepted tags outside a post")
	}
	for _, body := range []string{`{"text":"x","mentions":"wang"}`, `{"text":"x","mentions":[{"name":"wang"}]}`, `{"mentions":["wang"]}`} {
		if err := a.groupCommand(t.Context(), []string{"send", group.ID}, strings.NewReader(body), &bytes.Buffer{}); err == nil {
			t.Fatal("accepted invalid JSON", body)
		}
	}
	if len(names(filepath.Join(a.path, "outbox"))) != 2 {
		t.Fatal("invalid tags partially committed a send")
	}
	g.active[1].Pin = hash(c.card().Key)
	if _, err := a.resolveGroupMentions(g, []string{"文稿"}); err == nil {
		t.Fatal("redirected a private alias to another key")
	}
	_, err = a.changeGroup(GroupInput{Action: "remove", Group: group.ID, Members: []string{b.self.Name}})
	must(t, err)
	if _, err := a.changeGroup(GroupInput{Action: "send", Group: group.ID, Text: "hello", Mentions: []string{"@wang"}}); err == nil {
		t.Fatal("accepted a former member")
	}
}

func TestGroupMentionOfflineFilesAndLegacyReplies(t *testing.T) {
	a, _, _ := queueFriends(t)
	room := newGroupTest(t, a, "Drafts", "wang", "qing")
	root, err := a.changeGroup(GroupInput{Action: "send", Group: room.ID, Text: "For @wang"})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(a.path, "share", "稿件.txt"), []byte("修改稿"), 0600))
	sent, err := a.changeGroup(GroupInput{Action: "send", Group: room.ID, ReplyTo: root.PostID,
		Files: []string{"稿件.txt"}, Mentions: []string{"@qing", "@wang"}})
	must(t, err)
	g, err := a.findGroup(room.ID)
	must(t, err)
	old, err := a.groupHistory(g, root.PostID)
	must(t, err)
	if len(old.Messages) != 1 || len(old.Messages[0].Mentions) != 0 || old.Messages[0].Text != "For @wang" {
		t.Fatal("interpreted plain text as a tag", old.Messages)
	}
	page, err := a.groupHistory(g, sent.PostID)
	must(t, err)
	if len(page.Messages) != 1 {
		t.Fatal("lost offline file post")
	}
	post := page.Messages[0]
	if post.ReplyTo != root.PostID || post.Text != "" || len(post.Files) != 1 ||
		!slices.Equal(post.Mentions, []GroupMentionView{{Name: "qing"}, {Name: "wang"}}) ||
		len(post.Deliveries) != 2 || post.Deliveries[0].State != "queued" || post.Deliveries[1].State != "queued" {
		t.Fatal("incorrect offline file post", post)
	}
}

func TestGroupMentionWireAndRosterEpoch(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "Room", "wang", "qing")
	g, err := a.findGroup(room.ID)
	must(t, err)
	me, author, target := g.active[0], g.active[1], g.active[2]
	h := groupHeader{ID: room.ID, Revision: 1, Kind: "post", Nonce: randomID()}
	if strings.Contains(h.encode("@qing"), "mentions") {
		t.Fatal("plain text must keep the old envelope")
	}
	for _, bad := range [][]groupMember{
		{author}, {target, target}, {target, {"other", target.Pin, 1}}, {target, {"qing", me.Pin, 1}},
		{{"@qing", target.Pin, 1}}, {{"qing", "bad", 1}}, {{"qing", target.Pin, 0}}, {{"qing", target.Pin, 2}},
	} {
		h.Mentions = bad
		if h.valid(author.Name, author.Pin, "hello", 0) {
			t.Fatal("accepted malformed tags", bad)
		}
	}
	roster := g.latest.Header
	roster.Mentions = []groupMember{target}
	if roster.valid(me.Name, me.Pin, "", 0) {
		t.Fatal("accepted tags on a membership change")
	}
	visible := func(who groupMember) bool {
		h.Mentions = []groupMember{who}
		ref, body := a.presentGroup(h.encode("hello"), b.self.Name, hash(b.card().Key), g.latest.At, 0)
		return ref != nil && body == "hello" && len(ref.Mentions) == 1
	}
	if !visible(target) || visible(groupMember{"qing", me.Pin, 1}) || visible(groupMember{"other", target.Pin, 1}) {
		t.Fatal("did not bind tags to the original roster")
	}
	for _, op := range []string{"remove", "add"} {
		_, err = a.changeGroup(GroupInput{Action: op, Group: room.ID, Members: []string{c.self.Name}})
		must(t, err)
	}
	if !visible(target) {
		t.Fatal("rejoining broke old history")
	}
	h.Revision = 3
	if visible(target) || !visible(groupMember{"qing", target.Pin, 3}) {
		t.Fatal("old mention was applied to the new membership epoch")
	}
}
