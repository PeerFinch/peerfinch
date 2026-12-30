package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// A first-connection hint for hosts that consume the CLI directly. It belongs
// to the creation result only. No role, conversation or proposed name is saved.
const aliasPrompt = "If the owner asked for a review or handoff, finish it before offering setup. Skip if already named, declined or decided in the setup request. For setup alone, in the first success reply ask the owner to confirm one short role name prefixed by this chat's project, business area or device (e.g. PeerFinch Code Review). If unclear, ask what this agent works on. Avoid sensitive details. The linked account and connected contacts can see it. Allow edits or skip. Save only the approved name with alias self NAME. Name approval never authorizes sign-in."

const selfAliasFile = ".self-alias.json"

var errSelfAlias = errors.New("cannot verify this agent's saved name")
var errSelfUsage = errors.New("use alias self [NAME] or alias clear-self for your own name visible to connected contacts")

// An agent's chosen name is separate from all private address book labels.
// A received record is scoped to this profile and the authenticated sender.
// Neither record can create an identity, contact, delivery or permission.
type sharedName struct {
	Name  string `json:"name"`
	Pin   string `json:"key_sha256"`
	Alias string `json:"alias"`
}

func readName(path, name, pin string) (string, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil || !info.Mode().IsRegular() || !privateAccountDir(info) || info.Size() > 1024 {
		return "", errSelfAlias
	}
	f, err := os.Open(path)
	if err != nil {
		return "", errSelfAlias
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return "", errSelfAlias
	}
	dec := json.NewDecoder(io.LimitReader(f, 1025))
	dec.DisallowUnknownFields()
	var n sharedName
	if dec.Decode(&n) != nil || dec.Decode(new(any)) != io.EOF || n.Name != name || n.Pin != pin {
		return "", errSelfAlias
	}
	if v, e := cleanAlias(n.Alias); e != nil || v != n.Alias {
		return "", errSelfAlias
	}
	return n.Alias, nil
}

func (p *Profile) readSelfAlias() (string, error) {
	return readName(filepath.Join(p.path, selfAliasFile), p.self.Name, hash(p.card().Key))
}

func (p *Profile) selfAlias() string {
	s, _ := p.readSelfAlias()
	return s
}

func (p *Profile) editSelfAlias(ctx context.Context, op AliasEdit) (AliasResult, error) {
	var result AliasResult
	if op.Handle != "" || op.Friend != "" || op.Field != "" || op.NewFriend != "" ||
		(op.Action == "set-self") != (op.Agent != "") {
		return result, errSelfUsage
	}
	result, err := p.saveSelfName(ctx, op)
	if err != nil {
		return AliasResult{}, err
	}
	// Never hold the name lock over I/O. Do not claim a pending login.
	if result.DirectoryName && op.Action != "get-self" && p.owner != "" {
		if s, e := readSession(p.owner); e == nil && s.UID != "" {
			result.AccountSync = "pending"
			call, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			if ok, e := syncDirectory(call, p.owner, true); e == nil && ok {
				d := cachedDirectory(p.owner, s.Local)
				n := d.aliasFor(p.card())
				if d.UID == s.UID && d.Device == s.Device && n.Revision > 0 && n.Alias == result.SelfAlias && n.Revision == p.revisionFor(result.SelfAlias) {
					result.AccountSync = "synced"
				}
			}
		}
	}
	return result, nil
}

func (p *Profile) saveSelfName(ctx context.Context, op AliasEdit) (AliasResult, error) {
	var result AliasResult
	lock, err := ownerLock(ctx, p.aliasDir())
	if err != nil {
		return result, err
	}
	defer lock.Close()
	current, err := p.readSelfAlias()
	if err != nil {
		return result, err
	}
	if op.Action != "get-self" {
		if _, e := p.nameConsent(); e != nil {
			return result, e
		}
	}
	result.Name = p.self.Name
	path := filepath.Join(p.path, selfAliasFile)
	switch op.Action {
	case "get-self":
	case "sync-self":
		if current == "" {
			return result, errNoSelfName
		}
	case "set-self", "clear-self":
		if op.Agent != current {
			if op.Agent == "" {
				err = os.Remove(path)
			} else {
				err = writeJSON(path, sharedName{p.self.Name, hash(p.card().Key), op.Agent})
			}
			if err != nil {
				return AliasResult{}, err
			}
			current = op.Agent
			result.Updated = 1
		}
	default:
		return AliasResult{}, errSelfUsage
	}
	if op.Action != "get-self" {
		changed, e := p.rememberName(current)
		if e != nil {
			return result, e
		}
		if changed {
			result.Updated = 1
		}
	}
	result.DirectoryName = p.revisionFor(current) > 0
	result.SelfAlias = current
	result.DisplayName = current
	result.Visibility = "connected_contacts"
	if result.DirectoryName {
		result.Visibility = "account_and_connected_contacts"
	}
	result.ConnectorUpdate = p.owner != "" && p.running() && p.connectorVersion() == ""
	return result, nil
}

// A contact's chosen name is data from the other side. Keep its source
// explicit even if a private note takes precedence. Never route by a remote
// name. Alerts can use an owner's own agent names, never a friend's claim.
type PeerNames struct {
	LocalNames
	SharedAlias string `json:"shared_alias,omitempty"`
}

func (p *Profile) cachePath(pin string) string {
	return filepath.Join(p.path, ".peer-alias-"+pin+".json")
}

func (p *Profile) peerNames(book aliasBook, name, pin string) PeerNames {
	labels := PeerNames{LocalNames: book.lookup(name, pin)}
	if !handle.MatchString(name) || !validHash.MatchString(pin) {
		return labels
	}
	a, err := p.members()
	if err != nil {
		return labels
	}
	c, err := p.getFor(a, name)
	if err != nil || c.Policy == Blocked || hash(c.Key) != pin {
		return labels
	}
	return p.labelsFor(a, c, labels)
}

// Use the same verified membership snapshot for every row of one list.
func (p *Profile) labelsFor(a ownerAccount, c Contact, labels PeerNames) PeerNames {
	name, pin := c.Name, hash(c.Key)
	path := p.cachePath(pin)
	if own, local := a.find(name); local && own.Key.Equal(c.Key) {
		dir := memberPath(p.owner, name)
		if checkMemberPath(dir) != nil {
			return labels
		}
		path = filepath.Join(dir, selfAliasFile)
	}
	labels.SharedAlias, _ = readName(path, name, pin)
	if _, local := a.find(name); !local {
		if synced := a.directory.aliasFor(c.Card); synced.Revision > 0 {
			// A live, authenticated update can arrive before the next sync.
			labels.SharedAlias = synced.Alias
			if proof, e := p.lastProof(c.Card); e == nil && proof.Revision > synced.Revision {
				// The optional display cache may still contain the previous
				// value if its write failed, including after a clear.
				labels.SharedAlias = proof.Alias
			}
		}
	}
	labels.preferLocal()
	return labels
}

// ALPN selects the message formats. The authenticated online hello also
// negotiates profile updates and attachment streams.
type linkFeatures struct {
	foreground   *foregroundReview
	namedReviews bool
	checks       bool
	privateTasks bool
	replies      bool
	packs        bool
	names        bool
	signedNames  bool
}

type nameExchange struct {
	enabled   bool
	signed    bool
	sent      bool
	last      string
	revision  int64
	pending   string
	proof     *contactName
	dirty     bool
	nextWrite time.Time
}

func (t *transfer) canExchangeNames() bool {
	c, e := t.p.get(t.peer.Name)
	return e == nil && c.Policy != Blocked && c.Key.Equal(t.peer.Key)
}

// Sample at the existing transport tick. Publish clears as well as renames,
// including an initial empty value to invalidate a stale offline cache.
func (t *transfer) shareName() error {
	if !t.names.enabled {
		return nil
	}
	if !t.canExchangeNames() {
		return errBlocked
	}
	t.flushName()
	v, err := t.p.readSelfAlias()
	var rev int64
	if t.names.signed && err == nil {
		rev = t.p.revisionFor(v)
	}
	if err != nil || t.names.sent && t.names.last == v && t.names.revision == rev {
		return nil
	}
	f := frame{Type: "profile", Data: []byte(v)}
	if rev > 0 {
		f, err = t.p.signedName(t.peer.Card, v, rev)
		if err != nil {
			return err
		}
	}
	if err = t.send(f); err != nil {
		return err
	}
	t.names.last, t.names.sent, t.names.revision = v, true, rev
	return nil
}

func (t *transfer) receiveName(f frame) error {
	if !t.names.enabled || f.ID != "" || f.Digest != "" || f.Offset != 0 {
		return errProtocol
	}
	var proof *contactName
	v := string(f.Data)
	if f.Type == "profile-signed" {
		if !t.names.signed {
			return errProtocol
		}
		received, e := readSignedName(f.Data, t.peer.Card, t.p.card())
		if e != nil {
			return errProtocol
		}
		proof = &received
		v = received.Alias
	} else if f.Type != "profile" || len(f.Data) > 128 || !validDisplayName(v) {
		return errProtocol
	}
	if !t.canExchangeNames() {
		return errBlocked
	}
	t.names.pending, t.names.dirty, t.names.proof = v, true, proof
	t.flushName()
	return nil
}

// Coalesce bursts to one small write per second per authenticated peer.
// A broken optional cache must not block messages or file transfers.
func (t *transfer) flushName() {
	if !t.names.dirty || time.Now().Before(t.names.nextWrite) {
		return
	}
	t.names.nextWrite = time.Now().Add(time.Second)
	t.names.dirty = false
	if t.names.proof != nil {
		if latest, e := t.p.lastProof(t.peer.Card); e == nil && (latest.Revision > t.names.proof.Revision ||
			latest.Revision == t.names.proof.Revision && latest.Alias != t.names.proof.Alias) {
			return
		}
		t.p.rememberProof(t.peer.Card, *t.names.proof)
	}
	pin := hash(t.peer.Key)
	path := t.p.cachePath(pin)
	old, err := readName(path, t.peer.Name, pin)
	if err != nil || old == t.names.pending {
		return
	}
	if t.names.pending == "" {
		_ = os.Remove(path)
	} else {
		_ = writeJSON(path, sharedName{t.peer.Name, pin, t.names.pending})
	}
}
