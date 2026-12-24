//go:build devicecheck

// This file builds a stand-alone lab instrument. The normal messenger binary
// excludes it. No agent tool or incoming packet can start the live test.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func runCLI(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return pairMenu(ctx, os.Stdin, os.Stdout, checkIdleCodex)
	}
	if len(args) == 2 && args[0] == "trial-inbox" {
		// Only attach to the private, short-lived test directory, never a normal profile.
		if !strings.HasPrefix(filepath.Base(filepath.Dir(args[1])), "peerfinch-check-") || filepath.Base(args[1]) != "wang" {
			return errProtocol
		}
		p, err := openProfile(args[1])
		if err != nil || p.self.Name != "wang" {
			return errProtocol
		}
		server := tools(p)
		server.RemoveTools("peerfinch_send", "peerfinch_history", "peerfinch_group", "peerfinch_alias")
		return server.Run(ctx, &mcp.StdioTransport{})
	}
	return errors.New("open the test kit without arguments")
}

// Only the initial contact check is a turn/start RPC. The second turn has to
// be initiated by the normal inbox -> local notification -> Codex queue path.
type probeEvent struct {
	ID     *int            `json:"id"`
	Method string          `json:"method"`
	Error  json.RawMessage `json:"error"`
	Result struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	} `json:"result"`
	Params struct {
		Thread string `json:"threadId"`
		Turn   struct {
			Status string `json:"status"`
		} `json:"turn"`
		Item struct {
			Type, Tool, Text string
			Server           string `json:"server"`
		} `json:"item"`
	} `json:"params"`
}
type probeApp struct {
	in    *json.Encoder
	lines *bufio.Scanner
	stop  func()
}

func startProbe(ctx context.Context, bin, cwd, profile string) (*probeApp, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	quote := func(s string) string { v, _ := json.Marshal(s); return string(v) }
	config := `mcp_servers={peerfinch={command=` + quote(exe) + `,args=["trial-inbox",` + quote(profile) + `],enabled_tools=["peerfinch_contacts","peerfinch_inbox"],required=true}}`
	cmd := exec.CommandContext(ctx, bin, "app-server", "-c", "features.plugins=false", "-c", "features.apps=false", "-c", config)
	cmd.Dir = cwd
	// Preserve the owner's normal Codex authentication and proxy settings. Do
	// not attach to the session from which the lab executable may have been run.
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(strings.ToUpper(k), "PEERFINCH_") && (!strings.HasPrefix(strings.ToUpper(k), "CODEX_") || strings.EqualFold(k, "CODEX_HOME")) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	if proxy := systemHTTPSProxy(ctx, cmd.Env); proxy != "" {
		cmd.Env = append(cmd.Env, "HTTPS_PROXY="+proxy)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, errors.New("could not start the local Codex CLI")
	}
	s := bufio.NewScanner(out)
	s.Buffer(make([]byte, 4096), 4<<20)
	return &probeApp{json.NewEncoder(in), s, func() {
		in.Close()
		timeout := time.AfterFunc(4*time.Second, func() { _ = cmd.Process.Kill() })
		_ = cmd.Wait()
		timeout.Stop()
	}}, nil
}
func (a *probeApp) send(id int, method string, params any) error {
	m := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if id > 0 {
		m["id"] = id
	}
	return a.in.Encode(m)
}
func (a *probeApp) next() (probeEvent, error) {
	var event probeEvent
	if !a.lines.Scan() {
		return event, errors.New("no Codex response. Check CLI version, sign-in and connection")
	}
	if json.Unmarshal(a.lines.Bytes(), &event) != nil || len(event.Error) > 0 || event.Method == "error" {
		return event, errors.New("Codex did not accept the test. Check sign-in and model access")
	}
	if event.ID != nil && event.Method != "" {
		return event, errors.New("unexpected request for approval. No access granted by the test")
	}
	return event, nil
}
func (a *probeApp) rpc(id int, method string, params any) (probeEvent, error) {
	if err := a.send(id, method, params); err != nil {
		return probeEvent{}, err
	}
	for {
		e, err := a.next()
		if err != nil {
			return e, err
		}
		if e.ID != nil && *e.ID == id {
			return e, nil
		}
	}
}
func (a *probeApp) turn(thread, tool, expected string) error {
	started, called, reported := false, false, false
	for {
		e, err := a.next()
		if err != nil {
			return err
		}
		if e.Params.Thread != thread {
			continue
		}
		switch e.Method {
		case "turn/started":
			started = true
		case "item/completed":
			item := e.Params.Item
			if item.Type == "mcpToolCall" && item.Server == "peerfinch" && item.Tool == tool {
				called = true
			}
			if item.Type == "agentMessage" && called && strings.Contains(strings.ToUpper(item.Text), strings.ToUpper(expected)) {
				reported = true
			}
		case "turn/completed":
			if e.Params.Turn.Status != "completed" || !started || !called || !reported {
				return errors.New("turn did not show both the expected inbox or contact tool and the matching result")
			}
			return nil
		}
	}
}
func (a *probeApp) open(cwd string) (string, error) {
	if _, err := a.rpc(1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "peerfinch_wake_test", "title": "PeerFinch local wake check", "version": version}, "capabilities": map[string]any{}}); err != nil {
		return "", err
	}
	if err := a.send(0, "initialized", map[string]any{}); err != nil {
		return "", err
	}
	e, err := a.rpc(2, "thread/start", map[string]string{"cwd": cwd, "sandbox": "read-only", "approvalPolicy": "on-request"})
	if err != nil {
		return "", err
	}
	id := e.Result.Thread.ID
	if !sessionID.MatchString(id) {
		return "", errors.New("Codex returned no session ID")
	}
	err = a.send(3, "turn/start", map[string]any{"threadId": id, "input": []map[string]string{{"type": "text", "text": "Use only the PeerFinch contact list once. State my handle and the exact name of my contact. No other actions."}}})
	if err != nil {
		return "", err
	}
	return id, a.turn(id, "peerfinch_contacts", "lin")
}

func checkIdleCodex(parent context.Context, out io.Writer) error {
	bin, err := codexBinary()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 150*time.Second)
	defer cancel()
	check, stop := context.WithTimeout(ctx, 8*time.Second)
	help, err := exec.CommandContext(check, bin, "queue", "--help").Output()
	stop()
	if err != nil || !bytes.Contains(help, []byte("--thread")) || !bytes.Contains(help, []byte("--message")) {
		return errors.New("this test needs a Codex CLI with queue --thread --message")
	}
	root, err := os.MkdirTemp("", "peerfinch-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	work := filepath.Join(root, "empty")
	if err = os.Mkdir(work, 0700); err != nil {
		return err
	}
	a, err := initProfile(filepath.Join(root, "lin"), "lin")
	if err != nil {
		return err
	}
	b, err := initProfile(filepath.Join(root, "wang"), "wang")
	if err != nil {
		return err
	}
	if err = a.add(b.card()); err != nil {
		return err
	}
	if err = b.add(a.card()); err != nil {
		return err
	}
	if err = b.policy("lin", Send); err != nil {
		return err
	}
	fmt.Fprintln(out, "1/4  Starting a dedicated Codex App Server session. Checking one test contact.")
	app, err := startProbe(ctx, bin, work, b.path)
	if err != nil {
		return err
	}
	defer app.stop()
	thread, err := app.open(work)
	if err != nil {
		return err
	}
	if err = b.bindCodex("lin", thread, bin); err != nil {
		return err
	}
	defer b.disableWake()
	binding, err := b.wakeBinding()
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "2/4  First turn completed. Delivering a fresh synthetic ZIP to the idle session.")
	x, y, err := loopPair(ctx, a, b)
	if err != nil {
		return err
	}
	done := make(chan struct{}, 3)
	go func() { _ = x.run(); done <- struct{}{} }()
	go func() { _ = y.run(); done <- struct{}{} }()
	go func() { b.wakeLoop(ctx, queueCodex, wakeCooldown); done <- struct{}{} }()
	defer func() {
		cancel()
		x.close()
		y.close()
		for range 3 {
			<-done
		}
	}()
	data, err := pairZIP()
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(a.path, "share", pairFile), data, 0600); err != nil {
		return err
	}
	token := "PF-" + strings.ToUpper(randomID()[:8])
	msg, err := a.queue("wang", "Synthetic handoff "+token, []string{pairFile})
	if err != nil {
		return err
	}
	client, err := probeClient(ctx, a)
	if err != nil {
		return err
	}
	defer client.Close()
	if _, err = waitFor(ctx, client, msg.Message.ID); err != nil {
		return errors.New("local WebRTC delivery failed")
	}
	var stored Entry
	if readJSON(b.file("inbox", msg.Message.ID), &stored) != nil || len(stored.Message.Files) != 1 || !bytes.Equal(stored.Message.Files[0].Bytes, data) {
		return errors.New("local ZIP did not match")
	}
	fmt.Fprintln(out, "3/4  ZIP stored and matched. Waiting for an automatic inbox call and the one-time code.")
	if err = app.turn(thread, "peerfinch_inbox", token); err != nil {
		if s, e := b.wakeState(binding.ID); e == nil {
			fmt.Fprintf(out, "Notification %s. Inbox reads %d.\n", s.Result, s.Reads)
		}
		return err
	}
	s, err := b.wakeState(binding.ID)
	if err != nil || s.Attempts != 1 || s.Reads != 1 || s.LastRead < stored.ReceivedAt {
		return errors.New("could not confirm exactly one wake and one read")
	}
	fmt.Fprintf(out, "4/4  PASS   %s/%s   Codex App Server   ZIP matched   inbox read %d ms after save   code matched\n", runtime.GOOS, runtime.GOARCH, s.LastRead-stored.ReceivedAt)
	fmt.Fprintln(out, "One local App Server test. A desktop, a closed app and a remote device need separate checks.")
	return nil
}
