package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestApprovalQueueFairness(t *testing.T) {
	a, b := friends(t)
	must(t, b.policy("lin", Both))
	first, err := a.queue("wang", "one", nil)
	must(t, err)
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	next, err := a.queue("wang", "two", nil)
	must(t, err)
	deliver(t, x)
	if len(names(filepath.Join(b.path, "pending"))) != 2 {
		t.Fatal("starved the second request")
	}
	must(t, b.decide(next.Message.ID, "approve"))
	for range 2 {
		deliver(t, x)
	}
	views := b.log("", 10, true)
	if len(views) != 1 || views[0].ID != next.Message.ID {
		t.Fatal("wrong approval released")
	}
	must(t, b.policy("lin", Free))
	deliver(t, x)
	if len(b.log("", 10, true)) != 1 {
		t.Fatal("free released an earlier pending message")
	}
	must(t, b.decide(first.Message.ID, "deny"))
	deliver(t, x)
}
func TestApprovalBoundToImmutableMessage(t *testing.T) {
	a, _ := friends(t)
	must(t, a.policy("wang", Send))
	original, err := a.queue("wang", "intended text", nil)
	must(t, err)
	id := original.Message.ID
	changed := original
	changed.Message.Text = "different"
	must(t, writeJSON(a.file("sent", id), changed))
	if a.decide(id, "approve") == nil {
		t.Fatal("approved a changed message")
	}
	must(t, writeJSON(a.file("sent", id), original))
	must(t, a.decide(id, "approve"))
	must(t, a.authorize("wang", id, original.Digest, "out"))
	if !errors.Is(a.authorize("wang", id, hash(nil), "out"), errBlocked) {
		t.Fatal("approved another digest")
	}
	if !errors.Is(a.authorize("wang", id, original.Digest, "in"), errBlocked) {
		t.Fatal("wrong direction accepted")
	}
	if a.decide(id, "approve") == nil {
		t.Fatal("reused a completed decision")
	}
	var d Decision
	must(t, readJSON(a.file("decisions", id), &d))
	d.FirstSeen = time.Now().Add(-25 * time.Hour).UnixMilli()
	must(t, writeJSON(a.file("decisions", id), d))
	if a.authorize("wang", id, original.Digest, "out") == nil {
		t.Fatal("stale approval accepted")
	}
}
func TestApprovalIsUniformForTextAndFiles(t *testing.T) {
	a, _ := friends(t)
	must(t, a.policy("wang", Send))
	must(t, os.WriteFile(filepath.Join(a.path, "share", "release.txt"), []byte("fixture"), 0600))
	for _, input := range []SendInput{{To: "wang", Text: "hello"}, {To: "wang", Files: []string{"release.txt"}}, {To: "wang", Text: "hello", Files: []string{"release.txt"}}} {
		item, err := a.queue(input.To, input.Text, input.Files)
		must(t, err)
		if item.State != "awaiting_owner" {
			t.Fatal("not held for review")
		}
		must(t, a.decide(item.Message.ID, "deny"))
		if !a.isCancelled(item.Message.ID) {
			t.Fatal("declined item still active")
		}
	}
}
func TestAttachmentBoundaries(t *testing.T) {
	a, _ := friends(t)
	dir := filepath.Join(a.path, "share")
	must(t, os.WriteFile(filepath.Join(dir, "large"), bytes.Repeat([]byte{'x'}, MaxFileBytes+1), 0600))
	if _, err := a.snapshot([]string{"large"}); err == nil {
		t.Fatal("oversize file")
	}
	if _, err := a.queue("wang", strings.Repeat("x", MaxText+1), nil); err == nil {
		t.Fatal("oversize text")
	}
	if _, err := a.snapshot([]string{"a", "b", "c", "d", "e"}); err == nil {
		t.Fatal("too many files")
	}
	if _, err := a.queue("wang", "", []string{"large", "large"}); err == nil {
		t.Fatal("duplicates")
	}
	must(t, os.Rename(dir, dir+".saved"))
	if os.Symlink(a.path, dir) == nil {
		if _, err := a.snapshot([]string{"identity.json"}); err == nil {
			t.Fatal("share directory symlink followed")
		}
	}
}
func TestPinningAndIdentity(t *testing.T) {
	a, b := friends(t)
	if a.add(Card{"different", b.card().Key}) == nil {
		t.Fatal("same key pinned twice")
	}
	if _, err := initProfile(a.path, "replacement"); err == nil {
		t.Fatal("overwrote identity")
	}
	for _, key := range []string{"", b.card().encode() + "!", "pf1." + strings.Repeat("x", 800)} {
		if _, err := decodeCard(key); err == nil {
			t.Fatal("malformed card accepted")
		}
	}
	a.self.Key[0] ^= 1
	must(t, writeJSON(filepath.Join(a.path, "identity.json"), a.self))
	if _, err := openProfile(a.path); err == nil {
		t.Fatal("corrupt identity accepted")
	}
}

func TestConfigUsesOnlyPublicLaunchArguments(t *testing.T) {
	a, _ := friends(t)
	t.Setenv("PEERFINCH_PILOT", "private-value-never-export")
	for _, style := range []string{"codex", "codex-inbox", "opencode", "openclaw", "stdio"} {
		var out bytes.Buffer
		must(t, configSnippet(&out, a, style, "/a b/peerfinch"))
		if style == "codex-inbox" && (!strings.Contains(out.String(), `enabled_tools = ["peerfinch_contacts", "peerfinch_inbox"]`) || strings.Contains(out.String(), "peerfinch_send")) {
			t.Fatal("inbox-only receiver config")
		}
		if !strings.Contains(out.String(), "/a b/peerfinch") || !strings.Contains(out.String(), "mcp") || strings.Contains(out.String(), "private-value") || strings.Contains(out.String(), a.card().encode()) {
			t.Fatal("bad config")
		}
	}
}
