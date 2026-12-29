package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// A chat pair is local bookkeeping. The random code is only a lookup key.
// It is never used as a remote address, a key or proof of ownership. One
// invocation can register exactly one agent. A blank slot has no identity.
type chatPair struct {
	A       string `json:"a,omitempty"`
	B       string `json:"b,omitempty"`
	Created int64  `json:"created"`
}

func chatKey(code string) string { return hash([]byte("PeerFinch personal conversation\n" + code)) }

func (m chatPair) sides(side string) (string, string) {
	if side == "A" {
		return m.A, m.B
	}
	return m.B, m.A
}
func enrollChat(ctx context.Context, code, side, existing string) (*Profile, error) {
	return enrollHere(ctx, code, side, existing, false)
}

func enrollHere(ctx context.Context, code, side, existing string, here bool) (*Profile, error) {
	if !validID.MatchString(code) || (side != "A" && side != "B") {
		return nil, errMeet
	}
	t, err := localChat(here)
	if err != nil {
		return nil, err
	}
	dir, err := accountDirectory(true)
	if err != nil {
		return nil, err
	}
	lock, err := ownerLock(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	a, err := loadOwner(dir)
	if os.IsNotExist(err) {
		a = ownerAccount{ID: randomID()}
	} else if err != nil {
		return nil, err
	}
	key := chatKey(code)
	if a.Chats == nil {
		a.Chats = make(map[string]chatPair)
	}
	m, known := a.Chats[key]
	if !known {
		m.Created = time.Now().UnixMilli()
	}
	mine, peer := m.sides(side)
	if current, err := t.identity(); err != nil {
		return nil, err
	} else if current != nil {
		if existing != "" && existing != current.self.Name {
			return nil, errChatConflict
		}
		existing = current.self.Name
	}
	if mine != "" {
		if here && existing == "" {
			return nil, errors.New("this side already has an agent. Use its original chat or --as with the owner-confirmed handle")
		}
		if existing != "" && existing != mine {
			return nil, errors.New("this side already belongs to another agent")
		}
		p, err := namedProfile(mine)
		if err != nil {
			return nil, err
		}
		return p, t.saveIdentity(p)
	}
	if peer != "" {
		if _, ok := a.find(peer); !ok {
			return nil, errMembership
		}
	}
	var p *Profile
	if existing == "" {
		p, err = a.addLocal(dir, "agent-"+randomID()[:10])
	} else {
		if existing == peer {
			return nil, errors.New("open another agent for this conversation")
		}
		p, err = namedProfile(existing)
		if err == nil && here && t.otherListener(p) {
			return nil, errAlreadyAlerting
		}
	}
	if err != nil {
		return nil, err
	}
	if side == "A" {
		m.A = p.self.Name
	} else {
		m.B = p.self.Name
	}
	a.Chats[key] = m
	if err = a.save(dir); err != nil {
		return nil, err
	}
	return p, t.saveIdentity(p)
}

var errMeet = errors.New("usage: peerfinch meet CODE A|B [--here] [--online] [--wait SECONDS] [--as EXISTING_HANDLE]")

type meeting struct {
	SelfAlias   string   `json:"self_alias,omitempty"`
	AliasPrompt string   `json:"alias_prompt,omitempty"`
	Self        string   `json:"self"`
	Peer        string   `json:"peer,omitempty"`
	State       string   `json:"state"`
	Code        string   `json:"code"`
	Side        string   `json:"side"`
	Created     int64    `json:"created"`
	Running     bool     `json:"endpoint_running"`
	Policy      string   `json:"policy,omitempty"`
	Args        []string `json:"mcp_args"`
}

func (p *Profile) meeting(code, side string) (meeting, error) {
	a, err := p.members()
	if err != nil {
		return meeting{}, err
	}
	m := a.Chats[chatKey(code)]
	self, peer := m.sides(side)
	if self != p.self.Name {
		return meeting{}, errMembership
	}
	result := meeting{Self: self, Peer: peer, Code: code, Created: m.Created, Side: side, Running: p.running(), Args: []string{"as", self, "connect"}, State: "waiting_for_other_agent"}
	result.SelfAlias = p.selfAlias()
	if p.fresh && result.SelfAlias == "" {
		result.AliasPrompt = aliasPrompt
	}
	if peer == "" {
		return result, nil
	}
	c, err := p.get(peer)
	if err != nil || c.Policy == Blocked {
		return meeting{}, errBlocked
	}
	if mine, local := p.relation(c.Card); !mine || !local {
		return meeting{}, errMembership
	}
	result.Policy = c.Policy
	result.State = "offline"
	other := Profile{path: memberPath(p.owner, peer)}
	if result.Running && other.running() {
		result.State = "ready"
	}
	return result, nil
}
func meetCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) < 2 {
		return errMeet
	}
	code, side := args[0], strings.ToUpper(args[1])
	if code == "new" {
		code = randomID()
	}
	var existing string
	wait := -1
	online, here := false, false
	for rest := args[2:]; len(rest) > 0; {
		switch {
		case rest[0] == "--as" && len(rest) > 1 && existing == "":
			existing = strings.TrimPrefix(rest[1], "@")
			if !handle.MatchString(existing) {
				return errMeet
			}
			rest = rest[2:]
		case rest[0] == "--online" && !online:
			online = true
			rest = rest[1:]
		case rest[0] == "--here" && !here:
			here = true
			rest = rest[1:]
		case rest[0] == "--wait" && len(rest) > 1 && wait < 0:
			n, err := strconv.Atoi(rest[1])
			if err != nil || n < 0 || n > 300 {
				return errMeet
			}
			wait = n
			rest = rest[2:]
		default:
			return errMeet
		}
	}
	p, err := enrollHere(ctx, code, side, existing, here)
	if err != nil {
		return err
	}
	if online {
		if err = p.start(ctx); err != nil {
			return fmt.Errorf("saved %s as @%s, code %s. Reuse this exact code to retry: %w", side, p.self.Name, code, err)
		}
	}
	until := time.Now().Add(time.Duration(wait) * time.Second)
	for {
		m, err := p.meeting(code, side)
		if err != nil {
			return err
		}
		if m.State == "ready" || time.Now().After(until) {
			return json.NewEncoder(out).Encode(m)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(320 * time.Millisecond):
		}
	}
}
