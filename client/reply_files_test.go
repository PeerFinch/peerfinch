package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestReplyFilesCLIAndMCP(t *testing.T) {
	host := identityChat(t)
	a, b, c := newOwned(t, "author"), newOwned(t, "editor"), newOwned(t, "other")
	ownName(t, b, "改稿助手")
	ownName(t, c, "改稿助手")
	sent := func() string {
		return storePageEntry(t, a, "sent", Entry{State: "delivered", PeerFingerprint: hash(b.card().Key),
			Message: Message{ID: randomID(), From: "author", To: "editor", Text: "PRIVATE request", Files: []Attachment{{Name: "PRIVATE.md", Bytes: []byte("original")}}}})
	}
	parent, another := sent(), sent()
	id := func(i int) string { return fmt.Sprintf("%032x", i) }
	save := func(i int, peer *Profile, ref string, files ...Attachment) {
		t.Helper()
		storePageEntry(t, a, "inbox", Entry{State: "received", PeerFingerprint: hash(peer.card().Key), ReceivedAt: 100,
			Message: Message{ID: id(i), From: peer.self.Name, To: "author", Text: "PRIVATE caption", ReplyTo: ref, Files: files, Created: int64(200 - i)}})
	}
	// Equal arrival times and reversed sender clocks. More than a page of
	// text-only replies and unrelated files must not displace any result.
	const name = "产品介绍.md"
	for i := 1; i <= 20; i++ {
		save(i, b, parent, Attachment{Name: name, Bytes: []byte{byte(i)}})
		save(i+30, b, parent)
		save(i+60, b, another, Attachment{Name: name, Bytes: []byte("other")})
	}
	// Streamed metadata remains available without opening the stored blob.
	large := Attachment{Name: name, Size: MaxFileBytes + 1, SHA256: hash([]byte("large")), Blocks: hash([]byte("blocks"))}
	save(21, b, parent, large, Attachment{Name: "说明.txt", SHA256: hash(nil)})
	save(91, b, "", Attachment{Name: "PRIVATE.txt", Bytes: []byte("separate")})
	save(92, c, parent, Attachment{Name: name, Bytes: []byte("wrong contact")})
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	read := func(before string, reject bool) History {
		t.Helper()
		args := []string{"history", "@editor", "--reply-files", parent}
		query := map[string]any{"peer": "@editor", "replies_to": parent, "received_files": true}
		if before != "" {
			args = append(args, before)
			query["before"] = before
		}
		var out bytes.Buffer
		var remote, cli History
		disk := taskHistoryDisk(t, a)
		localErr := a.liveProfileCommand(t.Context(), args, nil, &out)
		remoteErr := invoke(t.Context(), client, "history", query, &remote)
		if !reflect.DeepEqual(disk, taskHistoryDisk(t, a)) {
			t.Fatal("lookup changed local records")
		}
		if reject {
			if localErr == nil || remoteErr == nil || out.Len() != 0 || !reflect.DeepEqual(remote, History{}) {
				t.Fatal("invalid scope returned mail")
			}
			return History{}
		}
		must(t, localErr)
		must(t, remoteErr)
		must(t, json.Unmarshal(out.Bytes(), &cli))
		if !reflect.DeepEqual(cli, remote) || cli.Running == nil || *cli.Running ||
			cli.ParentDelivery == nil || cli.ParentDelivery.ID != parent || cli.ParentDelivery.State != "delivered" {
			t.Fatal("CLI and MCP differ or lost the original receipt")
		}
		for _, unwanted := range []string{"PRIVATE", `"bytes"`, `"reply_ref"`, large.Blocks, a.path} {
			if strings.Contains(out.String(), unwanted) {
				t.Fatal("unexpected data in file reply history")
			}
		}
		for _, m := range cli.Messages {
			if m.ReplyTo != parent || m.From != "editor" || m.DisplayName != "改稿助手" || m.Text != "" || len(m.Files) == 0 || m.Created != 100 {
				t.Fatal("wrong reply or disclosure")
			}
		}
		return cli
	}
	read("", true) // unbound
	must(t, host.saveIdentity(a))
	page := read("", false)
	if len(page.Messages) != 20 || page.NextBefore != id(2) {
		t.Fatal("file replies must be filtered before pagination")
	}
	for i, m := range page.Messages[:19] {
		if m.ID != id(i+2) || len(m.Files) != 1 || m.Files[0] != (FileView{name, 1, hash([]byte{byte(i + 2)})}) {
			t.Fatal("merged or reordered same-name versions")
		}
	}
	last := page.Messages[19]
	if last.ID != id(21) || !reflect.DeepEqual(last.Files, []FileView{{name, large.Size, large.SHA256}, {"说明.txt", 0, hash(nil)}}) {
		t.Fatal("lost streamed metadata")
	}
	older := read(page.NextBefore, false)
	if len(older.Messages) != 1 || older.Messages[0].ID != id(1) || older.NextBefore != "" {
		t.Fatal("lost the oldest matching file")
	}
	for _, cursor := range []string{id(31), id(61), id(91), id(92)} {
		read(cursor, true)
	}
	must(t, a.policy("editor", Blocked))
	read("", true)
}

func TestReplyFilesLeavePreviewsAlone(t *testing.T) {
	f, chat := waitChat(t)
	q, got := waitAnswer(t, f)
	peer, id := f.b.self.Name, q.Message.ID
	query := []string{"history", peer, "--reply-files", id}
	var buf bytes.Buffer
	must(t, chat.liveProfileCommand(t.Context(), query, nil, &buf))
	var empty History
	must(t, json.Unmarshal(buf.Bytes(), &empty))
	if empty.Messages == nil || len(empty.Messages) != 0 || empty.ParentDelivery == nil || !strings.Contains(empty.Source, "text-only") {
		t.Fatal("an empty file page must not imply there were no replies")
	}
	must(t, os.WriteFile(filepath.Join(f.b.path, "share", "report.txt"), []byte("content"), 0600))
	answer, err := f.b.queueDirect(t.Context(), f.a.self.Name, "", "PRIVATE caption", []string{"report.txt"}, id)
	must(t, err)
	deliver(t, f.y)
	chat.state.Arrivals, chat.state.Recent = 2, []string{got.ReplyWait.Reply.ID, answer.Message.ID}
	chat.save(t)
	before := taskHistoryDisk(t, f.a)
	buf.Reset()
	must(t, chat.liveProfileCommand(t.Context(), query, nil, &buf))
	var h History
	must(t, json.Unmarshal(buf.Bytes(), &h))
	after := taskHistoryDisk(t, f.a)
	for path, original := range before {
		if now, ok := after[path]; !ok || now != original {
			t.Errorf("reply file lookup changed %s: present=%t, previous metadata=%s, current=%s, same digest=%t",
				filepath.Base(path), ok, diskMeta(original), diskMeta(now), diskDigest(original) == diskDigest(now))
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("reply file lookup added %s", filepath.Base(path))
		}
	}
	if len(h.Messages) != 1 {
		t.Fatalf("file-only page: got %d replies, want one", len(h.Messages))
	}
	v := h.Messages[0]
	if v.ID != answer.Message.ID || v.ReplyTo != id || len(v.Files) != 1 || v.Files[0].Name != "report.txt" {
		t.Fatal("file-only page did not return the exact attachment reply")
	}
	if v.Text != "" || v.ReplyRef != "" {
		t.Fatalf("file-only lookup exposed reply content: text=%t, reply_ref=%t", v.Text != "", v.ReplyRef != "")
	}
	all, err := chat.repliesPage(t.Context(), peer, id, "")
	must(t, err)
	if len(all.Messages) != 2 || !strings.Contains(all.Source, "reply_ref") {
		t.Fatal("ordinary reply lookup lost text or the bound preview reference")
	}
}

// Keep message hashes and directory names out of test logs.
func diskMeta(s string) string {
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		return s[:i]
	}
	return ""
}

func diskDigest(s string) string {
	return s[strings.LastIndexByte(s, '/')+1:]
}
