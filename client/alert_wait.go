package main

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Only a CLI in the verified, named text chat can read a preview by waiting.
// Start with a clean window. No reader locks are held while sending or waiting.
func (p *Profile) previewBeforeWait(seconds waitSeconds) alertState {
	before, pending := p.previewAtWait(seconds)
	if pending {
		return alertState{}
	}
	return before
}

// Staged waits can annotate an exact new answer alongside older mail.
// Remember a pending window even if another reader clears it during the wait.
func (p *Profile) previewAtWait(seconds waitSeconds) (alertState, bool) {
	if seconds != 0 {
		if s, ok := p.activeReplyReader(); ok && p.connectorVersion() == version {
			if w, err := p.previewWindow(s); err == nil && !w.overflow && w.file == "" {
				return s, len(w.ids) > 0
			}
		}
	}
	return alertState{}, false
}

// Avoid loading attachment contents or resolving group events in the observer.
func (p *Profile) plainWaitAnswer(id string) bool {
	return p.waitAnswerCandidate(id, false)
}

// A check answer can defer one cue, but must never become an ordinary reply.
func (p *Profile) waitAnswerCandidate(id string, includeChecks bool) bool {
	var row previewReceipt
	if !p.regularMessage("inbox", id) || readJSON(p.file("inbox", id), &row) != nil {
		return false
	}
	m := row.Message
	return row.Replies && !row.Historical && !row.Foreground && row.Handoff == nil && !m.NamedReview &&
		(m.Check == nil || includeChecks && row.Route == "local" && m.Check.Verdict != "") &&
		len(m.Files) == 0 && validID.MatchString(m.ReplyTo) && !strings.HasPrefix(m.Text, groupPrefix) &&
		p.directParent("sent", m.ReplyTo, m.From, row.Pin)
}

// A failed or partial write leaves every preview pending. Once written, the
// receipt is final even if the optional cursor commit fails or races a reader.
func writeWaitOutput(out io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if n, err := out.Write(data); err != nil {
		return err
	} else if n != len(data) {
		return io.ErrShortWrite
	}
	return nil
}

func (p *Profile) writeWaitReply(ctx context.Context, out io.Writer, before alertState, pin string, result SendOutput) error {
	if err := writeWaitOutput(out, result); err != nil {
		return err
	}
	r := result.ReplyWait.Reply
	if r != nil && len(r.Filenames) == 0 && r.From == result.To && r.ReplyTo == result.ID {
		p.commitWaitReply(ctx, before, pin, *r)
	}
	return nil
}

func (p *Profile) commitWaitReply(ctx context.Context, before alertState, pin string, r questionReply) {
	if r.ReplyRef != p.previewRef(pin, r.ID) {
		return
	}
	p.commitWaitPreview(ctx, before, r.From, pin, r.ID, "", false, func(s alertState) bool {
		return p.verifiedWaitReply(s, pin, r)
	})
}

func (p *Profile) verifiedWaitReply(s alertState, pin string, r questionReply) bool {
	if !p.plainWaitAnswer(r.ID) {
		return false
	}
	// A standalone wait can target other kinds of saved mail. Only an
	// ordinary question qualifies. Project out attachment bytes first.
	if !p.regularMessage("sent", r.ReplyTo) {
		return false
	}
	if _, files, ok := p.mailSummary("sent", r.ReplyTo); !ok || files {
		return false
	}
	q, ok := p.directRecord("sent", r.ReplyTo, r.From, pin)
	if !ok || len(q.Message.Files) > 0 || q.State != "delivered" || !q.Replies ||
		q.Handoff != nil || q.Foreground || q.Message.Check != nil || q.Message.NamedReview || q.Message.ReplyTo != "" {
		return false
	}
	if !p.matchesWaitPreview(s, r) {
		return false
	}
	// Identity comes from the pinned pair and both message IDs. Reject even
	// an exact ID if its verified receipt changed while writing the result.
	answer, ok := p.directRecord("inbox", r.ID, r.From, pin)
	return ok && answer.Message.Text == r.Text
}

// Only the single new arrival in the same bound chat can be covered by a
// successful foreground read. Never skip a page, pre-existing mail or a
// second message. Each reader must independently verify its own result.
func (p *Profile) commitWaitPreview(ctx context.Context, before alertState, from, pin, id, stagedQuestion string, pending bool, matches func(alertState) bool) {
	if before.ID == "" || (before.From != "" || before.Pin != "") && (before.From != from || before.Pin != pin) {
		return
	}
	// An answer may beat the first scan or its durable status write. Allow
	// a slow scan and one bounded checkpoint retry on Windows. No locks
	// are held here. Staged waits can also annotate a simultaneous answer.
	// The first new arrival need not be the one that just reached stdout.
	deadline := time.Now().Add(3 * alertPoll)
	for {
		var state alertState
		if ctx.Err() != nil || readJSON(filepath.Join(p.path, alertStateFile), &state) != nil || state.ID != before.ID {
			return
		}
		if state.Arrivals != before.Arrivals && (stagedQuestion == "" || slices.Contains(state.Recent, id)) {
			break
		}
		if time.Now().After(deadline) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(25 * time.Millisecond):
		}
	}
	// Retry only brief contention. A successful stdout write is final.
	// Recheck the whole binding and unread window after taking the locks.
	lockCtx, cancel := context.WithTimeout(ctx, alertPoll/2)
	unlock, err := waitWriteLock(lockCtx, p.tryReplyLocks)
	cancel()
	if err != nil {
		return
	}
	defer unlock()
	s, ok := p.activeReplyReader()
	if !ok || s.Started != before.Started || s.Arrivals <= before.Arrivals ||
		p.resumeScope(s, s.ManagedRun) != p.resumeScope(before, before.ManagedRun) || p.connectorVersion() != version {
		return
	}
	w, err := p.previewWindow(s)
	base := s.Arrivals - int64(len(s.Recent))
	if err != nil || w.overflow || w.file != "" || !slices.Contains(w.ids, id) || before.Arrivals < base {
		return
	}
	if pending {
		// Require the entire original ID prefix and a new occurrence. No
		// cursor advance, even if the earlier messages were just read.
		if stagedQuestion == "" || before.Arrivals-int64(len(before.Recent)) != base ||
			!slices.Equal(before.Recent, s.Recent[:before.Arrivals-base]) || slices.Contains(before.Recent, id) {
			return
		}
	} else if w.cursor.Through < before.Arrivals {
		return
	}
	// Another wait may have consumed an earlier scan in this same tail.
	// Keep its cursor. Only a staged hint may follow that advance.
	single := !pending && w.cursor.Through == before.Arrivals && s.Attempts == before.Attempts && len(w.ids) == 1
	if (!single && stagedQuestion == "") || !matches(s) {
		return
	}
	original := w.cursor
	if single {
		w.cursor.advance(1)
	} else if !p.noteStagedReturn(s, &w, from, pin, stagedQuestion, id) {
		return
	}
	if !p.resumeExact(alertStateFile, s) {
		// A host notification can finish while checking a batch. Recheck
		// one display hint only. Never retry a cursor advance or output.
		if stagedQuestion == "" || !pending && s.Arrivals-before.Arrivals < 2 || ctx.Err() != nil {
			return
		}
		next, ok := p.activeReplyReader()
		if !ok || !stagedNoticeCompleted(s, next) || p.connectorVersion() != version {
			return
		}
		fresh, err := p.previewWindow(next)
		if err != nil || fresh.overflow || fresh.file != "" || fresh.cursor != original || !slices.Equal(fresh.ids, w.ids) ||
			!matches(next) || !p.noteStagedReturn(next, &fresh, from, pin, stagedQuestion, id) || !p.resumeExact(alertStateFile, next) {
			return
		}
		w = fresh
	}
	if (original.Through > before.Arrivals || pending && original.Through > 0) && !p.resumeExact(".alerts-seen.json", original) {
		return
	}
	if ctx.Err() != nil || !p.hasRunID(alertRequestFile, s.ID) {
		return
	}
	_ = publishJSON(filepath.Join(p.path, ".alerts-seen.json"), w.cursor, replaceAlertCheckpoint)
}

// Verify the same reference and policy exposed by the bound preview.
// Matching is read-only. A cursor commit requires a clean window too.
func (p *Profile) matchesWaitPreview(s alertState, r questionReply) bool {
	o := alertOptions{Mode: "on", Preview: "text", Names: "on", From: s.From, Pin: s.Pin}
	page, _, err := p.previewPage(o, []string{r.ID}, true)
	if err != nil || len(page.Messages) != 1 {
		return false
	}
	p.reviewAlerts(&page)
	m := page.Messages[0]
	return m.received >= s.Started && m.ReplyPolicy == Free && m.ReplyRef == r.ReplyRef &&
		m.ReplyTo == r.ReplyTo && m.From == r.From && m.Text == r.Text
}

// A late preview carries a local reference, not an inbox ID. Let only the
// same named text chat match a verified answer from this question's page.
// Reading a page never advances its preview cursor. Check the local arrival
// timestamp, since the other device's clock may be ahead or behind ours.
func (p *Profile) attachReplyRefs(ctx context.Context, peer, pin, question string, h *History) {
	if len(h.Messages) == 0 || len(h.Messages) > 20 || pin == "" || !validID.MatchString(question) {
		return
	}
	s, ok := p.activeReplyReader()
	if !ok || (s.From != "" || s.Pin != "") && (s.From != peer || s.Pin != pin) || p.connectorVersion() != version {
		return
	}
	var matches []int
	for i := range h.Messages {
		if ctx.Err() != nil {
			return
		}
		m := &h.Messages[i]
		if m.From != peer || m.To != p.self.Name || m.ReplyTo != question || !m.Replies ||
			len(m.Files) != 0 || !p.plainWaitAnswer(m.ID) {
			continue
		}
		r := questionReply{ID: m.ID, From: peer, ReplyTo: question, ReplyRef: p.previewRef(pin, m.ID), Text: m.Text}
		if p.matchesWaitPreview(s, r) {
			matches = append(matches, i)
		}
	}
	if len(matches) == 0 {
		return
	}
	live, ok := p.activeReplyReader()
	if !ok || live.Started != s.Started || p.resumeScope(live, live.ManagedRun) != p.resumeScope(s, s.ManagedRun) || ctx.Err() != nil {
		return
	}
	// A page can span a change of policy or connector. The listener
	// alone does not establish that this peer is still free to message.
	c, err := p.get(peer)
	if err != nil || c.Policy != Free || hash(c.Key) != pin || p.connectorVersion() != version {
		return
	}
	for _, i := range matches {
		m := &h.Messages[i]
		m.ReplyRef = p.previewRef(pin, m.ID)
	}
	h.Source += " Show each answer once per reply_ref across waits and alerts. Match the saved id by reply_ref, never by text."
}
