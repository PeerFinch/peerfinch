package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

var (
	errReviewForegroundBusy = errors.New("an existing receiver or another foreground review is using this identity. Keep that receiver unchanged")
	errReviewForegroundMode = errors.New("this pending message uses the regular receiver. Check the original delivery instead of sending a second copy")
	errReviewForegroundDone = errors.New("foreground review step finished")
)

func (e Entry) outboxDirection() string {
	if e.Foreground {
		return "review_foreground"
	}
	return "out"
}

// The endpoint lock excludes every existing receiver, including older versions.
// A second, invitation-specific lock identifies the only compatible peer. A
// crashed process cannot leave a valid lease, even if its filenames survive.
func foregroundLock(key string) string {
	return ".review-" + version + "-" + key + ".lock"
}

func (p *Profile) foregroundHeld(key string) bool {
	if !validHash.MatchString(key) {
		return false
	}
	// Keep the transport's read/write access check, but never treat a
	// concurrent status reader as the owner of this invitation.
	held, err := p.probeLock(foregroundLock(key), os.O_RDWR, false)
	return err == nil && held
}

func (s *foregroundReview) acquire(ctx context.Context) (func(), error) {
	lock, err := ownerLock(ctx, s.p.owner)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if err = s.p.followIdentity(); err != nil {
		return nil, err
	}
	if !s.compatiblePeer() {
		return nil, errReviewForegroundBusy
	}
	endpoint, err := s.p.endpointLock()
	if err != nil {
		return nil, errReviewForegroundBusy
	}
	if !s.asker {
		path := filepath.Join(s.p.path, ".review-port-"+s.read.key+".json")
		if info, e := os.Lstat(path); e == nil {
			if !info.Mode().IsRegular() || !privateAccountDir(info) || os.Remove(path) != nil {
				_ = endpoint.Close()
				return nil, errReviewData
			}
		} else if !os.IsNotExist(e) {
			_ = endpoint.Close()
			return nil, errReviewData
		}
	}
	lease, err := s.p.profileLock(foregroundLock(s.read.key))
	if err != nil {
		_ = endpoint.Close()
		return nil, errReviewForegroundBusy
	}
	return func() {
		// Remove the invitation-specific marker before giving up exclusivity.
		_ = lease.Close()
		_ = os.Remove(lease.Name())
		_ = endpoint.Close()
	}, nil
}

type foregroundReview struct {
	p            *Profile
	read         reviewRequest
	peer         Contact
	asker        bool
	original     reviewInvitation
	ctx          context.Context
	latest       reviewResult
	outgoing     Entry
	stop         string
	acknowledged bool
	recoverUntil time.Time
}

func (s *foregroundReview) compatiblePeer() bool {
	other := &Profile{path: memberPath(s.p.owner, s.peer.Name)}
	active := reviewRunning(other)
	if active == nil {
		return false
	}
	if !*active || other.foregroundHeld(s.read.key) {
		return true
	}
	// A peer may have closed its foreground call between the two probes.
	if active = reviewRunning(other); active != nil && !*active {
		return true
	}
	return false
}

func (p *Profile) runForegroundReview(parent context.Context, req reviewRequest) (out reviewResult, failure error) {
	var none reviewResult
	defer func() {
		if parent.Err() != nil {
			out = none
			failure = fmt.Errorf("%w: %w", errWriteCanceled, parent.Err())
		}
	}()
	if req.foreground <= 0 || req.foreground > 240*time.Second || req.wait != 0 || req.peer != "" || !validHash.MatchString(req.key) ||
		(req.op != "read" && req.op != "ask" && req.op != "answer") {
		return none, errReviewUsage
	}
	if p.owner == "" {
		return none, errFollowIdentity
	}
	ctx, stop := context.WithTimeout(parent, req.foreground)
	defer stop()
	// Never share mutable transport state with a receiver or an alert sink.
	p = &Profile{path: p.path, owner: p.owner, self: p.self, reviewOnly: ctx}
	for _, folder := range []string{"inbox", "sent", "outbox", "cancelled", "pending", "decisions"} {
		info, err := os.Lstat(filepath.Join(p.path, folder))
		if err != nil || !info.IsDir() || !privateAccountDir(info) {
			return none, errMembership
		}
	}
	read := reviewRequest{op: "read", key: req.key, foreground: req.foreground, questionOnly: req.questionOnly}
	initial, err := p.reviewAction(ctx, read)
	if err != nil {
		return none, err
	}
	if initial.State != "accepted" || initial.invitation == nil || initial.invitation.B == nil {
		return none, errReviewUnavailable
	}
	asker := initial.Role == "asker"
	if req.op == "ask" && (!asker || req.to != initial.Peer) || req.op == "answer" && (asker || initial.Question == nil || initial.Question.ID != req.parent) {
		return none, errReviewUnavailable
	}
	peer, err := p.get(initial.Peer)
	if err != nil || peer.Policy == Blocked {
		return none, errReviewUnavailable
	}
	expected := initial.invitation.A
	if asker {
		expected = *initial.invitation.B
	}
	if expected.Pin != hash(peer.Key) || expected.Name != peer.Name {
		return none, errReviewUnavailable
	}

	s := &foregroundReview{p: p, read: read, asker: asker, peer: peer, original: *initial.invitation}
	release, err := s.acquire(ctx)
	if err != nil {
		return none, err
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	reused := false
	if req.writesMail() {
		queued, err := p.reviewAction(ctx, req)
		if err != nil {
			return none, err
		}
		reused = queued.Reused
	}
	// The command's context also owns every listen, dial and handshake.
	s.ctx = ctx
	// Retry a lost acknowledgement even when this chat already has the body.
	if req.op == "read" && (asker && initial.Answer != nil || !asker && initial.Question != nil) {
		s.recoverUntil = time.Now().Add(500 * time.Millisecond)
	}
	err = s.run()
	stop()
	release()
	release = nil
	if parent.Err() != nil {
		return none, parent.Err()
	}
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return none, err
	}

	// Read final local evidence after releasing the endpoint, without
	// reporting our temporary connection as a running background receiver.
	if err = s.refresh(parent); err != nil {
		return none, err
	}
	result := s.latest
	result.Reused = reused
	result.ForegroundStatus = s.status()
	if result.ForegroundStatus == "" {
		result.ForegroundStatus = "timeout"
	}
	return result, nil
}

// Always revalidate the chat binding, both policies, active local pins,
// invitation stamps and this participant's own saved mail. The other
// participant's inbox, outbox, approvals and credentials are never opened.
func (s *foregroundReview) refresh(ctx context.Context) error {
	v, err := s.p.reviewAction(ctx, s.read)
	if err != nil {
		return err
	}
	r := v.invitation
	orig := s.original
	if v.State != "accepted" || v.Peer != s.peer.Name || r == nil || r.B == nil ||
		r.A != orig.A || *r.B != *orig.B || r.Created != orig.Created || r.Accepted != orig.Accepted ||
		orig.Question != "" && r.Question != orig.Question || orig.Answer != "" && r.Answer != orig.Answer {
		return errReviewUnavailable
	}
	s.original = *r
	v.Phase = v.reviewPhase()
	own := v.Question
	if !s.asker {
		own = v.Answer
	}
	s.outgoing = Entry{}
	if own != nil {
		e, ok := s.p.directRecord("sent", own.ID, s.peer.Name, hash(s.peer.Key))
		if !ok || own.Text != e.Message.Text || own.ReplyTo != e.Message.ReplyTo {
			return errReviewData
		}
		e.State = own.State
		if !e.Foreground && pendingReview(e.State) {
			return errReviewForegroundMode
		}
		s.outgoing = e
		receipt := s.p.sendOutput(e)
		v.Receipt = &receipt
	}
	s.latest = v
	return nil
}

// Keep local approval lookups inside this profile. Unknown metadata and
// redirects must fail before authorize or deliveryState can follow them.
func (p *Profile) reviewMetadataSafe(r reviewInvitation) bool {
	for _, id := range []string{r.Question, r.Answer} {
		if id == "" {
			continue
		}
		for _, folder := range []string{"pending", "decisions", "cancelled", "outbox"} {
			info, err := os.Lstat(p.file(folder, id))
			if !os.IsNotExist(err) && (err != nil || !info.Mode().IsRegular() || !privateAccountDir(info)) {
				return false
			}
		}
	}
	return true
}

// A foreground entry can only move while this exact invitation is
// usable. A cancellation by the other participant or a pruned book
// leaves the local receipt untouched. Never reactivate it using a new
// invitation between the same two profiles.
func (p *Profile) foregroundStopped(e Entry) string {
	m := e.Message
	now := time.Now().UnixMilli()
	if p.owner == "" || !p.directPair(e, "sent", m.ID, m.To, e.PeerFingerprint) || m.NamedReview || m.Created <= 0 || m.Created > now {
		return "interrupted"
	}
	if now-m.Created >= reviewRetention {
		return "expired"
	}
	a, err := loadOwner(p.owner)
	if err != nil {
		return "interrupted"
	}
	// Observe expired entries too, until the next book mutation prunes
	// them. This local read must not write to either profile.
	book, err := readReviewBook(filepath.Join(p.owner, reviewFile), a.ID, 0)
	if err != nil {
		return "interrupted"
	}
	self := chatOwner{p.self.Name, hash(p.card().Key)}
	peer := chatOwner{m.To, e.PeerFingerprint}
	for key, r := range book.Items {
		if r.B == nil || m.Created < r.Accepted || m.Created >= r.expires() {
			continue
		}
		question := r.Question == m.ID && m.ReplyTo == "" && r.A == self && *r.B == peer
		answer := r.Answer == m.ID && m.ReplyTo == r.Question && r.A == peer && *r.B == self
		if (!question && !answer) || !p.reviewMarkersMatch(r, key) {
			continue
		}
		if now >= r.expires() {
			return "expired"
		}
		return ""
	}
	return "interrupted"
}

func pendingReview(state string) bool {
	switch state {
	case "queued", "awaiting_peer", "awaiting_owner", "awaiting_receipt":
		return true
	}
	return false
}

func (s *foregroundReview) status() string {
	switch s.outgoing.State {
	case "awaiting_owner", "refused", "cancelled", "interrupted", "expired":
		return s.outgoing.State
	}
	if s.stop != "" {
		return s.stop
	}
	if pendingReview(s.outgoing.State) {
		return ""
	}
	if !s.acknowledged && time.Now().Before(s.recoverUntil) {
		return ""
	}
	switch s.latest.Phase {
	case "not_asked":
		return "not_asked"
	case "answer_received", "question_received", "answer_delivered":
		return "complete"
	}
	return ""
}

// Only the reviewer listens. The rendezvous is separate from localLink,
// contains just a loopback port, and cannot authorize any message.
// Cancellation can close the listener between checking an invitation and
// arming the next accept. A waiter reaching its deadline still needs its
// saved receipt. An unexpected closed socket remains an error.
func setReviewAcceptDeadline(ctx context.Context, listener *net.TCPListener) error {
	err := listener.SetDeadline(time.Now().Add(150 * time.Millisecond))
	if errors.Is(err, net.ErrClosed) && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (s *foregroundReview) run() error {
	ctx := s.ctx
	key := s.read.key
	dir := s.p.path
	if s.asker {
		dir = memberPath(s.p.owner, s.peer.Name)
	}
	path := filepath.Join(dir, ".review-port-"+key+".json")
	var listener *net.TCPListener
	for {
		if err := s.refresh(ctx); err != nil {
			return err
		}
		if s.status() != "" {
			return nil
		}
		if !s.compatiblePeer() {
			return errReviewForegroundBusy
		}
		var conn net.Conn
		var err error
		if s.asker {
			// A stale port alone must not cause even a loopback connection.
			other := &Profile{path: dir}
			if !other.foregroundHeld(key) {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(100 * time.Millisecond):
					continue
				}
			}
			var port int
			if info, e := os.Lstat(path); e == nil {
				if !info.Mode().IsRegular() || !privateAccountDir(info) || info.Size() > 8 {
					return errReviewData
				}
				if readJSON(path, &port) == nil && port > 0 && port <= 65535 {
					d := net.Dialer{Timeout: time.Second}
					conn, err = d.DialContext(ctx, "tcp4", "127.0.0.1:"+strconv.Itoa(port))
				}
			} else if !os.IsNotExist(e) {
				return errReviewData
			}
		} else {
			if listener == nil {
				listener, err = net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
				if err != nil {
					return err
				}
				defer listener.Close()
				closeOnCancel := context.AfterFunc(ctx, func() { _ = listener.Close() })
				defer closeOnCancel()
				if err = writeJSON(path, listener.Addr().(*net.TCPAddr).Port); err != nil {
					return err
				}
				defer os.Remove(path)
			}
			if err = setReviewAcceptDeadline(ctx, listener); err != nil {
				return err
			}
			conn, err = listener.Accept()
		}
		if err == nil && conn != nil {
			err = s.connected(conn)
			if errors.Is(err, errReviewForegroundDone) {
				return nil
			}
			if err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, context.DeadlineExceeded) {
				var networkError net.Error
				if !errors.As(err, &networkError) {
					return err
				}
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(45 * time.Millisecond):
		}
	}
}

func (s *foregroundReview) connected(conn net.Conn) error {
	defer conn.Close()
	closeOnCancel := context.AfterFunc(s.ctx, func() { _ = conn.Close() })
	defer closeOnCancel()
	// A general receiver cannot negotiate this ALPN, even on a recycled
	// port. The host's usual TLS 1.3 mutual pin verification is unchanged.
	cfg, err := pinnedPeerTLSConfig(s.p, s.peer.Card, s.asker, []string{"peerfinch-foreground/" + version})
	if err != nil {
		return err
	}
	phase, cancel := context.WithTimeout(s.ctx, 2*time.Second)
	tunnel, err := handshakePeerTLS(phase, conn, cfg, s.asker)
	cancel()
	if err != nil {
		return net.ErrClosed
	}
	other := &Profile{path: memberPath(s.p.owner, s.peer.Name)}
	if !other.foregroundHeld(s.read.key) {
		return net.ErrClosed
	}
	return runFramed(s.ctx, tunnel, s.p, s.peer, "local", linkFeatures{replies: true, foreground: s})
}

// A foreground transfer never enumerates the outbox, advertises a profile,
// processes a task or sends anything outside this exact reservation.
func (s *foregroundReview) offer(t *transfer) error {
	if err := s.refresh(s.ctx); err != nil {
		return err
	}
	if s.status() != "" {
		return errReviewForegroundDone
	}
	e := s.outgoing
	if t.outgoing.ID != "" || !pendingReview(e.State) {
		return nil
	}
	if !e.Foreground || s.p.checkQueueState(e) != "" || !s.validBody(e.Message, true) {
		return errReviewData
	}
	f := frame{Type: "offer", ID: e.Message.ID, Digest: e.Digest}
	if err := t.permit(f, "out"); err != nil {
		if errors.Is(err, errApproval) {
			if err = t.state(f, "awaiting_owner"); err != nil {
				return err
			}
			s.stop = "awaiting_owner"
			return errReviewForegroundDone
		}
		return err
	}
	t.outgoing = f
	return t.send(f)
}

func (s *foregroundReview) validBody(m Message, outgoing bool) bool {
	r := s.original
	id, parent, from, to := r.Question, "", r.A.Name, r.B.Name
	if s.asker != outgoing {
		id, parent, from, to = r.Answer, r.Question, to, from
	}
	return id != "" && m.ID == id && m.ReplyTo == parent && m.From == from && m.To == to &&
		m.Created >= r.started() && m.Created < r.expires() && m.Check == nil && !m.NamedReview &&
		len(m.Files) == 0 && validReviewText(m.Text, "")
}

func (s *foregroundReview) checkFrame(t *transfer, f frame) error {
	if err := s.refresh(s.ctx); err != nil {
		return err
	}
	id := s.original.Question
	if s.asker {
		id = s.original.Answer
	}
	switch f.Type {
	case "offer", "abort", "chunk", "finish":
		if id == "" || id != f.ID {
			return errProtocol
		}
		if f.Type == "chunk" && t.recv.Len()+len(f.Data) > maxReviewInput {
			return errProtocol
		}
		if f.Type == "finish" {
			m, err := parseEnvelope(t.recv.Bytes(), f, t.peer.Name, t.p.self.Name)
			if err != nil || !s.validBody(m, false) {
				return errProtocol
			}
		}
	case "ack", "refused", "ready", "wait":
		e := s.outgoing
		if !t.outgoing.same(f) || e.Message.ID != f.ID || e.Digest != f.Digest ||
			!e.Foreground || !pendingReview(e.State) || !s.validBody(e.Message, true) {
			return errProtocol
		}
		if f.Type == "wait" {
			s.stop = "awaiting_peer"
		}
	default:
		return errProtocol
	}
	return nil
}

// End a step only *after* writing its reply to the authenticated channel.
// Ordinary transfer.receive still persists approvals, refusals and receipts.
func (s *foregroundReview) sender(send func(frame) error) func(frame) error {
	return func(f frame) error {
		if err := send(f); err != nil {
			return err
		}
		switch f.Type {
		case "wait":
			s.stop = "awaiting_owner"
		case "refused":
			s.stop = "refused"
		case "ack":
			s.acknowledged = true
		}
		return nil
	}
}

// Report how to free a stopped retry without ever pruning an owner's mail.
// Only look at small queue records on a full, ordinary write. A scoped call
// cannot inspect other reviews. The stored direction keeps ordinary messages
// and their attachments out of the detailed check.
func (p *Profile) outboxFullError() error {
	if p.reviewOnly == nil {
		for i, id := range names(filepath.Join(p.path, "outbox")) {
			if i >= outboxLimit {
				break
			}
			var q Pending
			if !validID.MatchString(id) || !p.regularMessage("outbox", id) || readJSON(p.file("outbox", id), &q) != nil ||
				q.ID != id || q.Direction != "review_foreground" {
				continue
			}
			e, ok := p.verifiedMail("sent", id)
			if !ok || !e.Foreground || e.Message.To != q.Peer || e.Digest != q.Digest || e.State == "awaiting_receipt" {
				continue
			}
			if state := p.deliveryState(e); state == "expired" || state == "interrupted" {
				return errors.New("outbox full. Check stopped temporary reviews in follow-up and history. With owner permission, cancel a stopped sent ID to free space. Cancel cannot recall a delivery")
			}
		}
	}
	return errors.New("outbox full")
}
