package main

import (
	"cmp"
	"os"
	"slices"
	"strings"
)

// Only a lone named chat preview can refine the ordinary notice. Recheck
// the exact receipt, its index and the current roster on every attempt.
// Never wait for an index or advance the preview cursor to produce a cue.
func (p *Profile) groupNotice(account ownerAccount, id string, a arrival, labels LocalNames, lang string) string {
	// Avoid decoding a private file just to decide whether this is group mail.
	if a.files > 0 {
		head, ok := p.mailHeader("inbox", id)
		if !ok || !strings.HasPrefix(head.Message.Text, groupPrefix) {
			return ""
		}
	}
	mail, ok := p.verifiedMail("inbox", id)
	if !ok || mail.State != "received" || mail.ReceivedAt != a.received || a.received <= 0 ||
		len(mail.Message.Files) != a.files || mail.Foreground {
		return ""
	}
	h, _, ok := parseGroup(mail.Message.Text)
	if !ok || h.Task != nil || h.Kind != "post" && h.Kind != "roster" {
		return ""
	}
	g, err := p.loadGroup(h.ID)
	if err != nil || g == nil || g.latest.Header.Revision != h.Revision || !p.followTaskAccess(account, g, a.peer.Name) {
		return ""
	}
	me, ok := memberAt(g.active, p.self.Name, hash(p.card().Key))
	if !ok {
		return ""
	}
	path := (groupEvent{Header: h, InboxID: id}).path(p)
	var ev groupEvent
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || readJSON(path, &ev) != nil {
		return ""
	}
	if h.Kind == "post" {
		if _, err := p.followTaskMessage(g, g.latest); err != nil {
			return ""
		}
	}
	if ev.InboxID != id || ev.At != a.received || ev.Author != a.peer.Name || ev.Pin != hash(a.peer.Key) ||
		ev.Historical || len(ev.Deliveries) != 0 || !matchesGroupActivity(mail, ev, ev.Author, me.Name, ev.Pin) ||
		!g.visible(ev, me.Name, me.Pin) {
		return ""
	}

	// Group names and draft titles come from other agents. Even valid labels
	// can be instructions. Only the existing local sender label enters a cue.
	cue := func(zh, en string) string {
		const prefix = "📬 PeerFinch · "
		sender := labels.noticeSender(lang)
		if lang == "zh" {
			return prefix + cmp.Or(sender, "有人") + zh + "。"
		}
		return prefix + cmp.Or(sender, "Someone") + " " + en + "."
	}
	mentioned := slices.Contains(h.Mentions, me)
	switch {
	case h.Kind == "roster" && me.Since == h.Revision:
		return cue("把你加入了群聊", "added you to a group")
	case h.Kind == "roster":
		return cue("更新了群信息", "updated a group")
	case mentioned && a.files > 0:
		return cue("在群里 @了你，并附上文件", "mentioned you in a group message with attachments")
	case mentioned:
		return cue("在群里 @了你", "mentioned you in a group")
	case a.files > 0:
		return cue("在群里发了文件", "sent a group message with attachments")
	default:
		return cue("在群里发了一条消息", "sent a group message")
	}
}
