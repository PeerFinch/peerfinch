package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// The same wire check can represent a file or a staged selection. Keep its
// origin only in this login's private account. An old reader can still verify
// the original message, delivery receipts and approvals without this record.
const stagedCheckFolder = ".staged-checks-v1"

var errStagedRecord = errors.New("could not save the local staged review reference. Nothing queued")

func (p *Profile) stagedCheckPath(id string, create bool) (string, error) {
	owner, err := accountDirectory(false)
	if err != nil || owner != p.owner || !validID.MatchString(id) {
		return "", errStagedRecord
	}
	dir := filepath.Join(owner, stagedCheckFolder)
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", errStagedRecord
		}
	}
	if ok, err := followDirExists(dir); err != nil || !ok {
		return "", errStagedRecord
	}
	return filepath.Join(dir, hash([]byte(id))+".json"), nil
}

// Call only for a verified original question. The stamp covers its complete
// message and both pinned local keys in the original direction. It conveys
// neither permission nor proof that a reviewer inspected the changes.
func (p *Profile) stagedCheckStamp(m Message, pin string) (string, error) {
	if m.Check == nil || m.ReplyTo != "" || (m.From != p.self.Name && m.To != p.self.Name) {
		return "", errStagedRecord
	}
	peer, from, to := m.To, hash(p.card().Key), pin
	if m.To == p.self.Name {
		peer, from, to = m.From, to, from
	}
	a, err := p.members()
	if err != nil || checkMemberPath(p.path) != nil || p.followReviewPolicies(a, chatOwner{Name: peer, Pin: pin})[0] == "" {
		return "", errStagedRecord
	}
	body, err := json.Marshal(m)
	if err != nil {
		return "", errStagedRecord
	}
	return hash([]byte("PeerFinch staged check v1\n" + a.ID + from + to + hash(body))), nil
}

func (p *Profile) recordStagedCheck(q Entry) (string, error) {
	stamp, err := p.stagedCheckStamp(q.Message, q.PeerFingerprint)
	if err != nil {
		return "", err
	}
	path, err := p.stagedCheckPath(q.Message.ID, true)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) || writeJSON(path, stamp) != nil {
		return "", errStagedRecord
	}
	return path, nil
}

// A missing, inaccessible or stale record leaves a normal unclassified
// check. Never infer its kind from the text, a retry or a reply.
func (p *Profile) isStagedQuestion(q Message, pin string) bool {
	path, err := p.stagedCheckPath(q.ID, false)
	var saved string
	if err != nil || exchangeRecord(path, 128, &saved) != nil {
		return false
	}
	stamp, err := p.stagedCheckStamp(q, pin)
	return err == nil && saved == stamp
}
