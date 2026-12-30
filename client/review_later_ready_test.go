package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

// A contact can be on a different page from its handoffs. A saved pickup
// still has next=review_pickup, so only a ready phase means uncollected.
func TestReviewLaterReadyAcrossPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, first := laterPair(t)
		entryHost(t, "")
		ownName(t, f.a, "Settlement")
		old := []string{first}
		for range followPageSize {
			old = append(old, previousReview(t, f))
		}
		time.Sleep(47 * time.Hour)
		entryHost(t, entryA)
		previous := map[string]string{}
		for _, id := range old {
			q := laterOK(t, "question_left", "NO_EXPORT overnight", leaveArgs(f.b.self.Name, id)...)
			previous[q.Question] = id
			time.Sleep(time.Second)
		}
		time.Sleep(10 * time.Hour)
		entryHost(t, entryB)
		tool, err := probeClient(t.Context(), f.b)
		must(t, err)
		defer tool.Close()
		read := func(cursor string) followResult {
			args := []string{"as", f.b.self.Name, "follow-up"}
			input := map[string]any{}
			if cursor != "" {
				args = append(args, "--after", cursor)
				input["after"] = cursor
			}
			var out bytes.Buffer
			must(t, selectAgent(t.Context(), args, nil, &out))
			if bytes.Contains(out.Bytes(), []byte("NO_EXPORT")) {
				t.Fatal("exposed body")
			}
			var cli, viaMCP followResult
			must(t, json.Unmarshal(out.Bytes(), &cli))
			must(t, invoke(t.Context(), tool, "follow_up", input, &viaMCP))
			if !reflect.DeepEqual(cli, viaMCP) {
				t.Fatal("CLI/MCP mismatch")
			}
			return cli
		}
		a := read("")
		if a.NextAfter == "" || len(a.Reviews) != followPageSize || len(a.Contacts) != 1 ||
			a.Contacts[0].Peer != f.a.self.Name || a.Contacts[0].DisplayName != "Settlement" {
			t.Fatal("missing first page")
		}
		b := read(a.NextAfter)
		if b.NextAfter != "" || len(b.Reviews) != 1 || len(b.Contacts) != 0 || a.Totals != b.Totals {
			t.Fatal("wrong remaining page")
		}
		t.Logf("reviews %d+%d, contacts %d+%d", len(a.Reviews), len(b.Reviews), len(a.Contacts), len(b.Contacts))
		all := laterOK(t, "multiple_matches", "", "later")
		if len(all.Options) != len(previous) {
			t.Fatal("missing metadata")
		}
		expires := map[string]int64{}
		for _, row := range all.Options {
			if row.Pickup != "question_ready" || row.SharedAlias != "Settlement" || row.Question == "" ||
				row.Peer != f.a.self.Name || previous[row.Question] != row.Previous {
				t.Fatal("wrong metadata")
			}
			expires[row.Question] = row.Expires
		}
		for _, page := range []followResult{a, b} {
			for _, row := range page.Reviews {
				if !row.LocalHandoff || row.Peer != f.a.self.Name || row.Phase != "question_ready" ||
					row.Next != "review_pickup" || row.Expires != expires[row.Question] || row.Expires <= time.Now().UnixMilli() {
					t.Fatal("wrong pending handoff")
				}
				delete(expires, row.Question)
			}
		}
		if len(expires) != 0 {
			t.Fatal("missing review")
		}
		picked := b.Reviews[0].Question
		must(t, reviewLaterCommand(t.Context(), takeArgs(picked), nil, io.Discard))
		_, err = f.b.followUp(t.Context(), followInput{After: messageRef(a.NextAfter)})
		if !errors.Is(err, errFollowCursor) {
			t.Fatal("changed queue kept old cursor")
		}
		updated := read("")
		if len(updated.Reviews) == 0 || updated.Reviews[0].Question != picked || updated.Reviews[0].Phase != "question_received" ||
			updated.Reviews[0].Next != "review_pickup" {
			t.Fatal("picked row misclassified")
		}
		meta := laterOK(t, "multiple_matches", "", "later")
		n := 0
		for _, r := range meta.Options {
			if r.Pickup == "question_ready" {
				n++
			}
		}
		if n != followPageSize || len(meta.Options) != len(previous) {
			t.Fatal("wrong remaining items")
		}
		t.Logf("after one pickup, %d metadata rows, %d uncollected, stale cursor rejected", len(meta.Options), n)
		time.Sleep(15 * time.Hour)
		if expired := read(""); len(expired.Reviews) != 0 {
			t.Fatal("expired rows still visible")
		}
	})
}
