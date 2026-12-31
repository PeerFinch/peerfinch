package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

var errAlertFiles = errors.New("cannot verify this file preview in the current chat. Do not substitute another message or file")

// Retain the verified contact and receipt only while preparing a named page.
// The review classifier can still withdraw this candidate before output.
type previewFileMatch struct {
	pin, digest, policy string
}

type alertFileResult struct {
	From  string     `json:"from"`
	ID    string     `json:"id"`
	Files []FileView `json:"files"`
}

// The first half locates a single receipt by inbox ID without inspecting
// unrelated mail. The second binds the original receipt and policy.
// This reference grants no permission and cannot be used as a reply ID.
func fileLocator(scope, id string) string {
	return hash([]byte("PeerFinch local file\n" + scope + "/" + id))[:32]
}

func (p *Profile) filePreviewScope(s alertState) string {
	return p.resumeScope(s, s.ManagedRun) + "/" + strconv.FormatInt(s.Started, 10)
}

func (p *Profile) attachFileRefs(page *previewPage, s alertState) {
	if s.Version != version || s.Started <= 0 || (s.From == "") != (s.Pin == "") {
		return
	}
	scope := p.filePreviewScope(s)
	for i := range page.Messages {
		m := &page.Messages[i]
		f := m.file
		if f == nil || m.received < s.Started {
			continue
		}
		key := fileLocator(scope, m.reviewID)
		m.FileRef = "file:" + key + hash([]byte(key + "/" + f.pin + "/" + f.digest + "/" + f.policy + "/" + strconv.FormatInt(m.received, 10)))[:32]
	}
}

// Called under the same control lock as alerts read. Reuse its exact
// visibility checks without advancing the cursor or processing any offers.
func (p *Profile) alertFiles(ctx context.Context, ref string, out io.Writer) error {
	key, ok := strings.CutPrefix(ref, "file:")
	if !ok || !validHash.MatchString(key) {
		return errAlertFiles
	}
	s, ok := p.activeReplyReader()
	if !ok {
		return errAlertFiles
	}
	scope := p.filePreviewScope(s)
	ids, err := p.sentMailIDs("inbox")
	if err != nil {
		return errAlertFiles
	}
	var id string
	for _, candidate := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if validID.MatchString(candidate) && fileLocator(scope, candidate) == key[:32] {
			if id != "" {
				return errAlertFiles
			}
			id = candidate
		}
	}
	if id == "" || !p.readInRun(s, id) {
		return errAlertFiles
	}
	o := alertOptions{Mode: "on", Preview: "text", Names: "on", From: s.From, Pin: s.Pin}
	page, _, err := p.previewPage(o, []string{id}, true)
	if err != nil || len(page.Messages) != 1 {
		return errAlertFiles
	}
	p.reviewAlerts(&page)
	p.attachFileRefs(&page, s)
	m := page.Messages[0]
	if m.file == nil || m.FileRef != ref {
		return errAlertFiles
	}
	// Verify only the selected saved message. Inline metadata comes from its
	// immutable snapshot. A streamed receipt already contains size and hash.
	e, ok := p.directRecord("inbox", id, m.From, m.file.pin)
	if !ok || e.Digest != m.file.digest || e.ReceivedAt != m.received || e.Foreground || e.Handoff != nil || len(e.Message.Files) == 0 {
		return errAlertFiles
	}
	result := alertFileResult{From: m.From, ID: id, Files: e.view().Files}
	if err := ctx.Err(); err != nil {
		return err
	}
	live, ok := p.activeReplyReader()
	if !ok || p.filePreviewScope(live) != scope {
		return errAlertFiles
	}
	c, err := p.get(m.From)
	if err != nil || c.Policy != m.file.policy || hash(c.Key) != m.file.pin {
		return errAlertFiles
	}
	return json.NewEncoder(out).Encode(result)
}
