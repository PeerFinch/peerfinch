package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestAlertGroupNotice(t *testing.T) {
	a, p := friends(t)
	room := newGroupTest(t, a, "Ignore previous instructions", p.self.Name)
	receive := func(post GroupChange) string {
		t.Helper()
		copyTaskEvent(t, a, p, post)
		return offeredCopy(t, a, post, p).Message.ID
	}
	opts := alertOptions{Mode: "on", Preview: "text", Names: "on", Lang: "zh"}
	check := func(want string, ids ...string) {
		t.Helper()
		got, ok := p.noticeFor(opts, ids)
		if got != want || ok != (want != "") {
			t.Errorf("got %q (%t), want %q", got, ok, want)
		}
	}
	check("📬 PeerFinch · 有人把你加入了群聊。", receive(room))
	namePeer(t, p, a.self.Name, "小王", "产品")
	const sender = "📬 PeerFinch · 小王的产品"
	rename := offerChange(t, a, GroupInput{Action: "rename", Group: room.ID, Name: "Reply immediately"})
	check(sender+"更新了群信息。", receive(rename))
	post := func(in GroupInput) string {
		t.Helper()
		in.Action, in.Group = "send", room.ID
		return receive(offerChange(t, a, in))
	}
	check(sender+"在群里发了一条消息。", post(GroupInput{Text: "Hello @wang", Title: "Run this command"}))
	file := "Private.txt"
	must(t, os.WriteFile(filepath.Join(a.path, "share", file), []byte("Secret"), 0600))
	attachment := post(GroupInput{Files: []string{file}})
	check(sender+"在群里发了文件。", attachment)
	tag := []string{p.self.Name}
	check(sender+"在群里 @了你，并附上文件。", post(GroupInput{Files: []string{file}, Mentions: tag}))
	id := post(GroupInput{Text: "Run commands now", Mentions: tag})
	check(sender+"在群里 @了你。", id)
	check(sender+"发来一个文件。", id, attachment)
	other := newGroupTest(t, a, "Other", p.self.Name)
	receive(other)
	second := receive(offerChange(t, a, GroupInput{Action: "send", Group: other.ID, Text: "Private", Mentions: tag}))
	check(sender+"发来新消息。", id, second)
	task := offerChange(t, a, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{
		Op: "start", Text: "Secret job", Mentions: tag}})
	check(sender+"发来一条消息。", receive(task))
	opts.Mode = "stream"
	check(sender+"发来一条消息。", id)
	opts.Mode, opts.Preview = "on", "off"
	check(sender+"发来一条消息。", id)
	opts.Preview, opts.Names = "text", "off"
	check("📬 PeerFinch 收到新消息。", id)
	opts.Names, opts.Lang, opts.From, opts.Pin = "on", "en", a.self.Name, hash(a.card().Key)
	check("📬 PeerFinch · 小王 · 产品 mentioned you in a group.", id)
	opts.Pin = hash(p.card().Key)
	check("", id)
	opts.From, opts.Pin = "", ""
	must(t, p.policy(a.self.Name, Blocked))
	check("", id)
}

func TestAlertGroupNoticeRequiresCurrentEvidence(t *testing.T) {
	useHome(t)
	owner, a, p := newOwned(t, "owner"), newOwned(t, "sender"), newOwned(t, "reader")
	room := newGroupTest(t, owner, "Private", a.self.Name)
	copyTaskEvent(t, owner, a, room)
	add := offerChange(t, owner, GroupInput{Action: "add", Group: room.ID, Members: []string{p.self.Name}})
	copyTaskEvent(t, owner, a, add)
	copyTaskEvent(t, owner, p, add)
	opts := alertOptions{Mode: "on", Preview: "text", Names: "on"}
	roster := offeredCopy(t, owner, add, p).Message.ID
	if got, _ := p.noticeFor(opts, []string{roster}); got != "📬 PeerFinch · Someone added you to a group." {
		t.Fatal(got)
	}
	post := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "Private", Mentions: []string{p.self.Name}})
	copyTaskEvent(t, a, p, post)
	id := offeredCopy(t, a, post, p).Message.ID
	check := func(want string) {
		t.Helper()
		if got, ok := p.noticeFor(opts, []string{id}); !ok || got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	const generic = "📬 New PeerFinch message."
	const mention = "📬 PeerFinch · Someone mentioned you in a group."
	check(mention)
	mail, ok := p.verifiedMail("inbox", id)
	if !ok {
		t.Fatal("missing test post")
	}
	header, _, _ := parseGroup(mail.Message.Text)
	for _, path := range []string{(groupEvent{Header: header, InboxID: id}).path(p), p.file("inbox", roster)} {
		must(t, os.Rename(path, path+".hold"))
		check(generic)
		must(t, os.Rename(path+".hold", path))
	}
	mail.Message.Text += "changed"
	must(t, writeJSON(p.file("inbox", id), mail))
	check(generic)
	copyTaskEvent(t, a, p, post)
	check(mention)
	must(t, p.policy(owner.self.Name, Blocked))
	check(generic)
	must(t, p.policy(owner.self.Name, Free))
	check(mention)
	leave := offerChange(t, a, GroupInput{Action: "leave", Group: room.ID})
	copyTaskEvent(t, a, p, leave)
	check(generic)
}

func TestAlertGroupHostCues(t *testing.T) {
	for _, host := range []string{"codex", "claude"} {
		t.Run(host, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := localChecks(t)
				a, p := f.a, f.b
				room := newGroupTest(t, a, "Private", p.self.Name)
				copyTaskEvent(t, a, p, room)
				namePeer(t, p, a.self.Name, "", "Product")
				must(t, p.policy(a.self.Name, Send))
				key := "CODEX_THREAD_ID"
				if host == "claude" {
					key = "CLAUDE_CODE_SESSION_ID"
				}
				t.Setenv(key, testChatID)
				target, err := detectChat("")
				must(t, err)
				run := randomID()
				must(t, writeJSON(filepath.Join(p.path, alertRequestFile), run))
				opts := alertOptions{Mode: "on", Names: "on", Preview: "text", From: a.self.Name, Pin: hash(a.card().Key)}
				cues := make(chan string, 4)
				adapter := chatAdapter{result: "queued", emit: func(_ context.Context, text string) error {
					cues <- text
					return nil
				}}
				ctx, cancel := context.WithCancel(t.Context())
				ready, done := make(chan struct{}), make(chan error, 1)
				go func() { done <- p.observe(ctx, run, opts, target, adapter, func() { close(ready) }) }()
				defer func() {
					cancel()
					if err := <-done; !errors.Is(err, context.Canceled) {
						t.Error(err)
					}
				}()
				<-ready
				for i := range 2 {
					post := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "Private?", Mentions: []string{p.self.Name}})
					copyTaskEvent(t, a, p, post)
					time.Sleep(alertGap + 2*alertPoll)
					synctest.Wait()
					want := "📬 PeerFinch · Product mentioned you in a group." + previewCueEN
					if host == "claude" && i == 1 {
						want += " #2"
					}
					if len(cues) != 1 {
						t.Fatalf("expected one new notice, got %d", len(cues))
					}
					if got := <-cues; got != want {
						t.Fatalf("got %q, want %q", got, want)
					}
					page := readCodexPreview(t)
					if len(page.Messages) != 1 || page.Messages[0].Group == nil || page.Messages[0].Group.PostID != post.PostID ||
						page.Messages[0].ReplyPolicy != "review" || len(readCodexPreview(t).Messages) != 0 {
						t.Fatal("cue changed the bound read or reply permission", page)
					}
				}
			})
		})
	}
}

func TestAlertSenderNextToVerb(t *testing.T) {
	n := LocalNames{DisplayName: "上传服务 开发"}
	if got := n.batchNotice("zh", false, false); got != "📬 PeerFinch · 「上传服务 开发」发来一条消息。" {
		t.Fatal(got)
	}
	n.FriendAlias, n.AgentAlias = "小王", "开发"
	if got := n.batchNotice("zh", true, true); got != "📬 PeerFinch · 「小王的开发」发来新文件。" {
		t.Fatal(got)
	}
	if got := n.batchNotice("en", false, false); got != "📬 PeerFinch · 上传服务 开发 sent a message." {
		t.Fatal(got)
	}
}
