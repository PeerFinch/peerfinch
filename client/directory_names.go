package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// A v0.6 name was offered only over the live peer connection. Never copy
// one to the service on an unattended upgrade. A new explicit choice (or
// alias sync) binds the opt-in to that exact name and identity. Keep the
// original file readable by older receivers sharing the same OS login.
const nameConsentFile = ".directory-alias.json"
const nameRefreshFile = ".directory-alias-refresh.json"

type nameConsent struct {
	Digest   string `json:"digest"`
	Revision int64  `json:"revision"`
}

func nameDigest(c Card, name string) string {
	return hash([]byte(c.encode() + "\n" + name))
}

func (p *Profile) nameConsent() (nameConsent, error) {
	var v nameConsent
	path := filepath.Join(p.path, nameConsentFile)
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return v, nil
	}
	if err != nil || !st.Mode().IsRegular() || !privateAccountDir(st) || st.Size() > 512 ||
		readJSON(path, &v) != nil || !validHash.MatchString(v.Digest) || !validRevision(v.Revision) {
		return nameConsent{}, errSelfAlias
	}
	return v, nil
}

func (p *Profile) revisionFor(alias string) int64 {
	state, e := p.nameConsent()
	if e != nil || state.Digest != nameDigest(p.card(), alias) {
		return 0
	}
	return state.Revision
}

func validRevision(n int64) bool { return n > 0 && n <= 9007199254740991 }

func (p *Profile) rememberName(alias string) (bool, error) {
	prev, err := p.nameConsent()
	if err != nil {
		return false, err
	}
	digest := nameDigest(p.card(), alias)
	if prev.Digest == digest {
		return false, nil
	}
	stamp := nameConsent{digest, max(prev.Revision+1, time.Now().UnixMilli())}
	if !validRevision(stamp.Revision) {
		return false, errSelfAlias
	}
	if err := writeJSON(filepath.Join(p.path, nameConsentFile), stamp); err != nil {
		return false, err
	}
	p.signalNames()
	return true, nil
}

func (p *Profile) signalNames() {
	if p.owner != "" {
		_ = writeJSON(filepath.Join(p.owner, nameRefreshFile), randomID())
	}
}
func nameRefresh(dir string) string {
	var token string
	_ = readJSON(filepath.Join(dir, nameRefreshFile), &token)
	if !validID.MatchString(token) {
		return ""
	}
	return token
}

// A named card signs its account/device enrollment. An old enrollment
// without an alias means "no update". A newer empty alias means "clear".
func keyString(k ed25519.PublicKey) string { return base64.StdEncoding.EncodeToString(k) }
func (p *Profile) enrollCard(s deviceSession) enrollment {
	c := p.card()
	item := enrollment{Card: c}
	statement := []string{"PeerFinch enrollment v1", s.UID, s.Device, c.Name, keyString(c.Key)}
	if alias, err := p.readSelfAlias(); err == nil {
		if n := p.revisionFor(alias); n > 0 {
			item.Alias = &alias
			item.Revision = n
			statement[0] = "PeerFinch enrollment v2"
			statement = append(statement, strconv.FormatInt(n, 10), alias)
		}
	}
	item.Signature = ed25519.Sign(p.self.Key, []byte(strings.Join(statement, "\n")))
	return item
}

// A friend can permit their name to appear in a recipient's saved address
// book. Bind the signed display text to BOTH exact cards. A recipient cannot
// reuse it for a different grant. This is never a proof of authorization.
type contactName struct {
	Agent     ed25519.PublicKey `json:"agent"`
	Key       ed25519.PublicKey `json:"key"`
	Alias     string            `json:"alias"`
	Revision  int64             `json:"revision"`
	Signature []byte            `json:"signature"`
}

func (n contactName) statement(from, to Card) []byte {
	return []byte(strings.Join([]string{"PeerFinch contact name v1", from.Name, keyString(from.Key),
		to.Name, keyString(to.Key), strconv.FormatInt(n.Revision, 10), n.Alias}, "\n"))
}
func (n contactName) validFor(from, to Card) bool {
	return n.Key.Equal(from.Key) && n.Agent.Equal(to.Key) && len(from.Key) == ed25519.PublicKeySize &&
		validRevision(n.Revision) && validDisplayName(n.Alias) &&
		ed25519.Verify(from.Key, n.statement(from, to), n.Signature)
}
func validDisplayName(s string) bool {
	if s == "" {
		return true
	}
	v, e := cleanAlias(s)
	return e == nil && v == s
}
func (p *Profile) signedName(to Card, alias string, n int64) (frame, error) {
	c := p.card()
	entry := contactName{Agent: to.Key, Key: c.Key, Alias: alias, Revision: n}
	entry.Signature = ed25519.Sign(p.self.Key, entry.statement(c, to))
	data, e := json.Marshal(entry)
	return frame{Type: "profile-signed", Data: data}, e
}
func readSignedName(data []byte, from, to Card) (contactName, error) {
	var name contactName
	if len(data) > 768 {
		return name, errProtocol
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&name) != nil || dec.Decode(new(any)) != io.EOF || !name.validFor(from, to) {
		return contactName{}, errProtocol
	}
	return name, nil
}
func (p *Profile) proofPath(k ed25519.PublicKey) string {
	return filepath.Join(p.path, ".peer-name-"+hash(k)+".json")
}
func (p *Profile) lastProof(from Card) (contactName, error) {
	path := p.proofPath(from.Key)
	st, e := os.Lstat(path)
	if e != nil {
		return contactName{}, e
	}
	if !st.Mode().IsRegular() || !privateAccountDir(st) || st.Size() > 768 {
		return contactName{}, errProtocol
	}
	data, e := os.ReadFile(path)
	if e != nil {
		return contactName{}, e
	}
	return readSignedName(data, from, p.card())
}
func (p *Profile) rememberProof(from Card, proof contactName) {
	if p.owner == "" {
		return
	}
	prior, err := p.lastProof(from)
	if err == nil && prior.Revision >= proof.Revision {
		return
	}
	if !proof.validFor(from, p.card()) {
		return
	}
	if writeJSON(p.proofPath(from.Key), proof) == nil {
		p.signalNames()
	}
}

// A sync can only forward names from saved friends with a current grant
// to one of this installation's enrolled agents. Private annotations and
// contacts added only on this machine are never part of this request.
func (s deviceSession) friendNames(dir string, a ownerAccount) []contactName {
	updates := []contactName{}
	d := cachedDirectory(dir, a.ID)
	if d.UID != s.UID || d.Device != s.Device {
		return updates
	}
	index := map[string]int{}
	for _, c := range d.Enrolled {
		mine, here := a.find(c.Name)
		if !here || !mine.Key.Equal(c.Key) {
			continue
		}
		grants := append([]Card(nil), d.NamePins[c.Name]...)
		for _, g := range d.Grants[c.Name] {
			grants = append(grants, g.Card)
		}
		if len(grants) == 0 {
			continue
		}
		p, e := openProfile(memberPath(dir, c.Name))
		if e != nil || !p.card().Key.Equal(c.Key) {
			continue
		}
		for _, g := range grants {
			proof, e := p.lastProof(g)
			if e != nil || d.aliasFor(g).Revision >= proof.Revision {
				continue
			}
			allowed, e := p.get(g.Name)
			if e != nil || allowed.Policy == Blocked || !allowed.Key.Equal(g.Key) {
				continue
			}
			if i, ok := index[string(g.Key)]; ok {
				if proof.Revision > updates[i].Revision {
					updates[i] = proof
				}
			} else {
				index[string(g.Key)] = len(updates)
				updates = append(updates, proof)
				if len(updates) == 16 {
					return updates
				}
			}
		}
	}
	return updates
}

var errNoSelfName = errors.New("this agent has no chosen name to sync")
