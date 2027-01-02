package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const alertRecheckFile = ".alerts-recheck.json"

var errAlertRecheck = errors.New("could not recheck this chat's queue. Check alerts status here. Do not resend the notice or replace the listener")

// A refresh asks the live observer to probe its own executable. A replacement
// process could pick a different binary, drop run-scoped permissions or miss
// arrivals. Bind the request to one exact failure and one reader, without
// copying any preview IDs into the request.
func (s alertState) recheckKey() string {
	data, _ := json.Marshal(s)
	return hash(data)
}

func (p *Profile) canRecheck(s alertState, t chatTarget) bool {
	now := time.Now().UnixMilli()
	if s.Host != "codex" || s.Version != version || s.Preview != "text" || s.Result != "queue_unconfirmed" ||
		s.Started <= 0 || s.LastAttempt < s.Started || s.LastFailure == nil || s.LastFailure.Stage != "wait" ||
		s.LastFailure.At < s.LastAttempt || s.LastFailure.At > now || s.Attempts <= s.Notices || s.Notices < 0 ||
		s.RetryAt != 0 || s.RateLimitedUntil > now || s.Arrivals <= 0 || !p.resumeExact(alertStateFile, s) {
		return false
	}
	// The same binding, pin, wake and complete cursor checks as a restart.
	// No background receiver is started and no saved state is consumed.
	_, err := p.resumeOptions(s, t)
	_, active := p.alertState()
	return err == nil && active && p.hasRunID(alertRequestFile, s.ID) && p.resumeExact(alertStateFile, s)
}

// Called under .alerts-control.lock. A failed probe leaves the original
// listener and all its diagnostics intact. A stale request is inert.
func (p *Profile) recheckAlerts(ctx context.Context, s alertState, target chatTarget, out io.Writer) error {
	if err := p.checkPreviewRefresh(s, alertOptions{Preview: "text"}); err != nil {
		return err
	}
	if ctx.Err() != nil || !p.canRecheck(s, target) {
		return errAlertRecheck
	}
	path := filepath.Join(p.path, alertRecheckFile)
	request := s.recheckKey() + randomID()
	if err := writeJSON(path, request); err != nil {
		return err
	}
	defer os.Remove(path)
	wait, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for {
		select {
		case <-wait.Done():
			return errAlertRecheck
		case <-time.After(55 * time.Millisecond):
			pending := p.resumeValue(alertRecheckFile) == request
			fresh, active := p.alertState()
			if !active || fresh.ID != s.ID || fresh.Version != version {
				return errAlertRecheck
			}
			if fresh.Result == "ready" && fresh.Attempts == s.Attempts {
				if _, ok := p.listenerTarget(fresh); !ok {
					return errAlertRecheck
				}
				return p.printAlertStatus(out, fresh.ID)
			}
			if !pending || fresh.recheckKey() != s.recheckKey() {
				return errAlertRecheck
			}
		}
	}
}

// Only the observer writes its checkpoint. Never emit a cue here. A fresh
// queue --help confirms capability only, so retain last_failure, attempt and
// success times and counts, and the original run and preview cursor.
func (p *Profile) probeUnconfirmed(ctx context.Context, s *alertState, target chatTarget, adapter chatAdapter, save func() error) error {
	request := p.resumeValue(alertRecheckFile)
	if request == "" || adapter.recheck == nil {
		return nil
	}
	if nonce, ok := strings.CutPrefix(request, s.recheckKey()); !ok || !validID.MatchString(nonce) {
		return nil
	}
	defer func() {
		if p.resumeValue(alertRecheckFile) == request {
			_ = os.Remove(filepath.Join(p.path, alertRecheckFile))
		}
	}()
	if !p.canRecheck(*s, target) || adapter.recheck(ctx) != nil || ctx.Err() != nil ||
		!p.canRecheck(*s, target) || p.resumeValue(alertRecheckFile) != request {
		return nil
	}
	s.Result = "ready"
	return save()
}
