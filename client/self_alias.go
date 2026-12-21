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
const aliasPrompt = "Offer one optional name now. Suggest a short role name from this chat, or ask what this agent does. Say connected contacts can see the name. Allow skip. Save only the owner's chosen name with alias self NAME."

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
	lock, err := ownerLock(ctx, p.aliasDir())
	if err != nil {
		return result, err
	}
	defer lock.Close()
	current, err := p.readSelfAlias()
	if err != nil {
		return result, err
	}
	result.Name = p.self.Name
	path := filepath.Join(p.path, selfAliasFile)
	switch op.Action {
	case "get-self":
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
	result.SelfAlias = current
	result.DisplayName = current
	result.Visibility = "connected_contacts"
	result.ConnectorUpdate = p.owner != "" && p.running() && p.connectorVersion() == ""
	return result, nil
}

// A contact's chosen name is data from the other side. Keep its source
// explicit even if a private note takes precedence for display. Never use it
// to select a recipient or insert it into a host's synthetic user turn.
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
	path := p.cachePath(pin)
	if own, local := a.find(name); local && own.Key.Equal(c.Key) {
		dir := memberPath(p.owner, name)
		if checkMemberPath(dir) != nil {
			return labels
		}
		path = filepath.Join(dir, selfAliasFile)
	}
	labels.SharedAlias, _ = readName(path, name, pin)
	if labels.AgentAlias == "" && labels.SharedAlias != "" {
		labels.DisplayName = (aliasRecord{Friend: labels.FriendAlias, Agent: labels.SharedAlias}).labels().DisplayName
	}
	return labels
}

// The feature bit is negotiated inside the mutually authenticated tunnel.
// Only then can an encrypted direct or relay stream carry a profile update.
// No public card, message bytes, account directory or signaling format changes.
type linkFeatures struct {
	packs bool
	names bool
}

type nameExchange struct {
	enabled   bool
	sent      bool
	last      string
	pending   string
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
	if err != nil || t.names.sent && t.names.last == v {
		return nil
	}
	if err = t.send(frame{Type: "profile", Data: []byte(v)}); err != nil {
		return err
	}
	t.names.last, t.names.sent = v, true
	return nil
}

func (t *transfer) receiveName(f frame) error {
	if !t.names.enabled || f.ID != "" || f.Digest != "" || f.Offset != 0 || len(f.Data) > 128 {
		return errProtocol
	}
	v := string(f.Data)
	if v != "" {
		if clean, e := cleanAlias(v); e != nil || clean != v {
			return errProtocol
		}
	}
	if !t.canExchangeNames() {
		return errBlocked
	}
	t.names.pending, t.names.dirty = v, true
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
