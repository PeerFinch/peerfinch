package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func runGroupFind(t *testing.T, p *Profile, group string, query GroupFindQuery) GroupFindResult {
	t.Helper()
	body, err := json.Marshal(query)
	must(t, err)
	var out bytes.Buffer
	must(t, p.liveProfileCommand(t.Context(), []string{"group", "find", group}, bytes.NewReader(body), &out))
	client, err := probeClient(t.Context(), p)
	must(t, err)
	defer client.Close()
	var remote json.RawMessage
	must(t, invoke(t.Context(), client, "group", map[string]any{"action": "find", "group": group, "query": query}, &remote))
	var cli, mcp GroupFindResult
	must(t, json.Unmarshal(out.Bytes(), &cli))
	must(t, json.Unmarshal(remote, &mcp))
	if !reflect.DeepEqual(cli, mcp) || cli.Messages == nil || !strings.Contains(cli.Source, "post_id") || cli.Group.ID == "" || cli.Group.Name == "" {
		t.Fatal("CLI and MCP search differ", cli, mcp)
	}
	forbidden := []string{`"members":`, `"heads":`, `"parents":`, `"mentions":`, `"task":`, `"bytes":`, "PRIVATE_"}
	if query.In == "files" || query.In == "deliveries" {
		forbidden = append(forbidden, `"text":`, `"title":`, "Caption", "March")
	} else {
		forbidden = append(forbidden, `"files":`)
	}
	for _, data := range [][]byte{out.Bytes(), remote} {
		for _, term := range forbidden {
			if bytes.Contains(data, []byte(term)) {
				t.Fatalf("unexpected %q in search response", term)
			}
		}
	}
	return cli
}

func TestGroupFindProjectionAndScope(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "Launch", "wang", "qing")
	copyTaskEvent(t, a, b, room)
	copyTaskEvent(t, a, c, room)
	namePeer(t, a, "wang", "编辑", "校对")
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "请改稿 [v1].*", Mentions: []string{"wang"}})
	copyTaskEvent(t, a, b, root)
	const file = "Café-介绍.md"
	data := bytes.Repeat([]byte("PRIVATE_INLINE_BYTES"), 9000)
	must(t, os.WriteFile(filepath.Join(b.path, "share", file), data, 0600))
	must(t, os.WriteFile(filepath.Join(b.path, "share", "PRIVATE_OTHER.csv"), []byte("PRIVATE_OTHER"), 0600))
	reply := offerChange(t, b, GroupInput{Action: "send", Group: room.ID, ReplyTo: root.PostID, Title: "March", Text: "Caption Straße", Files: []string{file, "PRIVATE_OTHER.csv"}})
	copyTaskEvent(t, b, a, reply)
	other := newGroupTest(t, a, "Other", "wang")
	offerChange(t, a, GroupInput{Action: "send", Group: other.ID, Text: "PRIVATE_OTHER 改稿"})
	_, err := a.queue("wang", "PRIVATE_DIRECT 改稿", nil)
	must(t, err)
	privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: "PRIVATE_TASK 改稿"})
	state, err := a.privateChannel("wang")
	must(t, err)
	if _, err := a.groupFind(t.Context(), state, GroupFindQuery{Terms: []string{"改稿"}}); err == nil {
		t.Fatal("group search included private task records")
	}
	// Add enough newer unrelated messages to push all matches out of recent history.
	for i := 0; i < 52; i++ {
		h := groupHeader{Kind: "post", ID: room.ID, Nonce: randomID(), Revision: 1}
		e := Entry{Message: Message{ID: randomID(), From: c.self.Name, To: a.self.Name, Created: 1, Text: h.encode("PRIVATE_NOISE")}, State: "received", ReceivedAt: 1<<50 + int64(i), PeerFingerprint: hash(c.card().Key)}
		storePageEntry(t, a, "inbox", e)
		must(t, a.indexIncoming(e))
	}
	before := names(filepath.Join(a.path, "outbox"))
	both := runGroupFind(t, a, room.Name, GroupFindQuery{Terms: []string{"改稿", "STRASSE"}})
	if both.Group.ID != room.ID || len(both.Messages) != 2 || both.NextBefore != "" {
		t.Fatal("failed mixed-author search", both)
	}
	byID := map[string]GroupFindMessage{}
	for _, m := range both.Messages {
		byID[m.PostID] = m
	}
	if own := byID[root.PostID]; own.From != "lin" || own.Text != "请改稿 [v1].*" || len(own.Deliveries) != 2 {
		t.Fatal("missing sender receipts", own)
	}
	if received := byID[reply.PostID]; received.From != "wang" || received.DisplayName != "编辑 · 校对" || received.ReplyTo != root.PostID || received.Title != "March" || len(received.Deliveries) != 0 {
		t.Fatal("wrong received row", received)
	}
	for _, q := range []struct{ term, want string }{
		{"[v1].*", root.PostID}, {"mARCH", reply.PostID}, {"v1.+", ""}, {file, ""}, {room.ID, ""}, {"PeerFinch Group v1", ""}, {"校对", ""},
	} {
		got := runGroupFind(t, a, room.ID, GroupFindQuery{In: "text", Terms: []string{q.term}})
		if q.want == "" && len(got.Messages) != 0 || q.want != "" && (len(got.Messages) != 1 || got.Messages[0].PostID != q.want) {
			t.Fatal("unexpected literal match", q, got)
		}
	}
	for _, p := range []*Profile{a, b} {
		files := runGroupFind(t, p, room.ID, GroupFindQuery{In: "files", Terms: []string{"CAFE\u0301", "NO_MATCH"}})
		if len(files.Messages) != 1 || files.Messages[0].PostID != reply.PostID || len(files.Messages[0].Files) != 1 || files.Messages[0].Files[0].Name != file || files.Messages[0].Files[0].SHA256 != hash(data) {
			t.Fatal("wrong filename projection", files)
		}
		if h := readGroupThread(t, p, room.ID, files.Messages[0].PostID, ""); h.ThreadRoot != root.PostID || h.ThreadCount != 2 {
			t.Fatal("search result did not locate thread", h)
		}
	}
	if len(runGroupFind(t, a, room.ID, GroupFindQuery{In: "files", Terms: []string{"Caption"}}).Messages) != 0 {
		t.Fatal("matched a caption in file mode")
	}
	if !slices.Equal(before, names(filepath.Join(a.path, "outbox"))) {
		t.Fatal("search changed the outbox")
	}
}

func TestGroupFindFileRevisionExport(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "Launch", c.self.Name, b.self.Name)
	copyTaskEvent(t, a, b, room)
	copyTaskEvent(t, a, c, room)
	const file = "简报.md"
	post := func(data []byte) GroupChange {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(a.path, "share", file), data, 0600))
		change := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "For review", Files: []string{file}})
		copyTaskEvent(t, a, b, change)
		copyTaskEvent(t, a, c, change)
		return change
	}
	chosen, other := []byte("Draft A"), []byte("Draft B")
	first, later := post(chosen), post(other)
	q := GroupFindQuery{In: "files", Terms: []string{file}}
	var selected GroupFindMessage
	for _, p := range []*Profile{a, b, c} {
		rows := runGroupFind(t, p, room.ID, q).Messages
		if len(rows) != 2 {
			t.Fatal("missing same-name revision")
		}
		for _, row := range rows {
			change, data := first, chosen
			if row.PostID == later.PostID {
				change, data = later, other
			}
			if row.PostID != change.PostID || len(row.Files) != 1 || row.Files[0].Name != file || row.Files[0].SHA256 != hash(data) {
				t.Fatal("wrong file revision")
			}
			if p == a {
				if row.ReceivedID != "" || len(row.Deliveries) != 2 {
					t.Fatal("sender got an incoming ID")
				}
				continue
			}
			if row.ReceivedID != offeredCopy(t, a, change, p).Message.ID || len(row.Deliveries) != 0 {
				t.Fatal("file lookup did not identify this recipient's own copy")
			}
			if p == b && row.PostID == first.PostID {
				selected = row
			}
		}
	}
	for _, row := range runGroupFind(t, b, room.ID, GroupFindQuery{Terms: []string{"review"}}).Messages {
		if row.ReceivedID != "" {
			t.Fatal("text search exposed an incoming ID")
		}
	}
	if len(runGroupFind(t, b, room.ID, GroupFindQuery{In: "deliveries", Terms: q.Terms}).Messages) != 0 {
		t.Fatal("review copies are not hand-ins")
	}

	// Use only the selected filename hit to save an explicitly requested copy.
	target := filepath.Join(t.TempDir(), "copy")
	var out bytes.Buffer
	save := func(digest string) error {
		out.Reset()
		return b.exportCommand([]string{selected.ReceivedID, selected.Files[0].Name, target, "--sha256", digest}, &out)
	}
	if save(hash(other)) == nil || out.Len() != 0 {
		t.Fatal("accepted the other revision's digest")
	}
	must(t, save(selected.Files[0].SHA256))
	checkExport(t, &out, selected.ReceivedID, file, target, chosen)
	if save(selected.Files[0].SHA256) == nil || out.Len() != 0 {
		t.Fatal("overwrote the saved revision")
	}

	// Two receipts for a single shared post leave no unique export target.
	var duplicate Entry
	must(t, readJSON(b.file("inbox", selected.ReceivedID), &duplicate))
	duplicate.Message.ID = randomID()
	duplicate.ReceivedAt++
	storePageEntry(t, b, "inbox", duplicate)
	must(t, b.indexIncoming(duplicate))
	rows := runGroupFind(t, b, room.ID, q).Messages
	if len(rows) != 2 {
		t.Fatal("duplicate receipt changed file history")
	}
	for _, row := range rows {
		if (row.PostID == first.PostID) != (row.ReceivedID == "") {
			t.Fatal("only the ambiguous post should lack a local export ID")
		}
	}
}

func TestGroupFindPagination(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Room", "wang")
	copyTaskEvent(t, a, b, room)
	send := func(i int) string {
		post := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: fmt.Sprintf("Revision %d", i)})
		copyTaskEvent(t, a, b, post)
		return post.PostID
	}
	var want []string
	for i := 0; i < 41; i++ {
		want = append(want, send(i))
	}
	g, err := a.findGroup(room.ID)
	must(t, err)
	posts, err := a.groupPosts(g)
	must(t, err)
	for _, e := range posts {
		e.At = 123
		must(t, writeJSON(e.path(a), e))
	}
	slices.Sort(want)
	q := GroupFindQuery{Terms: []string{"revision"}}
	first := runGroupFind(t, a, room.ID, q)
	if !first.Older || len(first.Messages) != 20 || !validID.MatchString(first.NextBefore) {
		t.Fatal("missing cursor", first)
	}
	send(42)
	q.In = "text"
	var got []string
	for page := first; ; page = runGroupFind(t, a, room.Name, q) {
		for i := len(page.Messages) - 1; i >= 0; i-- {
			got = append(got, page.Messages[i].PostID)
		}
		if page.Older != (page.NextBefore != "") || len(page.Messages) > 20 {
			t.Fatal("pagination flags", page)
		}
		if !page.Older {
			break
		}
		if len(got) > len(want) {
			t.Fatal("cursor loop")
		}
		q.Before = messageRef(page.NextBefore)
	}
	slices.Reverse(got)
	if !slices.Equal(got, want) {
		t.Fatal("cursor gap or duplicate")
	}
	other := newGroupTest(t, a, "Other", "wang")
	foreign, err := a.findGroup(other.ID)
	must(t, err)
	peer, err := b.findGroup(room.ID)
	must(t, err)
	for _, test := range []struct {
		p                  *Profile
		g                  *groupState
		term, mode, cursor string
	}{
		{a, g, "revision", "files", first.NextBefore}, {a, g, "rev", "text", first.NextBefore}, {a, g, "revision", "text", want[0]},
		{a, foreign, "revision", "text", first.NextBefore}, {b, peer, "revision", "text", first.NextBefore},
	} {
		invalid := GroupFindQuery{Terms: []string{test.term}, In: test.mode, Before: messageRef(test.cursor)}
		if h, err := test.p.groupFind(t.Context(), test.g, invalid); !errors.Is(err, errFindCursor) || !reflect.DeepEqual(h, GroupFindResult{}) {
			t.Fatal("wrong cursor accepted", test, err)
		}
	}
	if _, err := a.groupPage(g, "", first.NextBefore); err == nil {
		t.Fatal("find cursor accepted by history")
	}
}

func TestGroupFindRejectsAmbiguousRequests(t *testing.T) {
	a, _ := friends(t)
	room := newGroupTest(t, a, "Room", "wang")
	offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "Find this"})
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	rejectCLI := func(raw string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		if a.groupCommand(t.Context(), args, strings.NewReader(raw), &out) == nil || out.Len() != 0 {
			t.Fatal("CLI widened search", raw)
		}
	}
	rejectMCP := func(raw string) {
		t.Helper()
		var out json.RawMessage
		if invoke(t.Context(), client, "group", json.RawMessage(raw), &out) == nil || len(out) != 0 {
			t.Fatal("MCP widened search", raw)
		}
	}
	for _, bad := range []string{
		`null`, `[]`, `{}`, `{"terms":null}`, `{"terms":[]}`, `{"terms":[""]}`, `{"terms":[" \t "]}`, `{"terms":[null,"Find"]}`,
		`{"terms":1}`, `{"terms":["Find",4]}`, `{"terms":["1","2","3","4","5","6","7"]}`,
		`{"terms":["` + strings.Repeat("文", 43) + `"]}`, `{"terms":["Find"],"in":""}`, `{"terms":["Find"],"in":null}`,
		`{"terms":["Find"],"in":"all"}`, `{"terms":["Find"],"in":"file"}`, `{"terms":["Find"],"before":null}`,
		`{"terms":["Find"],"before":""}`, `{"terms":["Find"],"before":".."}`, `{"terms":["Find"],"before":"` + randomID() + `"}`,
		`{"terms":["Find"],"IN":"files"}`, `{"terms":["Find"],"files":true}`, `{"terms":["Find"],"query":{}}`,
		`{"terms":[],"terms":["Find"]}`, `{"terms":["Find"],"in":"files","in":"text"}`, `{"terms":["Find"],"i\u006e":"files","in":"text"}`,
	} {
		rejectCLI(bad, "find", "Room")
		rejectMCP(`{"action":"find","group":"Room","query":` + bad + `}`)
	}
	good := `{"terms":["Find"]}`
	for _, bad := range []string{"", good + "{}", strings.Repeat(" ", maxFindInput) + good, `{"terms":["` + string([]byte{0xff}) + `"]}`} {
		rejectCLI(bad, "find", "Room")
	}
	rejectCLI(good, "find")
	rejectCLI(good, "find", "Room", "extra")
	if a.groupCommand(t.Context(), []string{"find", "Room"}, nil, &bytes.Buffer{}) == nil {
		t.Fatal("missing stdin")
	}
	for _, bad := range []string{
		`{"action":"find","group":"Room"}`,
		`{"action":"find","group":"Room","query":null}`,
		`{"action":"history","group":"Room","query":null}`,
		`{"action":"find","action":"history","group":"Room"}`,
		`{"action":"history","action":"find","group":"Room","query":` + good + `}`,
		`{"action":"find","group":"Other","group":"Room","query":` + good + `}`,
		`{"action":"find","group":"Room","query":null,"query":` + good + `}`,
		`{"action":"find","group":"Room","query":` + good + `,"query":` + good + `}`,
		`{"action":"find","group":"","query":` + good + `}`,
		`{"action":"find","query":` + good + `}`,
		`{"action":"send","group":"Room","text":"never","query":` + good + `}`,
	} {
		rejectMCP(bad)
	}
	for _, extra := range []string{`"text":""`, `"post_id":"` + randomID() + `"`, `"thread":"` + randomID() + `"`, `"before":"` + randomID() + `"`, `"task":null`, `"members":[]`, `"parents":[]`, `"files":[]`, `"name":""`, `"mentions":[]`, `"title":""`} {
		rejectMCP(`{"action":"find","group":"Room","query":` + good + `,` + extra + `}`)
	}
	for _, action := range []string{"list", "show", "close", "add", "remove", "rename", "history", "send", "sync", "leave", "task", "create"} {
		rejectMCP(`{"action":"` + action + `","group":"Room","query":` + good + `}`)
	}
	for _, valid := range []string{`{"action":"history","group":"Room"}`, `{"action":"send","group":"Room","files":null,"text":"ordinary"}`, `{"action":"find","group":"Room","query":` + good + `}`} {
		must(t, checkGroupFindInput([]byte(valid)))
	}
	if len(names(filepath.Join(a.path, "outbox"))) != 2 {
		t.Fatal("queries sent a message")
	}
}

func TestGroupFindMembershipAndCorruption(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "Room", "wang")
	copyTaskEvent(t, a, b, room)
	first := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "Update before expansion"})
	copyTaskEvent(t, a, b, first)
	add := offerChange(t, a, GroupInput{Action: "add", Group: room.ID, Members: []string{"qing"}})
	copyTaskEvent(t, a, c, add)
	second := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "Update after expansion", ReplyTo: first.PostID})
	copyTaskEvent(t, a, c, second)
	query := GroupFindQuery{Terms: []string{"update"}}
	got := runGroupFind(t, c, room.ID, query)
	if len(got.Messages) != 1 || got.Messages[0].PostID != second.PostID {
		t.Fatal("inherited older ordinary mail", got)
	}
	g, err := c.findGroup(room.ID)
	must(t, err)
	if _, err := c.groupThread(t.Context(), g, got.Messages[0].PostID, ""); !errors.Is(err, errThreadLookup) {
		t.Fatal("incomplete thread was available", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.groupFind(cancelled, g, query); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation", err)
	}
	e := offeredCopy(t, a, second, c)
	path := c.file("inbox", e.Message.ID)
	must(t, readJSON(path, &e))
	e.Message.Text += "changed"
	must(t, writeJSON(path, e))
	if res, err := c.groupFind(t.Context(), g, query); err == nil || !reflect.DeepEqual(res, GroupFindResult{}) {
		t.Fatal("damaged hit disclosed", res)
	}
}

func TestGroupFindNamedChat(t *testing.T) {
	target := identityChat(t)
	a, b := newOwned(t, "lead"), newOwned(t, "editor")
	room := newGroupTest(t, a, "Room", "editor")
	copyTaskEvent(t, a, b, room)
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "launch"})
	copyTaskEvent(t, a, b, root)
	g, err := a.findGroup(room.ID)
	must(t, err)
	q := GroupFindQuery{Terms: []string{"launch"}}
	reject := func(want error) {
		t.Helper()
		if got, err := a.groupFind(t.Context(), g, q); !errors.Is(err, want) || !reflect.DeepEqual(got, GroupFindResult{}) {
			t.Fatal("search disclosed a different identity", err)
		}
		if got, err := a.groupThread(t.Context(), g, root.PostID, ""); !errors.Is(err, want) || !reflect.DeepEqual(got, GroupThread{}) {
			t.Fatal("thread disclosed a different identity", err)
		}
	}
	reject(errFollowIdentity)
	must(t, target.saveIdentity(b))
	reject(errChatConflict)
	hits := runGroupFind(t, b, room.ID, q)
	if len(hits.Messages) != 1 || hits.Messages[0].PostID != root.PostID || readGroupThread(t, b, room.ID, root.PostID, "").ThreadCount != 1 {
		t.Fatal("bound identity lost its own conversation")
	}
	// Change the binding after the scan starts. Neither reader may release
	// any part of the result to the new identity.
	g, err = b.findGroup(room.ID)
	must(t, err)
	binding := filepath.Join(b.owner, ".chat-"+target.digest()+identitySuffix+".json")
	change := func(p *Profile) {
		must(t, writeJSON(binding, chatOwner{p.self.Name, hash(p.card().Key)}))
	}
	ctx := &groupScanContext{Context: t.Context(), change: func() { change(a) }}
	if got, err := b.groupFind(ctx, g, q); !errors.Is(err, errChatConflict) || !reflect.DeepEqual(got, GroupFindResult{}) {
		t.Fatal("search missed identity change", err)
	}
	change(b)
	ctx = &groupScanContext{Context: t.Context(), change: func() { change(a) }}
	if got, err := b.groupThread(ctx, g, root.PostID, ""); !errors.Is(err, errChatConflict) || !reflect.DeepEqual(got, GroupThread{}) {
		t.Fatal("thread missed identity change", err)
	}
}

// Switch the synthetic chat on the first cancellation check in the loop.
type groupScanContext struct {
	context.Context
	checks int
	change func()
}

func (ctx *groupScanContext) Err() error {
	ctx.checks++
	if ctx.checks == 2 {
		ctx.change()
	}
	return ctx.Context.Err()
}

func TestGroupFindLongStandaloneReadOnly(t *testing.T) {
	identityChat(t) // An unbound host has no bearing on a standalone profile.
	a, _ := friends(t)
	room := newGroupTest(t, a, "Room", "wang")
	must(t, a.policy("wang", Send))
	// JSON-escaped, this exceeds the short mail summary buffer.
	body := strings.Repeat("<&>", 4800) + "末段追溯"
	post := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: body})
	snapshot := func() map[string]string {
		t.Helper()
		files := map[string]string{}
		must(t, filepath.WalkDir(a.path, func(path string, d os.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			data, err := os.ReadFile(path)
			if err == nil {
				files[path] = hash(data)
			}
			return err
		}))
		return files
	}
	before := snapshot()
	hits := runGroupFind(t, a, room.ID, GroupFindQuery{Terms: []string{"末段追溯"}})
	if len(hits.Messages) != 1 || hits.Messages[0].Text != body || hits.Messages[0].PostID != post.PostID {
		t.Fatal("missed the end of a long post")
	}
	thread := readGroupThread(t, a, room.ID, post.PostID, "")
	if len(thread.Messages) != 1 || thread.Messages[0].Text != body || len(thread.Messages[0].Deliveries) != 1 || thread.Messages[0].Deliveries[0].State != "awaiting_owner" || !reflect.DeepEqual(thread.Messages[0].Deliveries, hits.Messages[0].Deliveries) {
		t.Fatal("reading changed the body or pending receipt")
	}
	if !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("filtered reads modified the local profile")
	}
}
