package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Handles are local labels. Only an explicitly verified public key is an
// identity. The URL fragment never belongs in a network request.
const cardPrefix = "https://peerfinch.com/add/#"

// Keep these exact forms in sync with public/cards.mjs. The browser
// can change the language without changing the private fragment.
func friendLinkPayload(input string) (string, bool) {
	for _, prefix := range []string{cardPrefix, "https://peerfinch.com/add/?lang=zh#", "https://peerfinch.com/add/?lang=en#"} {
		if payload, ok := strings.CutPrefix(input, prefix); ok {
			return payload, true
		}
	}
	return input, false
}

func publicCard(input string) (Card, error) {
	payload, _ := friendLinkPayload(input)
	return decodeCard(payload)
}
func cardInfo(card Card) map[string]string {
	return map[string]string{"name": card.Name, "link": cardPrefix + card.encode(), "fingerprint": hash(card.Key)[:24]}
}
func defaultPath() (string, error) {
	parent, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(parent) {
		return "", errors.New("no private user configuration directory")
	}
	return filepath.Join(parent, "peerfinch", "default"), nil
}
func myProfile(create bool, name string) (*Profile, error) {
	path, err := defaultPath()
	if err != nil {
		return nil, err
	}
	name = strings.TrimPrefix(name, "@")
	if name != "" && !handle.MatchString(name) {
		return nil, errors.New("choose a handle starting with a lowercase letter, up to 31 characters")
	}
	root, err := os.Lstat(path)
	if os.IsNotExist(err) && create {
		if name == "" {
			name = "finch-" + randomID()[:10]
		}
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		if err = os.Mkdir(path, 0700); err != nil {
			return nil, err
		}
		return initProfile(path, name)
	}
	if err != nil || !root.IsDir() {
		return nil, errors.New("no default profile, run peerfinch setup first")
	}
	if info, err := os.Lstat(filepath.Join(path, "identity.json")); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("existing profile is incomplete, refusing to replace it")
	}
	p, err := openProfile(path)
	if err != nil {
		return nil, err
	}
	if name != "" && name != p.self.Name {
		return nil, errors.New("a different identity already exists, use peerfinch me to view it")
	}
	return p, nil
}

func (p *Profile) addFriend(input, policy string) (map[string]string, error) {
	c, err := publicCard(input)
	if err != nil {
		return nil, err
	}
	if policy != Free && policy != Send && policy != Both {
		return nil, errors.New("choose free, send or both")
	}
	// Avoid replacing keys or loosening an existing contact policy on re-add.
	existing, err := p.get(c.Name)
	if err == nil {
		if !existing.Key.Equal(c.Key) || existing.Policy == Blocked {
			return nil, errors.New("conflicting or blocked contact, no changes made")
		}
		policy = existing.Policy
	} else if err = p.pin(c, policy); err != nil {
		return nil, err
	}
	return map[string]string{"friend": c.Name, "fingerprint": hash(c.Key)[:24], "policy": policy, "your_link": cardPrefix + p.card().encode()}, nil
}

func (p *Profile) addressBook() ContactList {
	return p.contactList(p.localNames())
}

func (p *Profile) friendView(c Contact, book aliasBook) FriendView {
	mine, local := p.relation(c.Card)
	pin := hash(c.Key)
	return FriendView{Name: c.Name, Policy: c.Policy, Connection: p.connection(c.Name), Mine: mine, OnDevice: local, CanMessage: c.Policy != Blocked, Fingerprint: pin[:24], pin: pin, PeerNames: p.peerNames(book, c.Name, pin)}
}

func (p *Profile) contactList(book aliasBook) ContactList {
	a, err := p.members()
	if err != nil {
		return ContactList{Self: p.self.Name, SelfAlias: p.selfAlias(), Contacts: []FriendView{}}
	}
	return p.contactListFor(a, book)
}

func (p *Profile) contactListFor(a ownerAccount, book aliasBook) ContactList {
	out := ContactList{Self: p.self.Name, SelfAlias: p.selfAlias(), Contacts: []FriendView{}}
	for _, c := range p.contactsFor(a) {
		if c.Policy == Blocked {
			continue
		}
		m, local := a.find(c.Name)
		pin := hash(c.Key)
		labels := p.labelsFor(a, c, PeerNames{LocalNames: book.lookup(c.Name, pin)})
		out.Contacts = append(out.Contacts, FriendView{Name: c.Name, Policy: c.Policy, Connection: p.connection(c.Name),
			// A registered profile can be missing after a partial restore.
			// Check metadata only. An intact offline agent is still eligible.
			soleLocal: local && len(a.Local) == 2 && m.Key.Equal(c.Key) && checkMemberPath(memberPath(p.owner, c.Name)) == nil,
			Mine:      m.Name != "" && m.Key.Equal(c.Key), OnDevice: local, CanMessage: true, Fingerprint: pin[:24], pin: pin, PeerNames: labels})
	}
	return out
}

var errBusy = errors.New("profile busy, stop its existing PeerFinch endpoint first")

func (p *Profile) online(ctx context.Context, r routeConfig, stdio bool) error {
	return p.runEndpoint(ctx, r, stdio, nil)
}

// Only the process that actually takes the endpoint lock signals ownership.
// A second process may merely be waiting for a receiver to exit.
func (p *Profile) runEndpoint(ctx context.Context, r routeConfig, stdio bool, owned chan<- struct{}) error {
	// A second chat uses the same local queues. It can take over only after
	// the previous owner of the OS endpoint lock exits.
	acquired := make(chan error, 1)
	stopped := make(chan struct{})
	life, stop := context.WithCancel(ctx)
	defer func() { stop(); <-stopped }()
	go func() {
		defer close(stopped)
		sent := false
		for {
			lock, err := p.endpointLock()
			if err == nil {
				defer lock.Close()
				p.enableConnections()
				if owned != nil {
					close(owned)
				}
				if p.owner != "" {
					defer os.Remove(filepath.Join(p.path, ".routes.json"))
				}
				if !sent {
					acquired <- nil
				}
				go p.wakeLoop(life, queueCodex, wakeCooldown)
				p.serve(life, r)
				return
			}
			if !errors.Is(err, errBusy) {
				if !sent {
					acquired <- err
				}
				return
			}
			if !sent {
				acquired <- nil
				sent = true
			}
			select {
			case <-life.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}()
	if err := <-acquired; err != nil {
		return err
	}
	if stdio {
		return tools(p).Run(life, &mcp.StdioTransport{})
	}
	<-life.Done()
	return life.Err()
}
func currentRoute() (routeConfig, error) {
	return friendRoute(os.Getenv("PEERFINCH_CONNECT"), os.Getenv("PEERFINCH_ROUTE"))
}

func liveCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	emit := json.NewEncoder(out).Encode
	if len(args) == 2 && args[0] == "inspect" {
		c, err := publicCard(args[1])
		if err != nil {
			return err
		}
		return emit(cardInfo(c))
	}
	if args[0] == "setup" && len(args) > 2 {
		return errors.New("usage: peerfinch setup [HANDLE]")
	}
	name := ""
	if args[0] == "setup" && len(args) == 2 {
		name = args[1]
	}
	p, err := myProfile(args[0] == "setup", name)
	if err != nil {
		return err
	}
	return p.liveProfileCommand(ctx, args, in, out)
}
func (p *Profile) liveProfileCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	emit := json.NewEncoder(out).Encode
	switch args[0] {
	case "group":
		return p.groupCommand(ctx, args[1:], in, out)
	case "alias":
		return p.aliasCommand(ctx, args[1:], out)
	case "setup", "me":
		if args[0] == "me" && len(args) != 1 {
			break
		}
		info := cardInfo(p.card())
		info["share_directory"] = filepath.Join(p.path, "share")
		info["profile"] = p.path
		if s := p.selfAlias(); s != "" {
			info["self_alias"] = s
		} else if p.fresh {
			info["alias_prompt"] = aliasPrompt
		}
		return emit(info)
	case "friend":
		if len(args) != 3 {
			return errors.New("usage: peerfinch friend VERIFIED_LINK free|send|both")
		}
		added, err := p.addFriend(args[1], args[2])
		if err != nil {
			return err
		}
		return emit(added)
	case "listen", "connect":
		if len(args) != 1 {
			break
		}
		r, err := currentRoute()
		if err != nil {
			return err
		}
		if args[0] == "listen" {
			fmt.Fprintln(out, "PeerFinch is running. Leave this window open for delivery. Press Ctrl+C to stop.")
		}
		return p.online(ctx, r, args[0] == "connect")
	case "contacts":
		if len(args) == 3 && args[1] == "--friend" {
			return p.aliasCommand(ctx, []string{"list", args[2]}, out)
		}
		if len(args) != 1 {
			break
		}
		return emit(p.listedContacts(ctx, p.localNames()))
	case "history", "inbox":
		if len(args) >= 3 && args[0] != "history" || len(args) > 5 || len(args) == 5 && args[2] != "--replies-to" && args[2] != "--reply-files" && args[2] != "--thread" {
			break
		}
		if len(args) >= 3 && (args[2] == "--task" || args[2] == "--tasks") {
			if args[1] == "" || len(args) == 4 && !validID.MatchString(args[3]) {
				return errTaskHistory
			}
			var id, before string
			if args[2] == "--task" {
				if len(args) != 4 {
					return errTaskHistory
				}
				id = args[3]
			} else if len(args) == 4 {
				before = args[3]
			}
			h, err := p.readTaskHistory(ctx, args[1], id, before)
			if err != nil {
				return err
			}
			return emit(h)
		}
		var peer string
		if len(args) >= 2 {
			var err error
			peer, err = p.resolvePeer(args[1])
			if err != nil {
				return err
			}
		}
		if len(args) >= 3 {
			var history History
			var err error
			switch args[2] {
			case "--thread":
				if len(args) < 4 || len(args) == 5 && args[4] == "" {
					return errThreadUse
				}
				var before string
				if len(args) == 5 {
					before = args[4]
				}
				history, err = p.directThread(ctx, peer, args[3], before)
			case "--replies-to", "--reply-files":
				if len(args) < 4 {
					return errRepliesUse
				}
				var before string
				if len(args) == 5 {
					before = args[4]
					if before == "" {
						return errRepliesUse
					}
				}
				history, err = p.filteredRepliesPage(ctx, peer, args[3], before, args[2] == "--reply-files")
			case "--question-id":
				if len(args) != 4 || args[1] != "@"+peer {
					return errPickup
				}
				history, err = p.readQuestionID(ctx, args[1], args[3])
			case "--question":
				if len(args) != 4 || args[1] != "@"+peer {
					return errPickup
				}
				history, err = p.readPickup(ctx, args[1], args[3])
			case "--received-id":
				if len(args) != 4 || !validID.MatchString(args[3]) {
					return errReceivedLookup
				}
				history, err = p.receivedHistory(peer, args[3])
			case "--sent", "--outgoing", "--sent-files", "--received", "--received-files":
				received := args[2] == "--received" || args[2] == "--received-files"
				var before string
				if len(args) == 4 {
					before = args[3]
					if !validID.MatchString(before) {
						if received {
							return errReceivedCursor
						}
						return errSentCursor
					}
				}
				if received {
					history, err = p.receivedPage(peer, before, args[2] == "--received-files")
				} else if args[2] == "--outgoing" {
					history, err = p.outgoingPage(peer, before)
				} else {
					history, err = p.sentPage(peer, before, args[2] == "--sent-files")
				}
			default:
				if len(args) != 3 {
					return errSentLookup
				}
				history, err = p.sentHistory(peer, args[2])
			}
			if err != nil {
				return err
			}
			return emit(history)
		}
		return emit(p.savedMailStatus(History{Source: Notice, Messages: p.log(peer, 20, args[0] == "inbox")}))
	case "ask":
		return p.askHere(ctx, args[1:], in, out)
	case "send":
		if len(args) != 2 {
			break
		}
		r, err := currentRoute()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(in, MaxText*6+4097))
		if err != nil || !utf8.Valid(data) || len(data) > MaxText*6+4096 {
			return errProtocol
		}
		// The owner may have chosen a profile while stdin was open.
		if err := p.checkChatChoice(); err != nil {
			return err
		}
		var body struct {
			Text       string     `json:"text"`
			Files      []string   `json:"files"`
			ReplyTo    messageRef `json:"reply_to"`
			FollowUpTo messageRef `json:"follow_up_to"`
			ReplyOnce  onceFlag   `json:"reply_once"`

			WaitForReply waitSeconds `json:"wait_for_reply"`
		}
		reader := json.NewDecoder(strings.NewReader(string(data)))
		reader.DisallowUnknownFields()
		if err := reader.Decode(&body); errors.Is(err, errWaitQuestion) {
			return err
		} else if err != nil || reader.Decode(new(any)) != io.EOF {
			return errors.New("supply a JSON object with text and/or files and optional reply_to on standard input")
		}
		before := p.previewBeforeWait(body.WaitForReply)
		entry, err := p.queueSend(ctx, SendInput{
			To: args[1], Text: body.Text, Files: body.Files, ReplyTo: body.ReplyTo,
			ReplyOnce: body.ReplyOnce, WaitForReply: body.WaitForReply, FollowUpTo: body.FollowUpTo,
		}, data, true)
		if err != nil {
			return err
		}
		return p.writeSendResult(ctx, r, entry, before, body.WaitForReply, body.FollowUpTo, out)
	}
	return errors.New("unexpected arguments, see peerfinch help")
}

func (p *Profile) writeSendResult(ctx context.Context, r routeConfig, entry Entry, before alertState, seconds waitSeconds, follow messageRef, out io.Writer) error {
	result := p.cliSendResult(ctx, r, entry, seconds)
	result.FollowUpTo = string(follow)
	return p.writeQuestionResult(ctx, entry, before, result, out)
}

func (p *Profile) writeQuestionResult(ctx context.Context, entry Entry, before alertState, result SendOutput, out io.Writer) error {
	if before.ID != "" && result.ReplyWait != nil && result.ReplyWait.State == "received" {
		return p.writeWaitReply(ctx, out, before, entry.PeerFingerprint, result)
	}
	return json.NewEncoder(out).Encode(result)
}

func (p *Profile) cliSendResult(ctx context.Context, r routeConfig, entry Entry, seconds waitSeconds) SendOutput {
	if entry.State != "queued" {
		return p.sendResult(ctx, entry, seconds)
	}
	timeout := 30 * time.Second
	if c, err := p.get(entry.Message.To); err == nil {
		if mine, local := p.relation(c.Card); mine && local {
			other := Profile{path: memberPath(p.owner, c.Name)}
			if !other.running() {
				timeout = 700 * time.Millisecond
			}
		}
	}
	life, stop := context.WithCancel(ctx)
	done, owned := make(chan struct{}), make(chan struct{})
	go func() { defer close(done); _ = p.runEndpoint(life, r, false, owned) }()
	closeEndpoint := func() { stop(); <-done }

	// Waiting for an answer starts after delivery and has its own deadline.
	wait, cancel := context.WithTimeout(ctx, timeout)
	entry = p.waitForReceipt(wait, entry, time.After(1800*time.Millisecond))
	cancel()
	if seconds > 0 && entry.State == "delivered" && entry.Replies {
		select {
		case <-owned:
			// This send is the only receiver. Keep it until the bounded
			// wait ends, without starting a daemon or changing settings.
			defer closeEndpoint()
			return p.sendResult(ctx, entry, seconds)
		default:
			// Do not take over if the existing receiver stops mid-wait.
		}
	}
	// Stop before reporting whether a pending send can retry in the background.
	closeEndpoint()
	return p.sendResult(ctx, entry, seconds)
}

// An acknowledgement may arrive just after queuing. Waiting briefly avoids
// a second tool call without ever presenting a local write as delivery.
func (p *Profile) settle(ctx context.Context, entry Entry) Entry {
	return p.waitForReceipt(ctx, entry, nil)
}

// A single send can be the only process carrying the queue. Shorten the
// wait only when a separate background receiver can keep trying for us.
// An endpoint lock alone can also belong to a second short-lived send.
func (p *Profile) backgroundWaiting(peer string) bool {
	if p.owner == "" {
		return false
	}
	if route := p.connection(peer); route != "waiting" && route != "retrying" {
		return false
	}
	var run string
	if readJSON(filepath.Join(p.path, readyFile), &run) != nil || !p.hasRunID(startFile, run) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.links == nil // this command has not taken over the connection
}

func (p *Profile) waitForReceipt(ctx context.Context, entry Entry, probe <-chan time.Time) Entry {
	tick := time.NewTicker(120 * time.Millisecond)
	defer tick.Stop()
	var previous os.FileInfo
	checkBackground := false
	for {
		path := p.file("sent", entry.Message.ID)
		if info, e := os.Stat(path); e == nil && (previous == nil || !os.SameFile(info, previous) || info.ModTime() != previous.ModTime()) {
			var now Entry
			if readJSON(path, &now) == nil && now.Digest == entry.Digest {
				previous = info
				entry = now
				// Return actionable states now. The owner can fix a storage
				// or relay limit while the background endpoint keeps the queue.
				if entry.State == "delivered" || entry.State == "refused" ||
					(strings.HasPrefix(entry.State, "awaiting_") && entry.State != "awaiting_receipt") {
					return entry
				}
			}
		}
		if p.isCancelled(entry.Message.ID) {
			entry.State = "cancelled"
			return entry
		}
		if checkBackground {
			if entry.State == "queued" && p.backgroundWaiting(entry.Message.To) {
				return entry
			}
			checkBackground = false
		}
		select {
		case <-ctx.Done():
			return entry
		case <-probe:
			probe = nil
			checkBackground = true
		case <-tick.C:
		}
	}
}
