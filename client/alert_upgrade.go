package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

var errAlertUpgradeMail = errors.New("the older listener is still running. Check alerts status with its original verified executable in this chat. With permission, use that version's alerts read for pending previews until more is false. Retry the approved receiver refresh with the new client only when the queue is clear. Do not turn alerts off")

// A live managed receiver from these releases uses the same checkpoint
// format. Adopt it only during an explicit receiver upgrade. No ordinary
// ready check, read or cold restart may adopt an old managed listener.
func (s alertState) knownUpgradeVersion() bool {
	switch s.Version {
	case "0.44.0", "0.45.0", "0.46.0", "0.47.0", "0.48.0", "0.49.0", "0.50.0", "0.51.0", "0.52.0", "0.53.0", "0.54.0", "0.55.0", "0.56.0", "0.57.0", "0.58.0", "0.59.0", "0.60.0", "0.61.0":
		return s.Version != version
	}
	return false
}

func (s alertState) upgradeSource() bool {
	return s.knownUpgradeVersion() && validID.MatchString(s.ID) && validID.MatchString(s.ManagedRun) &&
		s.Started > 0 && s.Started <= time.Now().UnixMilli()
}

func (p *Profile) liveAlertUpgrade(s alertState) bool {
	if !s.upgradeSource() || !p.running() || !p.alertRunning() {
		return false
	}
	held, err := p.probeLock(managedLockFile, os.O_RDONLY, false)
	return err == nil && held && p.resumeExact(startFile, s.ManagedRun) && p.resumeExact(readyFile, s.ManagedRun) &&
		p.resumeExact(connectorFile, s.Version+"/groups-7") && p.resumeExact(alertRequestFile, s.ID) &&
		p.resumeExact(alertResumeFile, p.resumeScope(s, s.ManagedRun)) && p.resumeExact(alertStateFile, s)
}

// Show that the original executable still owns the listener. This hint
// neither approves a handoff nor allows a new client to read previous mail.
func (p *Profile) previousListener(s alertState) string {
	if !s.upgradeSource() {
		return ""
	}
	if _, ok := p.listenerTarget(s); !ok || !p.liveAlertUpgrade(s) {
		return ""
	}
	return s.Version
}

// Called with the start and alert control locks. Do not probe the host or
// stop either component until the original reader has emptied the queue.
func (p *Profile) prepareAlertUpgrade(ctx context.Context, s alertState) (chatTarget, alertOptions, error) {
	t, ok := p.listenerTarget(s)
	var empty alertOptions
	if !ok || !p.liveAlertUpgrade(s) {
		return t, empty, errAlreadyAlerting
	}
	opt, err := p.resumeOptions(s, t)
	if err == errAlertResumeMail {
		return t, empty, errAlertUpgradeMail
	}
	if err != nil {
		return t, empty, errAlreadyAlerting
	}
	if s.RetryAt != 0 || s.RateLimitedUntil > time.Now().UnixMilli() || s.Result == "waiting_for_codex" ||
		s.Result == "queue_unconfirmed" && (s.Host != "codex" || s.LastFailure == nil || s.LastFailure.Stage != "wait") {
		return t, empty, errAlertUpgradeMail
	}
	if _, err := t.adapter(ctx); err != nil {
		return t, empty, err
	}
	requested := time.Now().UnixMilli()
	var h *alertHandoff
	if s.Preview == "text" {
		ids, digest, err := inboxIDs(filepath.Join(p.path, "inbox"))
		if err != nil || digest != s.Scanned {
			return t, empty, errAlertUpgradeMail
		}
		h = &alertHandoff{Run: s.ID, Requested: requested, Digest: digest, ids: ids}
	}
	if again, err := p.resumeOptions(s, t); err != nil || again != opt || ctx.Err() != nil || !p.liveAlertUpgrade(s) {
		return t, empty, errPreviewRefresh
	}
	opt.Resume, opt.Upgrade, opt.Handoff = "", p.resumeScope(s, s.ManagedRun), h
	return t, opt, nil
}

// Recheck under the new listener and owner locks. Never recreate a missing
// binding or turn an upgrade into an opt-in after a contact or host change.
func (p *Profile) verifyAlertUpgrade(opt alertOptions, t chatTarget) (*queueFailure, error) {
	prior, _ := p.alertState()
	if !prior.upgradeSource() || opt.ExpectedRun == "" || !p.liveManagedRun(opt.ExpectedRun) || opt.ExpectedRun == prior.ManagedRun ||
		p.resumeScope(prior, prior.ManagedRun) != opt.Upgrade || !p.resumeExact(alertResumeFile, opt.Upgrade) ||
		!p.resumeExact(alertStateFile, prior) || (prior.Preview == "text") != (opt.Handoff != nil) ||
		opt.Handoff != nil && opt.Handoff.Run != prior.ID {
		return nil, errPreviewRefresh
	}
	expected, err := p.savedSubscription(prior, t)
	expected.ExpectedRun, expected.Upgrade, expected.Handoff = opt.ExpectedRun, opt.Upgrade, opt.Handoff
	if err != nil || expected != opt {
		return nil, errPreviewRefresh
	}
	return prior.LastFailure, nil
}
