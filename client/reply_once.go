package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var (
	errOnceUnavailable = errors.New("automatic reply unavailable. Display only. Use an original text question with can_reply_once=true from this chat's active text alerts. Do not retry with regular send")
	errOnceAnswered    = errors.New("a linked reply is already on record. No new answer queued. Check outgoing history for its state, do not resend")
	errOnceHistory     = errors.New("could not verify earlier answers. No automatic reply queued. Check outgoing history before sending")
)

// Explicit false or null must never downgrade an automatic reply to
// unrestricted, repeatable manual send.
type onceFlag bool

func (f *onceFlag) UnmarshalJSON(data []byte) error {
	if string(data) != "true" {
		return errOnceUnavailable
	}
	*f = true
	return nil
}

// Reuse the exact classification from the bound reader, including the
// checks for expired and incomplete local reviews. This flag identifies a
// candidate, not a decision that an answer is wanted or authorized.
func (p *Profile) classifyReplies(page *previewPage, s alertState) {
	p.reviewAlerts(page)
	// An upgraded listener can still receive mail through an older connector.
	// Match the send checks before suggesting either automatic reply path.
	current := len(page.Messages) > 0 && p.connectorVersion() == version
	var unavailable bool
	for i := range page.Messages {
		m := &page.Messages[i]
		m.CanReplyOnce = m.ordinaryRoot && m.From != "" && m.ReplyPolicy == Free &&
			m.ReplyRef != "" && m.ReviewRef == nil && m.received >= s.Started &&
			s.Version == version && s.Started > 0
		// A message handed over while name visibility changes is for
		// display only, including in a group.
		if m.Group != nil && m.received < s.Started {
			m.ReplyPolicy = ""
		}
		if !current && (m.CanReplyOnce || m.Group != nil && m.ReplyPolicy != "") {
			m.CanReplyOnce, m.ReplyPolicy = false, ""
			unavailable = true
		}
	}
	if unavailable {
		page.Source += " Automatic replies are unavailable. Tell the owner to check whether this agent's receiver is up to date."
	}
}

func (p *Profile) queueSend(ctx context.Context, in SendInput, raw []byte, cli bool) (Entry, error) {
	if strings.HasPrefix(string(in.ReplyTo), answerPrefix) {
		return p.answerPickup(ctx, in, raw, cli)
	}
	if in.FollowUpTo != "" {
		if !in.validQuestion(raw, cli) {
			return Entry{}, errFollowQuestion
		}
		return p.queueFollowQuestion(ctx, in)
	}
	if in.WaitForReply != 0 && !in.validQuestion(raw, cli) {
		return Entry{}, errWaitQuestion
	}
	if !in.ReplyOnce {
		peer, pin, err := p.resolveTarget(in.To)
		if err != nil {
			return Entry{}, err
		}
		return p.queueDirectMode(ctx, peer, pin, in.Text, in.Files, string(in.ReplyTo), messageMode{chatSend: true, asked: in.WaitForReply > 0})
	}
	var original SendInput
	fields := strictInputFields(raw, MaxText*6+4096, &original)
	if cli {
		original.To = in.To
	}
	peer, exact := strings.CutPrefix(in.To, "@")
	if !exact || !handle.MatchString(peer) || !bool(original.ReplyOnce) || original.To != in.To ||
		original.ReplyTo != in.ReplyTo || original.Text != in.Text || in.Files != nil ||
		!fields.only("text", "to", "reply_to", "reply_once") || (fields["to"] == nil) != cli ||
		fields["text"] == nil || fields["reply_to"] == nil || fields["reply_once"] == nil ||
		strings.TrimSpace(in.Text) == "" || strings.HasPrefix(in.Text, groupPrefix) ||
		!strings.HasPrefix(string(in.ReplyTo), "ref:") {
		return Entry{}, errOnceUnavailable
	}
	return p.replyOnce(ctx, peer, string(in.ReplyTo), in.Text)
}

// The outbox lock serializes with both deliberate replies and other hosts.
// The other locks protect local policy changes and binding switches. On
// contention release everything before retrying, never wait holding one.
func (p *Profile) tryReplyLocks() (func(), error) {
	unlock, err := p.tryLockOutbox()
	if err != nil {
		return nil, err
	}
	control, err := p.profileLock(".alerts-control.lock")
	if err != nil {
		unlock()
		return nil, err
	}
	contacts, err := p.profileLock(".contacts.lock")
	if err != nil {
		control.Close()
		unlock()
		return nil, err
	}
	return func() { contacts.Close(); control.Close(); unlock() }, nil
}

func (p *Profile) activeReplyReader() (alertState, bool) {
	s, active := p.alertState()
	if !active || p.owner == "" || s.Version != version || s.previewMode() != "text" || s.Names != "on" ||
		s.Host != "claude" && s.Host != "codex" || s.Session == "" || s.Started <= 0 ||
		len(s.Recent) > alertBacklog || s.Arrivals < int64(len(s.Recent)) {
		return s, false
	}
	_, ok := p.listenerTarget(s)
	return s, ok
}

func (p *Profile) readInRun(s alertState, id string) bool {
	var cursor previewCursor
	if readJSON(filepath.Join(p.path, ".alerts-seen.json"), &cursor) != nil ||
		cursor.Run != s.ID || cursor.Through <= 0 || cursor.Through > s.Arrivals {
		return false
	}
	base := s.Arrivals - int64(len(s.Recent))
	if i := slices.Index(s.Recent, id); i >= 0 {
		return base+int64(i) < cursor.Through
	}
	// Completed blocks leave no ID file. Look for an unread ID in any
	// outstanding block before treating it as part of a retired page.
	// A busy chat may be partway through reading the first block.
	if !s.Paged || base < alertBacklog || base%alertBacklog != 0 {
		return false
	}
	for pos := cursor.Through; pos < base; pos += alertBacklog - pos%alertBacklog {
		var ids []string
		if readJSON(p.previewFile(s.ID, pos), &ids) != nil || len(ids) != alertBacklog {
			return false
		}
		if i := slices.Index(ids, id); i >= 0 {
			return int64(i) < pos%alertBacklog
		}
	}
	// Verify the arrival time, filter, pair and reference independently.
	return cursor.Through >= alertBacklog
}

func (p *Profile) replyOnce(ctx context.Context, peer, ref, text string) (Entry, error) {
	unlock, err := waitWriteLock(ctx, p.tryReplyLocks)
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	s, ok := p.activeReplyReader()
	if !ok || p.connectorVersion() != version {
		return Entry{}, errOnceUnavailable
	}
	c, err := p.get(peer)
	if err != nil || c.Policy != Free {
		return Entry{}, errOnceUnavailable
	}
	pin := hash(c.Key)
	id, err := p.resolveReply(peer, pin, ref)
	if err != nil || !p.readInRun(s, id) {
		return Entry{}, errOnceUnavailable
	}
	o := alertOptions{Mode: "on", Preview: "text", Names: "on", From: s.From, Pin: s.Pin}
	page, _, err := p.previewPage(o, []string{id}, true)
	if err != nil || len(page.Messages) != 1 {
		return Entry{}, errOnceUnavailable
	}
	p.classifyReplies(&page, s)
	m := page.Messages[0]
	if !m.CanReplyOnce || m.From != peer || m.ReplyRef != ref {
		return Entry{}, errOnceUnavailable
	}
	if err = p.unanswered(ctx, peer, pin, id); err != nil {
		return Entry{}, err
	}
	return p.queueMessageMode(peer, pin, text, id, func(string) ([]Attachment, error) {
		if ctx.Err() != nil {
			return nil, errWriteCanceled
		}
		if now, ok := p.activeReplyReader(); !ok || now.ID != s.ID || p.connectorVersion() != version {
			return nil, errOnceUnavailable
		}
		return nil, nil
	}, 0, messageMode{replyOnce: true})
}

// Sent records are published before outbox entries. A queued, unapproved,
// interrupted, declined or already delivered answer all count. Looking only
// at a recent page or delivery receipts would reopen the race on restart.
func (p *Profile) unanswered(ctx context.Context, peer, pin, id string) error {
	return p.checkPriorAnswer(ctx, peer, pin, id, 0)
}

// Owner-assisted pickup also flags later standalone mail to this peer. It
// may be a separate answer. Never guess based on message text.
func (p *Profile) checkPriorAnswer(ctx context.Context, peer, pin, id string, since int64) error {
	later := false
	dir := filepath.Join(p.path, "sent")
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return errOnceHistory
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errOnceHistory
	}
	var buf mailBuffer
	for _, entry := range entries {
		if ctx.Err() != nil {
			return errWriteCanceled
		}
		key, json := strings.CutSuffix(entry.Name(), ".json")
		if !json || !validID.MatchString(key) {
			continue
		}
		if !entry.Type().IsRegular() {
			return errOnceHistory
		}
		row, _, ok := buf.summary(p, "sent", key)
		if !ok {
			return errOnceHistory
		}
		if !p.directPair(row, "sent", key, peer, pin) {
			continue
		}
		if row.Message.ReplyTo == id {
			return errOnceAnswered
		}
		if since > 0 && row.Message.ReplyTo == "" && row.Message.Created >= since {
			later = true
		}
	}
	if later {
		return errCheckOutgoing
	}
	return nil
}
