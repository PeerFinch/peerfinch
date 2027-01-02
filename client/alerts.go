package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const (
	alertRequestFile = ".alerts-enabled.json"
	alertStateFile   = ".alerts-status.json"
	alertLockFile    = ".alerts.lock"
	alertPoll        = 400 * time.Millisecond
	alertGap         = 5 * time.Second
	alertCoalesce    = 30 * time.Second
	alertBacklog     = 100
)

var errAlertUsage = errors.New("use as HANDLE alerts on|stream|next [--from PEER] [--lang en|zh] [--names on|off] [--preview text|off], alerts refresh [--names on|off] [--preview text|off], alerts read [--saved], alerts files FILE_REF, alerts status, alerts resume or alerts off")
var errAlreadyAlerting = errors.New("another alert binding is already active. Check alerts status and ask the owner before changing it")
var errNoReceiver = errors.New("this agent is offline. Start its connector before enabling alerts")
var errAlertsStopped = errors.New("alert listener unavailable. Check alerts status and use the normal inbox")

// Alert targets are independent of mailbox transport and MCP. They can
// observe an existing v0.3.0 receiver without restarting, replacing or
// disclosing any of its identity material to the host.
type alertOptions struct {
	ExpectedRun string        `json:",omitempty"`
	Upgrade     string        `json:",omitempty"`
	Resume      string        `json:",omitempty"`
	Handoff     *alertHandoff `json:",omitempty"`
	Mode        string
	From        string
	Pin         string
	Lang        string
	Host        string
	Event       bool
	Notice      bool
	Names       string
	Preview     string
	Parent      bool
}

func (p *Profile) parseAlerts(a []string) (alertOptions, error) {
	var opts alertOptions
	if len(a) < 1 || len(a)%2 != 1 {
		return opts, errAlertUsage
	}
	opts.Mode = a[0]
	if opts.Mode != "on" && opts.Mode != "stream" && opts.Mode != "next" {
		return opts, errAlertUsage
	}
	for i := 1; i < len(a); i += 2 {
		val := a[i+1]
		switch {
		case a[i] == "--from" && opts.From == "":
			peer, pin, err := p.resolveTarget(val)
			if err != nil {
				return opts, err
			}
			opts.From = peer
			c, e := p.get(opts.From)
			if e != nil || c.Policy == Blocked || pin != "" && hash(c.Key) != pin {
				return opts, errBlocked
			}
			opts.Pin = hash(c.Key)
		case a[i] == "--lang" && opts.Lang == "" && (val == "en" || val == "zh"):
			opts.Lang = val
		case a[i] == "--host" && opts.Mode == "on" && opts.Host == "" && (val == "codex" || val == "claude"):
			opts.Host = val
		case a[i] == "--format" && opts.Mode == "stream" && !opts.Event && !opts.Notice && (val == "event" || val == "notice"):
			opts.Event = val == "event"
			opts.Notice = val == "notice"
		case a[i] == "--names" && opts.Names == "" && (val == "on" || val == "off"):
			opts.Names = val
		case a[i] == "--preview" && opts.Preview == "" && (val == "off" || val == "text"):
			opts.Preview = val
		case a[i] == "--lifetime" && opts.Mode == "stream" && val == "stdin" && !opts.Parent:
			opts.Parent = true
		default:
			return opts, errAlertUsage
		}
	}
	if opts.Lang == "" {
		opts.Lang = "en"
	}
	if opts.Names == "" {
		opts.Names = "on"
	}
	if opts.Preview == "" {
		opts.Preview = "off"
	}
	if opts.Preview == "text" && (opts.Event || opts.Notice) {
		return opts, errAlertUsage
	}
	if opts.Event {
		opts.Names = "off"
	}
	return opts, nil
}

type alertState struct {
	ManagedRun       string        `json:"managed_run,omitempty"`
	Scanned          string        `json:"scanned,omitempty"`
	Deferred         []string      `json:"deferred,omitempty"`
	GroupTasks       bool          `json:"group_tasks,omitempty"`
	Dispatch         bool          `json:"dispatch,omitempty"`
	Preview          string        `json:"preview,omitempty"`
	Paged            bool          `json:"paged,omitempty"`
	Recent           []string      `json:"recent,omitempty"`
	Arrivals         int64         `json:"arrival_count,omitempty"`
	Version          string        `json:"listener_version,omitempty"`
	Names            string        `json:"names,omitempty"`
	ID               string        `json:"run"`
	Host             string        `json:"host"`
	Session          string        `json:"session_hash,omitempty"`
	From             string        `json:"from,omitempty"`
	Pin              string        `json:"pin,omitempty"`
	Lang             string        `json:"lang"`
	Started          int64         `json:"started"`
	Result           string        `json:"last_result"`
	Attempts         int           `json:"attempts"`
	Notices          int           `json:"notices"`
	LastAttempt      int64         `json:"last_attempt,omitempty"`
	RateLimitedUntil int64         `json:"rate_limited_until,omitempty"`
	LastFailure      *queueFailure `json:"last_failure,omitempty"`
	LastSuccess      int64         `json:"last_success,omitempty"`
	RetryAt          int64         `json:"retry_at,omitempty"`
}

func (p *Profile) alertRunning() bool {
	active, _ := p.lockHeld(alertLockFile)
	return active
}

func (p *Profile) alertState() (alertState, bool) {
	var s alertState
	if readJSON(filepath.Join(p.path, alertStateFile), &s) != nil || !validID.MatchString(s.ID) {
		return alertState{}, false
	}
	return s, p.hasRunID(alertRequestFile, s.ID) && p.alertRunning() && p.running() &&
		(s.ManagedRun == "" || p.liveManagedRun(s.ManagedRun))
}

func (p *Profile) printAlerts(out io.Writer) error {
	return p.printAlertStatus(out, "")
}

func (p *Profile) printAlertStatus(out io.Writer, confirmed string) error {
	s, active := p.alertState()
	data := map[string]any{"active": active, "self": p.self.Name}
	if s.ID != "" {
		if s.Version != "" {
			data["listener_version"] = s.Version
			data["group_tasks"] = s.GroupTasks
			data["dispatch"] = s.Dispatch
		}
		data["show_aliases"] = s.Names == "on"
		data["preview"] = s.previewMode()
		data["host"] = s.Host
		if s.Session != "" || s.Host == "codex" || s.Host == "claude" {
			here, status := p.alertChatStatus(s, active)
			data["this_chat"] = active && here
			if !here {
				// A profile name alone cannot authorize access to another
				// conversation's sender filter, queue failures or activity.
				return json.NewEncoder(out).Encode(data)
			}
			if active {
				if warning := p.liveResumeWarning(s, confirmed); warning != "" {
					data["alerts_resume_warning"] = warning
				}
			} else {
				if previous := p.previousListener(s); previous != "" {
					data["running_older_listener"] = previous
				} else if state := p.resumeStatus(s); state != "" {
					data["alerts_resume"] = state
				}
			}
			if status != "" {
				data["preview_status"] = status
				if status == "pending" {
					data["next_action"] = "peerfinch alerts read"
				}
			}
		}
		data["last_result"] = s.Result
		data["notices"] = s.Notices
		data["attempts"] = s.Attempts
		data["language"] = s.Lang
		if s.From != "" {
			data["from"] = s.From
		}
		if s.LastAttempt != 0 {
			data["last_attempt"] = s.LastAttempt
		}
		if s.LastFailure != nil {
			data["last_failure"] = s.LastFailure
		}
		if s.LastSuccess != 0 {
			data["last_success"] = s.LastSuccess
		}
		if active && s.RetryAt != 0 {
			data["retry_at"] = s.RetryAt
		}
		// Older running clients may still be waiting for their hourly budget.
		if active && s.RateLimitedUntil > time.Now().UnixMilli() {
			data["rate_limited_until"] = s.RateLimitedUntil
		}
	}
	return json.NewEncoder(out).Encode(data)
}

func (p *Profile) stopAlerts(ctx context.Context) error {
	if e := os.Remove(filepath.Join(p.path, alertRequestFile)); e != nil && !os.IsNotExist(e) {
		return e
	}
	wait, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	for p.alertRunning() {
		select {
		case <-wait.Done():
			return errAlertsStopped
		case <-time.After(70 * time.Millisecond):
		}
	}
	return nil
}

// A pre-preview listener was authorized for notices only.
func (s alertState) previewMode() string {
	if s.Preview == "text" {
		return "text"
	}
	return "off"
}

func (s alertState) restartArgs() []string {
	args := []string{"on", "--lang", s.Lang, "--host", s.Host, "--preview", s.previewMode()}
	if s.From != "" {
		args = append(args, "--from", "@"+s.From)
	}
	if s.Names != "" {
		args = append(args, "--names", s.Names)
	}
	return args
}

func (p *Profile) alertCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 1 && args[0] == "status" {
		return p.printAlerts(out)
	}
	if len(args) == 1 && args[0] == "read" {
		release, err := p.lockPreview(ctx, os.O_RDWR|os.O_CREATE)
		if err != nil {
			return err
		}
		defer release()
		return p.readAlerts(out)
	}
	if len(args) == 2 && args[0] == "files" {
		// A committed preview already has a control lock file. Do not
		// create one or change any saved state for a metadata lookup.
		release, err := p.lockPreview(ctx, os.O_RDWR)
		if err != nil {
			return errAlertFiles
		}
		defer release()
		return p.alertFiles(ctx, args[1], out)
	}
	control, e := p.profileLock(".alerts-control.lock")
	if e != nil {
		return e
	}
	release := sync.OnceFunc(func() { _ = control.Close() })
	defer release()
	if len(args) == 1 && args[0] == "resume" {
		return p.resumeAlerts(ctx, out)
	}
	if len(args) == 2 && args[0] == "read" && args[1] == "--saved" {
		return p.readSavedAlerts(ctx, out)
	}
	if len(args) == 1 && args[0] == "off" {
		if e = p.stopAlerts(ctx); e != nil {
			return e
		}
		return p.printAlerts(out)
	}
	refresh := len(args) > 0 && args[0] == "refresh"
	if refresh {
		s, active := p.alertState()
		if !active || s.Session == "" || s.Host != "claude" && s.Host != "codex" {
			return errors.New("refresh needs an active in-chat listener")
		}
		target, ok := p.listenerTarget(s)
		if !ok {
			return errAlreadyAlerting
		}
		if len(args) == 1 && s.Host == "codex" && s.Version == version && s.Preview == "text" && s.Result == "queue_unconfirmed" {
			return p.recheckAlerts(ctx, s, target, out)
		}
		if len(args)%2 == 0 {
			return errAlertUsage
		}
		var namesSet, previewSet bool
		for i := 1; i < len(args); i += 2 {
			v := args[i+1]
			switch {
			case args[i] == "--names" && !namesSet && (v == "on" || v == "off"):
				s.Names, namesSet = v, true
			case args[i] == "--preview" && !previewSet && (v == "off" || v == "text"):
				s.Preview, previewSet = v, true
			default:
				return errAlertUsage
			}
		}
		args = s.restartArgs()
	}
	opt, e := p.parseAlerts(args)
	if e != nil {
		return e
	}
	if !p.running() {
		return errNoReceiver
	}
	// A host probe can take seconds. A successful stop during that time
	// must cancel this request even if another receiver is already online.
	if run := p.resumeReceiver(); p.liveManagedRun(run) {
		opt.ExpectedRun = run
	}
	if _, err := p.wakeBinding(); !os.IsNotExist(err) {
		return errors.New("check this agent's existing wake setting first. Do not run two notification methods")
	}
	var target chatTarget
	if opt.Mode == "on" {
		target, e = detectChat("")
		if e != nil || opt.Host != "" && opt.Host != target.Host {
			return errNoChat
		}
		if other, err := target.identity(); err != nil {
			return err
		} else if other != nil && !other.card().Key.Equal(p.card().Key) {
			return errChatConflict
		}
	}
	if p.alertRunning() {
		s, active := p.alertState()
		if active && opt.Mode == "on" && s.Host == target.Host && s.Session == target.digest() && opt.From == s.From && opt.Pin == s.Pin && opt.Lang == s.Lang {
			if !refresh || (s.Version == version && s.Names == opt.Names && s.previewMode() == opt.Preview) {
				if s.Names != "" && s.Names != opt.Names {
					return errors.New("use alerts refresh --names on|off in the bound chat to change name visibility")
				}
				if s.previewMode() != opt.Preview {
					return errors.New("use alerts refresh --preview text|off in the bound chat to change message previews")
				}
				return p.printAlertStatus(out, s.ID)
			}
			// Upgrade only this foreground session's own listener. Validate
			// the host before touching the previous process or its baseline.
			if _, err := target.adapter(ctx); err != nil {
				return err
			}
			if err := p.prepareAlertHandoff(s, &opt); err != nil {
				return err
			}
			if err := p.stopAlerts(ctx); err != nil {
				return err
			}
		} else {
			return errAlreadyAlerting
		}
	} else if refresh {
		return errAlertsStopped
	}
	id := randomID()
	if e = writeJSON(filepath.Join(p.path, alertRequestFile), id); e != nil {
		return e
	}
	if opt.Mode != "on" {
		if opt.Parent {
			// An extension holds stdin open. It may disappear without running a
			// dispose hook. A closed pipe must not leave a detached observer.
			child, cancel := context.WithCancel(ctx)
			defer cancel()
			go func() {
				var b [1]byte
				_, _ = in.Read(b[:])
				cancel()
			}()
			ctx = child
		}
		return p.observe(ctx, id, opt, chatTarget{}, alertStream(out), release)
	}
	if e = p.spawnAlerts(ctx, id, opt, target); e != nil {
		_ = os.Remove(filepath.Join(p.path, alertRequestFile))
		return e
	}
	return p.printAlertStatus(out, id)
}

type alertStartup struct {
	Options alertOptions
	Target  chatTarget
}

// The private child pipe carries one byte. Closing it on a failed startup
// cannot signal success, even while the OS is releasing the listener lock.
type alertStartupAck chan struct{}

func (a alertStartupAck) Write(b []byte) (int, error) {
	if len(b) != 1 || b[0] != 1 {
		return 0, errAlertsStopped
	}
	select {
	case a <- struct{}{}:
		return 1, nil
	default:
		return 0, errAlertsStopped
	}
}

func (p *Profile) spawnAlerts(ctx context.Context, id string, opt alertOptions, t chatTarget) error {
	self, e := os.Executable()
	if e != nil {
		return e
	}
	data, e := json.Marshal(alertStartup{opt, t})
	if e != nil {
		return errNoHost
	}
	defer clear(data)
	child := exec.Command(self, "run-alerts", p.self.Name, id)
	child.Dir = p.path
	child.Env = alertEnv(t.Host)
	// A visible status can precede the recovery record's final Sync.
	// Require a positive acknowledgment from this child after the attempt.
	settled := make(alertStartupAck, 1)
	child.Stdout = settled
	pipe, e := child.StdinPipe()
	if e != nil {
		return e
	}
	detach(child)
	if e = child.Start(); e != nil {
		_ = pipe.Close()
		return e
	}
	done := make(chan struct{})
	go func() { _ = child.Wait(); close(done) }()
	_, e = pipe.Write(data)
	if e == nil {
		e = opt.Handoff.writeIDs(pipe)
	}
	_ = pipe.Close()
	if e != nil {
		return errAlertsStopped
	}
	return p.waitAlertStartup(ctx, id, opt, t, settled, done)
}

func (p *Profile) waitAlertStartup(ctx context.Context, id string, opt alertOptions, t chatTarget, settled, done <-chan struct{}) error {
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var retry <-chan time.Time
	for {
		select {
		case <-done:
			if opt.ExpectedRun != "" && !p.liveManagedRun(opt.ExpectedRun) {
				return errAlertsStopped
			}
			if opt.Resume != "" {
				return errors.New("could not restore the interrupted listener. Check the original chat, contact permissions, receiver and host availability. Do not broaden the saved settings")
			}
			if t.Host == "codex" {
				return errQueue
			}
			return errNoHost
		case <-wait.Done():
			return errAlertsStopped
		case <-settled:
			settled = nil
		case <-retry:
		}
		// Stop or restart can race the acknowledgment. Keep checking
		// the same run if a transient read cannot confirm it yet.
		if s, active := p.alertState(); active && s.ID == id && wait.Err() == nil {
			return nil
		}
		retry = time.After(55 * time.Millisecond)
	}
}

func backgroundAlerts(ctx context.Context, name, id string, in io.Reader) error {
	p, e := namedProfile(name)
	if e != nil || !p.hasRunID(alertRequestFile, id) {
		return errAlertsStopped
	}
	var r alertStartup
	dec := json.NewDecoder(io.LimitReader(in, 16384))
	if dec.Decode(&r) != nil || r.Options.Mode != "on" {
		return errAlertUsage
	}
	if h := r.Options.Handoff; h != nil {
		if err := h.readIDs(io.MultiReader(dec.Buffered(), in)); err != nil {
			return err
		}
	}
	adapter, e := r.Target.adapter(ctx)
	if e != nil {
		return e
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	return p.observe(ctx, id, r.Options, r.Target, adapter, func() {
		if _, err := os.Stdout.Write([]byte{1}); err != nil {
			cancel()
		}
		_ = os.Stdout.Close()
	})
}

// Index saved IDs only. A sender-controlled timestamp, an outgoing receipt,
// a restart or an old file touched after startup cannot generate an alert.
type arrivalIndex struct {
	// A failed account snapshot cannot validate or discard this scan.
	// Retain only the current batch of IDs, never their content.
	unverified []string
	scanned    string
	dir        string
	seen       map[string]bool
	stamp      time.Time
	sweep      time.Time
	waiting    []string
	recheck    time.Time
}

func (a *arrivalIndex) scan(now time.Time) ([]string, error) {
	if len(a.unverified) > 0 {
		return a.unverified, nil
	}
	stat, e := os.Stat(a.dir)
	if e != nil || !stat.IsDir() {
		return nil, errAlertsStopped
	}
	if stat.ModTime() == a.stamp && now.Before(a.sweep) {
		return nil, nil
	}
	a.stamp = stat.ModTime()
	a.sweep = now.Add(5 * time.Second)
	rows, digest, e := inboxIDs(a.dir)
	if e != nil {
		return nil, e
	}
	a.scanned = digest
	var newIDs []string
	first := a.seen == nil
	if first {
		a.seen = make(map[string]bool, len(rows))
	}
	for _, id := range rows {
		if a.seen[id] {
			continue
		}
		a.seen[id] = true
		if !first {
			newIDs = append(newIDs, id)
		}
	}
	return newIDs, nil
}

type arrival struct {
	received int64
	peer     Contact
	files    int
}

func (p *Profile) inspectArrival(o alertOptions, id string) (arrival, bool) {
	account, err := p.members()
	if err != nil {
		return arrival{}, false
	}
	return p.checkArrival(account, o, id)
}

// Decode only routing metadata and the presence of files. Never use a name
// from message data, an attachment or the sender's claim about its identity.
func (p *Profile) checkArrival(account ownerAccount, o alertOptions, id string) (arrival, bool) {
	if !validID.MatchString(id) {
		return arrival{}, false
	}
	var e struct {
		Received   int64  `json:"received_at"`
		Historical bool   `json:"task_history"`
		Pin        string `json:"peer_key_sha256"`
		State      string `json:"state"`
		Message    struct {
			ID, From, To string
			Files        []struct{} `json:"files"`
		} `json:"message"`
	}
	path := p.file("inbox", id)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || readJSON(path, &e) != nil || e.Historical || e.State != "received" || e.Message.ID != id || e.Message.To != p.self.Name || !handle.MatchString(e.Message.From) {
		return arrival{}, false
	}
	c, ok := p.alertContact(account, o, e.Message.From, e.Pin)
	return arrival{received: e.Received, peer: c, files: len(e.Message.Files)}, ok
}

func (p *Profile) alertContact(account ownerAccount, o alertOptions, from, pin string) (Contact, bool) {
	if from == p.self.Name || o.From != "" && (from != o.From || pin != o.Pin) {
		return Contact{}, false
	}
	c, err := p.getFor(account, from)
	return c, err == nil && c.Policy != Blocked && hash(c.Key) == pin
}

// A notice can be rendered as a user turn. Use private notes first, then
// names of the owner's own agents. A friend's self-chosen name belongs in
// the inbox only, even when signed and stored in the account address book.
func (p *Profile) alertNames(account ownerAccount, peer Contact) LocalNames {
	book, err := p.readAliases()
	if err != nil {
		return LocalNames{}
	}
	local := book.lookup(peer.Name, hash(peer.Key))
	if local.AgentAlias != "" {
		return local
	}
	own := account.has(peer.Card)
	if d := account.directory; !own && d != nil {
		// A pre-existing private pin retains its policy. It can still be
		// the exact same device the owner approved on another computer.
		m, _ := d.card(peer.Card)
		own = m.Enabled && !slices.Contains(d.Conflicts, peer.Name) &&
			slices.ContainsFunc(d.Scoped, func(c Card) bool {
				return c.Name == peer.Name && c.Key.Equal(peer.Key)
			})
	}
	if !own {
		return local
	}
	name := p.labelsFor(account, peer, PeerNames{}).SharedAlias
	return (aliasRecord{Friend: local.FriendAlias, Agent: name}).labels()
}

// Recheck policy and choose the label from the same membership snapshot.
// Never attribute one sender's file to another contact in a mixed batch.
func (p *Profile) noticeFor(o alertOptions, ids []string) (string, bool) {
	account, err := p.members()
	if err != nil {
		return "", false
	}
	return p.noticeForAccount(account, o, ids)
}

func (p *Profile) noticeForAccount(account ownerAccount, o alertOptions, ids []string) (string, bool) {
	var first arrival
	var mixed bool
	var messages, files int
	for _, id := range ids {
		a, ok := p.checkArrival(account, o, id)
		if !ok {
			continue
		}
		if first.peer.Name == "" {
			first = a
		} else if a.peer.Name != first.peer.Name || !a.peer.Key.Equal(first.peer.Key) {
			mixed = true
		}
		messages++
		files += a.files
	}
	if first.peer.Name == "" {
		return "", false
	}
	kind := "message"
	file := files > 0
	if file {
		kind = "file"
	}
	if o.Event {
		return kind, true
	}
	var label LocalNames
	if !mixed && o.Names == "on" {
		label = p.alertNames(account, first.peer)
	}
	if o.Notice {
		event := struct {
			Kind   string `json:"kind"`
			Friend string `json:"friend_alias,omitempty"`
			Agent  string `json:"agent_alias,omitempty"`
		}{kind, label.FriendAlias, label.AgentAlias}
		body, _ := json.Marshal(event)
		return string(body), true
	}
	if o.Mode == "on" && o.Preview == "text" && o.Names == "on" && len(ids) == 1 {
		if cue := p.groupNotice(account, ids[0], first, label, o.Lang); cue != "" {
			return cue, true
		}
	}
	return label.batchNotice(o.Lang, file, files > 1 || !file && messages > 1), true
}

func (p *Profile) observe(ctx context.Context, id string, o alertOptions, target chatTarget, adapter chatAdapter, release func()) error {
	lk, e := p.profileLock(alertLockFile)
	if e != nil {
		return e
	}
	defer lk.Close()
	if ctx.Err() != nil || !p.hasRunID(alertRequestFile, id) || !p.running() {
		return errNoReceiver
	}
	s := alertState{GroupTasks: true, Dispatch: true, ID: id, Host: o.Mode, Version: version, Names: o.Names, Preview: o.Preview, From: o.From, Pin: o.Pin, Lang: o.Lang, Started: time.Now().UnixMilli(), Result: "ready"}
	var receiver string
	// Foreground stream/next observers must also stop at a managed
	// receiver boundary. Only an in-chat binding can be resumed.
	if run := p.resumeReceiver(); p.liveManagedRun(run) {
		receiver, s.ManagedRun = run, run
	}
	if o.ExpectedRun != "" && o.ExpectedRun != receiver {
		return errAlertsStopped
	}
	if o.Mode == "on" {
		s.Host, s.Session = target.Host, target.digest()
		lock, e := ownerLock(ctx, p.owner)
		if e != nil {
			return e
		}
		if o.Upgrade != "" {
			s.LastFailure, e = p.verifyAlertUpgrade(o, target)
		} else if o.Resume != "" {
			e = p.verifyResume(id, o, target)
		} else {
			e = target.remember(p)
		}
		lock.Close()
		if e != nil {
			return e
		}
	}
	save := func() error { return publishJSON(filepath.Join(p.path, alertStateFile), s, replaceAlertCheckpoint) }
	index := arrivalIndex{dir: filepath.Join(p.path, "inbox")}
	if o.Handoff != nil {
		if e = p.resumeArrivals(&index, o, target, &s); e != nil {
			return e
		}
	} else if _, e = index.scan(time.Now()); e != nil {
		return e
	}
	if o.Preview == "text" && o.Mode == "on" {
		s.Scanned = index.scanned
		s.Deferred = slices.Clone(index.waiting)
	}
	if e = save(); e != nil {
		return e
	}
	if receiver != "" {
		if o.Mode == "on" {
			p.saveResumeScope(s, receiver)
		}
		// An explicit stop followed by a fast restart can fit between polls.
		// The previous observer must never attach itself to the new receiver.
		alive := adapter.alive
		adapter.alive = func() bool { return p.liveManagedRun(receiver) && (alive == nil || alive()) }
	}
	// Serialize startup until the baseline and run ID are both committed.
	if release != nil {
		release()
	}
	if o.Preview == "text" && o.Mode == "on" {
		if o.From == "" && o.Names == "on" {
			monitor, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() { defer close(done); p.watchMail(monitor, id, o, target) }()
			defer func() { cancel(); <-done }()
		}
		defer func() {
			s.Recent = nil
			_ = save()
		}()
	}
	return p.observeArrivals(ctx, id, o, target, adapter, &s, &index, save)
}

func (p *Profile) observeArrivals(ctx context.Context, id string, o alertOptions, target chatTarget, adapter chatAdapter, s *alertState, index *arrivalIndex, save func() error) error {
	tick := time.NewTicker(alertPoll)
	defer tick.Stop()
	var pending []string
	var lastClaudeCue string
	chatPreview := o.Mode == "on" && o.Preview == "text"
	if chatPreview {
		// This run owns the alert lock. A crash may have left ID-only pages
		// from a different binding, which must never be replayed.
		dir := p.previewDir()
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		defer os.RemoveAll(dir)
	}
	var notified int64
	var earliest, joinUntil, replyUntil time.Time
	var backoff time.Duration
	// Only the bound reader advances the cursor. A single read can cover
	// multiple arrivals, including a batch waiting for a retry or the next
	// host slot. Never enqueue another cue for that consumed prefix.
	trimRead := func() int64 {
		if !chatPreview {
			return 0
		}
		var c previewCursor
		if readJSON(filepath.Join(p.path, ".alerts-seen.json"), &c) != nil ||
			c.Run != s.ID || c.Through < 0 || c.Through > s.Arrivals {
			return 0
		}
		if n := c.Through - (s.Arrivals - int64(len(pending))); n > 0 {
			pending = pending[n:]
		}
		return c.Through
	}
	clearRetry := func() error {
		backoff = 0
		if s.RetryAt == 0 {
			return nil
		}
		s.Result, s.RetryAt = "ready", 0
		return save()
	}
	deferQueue := func(err error) error {
		var failure *queueFailure
		if !errors.As(err, &failure) {
			failure = queueError("probe", err)
		}
		backoff = min(time.Minute, max(time.Second, 2*backoff))
		if next := time.Now().Add(backoff); next.After(earliest) {
			earliest = next
		}
		s.Result, s.LastFailure, s.RetryAt = "waiting_for_codex", failure, earliest.UnixMilli()
		return save()
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-tick.C:
			if !p.hasRunID(alertRequestFile, id) {
				return nil
			}
			if !p.running() || adapter.alive != nil && !adapter.alive() {
				s.Result = "disconnected"
				_ = save()
				return errAlertsStopped
			}
			if o.From != "" {
				c, err := p.get(o.From)
				if err != nil || c.Policy == Blocked || hash(c.Key) != o.Pin {
					s.Result = "contact_unavailable"
					_ = save()
					return errBlocked
				}
			}
			ids, e := index.scan(now)
			if e != nil {
				return e
			}
			readyIDs := index.readyArrivals(p, o, ids, now)
			if len(index.unverified) > 0 {
				// Keep the last verified checkpoint for refresh and retry on
				// the next poll, using current membership and permissions.
				continue
			}
			if len(readyIDs) > 0 {
				replyUntil = time.Time{}
				pending = append(pending, readyIDs...)
				if !chatPreview && len(pending) > alertBacklog {
					pending = pending[len(pending)-alertBacklog:]
				}
				// Preview data is readable immediately, independently of host
				// pacing and availability. Publish each validated ID only once.
				if chatPreview {
					if err := p.queuePreviews(s, readyIDs); err != nil {
						return err
					}
				}
			}
			// Publish the scan checkpoint and its validated queue in the
			// same atomic state update, including filtered or deferred IDs.
			if chatPreview && (len(readyIDs) > 0 || s.Scanned != index.scanned || !slices.Equal(s.Deferred, index.waiting)) {
				s.Scanned = index.scanned
				s.Deferred = slices.Clone(index.waiting)
				if err := save(); err != nil {
					return err
				}
			}
			if chatPreview && s.Result == "queue_unconfirmed" && len(pending) == 0 {
				if err := p.probeUnconfirmed(ctx, s, target, adapter, save); err != nil {
					return err
				}
			}
			if len(pending) == 0 || now.Before(earliest) {
				continue
			}
			through := trimRead()
			if len(pending) == 0 {
				if err := clearRetry(); err != nil {
					return err
				}
				continue
			}
			// Give an outstanding host turn time to pick up the new items.
			// Never extend this deadline on arrival, even in a busy group.
			if through < notified && now.Before(joinUntil) {
				continue
			}
			// A wait polls every 300ms. Give it a full interval after the
			// preview becomes readable. A slow save can leave the next tick
			// already queued. Another arrival always clears this deadline.
			if chatPreview && o.Names == "on" && len(pending) == 1 && through == s.Arrivals-1 {
				if len(readyIDs) == 1 && p.waitAnswerCandidate(pending[0], true) {
					replyUntil = time.Now().Add(alertPoll)
				}
				if time.Now().Before(replyUntil) {
					continue
				}
			}
			if adapter.prepare != nil {
				if err := adapter.prepare(ctx); err != nil {
					if err := deferQueue(err); err != nil {
						return err
					}
					continue
				}
			}
			// A replacement CLI probe can take seconds. Re-check the original
			// chat, membership and stop request before publishing anything.
			if target.Host == "codex" {
				if name, err := target.saved(); err != nil || name != p.self.Name {
					s.Result = "binding_changed"
					_ = save()
					return errAlertsStopped
				}
			}
			trimRead()
			account, e := p.members()
			if e != nil {
				// Keep the batch until we can recheck current permissions.
				continue
			}
			text, ready := p.noticeForAccount(account, o, pending)
			if !ready {
				pending = nil
				if err := clearRetry(); err != nil {
					return err
				}
				continue
			}
			if ctx.Err() != nil || !p.hasRunID(alertRequestFile, id) || !p.running() || adapter.alive != nil && !adapter.alive() {
				return nil
			}
			if o.Preview == "text" {
				text, e = p.preparePreview(o, pending, text)
				if e != nil {
					return e
				}
				if adapter.alive != nil && !adapter.alive() {
					return errAlertsStopped
				}
				if text == "" || ctx.Err() != nil || !p.hasRunID(alertRequestFile, id) {
					pending = nil
					continue
				}
			}
			now = time.Now()
			earliest = now.Add(alertGap)
			s.Attempts++
			s.LastAttempt = now.UnixMilli()
			// Claude drops consecutive identical peer messages. Two different
			// arrivals, such as an ordinary post followed by a job, can have
			// precisely the same safe label. Distinguish them with a local
			// sequence only. Never insert mail, IDs or task text into the cue.
			if target.Host == "claude" && o.Mode == "on" {
				repeated := text == lastClaudeCue
				lastClaudeCue = text
				if repeated {
					text += fmt.Sprintf(" #%d", s.Attempts)
				}
			}
			send, cancel := context.WithTimeout(ctx, 9*time.Second)
			err := adapter.emit(send, text)
			cancel()
			var failure *queueFailure
			if target.Host == "codex" && errors.As(err, &failure) && failure.Stage == "start" {
				// Start failed before the queue process existed. This is the
				// only safe time to retain this batch for another launch.
				if err := deferQueue(err); err != nil {
					return err
				}
				continue
			}
			pending, backoff, s.RetryAt = nil, 0, 0
			if err != nil {
				if target.Host == "codex" {
					// A host may have accepted the cue before timing out. Do not
					// replay it. Keep previews readable and watch for new mail.
					if failure == nil {
						failure = queueError("wait", err)
					}
					s.Result, s.LastFailure = "queue_unconfirmed", failure
					if err := save(); err != nil {
						return err
					}
					continue
				}
				s.Result = "failed"
				_ = save()
				return fmt.Errorf("%w. Local handoff failed", errAlertsStopped)
			}
			if chatPreview {
				notified, joinUntil = s.Arrivals, time.Now().Add(alertCoalesce)
			}
			s.Notices++
			s.LastSuccess = time.Now().UnixMilli()
			s.Result = adapter.result
			if err := save(); err != nil {
				return err
			}
			if o.Mode == "next" {
				return nil
			}
		}
	}
}
