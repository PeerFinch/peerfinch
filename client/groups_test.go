package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Fixtures perform synchronous changes without starting a connector.
func (p *Profile) changeGroup(in GroupInput) (GroupChange, error) {
	return p.changeGroupLocked(context.Background(), in)
}

func newGroupTest(t *testing.T, p *Profile, name string, members ...string) GroupChange {
	t.Helper()
	created, err := p.changeGroup(GroupInput{Action: "create", Name: name, Members: members})
	must(t, err)
	return created
}
func TestGroupWireAndInputs(t *testing.T) {
	a, b := friends(t)
	ctx := context.Background()
	for _, name := range []string{"", "../bad", "title\n", "x\u202eright", strings.Repeat("文", 33), strings.Repeat("a", 32)} {
		if _, err := a.groupAction(ctx, GroupInput{Action: "create", Name: name, Members: []string{"wang"}}); err == nil {
			t.Fatal("invalid group label")
		}
	}
	for _, list := range [][]string{nil, {"@wang", "wang"}, {"@lin"}, {"unknown"}} {
		if _, err := a.groupAction(ctx, GroupInput{Action: "create", Name: "Chat", Members: list}); err == nil {
			t.Fatal("invalid list", list)
		}
	}
	group := newGroupTest(t, a, "Chat", "wang")
	if _, err := a.changeGroup(GroupInput{Action: "create", Name: "chat", Members: []string{"wang"}}); err == nil {
		t.Fatal("duplicate name")
	}
	for _, body := range []string{"", "null", "{}", "[]", "{}{}", "{\"unknown\":1}", "{\"text\":\" \"}", "{\"title\":\"Draft\",\"files\":[\"x\"]}", "{\"text\":\"x\",\"reply_to\":\"../../test\"}", string([]byte{0xff})} {
		if err := a.groupCommand(ctx, []string{"send", "Chat"}, strings.NewReader(body), &bytes.Buffer{}); err == nil {
			t.Fatal("accepted malformed post", body)
		}
	}
	for _, cmd := range []GroupInput{
		{Action: "send", Group: group.ID, Text: strings.Repeat("a", MaxText)},
		{Action: "send", Group: group.ID, Text: "x", ReplyTo: randomID()},
		{Action: "send", Group: group.ID, Text: "x", Title: "Title", Parents: []string{randomID()}},
		{Action: "history", Group: group.ID, PostID: "../escape"},
		{Action: "list", Text: "x"}, {Action: "close", Group: group.ID, Files: []string{"x"}},
		{Action: "leave", Group: group.ID}, {Action: "remove", Group: group.ID, Members: []string{"lin"}},
	} {
		if _, err := a.groupAction(ctx, cmd); err == nil {
			t.Fatal("invalid action", cmd.Action)
		}
	}
	if _, err := a.queue("wang", groupPrefix+"spoof", nil); err == nil {
		t.Fatal("reserved header in a private message")
	}
	if len(names(filepath.Join(a.path, "outbox"))) != 1 {
		t.Fatal("partly committed invalid command")
	}
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	g, err := b.findGroup("Chat")
	must(t, err)
	h := g.latest.Header
	for _, wire := range []string{h.encode("") + "junk", strings.Replace(h.encode(""), "{", "{\"foo\":42,", 1), groupPrefix + "{}\n", groupPrefix + "x", h.encode("") + "\n"} {
		if header, body, ok := parseGroup(wire); ok && header.valid("lin", hash(a.card().Key), body, 0) {
			t.Fatal("noncanonical group header")
		}
	}
}

func TestGroupOfflineReview(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Team", "wang")
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	must(t, a.policy("wang", Send))
	post, err := a.changeGroup(GroupInput{Action: "send", Group: room.ID, Text: "waiting"})
	must(t, err)
	must(t, a.decide(post.Deliveries[0].ID, "approve"))
	state, err := a.findGroup(room.ID)
	must(t, err)
	log, err := a.groupHistory(state, post.PostID)
	must(t, err)
	if log.Messages[0].Deliveries[0].State != "queued" || !slices.ContainsFunc(a.log("", 50, false), func(v View) bool {
		return v.ID == post.Deliveries[0].ID && v.State == "queued"
	}) {
		t.Fatal("offline member reported as needing approval")
	}
}
func TestGroupMaxFanOut(t *testing.T) {
	p, err := initProfile(t.TempDir(), "owner")
	must(t, err)
	var all []string
	for i := 0; i < maxGroupMembers; i++ {
		name := fmt.Sprintf("peer%d", i)
		peer, err := initProfile(t.TempDir(), name)
		must(t, err)
		must(t, p.add(peer.card()))
		all = append(all, name)
	}
	if _, err := p.changeGroup(GroupInput{Action: "create", Name: "News", Members: all}); err == nil {
		t.Fatal("oversized group")
	}
	group := newGroupTest(t, p, "News", all[:len(all)-1]...)
	if len(group.Members) != 16 || len(group.Deliveries) != 15 {
		t.Fatal("unexpected group size")
	}
	if _, err := p.changeGroup(GroupInput{Action: "add", Group: group.ID, Members: all[15:]}); err == nil {
		t.Fatal("overfilled roster")
	}
	sent, err := p.changeGroup(GroupInput{Action: "send", Group: group.ID, Text: "hello"})
	must(t, err)
	ids := map[string]bool{}
	for _, d := range sent.Deliveries {
		if d.State != "queued" || d.ID == "" || ids[d.ID] {
			t.Fatal("receipt collision", d)
		}
		ids[d.ID] = true
	}
	g, err := p.findGroup(group.ID)
	must(t, err)
	log, err := p.groupHistory(g, "")
	must(t, err)
	if len(log.Messages) != 1 || len(log.Messages[0].Deliveries) != 15 {
		t.Fatal("wrong logical post count")
	}
}

func TestGroupMembershipAndArrivalOrder(t *testing.T) {
	a, b := friends(t)
	outsider, err := initProfile(t.TempDir(), "other")
	must(t, err)
	must(t, b.add(outsider.card()))
	room := newGroupTest(t, a, "News", "wang")
	state, err := a.findGroup(room.ID)
	must(t, err)
	original := state.latest.Header
	sent, err := a.changeGroup(GroupInput{Action: "send", Group: room.ID, Text: "one"})
	must(t, err)
	store := func(p *Profile, from *Profile, text string, at int64) Entry {
		m := Message{ID: randomID(), From: from.self.Name, To: p.self.Name, Created: at, Text: text}
		e := Entry{Message: m, State: "received", PeerFingerprint: hash(from.card().Key), ReceivedAt: at}
		must(t, writeJSON(p.file("inbox", m.ID), e))
		must(t, p.indexIncoming(e))
		return e
	}
	get := func(id string) string {
		var row Entry
		must(t, readJSON(a.file("sent", id), &row))
		return row.Message.Text
	}
	early := store(b, a, get(sent.Deliveries[0].ID), 20)
	if g, _ := b.loadGroup(room.ID); g != nil {
		t.Fatal("post created a group")
	}
	if v := b.localNames().view(b, early); v.Group != nil || strings.Contains(v.Text, "one") {
		t.Fatal("displayed before roster")
	}
	fake := original
	fake.Revision = 55
	fake.Name = "Attacker"
	store(b, outsider, fake.encode(""), 22)
	if g, _ := b.loadGroup(room.ID); g != nil {
		t.Fatal("unverified owner")
	}
	rename := original
	rename.Name = "Editorial"
	rename.Revision = 2
	store(b, a, rename.encode(""), 24)
	store(b, a, original.encode(""), 25)
	g, err := b.findGroup(room.ID)
	must(t, err)
	if g.latest.Header.Name != "Editorial" {
		t.Fatal("rollback from late snapshot")
	}
	must(t, b.indexIncoming(early))
	store(b, a, early.Message.Text, 30) // duplicate logical post, different receipt
	store(b, outsider, early.Message.Text, 30)
	store(b, outsider, fake.encode(""), 31)
	if _, err := b.findGroup("Attacker"); err == nil {
		t.Fatal("forged roster overwrote genuine owner")
	}
	history, err := b.groupHistory(g, "")
	must(t, err)
	if len(history.Messages) != 1 || history.Messages[0].PostID != sent.PostID || history.Messages[0].ID != early.Message.ID {
		t.Fatal("lost, spoofed or repeated post", history)
	}
	hidden := alertOptions{Mode: "next", Names: "off", Preview: "text"}
	page, _, err := b.previewPage(hidden, []string{early.Message.ID}, true)
	must(t, err)
	if len(page.Messages) != 1 || page.Messages[0].Group != nil || page.Messages[0].From != "" || page.Messages[0].Text != "one" {
		t.Fatal("hidden labels exposed", page)
	}
	view := b.localNames().view(b, early)
	raw, err := json.Marshal(view)
	must(t, err)
	if view.Group == nil || view.Group.Name != "Editorial" || view.Text != "one" || bytes.Contains(raw, []byte(original.Nonce)) || bytes.Contains(raw, []byte(early.PeerFingerprint)) {
		t.Fatal("wire data leaked", string(raw))
	}
	// An old post that arrived after removal must not become visible on rejoin.
	remove := rename
	remove.Revision = 3
	remove.Members = remove.Members[:1]
	store(b, a, remove.encode(""), 34)
	late := groupHeader{Kind: "post", ID: room.ID, Nonce: randomID(), Revision: 2}
	store(b, a, late.encode("late"), 35)
	rejoin := rename
	rejoin.Members = slices.Clone(rejoin.Members)
	rejoin.Revision = 4
	rejoin.Members[1].Since = 4
	store(b, a, rejoin.encode(""), 36)
	g, err = b.findGroup(room.ID)
	must(t, err)
	history, err = b.groupHistory(g, "")
	must(t, err)
	if len(history.Messages) != 1 || g.status != "active" {
		t.Fatal("wrong membership epoch", history)
	}
	// Even if the removal event is missing, an authenticated snapshot
	// with a new join revision must fence off the old membership period.
	delete(g.snapshots, 3)
	late.Nonce = randomID()
	lateEntry := store(b, a, late.encode("late after rejoin"), 40)
	if _, _, ok := parseGroup(lateEntry.Message.Text); !ok {
		t.Fatal("invalid fixture")
	}
	if g.visible(groupEvent{Header: late, Author: a.self.Name, Pin: hash(a.card().Key), At: 40}, b.self.Name, hash(b.card().Key)) {
		t.Fatal("a delayed copy from an earlier membership became visible")
	}
	// Distinct owners can use the same label. A name must not silently route.
	other := newGroupTest(t, b, "Different", "lin")
	g, err = b.findGroup(other.ID)
	must(t, err)
	conflict := original
	conflict.Nonce = randomID()
	conflict.ID = groupID(hash(a.card().Key), conflict.Nonce)
	conflict.Name = g.latest.Header.Name
	store(b, a, conflict.encode(""), 38)
	if _, err = b.findGroup("Different"); err == nil {
		t.Fatal("ambiguous group name accepted")
	}
	if _, err = b.findGroup(other.ID); err != nil {
		t.Fatal("exact ID should still work")
	}
}

func TestGroupVersionHistoryAndReceiptRecovery(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Review", "wang")
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	send := func(text string, parents ...string) GroupChange {
		post, err := a.changeGroup(GroupInput{Action: "send", Group: room.ID, Text: text, Title: "Draft", Parents: parents})
		must(t, err)
		return post
	}
	root := send("first")
	x, _ = pipe(t, a, b, true)
	deliver(t, x)
	g, err := b.findGroup(room.ID)
	must(t, err)
	events, err := b.groupPosts(g)
	must(t, err)
	if len(events) != 1 {
		t.Fatal("missing first post")
	}
	must(t, os.Remove(events[0].path(b))) // interrupted receipt indexing
	x, _ = pipe(t, a, b, false)
	deliver(t, x)
	history, err := b.groupHistory(g, root.PostID)
	must(t, err)
	if len(history.Messages) != 1 || history.Messages[0].Text != "first" {
		t.Fatal("receipt repair failed")
	}
	for _, parents := range [][]string{nil, {root.PostID, root.PostID}, {randomID()}} {
		if _, err := a.changeGroup(GroupInput{Action: "send", Group: room.ID, Text: "bad", Title: "Draft", Parents: parents}); err == nil {
			t.Fatal("accepted invalid lineage")
		}
	}
	fork := send("revision A", root.PostID)
	last := send("revision B", root.PostID)
	for i := 0; i < 49; i++ {
		last = send(fmt.Sprint("edit ", i), last.PostID)
	}
	owner, err := a.findGroup(room.ID)
	must(t, err)
	log, err := a.groupHistory(owner, "")
	must(t, err)
	if !log.Older || len(log.Messages) != 50 || len(log.Heads["Draft"]) != 2 || !slices.Contains(log.Heads["Draft"], fork.PostID) {
		t.Fatal("lost off-page branch")
	}
	older, err := a.groupPage(owner, "", log.NextBefore)
	must(t, err)
	if older.Older || len(older.Messages) != 2 || older.Messages[0].PostID != root.PostID || !slices.Contains(older.Heads["Draft"], last.PostID) {
		t.Fatal("bad history cursor")
	}
	if _, err = a.groupPage(owner, "", randomID()); err == nil {
		t.Fatal("wrong cursor accepted")
	}
	log, err = a.groupHistory(owner, root.PostID)
	must(t, err)
	if len(log.Messages) != 1 || log.Messages[0].Text != "first" {
		t.Fatal("cannot recover original version")
	}
	merge := send("Merged", last.PostID, fork.PostID)
	log, err = a.groupHistory(owner, "")
	must(t, err)
	if !slices.Equal(log.Heads["Draft"], []string{merge.PostID}) {
		t.Fatal("unmerged branches")
	}
}

func TestGroupRosterResync(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Team", "wang")
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	must(t, a.policy("wang", Blocked))
	changed, err := a.changeGroup(GroupInput{Action: "rename", Group: room.ID, Name: "Project"})
	must(t, err)
	if changed.Members[1].RosterState != "unavailable" {
		t.Fatal("missing roster reported as delivered", changed)
	}
	must(t, a.policy("wang", Free))
	if _, err = a.changeGroup(GroupInput{Action: "send", Group: room.ID, Text: "not yet"}); err == nil {
		t.Fatal("sent without a usable roster")
	}
	if _, err = b.changeGroup(GroupInput{Action: "sync", Group: room.ID}); err == nil {
		t.Fatal("non-owner reissued the roster")
	}
	synced, err := a.changeGroup(GroupInput{Action: "sync", Group: room.ID})
	must(t, err)
	if synced.Revision != changed.Revision+1 || synced.Members[1].RosterState != "queued" {
		t.Fatal("missing new membership snapshot")
	}
	post, err := a.changeGroup(GroupInput{Action: "send", Group: room.ID, Text: "now"})
	must(t, err)
	copy := offeredCopy(t, a, post, b)
	if a.rosterReady(copy) {
		t.Fatal("post overtook undelivered roster")
	}
	deliver(t, x)
	if !a.rosterReady(copy) {
		t.Fatal("delivered roster unrecognized")
	}
	deliver(t, x)
	g, err := b.findGroup("Project")
	must(t, err)
	history, err := b.groupHistory(g, "")
	must(t, err)
	if len(history.Messages) != 1 || history.Messages[0].PostID != post.PostID {
		t.Fatal("missing or replayed post")
	}
	early := groupEvent{Header: groupHeader{ID: room.ID, Kind: "post", Revision: changed.Revision}, Author: a.self.Name, Pin: hash(a.card().Key), At: g.latest.At - 1}
	if !g.visible(early, b.self.Name, hash(b.card().Key)) {
		t.Fatal("a skipped revision permanently hid a post from an ongoing member")
	}
	g.latest.Header.Members[1].Since = synced.Revision
	if g.visible(early, b.self.Name, hash(b.card().Key)) {
		t.Fatal("a new membership was backdated")
	}
}
