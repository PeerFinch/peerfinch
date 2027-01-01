package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Waiting is a read on the calling agent's own inbox. No message is consumed,
// no reply is generated and no model or application is started on its behalf.
func (p *Profile) awaitMail(ctx context.Context, peer string, owned bool, after string, seconds int) (History, error) {
	return p.awaitInbox(ctx, peer, owned, after, "", seconds)
}

func (p *Profile) awaitInbox(ctx context.Context, peer string, owned bool, after, replyTo string, seconds int) (History, error) {
	return p.awaitPinnedInbox(ctx, peer, owned, after, replyTo, seconds, nil)
}

// A send-and-wait requires the original receipt and free contact. Losing
// the receiver ends polling, but an answer may already be on disk.
func (p *Profile) awaitPinnedInbox(ctx context.Context, peer string, owned bool, after, replyTo string, seconds int, sent *Entry) (History, error) {
	empty := History{Source: Notice, Messages: []View{}}
	if seconds < 1 || seconds > 300 || peer != "" && !handle.MatchString(peer) || after != "" && !validID.MatchString(after) {
		return empty, errProtocol
	}
	if owned && p.owner == "" {
		return empty, errMembership
	}
	// An outgoing message ID selects one question, not a position in the
	// inbox. Pin the whole wait to the contact that received that question.
	var pin, digest, chat string
	if replyTo != "" {
		target, _ := inspectChat("")
		chat = target.digest()
		if peer == "" || owned || after != "" {
			return empty, errReplyWait
		}
		c, err := p.get(peer)
		if err != nil || c.Policy == Blocked {
			return empty, errReplyWait
		}
		pin = hash(c.Key)
		var ok bool
		digest, ok = p.directParentDigest("sent", replyTo, peer, pin)
		if !ok || sent != nil && (pin != sent.PeerFingerprint || digest != sent.Digest) {
			return empty, errReplyWait
		}
	}
	var last mailRow
	if after != "" {
		var e Entry
		if readJSON(p.file("inbox", after), &e) != nil || e.Message.ID != after || e.Message.To != p.self.Name || e.State != "received" || peer != "" && (e.Message.From != peer || groupOnly(e.Message.Text)) {
			return empty, errors.New("cursor must be a saved incoming message for this conversation")
		}
		last = e.mailRow("inbox")
	}
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	// A resumed wait can time out while the original send is still queued.
	// Read its current receipt once at the end, including on an empty result.
	// A send-and-wait already has its receipt. Recheck it before showing mail.
	finish := func(h History) (History, error) {
		if replyTo != "" && (sent == nil || len(h.Messages) > 0) {
			target, _ := inspectChat("")
			parent, err := p.replyParent(peer, pin, replyTo)
			if err != nil || parent.Digest != digest || target.digest() != chat ||
				sent != nil && (parent.State != "delivered" || !parent.Replies) {
				return empty, errReplyWait
			}
			if sent == nil {
				h = p.savedMailStatus(h)
				h.ParentDelivery = p.replyDelivery(parent)
				if h.ParentDelivery == nil {
					h.ReceiverNotice += " Could not confirm the original delivery state. Do not resend."
				}
			}
			if err := ctx.Err(); err != nil {
				return empty, err
			}
			c, err := p.get(peer)
			if err != nil || c.Policy == Blocked || hash(c.Key) != pin || sent != nil && c.Policy != Free {
				return empty, errBlocked
			}
		}
		// The chat can choose a different agent while waiting. Check before
		// returning either an answer or the original delivery status.
		if len(h.Messages) > 0 || replyTo != "" && sent == nil {
			if err := p.checkChatChoice(); err != nil {
				return empty, err
			}
		}
		return h, nil
	}
	// Index filenames once, then check only arrivals. The cursor is an inbox
	// message ID, so a sender's own clock cannot move the waiting window.
	match := func(e Entry) bool {
		return !e.Historical && e.Message.To == p.self.Name && e.State == "received" &&
			(sent == nil || e.Replies && !e.Foreground && e.Handoff == nil && e.Message.Check == nil && !e.Message.NamedReview) &&
			(peer == "" || e.Message.From == peer && !groupOnly(e.Message.Text)) &&
			(replyTo == "" || e.Message.ReplyTo == replyTo && e.PeerFingerprint == pin)
	}
	index := waitIndex{match: match, after: last}
	final := false
	for {
		if pin != "" {
			c, err := p.get(peer)
			if err != nil || c.Policy == Blocked || hash(c.Key) != pin || sent != nil && c.Policy != Free {
				return empty, errBlocked
			}
			if sent != nil && !p.running() {
				final = true
			}
		}
		// The last poll can precede the deadline by almost 300 ms. For
		// a specific question only, allow one more local scan, sharing the
		// index. Bound its work even when a very large inbox is changing.
		budget := timer.C
		if final {
			budget = time.After(100 * time.Millisecond)
		}
		found, err := index.scan(ctx, p, budget)
		if err == errWaitElapsed {
			if replyTo == "" || final && len(found) == 0 {
				return finish(empty)
			}
			final = true
			if len(found) == 0 {
				continue
			}
		} else if err != nil {
			return empty, err
		}
		expired := false
		for _, r := range found {
			if expired {
				break
			}
			select {
			case <-ctx.Done():
				return empty, ctx.Err()
			case <-budget:
				if replyTo == "" {
					return finish(empty)
				}
				// Verify at most one already indexed candidate at expiry.
				final, expired = true, true
			default:
			}
			e, ok := r.load(p)
			if !ok || !match(e) {
				continue
			}
			c, err := p.get(e.Message.From)
			if err != nil || c.Policy == Blocked || e.PeerFingerprint != "" && e.PeerFingerprint != hash(c.Key) {
				continue
			}
			if owned {
				if mine, _ := p.relation(c.Card); !mine {
					continue
				}
			}
			v := p.localNames().view(p, e)
			if replyTo != "" && v.ReplyTo != replyTo {
				continue
			}
			return finish(History{Source: Notice, Messages: []View{v}})
		}
		if final {
			return finish(empty)
		}
		select {
		case <-ctx.Done():
			return empty, ctx.Err()
		case <-timer.C:
			if replyTo == "" {
				return finish(empty)
			}
			final = true
		case <-tick.C:
		}
	}
}

var errWaitElapsed = errors.New("inbox wait elapsed")

// Receipts are published by atomic rename. Index headers once per wait, then
// load only possible matches. Starting a connection requires a complete scan,
// unlike a best-effort local read which can skip unreadable records.
type waitIndex struct {
	match   func(Entry) bool
	after   mailRow
	checked map[string]bool
	strict  bool
}

func (s *waitIndex) scan(ctx context.Context, p *Profile, timer <-chan time.Time) ([]mailRow, error) {
	dir, err := os.Open(filepath.Join(p.path, "inbox"))
	if err != nil {
		if s.strict {
			return nil, errReceivedLookup
		}
		return nil, nil
	}
	defer dir.Close()
	if s.checked == nil {
		s.checked = make(map[string]bool)
	}
	var found []mailRow
	var buf mailBuffer
	var files []os.DirEntry
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer:
			// The caller can still verify one candidate from this scan.
			if !s.strict && len(found) > 0 {
				return []mailRow{slices.MaxFunc(found, mailRow.compare)}, errWaitElapsed
			}
			return nil, errWaitElapsed
		default:
		}
		if len(files) == 0 {
			// Check cancellation and the scan budget between directory
			// batches instead of sorting the entire inbox up front.
			files, err = dir.ReadDir(128)
			if err != nil && err != io.EOF && s.strict {
				return nil, errReceivedLookup
			}
			if len(files) == 0 {
				break
			}
		}
		file := files[0]
		files = files[1:]
		id, jsonFile := strings.CutSuffix(file.Name(), ".json")
		if !jsonFile || s.checked[id] || id == s.after.id || !validID.MatchString(id) {
			continue
		}
		if !file.Type().IsRegular() {
			if s.strict {
				return nil, errReceivedLookup
			}
			continue
		}
		e, _, ok := buf.summary(p, "inbox", id)
		if !ok {
			if s.strict {
				return nil, errReceivedLookup
			}
			continue
		}
		match := s.match(e)
		// A deadline can interrupt a strict scan after seeing the header but
		// before verifying the body. Keep that candidate for the final read.
		s.checked[id] = !s.strict || !match
		if match {
			if r := e.mailRow("inbox"); s.after.id == "" || r.compare(s.after) > 0 {
				found = append(found, r)
			}
		}
	}
	slices.SortFunc(found, mailRow.compare)
	if s.after.id == "" {
		slices.Reverse(found)
	}
	return found, nil
}

func (p *Profile) waitCommand(ctx context.Context, args []string, out io.Writer) error {
	if slices.Contains(args, "--foreground") {
		return p.foregroundWaitCommand(ctx, args, out)
	}
	var peer, after, replyTo string
	owned := true
	seconds := 90
	if len(args) >= 2 && args[len(args)-2] == "--reply-to" {
		replyTo = args[len(args)-1]
		args = args[:len(args)-2]
		if len(args) < 1 || len(args) > 2 || args[0] == "--mine" || !validID.MatchString(replyTo) {
			return errReplyWait
		}
	}
	if len(args) > 0 && args[0] != "--mine" {
		owned = false
		var err error
		peer, err = p.resolvePeer(args[0])
		if err != nil {
			return err
		}
	}
	if len(args) > 1 {
		n, err := strconv.Atoi(args[1])
		if err != nil {
			return errProtocol
		}
		seconds = n
	}
	if len(args) > 2 {
		after = args[2]
	}
	if len(args) > 3 {
		return errors.New("use wait [--mine|PEER] [1..300 seconds] [AFTER_INBOX_ID] or wait PEER [SECONDS] --reply-to SENT_ID")
	}
	// Only a CLI wait for one exact question can share a text preview.
	// Plain inbox reads, MCP, and saved mail without a live binding stay read-only.
	var before alertState
	var pin string
	if replyTo != "" {
		before = p.previewBeforeWait(waitSeconds(seconds))
		if c, e := p.get(peer); e == nil && c.Policy == Free {
			pin = hash(c.Key)
		}
	}
	history, err := p.awaitInbox(ctx, peer, owned, after, replyTo, seconds)
	if err != nil {
		return err
	}
	if pin == "" || len(history.Messages) != 1 {
		return json.NewEncoder(out).Encode(history)
	}
	p.attachReplyRefs(ctx, peer, pin, replyTo, &history)
	m := &history.Messages[0]
	if err := writeWaitOutput(out, history); err != nil {
		return err
	}
	if before.ID != "" && m.ReplyRef != "" && !slices.Contains(before.Recent, m.ID) {
		r := questionReply{ID: m.ID, From: peer, ReplyTo: replyTo, ReplyRef: m.ReplyRef, Text: m.Text}
		p.commitWaitReply(ctx, before, pin, r)
	}
	return nil
}
