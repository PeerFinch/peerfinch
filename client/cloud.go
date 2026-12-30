package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// A device credential can enroll identities held by this installation. It
// cannot administer the account, another device or the owner's permissions.
const accountOrigin = "https://peerfinch.com"
const cloudLease = 120 * time.Second
const refreshInterval = 45 * time.Second
const credentialPath = "device-session.json"
const directoryPath = "directory.json"

var errCloud = errors.New("could not reach the PeerFinch account service. Your messages stay on this device")
var errSyncUnavailable = errors.New("the account service could not refresh your directory. Try again in a moment")
var errCloudData = errors.New("could not verify this account directory")
var errRevoked = errors.New("device access ended. Use account login to reconnect if the owner wants to")
var errExpired = errors.New("this approval link expired. Use account login to get a new link")

type deviceSession struct {
	Origin  string `json:"origin"`
	Local   string `json:"local"`
	UID     string `json:"uid,omitempty"`
	Device  string `json:"device,omitempty"`
	Secret  string `json:"secret"`
	Code    string `json:"code,omitempty"`
	Expires int64  `json:"expires,omitempty"`
}
type enrollment struct {
	Card
	Signature []byte  `json:"signature"`
	Alias     *string `json:"alias,omitempty"`
	Revision  int64   `json:"revision,omitempty"`
}
type onlineMember struct {
	Card
	Device  string `json:"device"`
	Enabled bool   `json:"enabled"`
}
type cloudGrant struct {
	Agent  ed25519.PublicKey `json:"agent"`
	Key    ed25519.PublicKey `json:"key"`
	Policy string            `json:"policy"`
}
type packPermit struct {
	Once  bool              `json:"once,omitempty"`
	Agent ed25519.PublicKey `json:"agent"`
	Key   ed25519.PublicKey `json:"key"`
	ID    string            `json:"id"`
}
type serverDirectory struct {
	Mailbox   bool             `json:"mailbox,omitempty"`
	Roster    *directoryRoster `json:"roster,omitempty"`
	Permits   []packPermit     `json:"permits,omitempty"`
	UID       string           `json:"uid"`
	Device    string           `json:"device"`
	Agents    []onlineMember   `json:"agents"`
	Friends   []Card           `json:"friends"`
	Grants    []cloudGrant     `json:"grants"`
	Conflicts []string         `json:"conflicts"`
}

// Stored separately from the durable local registry. A directory outage,
// revocation or logout must never reclassify an online grant as a local pin.
type cloudDirectory struct {
	Mailbox   bool             `json:"mailbox,omitempty"`
	Roster    *directoryRoster `json:"roster,omitempty"`
	NameToken string           `json:"name_token,omitempty"`
	// NamePins contains display-only overlaps with a private contact.
	// Never add these as grants, even on a previous client.
	NamePins       map[string][]Card    `json:"name_pins,omitempty"`
	Scoped         []Card               `json:"scoped,omitempty"`
	Permits        []packPermit         `json:"permits,omitempty"`
	Local          string               `json:"local"`
	UID            string               `json:"uid"`
	Device         string               `json:"device"`
	Synced         int64                `json:"synced"`
	LocalDigest    string               `json:"local_digest"`
	EnrolledPrefix string               `json:"enrolled_prefix,omitempty"`
	Enrolled       []Card               `json:"enrolled"`
	Remote         []Card               `json:"remote"`
	Friends        []Card               `json:"friends"`
	Grants         map[string][]Contact `json:"grants"`
	Conflicts      []string             `json:"conflicts,omitempty"`
}

func cloudOrigin() (string, error) {
	origin := os.Getenv("PEERFINCH_ACCOUNT_ORIGIN")
	if origin == "" || origin == accountOrigin {
		return accountOrigin, nil
	}
	// Only isolated loopback deployments can override the production origin.
	u, err := url.Parse(origin)
	if err == nil && u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1") &&
		u.Port() != "" && u.User == nil && origin == "http://"+u.Host {
		return origin, nil
	}
	return "", errors.New("an account requires the official site or a local development server")
}

func readSession(dir string) (deviceSession, error) {
	var s deviceSession
	path := filepath.Join(dir, credentialPath)
	file, err := os.Lstat(path)
	if err != nil {
		return s, err
	}
	origin, e := cloudOrigin()
	if e != nil || !file.Mode().IsRegular() || !privateAccountDir(file) || readJSON(path, &s) != nil ||
		s.Origin != origin || !validID.MatchString(s.Local) || !validHash.MatchString(s.Secret) ||
		!((s.Code == "" && validID.MatchString(s.UID) && validID.MatchString(s.Device)) ||
			(validID.MatchString(s.Code) && s.UID == "" && s.Device == "" && s.Expires > 0)) {
		return deviceSession{}, errCloudData
	}
	return s, nil
}

func (s deviceSession) request(ctx context.Context, action string, input, output any) error {
	origin, err := cloudOrigin()
	if err != nil || origin != s.Origin {
		return errCloudData
	}
	b, err := json.Marshal(input)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", origin+"/api/account/"+action, bytes.NewReader(b))
	if err != nil {
		return errCloud
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if s.UID != "" {
		req.Header.Set("Authorization", "Bearer "+s.UID+"."+s.Device+"."+s.Secret)
	}
	client := signalingClient(ctx, origin != accountOrigin)
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		if action == "device/sync" {
			return errSyncUnavailable
		}
		return errCloud
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var failure struct{ Error string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 2048)).Decode(&failure)
		if action == "device/mailbox" {
			switch failure.Error {
			case "not_found", "conflict", "invalid_request", "not_permitted", "disabled", "limit", "bad_account", "account_changed", "sync_required", "blocked", "bad_request", "unavailable":
				return fmt.Errorf("account friends and agent cards: %s", failure.Error)
			}
		}
		switch failure.Error {
		case "insufficient_data":
			return errEmptyPack
		case "permission_limit", "not_permitted":
			return errPackLimit
		case "one_shot_used":
			return errOnceUsed
		case "relay_retry_limit":
			return errRetryLimit
		case "already_reserved":
			return errHeld
		case "already_delivered":
			return errAlreadyUsed
		case "device_revoked":
			return errRevoked
		case "expired":
			return errExpired
		case "bad_label":
			return errors.New("choose a device name of up to 40 letters or numbers, spaces, periods, dashes or underscores")
		case "slow_down":
			return errors.New("too many requests. Wait a minute before trying again")
		case "bad_proof":
			return errCloudData
		case "limit":
			return errors.New("account directory full. Review devices in your PeerFinch account")
		}
		if action == "device/sync" && failure.Error == "" && resp.Header.Get("Retry-After") == "" {
			switch resp.StatusCode {
			case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
				return errSyncUnavailable
			}
		}
		return errCloud
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		return errCloudData
	}
	if output == nil {
		return nil
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1024*1024)).Decode(output) != nil {
		return errCloudData
	}
	return nil
}

func localDigest(a ownerAccount) string {
	b, _ := json.Marshal([][]Card{a.Local, a.Remote, a.Removed})
	return hash(b)
}

func (s deviceSession) enroll(ctx context.Context, dir string, a ownerAccount) (serverDirectory, error) {
	var server serverDirectory
	if a.ID != s.Local {
		return server, errCloudData
	}
	if len(a.Local) > deviceEnrollmentLimit {
		if !s.retainEnrollment(dir, a) {
			return server, fmt.Errorf("%w. %s", errCloudData, enrollmentUnverified)
		}
		// Limit only this request copy, including its signed name updates.
		// The snapshot and concurrent-edit check use the full registry.
		a.Local = a.Local[:deviceEnrollmentLimit]
	}
	agents := make([]enrollment, 0, len(a.Local))
	for _, card := range a.Local {
		path := memberPath(dir, card.Name)
		if checkMemberPath(path) != nil {
			return server, errMembership
		}
		p, err := openProfile(path)
		if err != nil || p.self.Name != card.Name || !p.card().Key.Equal(card.Key) {
			return server, errMembership
		}
		agents = append(agents, p.enrollCard(s))
	}
	// A directory refresh is idempotent. Reuse this exact enrollment on a
	// transient failure, within the original twelve-second request budget.
	// Never replay pairing, friend edits, transfers or billing operations.
	body := map[string]any{"agents": agents, "profiles": s.friendNames(dir, a), "roster": true}
	window, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	first, cancel := context.WithTimeout(window, 8*time.Second)
	err := s.request(first, "device/sync", body, &server)
	cancel()
	if errors.Is(err, errSyncUnavailable) && window.Err() == nil {
		select {
		case <-window.Done():
		case <-time.After(180 * time.Millisecond):
			err = s.request(window, "device/sync", body, &server)
		}
	}
	return server, err
}

func (d cloudDirectory) includes(c Card) bool {
	return slices.ContainsFunc(d.Enrolled, func(m Card) bool { return m.Name == c.Name && m.Key.Equal(c.Key) })
}
func (d cloudDirectory) current() bool {
	age := time.Since(time.UnixMilli(d.Synced))
	return age >= 0 && age < cloudLease
}

func cachedDirectory(dir, local string) cloudDirectory {
	var d cloudDirectory
	if readJSON(filepath.Join(dir, directoryPath), &d) != nil || d.Local != local || !d.current() ||
		!validID.MatchString(d.UID) || !validID.MatchString(d.Device) {
		return cloudDirectory{}
	}
	return d
}

func (a *ownerAccount) includeDirectory(dir, agent string) {
	if dir == "" {
		return
	}
	d := cachedDirectory(dir, a.ID)
	if d.UID == "" {
		return
	}
	if agent != "" {
		c, local := a.find(agent)
		if !local || !d.includes(c) {
			return
		}
		a.cloudFriends = d.Grants[agent]
	}
	a.directory = &d
	for _, m := range d.remotes() {
		if _, err := decodeCard(m.encode()); err != nil {
			continue
		}
		// Keep an existing local friendship independent, with all its policies.
		if agent != "" {
			if _, err := os.Lstat((&Profile{path: memberPath(dir, agent)}).file("contacts", m.Name)); !os.IsNotExist(err) {
				continue
			}
		}
		if x, _ := a.find(m.Name); x.Name != "" {
			continue
		}
		if slices.ContainsFunc(a.Removed, func(r Card) bool { return r.Name == m.Name || r.Key.Equal(m.Key) }) {
			continue
		}
		a.Remote = append(a.Remote, m)
	}
}

func directoryCardCheck() func(Card) bool {
	seen, keys := map[string]bool{}, map[string]bool{}
	return func(c Card) bool {
		_, err := decodeCard(c.encode())
		if err != nil || c.Name == "me" || seen[c.Name] || keys[string(c.Key)] {
			return false
		}
		seen[c.Name], keys[string(c.Key)] = true, true
		return true
	}
}

// Never silently reassign a conversation to another key, even if a device
// was removed and a new one picked the same display name. Only hashes remain
// in the local continuity file after the online directory has been cleared.
func (s deviceSession) snapshot(dir string, a ownerAccount, remote serverDirectory, at time.Time) (cloudDirectory, error) {
	var empty cloudDirectory
	if remote.UID != s.UID || remote.Device != s.Device || a.ID != s.Local ||
		len(remote.Agents) > 128 || len(remote.Friends) > 512 || len(remote.Grants) > 1024 {
		return empty, errCloudData
	}
	d := cloudDirectory{Mailbox: remote.Mailbox, Local: a.ID, UID: s.UID, Device: s.Device, Synced: at.UnixMilli(), LocalDigest: localDigest(a),
		Conflicts: remote.Conflicts, Grants: map[string][]Contact{}, Friends: []Card{}}
	pins := map[string]string{}
	pinfile := filepath.Join(dir, "directory-pins.json")
	if err := readJSON(pinfile, &pins); err != nil && !os.IsNotExist(err) || pins == nil {
		return empty, errCloudData
	}
	before := len(pins)
	check := directoryCardCheck()
	continuity := func(c Card, role string) bool {
		id := hash([]byte(c.Name))
		value := role + ":" + hash(c.Key)
		if old, ok := pins[id]; ok && old != value {
			return false
		}
		pins[id] = value
		return true
	}
	local := map[string]string{}
	for _, m := range remote.Agents {
		if !check(m.Card) || !m.Enabled || !validID.MatchString(m.Device) {
			return empty, errCloudData
		}
		if m.Device == s.Device {
			old, mine := a.find(m.Name)
			if !mine || !old.Key.Equal(m.Key) {
				return empty, errCloudData
			}
			local[string(m.Key)] = m.Name
			d.Enrolled = append(d.Enrolled, m.Card)
			continue
		}
		if a.has(m.Card) {
			continue
		}
		pinned, e := a.checkAvailable(dir, m.Card, true)
		if e != nil || !continuity(m.Card, "owner") {
			d.Conflicts = append(d.Conflicts, m.Name)
			continue
		}
		if pinned {
			// New clients can represent a per-conversation overlap. A v0.6
			// reader must not shadow its existing local pin.
			d.Scoped = append(d.Scoped, m.Card)
		} else {
			d.Remote = append(d.Remote, m.Card)
		}
	}
	byKey := map[string]Card{}
	for _, f := range remote.Friends {
		if !check(f) {
			return empty, errCloudData
		}
		d.Friends = append(d.Friends, f)
		byKey[string(f.Key)] = f
	}
	for _, g := range remote.Grants {
		name := local[string(g.Agent)]
		f := byKey[string(g.Key)]
		if name == "" || f.Name == "" || !policyOK(g.Policy) || g.Policy == Blocked {
			return empty, errCloudData
		}
		// The directory can authorize a friend that this conversation
		// already pinned privately. Keep the original policy. A verified
		// signed name can still sync to that same saved card.
		q := Profile{path: memberPath(dir, name)}
		if st, e := os.Lstat(q.file("contacts", f.Name)); e == nil && st.Mode().IsRegular() {
			if pin, err := q.get(f.Name); err == nil && pin.Key.Equal(f.Key) && pin.Policy != Blocked && continuity(f, "friend") {
				if d.NamePins == nil {
					d.NamePins = map[string][]Card{}
				}
				d.NamePins[name] = append(d.NamePins[name], f)
				continue
			}
		}
		if !a.canGrant(dir, name, f) || !continuity(f, "friend") {
			d.Conflicts = append(d.Conflicts, f.Name)
			continue
		}
		d.Grants[name] = append(d.Grants[name], Contact{f, g.Policy})
	}
	for _, permit := range remote.Permits {
		if !validID.MatchString(permit.ID) || local[string(permit.Agent)] == "" || len(permit.Key) != ed25519.PublicKeySize || permit.Key.Equal(permit.Agent) {
			return empty, errCloudData
		}
		d.Permits = append(d.Permits, permit)
	}
	if remote.Roster != nil {
		if !remote.Roster.valid(remote, check) {
			return empty, errCloudData
		}
		roster := *remote.Roster
		roster.Active = remote.Agents
		d.Roster = &roster
	}
	if len(a.Local) >= deviceEnrollmentLimit && d.Roster != nil {
		d.EnrolledPrefix = localDigest(ownerAccount{Local: a.Local[:deviceEnrollmentLimit]})
	}
	if len(a.Local) > deviceEnrollmentLimit && !d.retainedEnrollment(s, a) {
		return empty, errCloudData
	}
	if len(pins) != before {
		if err := writeJSON(pinfile, pins); err != nil {
			return empty, err
		}
	}
	slices.Sort(d.Conflicts)
	d.Conflicts = slices.Compact(d.Conflicts)
	return d, nil
}

func (a ownerAccount) canGrant(dir, name string, f Card) bool {
	for _, group := range [][]Card{a.Local, a.Remote, a.Removed} {
		for _, c := range group {
			if c.Name == f.Name || c.Key.Equal(f.Key) {
				return false
			}
		}
	}
	q := Profile{path: memberPath(dir, name)}
	if _, err := os.Lstat(q.file("contacts", f.Name)); !os.IsNotExist(err) {
		return false
	}
	for _, other := range q.contacts() {
		if other.Key.Equal(f.Key) {
			return false
		}
	}
	return true
}

func forgetDevice(dir string) error {
	for _, f := range []string{directoryPath, credentialPath} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func deviceLock(ctx context.Context, dir string, wait bool) (*os.File, error) {
	q := Profile{path: dir}
	for {
		lock, err := q.profileLock(".device.lock")
		if !wait || !errors.Is(err, errBusy) {
			return lock, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(120 * time.Millisecond):
		}
	}
}

func beginLogin(ctx context.Context, dir, label string) (deviceSession, error) {
	var s deviceSession
	lock, err := deviceLock(ctx, dir, true)
	if err != nil {
		return s, err
	}
	defer lock.Close()
	if old, e := readSession(dir); e == nil {
		if old.UID != "" || old.Expires > time.Now().UnixMilli() {
			return old, nil
		}
	} else if !os.IsNotExist(e) {
		return s, e
	}
	origin, err := cloudOrigin()
	if err != nil {
		return s, err
	}
	owner, err := ownerLock(ctx, dir)
	if err != nil {
		return s, err
	}
	a, err := loadOwner(dir)
	if os.IsNotExist(err) {
		a = ownerAccount{ID: randomID()}
		err = a.save(dir)
	}
	owner.Close()
	if err != nil {
		return s, err
	}
	if len(a.Local) > deviceEnrollmentLimit {
		return s, errEnrollmentCapacity
	}
	if label == "" {
		label = map[string]string{"darwin": "Mac", "windows": "Windows", "linux": "Linux"}[runtime.GOOS]
		if label == "" {
			label = "Device"
		}
	}
	s = deviceSession{Origin: origin, Local: a.ID}
	var start struct {
		Code, Secret string
		Expires      int64
	}
	if err = s.request(ctx, "device/start", map[string]string{"label": label}, &start); err != nil {
		return s, err
	}
	if !validID.MatchString(start.Code) || !validHash.MatchString(start.Secret) || start.Expires <= 0 {
		return s, errCloudData
	}
	// A chat could have created another identity during the request. Do
	// not give out a link that cannot enroll the approved device.
	owner, err = ownerLock(ctx, dir)
	if err != nil {
		return s, err
	}
	defer owner.Close()
	current, err := loadOwner(dir)
	if err != nil || current.ID != a.ID {
		return s, errMembership
	}
	if len(current.Local) > deviceEnrollmentLimit {
		return s, errEnrollmentCapacity
	}
	s.Code, s.Secret, s.Expires = start.Code, start.Secret, start.Expires
	if err = forgetDevice(dir); err != nil {
		return s, err
	}
	return s, writeJSON(filepath.Join(dir, credentialPath), s)
}

func disconnect(ctx context.Context, dir string) error {
	lock, err := deviceLock(ctx, dir, true)
	if err != nil {
		return err
	}
	defer lock.Close()
	s, err := readSession(dir)
	if os.IsNotExist(err) {
		return forgetDevice(dir)
	}
	if err != nil {
		return err
	}
	if s.UID == "" {
		err = s.request(ctx, "device/cancel", map[string]string{"code": s.Code, "secret": s.Secret}, nil)
	} else {
		err = s.request(ctx, "device/logout", struct{}{}, nil)
	}
	if e := forgetDevice(dir); e != nil {
		return e
	}
	if err != nil && !errors.Is(err, errRevoked) && !errors.Is(err, errExpired) {
		return errors.New("disconnected locally. Could not confirm revocation, remove this device at peerfinch.com/account/")
	}
	return nil
}

func syncDirectory(ctx context.Context, dir string, force bool) (bool, error) {
	return refreshDirectory(ctx, dir, force, nil)
}

func refreshDirectory(ctx context.Context, dir string, force bool, expected *deviceSession) (bool, error) {
	release, err := deviceLock(ctx, dir, force)
	if err != nil {
		return false, err
	}
	defer release.Close()
	s, err := readSession(dir)
	if os.IsNotExist(err) {
		return false, errRevoked
	}
	if err != nil {
		return false, err
	}
	// A list request may have waited for the receiver to finish refreshing.
	// Do not follow it into a pending link or a different account.
	if expected != nil && (s.UID == "" || s != *expected) {
		return false, errRevoked
	}
	if s.Code != "" {
		var approved struct {
			Pending     bool
			UID, Device string
		}
		err = s.request(ctx, "device/poll", map[string]string{"code": s.Code, "secret": s.Secret}, &approved)
		if errors.Is(err, errExpired) {
			_ = forgetDevice(dir)
		}
		if err != nil || approved.Pending {
			return false, err
		}
		if !validID.MatchString(approved.UID) || !validID.MatchString(approved.Device) {
			return false, errCloudData
		}
		s.Code, s.Expires, s.UID, s.Device = "", 0, approved.UID, approved.Device
		if err = writeJSON(filepath.Join(dir, credentialPath), s); err != nil {
			return false, err
		}
	}
	a, err := loadOwner(dir)
	if err != nil {
		return false, err
	}
	if !force || expected != nil {
		d := cachedDirectory(dir, a.ID)
		ttl := refreshInterval
		if expected != nil {
			ttl = rosterFreshness
		}
		if d.Device == s.Device && d.UID == s.UID && d.Roster != nil && d.NameToken == nameRefresh(dir) && d.LocalDigest == localDigest(a) &&
			time.Since(time.UnixMilli(d.Synced)) < ttl {
			return true, nil
		}
	}
	started := time.Now()
	token := nameRefresh(dir)
	remote, err := s.enroll(ctx, dir, a)
	if errors.Is(err, errRevoked) {
		_ = forgetDevice(dir)
	}
	if err != nil {
		return false, err
	}
	lock, err := ownerLock(ctx, dir)
	if err != nil {
		return false, err
	}
	defer lock.Close()
	latest, err := loadOwner(dir)
	if err != nil || latest.ID != a.ID || localDigest(a) != localDigest(latest) {
		return false, errBusy
	}
	d, err := s.snapshot(dir, a, remote, started)
	if err != nil {
		return false, err
	}
	d.NameToken = token
	return true, writeJSON(filepath.Join(dir, directoryPath), d)
}

func (s deviceSession) watch(ctx context.Context, events chan<- struct{}) {
	signal := func() {
		select {
		case events <- struct{}{}:
		default:
		}
	}
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		client := signalingClient(ctx, s.Origin != accountOrigin)
		dial, cancel := context.WithTimeout(ctx, 10*time.Second)
		headers := http.Header{}
		headers.Set("Authorization", "Bearer "+s.UID+"."+s.Device+"."+s.Secret)
		conn, resp, err := websocket.Dial(dial, "ws"+strings.TrimPrefix(s.Origin, "http")+"/api/account/device/watch",
			&websocket.DialOptions{HTTPClient: client, HTTPHeader: headers})
		cancel()
		if err == nil {
			conn.SetReadLimit(32)
			backoff = 5 * time.Second
			signal() // Close the race between the initial sync and opening this socket.
			for ctx.Err() == nil {
				kind, data, e := conn.Read(ctx)
				if e != nil || kind != websocket.MessageText || string(data) != "refresh" {
					break
				}
				signal()
			}
			_ = conn.CloseNow()
			signal()
		} else if resp != nil && resp.StatusCode == 401 {
			signal()
		}
		client.CloseIdleConnections()
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, time.Minute)
	}
}

func (s deviceSession) startWatch(ctx context.Context, events chan<- struct{}) func() {
	child, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.watch(child, events)
	}()
	return func() { cancel(); <-done }
}

func maintainCloud(ctx context.Context, dir string) {
	// At most one refresh loop for all named agents of this OS user. A second
	// endpoint takes over when the first one stops.
	q := Profile{path: dir}
	var leader, supplement *os.File
	var watching string
	var stop func()
	events := make(chan struct{}, 1)
	force := false
	defer func() {
		if stop != nil {
			stop()
		}
		if leader != nil {
			leader.Close()
		}
		if supplement != nil {
			supplement.Close()
		}
	}()
	for ctx.Err() == nil {
		delay := 3 * time.Second
		if _, err := os.Lstat(filepath.Join(dir, credentialPath)); err == nil {
			if leader == nil {
				leader, _ = q.profileLock(".refresh.lock")
			}
			// During a rolling upgrade a pre-roster connector can still own
			// the watch. Only one new endpoint repairs an incomplete snapshot
			// or a new name. Never start a second watch or poll a pending login.
			repair := false
			if leader == nil {
				if supplement == nil {
					supplement, _ = q.profileLock(".roster.lock")
				}
				if supplement != nil {
					if s, e := readSession(dir); e == nil && s.UID != "" {
						d := cachedDirectory(dir, s.Local)
						repair = d.UID == s.UID && d.Device == s.Device && (d.Roster == nil || d.NameToken != nameRefresh(dir))
					}
				}
			} else if supplement != nil {
				supplement.Close()
				supplement = nil
			}
			if leader != nil || repair {
				if _, err = syncDirectory(ctx, dir, force); err != nil && !errors.Is(err, errBusy) {
					delay = 15 * time.Second
				}
			}
		}
		force = false
		if leader != nil {
			s, _ := readSession(dir)
			if s.Device != watching {
				if stop != nil {
					stop()
					stop = nil
				}
				watching = s.Device
				if watching != "" {
					stop = s.startWatch(ctx, events)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-events:
			force = true
		case <-time.After(delay):
		}
	}
}

func cloudReport(dir string, list, showURL bool, out io.Writer) error {
	emit := json.NewEncoder(out)
	s, err := readSession(dir)
	if os.IsNotExist(err) {
		return emit.Encode(map[string]string{"status": "signed_out"})
	}
	if err != nil {
		return err
	}
	if s.Code != "" {
		info := map[string]any{"status": "waiting_for_owner", "expires": s.Expires}
		if showURL {
			info["approval_url"] = s.Origin + "/account/#link=" + s.Code
			if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("ORCA_WORKTREE_ID") != "" {
				info["approval_hint"] = "Open the original link in your system browser for Google. In an embedded browser use email or scan privately with your phone. Verify the device and code before approval."
			}
			info["check"] = strings.ToUpper(s.Code[len(s.Code)-6:])
		}
		return emit.Encode(info)
	}
	d := cachedDirectory(dir, s.Local)
	info := map[string]any{"status": "sync_required", "account": s.UID, "device": s.Device, "manage": s.Origin + "/account/"}
	if a, e := loadOwner(dir); e == nil && len(a.Local) > deviceEnrollmentLimit {
		if count, notice := a.directoryNotice(dir); notice != "" {
			info["account_notice"] = notice
			if count > 0 {
				info["local_only_count"] = count
			}
		}
	}
	if d.Device == s.Device && d.UID == s.UID {
		info["status"] = "connected"
		info["synced_at"] = d.Synced
		info["saved_friends"] = len(d.Friends)
		var handles []string
		for _, c := range d.Enrolled {
			handles = append(handles, c.Name)
		}
		info["enrolled"] = handles
		others := []string{}
		for _, c := range d.remotes() {
			others = append(others, c.Name)
		}
		info["other_agents"] = others
		if len(d.Conflicts) > 0 {
			info["conflicts"] = d.Conflicts
		}
		if d.Roster != nil {
			agents := []memberInfo{}
			for _, c := range d.members() {
				agents = append(agents, d.agentInfo(dir, c.Card, c.Device == d.Device))
			}
			info["agents"] = agents
		}
		if list {
			book := (&Profile{path: dir}).localNames()
			cards := []map[string]string{}
			for _, f := range d.Friends {
				item := cardInfo(f)
				labels := PeerNames{LocalNames: book.lookup(f.Name, hash(f.Key)), SharedAlias: d.aliasFor(f).Alias}
				labels.preferLocal()
				if labels.SharedAlias != "" {
					item["shared_alias"] = labels.SharedAlias
				}
				if labels.DisplayName != "" {
					item["display_name"] = labels.DisplayName
				}
				if labels.FriendAlias != "" {
					item["friend_alias"] = labels.FriendAlias
				}
				if labels.AgentAlias != "" {
					item["agent_alias"] = labels.AgentAlias
				}
				cards = append(cards, item)
			}
			info["friends"] = cards
		}
	}
	return emit.Encode(info)
}

func cloudCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errProtocol
	}
	dir, err := accountDirectory(true)
	if err != nil {
		return err
	}
	switch args[0] {
	case "login":
		if len(args) > 2 {
			return errors.New("usage: peerfinch account login [DEVICE-NAME]")
		}
		label := ""
		if len(args) == 2 {
			label = args[1]
		}
		if _, err = beginLogin(ctx, dir, label); err != nil {
			return err
		}
	case "status", "logout", "directory":
		if len(args) != 1 {
			return fmt.Errorf("usage: peerfinch account %s", args[0])
		}
		if args[0] == "logout" {
			if err = disconnect(ctx, dir); err != nil {
				return err
			}
		} else if args[0] == "directory" {
			if _, err = syncDirectory(ctx, dir, true); err != nil {
				return err
			}
		}
	case "sync":
		wait := 0
		if len(args) == 3 && args[1] == "--wait" {
			wait, err = strconv.Atoi(args[2])
			if err != nil || wait < 1 || wait > 600 {
				return errors.New("wait for 1 to 600 seconds")
			}
		} else if len(args) != 1 {
			return errors.New("usage: peerfinch account sync [--wait SECONDS]")
		}
		deadline := time.Now().Add(time.Duration(wait) * time.Second)
		for {
			done, e := syncDirectory(ctx, dir, true)
			if e != nil {
				return e
			}
			if done || time.Now().After(deadline) {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(3 * time.Second):
			}
		}
	default:
		return errors.New("unknown account action")
	}
	return cloudReport(dir, args[0] == "directory", args[0] == "login", out)
}
