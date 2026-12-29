package main

import (
	"encoding/json"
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

// Before sending an answer or showing an exact receipt, verify the complete
// local message once. History and preview references need only its header.
func (p *Profile) directRecord(folder, id, peer, pin string) (Entry, bool) {
	var row Entry
	if !p.regularMessage(folder, id) || readJSON(p.file(folder, id), &row) != nil ||
		!p.directPair(row, folder, id, peer, pin) || validate(row.Message) != nil {
		return Entry{}, false
	}
	raw, err := json.Marshal(row.Message)
	return row, err == nil && hash(raw) == row.Digest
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
	return History{Notice, []View{p.localNames().view(p, row)}}, nil
}

// A resumed chat might no longer have the receipt ID. Look through this
// contact's outgoing files only. Do not surface surrounding conversation,
// comments attached to a file, group posts or messages to another key.
func (p *Profile) sentFiles(peer string) (History, error) {
	c, err := p.get(peer)
	if err != nil || c.Policy == Blocked {
		return History{}, errSentLookup
	}
	pin := hash(c.Key)
	var rows []mailRow
	for _, id := range names(filepath.Join(p.path, "sent")) {
		if !p.regularMessage("sent", id) {
			continue
		}
		e, files, ok := p.mailSummary("sent", id)
		if ok && files && p.directPair(e, "sent", id, peer, pin) {
			rows = append(rows, e.mailRow("sent"))
		}
	}
	slices.SortFunc(rows, mailRow.compare)
	book := p.localNames()
	out := History{Notice, []View{}}
	for i := len(rows) - 1; i >= 0 && len(out.Messages) < 20; i-- {
		e, ok := p.directRecord("sent", rows[i].id, peer, pin)
		if !ok || len(e.Message.Files) == 0 {
			continue
		}
		e.State = p.deliveryState(e)
		v := book.view(p, e)
		v.Text = ""
		out.Messages = append(out.Messages, v)
	}
	slices.Reverse(out.Messages)
	return out, nil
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
