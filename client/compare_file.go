package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

var (
	errCompareFileUse    = errors.New("use as SELF compare-file @PEER --approved with sent_id, reply_id and one relative file in JSON on stdin")
	errCompareFileOutput = errors.New("could not return the file comparison")
)

type compareFileInput struct {
	SentID  string `json:"sent_id"`
	ReplyID string `json:"reply_id"`
	File    string `json:"file"`
}

// Only the caller chooses a path. Neither the sender's staging area nor a
// filename, path or instruction in saved mail can select a workspace file.
func (p *Profile) compareFileCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) != 2 || args[1] != "--approved" || in == nil {
		return errCompareFileUse
	}
	peer, exact := strings.CutPrefix(args[0], "@")
	if !exact || !handle.MatchString(peer) || peer == p.self.Name || peer == "me" {
		return errCompareFileUse
	}
	chat, _ := inspectChat("")
	const limit = 4096
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	var input compareFileInput
	fields := strictInputFields(data, limit, &input)
	if err != nil || len(fields) != 3 || !fields.only("sent_id", "reply_id", "file") ||
		!validID.MatchString(input.SentID) || !validID.MatchString(input.ReplyID) || input.SentID == input.ReplyID ||
		!validHandoffPaths([]string{input.File}) {
		return errCompareFileUse
	}
	if out == nil {
		return errCompareFileOutput
	}
	state := compareSelectedFile(input.File, func() (compareFilePair, bool) {
		return p.fileReplyPair(ctx, chat, peer, input)
	})
	if json.NewEncoder(out).Encode(map[string]string{"state": state}) != nil {
		return errCompareFileOutput
	}
	return nil
}

// Keep the selected records and permissions fixed across the workspace read.
// A byte match says nothing about whether the friend actually read the file.
type compareFilePair struct {
	pin, policy, sentRoute, replyRoute  string
	sentDigest, replyDigest, fileDigest string
	receivedAt                          int64
}

func compareSelectedFile(name string, verify func() (compareFilePair, bool)) string {
	before, ok := verify()
	if !ok {
		return "unavailable"
	}
	_, files, err := handoffSnapshot([]string{name}, "")
	if err != nil || len(files) != 1 {
		return "unavailable"
	}
	if after, ok := verify(); !ok || before != after {
		return "unavailable"
	}
	if before.fileDigest == files[0].SHA256 {
		return "same_bytes"
	}
	return "different_bytes"
}

func (p *Profile) compareFileActor(chat chatTarget) bool {
	current, session := inspectChat("")
	dir, err := accountDirectory(false)
	return err == nil && p.owner == dir && p.path == memberPath(dir, p.self.Name) &&
		(session == sessionNone || session == sessionSingle) && current.digest() == chat.digest() &&
		checkMemberPath(p.path) == nil && p.exchangeIdentityValid() && chat.verifyExchangeBinding(p) == nil
}

func (p *Profile) fileReplyPair(ctx context.Context, chat chatTarget, peer string, input compareFileInput) (compareFilePair, bool) {
	var none compareFilePair
	if ctx.Err() != nil || !p.compareFileActor(chat) {
		return none, false
	}
	// Check just the directories that hold this pair, without listing mail
	// or opening another contact's records.
	for _, folder := range []string{"sent", "inbox", "contacts", "decisions", "pending", "outbox", "cancelled"} {
		if exists, err := followDirExists(filepath.Join(p.path, folder)); err != nil || !exists {
			return none, false
		}
	}
	pin, policy := p.exactReplyContact(peer)
	if pin == "" || !p.outsideReviews(ctx, map[string]bool{input.SentID: true, input.ReplyID: true}) {
		return none, false
	}
	r, ok := p.exactReplyText("inbox", input.ReplyID, peer, pin)
	if !ok || r.Message.ReplyTo != input.SentID || r.ReceivedAt <= 0 || !p.exactReplyApproved(r, peer, "in", policy == Both) {
		return none, false
	}
	if task, _ := taskFileLabel(r.Message.Text); task != "" {
		return none, false
	}
	// A digest covers the message, not duplicate or unknown receipt fields.
	// Require the writer's unambiguous encoding on both selected records.
	var receipt Entry
	if exchangeRecord(p.file("inbox", input.ReplyID), maxDirectRecord, &receipt) != nil || !reflect.DeepEqual(receipt, r) {
		return none, false
	}
	if _, err := os.Lstat(p.file("inbox", input.SentID)); !os.IsNotExist(err) {
		return none, false
	}
	// A new revision may itself reply to an earlier comment. Only inspect
	// this send and its selected reply, never traverse the previous round.
	var sent verifiedMailReader
	q, ok := sent.read(p, "sent", input.SentID)
	m := q.Message
	if !ok || !p.directPair(q, "sent", input.SentID, peer, pin) ||
		q.State != "delivered" || !q.Replies || q.ReceivedAt != 0 || q.Handoff != nil || q.Foreground ||
		m.Created <= 0 || m.ReplyTo == input.ReplyID || m.Check != nil || m.NamedReview || len(m.Files) != 1 || m.streamed() {
		return none, false
	}
	// Reuse the exact buffer just verified, including the file bytes.
	if encoded, err := json.Marshal(q); err != nil || !bytes.Equal(sent.raw, encoded) {
		return none, false
	}
	// A file send can have a prepaid relay receipt. Only incoming transfers
	// can carry a pack ID. No delivery route is contacted for this lookup.
	if q.PackID != "" || q.RelayReceipt != (q.Route == "prepaid") ||
		!slices.Contains([]string{"", "local", "direct", "relay", "prepaid"}, q.Route) {
		return none, false
	}
	if task, _ := taskFileLabel(m.Text); task != "" || !p.exactReplyApproved(q, peer, "out", policy != Free) {
		return none, false
	}
	selected := compareFilePair{
		pin: pin, policy: policy, sentRoute: q.Route, replyRoute: r.Route,
		sentDigest: q.Digest, replyDigest: r.Digest, fileDigest: q.view().Files[0].SHA256, receivedAt: r.ReceivedAt,
	}
	if key, mode := p.exactReplyContact(peer); key != pin || mode != policy || !p.compareFileActor(chat) || ctx.Err() != nil {
		return none, false
	}
	return selected, true
}
