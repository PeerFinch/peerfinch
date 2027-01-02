package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// A group has no shared mailbox, bearer credential or forwarding bot.
// The existing authenticated pair channel binds every event to its author.
// Only the creator's pinned key can issue snapshots in this namespace.
// Keep the envelope compatible with existing clients and relay receipts.
const groupPrefix = "PeerFinch Group v1 "
const maxGroupMembers = 16

type groupMember struct {
	Name  string `json:"name"`
	Pin   string `json:"pin"`
	Since int    `json:"since"`
}
type groupHeader struct {
	Task     *groupTaskMeta `json:"task,omitempty"`
	ID       string         `json:"group_id"`
	Revision int            `json:"revision"`
	Kind     string         `json:"kind"`
	Nonce    string         `json:"nonce"`
	// Only the owner sends the full public roster. No alias books on the wire.
	Name     string        `json:"name,omitempty"`
	Members  []groupMember `json:"members,omitempty"`
	Since    int           `json:"since,omitempty"`
	ReplyTo  string        `json:"reply_to,omitempty"`
	Title    string        `json:"title,omitempty"`
	Parents  []string      `json:"parents,omitempty"`
	Mentions []groupMember `json:"mentions,omitempty"`
	// Only an authenticated roster can extend the read or work scope of
	// an earlier task. Older snapshots without these fields stand alone.
	TaskSince    int `json:"task_since,omitempty"`
	HistorySince int `json:"history_since,omitempty"`
}

func groupID(pin, nonce string) string {
	return hash([]byte("peerfinch/group/" + pin + "/" + nonce))[:32]
}
func (h groupHeader) postID(pin string) string {
	return hash([]byte("peerfinch/post/" + h.ID + "/" + pin + "/" + h.Nonce))[:32]
}
func groupLabel(s string) bool {
	n, err := cleanAlias(s)
	return err == nil && n == s && !validID.MatchString(strings.ToLower(s))
}
func (h groupHeader) encode(text string) string {
	data, _ := json.Marshal(h)
	return groupPrefix + string(data) + "\n" + text
}
func parseGroup(text string) (groupHeader, string, bool) {
	var h groupHeader
	if !strings.HasPrefix(text, groupPrefix) || len(text) > MaxText {
		return h, "", false
	}
	header, body, ok := strings.Cut(strings.TrimPrefix(text, groupPrefix), "\n")
	if !ok || json.Unmarshal([]byte(header), &h) != nil || !validID.MatchString(h.ID) ||
		!validID.MatchString(h.Nonce) || h.Revision < 1 || h.Revision > 1<<30 || h.encode(body) != text {
		return h, "", false
	}
	return h, body, true
}
func memberAt(list []groupMember, name, pin string) (groupMember, bool) {
	for _, m := range list {
		if m.Name == name && m.Pin == pin {
			return m, true
		}
	}
	return groupMember{}, false
}
func (h groupHeader) valid(from, pin, body string, files int) bool {
	if !validHash.MatchString(pin) || !handle.MatchString(from) {
		return false
	}
	if h.Kind == privateKind {
		return h.validPrivate(from, body, files)
	}
	if h.Kind == "past" {
		if h.Task == nil {
			return false
		}
		h.Kind = "post"
	}
	if h.TaskSince != 0 || h.HistorySince != 0 {
		if h.Kind != "roster" || h.HistorySince < 1 || h.HistorySince >= h.Revision ||
			h.TaskSince != 0 && (h.TaskSince < h.HistorySince || h.TaskSince >= h.Revision) {
			return false
		}
	}
	if h.Task != nil && !h.validTask(from, body, files) {
		return false
	}
	if h.Kind == "post" {
		if len(h.Mentions) >= maxGroupMembers || !validGroupMembers(h.Mentions, h.Revision) {
			return false
		}
		for _, m := range h.Mentions {
			if m.Name == from || m.Pin == pin {
				return false
			}
		}
		if h.Since != 0 || h.Name != "" || len(h.Members) != 0 || strings.TrimSpace(body) == "" && files == 0 ||
			h.ReplyTo != "" && !validID.MatchString(h.ReplyTo) || h.ReplyTo == h.postID(pin) {
			return false
		}
		if h.Title == "" {
			return len(h.Parents) == 0
		}
		if !groupLabel(h.Title) || strings.TrimSpace(body) == "" || len(h.Parents) > maxGroupMembers {
			return false
		}
		for i, id := range h.Parents {
			if !validID.MatchString(id) || id == h.postID(pin) || slices.Contains(h.Parents[:i], id) {
				return false
			}
		}
		return true
	}
	if body != "" || files != 0 || h.ReplyTo != "" || h.Title != "" || len(h.Parents) > 0 || len(h.Mentions) > 0 {
		return false
	}
	if h.Kind == "leave" {
		return h.Since > 0 && h.Since <= h.Revision && h.Name == "" && len(h.Members) == 0
	}
	if (h.Kind != "roster" && h.Kind != "close") || h.Since != 0 || !groupLabel(h.Name) || h.ID != groupID(pin, h.Nonce) ||
		len(h.Members) < 1 || len(h.Members) > maxGroupMembers || h.Members[0] != (groupMember{from, pin, 1}) {
		return false
	}
	return validGroupMembers(h.Members, h.Revision)
}

func validGroupMembers(members []groupMember, revision int) bool {
	for i, m := range members {
		if !handle.MatchString(m.Name) || !validHash.MatchString(m.Pin) || m.Since < 1 || m.Since > revision {
			return false
		}
		for _, prev := range members[:i] {
			if m.Name == prev.Name || m.Pin == prev.Pin {
				return false
			}
		}
	}
	return true
}

// An immutable local index points at the original received message or the
// sender's per-recipient receipts. Post bodies and attachment bytes stay in the original entries.
// Headers do include metadata such as draft titles, role labels and mentions.
type groupEvent struct {
	// This local marker belongs only to the assigning chat. It is never
	// part of a groupHeader, a transport Message or a recipient's index.
	Assignment *privateAssignmentOrigin `json:"assignment_origin,omitempty"`
	// Local retry identity only. It never enters the shared message header.
	RetryOf    string          `json:"retry_of,omitempty"`
	OriginalAt int64           `json:"original_at,omitempty"`
	Historical bool            `json:"historical,omitempty"`
	Header     groupHeader     `json:"header"`
	Author     string          `json:"author"`
	Pin        string          `json:"pin"`
	At         int64           `json:"at"`
	InboxID    string          `json:"inbox_id,omitempty"`
	Deliveries []GroupDelivery `json:"deliveries,omitempty"`
}

func (e groupEvent) postID() string          { return e.Header.postID(e.Pin) }
func (p *Profile) groupDir(id string) string { return filepath.Join(p.path, "groups", id) }
func (e groupEvent) path(p *Profile) string {
	dir := p.groupDir(e.Header.ID)
	if e.Header.Kind == privateKind {
		dir = p.privateDir(e.Header.ID)
	}
	if e.Header.taskPostKind() {
		dir = filepath.Join(dir, "posts")
	}
	if e.InboxID != "" {
		return filepath.Join(dir, "in-"+e.InboxID+".json")
	}
	if e.Header.taskPostKind() {
		return filepath.Join(dir, "out-"+e.postID()+".json")
	}
	return filepath.Join(dir, "local-"+e.Header.Kind+"-"+e.postID()+"-"+strconv.Itoa(e.Header.Revision)+".json")
}
func (p *Profile) indexGroup(e groupEvent) error {
	path := e.path(p)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err := writeJSON(path, e); err != nil {
		return err
	}
	if e.Header.Kind == privateKind {
		// Private posts have no membership updates or history fan-out.
		return nil
	}
	p.revokeGroupCopies(e)
	return p.scheduleTaskHistory(e)
}

func (h groupHeader) affectsDraft() bool {
	// Replies (including nested comments) contribute to a draft
	// discussion. A task decision can confirm or replace the source of
	// a first draft. Keep their indexing inside the same final check.
	return h.Kind == "roster" || h.Kind == "leave" || h.Kind == "close" ||
		h.Kind == "post" && (h.Title != "" || h.ReplyTo != "" || h.Task != nil) || h.Kind == "past"
}

// A separate writer can inspect the local index while this receiver saves
// a draft or roster. Reserve both before the inbox write. An index timeout
// leaves no unindexed receipt, and backoff never blocks ordinary mail.
func (p *Profile) lockIncoming(h groupHeader) (func(), error) {
	if !h.affectsDraft() {
		p.mu.Lock()
		return p.mu.Unlock, nil
	}
	return waitWriteLock(context.Background(), func() (func(), error) {
		if !p.mu.TryLock() {
			return nil, errBusy
		}
		index, err := p.tryLockDraftIndex()
		if err != nil {
			p.mu.Unlock()
			return nil, err
		}
		return func() {
			index()
			p.mu.Unlock()
		}, nil
	})
}

// An offer retry can repair an interrupted index after authenticated storage.
func (p *Profile) indexIncoming(e Entry) error {
	h, body, ok := parseGroup(e.Message.Text)
	if !ok {
		return nil
	}
	if h.affectsDraft() {
		release, err := p.lockDraftIndex(context.Background())
		if err != nil {
			return err
		}
		defer release()
	}
	return p.indexReceivedGroup(e, h, body)
}

// The caller has stored this exact entry and holds any required index lock.
func (p *Profile) indexReceivedGroup(e Entry, h groupHeader, body string) error {
	m := e.Message
	if m.To != p.self.Name || e.State != "received" || !validID.MatchString(m.ID) || !h.valid(m.From, e.PeerFingerprint, body, len(m.Files)) {
		return nil
	}
	if h.Kind == privateKind {
		if _, err := p.privateEnvelope(h, m.From, e.PeerFingerprint); err != nil ||
			h.Task.Op == "assign" && h.Task.Assignments[p.self.Name] != "assignee" {
			return nil
		}
	}
	past := h.Kind == "past"
	if past {
		h.Kind = "post"
	}
	ev := groupEvent{Header: h, Author: m.From, Pin: e.PeerFingerprint, At: e.ReceivedAt, InboxID: m.ID, Historical: past}
	if past && m.Created > 0 {
		ev.OriginalAt = min(m.Created, e.ReceivedAt)
	}
	return p.indexGroup(ev)
}

type groupState struct {
	// Set only on a private copy for a read-only task summary.
	taskProjection func(groupEvent) (GroupMessage, error)
	privatePeer    string
	latest         groupEvent
	snapshots      map[int]groupEvent
	departures     []groupEvent
	active         []groupMember
	status         string
}

var errGroupState = errors.New("cannot verify group membership. Check the group ID and wait for the owner's update")

func readGroupEvents(dir, id string, posts bool) ([]groupEvent, error) {
	if posts {
		dir = filepath.Join(dir, "posts")
	}
	files, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, errGroupState
	}
	var events []groupEvent
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		var e groupEvent
		if !file.Type().IsRegular() || readJSON(filepath.Join(dir, file.Name()), &e) != nil || e.Header.ID != id ||
			e.Header.taskPostKind() != posts || !validHash.MatchString(e.Pin) || !handle.MatchString(e.Author) ||
			e.InboxID != "" && !validID.MatchString(e.InboxID) {
			return nil, errGroupState
		}
		events = append(events, e)
	}
	return events, nil
}
func (p *Profile) loadGroup(id string) (*groupState, error) {
	if !validID.MatchString(id) {
		return nil, errGroupState
	}
	events, err := readGroupEvents(p.groupDir(id), id, false)
	if err != nil {
		return nil, err
	}
	g := &groupState{snapshots: map[int]groupEvent{}}
	for _, e := range events {
		h := e.Header
		if !validID.MatchString(h.Nonce) || h.Revision < 1 || !h.valid(e.Author, e.Pin, "", 0) {
			return nil, errGroupState
		}
		if h.Kind == "leave" {
			g.departures = append(g.departures, e)
			continue
		}
		if old, found := g.snapshots[h.Revision]; found {
			if old.Header.encode("") != h.encode("") {
				return nil, errGroupState
			}
			if old.At <= e.At {
				continue
			}
		}
		g.snapshots[h.Revision] = e
		if h.Revision >= g.latest.Header.Revision {
			g.latest = e
		}
	}
	if g.latest.Header.Revision == 0 {
		return nil, nil
	}
	selfPin := hash(p.card().Key)
	g.status = "removed"
	for _, m := range g.latest.Header.Members {
		me := m.Name == p.self.Name && m.Pin == selfPin
		if g.left(m, 0) {
			if me {
				g.status = "left"
			}
			continue
		}
		if me {
			g.status = "active"
		}
		g.active = append(g.active, m)
	}
	if g.latest.Header.Kind == "close" {
		g.status = "closed"
	}
	return g, nil
}
func (g *groupState) left(m groupMember, at int64) bool {
	if m == g.latest.Header.Members[0] {
		return false
	}
	for _, e := range g.departures {
		if e.Author == m.Name && e.Pin == m.Pin && e.Header.Since == m.Since && (at == 0 || e.At < at) {
			return true
		}
	}
	return false
}

// The membership epoch prevents a re-invite from reviving a previously
// queued delivery. Only prior messages already on this device remain visible.
func (g *groupState) eligible(m groupMember, at int64) bool {
	if g.left(m, at) {
		return false
	}
	for rev, s := range g.snapshots {
		if rev < m.Since || s.At >= at {
			continue
		}
		if !slices.Contains(s.Header.Members, m) || s.Header.Kind == "close" {
			return false
		}
	}
	return true
}
func (g *groupState) visible(e groupEvent, self, pin string) bool {
	if (g.privatePeer != "") != (e.Header.Kind == privateKind) {
		return false
	}
	if g.privatePeer != "" && (e.Historical || !g.matchesPrivate(e.Header)) {
		return false
	}
	if e.Historical {
		return g.historyVisible(e, self, pin)
	}
	snapshot, ok := g.snapshots[e.Header.Revision]
	// The author and recipient may have received different sets of
	// management packets. The next authenticated snapshot can fill a gap
	// only when both membership periods already covered this post.
	if !ok {
		for rev, candidate := range g.snapshots {
			if rev > e.Header.Revision && (!ok || rev < snapshot.Header.Revision) {
				snapshot, ok = candidate, true
			}
		}
	}
	if !ok || snapshot.Header.Kind != "roster" {
		return false
	}
	// The label refers to the original roster, even if that member later
	// leaves. A new holder of the same handle must not inherit an old tag.
	for _, m := range e.Header.Mentions {
		if !slices.Contains(snapshot.Header.Members, m) {
			return false
		}
	}
	sender, ok := memberAt(snapshot.Header.Members, e.Author, e.Pin)
	if !ok || sender.Since > e.Header.Revision || !g.eligible(sender, e.At) {
		return false
	}
	me, ok := memberAt(snapshot.Header.Members, self, pin)
	return ok && me.Since <= e.Header.Revision && g.eligible(me, e.At)
}

// Only the local outbox needs this index. Its embedded Pending remains
// readable by the existing connector, and the signed message never changes.
type queuedGroupPost struct {
	Historical bool `json:"task_history,omitempty"`
	Pending
	GroupID    string `json:"group_id"`
	Revision   int    `json:"group_revision"`
	Pin        string `json:"group_peer_pin"`
	TaskRoster string `json:"task_roster,omitempty"`
}

func outboxRecord(q Pending, text, pin string) any {
	h, _, ok := parseGroup(text)
	if !ok || (h.Kind != "post" && h.Kind != "past") {
		return q
	}
	record := queuedGroupPost{Historical: h.Kind == "past", Pending: q, GroupID: h.ID, Revision: h.Revision, Pin: pin}
	if h.Task != nil {
		record.TaskRoster = h.Task.Roster
	}
	return record
}

// Require the same membership epoch for BOTH ends. Leaving and rejoining
// under the same pinned key cannot authorize an old undelivered copy.
func (g *groupState) allowsPost(rev int, self, peer groupTarget) bool {
	old := g.snapshots[rev].Header
	if g.status != "active" || old.Kind != "roster" {
		return false
	}
	for _, who := range []groupTarget{self, peer} {
		m, ok := memberAt(old.Members, who.Name, who.Pin)
		if !ok || !slices.Contains(g.active, m) {
			return false
		}
	}
	return true
}

// Offline contacts and messages awaiting approval may never reach offer().
// Inspect at most the bounded outbox, loading only the affected group's
// roster, never its chat history or another group's attachments. Called
// after indexing, including from the receiver which already holds p.mu.
func (p *Profile) revokeGroupCopies(event groupEvent) {
	h := event.Header
	var ids []string
	if h.Kind == "post" {
		if event.InboxID != "" {
			return
		}
		// A control event may have arrived between a local roster lookup
		// and publication of this batch. Recheck just these new copies.
		for _, d := range event.Deliveries {
			ids = append(ids, d.ID)
		}
	} else {
		ids = names(filepath.Join(p.path, "outbox"))
	}
	self := groupTarget{p.self.Name, hash(p.card().Key)}
	var g *groupState
	for _, id := range ids {
		var q queuedGroupPost
		if !validID.MatchString(id) || readJSON(p.file("outbox", id), &q) != nil ||
			q.GroupID != h.ID || q.ID != id || q.Direction != "out" || !validHash.MatchString(q.Pin) {
			continue
		}
		peer := groupTarget{q.Peer, q.Pin}
		if h.Kind == "leave" {
			who := groupTarget{event.Author, event.Pin}
			if q.TaskRoster == "" && who != self && who != peer {
				continue
			}
		}
		if g == nil {
			var err error
			g, err = p.loadGroup(h.ID)
			if err != nil || g == nil {
				return // offer() fails closed until membership can be verified
			}
		}
		if q.Historical {
			if _, ok := g.historyTarget(q.Revision, q.TaskRoster, self, peer); !ok {
				_ = p.cancel(id)
			}
			continue
		}
		if !g.allowsPost(q.Revision, self, peer) || (q.TaskRoster != "" && !g.currentTaskRoster(q.Revision, q.TaskRoster)) {
			_ = p.cancel(id)
		}
	}
}

// Recheck queued content before offering it and again before sending bytes.
// Cancellation markers also protect against a simultaneous owner approval.
func (p *Profile) groupOffer(e Entry) bool {
	h, body, ok := parseGroup(e.Message.Text)
	if !ok {
		return true
	}
	if h.Kind == "past" {
		return p.historyOffer(e, h, body)
	}
	local := groupEvent{Header: h, Author: p.self.Name, Pin: hash(p.card().Key)}
	// Only publish the exact batch committed by the sender. An index with
	// the same revision cannot release a different set of transport IDs.
	var indexed groupEvent
	if e.Message.From != local.Author || !h.valid(local.Author, local.Pin, body, len(e.Message.Files)) ||
		readJSON(local.path(p), &indexed) != nil || indexed.InboxID != "" ||
		indexed.Pin != local.Pin || indexed.Author != local.Author || indexed.Header.encode("") != h.encode("") ||
		!slices.ContainsFunc(indexed.Deliveries, func(d GroupDelivery) bool {
			return d.To == e.Message.To && d.ID == e.Message.ID
		}) || p.isCancelled(e.Message.ID) {
		return false
	}
	if h.Kind == privateKind {
		_, err := p.privateEnvelope(h, e.Message.To, e.PeerFingerprint)
		return err == nil && len(indexed.Deliveries) == 1 &&
			(h.Task.Op != "assign" || h.Task.Assignments[e.Message.To] == "assignee")
	}
	if h.Kind != "post" {
		return true
	}
	g, err := p.loadGroup(h.ID)
	if err != nil || g == nil {
		return false
	}
	active := g.allowsPost(h.Revision, groupTarget{local.Author, local.Pin}, groupTarget{e.Message.To, e.PeerFingerprint})
	if h.Task != nil {
		active = active && g.currentTaskRoster(h.Revision, h.Task.Roster)
	}
	if !active {
		_ = p.cancel(e.Message.ID)
	}
	return active
}

// A roster uses the same receipt and approval path as an ordinary post.
// Only its author has evidence about delivery to each member.
func (p *Profile) rosterState(snapshot groupEvent, to string) string {
	if snapshot.InboxID != "" || snapshot.Author != p.self.Name || to == p.self.Name {
		return ""
	}
	for _, d := range snapshot.Deliveries {
		if d.To != to || !validID.MatchString(d.ID) {
			continue
		}
		var sent Entry
		if readJSON(p.file("sent", d.ID), &sent) == nil && sent.Message.ID == d.ID && sent.Message.To == to &&
			sent.Message.From == p.self.Name && sent.Message.Text == snapshot.Header.encode("") {
			return p.deliveryState(sent)
		}
	}
	return "unavailable"
}
func groupDeliveryFailed(state string) bool {
	switch state {
	case "cancelled", "expired", "refused", "unavailable":
		return true
	}
	return false
}

// Never race an owner's post past its roster when a review is pending.
// A later delivered snapshot is sufficient within the same membership
// epoch. groupOffer already verified that both endpoints still belong.
func (p *Profile) rosterReady(e Entry) bool {
	h, _, ok := parseGroup(e.Message.Text)
	if !ok || (h.Kind != "post" && h.Kind != "past") {
		return true
	}
	g, err := p.loadGroup(h.ID)
	if err != nil || g == nil {
		return false
	}
	for _, revision := range []int{h.Revision, g.latest.Header.Revision} {
		snapshot, ok := g.snapshots[revision]
		if ok && (snapshot.InboxID != "" || p.rosterState(snapshot, e.Message.To) == "delivered") {
			return true
		}
	}
	return false
}
