package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	trialSelf = "demo-lin"
	trialPeer = "demo-wang"
	trialFile = "build.txt"
	trialData = "PeerFinch local sample build\n"
	trialNote = "This is a local test contact on your computer."
)

// The test contact has no model and cannot reply to instructions. It sends one
// fixed greeting, stores messages, and acknowledges delivery like any endpoint.
// No profile path, signaling origin, pilot token, wake target or billable route
// can be supplied to this mode.
func withTrial(parent context.Context, use func(context.Context, *Profile, *Profile) error) (result error) {
	if err := parent.Err(); err != nil {
		return err
	}
	root, err := os.MkdirTemp("", "peerfinch-try-*")
	if err != nil {
		return err
	}
	defer func() {
		if e := os.RemoveAll(root); e != nil && result == nil {
			result = errors.New("could not remove the temporary PeerFinch test folder")
		}
	}()
	a, err := initProfile(filepath.Join(root, "sender"), trialSelf)
	if err != nil {
		return err
	}
	b, err := initProfile(filepath.Join(root, "contact"), trialPeer)
	if err != nil {
		return err
	}
	if err = a.add(b.card()); err != nil {
		return err
	}
	if err = b.add(a.card()); err != nil {
		return err
	}
	greeting, err := b.queue(trialSelf, trialNote, nil)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	x, y, err := loopPair(ctx, a, b)
	if err != nil {
		return err
	}
	var runners sync.WaitGroup
	for _, peer := range []*endpoint{x, y} {
		runners.Go(func() {
			defer cancel()
			_ = peer.run()
		})
	}
	defer func() { cancel(); x.close(); y.close(); runners.Wait() }()

	// Do not advertise connected tools until the recipient has actually saved
	// the greeting. A slow or blocked loopback fails closed.
	probe, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	contact, err := demoClient(probe, b)
	if err != nil {
		return err
	}
	_, err = waitFor(probe, contact, greeting.Message.ID)
	contact.Close()
	stop()
	if err != nil {
		return errors.New("local test connection failed. Check whether this host allows loopback UDP")
	}
	result = use(ctx, a, b)
	if ctx.Err() != nil && parent.Err() == nil && (result == nil || errors.Is(result, context.Canceled)) {
		return errors.New("local test connection closed unexpectedly")
	}
	return result
}

func (p *Profile) queueTrial(in SendInput) (Entry, error) {
	if in.To != trialPeer || len(in.Files) > 1 || (len(in.Files) == 1 && in.Files[0] != trialFile) {
		return Entry{}, errors.New("local practice accepts only demo-wang and the optional sample build.txt")
	}
	return p.queueFrom(trialPeer, in.Text, func(string) ([]Attachment, error) {
		if len(in.Files) == 0 {
			return nil, nil
		}
		return []Attachment{{Name: trialFile, Bytes: []byte(trialData)}}, nil
	})
}

type trialReceipt struct {
	Mode     string `json:"mode"`
	From     string `json:"from"`
	To       string `json:"to"`
	ID       string `json:"id"`
	State    string `json:"state"`
	File     string `json:"file"`
	Bytes    int    `json:"bytes"`
	Verified bool   `json:"bytes_verified"`
}

// A host can use this short-lived command in the current chat before discovering
// a newly registered MCP server. It verifies the bytes at the other endpoint.
func firstDelivery(parent context.Context, out io.Writer) error {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	var receipt trialReceipt
	err := withTrial(ctx, func(ctx context.Context, a, b *Profile) error {
		sender, err := localClient(ctx, a, messageTools(a, true))
		if err != nil {
			return err
		}
		defer sender.Close()
		var sent SendOutput
		if err = invoke(ctx, sender, "send", SendInput{To: trialPeer, Text: "Test build ready.", Files: []string{trialFile}}, &sent); err != nil {
			return err
		}
		v, err := waitFor(ctx, sender, sent.ID)
		if err != nil {
			return err
		}
		incoming := b.log(trialSelf, 1, true)
		if len(incoming) != 1 || incoming[0].ID != sent.ID || incoming[0].State != "received" || v.To != trialPeer || v.From != trialSelf || len(v.Files) != 1 || v.Files[0].Name != trialFile || v.Files[0].SHA256 != hash([]byte(trialData)) {
			return errors.New("local receipt did not match the sample")
		}
		path := filepath.Join(b.path, "verified-sample")
		if err = b.export(sent.ID, trialFile, path); err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != trialData {
			return errors.New("received sample did not match")
		}
		receipt = trialReceipt{Mode: "local-test", From: v.From, To: v.To, ID: v.ID, State: v.State, File: trialFile, Bytes: len(data), Verified: true}
		return nil
	})
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(receipt)
}
