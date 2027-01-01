package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// A check is limited to two local agents selected by their owner.
// The host reads its own approved file. PeerFinch takes a checksum, never
// a path or permission to read the workspace. The local link carries approved
// text and a version label scoped to the pairing, never the raw checksum.
var (
	errCheckPair     = errors.New("use the original local agents with their meet code or @contact")
	errCheckMany     = errors.New("more than one original check matches. Check status by question ID without resending")
	errCheckStopped  = errors.New("check interrupted before delivery could be verified. Inspect the original status. Do not resend")
	errCheckInput    = errors.New("check requires one approved question or result and the expected file checksum")
	errCheckQuestion = errors.New("no matching local question received for this pair")
	errCheckChanged  = errors.New("file contents differ. Report unverified instead of a finding")
	errCheckRepeat   = errors.New("this question already has a reply. Check the original receipt")
	errCheckCursor   = errors.New("cannot resume this page. Refresh check status without --before")
	errCheckData     = errors.New("cannot verify this local check. Do not repeat a send")
)

type checkInput struct {
	stagedAsk   bool
	requireChat bool   // Named MCP only. A meet code cannot establish chat identity.
	Text        string `json:"text,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Verdict     string `json:"verdict,omitempty"`
	Previous    string `json:"previous_question_id,omitempty"`
}

type checkPair struct {
	tag, peer, pin string
	asking         bool
	// Only a contact lookup can span multiple meetings. Each tag retains
	// its own asker, even if the two agents have since switched roles.
	roles map[string]bool
}

func (pair checkPair) original(tag string) (checkPair, bool) {
	if pair.roles == nil {
		return pair, pair.tag == tag
	}
	asking, ok := pair.roles[tag]
	return checkPair{tag: tag, peer: pair.peer, pin: pair.pin, asking: asking}, ok
}

// Keep the verdict, original question and version under the message digest
// used by owner approvals and receipts. No second database or workspace path.
type checkBinding struct {
	Pair     string `json:"pair"`
	Version  string `json:"version,omitempty"`
	Verdict  string `json:"verdict,omitempty"`
	Previous string `json:"previous_question_id,omitempty"`
}

func (b checkBinding) valid(m Message) bool {
	if !validHash.MatchString(b.Pair) || len(m.Files) != 0 || strings.HasPrefix(m.Text, groupPrefix) {
		return false
	}
	if m.ReplyTo == "" {
		return b.Verdict == "" && validHash.MatchString(b.Version) && (b.Previous == "" || validID.MatchString(b.Previous))
	}
	switch b.Verdict {
	case "pass", "block":
		return validHash.MatchString(b.Version)
	case "unverified":
		return b.Version == ""
	}
	return false
}

func (pair checkPair) label(sha string) string {
	if sha == "" {
		return ""
	}
	return hash([]byte("PeerFinch local version\n" + pair.tag + sha))
}

type checkItem struct {
	Staged   bool   `json:"staged,omitempty"`
	ID       string `json:"id"`
	Role     string `json:"role"`
	Created  int64  `json:"created"`
	Text     string `json:"text"`
	State    string `json:"state"`
	Delivery string `json:"delivery,omitempty"`
	Reply    string `json:"reply_id,omitempty"`
	Previous string `json:"previous_question_id,omitempty"`
}
type checkList struct {
	Source     string      `json:"source_notice"`
	Checks     []checkItem `json:"checks"`
	NextBefore string      `json:"next_before,omitempty"`
}

type checkWrite struct {
	Entry
	reused bool
}

type checkReceipt struct {
	SendOutput
	Reused   bool   `json:"reused,omitempty"`
	Previous string `json:"previous_question_id,omitempty"`
}

type checkResult struct {
	State    string `json:"state"`
	Text     string `json:"text,omitempty"`
	ID       string `json:"id"`
	ReplyTo  string `json:"reply_to,omitempty"`
	Source   string `json:"source_notice,omitempty"`
	Delivery string `json:"delivery,omitempty"`
	Reply    string `json:"reply_id,omitempty"`
	Previous string `json:"previous_question_id,omitempty"`
}

func (p *Profile) checkPair(code string) (checkPair, error) {
	peer := strings.TrimPrefix(code, "@")
	byContact := handle.MatchString(peer) // handles are shorter than a 32-character meeting code
	if p.owner == "" || !byContact && !validID.MatchString(code) {
		return checkPair{}, errCheckPair
	}
	// Reject accidental cross-chat use of another named agent. The OS
	// login is the underlying trust boundary, not the meeting code.
	if os.Getenv("CLAUDE_CODE_SESSION_ID") != "" || os.Getenv("CODEX_THREAD_ID") != "" {
		t, e := localChat(true)
		if e != nil {
			return checkPair{}, e
		}
		bound, e := t.identity()
		if e != nil {
			return checkPair{}, e
		}
		if bound != nil && !bound.card().Key.Equal(p.card().Key) {
			return checkPair{}, errChatConflict
		}
		if byContact && bound == nil {
			return checkPair{}, errors.New("resume the original chat or remember the owner-confirmed local identity here first")
		}
	}
	a, err := p.members()
	if err != nil {
		return checkPair{}, errCheckPair
	}
	if byContact {
		return p.localCheckContact(a, peer)
	}
	key := chatKey(code)
	m, found := a.Chats[key]
	left, okA := a.find(m.A)
	right, okB := a.find(m.B)
	if !found || !okA || !okB || m.A == m.B || p.self.Name != m.A && p.self.Name != m.B {
		return checkPair{}, errCheckPair
	}
	other := left
	if p.self.Name == m.A {
		other = right
	}
	contact, err := p.getFor(a, other.Name)
	if err != nil || contact.Policy == Blocked || !contact.Key.Equal(other.Key) {
		return checkPair{}, errCheckPair
	}
	return checkPair{tag: hash([]byte(key + hash(left.Key) + hash(right.Key))), peer: other.Name, pin: hash(other.Key), asking: p.self.Name == m.A}, nil
}

// A fresh owner-approved question may address an existing local agent by
// handle. Recover old meetings only for these two pinned local members.
// No account directory, guessed meeting, persisted code or new identity.
func (p *Profile) localCheckContact(a ownerAccount, peer string) (checkPair, error) {
	other, local := a.find(peer)
	c, err := p.getFor(a, peer)
	if !local || err != nil || c.Policy == Blocked || !c.Key.Equal(other.Key) {
		return checkPair{}, errCheckPair
	}
	me, them := hash(p.card().Key), hash(other.Key)
	direct := "PeerFinch local contact\n"
	tag := hash([]byte(direct + me + them))
	roles := map[string]bool{tag: true, hash([]byte(direct + them + me)): false}
	for key, m := range a.Chats {
		if m.A == p.self.Name && m.B == peer {
			roles[hash([]byte(key+me+them))] = true
		} else if m.A == peer && m.B == p.self.Name {
			roles[hash([]byte(key+them+me))] = false
		}
	}
	return checkPair{tag: tag, peer: peer, pin: them, asking: true, roles: roles}, nil
}

func (p *Profile) checkStatus(ctx context.Context, code, before string, wait int) (checkList, error) {
	until := time.Now().Add(time.Duration(wait) * time.Second)
	for {
		pair, err := p.checkPair(code)
		if err != nil {
			return checkList{}, err
		}
		if pair.asking && pair.roles == nil && wait != 0 {
			return checkList{}, errCheckInput
		}
		inbox := filepath.Join(p.path, "inbox")
		stamp, err := os.Stat(inbox)
		if err != nil {
			return checkList{}, errCheckData
		}
		view, pending, err := p.checkPage(ctx, pair, before)
		if err != nil {
			return checkList{}, err
		}
		if pending || !time.Now().Before(until) {
			if err := p.confirmCheck(ctx, code, pair); err != nil {
				return checkList{}, err
			}
			return view, nil
		}
		// An arriving question is an atomic rename into the local inbox. Poll
		// that directory rather than scanning old attachments for every tick.
		for i := 0; i < 8; i++ {
			select {
			case <-ctx.Done():
				return checkList{}, errors.New("check status cancelled")
			case <-time.After(min(250*time.Millisecond, time.Until(until))):
			}
			now, e := os.Stat(inbox)
			if e != nil || !now.ModTime().Equal(stamp.ModTime()) || !time.Now().Before(until) {
				break
			}
		}
	}
}

// Scanning long histories can outlast a policy or membership change.
// Recheck who can see the result before displaying any old correspondence.
func (p *Profile) confirmCheck(ctx context.Context, code string, pair checkPair) error {
	if ctx.Err() != nil {
		return errWriteCanceled
	}
	now, err := p.checkPair(code)
	if err != nil || pair.tag != now.tag || pair.pin != now.pin || pair.peer != now.peer || pair.asking != now.asking || !maps.Equal(pair.roles, now.roles) {
		return errCheckPair
	}
	return nil
}

func (p *Profile) queueCheck(ctx context.Context, pair checkPair, in checkInput, parent string) (checkWrite, error) {
	// Retain the existing offline queue when only the recipient is stopped.
	// A readiness lookup never substitutes for the checks at the actual send.
	receivers, err := p.checkReceivers(pair)
	if err != nil {
		return checkWrite{}, err
	}
	if _, err := receivers.availability(); err != nil && err != errCheckPeerOff {
		return checkWrite{}, err
	}
	if ctx.Err() != nil {
		return checkWrite{}, errWriteCanceled
	}
	binding := &checkBinding{Pair: pair.tag, Version: pair.label(in.SHA256), Verdict: in.Verdict, Previous: in.Previous}
	entry, err := p.queueMessageMode(pair.peer, pair.pin, in.Text, parent, func(string) ([]Attachment, error) {
		if ctx.Err() != nil {
			return nil, errWriteCanceled
		}
		return nil, nil
	}, 0, messageMode{check: binding, stagedCheck: in.stagedAsk && parent == ""})
	return checkWrite{Entry: entry}, err
}

func (p *Profile) writeCheck(ctx context.Context, code, op, id string, in checkInput) (checkWrite, error) {
	// Use the same owner-before-outbox lock order as local reviews. Release
	// both before waiting for delivery. CLI checks keep their original rules.
	if in.requireChat {
		lock, err := ownerLock(ctx, p.owner)
		if err != nil {
			return checkWrite{}, err
		}
		defer lock.Close()
	}
	unlock, err := waitWriteLock(ctx, p.tryLockOutbox)
	if err != nil {
		return checkWrite{}, err
	}
	defer unlock()
	if in.requireChat {
		if err := p.followIdentity(); err != nil {
			return checkWrite{}, err
		}
	}
	pair, err := p.checkPair(code)
	if err != nil {
		return checkWrite{}, err
	}
	if pair.roles == nil && (op == "ask") != pair.asking {
		return checkWrite{}, errCheckPair
	}
	return p.prepareCheck(ctx, code, pair, op, id, in)
}

func (p *Profile) checkAction(ctx context.Context, code, op, id string, in checkInput) (any, error) {
	write := op == "ask" || op == "reply"
	if write {
		if len(in.Text) > MaxText || strings.TrimSpace(in.Text) == "" || strings.HasPrefix(in.Text, groupPrefix) ||
			validID.MatchString(code) && strings.Contains(strings.ToLower(in.Text), code) || in.SHA256 != "" && strings.Contains(strings.ToLower(in.Text), in.SHA256) {
			return nil, errCheckInput
		}
		sent, err := p.writeCheck(ctx, code, op, id, in)
		if err != nil {
			return nil, err
		}

		e := sent.Entry
		if e.State == "queued" {
			wait, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
			defer cancel()
			e = p.settle(wait, e)
		}
		e.State = p.deliveryState(e)
		previous := ""
		if e.Message.Check != nil {
			previous = e.Message.Check.Previous
		}
		return checkReceipt{SendOutput: p.sendOutput(e), Reused: sent.reused, Previous: previous}, nil
	}
	if (op != "match" && op != "result") || !validID.MatchString(id) || !validHash.MatchString(in.SHA256) || in.Text != "" || in.Verdict != "" {
		return nil, errCheckInput
	}
	pair, err := p.checkPair(code)
	if err != nil {
		return nil, err
	}
	if pair.roles == nil && pair.asking != (op == "result") {
		return nil, errCheckPair
	}
	questions, answers, err := p.readChecks(ctx, pair, op, id)
	if err != nil {
		return nil, err
	}
	for _, q := range questions {
		if q.Message.ID != id {
			continue
		}
		original, ok := pair.original(q.Message.Check.Pair)
		if !ok || original.asking != (op == "result") {
			return nil, errCheckPair
		}
		if err := p.confirmCheck(ctx, code, pair); err != nil {
			return nil, err
		}
		if q.Message.Check.Version != original.label(in.SHA256) {
			changed := checkResult{State: "changed", ID: id, Previous: q.Message.Check.Previous}
			if original.asking {
				changed.Delivery = p.deliveryState(q)
				changed.Reply = answers[id].Message.ID
			}
			return changed, nil
		}
		if op == "match" {
			return checkResult{State: "match", ID: id}, nil
		}
		r, ok := answers[id]
		if !ok {
			result := checkResult{State: "waiting", ID: id, Delivery: p.deliveryState(q)}
			if result.Delivery == "interrupted" {
				result.State = "interrupted"
			}
			return result, nil
		}
		return checkResult{State: r.Message.Check.Verdict, Text: r.Message.Text, ID: r.Message.ID, ReplyTo: id, Source: Notice, Previous: q.Message.Check.Previous}, nil
	}
	return nil, errCheckQuestion
}

func (p *Profile) prepareCheck(ctx context.Context, code string, pair checkPair, op, id string, in checkInput) (checkWrite, error) {
	if op == "ask" {
		if id != "" || in.Verdict != "" || !validHash.MatchString(in.SHA256) || in.Previous != "" && !validID.MatchString(in.Previous) {
			return checkWrite{}, errCheckInput
		}
	} else if !validID.MatchString(id) || in.Previous != "" || !((in.Verdict == "pass" || in.Verdict == "block") && validHash.MatchString(in.SHA256) || in.Verdict == "unverified" && in.SHA256 == "") {
		return checkWrite{}, errCheckInput
	}
	questions, answers, err := p.readChecks(ctx, pair, op, id)
	if err != nil {
		return checkWrite{}, err
	}
	if err := p.confirmCheck(ctx, code, pair); err != nil {
		return checkWrite{}, err
	}
	var retry *Entry
	for i, q := range questions {
		if op == "ask" {
			original, ok := pair.original(q.Message.Check.Pair)
			if ok && original.asking && q.Message.Text == in.Text && q.Message.Check.Version == original.label(in.SHA256) && q.Message.Check.Previous == in.Previous {
				if retry != nil {
					return checkWrite{}, errCheckMany
				}
				retry = &questions[i]
			}
			continue
		}
		if q.Message.ID != id {
			continue
		}
		original, ok := pair.original(q.Message.Check.Pair)
		if !ok || original.asking {
			return checkWrite{}, errCheckPair
		}
		if in.Verdict != "unverified" && q.Message.Check.Version != original.label(in.SHA256) {
			return checkWrite{}, errCheckChanged
		}
		if prev, ok := answers[id]; ok {
			if prev.Message.Check.Verdict == in.Verdict && prev.Message.Text == in.Text {
				return p.reuseCheck(prev)
			}
			return checkWrite{}, errCheckRepeat
		}
		return p.queueCheck(ctx, original, in, id)
	}
	if op == "ask" {
		if in.Previous != "" {
			// A recheck must point to an explicit, completed block from this
			// pair. It is a new question and may only be linked by ID, never
			// by wording or the most recent record.
			oldQuestions, oldAnswers, oldErr := p.readChecks(ctx, pair, "result", in.Previous)
			if oldErr != nil || len(oldQuestions) != 1 {
				return checkWrite{}, errCheckQuestion
			}
			old := oldQuestions[0]
			// A handle can resume a question originally asked by meet code.
			// Compare the selected bytes in that question's original scope.
			original, known := pair.original(old.Message.Check.Pair)
			previous, ok := oldAnswers[in.Previous]
			if !known || !original.asking || !ok || old.Message.Check.Verdict != "" ||
				previous.Message.Check.Verdict != "block" || old.Message.Check.Version == original.label(in.SHA256) {
				return checkWrite{}, errCheckInput
			}
		}
		if retry != nil {
			return p.reuseCheck(*retry)
		}
		return p.queueCheck(ctx, pair, in, "")
	}
	return checkWrite{}, errCheckQuestion
}

func (p *Profile) checkCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) < 2 {
		return errCheckInput
	}
	code, op := args[0], args[1]
	if op == "staged" {
		return p.stagedCommand(ctx, args, in, out)
	}
	if op == "ready" {
		if len(args) != 2 {
			return errCheckReadyUsage
		}
		v, err := p.checkReady(ctx, code)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(v)
	}
	if op == "status" {
		wait, before := 0, ""
		if len(args) == 4 && args[2] == "--wait" {
			n, err := strconv.Atoi(args[3])
			if err != nil || n < 1 || n > 300 {
				return errCheckInput
			}
			wait = n
		} else if len(args) == 4 && args[2] == "--before" && args[3] != "" {
			before = args[3]
		} else if len(args) != 2 {
			return errCheckInput
		}
		list, err := p.checkStatus(ctx, code, before, wait)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(list)
	}
	var id string
	if len(args) == 3 && op != "ask" && validID.MatchString(args[2]) {
		id = args[2]
	} else if len(args) != 2 || op != "ask" {
		return errCheckInput
	}
	var body checkInput
	data, err := io.ReadAll(io.LimitReader(in, MaxText*6+4097))
	if err != nil || !utf8.Valid(data) || len(data) > MaxText*6+4096 {
		return errCheckInput
	}
	reader := json.NewDecoder(bytes.NewReader(data))
	reader.DisallowUnknownFields()
	if reader.Decode(&body) != nil || reader.Decode(new(any)) != io.EOF {
		return errCheckInput
	}
	v, err := p.checkAction(ctx, code, op, id, body)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(v)
}
