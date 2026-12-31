package main

import "slices"

// Only for an explicit request for the owner's agent on the other computer.
// A manual link alone is not account evidence. Count even unavailable rows
// before ranking. A sole visible row also needs a complete, current roster.
func (r *readyStatus) remoteHint(p *Profile, contacts []FriendView) *readyContact {
	if r.RemoteAgentCount != 1 || !r.ThisChat || !r.EndpointRunning || r.ConnectorVersion != version ||
		r.AccountStatus != "synced" || r.SelfDevice == "" {
		return nil
	}
	for i, c := range contacts {
		if !c.Mine || !c.Account || c.OnDevice || c.Name == r.Self {
			continue
		}
		if !handle.MatchString(c.Name) || !validHash.MatchString(c.pin) || c.Device == "" ||
			!c.CanMessage || c.Policy != Free || c.AccountPaused || c.ReadOnlyReason != "" ||
			!slices.Contains([]string{"waiting", "retrying", "direct", "relay"}, c.Connection) {
			return nil
		}
		for j, other := range contacts {
			if i != j && (other.Name == c.Name || other.pin == c.pin) {
				return nil
			}
		}
		// A slow roster refresh can outlive a chat or receiver binding.
		if !p.verifyRemoteAgent(c, r.SelfDevice) || p.followIdentity() != nil || p.connectorVersion() != version {
			return nil
		}
		v := readyView(c)
		return &v
	}
	return nil
}

// Recheck the lease and effective policy without another network refresh.
// The roster is display data. Require an independent remote membership with
// the same full key, including an existing private pin with a scoped grant.
func (p *Profile) verifyRemoteAgent(c FriendView, selfDevice string) bool {
	session, err := readSession(p.owner)
	if err != nil {
		return false
	}
	a, err := loadOwner(p.owner)
	if err != nil || a.ID != session.Local {
		return false
	}
	digest := localDigest(a)
	a.includeDirectory(p.owner, p.self.Name)
	d := a.directory
	if d == nil || d.Roster == nil || d.UID != session.UID || d.Device != session.Device ||
		d.LocalDigest != digest || d.NameToken != nameRefresh(p.owner) || len(d.Conflicts) != 0 {
		return false
	}
	remote := d.remotes()
	if len(remote) != 1 || remote[0].Name != c.Name || hash(remote[0].Key) != c.pin {
		return false
	}
	peer, err := p.getFor(a, c.Name)
	if err != nil || peer.Policy != Free || !peer.Key.Equal(remote[0].Key) {
		return false
	}
	self, here := d.card(p.card())
	other, there := d.card(peer.Card)
	if !self.Enabled || self.Device != d.Device || here != selfDevice ||
		!other.Enabled || other.Device == d.Device || there != c.Device {
		return false
	}
	// Device labels can coincide. Check IDs, including paused agents and
	// duplicate or missing rows that a merged contact list can obscure.
	roster := *d.Roster
	view := serverDirectory{Device: d.Device, Agents: roster.Active, Friends: d.Friends}
	roster.Active = nil
	check := directoryCardCheck()
	for _, m := range view.Agents {
		if !m.Enabled || !check(m.Card) || m.Device == d.Device && !d.includes(m.Card) {
			return false
		}
	}
	for _, f := range view.Friends {
		if !check(f) {
			return false
		}
	}
	if !roster.valid(view, check) || len(view.Agents) != len(d.Enrolled)+1 {
		return false
	}
	for _, m := range d.members() {
		if m.Device != d.Device {
			if !m.Key.Equal(peer.Key) {
				return false
			}
			continue
		}
		local, ok := a.find(m.Name)
		if !ok || !local.Key.Equal(m.Key) || checkMemberPath(memberPath(p.owner, m.Name)) != nil {
			return false
		}
	}
	return !slices.ContainsFunc(a.Local, func(m Card) bool { return m.Name == c.Name || m.Key.Equal(peer.Key) })
}
