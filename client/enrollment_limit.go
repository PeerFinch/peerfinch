package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// device/sync replaces this device's full membership. Omitting even one
// previously active identity withdraws it and can erase grants. Never rotate
// batches, sort, or choose a subset from today's local registry alone.
const deviceEnrollmentLimit = 64

// Check a previous full enrollment against an append-only extension of the
// same local registry. The old lease can be expired. It supplies no access,
// contacts or grants here, only evidence of which identities to submit again.
func (d cloudDirectory) retainedEnrollment(s deviceSession, a ownerAccount) bool {
	if len(a.Local) < deviceEnrollmentLimit || !validHash.MatchString(d.LocalDigest) ||
		s.Local != a.ID || d.Local != s.Local || d.Device != s.Device || d.UID != s.UID ||
		!validID.MatchString(s.UID) || !validID.MatchString(s.Device) || d.Roster == nil ||
		d.Synced <= 0 || d.Synced > time.Now().UnixMilli() || len(d.Friends) > 512 {
		return false
	}
	original := a
	original.Local = a.Local[:deviceEnrollmentLimit]
	// Older clients saved only the digest of the entire registry. For
	// those, require an exact match before the extra profiles were added.
	// A new snapshot also records the order of the enrolled identities so
	// that changes to manual links and local-only agents do not block a
	// refresh. Both paths still require the complete device roster below.
	if d.EnrolledPrefix == "" {
		if d.LocalDigest != localDigest(original) {
			return false
		}
	} else if d.EnrolledPrefix != localDigest(ownerAccount{Local: original.Local}) {
		return false
	}

	// The read-only roster includes suspended cards. Reserve their slots
	// without treating them as active, even if the owner later resumes one.
	r := *d.Roster
	remote := serverDirectory{Device: s.Device, Agents: r.Active, Friends: d.Friends}
	r.Active = nil
	check := directoryCardCheck()
	next, count := 0, 0
	for _, m := range remote.Agents {
		if !m.Enabled || !check(m.Card) {
			return false
		}
		if m.Device == s.Device {
			if next >= len(d.Enrolled) || d.Enrolled[next].Name != m.Name || !d.Enrolled[next].Key.Equal(m.Key) {
				return false
			}
			next++
		}
	}
	for _, f := range d.Friends {
		if !check(f) {
			return false
		}
	}
	if next != len(d.Enrolled) || !r.valid(remote, check) {
		return false
	}
	for _, m := range d.members() {
		if m.Device == s.Device {
			c, here := original.find(m.Name)
			if !here || !c.Key.Equal(m.Key) {
				return false
			}
			count++
		}
	}
	return count == deviceEnrollmentLimit
}

func (s deviceSession) retainEnrollment(dir string, a ownerAccount) bool {
	path := filepath.Join(dir, directoryPath)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || !privateAccountDir(fi) || fi.Size() > MaxBody+8192 {
		return false
	}
	raw, err := os.ReadFile(path)
	var d cloudDirectory
	return err == nil && json.Unmarshal(raw, &d) == nil && d.retainedEnrollment(s, a)
}

var errEnrollmentCapacity = errors.New("this login has more than 64 local agents. It cannot link as a new device. Your local agents and messages are unchanged")
var errEnrollmentRefresh = errors.New("before adding a local-only agent, finish linking this device and refresh its 64 registered agents with account sync. You can still use existing agents")

// Slow background sync can leave a device with fewer than 64 confirmed
// registrations even when all local slots are taken. A 65th identity then
// prevents the first full refresh. Check before staging either kind of join.
// Never link a device or contact an account server from identity creation.
func (a ownerAccount) beforeLocalJoin(dir string) error {
	if len(a.Local) != deviceEnrollmentLimit {
		return nil
	}
	s, err := readSession(dir)
	if os.IsNotExist(err) || err == nil && s.Code != "" && s.Expires <= time.Now().UnixMilli() {
		return nil
	}
	if err != nil || s.Code != "" || !s.retainEnrollment(dir, a) {
		return errEnrollmentRefresh
	}
	return nil
}

const localOnlyLimit = "device_enrollment_limit"
const enrollmentUnverified = "This device has more than 64 local agents. Could not verify the previous enrollment. Account sync is incomplete."
const localOnlyNotice = "This agent is local only. This device already has 64 registered agents. Use an enrolled agent for account contacts. Direct friends are still available."

func enrollmentNotice(count int) string {
	return fmt.Sprintf("This device has reached its account limit of 64 registered agents. Additional agents stay local only (%d).", count)
}

// Informational only. Never use a selected slot as a substitute for
// cachedDirectory, a live enrollment or an account grant.
func (a ownerAccount) enrollmentStatus(dir string) (int, string) {
	n := len(a.Local) - deviceEnrollmentLimit
	if n <= 0 {
		return 0, ""
	}
	s, err := readSession(dir)
	if err != nil || s.UID == "" || s.Local != a.ID {
		return 0, ""
	}
	if !s.retainEnrollment(dir, a) {
		return 0, enrollmentUnverified
	}
	return n, enrollmentNotice(n)
}

func (p *Profile) enrollmentNotice(a ownerAccount) string {
	if len(a.Local) <= deviceEnrollmentLimit || a.directory != nil {
		return ""
	}
	n, notice := a.enrollmentStatus(p.owner)
	if n > 0 {
		for _, c := range a.Local[deviceEnrollmentLimit:] {
			if c.Name == p.self.Name && c.Key.Equal(p.card().Key) {
				return localOnlyNotice
			}
		}
		return ""
	}
	return notice
}

// Keep receiver inspection in the owner's directory commands. Entering a
// review or joining a chat only needs the enrollment notice for that agent.
func (a ownerAccount) directoryNotice(dir string) (int, string) {
	count, notice := a.enrollmentStatus(dir)
	if count > 0 {
		notice += a.receiverRenewalHint(dir)
	}
	return count, notice
}

// A previous receiver can own the shared refresh lock but be unable to
// renew a full directory. A version mismatch alone does not tell us which
// process owns that lock, or give permission to interrupt transfers.
func (a ownerAccount) receiverRenewalHint(dir string) string {
	for _, c := range a.Local {
		q := Profile{path: memberPath(dir, c.Name)}
		if checkMemberPath(q.path) != nil {
			continue
		}
		lock, err := q.openProfileLock(endpointLockFile, os.O_RDWR)
		if err == nil {
			lock.Close()
			continue
		}
		if !errors.Is(err, errBusy) {
			continue
		}
		var marker string
		if readJSON(filepath.Join(q.path, connectorFile), &marker) == nil && marker == connectorMarker {
			continue
		}
		hint := fmt.Sprintf(" @%s has a receiver that does not report this client version. Automatic account sync may stop. Use account sync with this client. After transfers finish, ask the original chat to check the receiver version.", c.Name)
		var id string
		if readJSON(filepath.Join(q.path, startFile), &id) == nil && validID.MatchString(id) && q.hasRunID(readyFile, id) {
			return hint + fmt.Sprintf(" If it is older, use as %s refresh with approval and check alerts.", c.Name)
		}
		return hint + " Restart an older attached listener or MCP connector in its host with approval."
	}
	return ""
}
