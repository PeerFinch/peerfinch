package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

var (
	errConfirmSendUse = errors.New("use as SELF confirm-send ID --show --lang en or zh for one held outgoing friend message")
	errConfirmSend    = errors.New("this command did not approve the message. Check the original ID and permissions with the owner. Do not retry automatically")
	errConfirmDialog  = errors.New("no approval recorded by the desktop dialog. Check the original ID with the owner. Do not retry automatically")
	errConfirmResult  = errors.New("approval may already be recorded. Check the original ID for delivery. Do not retry or resend")
)

// Only the selected outgoing message reaches the native owner dialog. Handles
// are bare, the friend fingerprint matches exchange show, and Expires is the
// original hold deadline in Unix milliseconds. No file path or bytes leave
// the client.
type sendDialog struct {
	Lang, Self, Peer, Fingerprint, ID, ReplyTo, Text, Filename, SHA256 string
	Size, Expires                                                      int64
}

// Only a normal send originally held for this private contact gets a marker.
// A later policy change can also put a free or automatic message on hold.
// Older receivers read the embedded Pending. The marker never travels in
// Message or appears in sent history, and grants no transfer permission.
type queuedOwnerSend struct {
	Pending
	OriginalHold string `json:"original_hold"`
}

func (p *Profile) ownerSendRecord(q Pending, owner, pin, policy string) queuedOwnerSend {
	data, _ := json.Marshal(struct {
		Pending
		Owner, Sender, Recipient, Policy string
	}{q, owner, hash(p.card().Key), pin, policy})
	return queuedOwnerSend{q, hash(data)}
}

func (p *Profile) sendQueueRecord(q Pending, e Entry, mode messageMode, policy string) any {
	if mode.chatSend && !mode.replyOnce && mode.follow == nil && p.ordinaryHeldSend(q, e) {
		owner := p.sendOwnerID()
		if pin, current := p.exactReplyContact(q.Peer); owner != "" && pin == e.PeerFingerprint && current == policy {
			return p.ownerSendRecord(q, owner, pin, policy)
		}
	}
	return outboxRecord(q, e.Message.Text, e.PeerFingerprint)
}

func (p *Profile) ordinaryHeldSend(q Pending, e Entry) bool {
	m := e.Message
	return p.owner != "" && q.Direction == "out" && q.Peer != "me" && p.self.Name != "me" &&
		p.directPair(e, "sent", q.ID, q.Peer, e.PeerFingerprint) && e.Digest == q.Digest &&
		e.State == "awaiting_owner" && e.ReceivedAt == 0 && e.Route == "" && !e.Replies &&
		!e.RelayReceipt && e.PackID == "" && e.Handoff == nil && !e.Foreground &&
		!m.NamedReview && m.Check == nil && m.Created == q.FirstSeen && len(m.Files) <= 1
}

// Keep the full key fingerprints and host selection for comparison even
// though the owner sees only the friend fingerprint from exchange show.
type sendHold struct {
	pendingSelection
	account, sender, session string
}

func (p *Profile) sendOwnerID() string {
	if p == nil || p.owner == "" || p.reviewOnly != nil || !handle.MatchString(p.self.Name) {
		return ""
	}
	dir, err := accountDirectory(false)
	if err != nil || dir != p.owner || memberPath(dir, p.self.Name) != p.path ||
		checkMemberPath(p.path) != nil || !p.exchangeIdentityValid() {
		return ""
	}
	var owner ownerAccount
	if exchangeRecord(filepath.Join(dir, "account.json"), MaxBody+8192, &owner) != nil || owner.validate() != nil {
		return ""
	}
	self, local := owner.find(p.self.Name)
	if !local || !self.Key.Equal(p.card().Key) {
		return ""
	}
	return owner.ID
}

func (p *Profile) currentSendHold(ctx context.Context, id string) (sendHold, bool) {
	t, state := inspectChat("")
	if ctx.Err() != nil || state != sessionNone && state != sessionSingle {
		return sendHold{}, false
	}
	owner := p.sendOwnerID()
	if owner == "" {
		return sendHold{}, false
	}
	q, ok := p.pendingSelection(id)
	if !ok || q.Direction != "out" || q.policy != Send && q.policy != Both ||
		time.Since(time.UnixMilli(q.FirstSeen)) >= 24*time.Hour || t.verifyExchangeBinding(p) != nil {
		return sendHold{}, false
	}
	if pin, policy := p.exactReplyContact(q.Peer); pin != q.pin || policy != q.policy {
		return sendHold{}, false
	}
	var queued queuedOwnerSend
	if exchangeRecord(p.file("outbox", id), 1024, &queued) != nil ||
		queued != p.ownerSendRecord(q.Pending, owner, q.pin, q.policy) || ctx.Err() != nil {
		return sendHold{}, false
	}
	return sendHold{q, owner, hash(p.card().Key), t.digest()}, true
}

// Reject unknown or ambiguous fields as well as changed body bytes. Only
// the selected record and its optional, immediate parent can be opened.
func (p *Profile) sendMail(folder, id string, h sendHold) (Entry, bool) {
	var e Entry
	if exchangeRecord(p.file(folder, id), MaxBody+8192, &e) != nil ||
		!p.directPair(e, folder, id, h.Peer, h.pin) || validate(e.Message) != nil ||
		e.Message.Created <= 0 || e.Message.NamedReview || e.Message.Check != nil || e.Foreground || e.Handoff != nil {
		return Entry{}, false
	}
	data, err := json.Marshal(e.Message)
	return e, err == nil && hash(data) == e.Digest
}

// Large files have a separate private snapshot and a table of per-block
// hashes. Check both against the committed manifest, without reopening share.
func (p *Profile) sendSnapshotValid(ctx context.Context, m Message) bool {
	if ok, err := followDirExists(filepath.Join(p.path, "blobs")); err != nil || !ok {
		return false
	}
	a := m.Files[0]
	var note blobNote
	if exchangeRecord(p.notePath("out", m.ID), 1024, &note) != nil ||
		note != (blobNote{ID: m.ID, Direction: "out", Size: a.Size}) {
		return false
	}
	paths := [...]string{p.indexPath(m.ID), p.blobPath("out", m.ID)}
	var before [len(paths)]os.FileInfo
	for i, path := range paths {
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || !privateAccountDir(st) {
			return false
		}
		before[i] = st
	}
	index, err := p.readIndex(m)
	if err != nil {
		return false
	}
	f, err := p.openSnapshot("out", m)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	block := make([]byte, blockSize)
	for left := a.Size; left > 0; {
		chunk := block[:min(left, int64(len(block)))]
		if ctx.Err() != nil || len(index) < sha256.Size {
			return false
		}
		if _, err := io.ReadFull(f, chunk); err != nil {
			return false
		}
		sum := sha256.Sum256(chunk)
		if !bytes.Equal(sum[:], index[:sha256.Size]) {
			return false
		}
		_, _ = h.Write(chunk)
		index = index[sha256.Size:]
		left -= int64(len(chunk))
	}
	for i, path := range paths {
		st, err := os.Lstat(path)
		if err != nil || !os.SameFile(before[i], st) || !privateAccountDir(st) ||
			st.Size() != before[i].Size() || !st.ModTime().Equal(before[i].ModTime()) {
			return false
		}
	}
	return len(index) == 0 && hex.EncodeToString(h.Sum(nil)) == a.SHA256 && ctx.Err() == nil
}

type sendSelection struct {
	hold           sendHold
	dialog         sendDialog
	parentDigest   string
	parentReceived int64
}

func (p *Profile) selectHeldSend(ctx context.Context, id, lang string) (sendSelection, bool) {
	h, ok := p.currentSendHold(ctx, id)
	if !ok {
		return sendSelection{}, false
	}
	e, ok := p.sendMail("sent", id, h)
	if !ok || !p.ordinaryHeldSend(h.Pending, e) {
		return sendSelection{}, false
	}
	m := e.Message
	ids := map[string]bool{id: true}
	var s sendSelection
	if m.ReplyTo != "" {
		ids[m.ReplyTo] = true
		if _, err := os.Lstat(p.file("sent", m.ReplyTo)); !os.IsNotExist(err) {
			return sendSelection{}, false
		}
		root, ok := p.sendMail("inbox", m.ReplyTo, h)
		if !ok || root.ReceivedAt <= 0 || root.ReceivedAt > h.FirstSeen ||
			!p.exactReplyApproved(root, h.Peer, "in", h.policy == Both) {
			return sendSelection{}, false
		}
		s.parentDigest, s.parentReceived = root.Digest, root.ReceivedAt
	}
	if !p.outsideReviews(ctx, ids) {
		return sendSelection{}, false
	}
	s.hold = h
	s.dialog = sendDialog{
		Lang: lang, Self: m.From, Peer: h.Peer, Fingerprint: h.pin[:24],
		ID: id, ReplyTo: m.ReplyTo, Text: m.Text,
		Expires: time.UnixMilli(h.FirstSeen).Add(24 * time.Hour).UnixMilli(),
	}
	if len(m.Files) != 0 {
		if m.streamed() && !p.sendSnapshotValid(ctx, m) {
			return sendSelection{}, false
		}
		file := e.view().Files[0]
		s.dialog.Filename, s.dialog.Size, s.dialog.SHA256 = file.Name, file.Size, file.SHA256
	}
	latest, ok := p.currentSendHold(ctx, id)
	return s, ok && latest == h
}

// Use the same ordering as a send. Never wait for one lock while holding
// the others, or hold any lock while the owner responds to the dialog.
func (p *Profile) trySendDecisionLocks() (func(), error) {
	var held []*os.File
	release := func() {
		for i := len(held) - 1; i >= 0; i-- {
			_ = held[i].Close()
		}
	}
	for _, lock := range []struct {
		profile *Profile
		name    string
	}{{&Profile{path: p.owner}, ".members.lock"}, {p, ".outbox.lock"}, {p, ".contacts.lock"}} {
		f, err := lock.profile.openProfileLock(lock.name, os.O_RDWR)
		if err != nil {
			release()
			return nil, err
		}
		held = append(held, f)
	}
	unlock, err := p.tryLockPending()
	if err != nil {
		release()
		return nil, err
	}
	return func() { unlock(); release() }, nil
}

func (p *Profile) approveHeldSend(ctx context.Context, shown sendSelection) error {
	unlock, err := waitWriteLock(ctx, p.trySendDecisionLocks)
	if err != nil {
		return errConfirmSend
	}
	defer unlock()
	fresh, ok := p.selectHeldSend(ctx, shown.dialog.ID, shown.dialog.Lang)
	if !ok || fresh != shown {
		return errConfirmSend
	}
	// Syncing the draft can take time. Recheck the pending request and
	// deadlines immediately before publishing, never replacing a decision.
	published := false
	err = p.writeDecisionLocked(Decision{fresh.hold.Pending, "approve"}, func(tmp, path string) error {
		h, ok := p.currentSendHold(ctx, shown.dialog.ID)
		deadline, limited := ctx.Deadline()
		if !ok || h != fresh.hold || ctx.Err() != nil || !limited || !time.Now().Before(deadline) {
			return errConfirmSend
		}
		if err := os.Link(tmp, path); err != nil {
			return err
		}
		published = true
		return nil
	})
	if err != nil {
		if published {
			return errConfirmResult
		}
		return errConfirmSend
	}
	return nil
}

func (p *Profile) confirmSendCommand(ctx context.Context, args []string, out io.Writer) error {
	return p.confirmSend(ctx, args, out, showSendDialog)
}

// The CLI always uses the native dialog. Supplying it directly here lets
// tests exercise the transaction without a mutable hook or input channel.
func (p *Profile) confirmSend(ctx context.Context, args []string, out io.Writer, show func(context.Context, sendDialog) (bool, error)) error {
	if len(args) != 4 || !validID.MatchString(args[0]) || args[1] != "--show" || args[2] != "--lang" ||
		args[3] != "en" && args[3] != "zh" || out == nil || show == nil {
		return errConfirmSendUse
	}
	ctx, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	selected, ok := p.selectHeldSend(ctx, args[0], args[3])
	if !ok {
		return errConfirmSend
	}
	ctx, cancel := context.WithDeadline(ctx, time.UnixMilli(selected.dialog.Expires))
	defer cancel()
	if ctx.Err() != nil {
		return errConfirmSend
	}
	yes, err := show(ctx, selected.dialog)
	if err != nil || ctx.Err() != nil {
		return errConfirmDialog
	}
	if h, ok := p.currentSendHold(ctx, args[0]); !ok || h != selected.hold {
		return errConfirmSend
	}
	state := "left_pending"
	if yes {
		if err := p.approveHeldSend(ctx, selected); err != nil {
			return err
		}
		state = "approved"
	}
	receipt := struct {
		State string `json:"state"`
		ID    string `json:"id"`
	}{state, selected.dialog.ID}
	body, _ := json.Marshal(receipt)
	body = append(body, '\n')
	if n, err := out.Write(body); err != nil || n != len(body) {
		if yes {
			return errConfirmResult
		}
		return errConfirmSend
	}
	return nil
}
