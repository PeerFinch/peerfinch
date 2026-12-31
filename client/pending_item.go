package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

var errPendingItem = errors.New("cannot verify this pending request. Check the original ID and current status before deciding")

type pendingSelection struct {
	Pending
	pin, policy string
}

// A terminal decision may survive alongside its pending file after a crash.
// Check both paths for this ID without enumerating the queue.
func (p *Profile) pendingSelection(id string) (pendingSelection, bool) {
	if !validID.MatchString(id) || p.checkFollowFolders() != nil {
		return pendingSelection{}, false
	}
	for _, folder := range []string{"pending", "decisions", "cancelled"} {
		if ok, err := followDirExists(filepath.Join(p.path, folder)); err != nil || !ok {
			return pendingSelection{}, false
		}
	}
	var q Pending
	info := approvalMetadata(p.file("pending", id), &q)
	if info == nil || !privateAccountDir(info) || q.ID != id || !validHash.MatchString(q.Digest) ||
		!handle.MatchString(q.Peer) || q.Peer == p.self.Name || q.Direction != "in" && q.Direction != "out" ||
		q.FirstSeen <= 0 || q.FirstSeen > time.Now().UnixMilli() {
		return pendingSelection{}, false
	}
	c, err := p.get(q.Peer)
	if err != nil || c.Policy == Blocked || c.Key.Equal(p.card().Key) {
		return pendingSelection{}, false
	}
	absent := []string{"inbox", "cancelled", "decisions"}
	if q.Direction == "in" {
		absent = append(absent, "sent", "outbox")
	} else if sent, err := os.Lstat(p.file("sent", id)); err != nil || !sent.Mode().IsRegular() || !privateAccountDir(sent) {
		return pendingSelection{}, false
	}
	for _, folder := range absent {
		if _, err := os.Lstat(p.file(folder, id)); !os.IsNotExist(err) {
			return pendingSelection{}, false
		}
	}
	return pendingSelection{q, hash(c.Key), c.Policy}, true
}

func (p *Profile) pendingItem(ctx context.Context, id string, out io.Writer) error {
	selected, ok := p.pendingSelection(id)
	if !ok || ctx.Err() != nil {
		return errPendingItem
	}
	e, err := p.pendingMessage(selected.Pending)
	if err != nil {
		return errPendingItem
	}
	if selected.Direction == "out" && (e.Message.From != p.self.Name || e.PeerFingerprint != selected.pin ||
		e.Message.Created <= 0 || e.ReceivedAt != 0 || e.Handoff != nil || e.State != "awaiting_owner" ||
		!e.Foreground && p.checkQueueState(e) != "") {
		return errPendingItem
	}
	row := p.approvalRow(selected.Pending, e, time.Now())
	if row.Review != nil && row.Review.ReplyTo != e.Message.ReplyTo {
		return errPendingItem
	}
	// A large outgoing attachment can take time to verify. Check the same
	// offer and contact again before releasing any part of the result.
	if ctx.Err() != nil || p.checkChatChoice() != nil {
		return errPendingItem
	}
	if latest, ok := p.pendingSelection(id); !ok || latest != selected || ctx.Err() != nil {
		return errPendingItem
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(row)
}
