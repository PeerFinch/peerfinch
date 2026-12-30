package main

import (
	"context"
	"strings"
)

// Only keep references. The sender filter and since apply to displayed
// activity, never to the roster evidence needed to authorize that activity.
type followMemberships struct {
	byGroup map[string][]followMembership
	inbox   []string
	// Filled only for an explicit request, after checking the current roster.
	names map[string]string
}

type followMembership struct {
	id, kind, digest string
	revision         int
	sender           groupMember
}

// A membership change can already be in the inbox while its index is
// missing. All management messages have an empty body and no attachments.
func (changes *followMemberships) observe(e Entry, self string, files bool) {
	m := e.Message
	if files || e.Historical || e.State != "received" || m.To != self || !strings.HasSuffix(m.Text, "\n") {
		return
	}
	h, body, ok := parseGroup(m.Text)
	if !ok || (h.Kind != "roster" && h.Kind != "close" && h.Kind != "leave") || !h.valid(m.From, e.PeerFingerprint, body, 0) {
		return
	}
	if changes.byGroup == nil {
		changes.byGroup = make(map[string][]followMembership)
	}
	changes.byGroup[h.ID] = append(changes.byGroup[h.ID], followMembership{
		id: m.ID, kind: h.Kind, digest: e.Digest, revision: h.Revision,
		sender: groupMember{m.From, e.PeerFingerprint, h.Since},
	})
}

// Compare against the already loaded snapshot. Only a newer owner update
// or a departure in the current membership period warrants an exact read.
// No repair, contact lookup or extra inbox scan takes place here.
func (changes *followMemberships) pending(p *Profile, g *groupState) bool {
	if changes == nil || g.privatePeer != "" {
		return false
	}
	h := g.latest.Header
	for _, c := range changes.byGroup[h.ID] {
		if c.kind == "leave" {
			member, ok := memberAt(g.active, c.sender.Name, c.sender.Pin)
			if !ok || member != c.sender || member == h.Members[0] {
				continue
			}
		} else if c.sender.Pin != g.latest.Pin || c.sender.Name != g.latest.Author ||
			c.revision < h.Revision || c.revision == h.Revision && c.kind != "close" {
			continue
		}
		e, ok := p.verifiedMail("inbox", c.id)
		if ok && e.State == "received" && e.Message.To == p.self.Name && e.Digest == c.digest &&
			!e.Historical && e.PeerFingerprint == c.sender.Pin {
			return true
		}
	}
	return false
}

// A control receipt can arrive after the first inbox listing but before a
// different connection indexes its post. Recheck once per query, never per
// group. Both lists are in ReadDir order. Only new IDs need a header read.
func (changes *followMemberships) refresh(ctx context.Context, p *Profile) error {
	ids, err := p.sentMailIDs("inbox")
	if err != nil {
		return err
	}
	old := changes.inbox
	var buf mailBuffer
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(old) > 0 && old[0] == id {
			old = old[1:]
			continue
		}
		if !validID.MatchString(id) {
			continue
		}
		// Scanned receipt IDs are immutable and fixed-width. A gap means this
		// snapshot lost evidence and cannot be returned even as a partial page.
		if len(old) > 0 && old[0] < id || !p.regularMessage("inbox", id) {
			return errFollowData
		}
		header, files, ok := buf.summary(p, "inbox", id)
		if !ok {
			return errFollowData
		}
		changes.observe(header, p.self.Name, files)
	}
	if len(old) > 0 {
		return errFollowData
	}
	return nil
}
