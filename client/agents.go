package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// Only a loopback port goes into this owner-private rendezvous file. Both
// endpoints still authenticate the exact pinned public keys over mutual TLS.
// A stale port or another process listening there cannot acknowledge mail.
func localLink(ctx context.Context, p *Profile, c Contact) error {
	mine, local := p.relation(c.Card)
	if !mine || !local {
		return errMembership
	}
	room, leader := pairID(p.card(), c.Card)
	var conn net.Conn
	var err error
	filename := ".port-" + room + ".json"
	if leader {
		path := filepath.Join(memberPath(p.owner, c.Name), filename)
		var port int
		if readJSON(path, &port) != nil || port < 1 || port > 65535 {
			return net.ErrClosed
		}
		d := net.Dialer{Timeout: 2 * time.Second}
		conn, err = d.DialContext(ctx, "tcp4", "127.0.0.1:"+strconv.Itoa(port))
	} else {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			return e
		}
		defer l.Close()
		cancel := context.AfterFunc(ctx, func() { _ = l.Close() })
		defer cancel()
		path := filepath.Join(p.path, filename)
		if err = writeJSON(path, l.Addr().(*net.TCPAddr).Port); err != nil {
			return err
		}
		defer os.Remove(path)
		conn, err = l.Accept()
		_ = l.Close()
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	closeOnCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer closeOnCancel()
	phase, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	tunnel, err := friendTLS(phase, conn, p, c.Card, leader)
	if err != nil {
		return errors.New("local agent identity did not match")
	}
	stop()
	if mine, local = p.relation(c.Card); !mine || !local {
		return errMembership
	}
	p.setConnection(c.Name, "local")
	defer p.setConnection(c.Name, "")
	return runFramed(ctx, tunnel, p, c, "local", linkFeatures{privateTasks: supportsPrivateTasks(tunnel)})
}

func (p *Profile) running() bool {
	f, err := p.endpointLock()
	if err == nil {
		f.Close()
	}
	return errors.Is(err, errBusy)
}

const startFile = ".background.json"
const readyFile = ".background-ready.json"
const connectorFile = ".connector-version.json"

// Revision 3 indexes single-assignee work and its status events. A process built before
// this extension can share a development version but cannot parse its posts.
const connectorMarker = version + "/groups-5"

func (p *Profile) connectorVersion() string {
	var v string
	if p.running() && readJSON(filepath.Join(p.path, connectorFile), &v) == nil && v == connectorMarker {
		return version
	}
	return ""
}

func (p *Profile) markVersion() func() {
	path := filepath.Join(p.path, connectorFile)
	if writeJSON(path, connectorMarker) != nil {
		return func() {}
	}
	return func() { _ = os.Remove(path) }
}

func (p *Profile) hasRunID(name, id string) bool {
	var actual string
	return validID.MatchString(id) && readJSON(filepath.Join(p.path, name), &actual) == nil && actual == id
}

// Start only on an explicit local request. No system service, login item,
// scheduled task, new shell or agent is installed. A boot needs a new start.
func (p *Profile) start(ctx context.Context) error {
	if _, err := p.members(); err != nil || p.owner == "" {
		return errMembership
	}
	if _, err := currentRoute(); err != nil {
		return err
	}
	lock, err := p.profileLock(".start.lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	return p.startLocked(ctx)
}
func (p *Profile) startLocked(ctx context.Context) error {
	if p.running() {
		return nil
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	id := randomID()
	path := filepath.Join(p.path, startFile)
	if err = writeJSON(path, id); err != nil {
		return err
	}
	child := exec.Command(bin, "run-endpoint", p.self.Name, id)
	child.Dir = p.path
	detach(child)
	// Do not forward unrelated model credentials or workspace settings.
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "TMPDIR", "PATH", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "WINDIR", "SYSTEMROOT", "TEMP", "TMP", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "SSL_CERT_DIR", "SSL_CERT_FILE", "PEERFINCH_CONNECT", "PEERFINCH_ROUTE", "PEERFINCH_ACCOUNT_ORIGIN"} {
		if value, ok := os.LookupEnv(name); ok {
			child.Env = append(child.Env, name+"="+value)
		}
	}
	if err = child.Start(); err != nil {
		_ = os.Remove(path)
		return err
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	wait, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	for {
		if p.hasRunID(readyFile, id) {
			return nil
		}
		select {
		case <-wait.Done():
			_ = os.Remove(path)
			return wait.Err()
		case <-done:
			_ = os.Remove(path)
			if p.running() {
				return nil
			}
			return errors.New("endpoint did not start")
		case <-time.After(60 * time.Millisecond):
		}
	}
}
func (p *Profile) stop(ctx context.Context) error {
	lock, err := p.profileLock(".start.lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	return p.stopLocked(ctx)
}
func (p *Profile) stopLocked(ctx context.Context) error {
	var id string
	path := filepath.Join(p.path, startFile)
	if readJSON(path, &id) != nil || !validID.MatchString(id) || !p.hasRunID(readyFile, id) {
		if p.running() {
			return errors.New("an attached agent is online. Stop its MCP connector or listener in the host")
		}
		return nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	wait, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	// The child drops its ready file before it releases the endpoint
	// lock. Wait for the lock itself so a refresh cannot race shutdown.
	for p.running() {
		select {
		case <-wait.Done():
			return wait.Err()
		case <-time.After(70 * time.Millisecond):
		}
	}
	return nil
}

// Refresh is explicit and scoped to this named profile. An attached host
// owns its own lifetime. Never take over a stream, another chat or a stopped
// receiver, and validate the old alert scope before interrupting delivery.
func (p *Profile) refresh(ctx context.Context) error {
	if _, err := currentRoute(); err != nil {
		return err
	}
	if _, err := p.members(); err != nil || p.owner == "" {
		return errMembership
	}
	control, err := p.profileLock(".alerts-control.lock")
	if err != nil {
		return err
	}
	defer control.Close()
	lock, err := p.profileLock(".start.lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	if !p.running() {
		return errNoReceiver
	}
	if p.connectorVersion() == version {
		return nil
	}
	s, active := p.alertState()
	var target chatTarget
	var opt alertOptions
	if p.alertRunning() {
		if !active || s.Session == "" || (s.Host != "claude" && s.Host != "codex") {
			return errAlreadyAlerting
		}
		target, err = detectChat(s.Host)
		if err != nil || target.digest() != s.Session {
			return errAlreadyAlerting
		}
		if name, err := target.saved(); err != nil || name != p.self.Name {
			return errAlreadyAlerting
		}
		if _, err = target.adapter(ctx); err != nil {
			return err
		}
		opt, err = p.parseAlerts(s.restartArgs())
		if err != nil || opt.Pin != s.Pin {
			return errBlocked
		}
	} else if active {
		return errAlertsStopped
	}
	if err = p.stopLocked(ctx); err != nil {
		return err
	}
	if active {
		if err = p.stopAlerts(ctx); err != nil {
			return err
		}
	}
	if err = p.startLocked(ctx); err != nil {
		return err
	}
	if active {
		id := randomID()
		path := filepath.Join(p.path, alertRequestFile)
		if err = writeJSON(path, id); err != nil {
			return err
		}
		if err = p.spawnAlerts(ctx, id, opt, target); err != nil {
			_ = os.Remove(path)
			return fmt.Errorf("receiver updated but alerts stopped: %w", err)
		}
	}
	return nil
}

func backgroundEndpoint(parent context.Context, name, id string) error {
	p, err := namedProfile(name)
	if err != nil || !p.hasRunID(startFile, id) {
		return errMembership
	}
	r, err := currentRoute()
	if err != nil {
		return err
	}
	f, err := p.endpointLock()
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = p.members(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	p.enableConnections()
	if err = writeJSON(filepath.Join(p.path, readyFile), id); err != nil {
		return err
	}
	defer os.Remove(filepath.Join(p.path, readyFile))
	defer os.Remove(filepath.Join(p.path, ".routes.json"))
	go func() {
		tick := time.NewTicker(400 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if !p.hasRunID(startFile, id) {
					cancel()
					return
				}
				if _, e := p.members(); e != nil {
					cancel()
					return
				}
			}
		}
	}()
	p.serve(ctx, r)
	if parent.Err() != nil {
		return fmt.Errorf("endpoint stopped: %w", parent.Err())
	}
	return nil
}
