package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// Create a healthy 64-member device with an expired lease and a 65th
// local identity. The old and new requests must sign exactly the same set.
func fullDevice(t *testing.T) (*Profile, *Profile, deviceSession, cloudDirectory, *atomic.Int32) {
	t.Helper()
	var reply serverDirectory
	var original []byte
	ready := make(chan struct{})
	p, count := rosterServer(t, func(w http.ResponseWriter, r *http.Request, _ int32) bool {
		<-ready
		var got struct {
			Agents []enrollment `json:"agents"`
		}
		if json.NewDecoder(r.Body).Decode(&got) != nil {
			t.Error("invalid enrollment")
		}
		body, err := json.Marshal(got.Agents)
		if err != nil || !bytes.Equal(body, original) {
			t.Error("enrollment no longer matches the complete prior request")
		}
		w.Header().Set("Content-Type", "application/json")
		if json.NewEncoder(w).Encode(reply) != nil {
			t.Error("could not return directory")
		}
		return false
	})
	s, err := readSession(p.owner)
	must(t, err)
	a, err := loadOwner(p.owner)
	must(t, err)
	other := randomID()
	remote := cloudCard(t, "desktop")
	friend := cloudCard(t, "friend")
	reply = serverDirectory{UID: s.UID, Device: s.Device, Friends: []Card{friend},
		Grants: []cloudGrant{{p.card().Key, friend.Key, Send}},
		Agents: []onlineMember{{remote, other, true}},
		Roster: &directoryRoster{Devices: []directoryDevice{{s.Device, "Home"}, {other, "Office"}}}}
	var agents []enrollment
	for i := range 64 {
		q := p
		if i > 0 {
			name := fmt.Sprintf("profile%02d", i)
			q, err = initProfile(memberPath(p.owner, name), name)
			must(t, err)
			a.Local = append(a.Local, q.card())
		}
		agents = append(agents, q.enrollCard(s))
		reply.Agents = append(reply.Agents, onlineMember{q.card(), s.Device, true})
	}
	original, err = json.Marshal(agents)
	close(ready)
	must(t, err)
	must(t, a.save(p.owner))
	d, err := s.snapshot(p.owner, a, reply, time.Now().Add(-cloudLease-time.Minute))
	must(t, err)
	must(t, writeJSON(filepath.Join(p.owner, directoryPath), d))
	extra := newOwned(t, "aafirst")
	return p, extra, s, d, count
}

func TestEnrollmentLimitRenewFullDevice(t *testing.T) {
	p, extra, _, d, count := fullDevice(t)
	// An owner can pause or resume an identity between renewals. Include
	// the disabled slot in the prior set, without granting it access.
	paused := d.Roster.Active[64]
	paused.Enabled = false
	d.Roster.Paused = []onlineMember{paused}
	d.Roster.Active = d.Roster.Active[:64]
	d.Enrolled = d.Enrolled[:63]
	must(t, writeJSON(filepath.Join(p.owner, directoryPath), d))
	if _, err := p.get("friend"); err == nil {
		t.Fatal("historical membership extended an expired grant")
	}
	for i := 1; i <= 2; i++ {
		if i == 2 {
			newOwned(t, "another")
		}
		ok, err := syncDirectory(t.Context(), p.owner, true)
		must(t, err)
		a, err := loadOwner(p.owner)
		must(t, err)
		current := cachedDirectory(p.owner, a.ID)
		if !ok || count.Load() != int32(i) || len(current.Enrolled) != 64 || current.includes(extra.card()) ||
			current.LocalDigest != localDigest(a) || current.EnrolledPrefix != localDigest(ownerAccount{Local: a.Local[:64]}) || len(a.Local) != 64+i {
			t.Fatal("lost enrollment, overflow count, or full registry digest")
		}
		if c, e := p.get("friend"); e != nil || c.Policy != Send {
			t.Fatal("lost current friend grant")
		}
		if c, e := p.get("desktop"); e != nil || c.Policy != Free {
			t.Fatal("lost other device")
		}
	}
	for _, name := range []string{"friend", "desktop"} {
		if _, err := extra.get(name); err == nil {
			t.Fatal("extra local identity received account privileges")
		}
	}
	list := extra.listedContacts(t.Context(), nil)
	if list.AccountStatus != "not_enrolled" || list.AccountNotice != localOnlyNotice || list.AccountCounts != nil {
		t.Fatal("extra local agent was not identified")
	}
}

func TestEnrollmentLimitRejectUncertainHistory(t *testing.T) {
	p, extra, s, d, count := fullDevice(t)
	file := filepath.Join(p.owner, directoryPath)
	original, err := json.Marshal(d)
	must(t, err)
	tests := map[string]func(*ownerAccount, *cloudDirectory){
		"other owner":      func(_ *ownerAccount, d *cloudDirectory) { d.Local = randomID() },
		"other account":    func(_ *ownerAccount, d *cloudDirectory) { d.UID = randomID() },
		"other device":     func(_ *ownerAccount, d *cloudDirectory) { d.Device = randomID() },
		"missing roster":   func(_ *ownerAccount, d *cloudDirectory) { d.Roster = nil },
		"future timestamp": func(_ *ownerAccount, d *cloudDirectory) { d.Synced = time.Now().Add(time.Hour).UnixMilli() },
		"invalid digest":   func(_ *ownerAccount, d *cloudDirectory) { d.LocalDigest = "" },
		"missing active":   func(_ *ownerAccount, d *cloudDirectory) { d.Enrolled = d.Enrolled[:63] },
		"incomplete roster": func(_ *ownerAccount, d *cloudDirectory) {
			d.Roster.Active = d.Roster.Active[:64]
			d.Enrolled = d.Enrolled[:63]
		},
		"extra suspended": func(_ *ownerAccount, d *cloudDirectory) {
			d.Roster.Paused = []onlineMember{{extra.card(), s.Device, false}}
		},
		"duplicate active": func(_ *ownerAccount, d *cloudDirectory) {
			d.Roster.Active[64] = d.Roster.Active[1]
			d.Enrolled[63] = d.Enrolled[0]
		},
		"swapped card": func(_ *ownerAccount, d *cloudDirectory) {
			d.Enrolled[63] = extra.card()
			d.Roster.Active[64].Card = extra.card()
		},
		"changed prefix": func(_ *ownerAccount, d *cloudDirectory) { d.EnrolledPrefix = randomID() },
		"reordered":      func(a *ownerAccount, _ *cloudDirectory) { a.Local[1], a.Local[2] = a.Local[2], a.Local[1] },
		"replaced key":   func(a *ownerAccount, _ *cloudDirectory) { a.Local[63] = cloudCard(t, a.Local[63].Name) },
		"removed": func(a *ownerAccount, _ *cloudDirectory) {
			a.Local = append(slices.Clone(a.Local[1:]), cloudCard(t, "replacement"))
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			a, err := loadOwner(p.owner)
			must(t, err)
			var changed cloudDirectory
			must(t, json.Unmarshal(original, &changed))
			mutate(&a, &changed)
			must(t, writeJSON(file, changed))
			if _, err := s.enroll(t.Context(), p.owner, a); !errors.Is(err, errCloudData) || count.Load() != 0 {
				t.Fatal("attempted a partial or guessed enrollment")
			}
		})
	}
	for _, body := range [][]byte{nil, []byte("{"), append(slices.Clone(original), []byte("{}")...)} {
		if body == nil {
			must(t, os.Remove(file))
		} else {
			must(t, os.WriteFile(file, body, 0600))
		}
		if _, err := syncDirectory(t.Context(), p.owner, true); !errors.Is(err, errCloudData) || count.Load() != 0 {
			t.Fatal("submitted without a complete history file")
		}
	}
	must(t, writeJSON(file, d))
	must(t, os.Remove(filepath.Join(memberPath(p.owner, "profile63"), "identity.json")))
	if _, err := syncDirectory(t.Context(), p.owner, true); !errors.Is(err, errMembership) || count.Load() != 0 {
		t.Fatal("submitted without verifying all original profiles")
	}
}

// An older release recorded the entire registration, but not EnrolledPrefix.
// A single verified refresh should preserve that membership on the new client,
// even after a manual link or a local-only agent changes.
func TestEnrollmentLimitUpgradeAndManualChanges(t *testing.T) {
	p, extra, s, d, calls := fullDevice(t)
	path := filepath.Join(p.owner, directoryPath)
	d.EnrolledPrefix = ""
	must(t, writeJSON(path, d))
	a, err := loadOwner(p.owner)
	must(t, err)
	if !s.retainEnrollment(p.owner, a) {
		t.Fatal("complete previous device could not refresh")
	}
	ok, err := syncDirectory(t.Context(), p.owner, true)
	must(t, err)
	if !ok || calls.Load() != 1 {
		t.Fatal("missed the first full refresh")
	}
	manual := cloudCard(t, "tablet")
	a.Remote = append(a.Remote, manual)
	must(t, a.save(p.owner))
	ok, err = syncDirectory(t.Context(), p.owner, true)
	must(t, err)
	if !ok || calls.Load() != 2 {
		t.Fatal("a new manual link stopped the original agents")
	}
	// Changing which extra profile is present must not rotate the 64.
	a.Local = a.Local[:64]
	a.Removed = append(a.Removed, extra.card())
	must(t, a.save(p.owner))
	later := newOwned(t, "later")
	ok, err = syncDirectory(t.Context(), p.owner, true)
	must(t, err)
	d = cachedDirectory(p.owner, a.ID)
	if !ok || calls.Load() != 3 || len(d.Enrolled) != 64 || d.includes(later.card()) || !d.includes(p.card()) {
		t.Fatal("a local-only change interrupted enrollment")
	}
	if contact, err := p.get("friend"); err != nil || contact.Policy != Send {
		t.Fatal("an existing grant stopped refreshing")
	}
}

func TestEnrollmentLimitKeepsRoomForRefresh(t *testing.T) {
	p, _, _, _, calls := fullDevice(t)
	// Simulate a busy device: slot 64 was created between refreshes.
	a, err := loadOwner(p.owner)
	must(t, err)
	a.Local = a.Local[:64]
	must(t, a.save(p.owner))
	must(t, os.Remove(filepath.Join(p.owner, directoryPath)))
	entryHost(t, "")
	before := taskHistoryDisk(t, &Profile{path: p.owner})
	if _, err = joinAgent(t.Context(), "later", "", ""); !errors.Is(err, errEnrollmentRefresh) {
		t.Fatal("a join raced ahead of the last enrollment", err)
	}
	denyEntry(t, errEnrollmentRefresh, "invite", "--new-unbound", "reviewer")
	if calls.Load() != 0 || !maps.Equal(before, taskHistoryDisk(t, &Profile{path: p.owner})) {
		t.Fatal("preflight tried to refresh or changed identity state")
	}
	ok, err := syncDirectory(t.Context(), p.owner, true)
	must(t, err)
	if !ok || calls.Load() != 1 {
		t.Fatal("the owner could not finish the original enrollment")
	}
	invite := enterReview(t, "invite", "--new-unbound", "reviewer")
	if !invite.CreatedIdentity || invite.AccountNotice != localOnlyNotice || calls.Load() != 1 {
		t.Fatal("missed the local-only notice or attempted to enroll a new agent")
	}
}

func TestEnrollmentLimitNoMisleadingDeviceLink(t *testing.T) {
	p, _, _, _, calls := fullDevice(t)
	must(t, forgetDevice(p.owner))
	newOwned(t, "also-local")
	if _, err := beginLogin(t.Context(), p.owner, "Laptop"); !errors.Is(err, errEnrollmentCapacity) {
		t.Fatal("should explain that a new link cannot enroll all of these identities", err)
	}
	if calls.Load() != 0 {
		t.Fatal("an unusable connection was requested")
	}
}
