package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// All profiles are synthetic. Both transfer directions and MCP stay in memory.
func TestFindOvernightDirectoryCoverage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chat := identityChat(t)
		a, local := newOwned(t, "lin"), newOwned(t, "localdesk")
		must(t, chat.saveIdentity(a))
		remote, err := initProfile(t.TempDir(), "wang")
		must(t, err)
		must(t, remote.add(a.card()))
		dir := readyRemoteDirectory(t, a, remote.card(), nil)

		// The newest match is an answered question to my other computer.
		for i := range 21 {
			followPost(t, a, local, time.Now().UnixMilli()-100+int64(i), 0, "", func(e *Entry) { e.Message.Text = "Upload status" })
		}
		x, y := replyPipe(t, a, remote)
		x.via, y.via = "direct", "direct"
		q, err := a.queueSend(t.Context(), SendInput{To: "@wang", Text: "Retry upload?", WaitForReply: 1}, []byte(`{"text":"Retry upload?","wait_for_reply":1}`), true)
		must(t, err)
		deliver(t, x)
		answer, err := remote.queueDirect(t.Context(), "lin", "", "Only after a timeout.", nil, q.Message.ID)
		must(t, err)
		deliver(t, y)
		x.close()
		y.close()
		if got := runFollow(t, a, "@wang", "--questions"); got.Totals.QuestionsWithReply != 1 {
			t.Fatal("missing original answer")
		}

		// Resume in an owner-confirmed chat with yesterday's directory.
		time.Sleep(15 * time.Hour)
		fresh := reopenQuestionChat(t, a)
		if !runFollow(t, fresh, "--questions").DirectoryUnverified {
			t.Fatal("expected an expired account directory")
		}
		search := map[string]any{"text": "sent", "terms": []string{"upload"}}
		before := taskHistoryDisk(t, fresh)
		first := runFind(t, fresh, search) // compares CLI with MCP
		if !first.DirectoryUnverified || !strings.HasPrefix(first.Source, "Account directory unverified") ||
			len(first.Messages) != 20 || first.NextBefore == "" {
			t.Fatal("expected a page of local results")
		}
		for _, m := range first.Messages {
			if m.To != "localdesk" {
				t.Fatal("unverified contact returned")
			}
		}

		if !maps.Equal(before, taskHistoryDisk(t, fresh)) {
			t.Fatal("search changed the saved records")
		}
		// The directory comes back before page two. No mail or filters changed.
		dir.Synced = time.Now().UnixMilli()
		must(t, writeJSON(filepath.Join(a.owner, directoryPath), dir))
		restored := runFind(t, fresh, search)
		if restored.DirectoryUnverified || len(restored.Messages) != 20 || restored.NextBefore == "" {
			t.Fatal("expected a full page after reconnecting")
		}
		newest := restored.Messages[len(restored.Messages)-1]
		if newest.ID != q.Message.ID || newest.LatestReplyID != answer.Message.ID {
			t.Fatal("the saved cross-device question and answer should be newest")
		}
		search["before"] = first.NextBefore
		rejectFindPage(t, fresh, search, errFindCursor)

		// A new lease for the same contacts preserves a valid continuation.
		search["before"] = restored.NextBefore
		time.Sleep(time.Second)
		dir.Synced = time.Now().UnixMilli()
		must(t, writeJSON(filepath.Join(a.owner, directoryPath), dir))
		if last := runFind(t, fresh, search); len(last.Messages) != 2 || last.NextBefore != "" {
			t.Fatal("a lease refresh alone should not change the page")
		}
		time.Sleep(cloudLease)
		rejectFindPage(t, fresh, search, errFindCursor)
	})
}

func rejectFindPage(t *testing.T, p *Profile, query map[string]any, want error) {
	t.Helper()
	raw, err := json.Marshal(query)
	must(t, err)
	var out bytes.Buffer
	err = selectAgent(t.Context(), []string{"as", p.self.Name, "find"}, bytes.NewReader(raw), &out)
	if !errors.Is(err, want) || out.Len() != 0 {
		t.Fatalf("expected %v with no CLI results, got %v and %d bytes", want, err, out.Len())
	}
	client, err := probeClient(t.Context(), p)
	must(t, err)
	defer client.Close()
	if invoke(t.Context(), client, "find", query, new(History)) == nil {
		t.Fatal("MCP returned a page outside the original scope")
	}
}

// A missing directory may omit every match. Check the optional field on the
// wire, so a false flag cannot change existing responses or hide a true flag.
func TestFindDirectoryEmptyPage(t *testing.T) {
	chat := identityChat(t)
	a := newOwned(t, "author")
	must(t, chat.saveIdentity(a))
	query := map[string]any{"files": "received", "since": 100, "time_basis": "either"}
	raw, err := json.Marshal(query)
	must(t, err)
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	check := func(gap bool) {
		t.Helper()
		var out bytes.Buffer
		must(t, selectAgent(t.Context(), []string{"as", "author", "find"}, bytes.NewReader(raw), &out))
		var cli, tool map[string]any
		must(t, json.Unmarshal(out.Bytes(), &cli))
		must(t, invoke(t.Context(), client, "find", query, &tool))
		flag, present := cli["directory_unverified"]
		if !reflect.DeepEqual(cli, tool) || present != gap || gap && flag != true ||
			strings.Contains(out.String(), "Account directory unverified") != gap ||
			!reflect.DeepEqual(cli["messages"], []any{}) || strings.Contains(out.String(), `"remote"`) {
			t.Fatal("wrong directory coverage on an empty search", cli, tool)
		}
	}
	check(false)
	readyRemoteDirectory(t, a, cloudCard(t, "remote"), nil)
	check(false)
	must(t, os.Remove(filepath.Join(a.owner, directoryPath)))
	check(true)
	query["peer"] = "@remote"
	rejectFindPage(t, a, query, errBlocked)
}

// Inject each change after selecting the original scope and before the first
// mail header. Formerly ineligible contacts must be rechecked as well.
func TestFindScopeChangesDuringScan(t *testing.T) {
	a, b := localReviewers(t)
	followPost(t, a, b, 100, 110, "")
	d := readyRemoteDirectory(t, a, cloudCard(t, "remote"), nil)
	path := filepath.Join(a.owner, directoryPath)
	check := func(change func() error) {
		t.Helper()
		ctx := &receiptArrivalContext{Context: t.Context(), remaining: 2, arrive: func() { must(t, change()) }}
		got, err := a.findMail(ctx, []byte(`{"terms":["identical"]}`))
		if !errors.Is(err, errFindCursor) || !reflect.DeepEqual(got, History{}) {
			t.Fatal("expected an invalidated search with no data", err)
		}
	}
	check(func() error { return os.Remove(path) })
	check(func() error { return writeJSON(path, d) })
	for _, policy := range []string{Blocked, Free, Send} {
		check(func() error { return a.policy(b.self.Name, policy) })
	}
}
