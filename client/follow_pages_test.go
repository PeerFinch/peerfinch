package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Only the ordinary CLI dispatcher and in-memory MCP tools create or
// transition records. All sends start under the sender's approval policy.
func TestFollowUpTaskAndFilePages(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("PEERFINCH_CONNECT", "http://127.0.0.1:1")
	t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", "http://127.0.0.1:1")
	ctx := t.Context()
	run := func(args ...string) []byte {
		t.Helper()
		var out bytes.Buffer
		must(t, selectAgent(ctx, args, nil, &out))
		return out.Bytes()
	}
	var self struct {
		Share string `json:"share_directory"`
	}
	must(t, json.Unmarshal(run("join", "lead"), &self))
	run("join", "worker")
	run("join", "other")
	run("as", "lead", "policy", "worker", "send")
	run("as", "lead", "policy", "other", "send")
	must(t, os.WriteFile(filepath.Join(self.Share, "SYNTHETIC.txt"), []byte("SYNTHETIC file contents"), 0600))
	a, err := namedProfile("lead")
	must(t, err)
	client, err := probeClient(ctx, a)
	must(t, err)
	defer client.Close()
	read := func(peer, cursor string) followResult {
		t.Helper()
		args := []string{"as", "lead", "follow-up"}
		input := map[string]any{}
		if peer != "" {
			args = append(args, peer)
			input["peer"] = peer
		}
		if cursor != "" {
			args = append(args, "--after", cursor)
			input["after"] = cursor
		}
		body := run(args...)
		if bytes.Contains(body, []byte("SYNTHETIC")) {
			t.Fatal("payload in CLI snapshot")
		}
		var cli, tool followResult
		must(t, json.Unmarshal(body, &cli))
		must(t, invoke(ctx, client, "follow_up", input, &tool))
		if !reflect.DeepEqual(cli, tool) {
			t.Fatal("CLI and MCP disagree")
		}
		return cli
	}
	const n = 13
	pending := map[string]bool{}
	tasks := map[string]bool{}
	var denied string
	for i := range n {
		var send SendOutput
		must(t, invoke(ctx, client, "send", map[string]any{"to": "@worker", "text": fmt.Sprintf("SYNTHETIC %d", i), "files": []string{"SYNTHETIC.txt"}}, &send))
		if send.State != "awaiting_owner" {
			t.Fatal("did not respect send policy")
		}
		pending[send.ID] = true
		denied = send.ID
		var task privateTaskChange
		must(t, invoke(ctx, client, "task", map[string]any{"peer": "@worker", "task": map[string]any{"op": "assign", "text": fmt.Sprintf("SYNTHETIC task %d", i)}}, &task))
		if len(task.Deliveries) != 1 || task.Deliveries[0].State != "awaiting_owner" {
			t.Fatal("task did not respect send policy")
		}
		tasks[task.TaskID] = true
	}
	var other SendOutput
	must(t, invoke(ctx, client, "send", map[string]any{"to": "@other", "text": "SYNTHETIC other"}, &other))
	first := read("@worker", "")
	if first.NextAfter == "" || len(first.Tasks) != 12 || len(first.Deliveries) != 12 || first.Totals.Unconfirmed != n || first.Totals.Sent != 0 || first.Totals.Contacts != 1 || first.Totals.Tasks != n {
		t.Fatal("first page changed IDs, role, delivery or privacy scope", first.Totals)
	}
	second := read("@worker", first.NextAfter)
	if second.NextAfter != "" || len(second.Tasks) != 1 || len(second.Deliveries) != 1 || len(second.Contacts) != 0 || second.Totals != first.Totals {
		t.Fatal("wrong second page", second.Totals)
	}
	for _, page := range []followResult{first, second} {
		for _, r := range page.Tasks {
			if !tasks[r.ID] || r.Peer != "worker" || r.Role != "leader" || r.Kind != "private_task" || r.Next != "review_approval" {
				t.Fatal("unrelated or duplicate task")
			}
			delete(tasks, r.ID)
		}
		for _, d := range page.Deliveries {
			if !pending[d.ID] || d.Peer != "worker" || d.Files != 1 || d.Next != "review_approval" {
				t.Fatal("unrelated or duplicate delivery")
			}
			delete(pending, d.ID)
		}
	}
	if len(tasks)+len(pending) != 0 {
		t.Fatal("missing task or delivery")
	}
	if otherPage := read("@other", ""); otherPage.Totals.Tasks != 0 || otherPage.Totals.Unconfirmed != 1 || otherPage.Deliveries[0].ID != other.ID {
		t.Fatal("crossed contacts")
	}
	run("as", "lead", "deny", denied)
	fresh := read("@worker", "")
	if fresh.Totals.Stopped != 1 || fresh.Totals.Sent != 0 || fresh.Totals.Unconfirmed != n-1 {
		t.Fatal("denied drafts treated as sent", fresh.Totals)
	}
	for _, bad := range []map[string]any{
		{"peer": "@worker", "after": first.NextAfter},
		{"peer": "@other", "after": fresh.NextAfter},
		{"peer": "@worker", "after": ""},
		{"peer": "@worker", "after": nil},
		{"peer": "", "after": fresh.NextAfter},
		{"peer": "@worker", "since": 0},
	} {
		var v followResult
		if invoke(ctx, client, "follow_up", bad, &v) == nil {
			t.Fatal("invalid filter widened the query", bad)
		}
	}
	run("as", "lead", "policy", "worker", "blocked")
	if v := read("", ""); v.Totals.Contacts != 1 || v.Totals.Tasks != 0 || v.Totals.Deliveries != 1 || v.Contacts[0].Peer != "other" {
		t.Fatal("blocked work remained visible", v.Totals)
	}
}
