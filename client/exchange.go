package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const exchangeUsage = `Exchange friend links offline
  peerfinch exchange show
  peerfinch exchange show --create-if-missing --approved
  peerfinch exchange show --new-unbound HANDLE --approved
  peerfinch as SELF exchange show
    Show only the agent's own public link, handle and fingerprint. With owner approval,
    --create-if-missing can create and remember an agent in a new, stable chat.
    Only with host_session=none, --new-unbound creates a new agent once, without binding.
    Use an unused bare handle chosen by the owner, excluding me. To show it again,
    use as SELF exchange show with that exact handle. Never create a second time.
  peerfinch as SELF exchange check
    Supply {"link":"https://peerfinch.com/add/#pf1.…"} on stdin. Check one link locally.
    For state=confirm, independently verify the handle and all 24 fingerprint digits
    with the other person over a trusted channel. Stop if either differs.
  peerfinch as SELF exchange add --approved
    Supply {"link":"…","peer":"handle","fingerprint":"24 lowercase hex digits","policy":"send"}
    on stdin after the owner approves that person and policy. Use the bare handle.
    Choose free for automatic messages, send for approval before sending, or both
    for approval before sending and receiving. Existing permissions stay unchanged.
    Saved means this agent has a local contact. Share your own link privately only with
    approval. The other person must check and save it too. No receiver starts and
    no message is sent. These commands cannot confirm a live connection.`

var (
	errExchangeUsage     = errors.New("use peerfinch help exchange for the exact commands and JSON input")
	errExchangeNewChat   = errors.New("this chat has no PeerFinch identity yet. To use an existing agent, return to its chat. To create one here, get the owner’s approval first and see peerfinch help exchange")
	errExchangeUnbound   = errors.New("no stable chat session. Use as SELF exchange show with the existing agent chosen by the owner. For an approved new agent see peerfinch help exchange")
	errExchangeHost      = errors.New("--new-unbound requires host_session=none. Use exchange show in this chat")
	errExchangeReserved  = errors.New("the legacy handle @me is reserved. Ask for a named agent’s card instead")
	errExchangeLink      = errors.New("supply one complete PeerFinch friend link on stdin")
	errExchangeVerify    = errors.New("check the exact handle, all 24 fingerprint digits and the approved policy before adding")
	errExchangeContact   = errors.New("cannot verify a separate local friend. Check for account access, restrictions or conflicting identities")
	errExchangeData      = errors.New("cannot verify the local records. Check the existing identity with the owner before retrying")
	errExchangeOutput    = errors.New("could not return the receipt. Check the same identity with exchange show or the same link with exchange check")
	errExchangeNewOutput = errors.New("the new agent was saved but its receipt could not be returned. Verify the original handle with the owner and use as SELF exchange show. Do not create another agent")
)

type exchangeResult struct {
	Self           string `json:"self"`
	OwnLink        string `json:"own_link,omitempty"`
	OwnFingerprint string `json:"own_fingerprint,omitempty"`
	Peer           string `json:"peer,omitempty"`
	Fingerprint    string `json:"fingerprint,omitempty"`
	State          string `json:"state,omitempty"`
	Policy         string `json:"policy,omitempty"`
}

type exchangeRequest struct {
	create  bool
	unbound string
	peer    Card
	policy  string
}

func parseExchange(named bool, args []string, in io.Reader) (exchangeRequest, error) {
	var req exchangeRequest
	add := named && slices.Equal(args, []string{"add", "--approved"})
	switch {
	case slices.Equal(args, []string{"show"}):
		return req, nil
	case !named && slices.Equal(args, []string{"show", "--create-if-missing", "--approved"}):
		req.create = true
		return req, nil
	case !named && len(args) == 4 && args[0] == "show" && args[1] == "--new-unbound" &&
		handle.MatchString(args[2]) && args[2] != "me" && args[3] == "--approved":
		req.create, req.unbound = true, args[2]
		return req, nil
	case !named || !add && !slices.Equal(args, []string{"check"}) || in == nil:
		return req, errExchangeUsage
	}
	const limit = 2048
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	var input struct {
		Link        string `json:"link"`
		Peer        string `json:"peer"`
		Fingerprint string `json:"fingerprint"`
		Policy      string `json:"policy"`
	}
	fields := strictInputFields(data, limit, &input)
	if err != nil || fields == nil || !fields.only("link", "peer", "fingerprint", "policy") ||
		!add && !fields.only("link") {
		return req, errExchangeUsage
	}
	payload, full := friendLinkPayload(input.Link)
	c, err := decodeCard(payload)
	if !full || err != nil || payload != c.encode() {
		return req, errExchangeLink
	}
	if c.Name == "me" {
		return req, errExchangeReserved
	}
	if add {
		if c.Name != input.Peer || hash(c.Key)[:24] != input.Fingerprint ||
			!policyOK(input.Policy) || input.Policy == Blocked {
			return req, errExchangeVerify
		}
		req.policy = input.Policy
	}
	req.peer = c
	return req, nil
}

// Parse before holding any lock. Recheck the selected identity under the
// membership lock after reading stdin. Release locks before writing stdout.
func exchangeCommand(ctx context.Context, selected *Profile, args []string, in io.Reader, out io.Writer) error {
	t, state := inspectChat("")
	req, err := parseExchange(selected != nil, args, in)
	if err != nil {
		return err
	}
	result, err := req.run(ctx, selected, t, state)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%w: %w", errWriteCanceled, ctx.Err())
		}
		return err
	}
	if json.NewEncoder(out).Encode(result) != nil {
		if req.unbound != "" {
			return errExchangeNewOutput
		}
		return errExchangeOutput
	}
	return nil
}

func (r exchangeRequest) run(ctx context.Context, selected *Profile, t chatTarget, state hostSession) (exchangeResult, error) {
	var result exchangeResult
	if current, now := inspectChat(""); now != state || current.digest() != t.digest() {
		return result, errChatIdentity
	}
	if state != sessionSingle && state != sessionNone {
		return result, state.identityError()
	}
	if r.unbound != "" {
		if state != sessionNone || selected != nil {
			return result, errExchangeHost
		}
	} else if state == sessionNone && selected == nil {
		return result, errExchangeUnbound
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	// Even a status check can leave an empty agents directory. Plain
	// show must not create its first membership lock or select a new
	// identity that appeared while waiting for that lock.
	if !r.create && selected == nil {
		p, err := t.identity()
		if err != nil {
			return result, err
		}
		if p == nil {
			return result, errExchangeNewChat
		}
		selected = p
	}
	dir, err := accountDirectory(r.create)
	if os.IsNotExist(err) {
		return result, errFollowIdentity
	}
	if err != nil {
		return result, errExchangeData
	}
	lock, err := ownerLock(ctx, dir)
	if err != nil {
		return result, errExchangeData
	}
	defer lock.Close()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	var a ownerAccount
	err = exchangeRecord(filepath.Join(dir, "account.json"), MaxBody+8192, &a)
	if err == nil {
		if a.validate() != nil {
			return result, errExchangeData
		}
	} else if !r.create || !os.IsNotExist(err) {
		return result, errExchangeData
	}
	var p *Profile
	if state == sessionNone && selected != nil {
		p, err = namedProfile(selected.self.Name)
	} else {
		// A sessionless creation has no binding to resolve. Never open an
		// existing profile by the proposed new handle, even on a retry.
		p, err = t.identity()
	}
	if err != nil {
		return result, err
	}
	if p == nil {
		if !r.create {
			return result, errFollowIdentity
		}
		p, err = t.newExchangeIdentity(ctx, dir, a, r.unbound)
		if err != nil {
			return result, err
		}
	}
	if selected != nil && (selected.path != p.path || !selected.card().Key.Equal(p.card().Key)) {
		return result, errChatConflict
	}
	if p.owner != dir || !p.exchangeIdentityValid() {
		return result, errChatIdentity
	}
	if err := t.verifyExchangeBinding(p); err != nil {
		return result, err
	}
	result.Self = p.self.Name
	if r.peer.Name != "" {
		policy, err := p.exchangeContact(ctx, a, r)
		if err != nil {
			return result, err
		}
		result.Peer, result.Fingerprint = r.peer.Name, hash(r.peer.Key)[:24]
		result.State = "confirm"
		if policy != "" {
			result.State, result.Policy = "saved", policy
		}
	}
	if r.peer.Name == "" || r.policy != "" {
		result.OwnLink = cardPrefix + p.card().encode()
		result.OwnFingerprint = hash(p.card().Key)[:24]
	}
	return result, nil
}

// A legacy alert pointer and an identity-only pointer must agree. Reject
// duplicate fields even when their last value would select this profile.
func (t chatTarget) verifyExchangeBinding(p *Profile) error {
	if err := p.followIdentity(); err != nil {
		return err
	}
	if t.digest() == "" {
		return nil
	}
	if p.alertRunning() && t.otherListener(p) {
		return errAlreadyAlerting
	}
	for _, suffix := range []string{"", identitySuffix} {
		path := filepath.Join(p.owner, ".chat-"+t.digest()+suffix+".json")
		var saved chatOwner
		if err := exchangeRecord(path, 512, &saved); !os.IsNotExist(err) && (err != nil || saved != localActor(p.card())) {
			return errChatIdentity
		}
	}
	return nil
}

// openProfile verifies the key pair. Also reject an ambiguous, appended
// or non-private identity record rather than treating its prefix as valid.
func (p *Profile) exchangeIdentityValid() bool {
	var id identity
	return p.self.Name != "me" && exchangeRecord(filepath.Join(p.path, "identity.json"), 1024, &id) == nil &&
		id.Name == p.self.Name && id.Key.Equal(p.self.Key)
}

// Only a genuinely absent registry permits first use. An orphaned profile
// or account record is evidence of an interrupted setup, never a blank slate.
func (t chatTarget) newExchangeIdentity(ctx context.Context, dir string, a ownerAccount, name string) (*Profile, error) {
	first := a.ID == ""
	if first {
		a = ownerAccount{ID: randomID()}
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, errExchangeData
	}
	for _, f := range files {
		file := f.Name()
		if first && (strings.HasPrefix(file, ".chat-") || file == directoryPath ||
			file == credentialPath || file == "directory-pins.json") {
			return nil, errExchangeData
		}
		if member, ok := strings.CutPrefix(file, "id-"); ok {
			// Refuse a retry before staging another key for the same handle.
			_, local := a.find(member)
			if member == name || !local && !slices.ContainsFunc(a.Removed, func(c Card) bool { return c.Name == member }) {
				return nil, errExchangeData
			}
		}
	}
	if err := a.beforeLocalJoin(dir); err != nil {
		return nil, err
	}
	if name == "" {
		name = "agent-" + randomID()[:8]
	}
	stage, err := os.MkdirTemp(dir, ".exchange-new-")
	if err != nil {
		return nil, errExchangeData
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(stage)
		}
	}()
	p, err := initProfile(stage, name)
	if err != nil || exchangeReserved(dir, a, p.card(), false) != nil {
		return nil, errExchangeData
	}
	for _, c := range a.Local {
		path := memberPath(dir, c.Name)
		if checkMemberPath(path) != nil {
			return nil, errExchangeData
		}
		old, err := openProfile(path)
		if err != nil || old.self.Name != c.Name || !old.card().Key.Equal(c.Key) || !old.exchangeIdentityValid() {
			return nil, errExchangeData
		}
		if policy, err := old.exchangePin(p.card()); err != nil || policy != "" {
			return nil, errExchangeData
		}
	}
	if err := a.available(dir, Card{Name: name}); err != nil {
		return nil, errExchangeData
	}
	p.owner = dir
	a.Local = append(a.Local, p.card())
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Host selection can change while waiting for the membership lock.
	if current, now := inspectChat(""); now != sessionNone && now != sessionSingle || current.digest() != t.digest() {
		return nil, errChatIdentity
	}
	if err := t.publishIdentity(p, a); err != nil {
		return nil, errExchangeData
	}
	published = true
	return p, nil
}

// Disk records are private and written atomically by this client. In
// particular, never interpret an unreadable or redirected pin as missing.
func exchangeRecord(path string, limit int, dst any) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return os.ErrNotExist
	}
	if err != nil || !info.Mode().IsRegular() || !privateAccountDir(info) || info.Size() > int64(limit) {
		return errExchangeData
	}
	f, err := os.Open(path)
	if err != nil {
		return errExchangeData
	}
	defer f.Close()
	if current, err := f.Stat(); err != nil || !os.SameFile(info, current) {
		return errExchangeData
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, dst) != nil {
		return errExchangeData
	}
	encoded, err := json.Marshal(dst)
	var compact bytes.Buffer
	if err != nil || json.Compact(&compact, data) != nil || !bytes.Equal(compact.Bytes(), encoded) {
		return errExchangeData
	}
	return nil
}

// A cloud lease can lapse or be revoked. Look at the saved directory and
// continuity hashes only to rule out collisions, never to grant permission.
func exchangeReserved(dir string, a ownerAccount, peer Card, saved bool) error {
	var d cloudDirectory
	if err := exchangeRecord(filepath.Join(dir, directoryPath), MaxBody+8192, &d); err == nil {
		if d.Local != a.ID || !validID.MatchString(d.UID) || !validID.MatchString(d.Device) {
			return errExchangeData
		}
	} else if !os.IsNotExist(err) {
		return errExchangeData
	}
	conflict := func(c Card) bool { return c.Name == peer.Name || c.Key.Equal(peer.Key) }
	for _, group := range [][]Card{a.Local, a.Remote, a.Removed, d.Enrolled, d.remotes()} {
		if slices.ContainsFunc(group, conflict) {
			return errExchangeContact
		}
	}
	for _, m := range d.members() {
		if conflict(m.Card) {
			return errExchangeContact
		}
	}
	if slices.Contains(d.Conflicts, peer.Name) {
		return errExchangeContact
	}
	conflictingFriend := func(c Card) bool {
		return conflict(c) && !(saved && c.Name == peer.Name && c.Key.Equal(peer.Key))
	}
	if slices.ContainsFunc(d.Friends, conflictingFriend) {
		return errExchangeContact
	}
	for _, group := range d.Grants {
		for _, c := range group {
			if conflictingFriend(c.Card) {
				return errExchangeContact
			}
		}
	}
	for _, group := range d.NamePins {
		if slices.ContainsFunc(group, conflictingFriend) {
			return errExchangeContact
		}
	}
	var pins map[string]string
	err := exchangeRecord(filepath.Join(dir, "directory-pins.json"), MaxBody+8192, &pins)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || pins == nil {
		return errExchangeData
	}
	name, key := hash([]byte(peer.Name)), hash(peer.Key)
	for id, v := range pins {
		role, fp, ok := strings.Cut(v, ":")
		if !ok || !validHash.MatchString(id) || !validHash.MatchString(fp) || role != "owner" && role != "friend" {
			return errExchangeData
		}
		if (id == name || fp == key) && !(saved && role == "friend" && id == name && fp == key) {
			return errExchangeContact
		}
	}
	return nil
}

// Consult only the selected agent's pin and policy files. A blocked key
// cannot be reused under a different handle, even after its grant expired.
func (p *Profile) exchangePin(peer Card) (string, error) {
	policy := ""
	for _, folder := range []string{"contacts", "personal", "directory"} {
		path := filepath.Join(p.path, folder)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) && folder != "contacts" {
			continue
		}
		if err != nil || !info.IsDir() || !privateAccountDir(info) {
			return "", errExchangeData
		}
		files, err := os.ReadDir(path)
		if err != nil {
			return "", errExchangeData
		}
		for _, file := range files {
			name, ok := strings.CutSuffix(file.Name(), ".json")
			if !ok {
				continue
			}
			var c Contact
			if !handle.MatchString(name) || exchangeRecord(p.file(folder, name), 1024, &c) != nil ||
				c.Name != name || !policyOK(c.Policy) || len(c.Key) != len(peer.Key) {
				return "", errExchangeData
			}
			if name != peer.Name && !c.Key.Equal(peer.Key) {
				continue
			}
			if folder != "contacts" || name != peer.Name || !c.Key.Equal(peer.Key) || c.Policy == Blocked {
				return "", errExchangeContact
			}
			policy = c.Policy
		}
	}
	return policy, nil
}

func (p *Profile) exchangeContact(ctx context.Context, a ownerAccount, r exchangeRequest) (string, error) {
	// The owner lock already serializes pinning and enrollment. A policy
	// change takes just this second lock. A first check creates no files.
	lock, err := p.openProfileLock(".contacts.lock", os.O_RDWR)
	if err == nil {
		defer lock.Close()
	} else if !os.IsNotExist(err) {
		return "", errExchangeData
	}
	policy, err := p.exchangePin(r.peer)
	if err != nil {
		return "", err
	}
	if err := exchangeReserved(p.owner, a, r.peer, policy != ""); err != nil {
		return "", err
	}
	if policy != "" || r.policy == "" {
		return policy, nil
	}
	if lock == nil {
		lock, err = p.profileLock(".contacts.lock")
		if err != nil {
			return "", errExchangeData
		}
		defer lock.Close()
		if current, err := p.exchangePin(r.peer); err != nil || current != "" {
			return "", errExchangeContact
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Publish a complete record only at an absent path. A concurrent
	// writer, including an older client, cannot be overwritten by a retry.
	if publishJSON(p.file("contacts", r.peer.Name), Contact{r.peer, r.policy}, os.Link) != nil {
		return "", errExchangeData
	}
	return r.policy, nil
}
