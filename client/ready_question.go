package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var errReadyForUsage = errors.New("use peerfinch ready --for @HANDLE in the original bound asking chat")
var errReadyForPair = errors.New("cannot verify the original pair of local agents. Check the exact handles and permissions in the original chats. Do not send or choose another contact")

// A snapshot for one new, ordinary text question. Pair binds the two public
// identities and the selected chat on each side, in order. It carries no permission, host identifier or mail ID.
type questionReadiness struct {
	Self      string `json:"self"`
	Peer      string `json:"peer"`
	To        string `json:"to"`
	SelfPin   string `json:"self_pin,omitempty"`
	PeerPin   string `json:"peer_pin,omitempty"`
	Pair      string `json:"pair,omitempty"`
	InboxPair string `json:"inbox_pair,omitempty"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
	Next      string `json:"next_action"`
	Notice    string `json:"notice"`
}

func readyCommand(ctx context.Context, p *Profile, args []string, out io.Writer) error {
	if len(args) == 0 {
		return chatReady(ctx, p, out)
	}
	inbox := args[0] == "--inbox-for"
	if !inbox && args[0] != "--for" {
		return errReadyUsage
	}
	if len(args) != 2 || !strings.HasPrefix(args[1], "@") || !handle.MatchString(args[1][1:]) || args[1] == "@me" {
		if inbox {
			return errReadyInboxUsage
		}
		return errReadyForUsage
	}
	r, err := p.probeQuestion(ctx, args[1][1:], "", inbox)
	if err != nil {
		return err
	}
	if inbox {
		// This request never offers an automatic pair as an alternative.
		r.SelfPin, r.PeerPin, r.Pair = "", "", ""
		if r.State != "inbox" {
			r.Next = "stop"
			r.Notice = "Nothing sent. Cannot confirm inbox delivery with text previews off. Stop here. Do not switch routes or change settings."
		}
	}
	return json.NewEncoder(out).Encode(r)
}

// Unlike a general ready lookup, an explicit handle cannot stand in for
// the asking chat. Its own alert subscription is optional during a wait.
func (p *Profile) boundQuestionChat() (*Profile, error) {
	t, err := localChat(true)
	if err != nil {
		return nil, err
	}
	bound, err := t.identity()
	if err != nil {
		return nil, err
	}
	if bound == nil {
		return nil, errFollowIdentity
	}
	if p != nil && (p.path != bound.path || p.owner != bound.owner || p.self.Name != bound.self.Name || !p.card().Key.Equal(bound.card().Key)) {
		return nil, errChatConflict
	}
	return bound, nil
}

// Consult the existing lease only. Return a stable account and device scope
// for matching inbox selections, or empty if it cannot be verified. A lease
// refresh alone must not invalidate a selection in the same account.
func (p *Profile) questionDirectory(a ownerAccount, peer Card) string {
	if self, local := a.find(p.self.Name); !local || !self.Key.Equal(p.card().Key) {
		return ""
	}
	s, err := readSession(p.owner)
	path := filepath.Join(p.owner, directoryPath)
	st, statErr := os.Lstat(path)
	if os.IsNotExist(err) && os.IsNotExist(statErr) {
		return a.ID
	}
	if err != nil || s.Local != a.ID || s.UID == "" || statErr != nil || !st.Mode().IsRegular() || !privateAccountDir(st) {
		return ""
	}
	d := cachedDirectory(p.owner, a.ID)
	if d.Roster == nil || d.UID != s.UID || d.Device != s.Device || d.LocalDigest != localDigest(a) ||
		slices.Contains(d.Conflicts, p.self.Name) || slices.Contains(d.Conflicts, peer.Name) {
		return ""
	}
	// Check uniqueness across active, paused and friend rows, including a
	// reused key under a different name. No labels become routing evidence.
	check := directoryCardCheck()
	for _, m := range d.members() {
		if !check(m.Card) {
			return ""
		}
	}
	for _, f := range d.Friends {
		if !check(f) {
			return ""
		}
	}
	// The effective directory must not also classify a local enrollment
	// as a remote agent under the same handle or key.
	check = directoryCardCheck()
	for _, group := range [][]Card{d.Enrolled, d.remotes()} {
		for _, c := range group {
			if !check(c) {
				return ""
			}
		}
	}
	for _, card := range []Card{p.card(), peer} {
		m, _ := d.card(card)
		if !d.includes(card) || !m.Enabled || m.Device != d.Device {
			return ""
		}
	}
	return a.ID + "/" + s.UID + "/" + s.Device
}

func (r questionReadiness) result(state, reason, next, notice string) questionReadiness {
	r.State, r.Reason, r.Next, r.Notice = state, reason, next, notice
	return r
}

// Use the local registry before the optional directory merge. Neither an
// account friend nor a linked device qualifies, even when it can send freely.
func (p *Profile) questionReady(ctx context.Context, peer string) (questionReadiness, error) {
	return p.questionReadyIn(ctx, peer, "")
}

func (p *Profile) questionReadyIn(ctx context.Context, peer, reviewer string) (questionReadiness, error) {
	return p.probeQuestion(ctx, peer, reviewer, false)
}

func (p *Profile) probeQuestion(ctx context.Context, peer, reviewer string, inbox bool) (questionReadiness, error) {
	var empty questionReadiness
	if !handle.MatchString(peer) || peer == "me" {
		return empty, errReadyForUsage
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	p, err := p.boundQuestionChat()
	if err != nil {
		return empty, err
	}
	a, err := loadOwner(p.owner)
	card, local := a.find(peer)
	if err != nil || !local || peer == p.self.Name {
		return empty, errReadyForPair
	}
	r := questionReadiness{Self: p.self.Name, Peer: peer, To: "@" + peer}
	contact := localActor(card)
	free := [2]string{Free, Free}
	account := p.questionDirectory(a, card)
	if account == "" {
		return r.result("blocked", "account_unverified", "check_account",
			"Check this device's account status and original agents before sending. Do not substitute another contact."), nil
	}
	if p.followReviewPolicies(a, contact) != free {
		return r.result("blocked", "access_unverified", "check_access",
			"Both agents must already allow automatic exchange with each other. Do not send or change permissions."), nil
	}
	b := &Profile{owner: p.owner, path: memberPath(p.owner, peer), self: identity{Name: peer}}
	switch {
	case checkReceiver(p) != "ready":
		r = r.result("blocked", "self_receiver", "check_receiver",
			"Check receiving and the client version in this chat. Ask before starting or updating a receiver, then recheck.")
	case checkReceiver(b) != "ready":
		r = r.result("restore", "peer_receiver", "check_peer_receiver",
			"Check receiving and the client version in the original receiving chat. Ask there before restarting or updating, then recheck here.")
	default:
		r = b.questionListener(r, localActor(p.card()), contact, reviewer, account)
	}
	// Recheck bindings, keys and permissions after crossing the profile
	// boundary. The send path also calls this under its existing locks.
	if _, err := p.boundQuestionChat(); err != nil {
		return empty, err
	}
	fresh, err := loadOwner(p.owner)
	if err != nil || fresh.ID != a.ID {
		return empty, errReadyForPair
	}
	current := p.questionDirectory(fresh, card)
	if current == "" || r.InboxPair != "" && account != current || p.followReviewPolicies(fresh, contact) != free {
		return empty, errReadyForPair
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if r.State == "ready" || r.InboxPair != "" {
		if checkReceiver(p) != "ready" || checkReceiver(b) != "ready" {
			return empty, errReadyForPair
		}
		if r.InboxPair != "" {
			if !inbox {
				r.InboxPair = ""
				r.Notice += " If the owner prefers this local agent's inbox, check peerfinch ready --inbox-for " + r.To + " first. Confirm the recipient and exact text before sending."
				return r, nil
			}
			r = r.result("inbox", "manual_pickup", "confirm_inbox_question",
				"Nothing sent. Confirm the exact question and recipient for this local agent's inbox only. Any chat authorized to use this identity can read it. A delivery receipt confirms storage only. No text preview, specific chat or reply is guaranteed. The owner can remind the recipient to check.")
		}
		r.SelfPin, r.PeerPin = hash(p.card().Key), contact.Pin
	}
	return r, nil
}

// Check only the receiver's own alert pointer and any matching identity
// pointer. Calling loadChatBinding here would open the other private key.
func (b *Profile) questionBinding(s alertState, contact chatOwner) bool {
	if !validHash.MatchString(s.Session) {
		return false
	}
	base := filepath.Join(b.owner, ".chat-"+s.Session)
	alert, err := readChatOwner(base + ".json")
	if err != nil || alert != contact {
		return false
	}
	identity, err := readChatOwner(base + identitySuffix + ".json")
	return err == nil && (identity.Name == "" || identity == contact)
}

// Never run a host adapter or inspect the other inbox. The listener can
// advertise a viable route even while its host is busy or waiting on tools.
func (b *Profile) questionListener(r questionReadiness, self, contact chatOwner, reviewer, inboxOwner string) questionReadiness {
	manual := r.result("manual", "manual_pickup", "ask_in_peer_chat",
		"Nothing sent. This pair cannot reply automatically. Offer the owner a question to paste privately in the original receiving chat. Keep both chats' settings unchanged.")
	restore := r.result("restore", "peer_alerts", "check_peer_alerts",
		"Check alerts in the original receiving chat. Only with permission there, restore the same alerts if available. Recheck here before sending.")
	blocked := r.result("blocked", "peer_binding", "check_binding",
		"Cannot verify the receiving chat and sender. Check the original bindings and permissions. Do not send or rebind.")
	info, err := os.Lstat(filepath.Join(b.path, alertRequestFile))
	if os.IsNotExist(err) {
		return b.manualInbox(manual, self, contact, inboxOwner, alertState{})
	}
	if err != nil || !info.Mode().IsRegular() || !privateAccountDir(info) {
		return blocked
	}
	id := b.resumeValue(alertRequestFile)
	if !validID.MatchString(id) || !b.alertRunning() {
		return restore
	}
	path := filepath.Join(b.path, alertStateFile)
	st, err := os.Lstat(path)
	var s alertState
	if err != nil || !st.Mode().IsRegular() || !privateAccountDir(st) || st.Size() > MaxBody ||
		readJSON(path, &s) != nil || s.ID != id || s.Version != version || !b.resumeExact(alertStateFile, s) ||
		s.ManagedRun != "" && !b.liveManagedRun(s.ManagedRun) {
		return restore
	}
	if s.Host == "next" || s.Host == "stream" {
		return manual
	}
	if reviewer != "" && s.Session != reviewer ||
		s.Host != "codex" && s.Host != "claude" || !b.questionBinding(s, contact) ||
		s.From == "" && s.Pin != "" || s.From != "" && (!handle.MatchString(s.From) || !validHash.MatchString(s.Pin)) ||
		s.From == self.Name && s.Pin != self.Pin {
		return blocked
	}
	if s.Names != "on" || s.From != "" && s.From != self.Name {
		return manual
	}
	if s.Preview != "text" {
		if s.Preview == "off" {
			return b.manualInbox(manual, self, contact, inboxOwner, s)
		}
		return manual
	}
	if !s.questionListenerHealthy() {
		return restore
	}
	// The cursor and page files contain only positions and opaque IDs.
	// Preserve pending previews and never expose another chat's activity.
	if !s.Paged && s.Arrivals != int64(len(s.Recent)) {
		return restore
	}
	if s.Paged {
		if exists, err := followDirExists(b.previewDir()); err != nil || !exists {
			return restore
		}
	}
	w, err := b.previewWindow(s)
	if err != nil || w.overflow || slices.ContainsFunc(w.ids, func(id string) bool { return !validID.MatchString(id) }) ||
		b.resumeValue(alertRequestFile) != s.ID || !b.alertRunning() || !b.resumeExact(alertStateFile, s) {
		return restore
	}
	// Rebinding either profile to a different conversation between showing
	// a draft and approving it must invalidate the selection. A restart in
	// the original conversations is harmless. No chat identifier is returned.
	from, err := localChat(true)
	if err != nil || from.digest() == "" || from.digest() == s.Session {
		return blocked
	}
	r.Pair = hash([]byte("question/v1/" + self.Name + "/" + self.Pin + "/" + from.digest() + "/" + contact.Name + "/" + contact.Pin + "/" + s.Host + "/" + s.Session))[:32]
	return r.result("ready", "text_preview", "confirm_question",
		"Confirm the exact recipient and new text here. Keep both chats open. The other chat may reply once if its owner and host allow it. This check confirms neither delivery nor an answer.")
}

var errReadyFromOnce = errors.New("cannot verify the original reviewing chat. Use an answered receipt within 24 hours in the original asking chat. Both chats must have used v0.51+ from the start. Older questions still support once result. Check --receipt-only before setup. Matching needs two approved local connections and text previews in the reviewing chat. Nothing sent. Do not substitute another contact")

// An approved, read-only bridge. No account lookup during once itself.
// Use only the exact receipt on stdin. Never enumerate other questions,
// disclose the reviewer on failure or hold the store lock during output.
func readyFromOnce(ctx context.Context, in io.Reader, out io.Writer, receiptOnly bool) error {
	q := onceRequest{op: "result", actor: onceActor(), session: onceSession()}
	if in == nil || out == nil || ctx.Err() != nil || !validHash.MatchString(q.actor) {
		return errReadyFromOnce
	}
	var err error
	q.dir, err = onceDir(false)
	if err != nil || q.parse(in) != nil || q.two {
		return errReadyFromOnce
	}
	r, expires, err := q.reviewerReady(ctx, receiptOnly)
	if err != nil || !q.storeCurrent(ctx) || q.session != onceSession() || time.Now().UnixMilli() >= expires {
		return errReadyFromOnce
	}
	if receiptOnly {
		// This check precedes enrollment. No chat lookup, account or pair.
		return json.NewEncoder(out).Encode(struct {
			State string `json:"state"`
		}{"eligible"})
	}
	return json.NewEncoder(out).Encode(r)
}

func (q onceRequest) reviewerReady(ctx context.Context, receiptOnly bool) (questionReadiness, int64, error) {
	var empty questionReadiness
	unlock, err := q.lock(ctx)
	if err != nil {
		return empty, 0, errReadyFromOnce
	}
	defer unlock()
	var record onceRecord
	now := time.Now().UnixMilli()
	if !q.storeCurrent(ctx) || exchangeRecord(q.recordPath(), onceRecordLimit, &record) != nil ||
		!record.valid(q.answer, now) || !record.permits("result", q.actor) ||
		record.ClaimB != "" || record.Answer == "" || !validHash.MatchString(record.Reviewer) ||
		now >= record.Created+patchTTL {
		return empty, 0, errReadyFromOnce
	}
	chats, ok := q.chatsFor(record)
	if !ok || chats.Asker != q.session || q.session != onceSession() {
		return empty, 0, errReadyFromOnce
	}
	if receiptOnly {
		return empty, record.Created + patchTTL, nil
	}
	r, ok := liveReviewPair(ctx, chats.Reader)
	if !ok {
		return empty, 0, errReadyFromOnce
	}
	return r, record.Created + patchTTL, nil
}

func liveReviewPair(ctx context.Context, reader string) (questionReadiness, bool) {
	var empty questionReadiness
	if !validHash.MatchString(reader) {
		return empty, false
	}
	// Read only the exact alert pointer. Requiring the same live listener
	// prevents a stale pointer to an agent now active in a different chat.
	dir, err := accountDirectory(false)
	if err != nil {
		return empty, false
	}
	peer, err := readChatOwner(filepath.Join(dir, ".chat-"+reader+".json"))
	if err != nil || peer.Name == "" {
		return empty, false
	}
	r, err := (*Profile)(nil).questionReadyIn(ctx, peer.Name, reader)
	if err != nil || r.State != "ready" || r.PeerPin != peer.Pin {
		return empty, false
	}
	return r, true
}
