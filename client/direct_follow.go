package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var errFollowQuestion = errors.New("follow_up_to requires an explicit @handle, a verified incoming answer ID to your own delivered plain text question and a self-contained new question. No message queued. Check the original thread and permission before sending")

// The previous two digests bind the local edge to the exact question and
// answer. Nothing in this record belongs to the transmitted Message.
type followOrigin struct{ answer, question, answerDigest, questionDigest string }

func (p *Profile) followPlain(e Entry, completed bool) bool {
	if strings.TrimSpace(e.Message.Text) == "" || len(e.Message.Files) != 0 || e.Message.Check != nil || e.Message.NamedReview ||
		e.Handoff != nil || e.Foreground || e.Historical {
		return false
	}
	if e.Message.From == p.self.Name {
		return e.Message.ReplyTo == "" && (!completed || e.Replies && e.State == "delivered")
	}
	return e.Replies && e.State == "received" && validID.MatchString(e.Message.ReplyTo)
}

// Legacy invitations can look like ordinary local mail. Check the two
// bounded books once per operation, including damaged or expired markers.
func (p *Profile) outsideReviews(ctx context.Context, ids map[string]bool) bool {
	if p.owner == "" {
		return true
	}
	dir := filepath.Join(p.owner, reviewMailDir)
	if exists, err := followDirExists(dir); err != nil {
		return false
	} else if exists {
		for id := range ids {
			if ctx.Err() != nil {
				return false
			}
			if _, err := os.Lstat(filepath.Join(dir, id)); !os.IsNotExist(err) {
				return false
			}
		}
	}
	a, err := p.members()
	if err != nil {
		return false
	}
	book, err := p.activeReviews(a.ID, time.Now().UnixMilli())
	if err != nil {
		return false
	}
	for _, r := range book.Items {
		_, q := ids[r.Question]
		_, a := ids[r.Answer]
		if q || a {
			return false
		}
	}
	return true
}

func (p *Profile) followRecord(folder, id, peer, pin string) (Entry, bool) {
	e, ok := p.smallDirectRecord(folder, id, peer, pin)
	return e, ok && p.followPlain(e, true)
}

const maxDirectRecord = MaxText*6 + 8192

func (p *Profile) smallDirectRecord(folder, id, peer, pin string) (Entry, bool) {
	other := "sent"
	if folder == "sent" {
		other = "inbox"
	}
	if !validID.MatchString(id) {
		return Entry{}, false
	}
	// Do not choose one side of an ambiguous ID or decode large attachments.
	if _, err := os.Lstat(p.file(other, id)); !os.IsNotExist(err) {
		return Entry{}, false
	}
	if st, err := os.Lstat(p.file(folder, id)); err != nil || !st.Mode().IsRegular() || st.Size() > maxDirectRecord {
		return Entry{}, false
	}
	return p.directRecord(folder, id, peer, pin)
}

func (p *Profile) queueFollowQuestion(ctx context.Context, in SendInput) (Entry, error) {
	id := string(in.FollowUpTo)
	if !validID.MatchString(id) || strings.HasPrefix(in.Text, groupPrefix) {
		return Entry{}, errFollowQuestion
	}
	unlock, err := waitWriteLock(ctx, p.tryReplyLocks)
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	return p.queueFollowLocked(ctx, in, "")
}

// Caller holds the regular reply locks. A ready question additionally pins
// the identity that the asking chat had confirmed before waiting for input.
func (p *Profile) queueFollowLocked(ctx context.Context, in SendInput, expected string) (Entry, error) {
	peer := strings.TrimPrefix(in.To, "@")
	id := string(in.FollowUpTo)
	pin, err := p.receivedPin(peer)
	if err != nil || expected != "" && expected != pin {
		return Entry{}, errFollowQuestion
	}
	if fi, err := os.Lstat(filepath.Join(p.path, "sent")); err != nil || !fi.IsDir() {
		return Entry{}, errFollowQuestion
	}
	reply, ok := p.followRecord("inbox", id, peer, pin)
	if !ok {
		return Entry{}, errFollowQuestion
	}
	question, ok := p.followRecord("sent", reply.Message.ReplyTo, peer, pin)
	if !ok || p.isCancelled(question.Message.ID) || !p.outsideReviews(ctx, map[string]bool{id: true, question.Message.ID: true}) {
		return Entry{}, errFollowQuestion
	}
	origin := followOrigin{id, question.Message.ID, reply.Digest, question.Digest}
	return p.queueMessageMode(peer, pin, in.Text, "", func(string) ([]Attachment, error) {
		if ctx.Err() != nil {
			return nil, errWriteCanceled
		}
		return nil, nil
	}, 0, messageMode{follow: &origin, chatSend: true, asked: in.WaitForReply > 0})
}

// The receipt writer, including older versions, can rewrite the entire sent
// entry. Keep the relationship separately, scoped by BOTH local identities.
func (p *Profile) followLinkDir(pin string) string {
	return filepath.Join(p.path, ".follow-links-"+hash([]byte(hash(p.card().Key)+"/"+pin)))
}
func (p *Profile) followLinkProof(pin, digest string, origin followOrigin) string {
	data, _ := json.Marshal([]string{hash(p.card().Key), pin, digest, origin.answer, origin.question, origin.answerDigest, origin.questionDigest})
	return hash(data)
}
func (p *Profile) saveFollowLink(e Entry, origin followOrigin) (string, error) {
	dir := p.followLinkDir(e.PeerFingerprint)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", errFollowQuestion
	}
	if exists, err := followDirExists(dir); err != nil || !exists {
		return "", errFollowQuestion
	}
	path := filepath.Join(dir, e.Message.ID+"-"+origin.answer+"-"+origin.question+".json")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return "", errFollowQuestion
	}
	if err := writeJSON(path, p.followLinkProof(e.PeerFingerprint, e.Digest, origin)); err != nil {
		return "", errFollowQuestion
	}
	return path, nil
}

// Names supply candidate edges. Read proofs only for the chosen component.
// An interrupted pre-publication write without a sent entry has no effect.
func (p *Profile) localFollowLinks(ctx context.Context, pin string, index map[string]directThreadRow, parents map[string]string, ambiguous map[string]bool) (map[string]string, error) {
	dir := p.followLinkDir(pin)
	if exists, err := followDirExists(dir); err != nil {
		return nil, errThreadLookup
	} else if !exists {
		return nil, nil
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, errThreadLookup
	}
	// A surviving reply to a missing question rules out an interrupted
	// pre-publication write. Its earlier rounds must not look complete.
	for _, parent := range parents {
		if parent != "" {
			if _, present := index[parent]; !present {
				ambiguous[parent] = true
			}
		}
	}
	links := make(map[string]string)
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name, ok := strings.CutSuffix(file.Name(), ".json")
		child, pair, cut := strings.Cut(name, "-")
		answer, question, _ := strings.Cut(pair, "-")
		if !ok || !cut || !validID.MatchString(child) {
			continue
		}
		if _, ok := index[child]; !ok {
			if _, err := os.Lstat(p.file("sent", child)); ambiguous[child] || !os.IsNotExist(err) {
				ambiguous[answer], ambiguous[question] = true, true
			}
			continue
		}
		if !validID.MatchString(answer) || !validID.MatchString(question) || index[child].folder != "sent" || parents[child] != "" || parents[answer] != question {
			ambiguous[question] = true
			ambiguous[child], ambiguous[answer], ambiguous[parents[child]] = true, true, true
			continue
		}
		links[child], parents[child] = answer, answer
	}
	return links, nil
}

func (p *Profile) validFollowLink(pin, child, answer, question string, index map[string]directThreadRow) bool {
	if index[answer].folder != "inbox" || index[question].folder != "sent" {
		return false
	}
	path := filepath.Join(p.followLinkDir(pin), child+"-"+answer+"-"+question+".json")
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() != 66 {
		return false
	}
	data, err := os.ReadFile(path)
	origin := followOrigin{answer, question, index[answer].digest, index[question].digest}
	return err == nil && string(data) == `"`+p.followLinkProof(pin, index[child].digest, origin)+`"`
}
