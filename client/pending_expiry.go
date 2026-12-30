package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Incoming offers, outgoing reservations and explicit owner decisions can
// race across processes. Never acquire the outbox lock while holding this one.
func (p *Profile) tryLockPending() (func(), error) {
	lock, err := p.profileLock(".pending.lock")
	if err != nil {
		return nil, err
	}
	return func() { lock.Close() }, nil
}

func (p *Profile) pendingSpace(ctx context.Context, need int) error {
	if need == 0 {
		return nil
	}
	unlock, err := waitWriteLock(ctx, p.tryLockPending)
	if err != nil {
		return err
	}
	defer unlock()
	return p.pendingSpaceLocked(need)
}

// Never age out an outgoing request. Its sender still controls cancellation.
// Only inspect metadata when capacity would otherwise block a real write.
func (p *Profile) pendingSpaceLocked(need int) error {
	dir := filepath.Join(p.path, "pending")
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return errPendingFull
	}
	f, err := os.Open(dir)
	if err != nil {
		return errPendingFull
	}
	entries, err := f.ReadDir(2*pendingLimit + 1) // Allow for interrupted drafts.
	f.Close()
	if err != nil && err != io.EOF || len(entries) > 2*pendingLimit {
		return errPendingFull
	}
	ids := regularJSONNames(entries)
	short := len(ids) + need - pendingLimit
	if short <= 0 {
		return nil
	}
	// This call may inspect its own review only, even if a stale version
	// marker would otherwise allow a sweep of old incoming requests.
	if p.reviewOnly != nil {
		return errPendingFull
	}
	if info, err := os.Lstat(filepath.Join(p.path, "decisions")); err != nil || !info.IsDir() {
		return errPendingFull
	}
	// Older receivers check decisions first. Avoid moving requests under
	// them. If offline, hold the endpoint lock through publication. This
	// try-lock never waits on the receiver or takes the profile mutex.
	if lock, err := p.endpointLock(); err == nil {
		defer lock.Close()
	} else if !errors.Is(err, errBusy) || reviewVersion(p) != version {
		return errPendingFull
	}
	cutoff := time.Now().Add(-24 * time.Hour).UnixMilli()
	for _, id := range ids[:min(len(ids), pendingLimit)] {
		if p.expireIncoming(id, cutoff) {
			short--
			if short == 0 {
				return nil
			}
		}
	}
	return errPendingFull
}

// An offer contains no body. Only move exact metadata produced by writeJSON.
// Leave unknown formats, extra fields, invalid records and links untouched.
func approvalMetadata(path string, out any) os.FileInfo {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, 1025))
	if err != nil || len(data) > 1024 || json.Unmarshal(data, out) != nil {
		return nil
	}
	exact, err := json.Marshal(out)
	if err != nil || !bytes.Equal(exact, data) {
		return nil
	}
	return info
}

func (p *Profile) expireIncoming(id string, cutoff int64) bool {
	if !validID.MatchString(id) {
		return false
	}
	path := p.file("pending", id)
	var q Pending
	old := approvalMetadata(path, &q)
	if old == nil || q.ID != id || q.Direction != "in" || !validHash.MatchString(q.Digest) ||
		!handle.MatchString(q.Peer) || q.Peer == p.self.Name || q.FirstSeen <= 0 || q.FirstSeen > cutoff {
		return false
	}
	for _, folder := range []string{"inbox", "sent", "outbox"} {
		if _, err := os.Lstat(p.file(folder, id)); !os.IsNotExist(err) {
			return false
		}
	}
	// Preserve the original offer without attributing a denial to the owner.
	// Link publishes a complete, synced record only if the name is unused.
	// A crash can leave both files. Resume only the exact same expiry.
	dest := p.file("decisions", id)
	expiry := Decision{q, "expired"}
	if _, err := os.Lstat(dest); os.IsNotExist(err) {
		if publishJSON(dest, expiry, os.Link) != nil {
			return false
		}
	} else {
		var d Decision
		if err != nil || approvalMetadata(dest, &d) == nil || d != expiry {
			return false
		}
	}
	if runtime.GOOS != "windows" {
		dir, err := os.Open(filepath.Dir(dest))
		if err != nil {
			return false
		}
		err = dir.Sync()
		dir.Close()
		if err != nil {
			return false
		}
	}
	now, err := os.Lstat(path)
	return err == nil && os.SameFile(old, now) && os.Remove(path) == nil
}
