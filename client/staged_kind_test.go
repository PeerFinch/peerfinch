//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStagedKindApprovedOriginalAndReplies(t *testing.T) {
	f, sha := stagedWaitFixture(t)
	ctx := t.Context()
	peer := "@" + f.b.self.Name
	const text = "One write per booking?"
	// No old reader needs the marker to verify or approve a sent entry.
	must(t, f.a.policy(f.b.self.Name, Send))
	ask := func() checkToolOutput {
		t.Helper()
		var out bytes.Buffer
		must(t, f.a.checkCommand(ctx, []string{peer, "staged", "ask", "--approved"},
			strings.NewReader(`{"files":["sample.txt"],"text":"`+text+`"}`), &out))
		var receipt checkToolOutput
		must(t, json.Unmarshal(out.Bytes(), &receipt))
		return receipt
	}
	first := ask()
	id := first.ID
	if again := ask(); first.State != "awaiting_owner" || !again.Reused || again.ID != id {
		t.Fatal("approval or retry bypassed", first, again)
	}
	if status, err := f.b.checkStatus(ctx, "@"+f.a.self.Name, "", 0); err != nil || len(status.Checks) != 0 {
		t.Fatal("marker alone disclosed a question", status, err)
	}
	path, err := f.a.stagedCheckPath(id, false)
	must(t, err)
	var stamp string
	must(t, exchangeRecord(path, 128, &stamp))
	if !validHash.MatchString(stamp) || stamp == sha {
		t.Fatal("marker must contain only a local stamp")
	}
	var e Entry
	must(t, readJSON(f.a.file("sent", id), &e))
	if e.Message.Check == nil || e.Message.Check.Version != (checkPair{tag: e.Message.Check.Pair}).label(sha) {
		t.Fatal("ordinary version binding changed")
	}
	for _, name := range []string{path, f.a.file("sent", id), f.a.file("outbox", id), f.a.file("pending", id)} {
		raw, err := os.ReadFile(name)
		must(t, err)
		for _, forbidden := range []string{sha, "NO_EXPORT", "sample.txt", `"staged"`, `"stagedAsk"`} {
			if bytes.Contains(raw, []byte(forbidden)) {
				t.Fatal("local detail leaked to a durable message or marker")
			}
		}
	}
	must(t, f.a.decide(id, "approve"))
	deliver(t, f.x)
	must(t, f.a.policy(f.b.self.Name, Free))
	q := f.ask(t, text, hash([]byte("ordinary")))
	ids := []string{id, q.Message.ID}
	for _, mode := range []string{"stream", "saved"} {
		page, _, err := f.b.previewPage(alertOptions{Mode: mode, Names: "on", Preview: "text"}, ids, mode == "saved")
		if err != nil || len(page.Messages) != 2 || page.Messages[0].CheckRef != nil || page.Messages[1].CheckRef != nil {
			t.Fatal("display-only preview exposed a reference", mode, err)
		}
	}
	b := bindCheckChat(t, f.b, testChatID)
	b.state.Names = "off"
	if page, raw := readCheckPreview(t, b, ids...); len(page.Messages) != 2 || strings.Contains(raw, "check_ref") || strings.Contains(raw, `"staged"`) {
		t.Fatal("unnamed preview disclosed a reference", raw)
	}
	b.state.Names = "on"
	verify := func(chat *taskTestChat, role string, receipts []string) {
		t.Helper()
		wantPeer := f.a.self.Name
		if role == "asker" {
			wantPeer = f.b.self.Name
		}
		page, raw := readCheckPreview(t, chat, receipts...)
		if len(page.Messages) != 2 || strings.Count(raw, `"staged":true`) != 1 || strings.Contains(raw, `"staged":false`) {
			t.Fatal("wrong marker count", raw)
		}
		view, err := chat.Profile.runCheckTool(ctx, checkToolInput{Op: "status", Peer: wantPeer})
		must(t, err)
		if view.Checks == nil || len(*view.Checks) != 2 {
			t.Fatal("missing questions", view)
		}
		for i, m := range page.Messages {
			expected := previewCheckRef{Role: role, QuestionID: ids[i], Staged: i == 0}
			if role == "asker" {
				expected.ReplyID = receipts[i]
			}
			if m.CheckRef == nil || *m.CheckRef != expected {
				t.Fatal("wrong reference", m)
			}
		}
		for _, row := range *view.Checks {
			if row.Role != role || row.Staged != (row.ID == id) {
				t.Fatal("status classified a different question", row)
			}
		}
	}
	verify(b, "reviewer", ids)
	// No version is carried by an unverified answer. Only the original
	// validated question can establish its kind.
	var replies []string
	for _, qid := range ids {
		r, err := f.b.writeCheck(ctx, "@"+f.a.self.Name, "reply", qid, checkInput{Verdict: "unverified", Text: "Cannot confirm."})
		must(t, err)
		replies = append(replies, r.Message.ID)
		deliver(t, f.y)
	}
	a := bindCheckChat(t, f.a, "11111111-aabb-1111-2233-0123456789ab")
	verify(a, "asker", replies)
	if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
		t.Fatal("ordinary check, retry or answer added a marker", err)
	}
	must(t, os.Remove(path))
	if again := ask(); !again.Reused || again.ID != id {
		t.Fatal("older saved check was republished", again)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("retry tagged an old question", err)
	}
	page, raw := readCheckPreview(t, a, replies[0])
	if len(page.Messages) != 1 || page.Messages[0].CheckRef == nil || strings.Contains(raw, `"staged"`) {
		t.Fatal("missing marker broke or classified a saved answer", raw)
	}
}

func TestStagedKindPrivateBindingAndFallback(t *testing.T) {
	f := localChecks(t)
	ctx := t.Context()
	peer := "@" + f.a.self.Name
	in := checkInput{requireChat: true, stagedAsk: true, SHA256: hash([]byte("review")), Text: "Check this."}
	q, err := f.a.writeCheck(ctx, "@"+f.b.self.Name, "ask", "", in)
	must(t, err)
	deliver(t, f.x)
	id := q.Message.ID
	path, err := f.a.stagedCheckPath(id, false)
	must(t, err)
	stamp, err := os.ReadFile(path)
	must(t, err)
	b := bindCheckChat(t, f.b, testChatID)
	expect := func(marked bool) {
		t.Helper()
		page, _ := readCheckPreview(t, b, id)
		if len(page.Messages) != 1 || page.Messages[0].CheckRef == nil || page.Messages[0].CheckRef.Staged != marked {
			t.Fatal("wrong preview fallback", page)
		}
		view, err := f.b.checkStatus(ctx, peer, "", 0)
		if err != nil || len(view.Checks) != 1 || view.Checks[0].Staged != marked {
			t.Fatal("wrong status fallback", view, err)
		}
	}
	expect(true)
	must(t, writeJSON(path, hash([]byte("wrong question"))))
	expect(false)
	must(t, os.WriteFile(path, []byte("{"), 0600))
	expect(false)
	must(t, os.WriteFile(path, stamp, 0600))
	account, err := loadOwner(f.a.owner)
	must(t, err)
	original := account.ID
	account.ID = randomID()
	must(t, account.save(f.a.owner))
	expect(false)
	account.ID = original
	must(t, account.save(f.a.owner))
	// Alter the local record and recompute a valid ordinary digest.
	// Neither a matching id nor the same version is sufficient.
	inbox := f.b.file("inbox", id)
	var changed Entry
	must(t, readJSON(inbox, &changed))
	before := changed
	changed.Message.Text = "Check this staged request."
	body, err := json.Marshal(changed.Message)
	must(t, err)
	changed.Digest = hash(body)
	must(t, writeJSON(inbox, changed))
	expect(false)
	must(t, writeJSON(inbox, before))
	must(t, f.a.policy(f.b.self.Name, Blocked))
	expect(false)
	must(t, f.a.policy(f.b.self.Name, Free))
	expect(true)
	must(t, os.Rename(path, path+".saved"))
	if os.Symlink(path+".saved", path) == nil {
		expect(false)
		must(t, os.Remove(path))
	}
	must(t, os.Mkdir(path, 0700))
	expect(false)
}

func TestStagedKindPublicationRollback(t *testing.T) {
	f := localChecks(t)
	ctx := t.Context()
	peer := "@" + f.b.self.Name
	in := checkInput{requireChat: true, stagedAsk: true, Text: "One write?", SHA256: hash([]byte("review"))}
	dir := filepath.Join(f.a.owner, stagedCheckFolder)
	outbox := filepath.Join(f.a.path, "outbox")
	must(t, os.Rename(outbox, outbox+".saved"))
	must(t, os.WriteFile(outbox, nil, 0600))
	if _, err := f.a.writeCheck(ctx, peer, "ask", "", in); err == nil {
		t.Fatal("publication succeeded with a blocked outbox")
	}
	for _, folder := range []string{dir, filepath.Join(f.a.path, "sent")} {
		if entries, err := os.ReadDir(folder); err != nil || len(entries) != 0 {
			t.Fatal("failed publication left metadata or sent history", err)
		}
	}
	must(t, os.Remove(outbox))
	must(t, os.Rename(outbox+".saved", outbox))
	must(t, os.Remove(dir))
	must(t, os.WriteFile(dir, nil, 0600))
	if _, err := f.a.writeCheck(ctx, peer, "ask", "", in); !errors.Is(err, errStagedRecord) || len(names(outbox)) != 0 {
		t.Fatal("unrecorded staged ask published", err)
	}
	in.stagedAsk = false
	q, err := f.a.writeCheck(ctx, peer, "ask", "", in)
	must(t, err)
	deliver(t, f.x)
	in.stagedAsk = true
	retry, err := f.a.writeCheck(ctx, peer, "ask", "", in)
	if err != nil || !retry.reused || retry.Message.ID != q.Message.ID {
		t.Fatal("ordinary check or existing receipt depended on the marker folder", err)
	}
	for _, field := range []string{"staged", "stagedAsk", "staged_ask"} {
		body := `"sha256":"` + in.SHA256 + `","text":"test","` + field + `":true}`
		if _, err := parseCheckTool([]byte(`{"op":"ask","peer":"reviewer",` + body)); err == nil {
			t.Fatal("MCP accepted private origin", field)
		}
		if err := f.a.checkCommand(ctx, []string{peer, "ask"}, strings.NewReader("{"+body), io.Discard); !errors.Is(err, errCheckInput) {
			t.Fatal("CLI accepted private origin", field, err)
		}
	}
}

// The marker follows saved history, not queue state. An old writer may
// cancel or lose a queued send without knowing how this client classifies it.
func TestStagedKindNeverRestoresDelivery(t *testing.T) {
	for _, state := range []string{"cancelled", "interrupted"} {
		t.Run(state, func(t *testing.T) {
			f := localChecks(t)
			ctx, peer := t.Context(), "@"+f.b.self.Name
			in := checkInput{requireChat: true, stagedAsk: true, SHA256: hash([]byte("staged")), Text: "Publish?"}
			q, err := f.a.writeCheck(ctx, peer, "ask", "", in)
			must(t, err)
			if state == "cancelled" {
				must(t, f.a.cancel(q.Message.ID))
			} else {
				must(t, os.Remove(f.a.file("outbox", q.Message.ID)))
			}
			got, err := f.a.checkStatus(ctx, peer, "", 0)
			if err != nil || len(got.Checks) != 1 || !got.Checks[0].Staged || got.Checks[0].State != state {
				t.Fatal("marker changed delivery state", got, err)
			}
			again, err := f.a.writeCheck(ctx, peer, "ask", "", in)
			if state == "cancelled" && (err != nil || !again.reused || again.Message.ID != q.Message.ID) || state == "interrupted" && !errors.Is(err, errCheckStopped) {
				t.Fatal("stale request recreated", err)
			}
			deliver(t, f.x)
			if got, err := f.b.checkStatus(ctx, "@"+f.a.self.Name, "", 0); err != nil || len(got.Checks) != 0 {
				t.Fatal("undelivered question disclosed", got, err)
			}
		})
	}
}
