package main

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

var errReadyInboxUsage = errors.New("use peerfinch ready --inbox-for @HANDLE in the original bound asking chat")
var errAskInboxUsage = errors.New("use as SELF ask @HANDLE --inbox --approved with inbox_pair from ready --inbox-for, exact approved text and wait_for_reply set to 1. No mail queued")
var errAskInboxUnavailable = errors.New("cannot confirm the same local inbox, asking chat and delivery settings. No mail queued. Stop here. Do not switch routes")

func (s alertState) questionListenerHealthy() bool {
	now := time.Now().UnixMilli()
	return s.Started > 0 && s.Started <= now && s.RetryAt == 0 && s.RateLimitedUntil <= now &&
		(s.Result == "ready" || s.Host == "codex" && s.Result == "queued" || s.Host == "claude" && s.Result == "posted")
}

// Only two manual cases can become a deliberate inbox selection. A missing
// request during shutdown, an unreadable lock or an independent wake setting
// is not proof that the receiving agent has no listener. Do not enumerate its
// chats, consult its inbox or open its private key.
func (b *Profile) manualInbox(r questionReadiness, self, contact chatOwner, owner string, s alertState) questionReadiness {
	if _, err := os.Lstat(b.file("", "wake")); !os.IsNotExist(err) {
		return r
	}
	for _, file := range []string{".alerts-control.lock", ".contacts.lock"} {
		if busy, err := b.lockHeld(file); err != nil || busy {
			return r
		}
	}
	if s.ID == "" {
		if active, err := b.lockHeld(alertLockFile); err != nil || active {
			return r
		}
		if _, err := os.Lstat(filepath.Join(b.path, alertRequestFile)); !os.IsNotExist(err) {
			return r
		}
	} else if !s.questionListenerHealthy() || s.Arrivals != 0 || len(s.Recent) != 0 || s.Paged ||
		s.Scanned != "" || len(s.Deferred) != 0 || !b.questionBinding(s, contact) ||
		b.resumeValue(alertRequestFile) != s.ID || !b.alertRunning() || !b.resumeExact(alertStateFile, s) {
		return r
	}
	from, err := localChat(true)
	if err != nil || from.digest() == "" || from.digest() == s.Session {
		return r
	}
	// A different domain from question/v1. Select the sender's original
	// chat and both agents. A change between no listener and a particular
	// notice-only subscription requires a new selection. No B chat is pinned.
	r.InboxPair = hash([]byte("question-inbox/v1/" + owner + "/" + self.Name + "/" + self.Pin + "/" + from.digest() +
		"/" + contact.Name + "/" + contact.Pin + "/" + s.ID + "/" + s.Host + "/" + s.From))[:32]
	return r
}
