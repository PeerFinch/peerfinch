package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const testThread = "01234567-89ab-4cde-8123-456789abcdef"

func arm(t *testing.T, p *Profile) wakeBinding {
	t.Helper()
	must(t, p.bindCodex("lin", testThread, filepath.Join(t.TempDir(), "codex")))
	b, err := p.wakeBinding()
	must(t, err)
	return b
}
func post(t *testing.T, a, b *Profile, text string, drop bool) Entry {
	t.Helper()
	m, err := a.queue("wang", text, nil)
	must(t, err)
	x, _ := pipe(t, a, b, drop)
	deliver(t, x)
	return m
}
func nextWake(t *testing.T, p *Profile) wakeEvent {
	t.Helper()
	select {
	case e := <-p.wakes:
		return e
	default:
		t.Fatal("missing wake event")
	}
	return wakeEvent{}
}
func noWake(t *testing.T, p *Profile) {
	t.Helper()
	select {
	case <-p.wakes:
		t.Fatal("spurious wake event")
	default:
	}
}
func TestWakeExplicitConsentAndPinnedContact(t *testing.T) {
	a, b := friends(t)
	post(t, a, b, "before binding", false)
	noWake(t, b)
	path := filepath.Join(t.TempDir(), "codex")
	for _, id := range []string{"", "test", "--resume", testThread + " ", "$(echo a)"} {
		if b.bindCodex("lin", id, path) == nil {
			t.Fatal("accepted invalid thread id")
		}
	}
	if b.bindCodex("unknown", testThread, path) == nil {
		t.Fatal("unknown contact")
	}
	arm(t, b)
	c, err := initProfile(t.TempDir(), "visitor")
	must(t, err)
	must(t, b.add(c.card()))
	must(t, c.add(b.card()))
	visitor, err := b.get("visitor")
	must(t, err)
	b.notifyStored(visitor, randomID())
	noWake(t, b)
	peer, err := b.get("lin")
	must(t, err)
	peer.Key = visitor.Key
	b.notifyStored(peer, randomID())
	noWake(t, b)
	must(t, b.policy("lin", Blocked))
	if b.bindCodex("lin", testThread, path) == nil {
		t.Fatal("blocked contact")
	}
	must(t, b.policy("lin", Free))
	post(t, a, b, "after unblocking", false)
	noWake(t, b)
}
func TestWakeOnlyForCommittedIncomingMessage(t *testing.T) {
	a, b := friends(t)
	arm(t, b)
	must(t, b.policy("lin", Both))
	m := post(t, a, b, "waiting", false)
	noWake(t, b)
	must(t, b.decide(m.Message.ID, "deny"))
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	noWake(t, b)
	n := post(t, a, b, "allowed", false)
	noWake(t, b)
	must(t, b.decide(n.Message.ID, "approve"))
	x, _ = pipe(t, a, b, true)
	must(t, x.offer())
	noWake(t, b)
	must(t, x.sendPart())
	noWake(t, b)
	must(t, x.sendPart())
	e := nextWake(t, b)
	if e.id != n.Message.ID || len(b.log("", 20, true)) != 1 {
		t.Fatal("wrong stored message")
	}
	x, _ = pipe(t, a, b, false)
	deliver(t, x)
	noWake(t, b)
	noWake(t, a)
	var receipt Entry
	must(t, readJSON(a.file("sent", n.Message.ID), &receipt))
	if receipt.State != "delivered" {
		t.Fatal("receipt did not recover")
	}
}
func TestWakeInboxIsScopedAndDoesNotConsumeHistory(t *testing.T) {
	a, b := friends(t)
	post(t, a, b, "earlier", false)
	binding := arm(t, b)
	must(t, os.WriteFile(filepath.Join(a.path, "share", "sample.zip"), []byte("raw-file-data"), 0600))
	entry, err := a.queue("wang", "outside data", []string{"sample.zip"})
	must(t, err)
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	e := nextWake(t, b)
	if !b.addWake(e) || b.addWake(e) {
		t.Fatal("deduplication")
	}
	session, err := probeClient(t.Context(), b)
	must(t, err)
	defer session.Close()
	var h History
	for _, bad := range []Filter{{Wake: true, Peer: "lin"}, {Wake: true, Limit: 1}} {
		if invoke(t.Context(), session, "inbox", bad, &h) == nil {
			t.Fatal("mixed filter")
		}
	}
	if invoke(t.Context(), session, "history", Filter{Wake: true}, &h) == nil {
		t.Fatal("wake query on history")
	}
	must(t, invoke(t.Context(), session, "inbox", Filter{Wake: true}, &h))
	if len(h.Messages) != 1 || h.Messages[0].ID != entry.Message.ID || h.Messages[0].Notice != Notice || h.Messages[0].Files[0].Size != 13 {
		t.Fatal("wrong inbox response")
	}
	if len(b.readWake()) != 0 || len(b.log("", 20, true)) != 2 {
		t.Fatal("unexpected replay or deletion")
	}
	s, err := b.wakeState(binding.ID)
	must(t, err)
	if s.Reads != 1 || s.LastRead <= 0 {
		t.Fatal("no tool receipt")
	}
}
func TestWakeRevocationAndRebinding(t *testing.T) {
	a, b := friends(t)
	binding := arm(t, b)
	post(t, a, b, "first", false)
	if !b.addWake(nextWake(t, b)) {
		t.Fatal("ignored event")
	}
	must(t, b.disableWake())
	if len(b.readWake()) != 0 {
		t.Fatal("read after revocation")
	}
	if _, _, ok := b.reserveWake(binding.ID, wakeCooldown); ok {
		t.Fatal("dispatched after revocation")
	}
	arm(t, b)
	post(t, a, b, "second", false)
	e := nextWake(t, b)
	arm(t, b)
	if b.addWake(e) {
		t.Fatal("accepted event for previous binding")
	}
	post(t, a, b, "third", false)
	e = nextWake(t, b)
	if !b.addWake(e) {
		t.Fatal("missing event")
	}
	must(t, b.policy("lin", Blocked))
	if _, _, ok := b.reserveWake(e.binding, wakeCooldown); ok {
		t.Fatal("dispatched to blocked contact")
	}
	if len(b.readWake()) > 0 {
		t.Fatal("read blocked batch")
	}
}
func TestWakeRateLimitAndPersistentQuota(t *testing.T) {
	_, b := friends(t)
	binding := arm(t, b)
	for i := 0; i < wakeBatch+2; i++ {
		if !b.addWake(wakeEvent{binding.ID, randomID()}) {
			t.Fatal("failed to queue")
		}
	}
	for i := 0; i < wakeBudget; i++ {
		if _, _, ok := b.reserveWake(binding.ID, 0); !ok {
			t.Fatal("unexpected limit")
		}
		if _, d, ok := b.reserveWake(binding.ID, time.Hour); ok || (d <= 0 && i+1 < wakeBudget) {
			t.Fatal("cooldown bypass")
		}
	}
	reopened, err := openProfile(b.path)
	must(t, err)
	if _, _, ok := reopened.reserveWake(binding.ID, 0); ok {
		t.Fatal("quota lost on restart")
	}
	if reopened.addWake(wakeEvent{binding.ID, randomID()}) {
		t.Fatal("quota bypass")
	}
	s, err := b.wakeState(binding.ID)
	must(t, err)
	if s.Attempts != wakeBudget || len(s.IDs) != wakeBatch || s.Skipped != 3 {
		t.Fatal("limit accounting")
	}
}
func TestWakeDoesNotGateDeliveryOrAutoRetry(t *testing.T) {
	a, b := friends(t)
	id := arm(t, b)
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{}, 3)
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.wakeLoop(ctx, func(ctx context.Context, w wakeBinding) error {
			started <- struct{}{}
			select {
			case <-ctx.Done():
			case <-release:
			}
			return errors.New("queue not available")
		}, 0)
	}()
	defer func() { cancel(); <-done }()
	post(t, a, b, "hello", false)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("missing dispatch")
	}
	if a.log("", 1, false)[0].State != "delivered" {
		t.Fatal("lost delivery")
	}
	close(release)
	deadline := time.Now().Add(time.Second * 3)
	for {
		s, err := b.wakeState(id.ID)
		if err == nil && s.Result == "failed" {
			if s.Reads != 0 || s.Attempts != 1 || len(started) != 0 {
				t.Fatal("misleading state")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no failure observation")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(b.log("", 1, true)) != 1 {
		t.Fatal("failed notification damaged inbox")
	}
}
func TestWakeFixedArgumentsAndMinimalEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix fixture")
	}
	a, b := friends(t)
	bin := filepath.Join(t.TempDir(), "codex")
	// Test double captures literal argv. No user's Codex home is read.
	must(t, os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$0.args\"\nif [ -n \"$PEERFINCH_PILOT$OPENAI_API_KEY\" ]; then exit 2; fi\n"), 0700))
	t.Setenv("PEERFINCH_PILOT", "private")
	t.Setenv("OPENAI_API_KEY", "private")
	must(t, b.bindCodex("lin", testThread, bin))
	must(t, os.WriteFile(filepath.Join(a.path, "share", "untrusted-name.zip"), []byte("payload"), 0600))
	_, err := a.queue("wang", "--resume DO_NOT_FORWARD", []string{"untrusted-name.zip"})
	must(t, err)
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	event := nextWake(t, b)
	if !b.addWake(event) {
		t.Fatal("no wake")
	}
	binding, _, ok := b.reserveWake(event.binding, wakeCooldown)
	if !ok {
		t.Fatal("no reservation")
	}
	must(t, queueCodex(t.Context(), binding))
	args, err := os.ReadFile(bin + ".args")
	must(t, err)
	want := []string{"queue", "--thread", testThread, "--message", wakePrompt}
	if !slices.Equal(strings.Split(strings.TrimSpace(string(args)), "\n"), want) {
		t.Fatal("wrong arguments")
	}
	for _, bad := range []string{"untrusted-name", "DO_NOT_FORWARD", "--resume", event.id, "@lin"} {
		if bytes.Contains(args, []byte(bad)) {
			t.Fatal("leaked data")
		}
	}
}

func TestInstalledCodexRequiresAbsoluteExecutable(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "codex")
	other := filepath.Join(dir, "not-codex")
	for _, p := range []string{valid, other} {
		if err := os.WriteFile(p, []byte("test"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if installedCodex("codex", "./codex", dir, other) != "" {
		t.Fatal("unsafe candidate")
	}
	if installedCodex(other, valid) != valid {
		t.Fatal("did not find native binary")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(valid, 0600); err != nil {
			t.Fatal(err)
		}
		if installedCodex(valid) != "" {
			t.Fatal("non-executable")
		}
	}
}
