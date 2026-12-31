package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const chunkSize = 10 << 10

var errProtocol = errors.New("invalid PeerFinch frame")

// Each direction has one active transfer. Only an opaque ID and commitment
// are exchanged before a peer accepts. The message is never sent over signaling.
type frame struct {
	Type   string `json:"type"`
	ID     string `json:"id"`
	Digest string `json:"digest"`
	Data   []byte `json:"data,omitempty"`
	Offset int64  `json:"offset,omitempty"`
}

func (f frame) as(t string) frame { return frame{Type: t, ID: f.ID, Digest: f.Digest} }
func (f frame) same(g frame) bool { return f.ID == g.ID && f.Digest == g.Digest }

type transfer struct {
	foreground         *foregroundReview
	namedReviews       bool
	checks             bool
	privateTasks       bool
	replies            bool
	names              nameExchange
	via                string
	txFile, rxFile     fileTransfer
	jobs               *packJobs
	packID             string
	hold               Message
	deferred           map[string]time.Time
	awaitingUpgrade    map[string]bool
	p                  *Profile
	peer               Contact
	incoming, outgoing frame
	lastWait           string
	recv               bytes.Buffer
	body               []byte
	deadline           time.Time
	send               func(frame) error
}

func (f linkFeatures) stream(p *Profile, peer Contact, via string, send func(frame) error) transfer {
	if f.foreground != nil {
		send = f.foreground.sender(send)
	}
	return transfer{
		p: p, peer: peer, via: via, send: send, foreground: f.foreground,
		namedReviews: f.namedReviews && via == "local",
		privateTasks: f.privateTasks, replies: f.replies, checks: f.checks && via == "local",
		names: nameExchange{enabled: f.names, signed: f.signedNames},
	}
}

func (t *transfer) supportsMessage(m Message) bool {
	if m.NamedReview && (!t.namedReviews || !t.replies || t.via != "local") {
		return false
	}
	return (m.Check == nil || t.checks && t.replies && t.via == "local") && (m.ReplyTo == "" || t.replies) && (t.privateTasks || !isPrivateTask(m.Text))
}

// Record the negotiated capability in local metadata. Keep it outside the
// message body and never offer ordinary reply actions for groups or tasks.
func (t *transfer) directReplies(m Message) bool {
	return t.replies && !strings.HasPrefix(m.Text, groupPrefix)
}

func (p *Profile) isCancelled(id string) bool {
	_, e := os.Stat(p.file("cancelled", id))
	return !os.IsNotExist(e)
}
func (p *Profile) undelivered(id string) (Entry, error) {
	var e Entry
	if !validID.MatchString(id) {
		return e, errProtocol
	}
	if readJSON(p.file("sent", id), &e) != nil || e.State == "delivered" {
		return e, errors.New("no undelivered message")
	}
	return e, nil
}

// Like a denial, an explicit cancellation can unpublish a parent or
// roster. Serialize it with guarded publication and re-read after waiting.
func (p *Profile) cancelByOwner(ctx context.Context, id string) error {
	e, err := p.undelivered(id)
	if err != nil {
		return err
	}
	if h, _, ok := parseGroup(e.Message.Text); ok && h.affectsDraft() {
		unlock, err := waitWriteLock(ctx, p.tryLockPending)
		if err != nil {
			return err
		}
		defer unlock()
		return p.cancel(id)
	}
	return p.cancelEntry(id, e)
}

func (p *Profile) cancel(id string) error {
	e, err := p.undelivered(id)
	if err != nil {
		return err
	}
	return p.cancelEntry(id, e)
}

func (p *Profile) cancelEntry(id string, e Entry) error {
	if e.Handoff != nil {
		return p.cancelLater(id)
	}
	// A cancellation cannot retract data already in flight. Keep the marker
	// separate from the entry so a simultaneous state update cannot erase it.
	if err := writeJSON(p.file("cancelled", id), true); err != nil {
		return err
	}
	_ = os.Remove(p.file("pending", id))
	_ = os.Remove(p.file("outbox", id))
	return nil
}
func (t *transfer) permit(f frame, direction string) error {
	c, err := t.p.get(t.peer.Name)
	if err != nil || !t.peer.Key.Equal(c.Key) {
		return errBlocked
	}
	return t.p.authorize(c.Name, f.ID, f.Digest, direction)
}
func (t *transfer) load(f frame, folder string) (Entry, []byte, error) {
	var e Entry
	if !validID.MatchString(f.ID) {
		return e, nil, errProtocol
	}
	if err := readJSON(t.p.file(folder, f.ID), &e); err != nil {
		return e, nil, err
	}
	if folder == "sent" && e.Foreground != (t.foreground != nil) {
		return e, nil, errBlocked
	}
	if s := t.foreground; s != nil && (e.PackID != "" || e.RelayReceipt || e.Historical ||
		e.PeerFingerprint != hash(t.peer.Key) || !s.validBody(e.Message, folder == "sent") ||
		folder == "inbox" && (e.Route != "local" || !e.Replies)) {
		return e, nil, errReviewData
	}
	if e.PeerFingerprint != "" && e.PeerFingerprint != hash(t.peer.Key) {
		return e, nil, errBlocked
	}
	body, err := json.Marshal(e.Message)
	from, to := t.p.self.Name, t.peer.Name
	if folder == "inbox" {
		from, to = to, from
	}
	if err != nil || validate(e.Message) != nil || e.Message.ID != f.ID || e.Message.From != from || e.Message.To != to || e.Digest != hash(body) || e.Digest != f.Digest {
		return e, nil, errProtocol
	}
	return e, body, nil
}
func (t *transfer) state(f frame, s string) error {
	e, _, err := t.load(f, "sent")
	if err != nil {
		return err
	}
	if e.State == s && (s != "awaiting_receipt" || e.Route == t.via && e.Replies == t.directReplies(e.Message)) {
		return nil
	}
	if e.State == "delivered" || t.p.isCancelled(f.ID) {
		return errBlocked
	}
	if s == "delivered" && e.State != "awaiting_receipt" {
		return errProtocol
	}
	if e.State == "awaiting_receipt" && s != "delivered" && s != "refused" && s != "awaiting_receipt" {
		return nil
	}
	e.State = s
	// A retry can collect a lost receipt on a different protocol. Record
	// support on the connection that sent the body, not the later ACK.
	if s == "awaiting_receipt" {
		e.Replies = t.directReplies(e.Message)
		e.Route = t.via
		e.RelayReceipt = t.packID != "" && originalBytes(e.Message) > 0
	} else if s != "delivered" {
		e.Replies = false
	}
	if err = writeJSON(t.p.file("sent", f.ID), e); err != nil {
		return err
	}
	if s == "delivered" {
		_ = os.Remove(t.p.file("outbox", f.ID))
	}
	return nil
}
func (t *transfer) offer() error {
	if t.foreground != nil {
		return t.foreground.offer(t)
	}
	if err := t.shareName(); err != nil {
		return err
	}
	if t.jobs != nil && t.jobs.sending {
		return nil
	}
	if t.outgoing.ID != "" {
		if time.Now().After(t.deadline) {
			return errors.New("receipt timeout")
		}
		return nil
	}
	queue := []Pending{}
	for _, id := range names(filepath.Join(t.p.path, "outbox")) {
		var q Pending
		if !validID.MatchString(id) || readJSON(t.p.file("outbox", id), &q) != nil || q.ID != id || q.Peer != t.peer.Name || q.Direction != "out" {
			continue
		}
		queue = append(queue, q)
	}
	sort.SliceStable(queue, func(i, j int) bool { return queue[i].FirstSeen < queue[j].FirstSeen })
	// Rotate after a pending offer. Each message needs an independent decision.
	for i, q := range queue {
		if q.ID == t.lastWait {
			queue = append(queue[i+1:], queue[:i+1]...)
			break
		}
	}
	for _, q := range queue {
		if t.awaitingUpgrade[q.Digest] {
			continue
		}
		if until, ok := t.deferred[q.ID]; ok && time.Now().Before(until) {
			continue
		}
		f := frame{Type: "offer", ID: q.ID, Digest: q.Digest}
		if err := t.permit(f, "out"); err != nil {
			if errors.Is(err, errApproval) {
				_ = t.state(f, "awaiting_owner")
			}
			continue
		}
		e, _, err := t.load(f, "sent")
		if err != nil || e.State == "delivered" {
			continue
		}
		// Do not offer an envelope a previous protocol cannot decode.
		// Keep ordinary messages moving while this one waits for a reconnect.
		if !t.supportsMessage(e.Message) {
			if err := t.state(f, "awaiting_peer_upgrade"); err != nil && !errors.Is(err, errBlocked) {
				return err
			}
			// Capabilities cannot change on this link. Avoid reloading a
			// multi-megabyte attachment every tick while the peer upgrades.
			if t.awaitingUpgrade == nil || len(t.awaitingUpgrade) >= outboxLimit {
				t.awaitingUpgrade = make(map[string]bool)
			}
			t.awaitingUpgrade[q.Digest] = true
			continue
		}
		if !t.p.groupOffer(e) || !t.p.rosterReady(e) {
			continue
		}
		t.outgoing = f
		t.deadline = time.Now().Add(2 * time.Minute)
		return t.send(f)
	}
	return nil
}
func (t *transfer) sendPart() error {
	if !t.hasData() {
		return nil
	}
	f := t.outgoing
	if s := t.foreground; s != nil {
		if err := s.refresh(s.ctx); err != nil {
			return err
		}
		if s.outgoing.Message.ID != f.ID || s.outgoing.Digest != f.Digest || !s.validBody(t.hold, true) || !pendingReview(s.outgoing.State) {
			return errReviewStopped
		}
	}
	if err := t.permit(f, "out"); err != nil {
		t.body = nil
		t.txFile.close()
		t.outgoing = frame{}
		if t.hold.ID == f.ID {
			t.hold = Message{}
		}
		return t.send(f.as("abort"))
	}
	if t.txFile.file != nil {
		return t.sendBinary()
	}
	n := min(chunkSize, len(t.body))
	if n > 0 {
		piece := f.as("chunk")
		piece.Data = t.body[:n]
		t.body = t.body[n:]
		return t.send(piece)
	}
	t.body = nil
	if t.hold.streamed() {
		t.outgoing = f.as("manifest")
		return t.send(t.outgoing)
	}
	return t.sendFinish()
}
func (t *transfer) sendFinish() error {
	f := t.outgoing
	if err := t.state(f, "awaiting_receipt"); err != nil {
		return err
	}
	return t.send(f.as("finish"))
}
func (t *transfer) receive(f frame) error {
	if t.foreground != nil {
		if err := t.foreground.checkFrame(t, f); err != nil {
			return err
		}
	}
	if f.Type == "profile" || f.Type == "profile-signed" {
		return t.receiveName(f)
	}
	if !validID.MatchString(f.ID) || !validHash.MatchString(f.Digest) || (f.Type != "chunk" && f.Type != "binary" && f.Type != "pack" && f.Data != nil) || (f.Type != "resume" && f.Offset != 0) {
		return errProtocol
	}
	switch f.Type {
	case "manifest":
		return t.manifest(f)
	case "resume":
		return t.resume(f)
	case "binary":
		if !t.incoming.same(f) {
			return errProtocol
		}
		return t.receiveBinary(f.Data)
	case "capacity":
		if !t.outgoing.same(f) || t.outgoing.Type != "manifest" {
			return errProtocol
		}
		t.hold = Message{}
		t.outgoing = frame{}
		if t.deferred == nil {
			t.deferred = map[string]time.Time{}
		}
		t.deferred[f.ID] = time.Now().Add(30 * time.Second)
		return t.state(f, "awaiting_storage")
	case "pack":
		if t.jobs == nil || !t.jobs.supported || !t.incoming.same(f) || t.incoming.Type != "offer" || len(f.Data) != 96 || t.permit(f, "in") != nil {
			return errProtocol
		}
		return t.receivePack(f)
	case "offer":
		if t.incoming.ID != "" || t.jobs != nil && t.jobs.receiving {
			return errProtocol
		}
		if e, _, err := t.load(f, "inbox"); err == nil && e.State == "received" {
			// A lost receipt is recovered without storing a second copy.
			if err := t.p.indexIncoming(e); err != nil {
				return err
			}
			if e.PackID != "" {
				if err := t.confirmSaved(e.PackID, e.Message); err != nil {
					return err
				}
			}
			return t.send(f.as("ack"))
		} else if !os.IsNotExist(err) {
			return errProtocol
		}
		if err := t.permit(f, "in"); err != nil {
			// A full review queue is temporary. Keep the original offer
			// retryable without accepting its body or creating a decision.
			// Foreground reviews require a saved request before reporting wait.
			if errors.Is(err, errApproval) || t.foreground == nil && errors.Is(err, errPendingFull) {
				return t.send(f.as("wait"))
			}
			return t.send(f.as("refused"))
		}
		t.incoming = f
		t.recv.Reset()
		return t.send(f.as("ready"))
	case "ready":
		if !t.outgoing.same(f) || t.outgoing.Type != "offer" {
			return errProtocol
		}
		if t.permit(f, "out") != nil {
			t.outgoing = frame{}
			return t.send(f.as("abort"))
		}
		e, body, err := t.load(f, "sent")
		if err != nil {
			return err
		}
		if !t.p.groupOffer(e) || !t.supportsMessage(e.Message) {
			t.outgoing = frame{}
			return t.send(f.as("abort"))
		}
		if t.jobs != nil && originalBytes(e.Message) > 0 {
			if handled, err := t.startPack(f, e.Message, body); handled {
				return err
			}
		}
		t.hold = e.Message
		t.outgoing = f
		t.body = body
		return nil
	case "chunk":
		if !t.incoming.same(f) || t.incoming.Type != "offer" || len(f.Data) < 1 || len(f.Data) > chunkSize || t.recv.Len()+len(f.Data) > MaxBody {
			return errProtocol
		}
		if err := t.permit(f, "in"); err != nil {
			return err
		}
		_, err := t.recv.Write(f.Data)
		return err
	case "finish":
		if !t.incoming.same(f) || t.permit(f, "in") != nil {
			return errProtocol
		}
		streaming := t.incoming.Type == "manifest"
		t.incoming = frame{}
		body := t.recv.Bytes()
		defer func() { t.recv = bytes.Buffer{} }()
		var m Message
		var failure error
		if streaming {
			m, failure = t.verifyStream(f)
		} else {
			m, failure = parseEnvelope(body, f, t.peer.Name, t.p.self.Name)
		}
		if failure != nil || streaming != m.streamed() || !t.supportsMessage(m) {
			return errProtocol
		}
		header, text, group := parseGroup(m.Text)
		unlock, err := t.p.lockIncoming(header)
		if err != nil {
			return err
		}
		if header.affectsDraft() {
			// The contact or approval can change while the index is busy.
			// Never request approval while holding the draft index.
			c, err := t.p.get(t.peer.Name)
			if err != nil || !c.Key.Equal(t.peer.Key) || c.Policy == Blocked || t.p.checkApproval(c, f.ID, f.Digest, "in", false) != nil {
				unlock()
				return errProtocol
			}
		}
		isRelay := t.packID != "" && originalBytes(m) > 0
		if _, err := os.Stat(t.p.file("inbox", f.ID)); !os.IsNotExist(err) {
			unlock()
			return errProtocol
		}
		entry := Entry{PackID: t.packID, PeerFingerprint: hash(t.peer.Key), Route: t.via, Message: m, Digest: f.Digest, State: "received", ReceivedAt: time.Now().UnixMilli(), RelayReceipt: isRelay}
		// Record how this device received a scoped question. Remote
		// message fields can never opt a reply into either transport.
		entry.Foreground = t.foreground != nil
		entry.Replies = t.directReplies(m)
		entry.Historical = group && header.Kind == "past"
		err = writeJSON(t.p.file("inbox", f.ID), entry)
		if err == nil && group {
			err = t.p.indexReceivedGroup(entry, header, text)
		}
		unlock()
		if err != nil {
			return err
		}
		// A retry of the original offer takes the receipt-only path above.
		// A local notification never gates the receipt or grants permission.
		if !entry.Historical && t.foreground == nil {
			t.p.notifyStored(t.peer, f.ID)
		}
		if isRelay {
			if err := t.confirmSaved(t.packID, m); err != nil {
				return err
			}
		}
		return t.send(f.as("ack"))
	case "ack":
		if !t.outgoing.same(f) || t.hasData() || t.outgoing.Type == "manifest" {
			return errProtocol
		}
		t.outgoing = frame{}
		t.hold = Message{}
		return t.state(f, "delivered")
	case "wait", "refused":
		if !t.outgoing.same(f) || t.outgoing.Type != "offer" {
			return errProtocol
		}
		t.outgoing = frame{}
		if f.Type == "wait" {
			t.lastWait = f.ID
			return t.state(f, "awaiting_peer")
		}
		if err := t.state(f, "refused"); err != nil {
			return err
		}
		_ = os.Remove(t.p.file("outbox", f.ID))
		return nil
	case "abort":
		if !t.incoming.same(f) {
			return errProtocol
		}
		t.incoming = frame{}
		if t.rxFile.file != nil {
			t.rxFile.close()
			t.p.discardBlob("in", f.ID)
		}
		t.recv = bytes.Buffer{}
		return nil
	default:
		return errProtocol
	}
}
