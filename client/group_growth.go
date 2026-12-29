package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

// Only the owner can advance these floors. A missing floor (including on
// an old client's snapshot) never implicitly extends an earlier permission.
func (h groupHeader) taskFloor() int {
	if h.TaskSince > 0 {
		return h.TaskSince
	}
	return h.Revision
}
func (h groupHeader) historyFloor() int {
	if h.HistorySince > 0 {
		return h.HistorySince
	}
	return h.Revision
}

// Additions append members without changing the order, key or epoch of
// existing members. Reconstruct the exact audience even if an intermediate
// snapshot did not arrive. A removed/replaced member breaks the hash.
func (h groupHeader) matchesAt(rev int, roster string) bool {
	if rev < h.historyFloor() || rev > h.Revision || h.Kind != "roster" {
		return false
	}
	var then []groupMember
	for _, m := range h.Members {
		if m.Since <= rev {
			then = append(then, m)
		}
	}
	return taskMembersHash(then) == roster
}
func (g *groupState) matchesTaskMembers(rev int, roster string) bool {
	h := g.latest.Header
	if rev == h.Revision {
		return taskRoster(g) == roster
	}
	return slices.Equal(g.active, h.Members) && h.matchesAt(rev, roster)
}

func (g *groupState) taskReplySpan(root, reply groupHeader, author string) bool {
	if reply.Revision == root.Revision {
		return reply.Task.Op != "assist" && root.Task.Roster == reply.Task.Roster
	}
	if reply.Revision < root.Revision {
		return false
	}
	for _, snapshot := range g.snapshots {
		h := snapshot.Header
		// A rename or explicit reissue ends a live task, even though the
		// owner can still authorize reading the finished record.
		if root.Revision < h.taskFloor() && reply.Revision >= h.taskFloor() {
			continue
		}
		if !h.matchesAt(root.Revision, root.Task.Roster) || !h.matchesAt(reply.Revision, reply.Task.Roster) {
			continue
		}
		for _, m := range h.Members {
			if m.Name == author && m.Since <= reply.Revision && (m.Since > root.Revision) == (reply.Task.Op == "assist") {
				return true
			}
		}
	}
	return false
}

func (g *groupState) historyVisible(e groupEvent, self, pin string) bool {
	if e.Header.Task == nil || e.InboxID == "" {
		return false
	}
	rev := e.Header.Revision
	for _, s := range g.snapshots {
		h := s.Header
		if !h.matchesAt(rev, e.Header.Task.Roster) {
			continue
		}
		me, ok := memberAt(h.Members, self, pin)
		if !ok || me.Since <= rev || !g.eligible(me, e.At) {
			continue
		}
		author, ok := memberAt(h.Members, e.Author, e.Pin)
		if !ok || author.Since > rev || !g.eligible(author, e.At) {
			continue
		}
		return !slices.ContainsFunc(e.Header.Mentions, func(m groupMember) bool { return !slices.Contains(h.Members, m) })
	}
	return false
}

func (g *groupState) historyTarget(rev int, roster string, self, peer groupTarget) (groupMember, bool) {
	if g.status != "active" || !g.matchesTaskMembers(rev, roster) {
		return groupMember{}, false
	}
	author, ok := memberAt(g.active, self.Name, self.Pin)
	if !ok || author.Since > rev {
		return groupMember{}, false
	}
	m, ok := memberAt(g.active, peer.Name, peer.Pin)
	return m, ok && m.Since > rev
}

// Every author sends only their own task posts through the ordinary pinned
// contact channel. No delegation, third-party forwarding or file replay.
// Keep this work outside the inbound transfer mutex and durable across restarts.
func (p *Profile) historyWorkDir() string { return filepath.Join(p.path, "groups", ".history") }
func (p *Profile) scheduleTaskHistory(e groupEvent) error {
	h := e.Header
	switch {
	case h.Kind == "roster":
		if h.HistorySince == 0 || !slices.ContainsFunc(h.Members, func(m groupMember) bool { return m.Since > h.HistorySince }) {
			return nil
		}
	case h.Kind == "post" && h.Task != nil && e.InboxID == "":
		// A roster can arrive while we commit a post under the old revision.
		g, err := p.loadGroup(h.ID)
		if err != nil || g == nil || g.latest.Header.Revision <= h.Revision {
			return nil
		}
	default:
		return nil
	}
	dir := p.historyWorkDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return writeJSON(filepath.Join(dir, e.postID()+"-"+strconv.Itoa(h.Revision)+".json"), h.ID)
}
func (p *Profile) processTaskHistory() {
	dir := p.historyWorkDir()
	jobs := names(dir)
	if len(jobs) == 0 {
		return
	}
	lock, err := p.profileLock(".history.lock")
	if err != nil {
		return
	}
	defer lock.Close()
	done := map[string]bool{}
	for _, job := range jobs {
		path := filepath.Join(dir, job+".json")
		var id string
		if readJSON(path, &id) != nil || !validID.MatchString(id) {
			continue
		}
		if _, ok := done[id]; !ok {
			done[id] = p.queueTaskHistory(id)
		}
		if done[id] {
			_ = os.Remove(path)
		}
	}
}

// A receipt for a historical copy never changes the original post's delivery
// state. Its identity binds one post and one recipient membership period.
func (p *Profile) historyReceipt(e groupEvent, m groupMember) string {
	return filepath.Join(p.groupDir(e.Header.ID), "history", e.postID()+"-"+m.Pin+"-"+strconv.Itoa(m.Since)+".json")
}

// An unpublished draft or a post still waiting for its first approved
// delivery must not reach a new member via the automatic history path.
func wasDelivered(msg GroupMessage) bool {
	return slices.ContainsFunc(msg.Deliveries, func(d GroupDelivery) bool { return d.State == "delivered" })
}
func (p *Profile) queueTaskHistory(id string) bool {
	g, err := p.loadGroup(id)
	if err != nil {
		return false
	}
	if g == nil || g.status != "active" || g.latest.Header.HistorySince == 0 {
		return true
	}
	// Bound each offline member's backlog to keep room for other members
	// and for live posts. A pending job survives a full outbox or restart.
	pending := map[string]int{}
	outbox := names(filepath.Join(p.path, "outbox"))
	if len(outbox) >= outboxLimit/2 {
		return false
	}
	for _, id := range outbox {
		var q queuedGroupPost
		if readJSON(p.file("outbox", id), &q) == nil && q.Historical {
			pending[q.Peer]++
		}
	}
	posts, err := p.groupPosts(g)
	if err != nil {
		return false
	}
	self := groupTarget{p.self.Name, hash(p.card().Key)}
	done := true
	space := outboxLimit/2 - len(outbox)
	// Even if most newcomers are offline, leave a slot for every peer.
	perPeer := min(8, (outboxLimit/2)/len(g.active))
	book := p.localNames()
	for _, e := range posts {
		h := e.Header
		if h.Task == nil || e.InboxID != "" || e.Author != self.Name || e.Pin != self.Pin || h.Revision >= g.latest.Header.Revision {
			continue
		}
		for _, m := range g.active {
			target := groupTarget{m.Name, m.Pin}
			if _, ok := g.historyTarget(h.Revision, h.Task.Roster, self, target); !ok {
				continue
			}
			receipt := p.historyReceipt(e, m)
			if _, err := os.Stat(receipt); !os.IsNotExist(err) {
				if err != nil {
					done = false
				}
				continue
			}
			if space == 0 {
				return false
			}
			if pending[m.Name] >= perPeer {
				done = false
				continue
			}
			contact, err := p.get(m.Name)
			if err != nil {
				done = false
				continue
			}
			if contact.Policy == Blocked || hash(contact.Key) != m.Pin {
				continue
			}
			msg, err := p.groupMessage(e, g, book)
			if err != nil {
				done = false
				continue
			}
			if msg.Unpublished || !h.valid(e.Author, e.Pin, msg.Text, len(msg.Files)) {
				continue
			}
			if !wasDelivered(msg) {
				done = false
				continue
			}
			if os.MkdirAll(filepath.Dir(receipt), 0700) != nil {
				return false
			}
			past := h
			past.Kind = "past"
			// The receiver retries this durable job on its next pass.
			unlock, err := p.tryLockOutbox()
			if err != nil {
				return false
			}
			copy, err := p.queueFromLocked(m.Name, m.Pin, past.encode(msg.Text), "", func(string) ([]Attachment, error) { return nil, nil }, e.At)
			unlock()
			if err != nil {
				done = false
				continue
			}
			if writeJSON(receipt, copy.Message.ID) != nil {
				_ = p.cancel(copy.Message.ID)
				return false
			}
			pending[m.Name]++
			space--
		}
	}
	return done
}

func (p *Profile) historyOffer(e Entry, h groupHeader, body string) bool {
	self := groupTarget{p.self.Name, hash(p.card().Key)}
	if e.Message.From != self.Name || !h.valid(self.Name, self.Pin, body, len(e.Message.Files)) || p.isCancelled(e.Message.ID) {
		return false
	}
	g, err := p.loadGroup(h.ID)
	if err != nil || g == nil {
		return false
	}
	target, ok := g.historyTarget(h.Revision, h.Task.Roster, self, groupTarget{e.Message.To, e.PeerFingerprint})
	if !ok {
		_ = p.cancel(e.Message.ID)
		return false
	}
	h.Kind = "post"
	original := groupEvent{Header: h, Author: self.Name, Pin: self.Pin}
	var sent string
	if readJSON(p.historyReceipt(original, target), &sent) != nil || sent != e.Message.ID {
		return false
	}
	var indexed groupEvent
	if readJSON(original.path(p), &indexed) != nil || indexed.InboxID != "" || indexed.Author != self.Name || indexed.Pin != self.Pin || indexed.Header.encode("") != h.encode("") {
		return false
	}
	msg, err := p.groupMessage(indexed, g, p.localNames())
	return err == nil && wasDelivered(msg) && msg.Text == body && indexed.At == e.Message.Created
}
