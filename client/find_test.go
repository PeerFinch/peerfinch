package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func runFind(t *testing.T, p *Profile, query map[string]any) History {
	t.Helper()
	raw, err := json.Marshal(query)
	must(t, err)
	var buf bytes.Buffer
	must(t, selectAgent(t.Context(), []string{"as", p.self.Name, "find"}, bytes.NewReader(raw), &buf))
	if strings.Contains(buf.String(), "PRIVATE_") {
		t.Fatal("unrelated payload in search")
	}
	var h History
	must(t, json.Unmarshal(buf.Bytes(), &h))
	if h.Messages == nil || h.Source == "" {
		t.Fatal("missing result fields")
	}
	s, err := probeClient(t.Context(), p)
	must(t, err)
	defer s.Close()
	var m History
	must(t, invoke(t.Context(), s, "find", query, &m))
	if !reflect.DeepEqual(h, m) {
		t.Fatal("MCP and CLI search differ")
	}
	return h
}

func TestFindOlderMessagesAndFiles(t *testing.T) {
	f := localChecks(t)
	a, b, c := f.a, f.b, newOwned(t, "third")
	ownName(t, b, "复核")
	ownName(t, c, "复核")
	receive := func(peer *Profile, at int64, text string) string {
		return storePageEntry(t, a, "inbox", Entry{PeerFingerprint: hash(peer.card().Key), State: "received", ReceivedAt: at, Message: Message{ID: randomID(), From: peer.self.Name, To: a.self.Name, Created: 1, Text: text, Files: []Attachment{{Name: "PRIVATE_DO_NOT_SHOW.txt", Bytes: []byte("PRIVATE_FILE")}}}})
	}
	id := receive(c, 100, "没跑完，今天还发版吗？")
	other := receive(b, 101, "上线前看一下？")
	for i := range 51 {
		receive(b, int64(i+102), "PRIVATE_FAST_PROGRESS")
	}
	q := map[string]any{"terms": []string{"上线", "发版"}, "since": 100, "until": 102}
	match := runFind(t, a, q)
	if len(match.Messages) != 2 || match.Messages[0].ID != id || match.Messages[1].ID != other || match.NextBefore != "" ||
		match.Messages[0].DisplayName != "复核" || match.Messages[1].DisplayName != "复核" ||
		match.Messages[0].From == match.Messages[1].From || match.Messages[0].Created != 100 || len(match.Messages[0].Files) > 0 {
		t.Fatal("lost an older result or merged repeated aliases", match)
	}
	q["since"] = 101
	if got := runFind(t, a, q).Messages; len(got) != 1 || got[0].ID != other {
		t.Fatal("time window", got)
	}
	q["until"] = 103
	q["peer"] = "@third"
	if len(runFind(t, a, q).Messages) != 0 {
		t.Fatal("crossed contact or time")
	}
	q["peer"] = "复核"
	input, _ := json.Marshal(q)
	if _, err := a.findMail(t.Context(), input); !errors.Is(err, errAmbiguous) {
		t.Fatal("merged repeated aliases", err)
	}
	// A literal file search returns only matching names in that envelope.
	file := storePageEntry(t, a, "sent", Entry{State: "delivered", PeerFingerprint: hash(b.card().Key), Message: Message{
		ID: randomID(), From: a.self.Name, To: b.self.Name, Created: 120, Text: "PRIVATE_NOTE", Files: []Attachment{
			{Name: "Café-1.txt", Bytes: []byte("PRIVATE_1")},
			{Name: "PRIVATE_2.txt", Bytes: []byte("PRIVATE_2")},
		},
	}})
	files := runFind(t, a, map[string]any{"files": "sent", "terms": []string{"CAFE\u0301"}})
	if len(files.Messages) != 1 || files.Messages[0].ID != file || files.Messages[0].Text != "" || len(files.Messages[0].Files) != 1 || files.Messages[0].Files[0].Name != "Café-1.txt" {
		t.Fatal("file projection")
	}
	if len(runFind(t, a, map[string]any{"files": "received", "terms": []string{"Café"}}).Messages) != 0 {
		t.Fatal("search direction")
	}
	if len(runFind(t, a, map[string]any{"terms": []string{"PRIVATE_DO_NOT_SHOW.txt"}}).Messages) != 0 {
		t.Fatal("searched filenames as text")
	}
	must(t, a.policy(b.self.Name, Blocked))
	if len(runFind(t, a, map[string]any{"files": "sent"}).Messages) != 0 || len(runFind(t, a, map[string]any{"terms": []string{"上线"}}).Messages) != 0 {
		t.Fatal("blocked contact")
	}
}

func TestFindCursorScope(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	save := func(i int) string {
		return storePageEntry(t, a, "inbox", Entry{State: "received", PeerFingerprint: hash(b.card().Key), ReceivedAt: 100,
			Message: Message{ID: fmt.Sprintf("%032x", i+1), Created: 1, From: b.self.Name, To: a.self.Name, Text: "release? on Friday"}})
	}
	for i := range 41 {
		save(i)
	}
	first := runFind(t, a, map[string]any{"terms": []string{"release?"}})
	if first.NextBefore == "" || len(first.Messages) != 20 {
		t.Fatal("expected a previous page")
	}
	save(99)
	seen := map[string]bool{}
	pages := 0
	for page := first; ; page = runFind(t, a, map[string]any{"terms": []string{"release?"}, "before": page.NextBefore}) {
		pages++
		for _, v := range page.Messages {
			if seen[v.ID] {
				t.Fatal("duplicate")
			}
			seen[v.ID] = true
		}
		if page.NextBefore == "" {
			break
		}
	}
	if pages != 3 || len(seen) != 41 {
		t.Fatal(pages, len(seen))
	}
	for _, q := range []map[string]any{{"terms": []string{"release"}}, {"terms": []string{"release?"}, "since": 1}, {"terms": []string{"release?"}, "peer": "@" + b.self.Name}, {"files": "sent"}} {
		q["before"] = first.NextBefore
		raw, _ := json.Marshal(q)
		if _, err := a.findMail(t.Context(), raw); !errors.Is(err, errFindCursor) {
			t.Fatal("crossed filters", err)
		}
	}
}

func TestFindOptionsAndIdentity(t *testing.T) {
	target := identityChat(t)
	p := newOwned(t, "dev")
	other := newOwned(t, "test")
	ctx := t.Context()
	input := []byte(`{"terms":["help"]}`)
	if _, err := p.findMail(ctx, input); !errors.Is(err, errFollowIdentity) {
		t.Fatal("unbound", err)
	}
	must(t, target.saveIdentity(p))
	if _, err := other.findMail(ctx, input); !errors.Is(err, errChatConflict) {
		t.Fatal("other profile", err)
	}
	s, err := probeClient(ctx, p)
	must(t, err)
	defer s.Close()
	for _, raw := range []string{`{}`, `{"terms":[]}`, `{"files":"sent","terms":null}`, `{"files":"sent","terms":[]}`, `{"terms":["foo",null]}`, `{"terms":[" "]}`, `{"files":"sent","since":0}`, `{"files":"none"}`, `{"files":"sent","peer":""}`, `{"files":"sent","before":""}`, `{"terms":["A"],"until":1,"since":1}`, `{"terms":["a","b","c","d","e","f","g"]}`, `{"files":"received","after":"x"}`, `{"terms":["x"],"FILES":"sent"}`, `{"terms":["x"],"files":null}`, `{"files":"sent","until":-1}`} {
		var buf bytes.Buffer
		if err := p.findCommand(ctx, strings.NewReader(raw), &buf); err == nil || buf.Len() != 0 {
			t.Fatal("CLI widened", raw)
		}
		var args map[string]any
		must(t, json.Unmarshal([]byte(raw), &args))
		if invoke(ctx, s, "find", args, new(History)) == nil {
			t.Fatal("MCP widened", raw)
		}
	}
	for _, bad := range []string{`{"files":"sent","files":"received"}`, `{"files":"sent"} {}`, `{"files":"received"`, `{"terms":["` + strings.Repeat("a", 129) + `"]}`, strings.Repeat(" ", maxFindInput) + `{"files":"sent"}`} {
		if _, err := parseFind([]byte(bad)); !errors.Is(err, errFindInput) {
			t.Fatal("bad filters accepted")
		}
	}
	dead, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := p.findMail(dead, input); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestFindAfterOvernightShutdown(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	const midnight int64 = 1798646400000
	const hour = int64(3600000)
	save := func(sender, receipt int64) string {
		return storePageEntry(t, a, "inbox", Entry{State: "received", ReceivedAt: receipt, PeerFingerprint: hash(b.card().Key), Message: Message{ID: randomID(), Created: sender, From: b.self.Name, To: a.self.Name, Text: "上线吗？", Files: []Attachment{{Name: "release.md", Bytes: []byte("PRIVATE_BODY")}}}})
	}
	late := save(midnight-1, midnight+8*hour)
	normal := save(midnight-2*hour, midnight-1)
	clockAhead := save(midnight+1, midnight-hour)
	save(midnight, midnight)
	save(0, midnight+1)
	query := func(basis string, files bool) []View {
		q := map[string]any{"since": midnight - 24*hour, "until": midnight}
		if basis != "" {
			q["time_basis"] = basis
		}
		if files {
			q["files"] = "received"
		} else {
			q["terms"] = []string{"上线"}
		}
		return runFind(t, a, q).Messages
	}
	for _, files := range []bool{false, true} {
		if v := query("", files); len(v) != 2 || v[0].ID != clockAhead || v[1].ID != normal {
			t.Fatal("receipt time", len(v))
		}
		v := query("sender", files)
		if len(v) != 2 || v[0].ID != normal || v[1].ID != late {
			t.Fatal("written before shutdown", len(v))
		}
		m := v[1]
		if m.SenderCreated != midnight-1 || m.Created != midnight+8*hour || m.ReceivedAt != m.Created {
			t.Fatal("lost clock distinction")
		}
		if files && (m.Text != "" || len(m.Files) != 1) || !files && len(m.Files) != 0 {
			t.Fatal("mixed modes")
		}
		if v := query("either", files); len(v) != 3 || v[0].ID != clockAhead || v[1].ID != normal || v[2].ID != late {
			t.Fatal("union, ordered by receipt, once each", len(v))
		}
	}
	for _, raw := range []string{`{"files":"sent","time_basis":"sender","since":1}`, `{"files":"received","time_basis":"other","since":1}`, `{"terms":["a"],"time_basis":"either"}`, `{"terms":["a"],"time_basis":"","since":1}`} {
		if _, err := parseFind([]byte(raw)); err == nil {
			t.Fatal("ambiguous clock accepted")
		}
	}
}
