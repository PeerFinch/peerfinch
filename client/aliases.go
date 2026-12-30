package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Local names are a view of the address book. They never become part of a
// Card, Contact, Message, signed directory, delivery record or wire payload.
type LocalNames struct {
	FriendAlias string `json:"friend_alias,omitempty"`
	AgentAlias  string `json:"agent_alias,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
}

type aliasRecord struct {
	Name   string `json:"name"`
	Friend string `json:"friend,omitempty"`
	Agent  string `json:"agent,omitempty"`
}

func (r aliasRecord) labels() LocalNames {
	label := r.Friend
	if r.Agent != "" {
		if label != "" {
			label += " · "
		}
		label += r.Agent
	}
	return LocalNames{r.Friend, r.Agent, label}
}

// One private file for named agents under the same local owner. Legacy
// individual profiles get separate files. Every lookup needs the full
// verified key digest AND the handle. A nickname never creates a contact.
type aliasBook map[string]aliasRecord

const aliasFile = ".aliases.json"
const aliasMaxBytes = 4 << 20

var (
	errAliasBook    = errors.New("local contact names unavailable; check the private address book before editing or using an alias")
	errAliasName    = errors.New("choose a name of 1–32 letters or digits, optionally with spaces, hyphens, underscores or middle dots")
	errAliasTaken   = errors.New("this friend already has an agent with that name; choose a distinct agent alias")
	errAmbiguous    = errors.New("more than one contact matches; list contacts and ask which agent before sending")
	errAliasMissing = errors.New("no verified contact matches this name; check contacts or use the confirmed @handle")
	errAliasUsage   = errors.New("use alias self [NAME], alias sync, alias clear-self, alias set HANDLE [--friend NAME] [--agent NAME], alias clear HANDLE [friend|agent], alias rename-friend OLD NEW, alias list [FRIEND], or alias resolve FRIEND/AGENT")
)

func (p *Profile) aliasDir() string {
	if p.owner != "" {
		return p.owner
	}
	return p.path
}

// Restrict local labels before showing them in another process or a host
// turn. Forbid markup, controls, bidi overrides and invisible separators.
// Real names can contain spaces and combining marks. Never silently truncate.
func cleanAlias(s string) (string, error) {
	if !utf8.ValidString(s) || len(s) > 512 {
		return "", errAliasName
	}
	s = norm.NFC.String(strings.Trim(s, " "))
	if s == "" || utf8.RuneCountInString(s) > 32 {
		return "", errAliasName
	}
	mark := false
	for _, r := range s {
		switch {
		case r == 0x34f || r == 0x115f || r == 0x1160 || r == 0x3164 || r == 0xffa0 || unicode.Is(unicode.Variation_Selector, r):
			return "", errAliasName
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			mark = true
		case mark && (unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r)):
		case mark && strings.ContainsRune(" _-·", r):
			mark = false
		default:
			return "", errAliasName
		}
	}
	if !mark {
		return "", errAliasName
	}
	return s, nil
}

func (p *Profile) readAliases() (aliasBook, error) {
	path := filepath.Join(p.aliasDir(), aliasFile)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return aliasBook{}, nil
	}
	if err != nil || !info.Mode().IsRegular() || !privateAccountDir(info) || info.Size() > aliasMaxBytes {
		return nil, errAliasBook
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errAliasBook
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(opened, info) {
		return nil, errAliasBook
	}
	dec := json.NewDecoder(io.LimitReader(f, aliasMaxBytes+1))
	dec.DisallowUnknownFields()
	var book aliasBook
	if dec.Decode(&book) != nil || book == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errAliasBook
	}
	for key, r := range book {
		if !validHash.MatchString(key) || !handle.MatchString(r.Name) || r.Friend == "" && r.Agent == "" {
			return nil, errAliasBook
		}
		for _, part := range []string{r.Friend, r.Agent} {
			if part != "" {
				if n, e := cleanAlias(part); e != nil || n != part {
					return nil, errAliasBook
				}
			}
		}
	}
	return book, nil
}

func (b aliasBook) lookup(name, pin string) LocalNames {
	r, ok := b[pin]
	if !ok || name != r.Name {
		return LocalNames{}
	}
	return r.labels()
}

// A malformed book must not stop delivery or replace names with arbitrary
// bytes. Only explicit lookups and edits require a readable book.
func (p *Profile) localNames() aliasBook {
	b, _ := p.readAliases()
	return b
}

func (b aliasBook) view(p *Profile, e Entry) View {
	v := e.view()
	peer := v.From
	if peer == p.self.Name {
		peer = v.To
	} else if v.To != p.self.Name {
		return v
	}
	v.PeerNames = p.peerNames(b, peer, e.PeerFingerprint)
	// display_name has always labelled the other contact in both directions.
	// Preserve that lookup for older clients, and identify the speaker too.
	if v.From == p.self.Name {
		v.Direction, v.SenderName = "outgoing", p.selfAlias()
		v.PendingDelivery = p.pendingDelivery(e)
	} else {
		v.Direction, v.SenderName = "incoming", v.DisplayName
	}
	if v.SenderName == "" {
		v.SenderName = "@" + v.From
	}
	v.ReplyTo = p.directReference(e)
	return p.groupView(e, v)
}

func (r aliasRecord) matches(s string) bool {
	if s == "" {
		return false
	}
	if strings.EqualFold(r.Friend, s) || strings.EqualFold(r.Agent, s) {
		return true
	}
	if r.Friend == "" || r.Agent == "" {
		return false
	}
	for _, sep := range []string{"/", "的", " · "} {
		if strings.EqualFold(r.Friend+sep+r.Agent, s) {
			return true
		}
	}
	return false
}

// Explicit @handles always have their original interpretation. Without @,
// match the whole query and never pick the first of several matches. Resolve
// only in this agent's own contact set, including blocked rows as conflicts.
func (p *Profile) resolvePeer(query string) (string, error) {
	name, _, err := p.resolveTarget(query)
	return name, err
}

// Carry the verified key into the actual queue operation. In particular, a
// change to a contact while a long input is read must not redirect a send.
func (p *Profile) resolveTarget(query string) (string, string, error) {
	if strings.HasPrefix(query, "@") {
		h := strings.TrimPrefix(query, "@")
		if !handle.MatchString(h) {
			return "", "", errAliasMissing
		}
		return h, "", nil
	}
	if query == "" || len(query) > 1024 || !utf8.ValidString(query) {
		return "", "", errAliasMissing
	}
	book, err := p.readAliases()
	if err != nil {
		return "", "", err
	}
	query = norm.NFC.String(strings.Trim(query, " "))
	// A private note for this profile belongs to the shared address book.
	// It must not hide this chat's own name from collision checks.
	self, err := p.readSelfAlias()
	if err != nil {
		return "", "", err
	}
	if self != "" && strings.EqualFold(query, self) {
		return "", "", errAmbiguous
	}
	// Allow an owner's other local agents to be addressed by their chosen
	// names. Overlay on this read only. Remote names (including linked
	// devices) are display data and never influence routing.
	var pin string
	if p.owner != "" {
		a, err := p.members()
		if err != nil {
			return "", "", err
		}
		for _, c := range a.Local {
			if c.Name == p.self.Name {
				continue
			}
			key := hash(c.Key)
			label := book[key]
			if label.Name != "" && label.Name != c.Name {
				continue
			}
			dir := memberPath(p.owner, c.Name)
			if checkMemberPath(dir) != nil {
				return "", "", errAliasBook
			}
			alias, err := readName(filepath.Join(dir, selfAliasFile), c.Name, key)
			// An unreadable name could be another match. An agent that
			// never chose a name has no such reservation.
			if err != nil {
				return "", "", errAliasBook
			}
			if alias == "" {
				continue
			}
			// A private note takes precedence for addressing. Still reserve
			// the local name so a note written in another chat cannot make
			// the same query point to a different agent.
			local := aliasRecord{Name: c.Name, Friend: label.Friend, Agent: alias}
			if local.matches(query) {
				if pin != "" && pin != key {
					return "", "", errAmbiguous
				}
				pin = key
			}
			if label.Agent == "" {
				book[key] = local
			}
		}
	}
	// A stale label, or one belonging only to a different local agent,
	// must never silently fall back to a same-spelled bare handle.
	reserved := pin != ""
	for _, r := range book {
		if r.matches(query) {
			reserved = true
			break
		}
	}
	if !reserved {
		if handle.MatchString(query) {
			return query, "", nil
		}
		return "", "", errAliasMissing
	}
	if strings.EqualFold(query, p.self.Name) {
		return "", "", errAmbiguous
	}
	var name string
	for _, c := range p.contacts() {
		key := hash(c.Key)
		r := book[key]
		// A reserved name alone cannot select a contact. Its own exact
		// bare handle is still valid even if a private note hides the name.
		if (r.Name == c.Name && r.matches(query)) || (key == pin && c.Name == query) {
			if pin != "" && pin != key {
				return "", "", errAmbiguous
			}
			name, pin = c.Name, key
		} else if strings.EqualFold(c.Name, query) {
			return "", "", errAmbiguous
		}
	}
	if name == "" {
		return "", "", errAliasMissing
	}
	return name, pin, nil
}

type AliasEdit struct {
	Action    string `json:"action" jsonschema:"get-self, set-self, sync-self or clear-self for your own shared name. set, clear or rename-friend for private contact notes."`
	Handle    string `json:"handle,omitempty" jsonschema:"Exact existing contact handle. No aliases here."`
	Friend    string `json:"friend_alias,omitempty" jsonschema:"Owner's name for a friend. Shared by that friend's agents. For rename-friend this is the old name."`
	Agent     string `json:"agent_alias,omitempty" jsonschema:"The name to share for set-self, or a private note for set."`
	Field     string `json:"field,omitempty" jsonschema:"For clear only. Omit for both or use friend or agent."`
	NewFriend string `json:"new_friend_alias,omitempty" jsonschema:"For rename-friend only. The replacement friend name."`
}
type AliasResult struct {
	Name string `json:"name,omitempty"`
	LocalNames
	Updated         int    `json:"updated"`
	SelfAlias       string `json:"self_alias,omitempty"`
	Visibility      string `json:"visibility,omitempty"`
	DirectoryName   bool   `json:"directory_name,omitempty"`
	AccountSync     string `json:"account_sync,omitempty"`
	ConnectorUpdate bool   `json:"connector_update_required,omitempty"`
}

func (p *Profile) editAlias(ctx context.Context, op AliasEdit) (AliasResult, error) {
	var out AliasResult
	for _, s := range []*string{&op.Friend, &op.Agent, &op.NewFriend} {
		if *s != "" {
			v, e := cleanAlias(*s)
			if e != nil {
				return out, e
			}
			*s = v
		}
	}
	switch op.Action {
	case "get-self", "set-self", "clear-self", "sync-self":
		return p.editSelfAlias(ctx, op)
	}
	// Share the account's writer lock so two conversations cannot lose
	// each other's edits. No membership or policy file is written here.
	lock, err := ownerLock(ctx, p.aliasDir())
	if err != nil {
		return out, err
	}
	defer lock.Close()
	book, err := p.readAliases()
	if err != nil {
		return out, err
	}
	if op.Action == "rename-friend" {
		if op.Friend == "" || op.NewFriend == "" || op.Agent != "" || op.Handle != "" || op.Field != "" {
			return out, errAliasUsage
		}
		if _, e := p.contactsForFriend(ctx, book, op.Friend); e != nil {
			return out, e
		}
		for pin, r := range book {
			if strings.EqualFold(r.Friend, op.Friend) {
				r.Friend = op.NewFriend
				book[pin] = r
				out.Updated++
			} else if strings.EqualFold(r.Friend, op.NewFriend) {
				return AliasResult{}, errors.New("that friend name is in use; no groups were merged")
			}
		}
		out.FriendAlias = op.NewFriend
	} else {
		name := strings.TrimPrefix(op.Handle, "@")
		if !handle.MatchString(name) || op.NewFriend != "" {
			return out, errAliasUsage
		}
		if name == p.self.Name {
			return out, errSelfUsage
		}
		c, e := p.get(name)
		if e != nil || c.Policy == Blocked {
			return out, errBlocked
		}
		key := hash(c.Key)
		r, ok := book[key]
		if ok && r.Name != name {
			return out, errAliasBook
		}
		r.Name = name
		switch op.Action {
		case "set":
			if op.Agent == "" && op.Friend == "" || op.Field != "" {
				return out, errAliasUsage
			}
			if op.Agent != "" {
				r.Agent = op.Agent
			}
			if op.Friend != "" {
				r.Friend = op.Friend
			}
		case "clear":
			if op.Friend != "" || op.Agent != "" {
				return out, errAliasUsage
			}
			switch op.Field {
			case "friend":
				r.Friend = ""
			case "agent":
				r.Agent = ""
			case "":
				r.Friend = ""
				r.Agent = ""
			default:
				return out, errAliasUsage
			}
		default:
			return out, errAliasUsage
		}
		if r.Friend != "" && r.Agent != "" {
			for pin, other := range book {
				if key != pin && strings.EqualFold(r.Friend, other.Friend) && strings.EqualFold(r.Agent, other.Agent) {
					return out, errAliasTaken
				}
			}
		}
		if r.Friend == "" && r.Agent == "" {
			delete(book, key)
		} else {
			book[key] = r
		}
		out = AliasResult{Name: name, LocalNames: r.labels(), Updated: 1}
	}
	data, err := json.Marshal(book)
	if err != nil || len(data) > aliasMaxBytes {
		return AliasResult{}, errAliasBook
	}
	if err = writeJSON(filepath.Join(p.aliasDir(), aliasFile), book); err != nil {
		return AliasResult{}, err
	}
	return out, nil
}

func (p *Profile) contactsForFriend(ctx context.Context, book aliasBook, friend string) (ContactList, error) {
	name, err := cleanAlias(friend)
	if err != nil {
		return ContactList{}, err
	}
	list := p.listedContacts(ctx, book)
	list.Contacts = slices.DeleteFunc(list.Contacts, func(v FriendView) bool { return !strings.EqualFold(v.FriendAlias, name) })
	if len(list.Contacts) == 0 {
		return ContactList{}, errAliasMissing
	}
	return list, nil
}

func (p *Profile) aliasCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errAliasUsage
	}
	emit := json.NewEncoder(out).Encode
	op := AliasEdit{Action: args[0]}
	switch {
	case args[0] == "self" && len(args) == 1:
		op.Action = "get-self"
	case args[0] == "self" && len(args) == 2:
		op.Action, op.Agent = "set-self", args[1]
	case args[0] == "sync" && len(args) == 1:
		op.Action = "sync-self"
	case args[0] == "clear-self" && len(args) == 1:
		op.Action = "clear-self"
	case args[0] == "list" && len(args) <= 2:
		book, err := p.readAliases()
		if err != nil {
			return err
		}
		if len(args) == 1 {
			return emit(p.listedContacts(ctx, book))
		}
		list, err := p.contactsForFriend(ctx, book, args[1])
		if err != nil {
			return err
		}
		return emit(list)
	case args[0] == "resolve" && len(args) == 2:
		name, pin, err := p.resolveTarget(args[1])
		if err != nil {
			return err
		}
		c, err := p.get(name)
		if err != nil || c.Policy == Blocked || pin != "" && hash(c.Key) != pin {
			return errAliasMissing
		}
		return emit(p.friendView(c, p.localNames()))
	case args[0] == "set" && len(args) >= 4 && len(args)%2 == 0:
		op.Handle = args[1]
		for i := 2; i < len(args); i += 2 {
			if args[i+1] == "" {
				return errAliasUsage
			}
			switch {
			case args[i] == "--friend" && op.Friend == "":
				op.Friend = args[i+1]
			case args[i] == "--agent" && op.Agent == "":
				op.Agent = args[i+1]
			default:
				return errAliasUsage
			}
		}
	case args[0] == "clear" && (len(args) == 2 || len(args) == 3):
		op.Handle = args[1]
		if len(args) == 3 {
			op.Field = args[2]
			if op.Field == "" {
				return errAliasUsage
			}
		}
	case args[0] == "rename-friend" && len(args) == 3:
		op.Friend, op.NewFriend = args[1], args[2]
	default:
		return errAliasUsage
	}
	result, err := p.editAlias(ctx, op)
	if err != nil {
		return err
	}
	return emit(result)
}
