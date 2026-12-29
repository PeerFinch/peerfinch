package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
)

// A conversation can remember its own profile without receiving alerts.
// Keep this pointer separate even on disk: old listeners and the task,
// preview and account guards must never treat it as an alert binding.
const identitySuffix = "-identity"

var errChatConflict = errors.New("this chat is already linked to a different agent. Use the original agent or open a new chat")
var errChatIdentity = errors.New("could not verify this chat's saved agent. Check the original identity with the owner. Do not create another agent")
var errNoChatIdentity = errors.New("this host did not identify a single local chat. Use the owner-confirmed handle without --here")

func localChat(here bool) (chatTarget, error) {
	if !here {
		return chatTarget{}, nil
	}
	t, err := detectChat("")
	if err != nil {
		return chatTarget{}, errNoChatIdentity
	}
	return t, nil
}

// identity is for profile discovery only. The older alert binding remains
// authoritative for alert operations, even when the listener is stopped.
func (t chatTarget) identity() (*Profile, error) {
	p, _, err := t.binding()
	return p, err
}

func (t chatTarget) otherListener(p *Profile) bool {
	s, active := p.alertState()
	return active && s.Session != "" && s.Session != t.digest()
}

// Call under ownerLock, including when both chats start at once. A pairing
// code is never proof that an existing agent belongs to this conversation.
func (t chatTarget) saveIdentity(p *Profile) error {
	if t.digest() == "" {
		return nil // ordinary join/meet without --here
	}
	other, err := t.identity()
	if err != nil {
		return err
	}
	if other != nil {
		if !other.card().Key.Equal(p.card().Key) {
			return errChatConflict
		}
		return nil
	}
	if t.otherListener(p) {
		return errAlreadyAlerting
	}
	path := filepath.Join(p.owner, ".chat-"+t.digest()+identitySuffix+".json")
	if err := writeJSON(path, chatOwner{p.self.Name, hash(p.card().Key)}); err != nil {
		return fmt.Errorf("agent @%s exists but could not be remembered. Retry with as %s remember, do not join again", p.self.Name, p.self.Name)
	}
	return nil
}

func (p *Profile) rememberHere(ctx context.Context, out io.Writer) error {
	t, err := localChat(true)
	if err != nil {
		return err
	}
	lock, err := ownerLock(ctx, p.owner)
	if err != nil {
		return err
	}
	defer lock.Close()
	if _, err := p.members(); err != nil {
		return err
	}
	if err := t.saveIdentity(p); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]any{"name": p.self.Name, "remembered": true})
}
