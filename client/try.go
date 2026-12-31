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
	return p.awaitPinnedInbox(ctx, peer, owned, after, replyTo, seconds, "")
}

// A send-and-wait operation also requires its original contact and a live
// receiver. Ordinary inbox lookups still work on offline, saved receipts.
func (p *Profile) awaitPinnedInbox(ctx context.Context, peer string, owned bool, after, replyTo string, seconds int, expectedPin string) (History, error) {
	empty := History{Source: Notice, Messages: []View{}}
	if seconds < 1 || seconds > 300 || peer != "" && !handle.MatchString(peer) || after != "" && !validID.MatchString(after) {
		return empty, errProtocol
	}
	if owned && p.owner == "" {
		return empty, errMembership
	}
	// An outgoing message ID selects one question, not a position in the
	// inbox. Pin the whole wait to the contact that received that question.
	var pin, digest string
	if replyTo != "" {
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
		if !ok {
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
	// A send-and-wait already has its own receipt and receiver checks.
	finish := func(h History) (History, error) {
		if replyTo != "" && expectedPin == "" {
			parent, err := p.replyParent(peer, pin, replyTo)
			if err != nil || parent.Digest != digest {
				return empty, errReplyWait
			}
			h = p.savedMailStatus(h)
			h.ParentDelivery = p.replyDelivery(parent)
			if h.ParentDelivery == nil {
				h.ReceiverNotice += " Could not confirm the original delivery state. Do not resend."
			}
			if err := ctx.Err(); err != nil {
				return empty, err
			}
			c, err := p.get(peer)
			if err != nil || c.Policy == Blocked || hash(c.Key) != pin {
				return empty, errBlocked
			}
		}
		// The chat can choose a different agent while waiting. Check before
		// returning either an answer or the original delivery status.
		if len(h.Messages) > 0 || replyTo != "" && expectedPin == "" {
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
			(expectedPin == "" || e.Handoff == nil && e.Message.Check == nil && !e.Message.NamedReview) &&
			(peer == "" || e.Message.From == peer && !groupOnly(e.Message.Text)) &&
			(replyTo == "" || e.Message.ReplyTo == replyTo && e.PeerFingerprint == pin)
	}
	index := waitIndex{match: match, after: last}
	for {
		if pin != "" {
			c, err := p.get(peer)
			if err != nil || c.Policy == Blocked || hash(c.Key) != pin ||
				expectedPin != "" && (pin != expectedPin || c.Policy != Free || !p.running()) {
				return empty, errBlocked
			}
		}
		found, err := index.scan(ctx, p, timer.C)
		if err == errWaitElapsed {
			return finish(empty)
		}
		if err != nil {
			return empty, err
		}
		for _, r := range found {
			select {
			case <-ctx.Done():
				return empty, ctx.Err()
			case <-timer.C:
				return finish(empty)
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
		select {
		case <-ctx.Done():
			return empty, ctx.Err()
		case <-timer.C:
			return finish(empty)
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
	files, err := os.ReadDir(filepath.Join(p.path, "inbox"))
	if err != nil && s.strict {
		return nil, errReceivedLookup
	}
	if s.checked == nil {
		s.checked = make(map[string]bool)
	}
	var found []mailRow
	var buf mailBuffer
	for _, file := range files {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer:
			return nil, errWaitElapsed
		default:
		}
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
