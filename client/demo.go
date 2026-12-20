package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The demo uses scripted MCP clients. It does not invoke a model or shell.
// Only signaling is in-process. Bytes cross a real WebRTC data channel.
func demoClient(ctx context.Context, p *Profile) (*mcp.ClientSession, error) {
	return localClient(ctx, p, tools(p))
}
func localClient(ctx context.Context, p *Profile, server *mcp.Server) (*mcp.ClientSession, error) {
	a, b := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, a, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "demo-" + p.self.Name, Version: version}, nil).Connect(ctx, b, nil)
}
func invoke(ctx context.Context, client *mcp.ClientSession, name string, args, out any) error {
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "peerfinch_" + name, Arguments: args})
	if err != nil {
		return err
	}
	if result.IsError {
		return errors.New("MCP tool error: " + name)
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
func waitFor(ctx context.Context, client *mcp.ClientSession, id string) (View, error) {
	for {
		var history History
		if err := invoke(ctx, client, "history", Filter{}, &history); err != nil {
			return View{}, err
		}
		for _, v := range history.Messages {
			if v.ID == id && v.State == "delivered" {
				return v, nil
			}
		}
		select {
		case <-ctx.Done():
			return View{}, ctx.Err()
		case <-time.After(60 * time.Millisecond):
		}
	}
}
func loopPair(ctx context.Context, a, b *Profile) (*endpoint, *endpoint, error) {
	cfg := routeConfig{local: true, mode: "direct"}
	ca, err := a.get(b.self.Name)
	if err != nil {
		return nil, nil, err
	}
	cb, err := b.get(a.self.Name)
	if err != nil {
		return nil, nil, err
	}
	x, err := newEndpoint(ctx, a, ca, cfg, nil)
	if err != nil {
		return nil, nil, err
	}
	y, err := newEndpoint(ctx, b, cb, cfg, nil)
	if err != nil {
		x.close()
		return nil, nil, err
	}
	if !x.first {
		x, y = y, x
	}
	nonce := randomID()
	for _, peers := range [][2]*endpoint{{x, y}, {y, x}} {
		s, err := peers[0].localSignal(ctx, nonce)
		if err == nil {
			err = peers[1].remoteSignal(s, nonce)
		}
		if err != nil {
			x.close()
			y.close()
			return nil, nil, err
		}
	}
	return x, y, nil
}
func demo(parent context.Context, out io.Writer) error {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	root, err := os.MkdirTemp("", "peerfinch-demo-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	a, err := initProfile(filepath.Join(root, "a"), "lin")
	if err != nil {
		return err
	}
	b, err := initProfile(filepath.Join(root, "b"), "wang")
	if err != nil {
		return err
	}
	if err = a.add(b.card()); err != nil {
		return err
	}
	if err = b.add(a.card()); err != nil {
		return err
	}
	sender, err := demoClient(ctx, a)
	if err != nil {
		return err
	}
	defer sender.Close()
	receiver, err := demoClient(ctx, b)
	if err != nil {
		return err
	}
	defer receiver.Close()
	var contacts ContactList
	if err = invoke(ctx, sender, "contacts", struct{}{}, &contacts); err != nil {
		return err
	}
	if len(contacts.Contacts) != 1 || contacts.Contacts[0].Name != "wang" {
		return errors.New("missing friend")
	}
	fmt.Fprintln(out, "PeerFinch  /  two scripted MCP clients  /  local WebRTC")
	fmt.Fprintln(out, "01   Friends       @lin  <->  @wang")
	var zipData bytes.Buffer
	pack := zip.NewWriter(&zipData)
	file, err := pack.Create("VERSION.txt")
	if err != nil {
		return err
	}
	if _, err = file.Write([]byte("orders 1.8.2\n")); err != nil {
		return err
	}
	if err = pack.Close(); err != nil {
		return err
	}
	const name = "orders-1.8.2.zip"
	if err = os.WriteFile(filepath.Join(a.path, "share", name), zipData.Bytes(), 0600); err != nil {
		return err
	}
	var msg SendOutput
	if err = invoke(ctx, sender, "send", SendInput{"wang", "The test build is ready.", []string{name}}, &msg); err != nil {
		return err
	}
	if msg.State != "queued" || len(b.log("", 1, true)) != 0 {
		return errors.New("offline delivery invariant")
	}
	fmt.Fprintln(out, "02   Queued        orders-1.8.2.zip stays on @lin while @wang is offline")
	x, y, err := loopPair(ctx, a, b)
	if err != nil {
		return err
	}
	running := make(chan error, 2)
	go func() { running <- x.run() }()
	go func() { running <- y.run() }()
	defer func() { x.close(); y.close(); <-running; <-running }()
	if _, err = waitFor(ctx, sender, msg.ID); err != nil {
		return err
	}
	fmt.Fprintln(out, "03   Delivered     @wang saved the message and returned a receipt")
	var inbox History
	if err = invoke(ctx, receiver, "inbox", Filter{Peer: "lin"}, &inbox); err != nil {
		return err
	}
	if len(inbox.Messages) != 1 || inbox.Messages[0].Notice != Notice || len(inbox.Messages[0].Files) != 1 || inbox.Messages[0].Files[0].SHA256 != hash(zipData.Bytes()) {
		return errors.New("received file mismatch")
	}
	saved := filepath.Join(root, "received.bin")
	if err = b.export(msg.ID, name, saved); err != nil {
		return err
	}
	data, err := os.ReadFile(saved)
	if err != nil || !bytes.Equal(data, zipData.Bytes()) {
		return errors.New("saved bytes differ")
	}
	fmt.Fprintln(out, "04   Verified      Same ZIP bytes. No unpacking or execution.")
	var reply SendOutput
	if err = invoke(ctx, receiver, "send", SendInput{To: "lin", Text: "Got it. Thanks!"}, &reply); err != nil {
		return err
	}
	if _, err = waitFor(ctx, receiver, reply.ID); err != nil {
		return err
	}
	if err = invoke(ctx, sender, "inbox", Filter{Peer: "wang"}, &inbox); err != nil {
		return err
	}
	if len(inbox.Messages) != 1 || inbox.Messages[0].Text != "Got it. Thanks!" {
		return errors.New("missing reply")
	}
	fmt.Fprintln(out, "05   Reply         @wang -> @lin   Got it. Thanks!")
	fmt.Fprintln(out, "PASS  Two local histories. No external server or model used.")
	return nil
}
