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
	"strings"
	"sync"
	"time"
)

const (
	alertRequestFile = ".alerts-enabled.json"
	alertStateFile   = ".alerts-status.json"
	alertLockFile    = ".alerts.lock"
	alertPoll        = 400 * time.Millisecond
	alertGap         = 5 * time.Second
	alertLimit       = 20
)

var errAlertUsage = errors.New("use as HANDLE alerts on|stream|next [--from HANDLE] [--lang en|zh], alerts status or alerts off")
var errAlreadyAlerting = errors.New("another alert binding is already active. Check alerts status and ask the owner before changing it")
var errNoReceiver = errors.New("this agent is offline. Start its connector before enabling alerts")
var errAlertsStopped = errors.New("alert listener unavailable. Check alerts status and use the normal inbox")

// Alert targets are independent of mailbox transport and MCP. They can
// observe an existing v0.3.0 receiver without restarting, replacing or
// disclosing any of its identity material to the host.
type alertOptions struct {
	Mode   string
	From   string
	Pin    string
	Lang   string
	Host   string
	Event  bool
	Parent bool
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
			opts.From = strings.TrimPrefix(val, "@")
			if !handle.MatchString(opts.From) {
				return opts, errAlertUsage
			}
			c, e := p.get(opts.From)
			if e != nil || c.Policy == Blocked {
				return opts, errBlocked
			}
			opts.Pin = hash(c.Key)
		case a[i] == "--lang" && opts.Lang == "" && (val == "en" || val == "zh"):
			opts.Lang = val
		case a[i] == "--host" && opts.Mode == "on" && opts.Host == "" && (val == "codex" || val == "claude"):
			opts.Host = val
		case a[i] == "--format" && opts.Mode == "stream" && val == "event" && !opts.Event:
			opts.Event = true
		case a[i] == "--lifetime" && opts.Mode == "stream" && val == "stdin" && !opts.Parent:
			opts.Parent = true
		default:
			return opts, errAlertUsage
		}
	}
	if opts.Lang == "" {
		opts.Lang = "en"
	}
	return opts, nil
}

type alertState struct {
	ID               string `json:"run"`
	Host             string `json:"host"`
	Session          string `json:"session_hash,omitempty"`
	From             string `json:"from,omitempty"`
	Pin              string `json:"pin,omitempty"`
	Lang             string `json:"lang"`
	Started          int64  `json:"started"`
	Result           string `json:"last_result"`
	Attempts         int    `json:"attempts"`
	Notices          int    `json:"notices"`
	LastAttempt      int64  `json:"last_attempt,omitempty"`
	RateLimitedUntil int64  `json:"rate_limited_until,omitempty"`
}

func (p *Profile) alertRunning() bool {
	lock, err := p.profileLock(alertLockFile)
	if err == nil {
		lock.Close()
	}
	return errors.Is(err, errBusy)
}

func (p *Profile) alertState() (alertState, bool) {
	var s alertState
	if readJSON(filepath.Join(p.path, alertStateFile), &s) != nil || !validID.MatchString(s.ID) {
		return alertState{}, false
	}
	return s, p.hasRunID(alertRequestFile, s.ID) && p.alertRunning() && p.running()
}

func (p *Profile) printAlerts(out io.Writer) error {
	s, active := p.alertState()
	data := map[string]any{"active": active, "self": p.self.Name}
	if s.ID != "" {
		data["host"] = s.Host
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
		if s.RateLimitedUntil > time.Now().UnixMilli() {
			data["rate_limited_until"] = s.RateLimitedUntil
		}
		if s.Session != "" {
			t, _ := detectChat(s.Host)
			data["this_chat"] = active && t.digest() == s.Session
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

func (p *Profile) alertCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 1 && args[0] == "status" {
		return p.printAlerts(out)
	}
	control, e := p.profileLock(".alerts-control.lock")
	if e != nil {
		return e
	}
	release := sync.OnceFunc(func() { _ = control.Close() })
	defer release()
	if len(args) == 1 && args[0] == "off" {
		if e = p.stopAlerts(ctx); e != nil {
			return e
		}
		return p.printAlerts(out)
	}
	opt, e := p.parseAlerts(args)
	if e != nil {
		return e
	}
	if !p.running() {
		return errNoReceiver
	}
	if _, err := p.wakeBinding(); !os.IsNotExist(err) {
		return errors.New("check this agent's existing wake setting first. Do not run two notification methods")
	}
	var target chatTarget
	if opt.Mode == "on" {
		target, e = detectChat(opt.Host)
		if e != nil {
			return e
		}
		if name, err := target.saved(); err != nil {
			return err
		} else if name != "" && name != p.self.Name {
			return errors.New("this chat is already linked to a different agent")
		}
	}
	if p.alertRunning() {
		s, active := p.alertState()
		if active && opt.Mode == "on" && s.Host == target.Host && s.Session == target.digest() && opt.From == s.From && opt.Pin == s.Pin && opt.Lang == s.Lang {
			return p.printAlerts(out)
		}
		return errAlreadyAlerting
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
	return p.printAlerts(out)
}

type alertStartup struct {
	Options alertOptions
	Target  chatTarget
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
	_ = pipe.Close()
	if e != nil {
		return errAlertsStopped
	}
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		select {
		case <-done:
			if t.Host == "codex" {
				return errQueue
			}
			return errNoHost
		case <-wait.Done():
			return errAlertsStopped
		case <-time.After(55 * time.Millisecond):
			if s, active := p.alertState(); active && s.ID == id {
				return nil
			}
		}
	}
}

func backgroundAlerts(ctx context.Context, name, id string, in io.Reader) error {
	p, e := namedProfile(name)
	if e != nil || !p.hasRunID(alertRequestFile, id) {
		return errAlertsStopped
	}
	var r alertStartup
	if json.NewDecoder(io.LimitReader(in, 16384)).Decode(&r) != nil || r.Options.Mode != "on" {
		return errAlertUsage
	}
	adapter, e := r.Target.adapter(ctx)
	if e != nil {
		return e
	}
	return p.observe(ctx, id, r.Options, r.Target, adapter, nil)
}

// Index saved IDs only. A sender-controlled timestamp, an outgoing receipt,
// a restart or an old file touched after startup cannot generate an alert.
type arrivalIndex struct {
	dir   string
	seen  map[string]bool
	stamp time.Time
	sweep time.Time
}

func (a *arrivalIndex) scan(now time.Time) ([]string, error) {
	stat, e := os.Stat(a.dir)
	if e != nil || !stat.IsDir() {
		return nil, errAlertsStopped
	}
	if stat.ModTime() == a.stamp && now.Before(a.sweep) {
		return nil, nil
	}
	a.stamp = stat.ModTime()
	a.sweep = now.Add(5 * time.Second)
	rows, e := os.ReadDir(a.dir)
	if e != nil {
		return nil, e
	}
	var newIDs []string
	first := a.seen == nil
	if first {
		a.seen = make(map[string]bool, len(rows))
	}
	for _, f := range rows {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || !f.Type().IsRegular() || !validID.MatchString(id) || a.seen[id] {
			continue
		}
		a.seen[id] = true
		if !first {
			newIDs = append(newIDs, id)
		}
	}
	return newIDs, nil
}

// Decode the smallest view of a committed entry. Remote content must never
// become a command, a notification, a filename to open or a model input.
func (p *Profile) alertable(o alertOptions, id string) (ok, file bool) {
	if !validID.MatchString(id) {
		return false, false
	}
	var e struct {
		Pin     string `json:"peer_key_sha256"`
		State   string `json:"state"`
		Message struct {
			ID, From, To string
			Files        []struct{} `json:"files"`
		} `json:"message"`
	}
	path := p.file("inbox", id)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || readJSON(path, &e) != nil || e.State != "received" || e.Message.ID != id || e.Message.To != p.self.Name || !handle.MatchString(e.Message.From) {
		return false, false
	}
	if o.From != "" && (e.Message.From != o.From || e.Pin != o.Pin) {
		return false, false
	}
	c, err := p.get(e.Message.From)
	if err != nil || c.Policy == Blocked || hash(c.Key) != e.Pin {
		return false, false
	}
	return true, len(e.Message.Files) > 0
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
	s := alertState{ID: id, Host: o.Mode, From: o.From, Pin: o.Pin, Lang: o.Lang, Started: time.Now().UnixMilli(), Result: "ready"}
	if o.Mode == "on" {
		s.Host, s.Session = target.Host, target.digest()
		lock, e := ownerLock(ctx, p.owner)
		if e != nil {
			return e
		}
		e = target.remember(p)
		lock.Close()
		if e != nil {
			return e
		}
	}
	save := func() error { return writeJSON(filepath.Join(p.path, alertStateFile), s) }
	index := arrivalIndex{dir: filepath.Join(p.path, "inbox")}
	if _, e = index.scan(time.Now()); e != nil {
		return e
	}
	if e = save(); e != nil {
		return e
	}
	// Serialize startup until the baseline and run ID are both committed.
	if release != nil {
		release()
	}
	return p.observeArrivals(ctx, id, o, adapter, &s, &index, save)
}

func (p *Profile) observeArrivals(ctx context.Context, id string, o alertOptions, adapter chatAdapter, s *alertState, index *arrivalIndex, save func() error) error {
	tick := time.NewTicker(alertPoll)
	defer tick.Stop()
	var pending []string
	var earliest time.Time
	var attempts []time.Time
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
			for _, key := range ids {
				if ok, _ := p.alertable(o, key); ok {
					pending = append(pending, key)
					if len(pending) > 100 {
						pending = pending[1:]
					}
				}
			}
			if len(pending) == 0 || now.Before(earliest) {
				continue
			}
			var ready, file bool
			for _, key := range pending {
				ok, hasFile := p.alertable(o, key)
				ready = ready || ok
				file = file || hasFile
			}
			if !ready || ctx.Err() != nil || !p.hasRunID(alertRequestFile, id) {
				pending = nil
				continue
			}
			for len(attempts) > 0 && !now.Before(attempts[0].Add(time.Hour)) {
				attempts = attempts[1:]
			}
			if len(attempts) >= alertLimit {
				// Retain one pending batch. Check its permissions again when
				// the budget reopens, even if there are no more deliveries.
				earliest = attempts[0].Add(time.Hour)
				s.RateLimitedUntil = earliest.UnixMilli()
				s.Result = "rate_limited"
				if err := save(); err != nil {
					return err
				}
				continue
			}
			pending = nil
			s.RateLimitedUntil = 0
			attempts = append(attempts, now)
			earliest = now.Add(alertGap)
			s.Attempts++
			s.LastAttempt = now.UnixMilli()
			// A host can have accepted the cue even if it then times out. Never
			// retry a host input or allow a delivery failure to affect the inbox.
			send, cancel := context.WithTimeout(ctx, 9*time.Second)
			text := alertText(o.Lang, file)
			if o.Mode == "stream" && o.Event {
				text = "message"
				if file {
					text = "file"
				}
			}
			err := adapter.emit(send, text)
			cancel()
			if err != nil {
				s.Result = "failed"
				_ = save()
				return fmt.Errorf("%w. Local handoff failed", errAlertsStopped)
			}
			s.Notices++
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
