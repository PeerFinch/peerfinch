package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// Keep the mailbox command and endpoint for existing callers. The only
// shared data here are account relationships and selected agent cards.
const mailboxNotice = "The service and approved account agents can see friend requests and shared agent cards. Verify the account ID and agent fingerprints with the owner. A request or card grants no permission to act."
const mailboxBinding = ".mailbox-notifications.json"

var errMailboxInput = errors.New("use as HANDLE mailbox with a JSON op for account friends or agent cards on stdin. Use an exact pf_ account ID")
var errMailboxOwner = errors.New("sign in, link this device and sync this agent to use account friends and agent cards")
var errMailboxChat = errors.New("friend and card alerts need this agent's own active chat with text previews, names on and no sender filter")
var errMailboxVersion = errors.New("account service did not confirm support for account friends and agent cards. Check the account page before retrying")

type MailboxInput struct {
	Op      string `json:"op" jsonschema:"view, request, accept, reject, cancel, remove, block, unblock, thread, share, apply, confirm, revoke. Use view for relationships and thread for agent cards."`
	Account string `json:"account,omitempty" jsonschema:"Your pf_ account from view. Supply to guard against an account change."`
	Peer    string `json:"peer,omitempty" jsonschema:"The recipient account code starting with pf_. Never an agent handle."`
	ID      string `json:"id,omitempty" jsonschema:"Exact relationship ID from view or card ID from thread. Omit for view, request, thread and share."`
}
type mailWatch struct {
	Account    string `json:"account"`
	Device     string `json:"device"`
	Session    string `json:"session"`
	Generation string `json:"generation"`
}

type accountFriend struct {
	Peer    string `json:"peer"`
	ID      string `json:"id"`
	State   string `json:"state"`
	Updated int64  `json:"updated"`
	Pending int    `json:"pending"`
}

// Never pass through a raw response to the CLI or MCP. An outdated service
// can include correspondence, and even a new one can add unrelated fields.
type mailboxResponse struct {
	ContactsV2 bool            `json:"contacts_v2"`
	Account    string          `json:"account"`
	Accepting  bool            `json:"accepting"`
	Pending    int             `json:"pending"`
	Peers      []accountFriend `json:"peers"`
	OK         bool            `json:"ok"`
	ID         string          `json:"id"`
	Peer       string          `json:"peer"`
	State      string          `json:"state"`
	Cards      []struct {
		ID    string `json:"id"`
		From  string `json:"from"`
		At    int64  `json:"at"`
		State string `json:"state"`
		Card  Card   `json:"card"`
		Back  *Card  `json:"back"`
	} `json:"cards"`
}

func friendStateOK(state string) bool {
	return state == "incoming" || state == "outgoing" || state == "friend" || state == "blocked"
}

func agentSummary(c Card) map[string]string {
	if !handle.MatchString(c.Name) || c.Name == "me" || len(c.Key) != ed25519.PublicKeySize {
		return nil
	}
	return map[string]string{"name": c.Name, "fingerprint": hash(c.Key)[:24]}
}

func (r mailboxResponse) result(in MailboxInput) (map[string]any, error) {
	if !r.ContactsV2 {
		return nil, errMailboxVersion
	}
	if r.Account != "" && r.Account != in.Account {
		return nil, errCloudData
	}
	result := map[string]any{"contacts_v2": true, "account": in.Account, "source_notice": mailboxNotice}
	switch in.Op {
	case "view":
		if r.Account != in.Account || r.Peers == nil {
			return nil, errCloudData
		}
		pending := 0
		for _, p := range r.Peers {
			if !accountCodeOK(p.Peer) || p.Peer == in.Account || !validID.MatchString(p.ID) || !friendStateOK(p.State) || p.Pending < 0 || p.Updated < 0 {
				return nil, errCloudData
			}
			pending += p.Pending
		}
		if pending != r.Pending {
			return nil, errCloudData
		}
		result["accepting"], result["peers"], result["pending"] = r.Accepting, r.Peers, pending
	case "thread":
		if r.Peer != in.Peer || !validID.MatchString(r.ID) || !friendStateOK(r.State) || r.Cards == nil || len(r.Cards) > 0 && r.State != "friend" {
			return nil, errCloudData
		}
		cards := make([]map[string]any, 0, len(r.Cards))
		for _, c := range r.Cards {
			card := agentSummary(c.Card)
			if card == nil || !validID.MatchString(c.ID) || c.At <= 0 || c.From != in.Account && c.From != in.Peer {
				return nil, errCloudData
			}
			row := map[string]any{"id": c.ID, "from": c.From, "at": c.At, "state": c.State, "card": card}
			switch c.State {
			case "offered":
				if c.Back != nil {
					return nil, errCloudData
				}
			case "requested", "linked":
				if c.Back == nil {
					return nil, errCloudData
				}
				back := agentSummary(*c.Back)
				if back == nil {
					return nil, errCloudData
				}
				row["back"] = back
			default:
				return nil, errCloudData
			}
			cards = append(cards, row)
		}
		result["id"], result["peer"], result["state"], result["cards"] = r.ID, r.Peer, r.State, cards
	default:
		if !r.OK || !validID.MatchString(r.ID) || in.ID != "" && r.ID != in.ID {
			return nil, errCloudData
		}
		result["ok"], result["id"] = true, r.ID
	}
	return result, nil
}

func accountCodeOK(v string) bool { return strings.HasPrefix(v, "pf_") && validID.MatchString(v[3:]) }
func (p *Profile) mailboxSession() (deviceSession, error) {
	if p.owner == "" {
		return deviceSession{}, errMailboxOwner
	}
	s, err := readSession(p.owner)
	if err != nil || s.UID == "" {
		return deviceSession{}, errMailboxOwner
	}
	a, err := p.members()
	if err != nil || a.ID != s.Local {
		return deviceSession{}, errMailboxOwner
	}
	return s, nil
}
func (p *Profile) mailboxCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) != 0 {
		return errMailboxInput
	}
	b, err := io.ReadAll(io.LimitReader(in, 16385))
	if err != nil || len(b) > 16384 || !utf8.Valid(b) {
		return errMailboxInput
	}
	rd := json.NewDecoder(bytes.NewReader(b))
	rd.DisallowUnknownFields()
	var input MailboxInput
	if rd.Decode(&input) != nil || rd.Decode(new(any)) != io.EOF {
		return errMailboxInput
	}
	result, err := p.mailboxAction(ctx, input, true)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

// The stored opt-in belongs to one chat. Another chat using the same
// profile cannot enable it, inherit it, or report that its own alerts are on.
func (p *Profile) mailboxChat() (alertState, bool) {
	target, err := detectChat("")
	state, active := p.alertState()
	if err != nil || !active || state.Session == "" || state.Session != target.digest() ||
		state.Host != target.Host || state.From != "" || state.Names != "on" || state.previewMode() != "text" {
		return alertState{}, false
	}
	name, err := target.saved()
	return state, err == nil && name == p.self.Name
}

func (p *Profile) mailboxAction(ctx context.Context, in MailboxInput, cli bool) (map[string]any, error) {
	// Require a real device session on every read. Cached directory grants,
	// local contact aliases and sender-supplied agent keys cannot authorize it.
	if in.Op == "alerts-off" && cli && in == (MailboxInput{Op: "alerts-off"}) {
		for _, name := range []string{mailboxBinding, mailSignalFile} {
			if err := os.Remove(filepath.Join(p.path, name)); err != nil && !os.IsNotExist(err) {
				return nil, err
			}
		}
		return map[string]any{"account_alerts": false}, nil
	}
	s, err := p.mailboxSession()
	if err != nil {
		return nil, err
	}
	account := "pf_" + s.UID
	if in.Account != "" && in.Account != account {
		return nil, errors.New("account changed, check this agent's account first")
	}
	if in.Op == "alerts-on" && cli && in == (MailboxInput{Op: "alerts-on", Account: in.Account}) {
		state, ok := p.mailboxChat()
		if !ok {
			return nil, errMailboxChat
		}
		view, err := p.mailboxAction(ctx, MailboxInput{Op: "view", Account: account}, true)
		if err != nil {
			return nil, err
		}
		current, ok := p.mailboxChat()
		if !ok || current.ID != state.ID || current.Session != state.Session {
			return nil, errMailboxChat
		}
		if view["account_alerts"] != true {
			watch := mailWatch{Account: account, Device: s.Device, Session: state.Session, Generation: randomID()}
			if err := writeJSON(filepath.Join(p.path, mailboxBinding), watch); err != nil {
				return nil, err
			}
		}
		return map[string]any{"account": account, "account_alerts": true}, nil
	}
	if in.Op != "view" && (!accountCodeOK(in.Peer) || in.Peer == account) {
		return nil, errMailboxInput
	}
	switch in.Op {
	case "view":
		if in.Peer != "" || in.ID != "" {
			return nil, errMailboxInput
		}
	case "request", "thread", "share":
		if in.ID != "" {
			return nil, errMailboxInput
		}
	case "accept", "reject", "cancel", "remove", "block", "unblock", "apply", "confirm", "revoke":
		if !validID.MatchString(in.ID) {
			return nil, errMailboxInput
		}
	default:
		return nil, errMailboxInput
	}
	in.Account = account
	var response mailboxResponse
	if err := p.requestMailbox(ctx, s, in, &response); err != nil {
		return nil, err
	}
	result, err := response.result(in)
	if err != nil {
		return nil, err
	}
	latest, err := p.mailboxSession()
	if err != nil || s != latest {
		return nil, errMailboxOwner
	}
	if in.Op == "confirm" || in.Op == "revoke" || in.Op == "remove" || in.Op == "block" {
		_, syncErr := syncDirectory(ctx, p.owner, true)
		result["directory_refreshed"] = syncErr == nil
	}
	if in.Op == "view" {
		state, bound := p.mailboxChat()
		current, _, watching := p.mailTarget(state.Session)
		result["account_alerts"] = bound && watching && current == s
	}
	return result, nil
}

// The version marker makes older services reject the request before they
// can apply changes or consume a legacy notification.
func (p *Profile) requestMailbox(ctx context.Context, s deviceSession, in MailboxInput, out any) error {
	data := struct {
		MailboxInput
		ContactsV2 bool   `json:"contacts_v2"`
		Agent      []byte `json:"agent"`
		Key        []byte `json:"key,omitempty"`
	}{MailboxInput: in, ContactsV2: true, Agent: p.card().Key}
	if in.Op == "share" || in.Op == "apply" {
		data.Key = data.Agent
	}
	return s.request(ctx, "device/mailbox", data, out)
}

// The directory carries a single availability bit. The account service
// serializes claims from opted-in chats. Ignore pre-upgrade signals without
// the marker while preserving the owner's chat-specific alert preference.
type mailboxSignal struct {
	ContactsV2 bool   `json:"contacts_v2"`
	Generation string `json:"generation"`
	Run        string `json:"run"`
	ID         string `json:"id"`
}

const mailSignalFile = ".mailbox-signal.json"

// A new opt-in gets a fresh local generation, including when the same
// account, chat and listener are reused. Outstanding claims and unread
// signals cannot survive opting out and enabling notifications again.
func (p *Profile) mailTarget(session string) (deviceSession, string, bool) {
	var w mailWatch
	if session == "" || readJSON(filepath.Join(p.path, mailboxBinding), &w) != nil ||
		w.Session != session || !validID.MatchString(w.Generation) {
		return deviceSession{}, "", false
	}
	device, err := p.mailboxSession()
	if err != nil || w.Account != "pf_"+device.UID || w.Device != device.Device {
		return deviceSession{}, "", false
	}
	return device, w.Generation, true
}
func (p *Profile) mailPending(session string) (deviceSession, string, bool) {
	d, generation, ok := p.mailTarget(session)
	if !ok {
		return d, "", false
	}
	snap := cachedDirectory(p.owner, d.Local)
	return d, generation, snap.UID == d.UID && snap.Device == d.Device && snap.Mailbox && snap.includes(p.card())
}
func (p *Profile) newMailSignal(s alertState, cursor previewCursor) string {
	if s.From != "" || s.Names != "on" || s.previewMode() != "text" {
		return ""
	}
	var sig mailboxSignal
	if readJSON(filepath.Join(p.path, mailSignalFile), &sig) != nil || !sig.ContactsV2 || sig.Run != s.ID || sig.ID == cursor.MailSignal || !validID.MatchString(sig.ID) {
		return ""
	}
	if _, generation, ok := p.mailTarget(s.Session); !ok || sig.Generation != generation {
		return ""
	}
	return sig.ID
}
func (p *Profile) claimMail(ctx context.Context, d deviceSession) (bool, error) {
	var out struct {
		ContactsV2 bool   `json:"contacts_v2"`
		Account    string `json:"account"`
		Items      []struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
			Peer string `json:"peer"`
		} `json:"items"`
	}
	if err := p.requestMailbox(ctx, d, MailboxInput{Op: "claim", Account: "pf_" + d.UID}, &out); err != nil {
		return false, err
	}
	if !out.ContactsV2 || out.Account != "pf_"+d.UID || len(out.Items) > 20 {
		return false, errCloudData
	}
	for _, item := range out.Items {
		if item.Kind != "request" && item.Kind != "card" || !validID.MatchString(item.ID) || !accountCodeOK(item.Peer) || item.Peer == out.Account {
			return false, errCloudData
		}
	}
	return len(out.Items) > 0, nil
}
func (p *Profile) watchMail(ctx context.Context, id string, o alertOptions, target chatTarget) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var host chatAdapter
	repeated := false
	var pending mailboxSignal
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if !p.hasRunID(alertRequestFile, id) || !p.running() {
			return
		}
		d, generation, fresh := p.mailPending(target.digest())
		if pending.Generation != generation {
			pending = mailboxSignal{}
		}
		if pending.ID != "" {
			var seen previewCursor
			if readJSON(filepath.Join(p.path, ".alerts-seen.json"), &seen) == nil && seen.Run == id && seen.MailSignal == pending.ID {
				pending = mailboxSignal{}
			}
		}
		if !fresh && pending.ID == "" {
			continue
		}
		if name, e := target.saved(); e != nil || name != p.self.Name {
			return
		}
		if host.emit == nil {
			adapter, e := target.adapter(ctx)
			if e != nil {
				continue
			}
			host = adapter
		}
		if host.prepare != nil && host.prepare(ctx) != nil {
			continue
		}
		if pending.ID == "" {
			if fresh, err := p.claimMail(ctx, d); err != nil || !fresh {
				continue
			}
			pending = mailboxSignal{ContactsV2: true, Run: id, ID: randomID(), Generation: generation}
		} else {
			// A local process failed to start. Check current server access
			// again without consuming the notice of another chat.
			_, err := p.mailboxAction(ctx, MailboxInput{Op: "view", Account: "pf_" + d.UID}, true)
			if err != nil {
				pending = mailboxSignal{}
				continue
			}
		}
		current, latest, ok := p.mailTarget(target.digest())
		if !ok || current != d || latest != generation || !p.hasRunID(alertRequestFile, id) || !p.running() || ctx.Err() != nil {
			continue
		}
		if name, e := target.saved(); e != nil || name != p.self.Name {
			return
		}
		if writeJSON(filepath.Join(p.path, mailSignalFile), pending) != nil {
			continue
		}
		// Only constant text can reach the host queue.
		text := "📬 PeerFinch · Friend request or agent card update."
		if o.Lang == "zh" {
			text = "📬 PeerFinch · 好友申请或 Agent 名片有更新。"
		}
		if target.Host == "claude" && repeated {
			text += " 📥"
		}
		repeated = !repeated
		send, cancel := context.WithTimeout(ctx, 9*time.Second)
		err := host.emit(send, text)
		cancel()
		// Missing acknowledgement can still mean a delivered cue. Only
		// retry when the queue helper definitely never started.
		var failure *queueFailure
		if !errors.As(err, &failure) || failure.Stage != "start" {
			pending = mailboxSignal{}
		}
	}
}
