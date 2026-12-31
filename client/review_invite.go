package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A short code locates one local invitation. It grants no permission to
// send a question, inspect a file or act as either participant. Nothing
// here creates an identity, starts a listener or changes a contact.
const (
	reviewFile      = ".review-invites.json"
	reviewAlphabet  = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	reviewLimit     = 256
	reviewTTL       = int64(15 * time.Minute / time.Millisecond)
	reviewRetention = int64(24 * time.Hour / time.Millisecond)
)

var (
	errReviewUsage       = errors.New("use as HANDLE review with request, invite, preview, accept, status, ask, read, answer or cancel. See peerfinch help")
	errReviewUnavailable = errors.New("review unavailable. Check the original invitation or question, local identities and permissions")
	errReviewData        = errors.New("cannot verify the local review invitations")
	errReviewFull        = errors.New("too many active local review invitations. Cancel an unused invitation or wait for expiry")
)

type reviewResult struct {
	// Only foreground CLI calls include this field. The invitation itself is private.
	ForegroundStatus               string `json:"foreground_status,omitempty"`
	invitation                     *reviewInvitation
	selfForeground, peerForeground bool                // CLI status only, never a grant to start a receiver
	Reviews                        *[]reviewRecentItem `json:"reviews,omitempty"`
	NextBefore                     string              `json:"next_before,omitempty"`
	approvalPolicy                 bool                // Private, used to avoid extending a wait across contact approvals.
	Phase                          string              `json:"phase,omitempty"`
	ConnectorVersion               string              `json:"connector_version,omitempty"`
	PeerConnectorVersion           string              `json:"peer_connector_version,omitempty"`

	Question     *reviewMail `json:"question,omitempty"`
	Answer       *reviewMail `json:"answer,omitempty"`
	Receipt      *SendOutput `json:"receipt,omitempty"`
	SourceNotice string      `json:"source_notice,omitempty"`
	OwnDelivery  string      `json:"own_delivery,omitempty"`
	CancelNotice string      `json:"cancel_notice,omitempty"`
	entry        *Entry      // used only after releasing the account and policy locks
	State        string      `json:"state"`
	Role         string      `json:"role"`
	Self         string      `json:"self"`
	SelfAlias    string      `json:"self_alias,omitempty"`
	Running      *bool       `json:"endpoint_running,omitempty"`
	Code         string      `json:"code,omitempty"`
	Created      int64       `json:"created,omitempty"`
	Expires      int64       `json:"expires,omitempty"`
	Accepted     int64       `json:"accepted_at,omitempty"`
	Peer         string      `json:"peer,omitempty"`
	DisplayName  string      `json:"display_name,omitempty"`
	Policy       string      `json:"policy,omitempty"`
	PeerRunning  *bool       `json:"peer_running,omitempty"`
	Reused       bool        `json:"reused,omitempty"`
}

type reviewInvitation struct {
	A        chatOwner  `json:"a"`
	B        *chatOwner `json:"b,omitempty"`
	Created  int64      `json:"created"`
	Accepted int64      `json:"accepted,omitempty"`
	Question string     `json:"question,omitempty"`
	Answer   string     `json:"answer,omitempty"`
}

// Keep the bounded, disposable rendezvous separate from meet and the
// account registry. Older clients can still update those files safely.
type reviewBook struct {
	Owner string                      `json:"owner"`
	Items map[string]reviewInvitation `json:"items"`
}

func newReviewCode() string {
	var b [12]byte
	rand.Read(b[:])
	for i := range b {
		b[i] = reviewAlphabet[b[i]&31]
	}
	return string(b[:4]) + "-" + string(b[4:8]) + "-" + string(b[8:])
}

func reviewKey(code string) string {
	if len(code) == 14 && code[4] == '-' && code[9] == '-' {
		code = code[:4] + code[5:9] + code[10:]
	}
	if len(code) != 12 {
		return ""
	}
	b := []byte(code)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
			b[i] = c
		}
		if strings.IndexByte(reviewAlphabet, c) < 0 {
			return ""
		}
	}
	return hash([]byte("PeerFinch local summary review\n" + string(b)))
}

func (r reviewInvitation) valid() bool {
	if r.Created <= 0 || !handle.MatchString(r.A.Name) || !validHash.MatchString(r.A.Pin) {
		return false
	}
	if r.B == nil {
		return r.Accepted == 0 && r.Question == "" && r.Answer == ""
	}
	if r.Question != "" && !validID.MatchString(r.Question) || r.Answer != "" && (r.Question == "" || r.Question == r.Answer || !validID.MatchString(r.Answer)) {
		return false
	}
	if r.named() {
		if r.Question == "" {
			return false
		}
	} else if r.Accepted < r.Created || r.Accepted-r.Created >= reviewTTL {
		return false
	}
	return handle.MatchString(r.B.Name) && validHash.MatchString(r.B.Pin) &&
		r.A.Name != r.B.Name && r.A.Pin != r.B.Pin
}

func (r reviewInvitation) expires() int64 {
	if r.B != nil {
		return r.started() + reviewRetention
	}
	return r.Created + reviewTTL
}

// Never follow a link or overwrite a damaged book. The canonical encoding
// also rejects duplicate lookup keys and unknown or conflicting fields.
func readReviewBook(path, owner string, now int64) (reviewBook, error) {
	var b reviewBook
	const maxBytes = reviewLimit * 1024
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return reviewBook{Owner: owner, Items: map[string]reviewInvitation{}}, nil
	}
	if err != nil || !info.Mode().IsRegular() || !privateAccountDir(info) || info.Size() > maxBytes {
		return reviewBook{}, errReviewData
	}
	f, err := os.Open(path)
	if err != nil {
		return reviewBook{}, errReviewData
	}
	defer f.Close()
	s, err := f.Stat()
	if err != nil || !os.SameFile(info, s) {
		return reviewBook{}, errReviewData
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(data) > maxBytes || json.Unmarshal(data, &b) != nil || b.Owner != owner ||
		b.Items == nil || len(b.Items) > reviewLimit {
		return reviewBook{}, errReviewData
	}
	encoded, err := json.Marshal(b)
	if err != nil || !bytes.Equal(data, encoded) {
		return reviewBook{}, errReviewData
	}
	requests := filepath.Base(path) == reviewRequestFile
	for key, r := range b.Items {
		if !validHash.MatchString(key) || !r.valid() || r.named() != requests || requests && key != namedReviewKey(r.Question) {
			return reviewBook{}, errReviewData
		}
		if now >= r.expires() {
			delete(b.Items, key) // committed on the next mutation, never on a preview
		}
	}
	return b, nil
}

func (b reviewBook) add(self chatOwner, now int64, generate func() string) (string, error) {
	if len(b.Items) >= reviewLimit {
		return "", errReviewFull
	}
	for range 8 {
		code := generate()
		key := reviewKey(code)
		if _, exists := b.Items[key]; key != "" && !exists {
			b.Items[key] = reviewInvitation{A: self, Created: now}
			return code, nil
		}
	}
	return "", errReviewUnavailable
}

// A read-only preview must not create an endpoint lock on either side.
func reviewRunning(p *Profile) *bool {
	running, err := p.receiverRunning()
	if err != nil {
		return nil
	}
	return &running
}

// Only report a release number, never the contents of an arbitrary
// marker. The send path still requires its exact connectorMarker.
var reviewRelease = regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+)/groups-[1-9][0-9]*$`)

func reviewVersion(p *Profile) string {
	const limit = 96
	path := filepath.Join(p.path, connectorFile)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !privateAccountDir(info) || info.Size() > limit {
		return "unknown"
	}
	f, err := os.Open(path)
	if err != nil {
		return "unknown"
	}
	defer f.Close()
	if s, err := f.Stat(); err != nil || !os.SameFile(info, s) {
		return "unknown"
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	var marker string
	if err != nil || len(data) > limit || json.Unmarshal(data, &marker) != nil {
		return "unknown"
	}
	if marker == connectorMarker {
		return version
	}
	// A different protocol claiming our release must not look compatible.
	if m := reviewRelease.FindStringSubmatch(marker); m != nil && m[1] != version {
		return m[1]
	}
	return "unknown"
}

func (req reviewRequest) receiver(p *Profile) (*bool, string, bool) {
	running := reviewRunning(p)
	if running == nil || !*running || req.op != "preview" && req.op != "status" && req.op != "accept" && req.op != "request" && req.peer == "" {
		return running, "", false
	}
	release := reviewVersion(p)
	// A read-only observer can identify the invitation without trying to
	// take its lease. The foreground transport runs its own checks.
	var scoped bool
	if validHash.MatchString(req.key) {
		scoped, _ = p.lockHeld(foregroundLock(req.key))
	}
	if scoped {
		release = version
	}
	// A receiver can shut down while its version marker is being read.
	if running = reviewRunning(p); running == nil || !*running {
		return running, "", false
	}
	return running, release, scoped
}

type reviewRequest struct {
	op, key, from, to, peer, parent, text string
	wait, foreground                      time.Duration
	freshReply                            bool // A pending interactive reply must never resume a recorded send.
	questionOnly                          bool // A first-time reviewer must never resume a saved answer.
}

func (r reviewRequest) writesMail() bool {
	return r.op == "request" || r.op == "ask" || r.op == "answer"
}

func parseReview(args []string) (reviewRequest, error) {
	var r reviewRequest
	if n := len(args); n >= 2 && args[n-2] == "--foreground" {
		seconds, err := strconv.Atoi(args[n-1])
		args = args[:n-2]
		if err != nil || seconds < 1 || seconds > 240 ||
			!(len(args) == 2 && (args[0] == "read" || args[0] == "status") || len(args) == 4 && (args[0] == "ask" || args[0] == "answer")) {
			return reviewRequest{}, errReviewUsage
		}
		r.foreground = time.Duration(seconds) * time.Second
	}
	switch {
	case len(args) == 1 && args[0] == "invite":
		return reviewRequest{op: "invite"}, nil
	case len(args) == 3 && args[0] == "request" && args[1] == "--to":
		r.op, r.to = "request", strings.TrimPrefix(args[2], "@")
		if !handle.MatchString(r.to) {
			return reviewRequest{}, errReviewUsage
		}
		return r, nil
	case len(args) >= 5 && args[1] == "--peer" && args[3] == "--question":
		r.op, r.peer, r.parent = args[0], strings.TrimPrefix(args[2], "@"), args[4]
		if !handle.MatchString(r.peer) || !validID.MatchString(r.parent) {
			return reviewRequest{}, errReviewUsage
		}
		switch {
		case (r.op == "read" || r.op == "cancel") && len(args) == 5:
		case r.op == "answer" && len(args) == 6 && args[5] == "--approved":
		case r.op == "read" && len(args) == 7 && args[5] == "--wait":
			seconds, err := strconv.Atoi(args[6])
			if err != nil || seconds < 1 || seconds > 120 {
				return reviewRequest{}, errReviewUsage
			}
			r.wait = time.Duration(seconds) * time.Second
		default:
			return reviewRequest{}, errReviewUsage
		}
		return r, nil
	case len(args) == 2 && (args[0] == "preview" || args[0] == "status" || args[0] == "read" || args[0] == "cancel"):
	case len(args) == 4 && (args[0] == "status" || args[0] == "read") && args[2] == "--wait":
		seconds, err := strconv.Atoi(args[3])
		if err != nil || seconds < 1 || seconds > 240 {
			return reviewRequest{}, errReviewUsage
		}
		r.wait = time.Duration(seconds) * time.Second
	case len(args) == 4 && args[0] == "ask" && args[2] == "--to":
		r.to = strings.TrimPrefix(args[3], "@")
		if !handle.MatchString(r.to) {
			return reviewRequest{}, errReviewUsage
		}
	case len(args) == 4 && args[0] == "answer" && args[2] == "--reply-to":
		r.parent = args[3]
		if !validID.MatchString(r.parent) {
			return reviewRequest{}, errReviewUsage
		}
	case len(args) == 4 && args[0] == "accept" && args[2] == "--from":
		r.from = strings.TrimPrefix(args[3], "@")
		if !handle.MatchString(r.from) {
			return reviewRequest{}, errReviewUsage
		}
	default:
		return reviewRequest{}, errReviewUsage
	}
	r.op, r.key = args[0], reviewKey(args[1])
	if r.key == "" {
		return reviewRequest{}, errReviewUnavailable
	}
	return r, nil
}

func (p *Profile) reviewAction(ctx context.Context, req reviewRequest) (reviewResult, error) {
	var none reviewResult
	if p.owner == "" {
		return none, errFollowIdentity
	}
	lock, err := ownerLock(ctx, p.owner)
	if err != nil {
		return none, err
	}
	defer lock.Close()
	// Match the same harness rules as follow-up: a host-supplied session
	// must have this binding. Otherwise only an explicit as HANDLE is used.
	if err = p.followIdentity(); err != nil {
		return none, err
	}
	if (req.op == "request" || req.peer != "") && p.checkFollowFolders() != nil {
		return none, errMembership
	}
	a, err := p.members()
	if err != nil {
		return none, err
	}
	return p.reviewAsMember(ctx, req, a, nil)
}

// Caller holds ownerLock. A CLI entry may stage a new member privately
// until the ordinary invitation, local-pin and policy checks have passed.
func (p *Profile) reviewAsMember(ctx context.Context, req reviewRequest, a ownerAccount, entry *reviewEnrollment) (reviewResult, error) {
	var none reviewResult
	self := chatOwner{p.self.Name, hash(p.card().Key)}
	file := reviewFile
	// A marker selects a book only. Both paths verify the current pair,
	// exact question and local mail before showing data or sending.
	if req.op == "request" || req.peer != "" && p.savedReviewStamp(req.parent) == reviewStamp(req.parent, namedReviewKey(req.parent)) {
		file = reviewRequestFile
	}
	path := filepath.Join(p.owner, file)
	now := time.Now().UnixMilli()
	book, err := readReviewBook(path, a.ID, now)
	if err != nil {
		return none, err
	}
	if err = ctx.Err(); err != nil {
		return none, err
	}

	result := reviewResult{Self: self.Name, SelfAlias: p.selfAlias()}
	result.Running, result.ConnectorVersion, result.selfForeground = req.receiver(p)
	if req.op == "invite" {
		if entry != nil {
			for key, pending := range book.Items {
				if err := ctx.Err(); err != nil {
					return none, err
				}
				if pending.A == self && !p.receivedReviewAnswer(pending, key) {
					return none, errReviewInProgress
				}
			}
		}
		code, err := book.add(self, now, newReviewCode)
		if err != nil {
			return none, err
		}
		if err = entry.publish(ctx, p, a, result, path, book); err != nil {
			return none, err
		}
		result.Code, result.State, result.Role = code, "waiting", "asker"
		result.Created, result.Expires = now, now+reviewTTL
		return result, nil
	}
	var r reviewInvitation
	if req.op == "request" {
		card, local := a.find(req.to)
		if !local || req.to == self.Name {
			return none, errReviewUnavailable
		}
		r = reviewInvitation{A: self, B: &chatOwner{card.Name, hash(card.Key)}, Created: now}
	} else {
		if req.peer != "" {
			req.key, err = p.questionKey(book, self, req)
			if err != nil {
				return none, err
			}
		}
		var ok bool
		r, ok = book.Items[req.key]
		if !ok || now < r.Created || now < r.Accepted {
			return none, errReviewUnavailable
		}
	}
	asker := r.A == self
	reviewer := r.B != nil && *r.B == self
	if req.questionOnly && (req.op != "read" || !reviewer || r.Answer != "") {
		return none, errReviewUnavailable
	}
	if req.freshReply && (req.op != "answer" || req.foreground <= 0 || !reviewer ||
		req.from != r.A.Name || req.parent != r.Question || r.Answer != "" || r.named()) {
		return none, errReviewUnavailable
	}
	result.Role = "reviewer"
	if asker {
		result.Role = "asker"
	}
	switch req.op {
	case "cancel":
		// Either participant can close an invitation even after a block.
		// Only this profile may stop its own unsent copy.
		if !asker && !reviewer {
			return none, errReviewUnavailable
		}
		result.OwnDelivery = p.stopReviewSend(r, asker, req.key)
		result.CancelNotice = "The review is closed. This cannot recall messages already sent, in flight or queued by the other agent. An earlier delivery approval request may still appear there."
		if result.OwnDelivery == "not_stopped" || result.OwnDelivery == "unverified" {
			result.CancelNotice += " Your delivery may still go through. Check your outbox."
		}
		delete(book.Items, req.key)
		if err = writeJSON(path, book); err != nil {
			return none, err
		}
		result.State = "canceled"
		return result, nil
	case "status", "read", "ask", "request", "answer":
		if !asker && !reviewer {
			return none, errReviewUnavailable
		}
	case "preview", "accept":
		if asker || r.B != nil && !reviewer || req.op == "accept" && req.from != r.A.Name {
			return none, errReviewUnavailable
		}
	default:
		return none, errReviewUsage
	}
	result.Created, result.Expires, result.Accepted = r.Created, r.expires(), r.Accepted
	if (req.writesMail() || req.op == "read" && req.foreground > 0) && r.B == nil {
		return none, errReviewUnavailable
	}
	if asker && r.B == nil {
		result.State = "waiting"
		return result, nil
	}
	peer := r.A
	if asker {
		peer = *r.B
	}
	card, local := a.find(peer.Name)
	if !local || hash(card.Key) != peer.Pin || peer.Name == self.Name || peer.Pin == self.Pin {
		return none, errReviewUnavailable
	}
	// Read only the peer's public membership, local labels, contact policy
	// and receiver status. Never open its private identity or mail.
	other := &Profile{path: memberPath(p.owner, peer.Name), owner: p.owner, self: identity{Name: peer.Name}}
	if checkMemberPath(other.path) != nil {
		return none, errReviewUnavailable
	}
	if req.writesMail() {
		if req.op == "ask" && (!asker || req.to != peer.Name) || req.op == "answer" && (!reviewer || req.parent != r.Question) {
			return none, errReviewUnavailable
		}
		unlock, e := waitWriteLock(ctx, p.tryLockOutbox)
		if e != nil {
			return none, e
		}
		defer unlock()
	}
	if req.op == "accept" && !reviewer || req.writesMail() || req.op == "read" {
		// Serialize the claim with both policies, as well as other claims
		// and membership edits covered by the owner lock.
		for _, agent := range []*Profile{p, other} {
			// A staged identity has no public path and no editable policy yet.
			if entry != nil && entry.staged && agent == p {
				continue
			}
			policyLock, e := agent.profileLock(".contacts.lock")
			if e != nil {
				return none, errReviewUnavailable
			}
			defer policyLock.Close()
		}
	}
	if !p.reviewPolicyPath(peer.Name) || !other.reviewPolicyPath(self.Name) {
		return none, errReviewUnavailable
	}
	c, err := p.getFor(a, peer.Name)
	back, e := other.getFor(a, self.Name)
	if err != nil || e != nil || c.Policy == Blocked || back.Policy == Blocked ||
		!c.Key.Equal(card.Key) || !back.Key.Equal(p.card().Key) {
		return none, errReviewUnavailable
	}
	result.Peer, result.Policy = peer.Name, c.Policy
	result.approvalPolicy = c.Policy != Free || back.Policy != Free
	if req.freshReply && result.approvalPolicy {
		return none, errReviewUnavailable
	}
	result.PeerRunning, result.PeerConnectorVersion, result.peerForeground = req.receiver(other)
	result.DisplayName = p.labelsFor(a, c, PeerNames{LocalNames: p.localNames().lookup(peer.Name, peer.Pin)}).DisplayName
	switch {
	case reviewer || asker:
		result.State = "accepted"
		if req.op == "request" {
			req.key, err = p.namedRequest(ctx, book, r, req.text)
			if err != nil {
				return none, err
			}
			if req.key != "" {
				r = book.Items[req.key]
				result.Created, result.Expires = r.Created, r.expires()
			}
		}
		if r.named() {
			result.State = "requested"
		}
		if req.writesMail() || req.op == "read" {
			if time.Now().UnixMilli() >= r.expires() {
				return none, errReviewUnavailable
			}
			return p.reviewExchange(ctx, req, result, book, r, path, peer, other)
		}
		result.Reused = req.op == "accept"
	case req.op == "preview":
		result.State = "available"
	case req.op == "accept":
		r.Accepted = time.Now().UnixMilli()
		if r.Accepted < r.Created || r.Accepted >= r.expires() {
			return none, errReviewUnavailable
		}
		r.B = &self
		book.Items[req.key] = r
		if err = entry.publish(ctx, p, a, result, path, book); err != nil {
			return none, err
		}
		result.State, result.Accepted, result.Expires = "accepted", r.Accepted, r.expires()
	}
	return result, nil
}
