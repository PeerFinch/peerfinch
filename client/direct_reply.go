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
	errReplyTarget   = errors.New("reply_to must be a saved direct message from this contact")
	errReplyReceiver = errors.New("refresh this agent's existing receiver or reconnect its standalone profile with the new client before sending a direct reply")
	errReplyWait     = errors.New("use --reply-to with the ID of a direct message you sent to this contact")
	errSentFolder    = errors.New("could not read this agent's saved mail. Check the local inbox and sent folders before retrying")
	errSentCursor    = errors.New("use the next_before cursor from sent history for this contact")
	errSentLookup    = errors.New("could not verify a sent message for this contact and ID. Check the original receipt before sending again")
)

// A bound text preview uses a local reference, never an inbox ID in a
// host notification. Derive it from this pair so it cannot select mail
// from a different sender or profile. No new permissions or state.
func (p *Profile) previewRef(pin, id string) string {
	return "ref:" + hash([]byte("PeerFinch local reply\n" + hash(p.card().Key) + "/" + pin + "/" + id))[:32]
}

func (p *Profile) resolveReply(peer, pin, ref string) (string, error) {
	if suffix, local := strings.CutPrefix(ref, "ref:"); local {
		if !validID.MatchString(suffix) {
			return "", errReplyTarget
		}
		var match string
		for _, id := range names(filepath.Join(p.path, "inbox")) {
			if validID.MatchString(id) && p.previewRef(pin, id) == ref {
				if match != "" {
					return "", errReplyTarget
				}
				match = id
			}
		}
		ref = match
	}
	if _, ok := p.directRecord("inbox", ref, peer, pin); !ok {
		return "", errReplyTarget
	}
	return ref, nil
}

// Match locally against the other direction of this exact pair. Never use an
// ID from message text or dereference a group post or a private assignment.
// Project only metadata so looking up a parent never decodes file contents.
func (p *Profile) directParent(folder, id, peer, pin string) bool {
	_, ok := p.directParentDigest(folder, id, peer, pin)
	return ok
}

func (p *Profile) directParentDigest(folder, id, peer, pin string) (string, bool) {
	if !p.regularMessage(folder, id) {
		return "", false
	}
	row, ok := p.mailHeader(folder, id)
	return row.Digest, ok && p.directPair(row, folder, id, peer, pin)
}

func (p *Profile) regularMessage(folder, id string) bool {
	if !validID.MatchString(id) {
		return false
	}
	info, err := os.Lstat(p.file(folder, id))
	return err == nil && info.Mode().IsRegular()
}

func (p *Profile) directPair(row Entry, folder, id, peer, pin string) bool {
	if !handle.MatchString(peer) || peer == p.self.Name || !validHash.MatchString(pin) ||
		row.Historical || row.PeerFingerprint != pin || row.Message.ID != id || strings.HasPrefix(row.Message.Text, groupPrefix) {
		return false
	}
	if folder == "inbox" {
		return row.State == "received" && row.Message.From == peer && row.Message.To == p.self.Name
	}
	return folder == "sent" && row.Message.From == p.self.Name && row.Message.To == peer
}

// Exact receipts and direct replies additionally require the pinned pair.
func (p *Profile) directRecord(folder, id, peer, pin string) (Entry, bool) {
	e, ok := p.verifiedMail(folder, id)
	if !ok || !p.directPair(e, folder, id, peer, pin) {
		return Entry{}, false
	}
	return e, true
}

// A file sent yesterday can fall out of both recent history windows.
// Looking up its original ID never queues work, requests consent or retries.
func (p *Profile) sentHistory(peer, id string) (History, error) {
	c, err := p.get(peer)
	if err != nil || c.Policy == Blocked {
		return History{}, errSentLookup
	}
	row, ok := p.directRecord("sent", id, peer, hash(c.Key))
	if !ok {
		return History{}, errSentLookup
	}
	row.State = p.deliveryState(row)
	// Keep delivery lookups cheap and scoped. A receipt alone cannot tell
	// the caller whether anyone has replied, even after successful delivery.
	v := p.localNames().view(p, row)
	receipt := " This checks delivery only. For requested replies to this message use history PEER --replies-to SENT_ID or peerfinch_history with peer and replies_to. Do not resend."
	// A reply lookup walks forward from this ID. Only a verified reply_to
	// lets us point back to the conversation without reading its contents.
	if row.State == "expired" && v.ReplyTo != "" && row.Handoff == nil && row.Message.Check == nil && len(row.Message.Files) == 0 {
		receipt = " Local approval for this reply expired. Do not approve or resend it. To check the original message use history PEER --thread SENT_ID or peerfinch_history with peer and thread. Verify reply_to and check outgoing history for pending or unlinked replies. Keep formal reviews on their original route. Any new answer needs separate owner approval."
	}
	return p.savedMailStatus(History{Source: Notice + receipt, Messages: []View{v}}), nil
}

// A resumed chat might no longer have the receipt ID. Look through this
// contact's outgoing files only. Do not surface surrounding conversation,
// comments attached to a file, group posts or messages to another key.
func (p *Profile) sentFiles(peer string) (History, error) {
	return p.sentPage(peer, "", true)
}

// An unavailable folder must not look like an empty page or zero replies.
func (p *Profile) sentMailIDs(folder string) ([]string, error) {
	dir := filepath.Join(p.path, folder)
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return nil, errSentFolder
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, errSentFolder
	}
	return regularJSONNames(entries), nil
}

type sentScope uint8

const (
	sentOriginals sentScope = iota
	sentTransfers
	sentAll
)

// Keep the original views distinct. File transfers can be replies, while
// messages that started conversations cannot.
func (p *Profile) sentPage(peer, before string, filesOnly bool) (History, error) {
	if filesOnly {
		return p.sentRecords(peer, before, sentTransfers)
	}
	return p.sentRecords(peer, before, sentOriginals)
}

// A reply can itself ask a new question. Include it even if its parent has
// since disappeared, but only show reply_to for a resolvable parent.
func (p *Profile) outgoingPage(peer, before string) (History, error) {
	return p.sentRecords(peer, before, sentAll)
}

func (p *Profile) sentPin(peer string, scope sentScope) (string, error) {
	if scope == sentAll {
		// Check this chat's binding and its inbox before counting replies.
		return p.receivedPin(peer)
	}
	c, err := p.get(peer)
	if err != nil || c.Policy == Blocked {
		return "", errSentLookup
	}
	return hash(c.Key), nil
}

func (p *Profile) sentRecords(peer, before string, scope sentScope) (History, error) {
	const pageSize = 20
	pin, err := p.sentPin(peer, scope)
	if err != nil {
		return History{}, err
	}
	match := func(e Entry, files bool) bool {
		if scope == sentTransfers {
			return files
		}
		if scope == sentAll {
			return e.State != "" && e.State != "received"
		}
		return e.Message.ReplyTo == ""
	}
	var cursor mailRow
	if before != "" {
		e, ok := p.directRecord("sent", before, peer, pin)
		if !ok || !match(e, len(e.Message.Files) > 0) {
			return History{}, errSentCursor
		}
		cursor = e.mailRow("sent")
	}
	ids, err := p.sentMailIDs("sent")
	if err != nil {
		return History{}, err
	}
	var rows []mailRow
	var buf mailBuffer
	for _, id := range ids {
		if !p.regularMessage("sent", id) {
			continue
		}
		e, files, ok := buf.summary(p, "sent", id)
		if !ok || !match(e, files) || !p.directPair(e, "sent", id, peer, pin) {
			continue
		}
		r := e.mailRow("sent")
		if before == "" || r.compare(cursor) < 0 {
			rows = append(rows, r)
		}
	}
	slices.SortFunc(rows, mailRow.compare)
	book := p.localNames()
	out := History{Source: Notice, Messages: []View{}}
	replies := make(map[string]*replyTarget)
	var reader verifiedMailReader
	for i := len(rows) - 1; i >= 0; i-- {
		e, ok := reader.loadRow(p, rows[i])
		if !ok || !p.directPair(e, "sent", rows[i].id, peer, pin) || !match(e, len(e.Message.Files) > 0) {
			continue
		}
		// Offer a cursor only if another verified record actually exists.
		if len(out.Messages) == pageSize {
			out.NextBefore = out.Messages[pageSize-1].ID
			break
		}
		e.State = p.deliveryState(e)
		v := book.view(p, e)
		if scope == sentTransfers {
			v.Text = ""
		} else {
			replies[v.ID] = e.replyTarget()
		}
		out.Messages = append(out.Messages, v)
	}
	slices.Reverse(out.Messages)
	if scope != sentTransfers {
		if scope == sentAll {
			out.Source += " Includes follow-ups and replies. Check delivery state first. linked_reply_count counts verified direct replies saved here. Zero does not rule out a plain reply or mean that a response is due. For a formal review, use review_answer_id even if latest_reply_id differs. File checks count only matching check replies. Verify the current revision with check result."
		} else {
			out.Source += " linked_reply_count counts verified replies saved here. Zero does not rule out a plain reply, especially without direct_replies support."
		}
		if err := p.linkReplies(context.Background(), replies, out.Messages, scope == sentAll); err != nil {
			return History{}, err
		}
	}
	// A long scan must not return a contact that was replaced or blocked.
	if current, err := p.sentPin(peer, scope); err != nil || current != pin {
		return History{}, errSentLookup
	}
	return p.savedMailStatus(out), nil
}

// The sent folder has one record per ID. Keep each verified parent's
// contact and binding because a search page can span several contacts.
type replyTarget struct {
	peer, pin           string
	check               *checkBinding
	count               int
	latest              mailRow
	reviewStamp, answer string
}

func (e Entry) replyTarget() *replyTarget {
	return &replyTarget{peer: e.Message.To, pin: e.PeerFingerprint, check: e.Message.Check}
}

// The original --sent view counts all direct links. Search and --outgoing
// provide a reply ID, so a check question needs a matching check answer.
func (target *replyTarget) matchesSearch(e Entry) bool {
	q, r := target.check, e.Message.Check
	if q == nil || q.Verdict != "" {
		return r == nil
	}
	return e.Route == "local" && checkReplyMatches(q, r)
}

func checkReplyMatches(q, r *checkBinding) bool {
	return q != nil && q.Verdict == "" && r != nil && q.Pair == r.Pair &&
		(r.Verdict == "unverified" || q.Version == r.Version)
}

// Scan the inbox once per page. Only load full records for possible
// matches. No reply body or attachment enters the outgoing view.
func (p *Profile) linkReplies(ctx context.Context, targets map[string]*replyTarget, messages []View, search bool) error {
	if len(targets) == 0 {
		return nil
	}
	if search {
		for _, v := range messages {
			if v.ReplyTo == "" && !v.LocalCheck {
				targets[v.ID].reviewStamp = p.savedReviewStamp(v.ID)
			}
		}
	}
	ids, err := p.sentMailIDs("inbox")
	if err != nil {
		return err
	}
	var buf mailBuffer
	var reader verifiedMailReader
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !p.regularMessage("inbox", id) {
			continue
		}
		h, _, ok := buf.summary(p, "inbox", id)
		target := targets[h.Message.ReplyTo]
		if !ok || target == nil || !p.directPair(h, "inbox", id, target.peer, target.pin) {
			continue
		}
		row := h.mailRow("inbox")
		e, ok := reader.loadRow(p, row)
		if !ok || e.Digest != h.Digest || e.Message.ReplyTo != h.Message.ReplyTo || !p.directPair(e, "inbox", id, target.peer, target.pin) {
			continue
		}
		if search && !target.matchesSearch(e) {
			continue
		}
		target.count++
		// A later comment may also quote this question. Keep it as the
		// latest reply, without replacing the answer to the invitation.
		if target.reviewStamp != "" && e.Route == "local" && e.Replies && e.Message.Check == nil &&
			len(e.Message.Files) == 0 && p.savedReviewStamp(id) == reviewStamp(id, target.reviewStamp) {
			target.answer = id
		}
		if search && (target.count == 1 || row.compare(target.latest) > 0) {
			target.latest = row
		}
	}
	for i := range messages {
		v := &messages[i]
		target := targets[v.ID]
		v.LinkedReplyCount = &target.count
		v.LatestReplyID = target.latest.id
		v.ReviewQuestion, v.ReviewAnswerID = target.reviewStamp != "", target.answer
	}
	return nil
}

// A contact may have outlived our copy of the question. Keep their ordinary
// message intact, but never present an unresolved reference as a match.
func (p *Profile) directReference(e Entry) string {
	m := e.Message
	if m.ReplyTo == "" || m.ReplyTo == m.ID || strings.HasPrefix(m.Text, groupPrefix) {
		return ""
	}
	if m.From == p.self.Name && p.directParent("inbox", m.ReplyTo, m.To, e.PeerFingerprint) ||
		m.To == p.self.Name && e.State == "received" && p.directParent("sent", m.ReplyTo, m.From, e.PeerFingerprint) {
		return m.ReplyTo
	}
	return ""
}
