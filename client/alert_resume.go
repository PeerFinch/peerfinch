package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Older clients leave .alerts-enabled behind even on an intentional stop.
// Bind the exact subscription to the managed receiver's run as well. Neither
// a chat identity nor a saved listener status alone is permission to resume.
const alertResumeFile = ".alerts-resume.json"
const alertResumeAttempt = ".alerts-resuming.json"

var errAlertResume = errors.New("no verified interrupted listener for this chat. Check alerts status and the receiver. Do not enable different settings automatically")
var errAlertResumeMail = errors.New("cannot confirm that the interrupted preview queue is empty. No settings changed. Ask the owner before checking saved mail or replacing the listener")

func (p *Profile) resumeValue(file string) string {
	path := filepath.Join(p.path, file)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256 {
		return ""
	}
	var value string
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &value) != nil {
		return ""
	}
	return value
}

func (p *Profile) resumeReceiver() string {
	id := p.resumeValue(startFile)
	if !validID.MatchString(id) || p.resumeValue(readyFile) != id || p.resumeValue(connectorFile) != connectorMarker {
		return ""
	}
	return id
}

// A cold start deliberately uses the old markers alone to carry the
// interrupted scope. A live operation must additionally prove that the
// current managed child holds the exclusive lock for this same run.
func (p *Profile) liveManagedRun(id string) bool {
	if id == "" || p.resumeValue(startFile) != id {
		return false
	}
	path := filepath.Join(p.path, managedLockFile)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return exclusiveHolder(f) && p.resumeReceiver() == id
}

// A local checksum detects incomplete or altered settings. Authorization still
// requires both live profile keys, the original host binding and the run lock.
func (p *Profile) resumeScope(s alertState, receiver string) string {
	data, _ := json.Marshal([]string{receiver, p.self.Name, hash(p.card().Key), s.Version, s.ID, s.ManagedRun, s.Host, s.Session, s.Lang, s.From, s.Pin, s.Names, s.Preview})
	return hash(data)
}

func (p *Profile) saveResumeScope(s alertState, receiver string) {
	if receiver != "" && s.Session != "" {
		// A failed checkpoint must not prevent normal delivery.
		_ = writeJSON(filepath.Join(p.path, alertResumeFile), p.resumeScope(s, receiver))
	}
}

const alertResumeWarning = "Alerts are active, but recovery after an interruption is unconfirmed. Keep this listener running and ask before changing alert settings."

// Only the command holding the control lock can confirm its own startup.
// Other readers may see an active listener before its scope write finishes.
// Report only the live binding's missing proof, never a promise of recovery.
func (p *Profile) liveResumeWarning(s alertState, confirmed string) string {
	if s.Version != version || s.Started <= 0 || s.Session == "" || !validID.MatchString(s.ManagedRun) ||
		confirmed != "" && confirmed != s.ID {
		return ""
	}
	scope := p.resumeScope(s, s.ManagedRun)
	if p.resumeValue(alertResumeFile) == scope {
		return ""
	}
	if confirmed == "" {
		// A successful startup can finish between the first read and probe.
		if busy, err := p.lockHeld(".alerts-control.lock"); err != nil || busy || p.resumeValue(alertResumeFile) == scope {
			return ""
		}
	}
	fresh, active := p.alertState()
	if !active || fresh.ID != s.ID || p.resumeScope(fresh, fresh.ManagedRun) != scope {
		return ""
	}
	if _, here := p.listenerTarget(fresh); !here {
		return ""
	}
	return alertResumeWarning
}

// The request marker changes before a new host adapter is probed. Keep a
// bounded journal of just those run IDs so another abrupt shutdown in that
// window need not invalidate the earlier subscription. An intentional off
// removes the request marker and always wins. The journal alone is inert.
type resumeAttempt struct{ Listener, Previous, Next string }

func (p *Profile) matchingRequest(listener, requested string) bool {
	current := p.resumeValue(alertRequestFile)
	if !validID.MatchString(current) {
		return false
	}
	if listener == requested && current == listener {
		return true
	}
	path := filepath.Join(p.path, alertResumeAttempt)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 256 {
		return false
	}
	var a resumeAttempt
	if readJSON(path, &a) != nil || !p.resumeExact(alertResumeAttempt, a) ||
		a.Listener != listener || !validID.MatchString(a.Previous) || !validID.MatchString(a.Next) {
		return false
	}
	if requested == listener {
		return current == a.Next || current == a.Previous
	}
	return requested == current && current == a.Next
}

func (p *Profile) beginResume(s alertState, next string) error {
	if !validID.MatchString(next) || next == s.ID || !p.resumeRecorded(s, s.ID) {
		return errAlertResume
	}
	a := resumeAttempt{s.ID, p.resumeValue(alertRequestFile), next}
	if err := writeJSON(filepath.Join(p.path, alertResumeAttempt), a); err != nil {
		return err
	}
	return writeJSON(filepath.Join(p.path, alertRequestFile), next)
}

func (p *Profile) resumeRecorded(s alertState, request string) bool {
	if s.Version != version || !validID.MatchString(s.ID) || s.Session == "" || s.Started <= 0 || !validID.MatchString(s.ManagedRun) || !p.matchingRequest(s.ID, request) {
		return false
	}
	receiver := p.resumeReceiver()
	if receiver == "" || p.resumeValue(alertResumeFile) != p.resumeScope(s, receiver) {
		return false
	}
	return p.resumeExact(alertStateFile, s)
}

// Reject partial, appended and duplicate records. The running client writes
// its state and cursor in this exact encoding through writeJSON.
func (p *Profile) resumeExact(file string, expected any) bool {
	path := filepath.Join(p.path, file)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	data, err := json.Marshal(expected)
	if err != nil || info.Size() != int64(len(data)) {
		return false
	}
	actual, err := os.ReadFile(path)
	return err == nil && bytes.Equal(actual, data)
}

// Only an unclean exit leaves both matching background markers. stop removes
// the request, off removes the alert request and a clean exit withdraws readiness.
func (p *Profile) interruptedScope() (alertState, bool) {
	if p.resumeReceiver() == "" {
		return alertState{}, false
	}
	s, _ := p.alertState()
	return s, p.resumeRecorded(s, s.ID)
}

// Called under the start lock before publishing a fresh receiver ID.
// Never start a listener, inspect the inbox or reuse an old receiver ID here.
func (p *Profile) carryInterruptedScope(next string) {
	if s, ok := p.interruptedScope(); ok {
		p.saveResumeScope(s, next)
	}
}

// The child repeats the binding, pin and preview checks under the listener
// lock. It must never remember a missing binding as a new subscription.
func (p *Profile) savedSubscription(s alertState, t chatTarget) (alertOptions, error) {
	var empty alertOptions
	bound, err := t.boundProfile()
	if err != nil || bound == nil || bound.path != p.path || !bound.card().Key.Equal(p.card().Key) ||
		t.Host != s.Host || t.digest() != s.Session || s.Result == "binding_changed" || s.Result == "contact_unavailable" {
		return empty, errAlertResume
	}
	if _, err := p.wakeBinding(); !os.IsNotExist(err) {
		return empty, errAlertResume
	}
	opt, err := p.parseAlerts(s.restartArgs())
	if err != nil || opt.From != s.From || opt.Pin != s.Pin || opt.Names != s.Names || opt.Preview != s.Preview || opt.Lang != s.Lang {
		return empty, errAlertResume
	}
	return opt, nil
}

func (p *Profile) resumeOptions(s alertState, t chatTarget) (alertOptions, error) {
	var empty alertOptions
	opt, err := p.savedSubscription(s, t)
	if err != nil {
		return empty, err
	}
	if len(s.Deferred) != 0 || s.Preview == "off" && (s.Arrivals != 0 || len(s.Recent) != 0 || s.Paged) {
		return empty, errAlertResumeMail
	}
	if s.Preview == "text" {
		w, err := p.previewWindow(s)
		if err != nil || w.overflow || len(w.ids) != 0 || !validHash.MatchString(s.Scanned) || w.cursor.Through != s.Arrivals ||
			s.Arrivals > 0 && !p.resumeExact(".alerts-seen.json", w.cursor) || p.newMailSignal(s, w.cursor) != "" {
			return empty, errAlertResumeMail
		}
	}
	opt.Resume = s.ID
	return opt, nil
}

func (p *Profile) verifyResume(id string, o alertOptions, t chatTarget) error {
	old, _ := p.alertState()
	if id == old.ID || old.ID != o.Resume || !p.liveManagedRun(p.resumeReceiver()) || !p.resumeRecorded(old, id) {
		return errAlertResume
	}
	exact, err := p.resumeOptions(old, t)
	if err != nil || exact != o {
		return errAlertResume
	}
	return nil
}

func (p *Profile) resumePlan(s alertState) (chatTarget, alertOptions, error) {
	return p.checkResume(s, true)
}

func (p *Profile) checkResume(s alertState, forStart bool) (chatTarget, alertOptions, error) {
	t, err := detectChat("")
	if err != nil || !p.running() || !p.liveManagedRun(p.resumeReceiver()) || !p.resumeRecorded(s, s.ID) {
		return t, alertOptions{}, errAlertResume
	}
	// Status readers must never impersonate the listener. Both paths
	// require its existing lock file. Only an explicit resume tests write access.
	if forStart {
		lk, err := p.openProfileLock(alertLockFile, os.O_RDWR)
		if err != nil {
			return t, alertOptions{}, errAlertResume
		}
		lk.Close()
	} else if held, err := p.probeLock(alertLockFile, os.O_RDONLY, false); err != nil || held {
		return t, alertOptions{}, errAlertResume
	}
	opt, err := p.resumeOptions(s, t)
	return t, opt, err
}

func (p *Profile) resumeStatus(s alertState) string {
	_, _, err := p.checkResume(s, false)
	switch err {
	case nil:
		return "available"
	case errAlertResumeMail:
		return "check_saved_mail"
	}
	return ""
}

// An explicit, option-free request under .alerts-control.lock. New arrivals
// use the usual fresh baseline, never a replay or a refresh handoff.
func (p *Profile) resumeAlerts(ctx context.Context, out io.Writer) error {
	start, err := p.profileLock(".start.lock")
	if err != nil {
		return err
	}
	defer start.Close()
	s, _ := p.alertState()
	t, opt, err := p.resumePlan(s)
	if err != nil {
		return err
	}
	id := randomID()
	path := filepath.Join(p.path, alertRequestFile)
	if err = p.beginResume(s, id); err != nil {
		return err
	}
	if err = p.spawnAlerts(ctx, id, opt, t); err != nil {
		// A cancelled wait can race a successful child. Never roll back
		// over a published replacement, or assume a probe was the cause.
		if p.hasRunID(alertRequestFile, id) && p.resumeExact(alertStateFile, s) {
			_ = writeJSON(path, s.ID)
		}
		return err
	}
	_ = os.Remove(filepath.Join(p.path, alertResumeAttempt))
	return p.printAlertStatus(out, id)
}
