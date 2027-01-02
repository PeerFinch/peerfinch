package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func draftTitleJSON(t *testing.T, title string) string {
	t.Helper()
	raw, err := json.Marshal(title)
	must(t, err)
	return strings.TrimSuffix(draftTestInput, "}") + `,"title":` + string(raw) + "}"
}

func runTitledDraft(t *testing.T, p *Profile, id, op, input string) privateDraftResult {
	t.Helper()
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), []string{"as", p.self.Name, "task", "@lin", "--draft", id, op, "--approved"}, strings.NewReader(input), &out))
	var r privateDraftResult
	must(t, json.Unmarshal(out.Bytes(), &r))
	var keys historyFields
	must(t, json.Unmarshal(out.Bytes(), &keys))
	if r.TaskID != id || r.Peer != "lin" || op != "open" && (keys["title"] != nil || keys["text"] != nil || keys["evidence"] != nil || keys["request_id"] != nil) {
		t.Fatal("unexpected draft response", op)
	}
	return r
}

func TestPrivateDraftTitleValidation(t *testing.T) {
	id := randomID()
	for _, title := range []string{"周六备选 · 北门", "版本　B", "Cafe\u0301  #2 <A>", "☀️ 晴天", strings.Repeat("稿", 40)} {
		d, err := readPrivateDraft(strings.NewReader(draftTitleJSON(t, title)), "lin", id)
		if err != nil || d.Title != title {
			t.Fatal("changed or rejected the exact title", err)
		}
	}
	// The optional label has its own limit. It never takes space from the
	// two fields that will go into a separately authorized completion.
	limit := `{"text":"` + strings.Repeat("a", 8191) + `","evidence":"b","title":"` + strings.Repeat("稿", 40) + `"}`
	_, err := readPrivateDraft(strings.NewReader(limit), "lin", id)
	must(t, err)
	for _, title := range []string{"", " ", " title", "title ", "a\nb", "a\rb", "a\tb", "a\u0085b", "a\u2028b", "a\u2029b", "a\u0000b", "a\u202eb", "\u200b", "\u0301", strings.Repeat("稿", 41)} {
		if _, err := readPrivateDraft(strings.NewReader(draftTitleJSON(t, title)), "lin", id); !errors.Is(err, errPrivateDraftTitle) {
			t.Fatal("invalid local label accepted")
		}
	}
	for _, suffix := range []string{`"title":null`, `"title":1`, `"Title":"local"`, `"title":"x","title":"x"`, `"title":"\ud800"`} {
		raw := strings.TrimSuffix(draftTestInput, "}") + "," + suffix + "}"
		if _, err := readPrivateDraft(strings.NewReader(raw), "lin", id); err == nil {
			t.Fatal("invalid title field accepted")
		}
	}
}

// Construct both pre-title files in their original field order and sign
// the old JSON, independently of the current record and index serializers.
func TestPrivateDraftTitleReadsOriginalSignedRecords(t *testing.T) {
	a, b, post := draftTestPair(t, true)
	id := post.TaskID
	g, err := b.privateChannel("lin")
	must(t, err)
	var grant dispatchGrant
	must(t, readJSON(b.dispatchPath(g.latest.Header.ID, id), &grant))
	var old struct {
		Text         string `json:"text"`
		Evidence     string `json:"evidence"`
		Created      int64  `json:"created_at"`
		Expires      int64  `json:"expires_at"`
		GrantExpires int64  `json:"grant_expires_at"`
		Group        string `json:"pair"`
		Brief        string `json:"brief_hash"`
		Acceptance   string `json:"acceptance,omitempty"`
		Claim        string `json:"claim_hash"`
		Request      string `json:"request_id"`
		Signature    []byte `json:"signature"`
	}
	must(t, json.Unmarshal([]byte(draftTestInput), &old))
	old.Created = time.Now().UnixMilli()
	old.Expires, old.GrantExpires = old.Created+handoffTTL, grant.Expires*1000
	old.Group, old.Brief, old.Acceptance = grant.Group, grant.Brief, post.Deliveries[0].ID
	old.Claim, old.Request = draftClaimHash(grant), randomID()
	key := b.draftKey(b.state.Session, "lin", id)
	raw, err := json.Marshal(old)
	must(t, err)
	old.Signature = ed25519.Sign(b.self.Key, append([]byte("PeerFinch private draft v1\n"+key+"\n"), raw...))
	var index struct {
		Peer         string `json:"peer"`
		TaskID       string `json:"task_id"`
		Group        string `json:"pair"`
		Created      int64  `json:"created_at"`
		Expires      int64  `json:"expires_at"`
		GrantExpires int64  `json:"grant_expires_at"`
		Signature    []byte `json:"signature"`
	}
	index.Peer, index.TaskID, index.Group = "lin", id, grant.Group
	index.Created, index.Expires, index.GrantExpires = old.Created, old.Expires, old.GrantExpires
	raw, err = json.Marshal(index)
	must(t, err)
	index.Signature = ed25519.Sign(b.self.Key, append([]byte("PeerFinch draft entry v1\n"+key+"\n"), raw...))
	dir := b.privateDraftIndexDir(b.state.Session)
	must(t, os.MkdirAll(dir, 0700))
	must(t, writeJSON(b.file(privateDraftDir, key), old))
	must(t, writeJSON(filepath.Join(dir, key+".json"), index))
	before := taskHistoryDisk(t, b.Profile)
	listDraftsTest(t, b.Profile, "found", 1)
	if r := draftTestOp(t, b.Profile, id, "save"); !r.Reused || r.Created != old.Created || r.Expires != old.Expires {
		t.Fatal("legacy note was replaced")
	}
	var out bytes.Buffer
	args := []string{"lin", "--draft", id, "open", "--approved"}
	must(t, b.privateTaskCommand(t.Context(), args, nil, &out))
	if bytes.Contains(out.Bytes(), []byte(`"title":`)) {
		t.Fatal("invented a legacy title")
	}
	out.Reset()
	args[3] = "save"
	if err := b.privateTaskCommand(t.Context(), args, strings.NewReader(draftTitleJSON(t, "改名")), &out); !errors.Is(err, errDraftConflict) || out.Len() != 0 {
		t.Fatal("retitled an existing untitled note")
	}
	if !maps.Equal(before, taskHistoryDisk(t, b.Profile)) {
		t.Fatal("reading or repeating a legacy save changed its bytes")
	}
	deliverPrivateStep(t, b.Profile, a.Profile, post)
	b.state.ID = randomID()
	b.save(t)
	draftTestOp(t, b.Profile, id, "resume")
	step := privateSendTest(t, b.Profile, "lin", PrivateTaskInput{Op: "begin", TaskID: id, Text: "Checked date."})
	deliverPrivateStep(t, b.Profile, a.Profile, step)
	if r := draftTestOp(t, b.Profile, id, "open"); r.Title != "" || r.RequestID != old.Request {
		t.Fatal("lost legacy approval or stable request id")
	}
}

func TestPrivateDraftTitleNeverSent(t *testing.T) {
	a, b, root := receiptOrderPair(t, false)
	id := root.TaskID
	receiptOrderStart(t, a, b, id)
	const title = "本机草稿  Cafe\u0301 · 立即发出"
	input := draftTitleJSON(t, title)
	leader := taskHistoryDisk(t, a.Profile)
	worker := taskHistoryDisk(t, b.Profile)
	var out bytes.Buffer
	if err := b.privateTaskCommand(t.Context(), []string{"lin", "--draft", id, "save"}, strings.NewReader(input), &out); err == nil || out.Len() != 0 {
		t.Fatal("missing save approval")
	}
	saved := runTitledDraft(t, b.Profile, id, "save", input)
	first := runTitledDraft(t, b.Profile, id, "open", "")
	if first.Title != title || first.Next != "review_before_complete" || !validID.MatchString(first.RequestID) {
		t.Fatal("missing or altered owner label")
	}
	if r := runTitledDraft(t, b.Profile, id, "save", input); !r.Reused || r.Expires != saved.Expires || r.GrantExpires != saved.GrantExpires {
		t.Fatal("repeat save changed the draft or the grant")
	}
	for _, change := range []string{draftTestInput, draftTitleJSON(t, "新标题"), draftTitleJSON(t, strings.ReplaceAll(title, "e\u0301", "é"))} {
		out.Reset()
		if err := b.privateTaskCommand(t.Context(), []string{"lin", "--draft", id, "save", "--approved"}, strings.NewReader(change), &out); !errors.Is(err, errDraftConflict) || out.Len() != 0 {
			t.Fatal("accepted title removal, normalization or renaming")
		}
	}
	opened := runTitledDraft(t, b.Profile, id, "open", "")
	if opened != first {
		t.Fatal("an attempted rename changed metadata or completion ID")
	}
	// A local title is absent from the task wire schema.
	invalid := strings.TrimSuffix(input, "}") + `,"op":"complete","task_id":"` + id + `"}`
	if err := b.privateTaskCommand(t.Context(), []string{"lin"}, strings.NewReader(invalid), &out); err == nil || out.Len() != 0 {
		t.Fatal("submitted a local title as task data")
	}
	after := taskHistoryDisk(t, b.Profile)
	delete(worker, b.path)
	delete(after, b.path)
	for path := range after {
		if strings.HasPrefix(path, filepath.Join(b.path, privateDraftDir)) {
			delete(after, path)
		}
	}
	if !maps.Equal(leader, taskHistoryDisk(t, a.Profile)) || !maps.Equal(worker, after) {
		t.Fatal("title triggered a report, claim or setting change")
	}
	approved := PrivateTaskInput{Op: "complete", TaskID: id, RequestID: opened.RequestID, Text: opened.Text, Evidence: opened.Evidence}
	result := privateSendTest(t, b.Profile, "lin", approved)
	deliverPrivateStep(t, b.Profile, a.Profile, result)
	got, ok := a.verifiedMail("inbox", result.Deliveries[0].ID)
	if !ok || strings.Contains(got.Message.Text, "本机草稿") {
		t.Fatal("wire message included the local title")
	}
	a.enter(t)
	status := privateStatusTest(t, a.Profile, "wang", id)
	if status.Summary == nil || status.Summary.Text != opened.Text || status.Evidence != opened.Evidence {
		t.Fatal("approved completion changed")
	}
	listDraftsTest(t, a.Profile, "empty", 0)
}

func TestPrivateDraftTitleDuplicatesRequireSelection(t *testing.T) {
	a, b, step := draftTestPair(t, true)
	const title = "雨天方案"
	ids := []string{step.TaskID}
	for range 2 {
		root := privateSendTest(t, a.Profile, "wang", PrivateTaskInput{Op: "assign", Text: "NO_EXPORT another brief"})
		deliverPrivateStep(t, a.Profile, b.Profile, root)
		g, err := b.privateChannel("lin")
		must(t, err)
		_, err = b.acceptOn(t.Context(), g.latest.Header.ID, root.TaskID, true, nil, g)
		must(t, err)
		if _, err = b.claimOn(t.Context(), g.latest.Header.ID, root.TaskID, g); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, root.TaskID)
	}
	texts := map[string]string{}
	for i, id := range ids {
		input := draftTitleJSON(t, title)
		if i == 2 {
			input = draftTestInput
		}
		text := "NO_EXPORT " + id
		texts[id] = text
		input = strings.Replace(input, "周五", text, 1)
		runTitledDraft(t, b.Profile, id, "save", input)
	}
	list := func() privateDraftList {
		t.Helper()
		var out bytes.Buffer
		must(t, b.privateDraftCommandForListTest(t.Context(), &out))
		if strings.Contains(out.String(), "NO_EXPORT") || strings.Contains(out.String(), "已核对") {
			t.Fatal("title disclosed task or draft content")
		}
		var v privateDraftList
		must(t, json.Unmarshal(out.Bytes(), &v))
		return v
	}
	v := list()
	if len(v.Drafts) != 3 || v.State != "multiple_matches" || !strings.Contains(v.Source, "Ask which draft") {
		t.Fatal("same title hid a choice")
	}
	for _, row := range v.Drafts {
		if row.Peer != "lin" || texts[row.TaskID] == "" || (row.Title == title) != (row.TaskID != ids[2]) {
			t.Fatal("bad draft label")
		}
		if !strings.HasPrefix(runTitledDraft(t, b.Profile, row.TaskID, "open", "").Text, texts[row.TaskID]) {
			t.Fatal("same title selected the wrong draft")
		}
	}
	rejectPrivateDraft(t, b.Profile, title, "open", errDraftUsage)
	rejectPrivateDraft(t, b.Profile, title, "forget", errDraftUsage)
	rejectPrivateDraft(t, b.Profile, ids[0], "resume", errDraftResume)
	runTitledDraft(t, b.Profile, ids[0], "forget", "")
	v = list()
	if len(v.Drafts) != 2 || v.State != "multiple_matches" {
		t.Fatal("forget removed another note with the same title")
	}
	if !strings.HasPrefix(runTitledDraft(t, b.Profile, ids[1], "open", "").Text, texts[ids[1]]) {
		t.Fatal("lost second note")
	}
}
