package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The receiver continues accepting files during a listener-only upgrade. A
// fresh startup normally ignores all existing IDs. Only an explicit refresh
// of the same text subscription may continue from an earlier ID snapshot.
// No preview cursor, task grant, message body or model response is copied.
var errPreviewScanning = errors.New("new arrivals are still being indexed. The listener is still on. Check alerts status in this chat, read pending previews, then retry the refresh")

type alertHandoff struct {
	Run       string
	Requested int64
	Deferred  []string `json:",omitempty"`
	Digest    string
	ids       []string
}

func inboxIDs(dir string) ([]string, string, error) {
	rows, err := os.ReadDir(dir)
	if err != nil {
		return nil, "", err
	}
	ids := make([]string, 0, len(rows))
	h := sha256.New()
	for _, f := range rows {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || !f.Type().IsRegular() || !validID.MatchString(id) {
			continue
		}
		ids = append(ids, id)
		// ReadDir is ordered, and every included ID has exactly 32 bytes.
		h.Write([]byte(id))
	}
	return ids, hex.EncodeToString(h.Sum(nil)), nil
}

// Called with the alert control lock. If a delivery won the race, the old
// listener keeps its run and all unread pages. After the snapshot, any later
// deliveries will be new to the replacement, even before its first poll.
func (p *Profile) prepareAlertHandoff(old alertState, next *alertOptions) error {
	if old.previewMode() != "text" || next.Preview != "text" {
		return nil
	}
	if _, ok := p.listenerTarget(old); !ok || next.From != old.From || next.Pin != old.Pin {
		return errPreviewRefresh
	}
	if err := p.checkPreviewRefresh(old, *next); err != nil {
		return err
	}
	requested := time.Now().UnixMilli()
	ids, digest, err := inboxIDs(filepath.Join(p.path, "inbox"))
	if err != nil {
		return errPreviewRefresh
	}
	s, active := p.alertState()
	if !active || s.ID != old.ID || s.Session != old.Session || s.Host != old.Host || s.From != old.From || s.Pin != old.Pin || s.previewMode() != "text" {
		return errPreviewRefresh
	}
	h := &alertHandoff{Run: s.ID, Requested: requested, Digest: digest, ids: ids}
	if s.Scanned != "" {
		if digest != s.Scanned || len(s.Deferred) != 0 && s.Names != next.Names {
			return errPreviewScanning
		}
	} else if err := p.checkLegacyScan(s, *next, h); err != nil {
		return err
	}
	if err := p.checkPreviewRefresh(old, *next); err != nil {
		return err
	}
	next.Handoff = h
	return nil
}

// Pre-checkpoint releases only retained a tail of the queue. Never replay
// an old message from timestamps. If a fresh local receipt could still be
// waiting for its first scan, keep the running listener and ask for a retry.
func (p *Profile) checkLegacyScan(s alertState, o alertOptions, h *alertHandoff) error {
	if len(h.ids) == 0 {
		return nil
	}
	if s.Started <= 0 {
		return errPreviewRefresh
	}
	account, err := p.members()
	if err != nil {
		return errPreviewRefresh
	}
	groups := make(map[string]*groupState)
	// Old listeners had no explicit checkpoint. Only recent ordinary
	// receipts can race an active poll. A task awaiting its roster, however,
	// can stay unresolved for the lifetime of the original subscription.
	cutoff := time.Now().Add(-alertCoalesce).UnixMilli()
	var settled int64
	if s.Arrivals > int64(len(s.Recent)) && len(s.Recent) > 0 {
		if last, ok := p.checkArrival(account, o, s.Recent[len(s.Recent)-1]); ok {
			settled = last.received
		}
	}
	for _, id := range h.ids {
		if slices.Contains(s.Recent, id) {
			continue
		}
		f, err := os.Lstat(p.file("inbox", id))
		if err != nil {
			return errPreviewRefresh
		}
		if f.ModTime().UnixMilli() < s.Started {
			continue
		}
		a, ok := p.checkArrival(account, o, id)
		if !ok || a.received < s.Started {
			continue
		}
		if a.files == 0 {
			show, wait := p.checkTaskArrival(id, a.peer, groups)
			if wait {
				// A verified original sender is necessary but not sufficient. Until
				// the group's roster and task record match, this is only an ID to
				// recheck, never a cue, preview, permission or runnable assignment.
				if len(h.Deferred) >= alertBacklog || s.Names != o.Names {
					return errPreviewScanning
				}
				h.Deferred = append(h.Deferred, id)
			}
			if !show {
				continue
			}
		}
		if a.received >= cutoff && a.received > settled {
			return errPreviewScanning
		}
	}
	return nil
}

// Use the same private stdin pipe as the host target. Keep the startup JSON
// bounded and stream only fixed-width, sorted local IDs, one per inbox file.
func (h *alertHandoff) writeIDs(w io.Writer) error {
	if h == nil {
		return nil
	}
	b := bufio.NewWriter(w)
	for _, id := range h.ids {
		if _, err := b.WriteString(id); err != nil {
			return err
		}
	}
	return b.Flush()
}

func (h *alertHandoff) readIDs(r io.Reader) error {
	b := bufio.NewReader(r)
	digest := sha256.New()
	var raw [32]byte
	var last string
	for {
		_, err := io.ReadFull(b, raw[:])
		if err == io.EOF {
			break
		}
		if err != nil || !validID.Match(raw[:]) {
			return errPreviewRefresh
		}
		id := string(raw[:])
		if id <= last {
			return errPreviewRefresh
		}
		last = id
		h.ids = append(h.ids, id)
		digest.Write(raw[:])
	}
	if hex.EncodeToString(digest.Sum(nil)) != h.Digest {
		return errPreviewRefresh
	}
	return nil
}

func (p *Profile) resumeArrivals(index *arrivalIndex, o alertOptions, target chatTarget, state *alertState) error {
	h := o.Handoff
	var prior alertState
	if readJSON(filepath.Join(p.path, alertStateFile), &prior) != nil || !validID.MatchString(h.Run) || h.Run != prior.ID ||
		o.Mode != "on" || o.Preview != "text" || prior.previewMode() != "text" ||
		prior.Host != target.Host || prior.Session != target.digest() || prior.From != o.From || prior.Pin != o.Pin {
		return errPreviewRefresh
	}
	// Only the foreground process can prepare a handoff. Do not inherit tasks
	// or a stale run's preview cursor. Revalidate unresolved roster posts using
	// the new listener's contact policy on its first poll.
	// With unchanged name visibility, the original owner-approved listener
	// covers the gap. Begin eligibility at the local snapshot, never at the
	// beginning of the old run. A changed scope gets normal fresh semantics.
	if prior.Names == "on" && o.Names == "on" && prior.Started > 0 && h.Requested >= prior.Started && h.Requested <= state.Started {
		state.Started = h.Requested
	}
	index.seen = make(map[string]bool, len(h.ids))
	for _, id := range h.ids {
		index.seen[id] = true
	}
	index.scanned = h.Digest
	deferred := prior.Deferred
	if prior.Scanned == "" {
		deferred = h.Deferred
	}
	for _, id := range deferred {
		if index.seen[id] && !slices.Contains(index.waiting, id) && len(index.waiting) < alertBacklog {
			index.waiting = append(index.waiting, id)
		}
	}
	h.ids = nil
	return nil
}
