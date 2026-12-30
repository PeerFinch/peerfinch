package main

import (
	"context"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// A snapshot for display only. Never turn a row from this table into a
// membership, friendship, policy or delivery target. Those still come from
// the separately verified lease, local pins and per-agent grants.
type directoryDevice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type directoryAlias struct {
	Key      ed25519.PublicKey `json:"key"`
	Alias    string            `json:"alias"`
	Revision int64             `json:"revision"`
}
type directoryRoster struct {
	Devices []directoryDevice `json:"devices"`
	Active  []onlineMember    `json:"active,omitempty"`
	Paused  []onlineMember    `json:"paused"`
	Aliases []directoryAlias  `json:"aliases"`
}

func validDeviceLabel(s string) bool {
	if len(s) == 0 || utf8.RuneCountInString(s) > 40 || s != strings.TrimSpace(s) {
		return false
	}
	for i, r := range s {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || i > 0 && strings.ContainsRune(" ._-", r) {
			continue
		}
		return false
	}
	return true
}

func (r *directoryRoster) valid(remote serverDirectory, check func(Card) bool) bool {
	if len(r.Devices) > 32 || len(r.Active) != 0 || len(r.Paused)+len(remote.Agents) > 128 || len(r.Aliases) > 640 {
		return false
	}
	devices := map[string]bool{}
	keys := map[string]bool{}
	for _, m := range r.Devices {
		if !validID.MatchString(m.ID) || devices[m.ID] || !validDeviceLabel(m.Label) {
			return false
		}
		devices[m.ID] = true
	}
	if !devices[remote.Device] {
		return false
	}
	for _, c := range remote.Agents {
		if !devices[c.Device] {
			return false
		}
		keys[string(c.Key)] = true
	}
	for _, c := range r.Paused {
		if !check(c.Card) || c.Enabled || !devices[c.Device] {
			return false
		}
		keys[string(c.Key)] = true
	}
	for _, c := range remote.Friends {
		keys[string(c.Key)] = true
	}
	for _, n := range r.Aliases {
		if !keys[string(n.Key)] || !validRevision(n.Revision) || !validDisplayName(n.Alias) {
			return false
		}
		delete(keys, string(n.Key))
	}
	return true
}

func (d *cloudDirectory) remotes() []Card {
	if len(d.Scoped) == 0 {
		return d.Remote
	}
	return slices.Concat(d.Remote, d.Scoped)
}
func (d *cloudDirectory) card(c Card) (onlineMember, string) {
	if d != nil && d.Roster != nil {
		for _, set := range [][]onlineMember{d.Roster.Active, d.Roster.Paused} {
			for _, m := range set {
				if m.Name != c.Name || !m.Key.Equal(c.Key) {
					continue
				}
				for _, device := range d.Roster.Devices {
					if device.ID == m.Device && validDeviceLabel(device.Label) {
						return m, device.Label
					}
				}
			}
		}
	}
	return onlineMember{}, ""
}
func (d *cloudDirectory) aliasFor(c Card) directoryAlias {
	if d != nil && d.Roster != nil {
		for _, v := range d.Roster.Aliases {
			if v.Key.Equal(c.Key) && validRevision(v.Revision) && validDisplayName(v.Alias) {
				if member, _ := d.card(c); member.Name != "" || slices.ContainsFunc(d.Friends, func(f Card) bool { return f.Name == c.Name && f.Key.Equal(c.Key) }) {
					return v
				}
			}
		}
	}
	return directoryAlias{}
}

func (d *cloudDirectory) members() []onlineMember {
	if d == nil || d.Roster == nil {
		return nil
	}
	return slices.Concat(d.Roster.Active, d.Roster.Paused)
}

const rosterFreshness = 2 * time.Second

func rosterNotice(state string) string {
	switch state {
	case "sync_required":
		return "Account sync is incomplete. These contacts may only cover this device. Try again before reporting account totals."
	case "cached":
		return "Showing the last verified account list. Recent changes may be missing."
	case "waiting_for_owner", "paused", "not_enrolled":
		return "This chat has no active account access. Only local contacts are shown."
	default:
		return ""
	}
}

// Explicit people-list requests are allowed a bounded refresh even if the
// receiving process is stopped or belongs to an older installation. Never
// create an account, poll a pending pairing or imply an empty, fresh list
// when the service could not be reached.
func readRoster(ctx context.Context, dir string) (cloudDirectory, string) {
	var empty cloudDirectory
	if dir == "" {
		return empty, ""
	}
	s, err := readSession(dir)
	if os.IsNotExist(err) {
		return empty, ""
	}
	if err != nil {
		return empty, "sync_required"
	}
	if s.UID == "" {
		return empty, "waiting_for_owner"
	}
	valid := func(d cloudDirectory) bool { return d.UID == s.UID && d.Device == s.Device && d.Roster != nil }
	d := cachedDirectory(dir, s.Local)
	usable := valid(d) && d.NameToken == nameRefresh(dir)
	if usable {
		a, err := loadOwner(dir)
		usable = err == nil && d.LocalDigest == localDigest(a)
	}
	if usable && time.Since(time.UnixMilli(d.Synced)) < rosterFreshness {
		return d, "synced"
	}
	// At startup or after a v0.6 receiver wrote its legacy snapshot we have
	// no account-wide fallback. Allow a full sync, including time waiting
	// for the receiver's lock. A warm read retains the shorter timeout.
	budget := 4 * time.Second
	if !usable {
		budget = 14 * time.Second
	}
	call, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	ok, e := refreshDirectory(call, dir, true, &s)
	d = cachedDirectory(dir, s.Local)
	if !valid(d) {
		return empty, "sync_required"
	}
	if e != nil || !ok {
		return d, "cached"
	}
	return d, "synced"
}

func (p *Profile) listedContacts(ctx context.Context, book aliasBook) (list ContactList) {
	defer func() {
		if list.AccountNotice == "" {
			list.AccountNotice = rosterNotice(list.AccountStatus)
		}
	}()
	d, state := readRoster(ctx, p.owner)
	a, err := p.members()
	if err != nil {
		return ContactList{Self: p.self.Name, Contacts: []FriendView{}, AccountStatus: "sync_required"}
	}
	list = p.contactListFor(a, book)
	list.AccountStatus = state
	if d.Roster == nil {
		// The directory can expire during an outage. The verified local
		// limit still explains why this agent has no account contacts.
		if state == "sync_required" && p.enrollmentNotice(a) == localOnlyNotice {
			list.AccountNotice = localOnlyNotice + " " + rosterNotice(state)
		}
		return list
	}
	here, device := d.card(p.card())
	list.SelfDevice = device
	if !d.includes(p.card()) {
		if here.Name != "" && !here.Enabled {
			list.AccountStatus = "paused"
		} else {
			list.AccountStatus = "not_enrolled"
			list.AccountNotice = p.enrollmentNotice(a)
		}
		return list
	}
	if a.directory == nil || a.directory.Roster == nil || a.directory.UID != d.UID || a.directory.Device != d.Device {
		list.AccountStatus = "sync_required"
		return list
	}
	return p.mergeRoster(list, book, a.directory)
}

func (p *Profile) mergeRoster(list ContactList, book aliasBook, d *cloudDirectory) ContactList {
	_, list.SelfDevice = d.card(p.card())
	list.AccountCounts = &DirectoryCounts{Agents: len(d.Roster.Active) + len(d.Roster.Paused), Devices: len(d.Roster.Devices), Friends: len(d.Friends)}
	// Index by the full verified key, never a display name or short fingerprint.
	index := map[string]int{}
	for i, c := range list.Contacts {
		index[c.pin] = i
	}
	add := func(c Card, mine, enabled bool) {
		if c.Name == p.self.Name && c.Key.Equal(p.card().Key) {
			return
		}
		pin := hash(c.Key)
		member, label := d.card(c)
		if i, ok := index[pin]; ok && list.Contacts[i].Name == c.Name {
			v := &list.Contacts[i]
			v.Account = true
			v.Device = label
			v.OnDevice = member.Device == d.Device
			// A verified pin can already be communicable under a stricter local
			// policy. The directory must not silently replace that policy.
			v.Mine = mine
			if !enabled {
				v.AccountPaused = true
			}
			return
		}
		reason := "not_granted"
		if mine {
			reason = "unavailable"
		}
		if slices.Contains(d.Conflicts, c.Name) {
			reason = "identity_conflict"
		}
		if !enabled {
			reason = "paused"
		}
		if local, e := p.get(c.Name); e == nil {
			if !local.Key.Equal(c.Key) {
				reason = "identity_conflict"
			} else if local.Policy == Blocked {
				reason = "blocked"
			}
		}
		n := PeerNames{LocalNames: book.lookup(c.Name, pin), SharedAlias: d.aliasFor(c).Alias}
		n.preferLocal()
		list.Contacts = append(list.Contacts, FriendView{Name: c.Name, Policy: "off", ReadOnlyReason: reason,
			Mine: mine, Account: true, AccountPaused: !enabled, Device: label, OnDevice: member.Device == d.Device,
			PeerNames: n, Fingerprint: pin[:24], pin: pin})
	}
	for _, m := range d.members() {
		add(m.Card, true, m.Enabled)
	}
	for _, f := range d.Friends {
		add(f, false, true)
	}
	return list
}

func (n *PeerNames) preferLocal() {
	if n.AgentAlias == "" && n.SharedAlias != "" {
		n.DisplayName = (aliasRecord{Friend: n.FriendAlias, Agent: n.SharedAlias}).labels().DisplayName
	}
}

func (d *cloudDirectory) agentInfo(dir string, c Card, local bool) memberInfo {
	pin := hash(c.Key)
	r := memberInfo{Name: c.Name, Fingerprint: pin[:24], OnDevice: local}
	m, label := d.card(c)
	r.Device = label
	r.InAccount = m.Name != ""
	r.IdentityConflict = d != nil && slices.Contains(d.Conflicts, c.Name)
	r.Paused = m.Name != "" && !m.Enabled
	r.SelfAlias = d.aliasFor(c).Alias
	if local && checkMemberPath(memberPath(dir, c.Name)) == nil {
		q := Profile{path: memberPath(dir, c.Name)}
		r.Online = q.running()
		r.SelfAlias, _ = readName(filepath.Join(q.path, selfAliasFile), c.Name, pin)
	}
	r.DisplayName = r.SelfAlias
	return r
}
