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
var errNoChatIdentity = errors.New("this host did not identify a single local chat")

func (s hostSession) identityError() error {
	switch s {
	case sessionSingle:
		return nil
	case sessionNone:
		return fmt.Errorf("%w. No session ID was supplied. Reuse the verified handle from this conversation without --here. Only join once in a new chat. If unsure, ask the owner", errNoChatIdentity)
	case sessionMultiple:
		return fmt.Errorf("%w. Multiple host session IDs are present. Return to the original chat with a single valid session. Do not create or rebind an agent", errNoChatIdentity)
	default:
		return fmt.Errorf("%w. The host supplied an invalid session ID. Resume the original chat with a valid session. Do not create or rebind an agent", errNoChatIdentity)
	}
}

func localChat(here bool) (chatTarget, error) {
	if !here {
		return chatTarget{}, nil
	}
	t, state := inspectChat("")
	return t, state.identityError()
}

// identity is for profile discovery only. The older alert binding remains
// authoritative for alert operations, even when the listener is stopped.
func (t chatTarget) identity() (*Profile, error) {
	p, _, err := t.binding()
	return p, err
}

// Explicit handles still work in an unbound chat or terminal. A saved
// identity, including an older alert binding, must match this profile.
// Operations requiring a confirmed binding keep their stricter checks.
func (p *Profile) checkChatChoice() error {
	if err := p.followIdentity(); err != errFollowIdentity {
		return err
	}
	return nil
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
