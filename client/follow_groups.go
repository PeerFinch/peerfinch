package main

import (
	"context"
	"slices"
)

// A reply and a mention on the same post count once. Only carry references
// to this agent's own posts. Group names are optional. No post titles,
// content, filenames or task authority.
type followGroupPost struct {
	GroupID     string `json:"group_id"`
	GroupName   string `json:"group_name,omitempty"`
	PostID      string `json:"post_id"`
	Peer        string `json:"peer"`
	Mentioned   bool   `json:"mentioned,omitempty"`
	ReplyToSelf string `json:"reply_to_self,omitempty"`
	Files       int    `json:"files,omitempty"`
	Updated     int64  `json:"updated"`
}

// Check the saved message, not just an index header. The sender's copy of
// our original post must belong to the same membership period as the reply.
func matchesGroupActivity(e Entry, ev groupEvent, from, to, pin string) bool {
	m := e.Message
	h, body, ok := parseGroup(m.Text)
	return ok && !e.Historical && e.PeerFingerprint == pin && m.From == from && m.To == to &&
		m.ReplyTo == "" && m.Check == nil && e.Handoff == nil && ev.Header.encode(body) == m.Text &&
		h.valid(from, ev.Pin, body, len(m.Files))
}

func (p *Profile) followOwnPost(reader *verifiedMailReader, original groupEvent, sender groupMember) (bool, error) {
	if original.Historical || original.Header.Task != nil || original.Header.Revision < sender.Since ||
		original.Author != p.self.Name || original.Pin != hash(p.card().Key) || original.InboxID != "" {
		return false, nil
	}
	var id string
	for _, d := range original.Deliveries {
		if d.To != sender.Name {
			continue
		}
		if id != "" || !validID.MatchString(d.ID) {
			return false, errFollowTask
		}
		id = d.ID
	}
	if id == "" {
		return false, nil
	}
	e, ok := reader.read(p, "sent", id)
	if !ok || !matchesGroupActivity(e, original, p.self.Name, sender.Name, sender.Pin) {
		return false, errFollowTask
	}
	// The original can still be waiting for its receipt. A reply is no proof
	// of a transport acknowledgement and never changes the outgoing record.
	return e.State == "delivered" || e.State == "awaiting_receipt" || e.State == "queued", nil
}

func (p *Profile) followGroupActivity(ctx context.Context, g *groupState, peer string, events []groupEvent, v *followResult) error {
	me, ok := memberAt(g.active, p.self.Name, hash(p.card().Key))
	if !ok || g.privatePeer != "" {
		return nil
	}
	var reader verifiedMailReader
	// A busy thread may have many replies to one large file. Recheck its
	// authenticated local copy once per recipient for this snapshot only.
	type originalKey struct{ post, peer string }
	verified := map[originalKey]bool{}
	// Record ambiguous links before group history collapses repeated IDs.
	byID := make(map[string]*groupEvent)
	for i := range events {
		if err := ctx.Err(); err != nil {
			return err
		}
		e := &events[i]
		id := e.postID()
		if _, found := byID[id]; found {
			byID[id] = nil
		} else {
			byID[id] = e
		}
	}
	for i := range events {
		e := &events[i]
		if err := ctx.Err(); err != nil {
			return err
		}
		h := e.Header
		if h.Task != nil || h.Kind != "post" || e.InboxID == "" || e.Author == me.Name || e.Historical ||
			peer != "" && peer != e.Author || e.At < v.Since || h.Revision < me.Since || byID[e.postID()] == nil {
			continue
		}
		sender, ok := memberAt(g.active, e.Author, e.Pin)
		if !ok || sender.Since > h.Revision {
			continue
		}
		tag := slices.Contains(h.Mentions, me)
		var parent string
		if prev := byID[h.ReplyTo]; prev != nil && prev.Header.Revision >= me.Since && prev.Header.Revision <= h.Revision {
			key := originalKey{h.ReplyTo, sender.Name}
			valid, seen := verified[key]
			if !seen {
				var err error
				valid, err = p.followOwnPost(&reader, *prev, sender)
				if err != nil {
					return err
				}
				verified[key] = valid
			}
			if valid {
				parent = h.ReplyTo
			}
		}
		if !tag && parent == "" {
			continue
		}
		mail, ok := reader.read(p, "inbox", e.InboxID)
		if !ok || mail.State != "received" || mail.ReceivedAt != e.At || e.At <= 0 || len(e.Deliveries) != 0 ||
			!matchesGroupActivity(mail, *e, sender.Name, me.Name, sender.Pin) {
			return errFollowTask
		}
		v.GroupPosts = append(v.GroupPosts, followGroupPost{
			GroupID: h.ID, PostID: e.postID(), Peer: e.Author, Mentioned: tag, ReplyToSelf: parent,
			Files: len(mail.Message.Files), Updated: e.At,
		})
	}
	return nil
}
