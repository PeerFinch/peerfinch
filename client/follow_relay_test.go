package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// startPack records the wait through transfer.state before it aborts the
// attempt. A pending file must not hide another contact's saved reply.
func TestFollowUpRelayWaitAfterRestart(t *testing.T) {
	target := identityChat(t)
	a, b := newOwned(t, "writer"), newOwned(t, "editor")
	must(t, target.saveIdentity(a))
	q := followPost(t, a, b, 100, 0, "")
	reply := followPost(t, a, b, 110, 120, q)
	remote, err := initProfile(t.TempDir(), "tester")
	must(t, err)
	must(t, a.add(remote.card()))
	c, err := a.get(remote.self.Name)
	must(t, err)
	const file = "NO_EXPORT.zip"
	must(t, os.WriteFile(filepath.Join(a.path, "share", file), []byte("snapshot"), 0600))
	e, err := a.queue(c.Name, "NO_EXPORT caption", []string{file})
	must(t, err)
	tx := transfer{p: a, peer: c}
	f := frame{Type: "ready", ID: e.Message.ID, Digest: e.Digest}
	for _, state := range []string{"awaiting_relay", "awaiting_relay_permission", "awaiting_relay_retry", "awaiting_relay_update", "awaiting_top_up"} {
		t.Run(state, func(t *testing.T) {
			must(t, tx.state(f, state))
			p, err := namedProfile(a.self.Name)
			must(t, err)
			receipt, err := p.sentHistory(c.Name, f.ID)
			must(t, err)
			if len(receipt.Messages) != 1 || receipt.Messages[0].State != state {
				t.Fatal("lost persisted wait")
			}
			sent := p.file("sent", f.ID)
			queued := p.file("outbox", f.ID)
			before, queue := reviewBytes(t, sent), reviewBytes(t, queued)
			got := runFollow(t, p)
			if got.Totals.Unconfirmed != 1 || got.Totals.Sent != 1 || got.Totals.Received != 1 ||
				len(got.RepliedSends) != 1 || got.RepliedSends[0].LastReply != reply ||
				len(got.Deliveries) != 1 || got.Deliveries[0].ID != f.ID || got.Deliveries[0].State != state ||
				got.Deliveries[0].Next != "check_delivery" {
				t.Fatal("relay wait obscured local progress", got)
			}
			session, err := probeClient(t.Context(), p)
			must(t, err)
			defer session.Close()
			var tool followResult
			must(t, invoke(t.Context(), session, "follow_up", map[string]any{}, &tool))
			if !reflect.DeepEqual(got, tool) {
				t.Fatal("CLI and MCP disagree")
			}
			files := runFind(t, p, map[string]any{"files": "sent", "terms": []string{file}})
			if len(files.Messages) != 1 || files.Messages[0].ID != f.ID || files.Messages[0].State != state || files.Messages[0].Text != "" {
				t.Fatal("file lookup lost original wait")
			}
			if !bytes.Equal(before, reviewBytes(t, sent)) || !bytes.Equal(queue, reviewBytes(t, queued)) || p.running() {
				t.Fatal("read changed pending delivery")
			}
		})
	}

	// Keep unknown states distinct from supported relay waits.
	must(t, tx.state(f, "awaiting_unknown"))
	if _, err := a.followUp(t.Context(), followInput{}); !errors.Is(err, errFollowData) {
		t.Fatal("unrecognized transfer state", err)
	}
}
