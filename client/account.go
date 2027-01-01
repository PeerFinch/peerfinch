package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The account is the local owner's private registry. An agent is a member
// only after a local join or an explicit owner operation on a verified key.
// Neither a contact card nor any network message can set membership.
type ownerAccount struct {
	// Effective grants live only for the current, verified directory lease.
	cloudFriends []Contact
	directory    *cloudDirectory
	Chats        map[string]chatPair `json:"conversations,omitempty"`
	ID           string              `json:"id"`
	Local        []Card              `json:"local"`
	Remote       []Card              `json:"linked,omitempty"`
	Removed      []Card              `json:"removed,omitempty"`
}

var errMembership = errors.New("cannot verify this personal account")
var errNameTaken = errors.New("name or key already used. Use a different handle for a new agent or select an existing one with as HANDLE")
var errNoAgent = errors.New("unknown agent. Use peerfinch agents to see your local handles")
var errOtherDevice = errors.New("this agent is not on your personal account here. Check the device or verify and link the other device first. No message sent")
var errJoinUsage = errors.New("usage: peerfinch join [HANDLE] [--here] [--online] [--with HANDLE FINGERPRINT] or join [HANDLE] --online --brief [--here]")

func accountDirectory(create bool) (string, error) {
	defaultDir, err := defaultPath()
	if err != nil {
		return "", err
	}
	parent := filepath.Dir(defaultDir)
	dir := filepath.Join(parent, "agents")
	for _, d := range []string{parent, dir} {
		if create {
			if err = os.MkdirAll(d, 0700); err != nil {
				return "", err
			}
		}
		s, err := os.Lstat(d)
		if err != nil {
			return "", err
		}
		if !s.IsDir() || !privateAccountDir(s) {
			return "", errors.New("use a private PeerFinch account folder without symbolic links")
		}
	}
	return dir, nil
}
func memberPath(dir, name string) string { return filepath.Join(dir, "id-"+name) }
func (a ownerAccount) find(name string) (Card, bool) {
	for _, c := range a.Local {
		if c.Name == name {
			return c, true
		}
	}
	for _, c := range a.Remote {
		if c.Name == name {
			return c, false
		}
	}
	return Card{}, false
}
func (a ownerAccount) has(c Card) bool {
	found, _ := a.find(c.Name)
	return found.Name != "" && found.Key.Equal(c.Key)
}
func (a ownerAccount) validate() error {
	if !validID.MatchString(a.ID) {
		return errMembership
	}
	names, keys := map[string]bool{}, map[string]bool{}
	for _, group := range [][]Card{a.Local, a.Remote, a.Removed} {
		for _, c := range group {
			if _, err := decodeCard(c.encode()); err != nil || names[c.Name] || keys[string(c.Key)] {
				return errMembership
			}
			names[c.Name] = true
			keys[string(c.Key)] = true
		}
	}
	return nil
}
func loadOwner(dir string) (ownerAccount, error) {
	var account ownerAccount
	path := filepath.Join(dir, "account.json")
	info, err := os.Lstat(path)
	if err != nil {
		return ownerAccount{}, err
	}
	if !info.Mode().IsRegular() || readJSON(path, &account) != nil || account.validate() != nil {
		return ownerAccount{}, errMembership
	}
	return account, nil
}
func (a ownerAccount) save(dir string) error {
	if err := a.validate(); err != nil {
		return err
	}
	return writeJSON(filepath.Join(dir, "account.json"), a)
}
func (p *Profile) members() (ownerAccount, error) {
	if p.owner == "" {
		return ownerAccount{}, nil
	}
	a, err := loadOwner(p.owner)
	mine, local := a.find(p.self.Name)
	if err != nil || !local || !mine.Key.Equal(p.card().Key) {
		return ownerAccount{}, errMembership
	}
	a.includeDirectory(p.owner, p.self.Name)
	return a, nil
}
func (p *Profile) relation(c Card) (mine, local bool) {
	if p.owner == "" {
		return false, false
	}
	a, err := p.members()
	if err != nil {
		return false, false
	}
	card, onDevice := a.find(c.Name)
	if card.Name == "" || !card.Key.Equal(c.Key) {
		return false, false
	}
	return true, onDevice
}
func namedProfile(name string) (*Profile, error) {
	name = strings.TrimPrefix(name, "@")
	if !handle.MatchString(name) {
		return nil, errNoAgent
	}
	dir, err := accountDirectory(false)
	if err != nil {
		return nil, errNoAgent
	}
	d := memberPath(dir, name)
	if err := checkMemberPath(d); err != nil {
		return nil, errNoAgent
	}
	p, err := openProfile(d)
	if err != nil || p.self.Name != name {
		return nil, errMembership
	}
	p.owner = dir
	if _, err = p.members(); err != nil {
		return nil, err
	}
	return p, nil
}
func checkMemberPath(d string) error {
	s, err := os.Lstat(d)
	if err != nil || !s.IsDir() || !privateAccountDir(s) {
		return errMembership
	}
	f, err := os.Lstat(filepath.Join(d, "identity.json"))
	if err != nil || !f.Mode().IsRegular() {
		return errMembership
	}
	return nil
}
func ownerLock(ctx context.Context, dir string) (*os.File, error) {
	q := Profile{path: dir}
	deadline := time.NewTimer(6 * time.Second)
	defer deadline.Stop()
	for {
		f, err := q.profileLock(".members.lock")
		if !errors.Is(err, errBusy) {
			return f, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, errBusy
		case <-time.After(35 * time.Millisecond):
		}
	}
}
func (a ownerAccount) available(dir string, c Card) error {
	d := cachedDirectory(dir, a.ID)
	for _, group := range [][]Card{d.remotes(), d.Friends} {
		for _, x := range group {
			if x.Name == c.Name || len(c.Key) > 0 && x.Key.Equal(c.Key) {
				return errNameTaken
			}
		}
	}
	return a.availableLocal(dir, c)
}
func (a ownerAccount) availableLocal(dir string, c Card) error {
	_, err := a.checkAvailable(dir, c, false)
	return err
}

// A previous pin in one conversation must not hide a verified account
// device from unrelated conversations. A different key, different handle,
// blocked pin or unreadable pin still fails closed.
func (a ownerAccount) checkAvailable(dir string, c Card, allowExact bool) (bool, error) {
	pinned := false
	for _, old := range a.Remote {
		if allowExact && old.Name == c.Name && old.Key.Equal(c.Key) {
			// This owner already linked the very same remote identity.
			continue
		}
		if old.Name == c.Name || old.Key.Equal(c.Key) {
			return false, errNameTaken
		}
	}
	for _, group := range [][]Card{a.Local, a.Removed} {
		for _, old := range group {
			if old.Name == c.Name || old.Key.Equal(c.Key) {
				return false, errNameTaken
			}
		}
	}
	// A new member must never shadow an existing or blocked friend.
	for _, m := range a.Local {
		path := memberPath(dir, m.Name)
		if err := checkMemberPath(path); err != nil {
			return false, err
		}
		q := Profile{path: path}
		if st, err := os.Lstat(q.file("contacts", c.Name)); !os.IsNotExist(err) {
			var pin Contact
			if !allowExact || err != nil || !st.Mode().IsRegular() || readJSON(q.file("contacts", c.Name), &pin) != nil ||
				pin.Name != c.Name || !pin.Key.Equal(c.Key) || !policyOK(pin.Policy) || pin.Policy == Blocked {
				return false, errNameTaken
			}
			pinned = true
		}
		if len(c.Key) != 0 {
			for _, existing := range q.contacts() {
				if existing.Key.Equal(c.Key) && (!allowExact || existing.Name != c.Name) {
					return false, errNameTaken
				}
			}
		}
	}
	return pinned, nil
}
func joinAgent(ctx context.Context, name, target, fp string) (*Profile, error) {
	return joinChat(ctx, name, target, fp, false)
}

func joinChat(ctx context.Context, name, target, fp string, here bool) (*Profile, error) {
	t, err := localChat(here)
	if err != nil {
		return nil, err
	}
	name = strings.TrimPrefix(name, "@")
	if name != "" && (!handle.MatchString(name) || name == "me") {
		return nil, errors.New("use a unique 1–31 character handle starting with a lowercase letter, excluding me")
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
	if target != "" || fp != "" {
		c, _ := a.find(strings.TrimPrefix(target, "@"))
		if c.Name == "" || fp != hash(c.Key)[:24] {
			return nil, errOtherDevice
		}
	}
	if existing, err := t.identity(); err != nil {
		return nil, err
	} else if existing != nil {
		if name != "" && name != existing.self.Name || strings.TrimPrefix(target, "@") == existing.self.Name {
			return nil, errChatConflict
		}
		return existing, nil
	}
	if name == "" {
		name = "agent-" + randomID()[:8]
	}
	p, err := a.addLocal(dir, name)
	if err != nil {
		return nil, err
	}
	if err = a.save(dir); err != nil {
		return nil, err
	}
	return p, t.saveIdentity(p)
}
func (a *ownerAccount) addLocal(dir, name string) (*Profile, error) {
	if !handle.MatchString(name) || name == "me" {
		return nil, errNoAgent
	}
	if err := a.beforeLocalJoin(dir); err != nil {
		return nil, err
	}
	if err := a.available(dir, Card{Name: name}); err != nil {
		return nil, err
	}
	path := memberPath(dir, name)
	if err := os.Mkdir(path, 0700); err != nil {
		return nil, errNameTaken
	}
	p, err := initProfile(path, name)
	if err != nil {
		return nil, err
	}
	a.Local = append(a.Local, p.card())
	p.owner = dir
	return p, nil
}

// Publish a newly staged, approved identity under ownerLock. The caller
// checks its own authorization and removes the private stage on failure.
// Never replace an existing profile or leave a new member without its
// requested chat binding.
func (t chatTarget) publishIdentity(p *Profile, a ownerAccount) error {
	path := memberPath(p.owner, p.self.Name)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return errNameTaken
	}
	if err := os.Rename(p.path, path); err != nil {
		return err
	}
	stage := p.path
	p.path = path
	// Register the new chat pointer first. A process killed before the
	// account commit can leave an unverifiable pointer, never an invisible
	// extra member that would silently be duplicated by --create-if-missing.
	err := t.saveIdentity(p)
	if err == nil {
		err = a.save(p.owner)
		if id := t.digest(); err != nil && id != "" {
			pointer := filepath.Join(p.owner, ".chat-"+id+identitySuffix+".json")
			if value, readErr := readChatOwner(pointer); readErr == nil && value == (chatOwner{p.self.Name, hash(p.card().Key)}) {
				_ = os.Remove(pointer)
			}
		}
	}
	if err != nil {
		if moveErr := os.Rename(path, stage); moveErr != nil {
			return fmt.Errorf("could not register @%s. Inspect this new identity before retrying: %w", p.self.Name, err)
		}
		return err
	}
	return nil
}

type memberInfo struct {
	LocalOnlyReason  string `json:"local_only_reason,omitempty"`
	InAccount        bool   `json:"in_account,omitempty"`
	IdentityConflict bool   `json:"identity_conflict,omitempty"`
	DisplayName      string `json:"display_name,omitempty"`
	Device           string `json:"device,omitempty"`
	Paused           bool   `json:"paused,omitempty"`
	SelfAlias        string `json:"self_alias,omitempty"`
	Name             string `json:"name"`
	Fingerprint      string `json:"fingerprint"`
	OnDevice         bool   `json:"on_device"`
	Online           bool   `json:"endpoint_running,omitempty"`
}

// Identity recovery needs only the local registry. Even probing a stopped
// receiver for the full account list can create a lock file.
func localAgentList(out io.Writer) error {
	type candidate struct {
		Name      string `json:"name"`
		SelfAlias string `json:"self_alias,omitempty"`
	}
	agents := []candidate{}
	dir, err := accountDirectory(false)
	var a ownerAccount
	if err == nil {
		a, err = loadOwner(dir)
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, c := range a.Local {
		path := memberPath(dir, c.Name)
		if c.Name == "me" || checkMemberPath(path) != nil {
			continue
		}
		p, err := openProfile(path)
		if err != nil || p.self.Name != c.Name || !p.card().Key.Equal(c.Key) {
			continue
		}
		agents = append(agents, candidate{Name: c.Name, SelfAlias: p.selfAlias()})
	}
	return json.NewEncoder(out).Encode(map[string][]candidate{"agents": agents})
}

func accountList(ctx context.Context, refresh bool, out io.Writer) error {
	result := struct {
		AccountStatus string       `json:"account_status,omitempty"`
		AccountNotice string       `json:"account_notice,omitempty"`
		ID            string       `json:"account,omitempty"`
		Agents        []memberInfo `json:"agents"`
	}{Agents: []memberInfo{}}
	emit := json.NewEncoder(out)
	dir, err := accountDirectory(false)
	if os.IsNotExist(err) {
		return emit.Encode(result)
	}
	if err != nil {
		return err
	}
	if refresh {
		_, result.AccountStatus = readRoster(ctx, dir)
		result.AccountNotice = rosterNotice(result.AccountStatus)
	}
	a, err := loadOwner(dir)
	if os.IsNotExist(err) {
		return emit.Encode(result)
	}
	if err != nil {
		return err
	}
	result.ID = a.ID
	localOnly, notice := a.directoryNotice(dir)
	if notice != "" {
		result.AccountNotice = strings.TrimSpace(result.AccountNotice + " " + notice)
	}
	a.includeDirectory(dir, "")
	for _, group := range [][]Card{a.Local, a.Remote} {
		for i, c := range group {
			_, local := a.find(c.Name)
			m := a.directory.agentInfo(dir, c, local)
			if local && localOnly > 0 && i >= deviceEnrollmentLimit {
				m.LocalOnlyReason = localOnlyLimit
			}
			result.Agents = append(result.Agents, m)
		}
	}
	// Membership is strictly for routing. Include account-only rows for
	// display as well, without granting them a route.
	for _, m := range a.directory.members() {
		if !a.has(m.Card) {
			result.Agents = append(result.Agents, a.directory.agentInfo(dir, m.Card, m.Device == a.directory.Device))
		}
	}
	return emit.Encode(result)
}

// Optional device linking uses verified public cards only. Each device owner
// confirms the other key separately. The account ID alone confers no rights.
func editAccount(ctx context.Context, args []string, out io.Writer) error {
	if len(args) > 0 && slices.Contains([]string{"login", "logout", "status", "directory", "sync"}, args[0]) {
		return cloudCommand(ctx, args, out)
	}
	if len(args) == 0 || args[0] == "list" && len(args) == 1 {
		return accountList(ctx, true, out)
	}
	if len(args) != 3 || (args[0] != "link" && args[0] != "remove") {
		return errors.New("use account link OWN_VERIFIED_LINK FINGERPRINT or account remove HANDLE FINGERPRINT")
	}
	dir, err := accountDirectory(false)
	if err != nil {
		return errNoAgent
	}
	lock, err := ownerLock(ctx, dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	a, err := loadOwner(dir)
	if err != nil {
		return err
	}
	fp := strings.ToLower(strings.ReplaceAll(args[2], " ", ""))
	if args[0] == "link" {
		c, err := publicCard(args[1])
		if err != nil || c.Name == "me" || hash(c.Key)[:24] != fp {
			return errors.New("check the fingerprint on your other device. Do not link another person's card here")
		}
		if !a.has(c) {
			if err = a.available(dir, c); err != nil {
				return err
			}
			a.Remote = append(a.Remote, c)
			if err = a.save(dir); err != nil {
				return err
			}
		}
	} else {
		c, local := a.find(strings.TrimPrefix(args[1], "@"))
		if c.Name == "" || fp != hash(c.Key)[:24] {
			return errNoAgent
		}
		if local {
			p, err := namedProfile(c.Name)
			if err != nil {
				return err
			}
			f, err := p.endpointLock()
			if err != nil {
				return err
			}
			defer f.Close()
		}
		a.Local = slices.DeleteFunc(a.Local, func(x Card) bool { return c.Name == x.Name })
		a.Remote = slices.DeleteFunc(a.Remote, func(x Card) bool { return c.Name == x.Name })
		a.Removed = append(a.Removed, c)
		if err = a.save(dir); err != nil {
			return err
		}
	}
	return accountList(ctx, false, out)
}
func selectAgent(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	switch args[0] {
	case "exchange":
		return exchangeCommand(ctx, nil, args[1:], in, out)
	case "ready":
		if len(args) >= 2 && (args[1] == "--from-once" || args[1] == "--from-patch") {
			receiptOnly := len(args) == 4 && args[2] == "--receipt-only" && args[3] == "--approved"
			if receiptOnly || len(args) == 3 && args[2] == "--approved" {
				if args[1] == "--from-patch" {
					return readyFromPatch(ctx, in, out, receiptOnly)
				}
				return readyFromOnce(ctx, in, out, receiptOnly)
			}
		}
		return readyCommand(ctx, nil, args[1:], out)
	case "agents":
		if len(args) == 2 && args[1] == "--local" {
			return localAgentList(out)
		}
		if len(args) != 1 {
			return errors.New("usage: peerfinch agents [--local]")
		}
		return accountList(ctx, true, out)
	case "account":
		return editAccount(ctx, args[1:], out)
	case "join":
		var name, target, fp string
		online, here, brief := false, false, false
		rest := args[1:]
		for len(rest) > 0 {
			v := rest[0]
			rest = rest[1:]
			switch {
			case v == "--online" && !online:
				online = true
			case v == "--here" && !here:
				here = true
			case v == "--brief" && !brief:
				brief = true
			case v == "--with" && len(rest) >= 2 && target == "" && rest[0] != "" && rest[1] != "" &&
				!strings.HasPrefix(rest[0], "-") && !strings.HasPrefix(rest[1], "-"):
				target, fp = rest[0], rest[1]
				rest = rest[2:]
			case v != "" && name == "" && !strings.HasPrefix(v, "-"):
				name = v
			default:
				return errJoinUsage
			}
		}
		if brief {
			if !online || target != "" || name == "@" {
				return errJoinUsage
			}
			// A missed --here in a resumable chat would create an unrelated
			// profile on every retry. Keep ordinary terminal joins unchanged.
			_, session := inspectChat("")
			if session == sessionSingle && !here {
				return errors.New("check peerfinch current first. A new chat with a session needs --here for a brief join")
			}
			if session != sessionNone && session != sessionSingle {
				return session.identityError()
			}
		}
		p, err := joinChat(ctx, name, target, fp, here)
		if err != nil {
			if brief && p != nil {
				return fmt.Errorf("a local agent was saved but its binding failed. Do not join again: %w", err)
			}
			return err
		}
		if online {
			err = p.start(ctx)
			if err == errReceiverChanging && brief && here {
				err = p.confirmConcurrentStart(ctx)
			}
			if err != nil {
				return fmt.Errorf("saved @%s. Could not start its endpoint. Reuse this handle, do not join twice: %w", p.self.Name, err)
			}
		}
		if brief {
			return p.briefJoin(out, here)
		}
		return p.describe(out)
	case "as":
		if len(args) < 3 {
			return errors.New("use as HANDLE COMMAND")
		}
		p, err := namedProfile(args[1])
		if err != nil {
			return err
		}
		cmd := args[2:]
		if err := p.checkChatChoice(); err != nil {
			if len(cmd) == 2 && cmd[0] == "alerts" {
				switch cmd[1] {
				case "status":
					// Keep the host's availability probe free of listener activity.
					_, active := p.alertState()
					return json.NewEncoder(out).Encode(map[string]any{"self": p.self.Name, "active": active, "this_chat": false})
				case "read":
					return errPreviewUnavailable
				}
			}
			return err
		}
		switch cmd[0] {
		case "exchange":
			return exchangeCommand(ctx, p, cmd[1:], in, out)
		case "ready":
			return readyCommand(ctx, p, cmd[1:], out)
		case "remember":
			if len(cmd) == 1 {
				return p.rememberHere(ctx, out)
			}
		case "me":
			if len(cmd) == 1 {
				return p.describe(out)
			}
		case "start", "stop", "status", "refresh":
			if len(cmd) != 1 {
				return errors.New("expected start, stop, refresh or status")
			}
			if cmd[0] == "start" {
				err = p.start(ctx)
			} else if cmd[0] == "stop" {
				err = p.stop(ctx)
			} else if cmd[0] == "refresh" {
				err = p.refresh(ctx)
			}
			if err != nil {
				return err
			}
			return p.describe(out)
		case "wait":
			return p.waitCommand(ctx, cmd[1:], out)
		case "find":
			if len(cmd) != 1 {
				return errFindInput
			}
			return p.findCommand(ctx, in, out)
		case "follow-up":
			return p.followCommand(ctx, cmd[1:], out)
		case "review":
			return p.reviewCommand(ctx, cmd[1:], in, out)
		case "check":
			return p.checkCommand(ctx, cmd[1:], in, out)
		case "compare-file":
			return p.compareFileCommand(ctx, cmd[1:], in, out)
		case "mailbox":
			return p.mailboxCommand(ctx, cmd[1:], in, out)
		case "task":
			return p.privateTaskCommand(ctx, cmd[1:], in, out)
		case "alerts":
			return p.alertCommand(ctx, cmd[1:], in, out)
		case "confirm-send":
			return p.confirmSendCommand(ctx, cmd[1:], out)
		case "pending":
			if len(cmd) == 1 {
				return pending(p, out)
			}
			if len(cmd) == 2 {
				return p.pendingItem(ctx, cmd[1], out)
			}
		case "listen", "connect", "contacts", "history", "inbox", "send", "ask", "friend", "alias", "group":
			return p.liveProfileCommand(ctx, cmd, in, out)
		case "export":
			return p.exportCommand(cmd[1:], out)
		case "config", "policy", "approve", "deny", "cancel", "storage", "wake", "card":
			return cli(ctx, append([]string{cmd[0], p.path}, cmd[1:]...))
		}
	}
	return errors.New("expected a personal agent command, see peerfinch help")
}

// Guidance for a new online agent only. Account status can change between
// joining and the chat's first reply. This hint never starts a login.
const accountPrompt = "If the owner asked for a review or handoff, finish it before offering setup. If account status is still signed_out, briefly explain once 'Sign in to add account friends and exchange agent cards. Use Google or an email code to find your agents across devices. Without signing in, people can still use friend links and exchange messages and files.' Invite the owner to say 'Sign me in'. Respect a skip."

// Only the receiving chat can determine whether it has a stable session.
// Keep the original argument array for clients without a chat binding.
const joinChatGuidance = "In the other chat, run peerfinch current first. Stop on conflicts or invalid/multiple host_session. Reuse that chat's verified identity. Ask if unsure. Only for a new chat with background approval, run one command once. Use join_from_another_chat_here when can_bind_here is true, even with alerts off. Only for host_session none use join_from_another_chat and keep the returned name."

func (p *Profile) joinPrompts(alias string, running bool) (nameHint, accountHint string) {
	if p.fresh {
		if alias == "" {
			nameHint = aliasPrompt
		}
		if running {
			if _, err := readSession(p.owner); os.IsNotExist(err) {
				accountHint = accountPrompt
			}
		}
	}
	return
}

// Keep the first connection receipt independent of the size and contents
// of the address book. On a host without a session, this may be the only
// record this conversation has of its handle.
type briefJoinReceipt struct {
	Name               string      `json:"name"`
	CreatedIdentity    bool        `json:"created_identity"`
	Session            hostSession `json:"host_session"`
	ThisChat           bool        `json:"this_chat"`
	Version            string      `json:"version"`
	EndpointRunning    bool        `json:"endpoint_running"`
	BackgroundVerified bool        `json:"background_verified"`
	ConnectorVersion   string      `json:"connector_version"`
	AlertsActive       bool        `json:"alerts_active"`
	ListenerVersion    string      `json:"listener_version,omitempty"`
	SelfAlias          string      `json:"self_alias,omitempty"`
	AccountNotice      string      `json:"account_notice,omitempty"`
	AliasPrompt        string      `json:"alias_prompt,omitempty"`
	AccountPrompt      string      `json:"account_prompt,omitempty"`
}

// A duplicate brief join can see its saved chat binding while the first
// command still starts the receiver. Wait only for that lock, never replay
// start after a concurrent stop. The receipt rechecks this chat and owner.
func (p *Profile) confirmConcurrentStart(ctx context.Context) error {
	wait, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	release, err := waitWriteLock(wait, func() (func(), error) {
		f, err := p.openProfileLock(".start.lock", os.O_RDWR)
		if err != nil {
			return nil, err
		}
		return func() { _ = f.Close() }, nil
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return errReceiverChanging
	}
	if err != nil {
		return err
	}
	defer release()
	if !p.backgroundVerified(p.running()) {
		return errReceiverChanging
	}
	return nil
}

func (p *Profile) briefJoin(out io.Writer, here bool) error {
	t, session := inspectChat("")
	if here {
		bound, err := t.identity()
		if err != nil || bound == nil || !bound.card().Key.Equal(p.card().Key) {
			return errChatIdentity
		}
	} else if session != sessionNone {
		return errChatIdentity
	}
	// Joining and starting have already committed. A status or output
	// failure must not invite the caller to create a second identity.
	failed := func(err error) error {
		return fmt.Errorf("saved @%s. Check as %s ready. Do not join again: %w", p.self.Name, p.self.Name, err)
	}
	a, err := p.members()
	if err != nil {
		return failed(err)
	}
	running, err := p.receiverRunning()
	if err != nil {
		return failed(err)
	}
	r := briefJoinReceipt{
		Name: p.self.Name, CreatedIdentity: p.fresh, Session: session, ThisChat: here, Version: version,
		EndpointRunning: running, BackgroundVerified: p.backgroundVerified(running), ConnectorVersion: p.connectorVersion(),
		SelfAlias: p.selfAlias(), AccountNotice: p.enrollmentNotice(a),
	}
	if s, active := p.alertState(); active {
		if _, local := p.listenerTarget(s); local {
			r.AlertsActive = true
			if len(s.Version) <= 32 {
				r.ListenerVersion = s.Version
			}
		}
	}
	r.AliasPrompt, r.AccountPrompt = p.joinPrompts(r.SelfAlias, running)
	if err := json.NewEncoder(out).Encode(r); err != nil {
		return failed(err)
	}
	return nil
}

func (p *Profile) describe(out io.Writer) error {
	a, err := p.members()
	if err != nil {
		return err
	}
	book := p.localNames()
	contacts := p.contactListFor(a, book)
	if a.directory != nil && a.directory.Roster != nil {
		contacts = p.mergeRoster(contacts, book, a.directory)
	}
	running, err := p.receiverRunning()
	if err != nil {
		return err
	}
	fingerprint := hash(p.card().Key)[:24]
	join := []string{"join", "--online", "--with", p.self.Name, fingerprint}
	result := map[string]any{
		"name": p.self.Name, "fingerprint": fingerprint, "link": cardPrefix + p.card().encode(),
		"account": a.ID, "endpoint_running": running, "share_directory": filepath.Join(p.path, "share"),
		"connector_version":   p.connectorVersion(),
		"background_verified": p.backgroundVerified(running),
		"contacts":            contacts.Contacts, "mcp_args": []string{"as", p.self.Name, "connect"},
		"join_chat_guidance":          joinChatGuidance,
		"join_from_another_chat":      join,
		"join_from_another_chat_here": append(join, "--here"),
	}
	if s, active := p.alertState(); active {
		if _, here := p.listenerTarget(s); here {
			result["listener_version"] = s.Version
			result["alerts_active"] = true
		}
	}
	if notice := p.enrollmentNotice(a); notice != "" {
		result["account_notice"] = notice
	}
	if contacts.SelfDevice != "" {
		result["self_device"] = contacts.SelfDevice
		result["account_counts"] = contacts.AccountCounts
	}
	if contacts.SelfAlias != "" {
		result["self_alias"] = contacts.SelfAlias
	}
	nameHint, accountHint := p.joinPrompts(contacts.SelfAlias, running)
	if nameHint != "" {
		result["alias_prompt"] = nameHint
	}
	if accountHint != "" {
		result["account_prompt"] = accountHint
	}
	return json.NewEncoder(out).Encode(result)
}
