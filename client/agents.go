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
	tunnel, err := peerTLS(phase, conn, p, c.Card, leader, true)
	if err != nil {
		return errors.New("local agent identity did not match")
	}
	stop()
	if mine, local = p.relation(c.Card); !mine || !local {
		return errMembership
	}
	p.setConnection(c.Name, "local")
	defer p.setConnection(c.Name, "")
	return runFramed(ctx, tunnel, p, c, "local", messageFeatures(tunnel))
}

var errReceiverCheck = errors.New("cannot check receiver status here. Check the existing identity in the original chat. Do not rejoin or restart")

func (p *Profile) receiverRunning() (bool, error) {
	running, err := p.lockHeld(endpointLockFile)
	if err != nil {
		return false, errReceiverCheck
	}
	return running, nil
}

func (p *Profile) running() bool {
	active, _ := p.receiverRunning()
	return active
}

const managedLockFile = ".background-live.lock"
const startFile = ".background.json"
const readyFile = ".background-ready.json"
const connectorFile = ".connector-version.json"

// Revision 7 understands file checks on the owner-private loopback link.
const connectorMarker = version + "/groups-7"

func (p *Profile) connectorVersion() string {
	var v string
	if p.running() && readJSON(filepath.Join(p.path, connectorFile), &v) == nil && v == connectorMarker {
		return version
	}
	return ""
}

func (p *Profile) publishVersion() (func(), error) {
	path := filepath.Join(p.path, connectorFile)
	if err := writeJSON(path, connectorMarker); err != nil {
		return func() {}, fmt.Errorf("cannot record receiver version: %w", err)
	}
	return func() { _ = os.Remove(path) }, nil
}

// Attached listeners predate version reporting. Preserve best-effort reporting
// for these listeners, which never advertise a background readiness flag.
func (p *Profile) markVersion() func() {
	// An interrupted managed listener already has this exact version marker.
	// Borrow it under the endpoint lock so a temporary send or MCP connection
	// cannot erase the owner's option to resume on the next managed start.
	// Only liveManagedRun can establish that a managed receiver is running.
	if _, ok := p.interruptedScope(); ok {
		return func() {}
	}
	clear, _ := p.publishVersion()
	return clear
}

// The parent can read status as soon as readyFile appears. Publish the version
// first under the endpoint lock and withdraw readiness first on shutdown.
func (p *Profile) publishReady(id string) (func(), error) {
	clearVersion, err := p.publishVersion()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(p.path, readyFile)
	if err := writeJSON(path, id); err != nil {
		clearVersion()
		return nil, err
	}
	return func() {
		_ = os.Remove(path)
		clearVersion()
	}, nil
}

func (p *Profile) hasRunID(name, id string) bool {
	var actual string
	return validID.MatchString(id) && readJSON(filepath.Join(p.path, name), &actual) == nil && actual == id
}

// A foreground listener or a bounded wait also sets endpoint_running.
// Only a matching live managed process can confirm background receiving
// for this client version. This observation says nothing about auto-start.
func (p *Profile) backgroundVerified(running bool) bool {
	return running && p.liveManagedRun(p.resumeReceiver())
}

var errReceiverChanging = errors.New("a receiver change is in progress. Check the same agent's status when it finishes")
var errStartOccupied = errors.New("this agent is in use. Could not confirm background receiving. Keep the existing receiver unchanged. After a temporary wait ends, retry start with the same handle")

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
	if errors.Is(err, errBusy) {
		return errReceiverChanging
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	return p.startLocked(ctx)
}
func (p *Profile) startLocked(ctx context.Context) error {
	// Temporary waits and attached listeners own the endpoint lock and
	// publish a version too. Only a live managed child proves persistence.
	if running, err := p.receiverRunning(); err != nil {
		return err
	} else if running {
		if p.backgroundVerified(running) {
			return nil
		}
		return errStartOccupied
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	id := randomID()
	p.carryInterruptedScope(id)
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
		if p.hasRunID(readyFile, id) && p.running() && p.liveManagedRun(id) {
			return nil
		}
		select {
		case <-wait.Done():
			_ = os.Remove(path)
			return wait.Err()
		case <-done:
			_ = os.Remove(path)
			if p.running() {
				return errStartOccupied
			}
			return errors.New("endpoint did not start. Check that the agent can write its receiver version and readiness files")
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
	currentReceiver := p.connectorVersion() == version
	s, active := p.alertState()
	if currentReceiver && (!p.alertRunning() || active && s.Version == version) {
		return nil
	}
	var target chatTarget
	var opt alertOptions
	if !currentReceiver && (s.ManagedRun != "" || s.knownUpgradeVersion()) && p.hasRunID(alertRequestFile, s.ID) {
		target, opt, err = p.prepareAlertUpgrade(ctx, s)
		if err != nil {
			return err
		}
		active = true
	} else if p.alertRunning() {
		if !active || s.Session == "" || (s.Host != "claude" && s.Host != "codex") {
			return errAlreadyAlerting
		}
		var ok bool
		target, ok = p.listenerTarget(s)
		if !ok {
			return errAlreadyAlerting
		}
		if _, err = target.adapter(ctx); err != nil {
			return err
		}
		opt, err = p.parseAlerts(s.restartArgs())
		if err != nil || opt.Pin != s.Pin {
			return errBlocked
		}
		if err = p.prepareAlertHandoff(s, &opt); err != nil {
			return err
		}
	} else if active {
		return errAlertsStopped
	}
	if !currentReceiver {
		if err = p.stopLocked(ctx); err != nil {
			return err
		}
	}
	if active {
		if err = p.stopAlerts(ctx); err != nil {
			return err
		}
	}
	if !currentReceiver {
		if err = p.startLocked(ctx); err != nil {
			return err
		}
	}
	if active {
		if opt.Upgrade != "" {
			opt.ExpectedRun = p.resumeReceiver()
			if !p.liveManagedRun(opt.ExpectedRun) {
				return errAlertsStopped
			}
		}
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
	// Only a managed background child holds this lock. An attached MCP
	// server or a short-lived sender can also own the ordinary endpoint
	// lock while the readiness files from a crashed child are still there.
	live, err := p.profileLock(managedLockFile)
	if err != nil {
		return err
	}
	defer live.Close()
	p.enableConnections()
	clearReady, err := p.publishReady(id)
	if err != nil {
		return err
	}
	defer clearReady()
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
	p.serveRunning(ctx, r)
	if parent.Err() != nil {
		return fmt.Errorf("endpoint stopped: %w", parent.Err())
	}
	return nil
}
