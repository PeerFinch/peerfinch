package main

import (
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
	if !p.regularMessage(folder, id) {
		return false
	}
	row, ok := p.mailHeader(folder, id)
	return ok && p.directPair(row, folder, id, peer, pin)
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
	return History{Source: Notice, Messages: []View{p.localNames().view(p, row)}}, nil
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

// Use the same private, pinned delivery records for both views. A file
// transfer may itself be a reply. An initiated conversation never is.
func (p *Profile) sentPage(peer, before string, filesOnly bool) (History, error) {
	const pageSize = 20
	c, err := p.get(peer)
	if err != nil || c.Policy == Blocked {
		return History{}, errSentLookup
	}
	pin := hash(c.Key)
	match := func(e Entry, files bool) bool {
		if filesOnly {
			return files
		}
		// A missing parent does not turn our own reply into a new question.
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
	for _, id := range ids {
		if !p.regularMessage("sent", id) {
			continue
		}
		e, files, ok := p.mailSummary("sent", id)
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
	for i := len(rows) - 1; i >= 0; i-- {
		e, ok := p.directRecord("sent", rows[i].id, peer, pin)
		if !ok || e.mailRow("sent") != rows[i] || !match(e, len(e.Message.Files) > 0) {
			continue
		}
		// Offer a cursor only if another verified record actually exists.
		if len(out.Messages) == pageSize {
			out.NextBefore = out.Messages[pageSize-1].ID
			break
		}
		e.State = p.deliveryState(e)
		v := book.view(p, e)
		if filesOnly {
			v.Text = ""
		}
		out.Messages = append(out.Messages, v)
	}
	slices.Reverse(out.Messages)
	if !filesOnly {
		out.Source += " linked_reply_count counts verified replies saved here. Zero does not rule out a plain reply, especially without direct_replies support."
		if err := p.countLinkedReplies(peer, pin, out.Messages); err != nil {
			return History{}, err
		}
	}
	// A long scan must not return a contact that was replaced or blocked.
	if current, err := p.get(peer); err != nil || current.Policy == Blocked || hash(current.Key) != pin {
		return History{}, errSentLookup
	}
	return out, nil
}

// Each parent on the page has already passed directRecord for this pair.
// Scan the inbox once. Only load full records for possible matches and
// never include the answer or its attachments in this outgoing view.
func (p *Profile) countLinkedReplies(peer, pin string, messages []View) error {
	if len(messages) == 0 {
		return nil
	}
	ids, err := p.sentMailIDs("inbox")
	if err != nil {
		return err
	}
	counts := make(map[string]*int, len(messages))
	for i := range messages {
		messages[i].LinkedReplyCount = new(int)
		counts[messages[i].ID] = messages[i].LinkedReplyCount
	}
	for _, id := range ids {
		if !p.regularMessage("inbox", id) {
			continue
		}
		h, ok := p.mailHeader("inbox", id)
		if !ok || counts[h.Message.ReplyTo] == nil || !p.directPair(h, "inbox", id, peer, pin) {
			continue
		}
		e, ok := p.directRecord("inbox", id, peer, pin)
		if ok && e.Message.ReplyTo == h.Message.ReplyTo {
			(*counts[e.Message.ReplyTo])++
		}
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
