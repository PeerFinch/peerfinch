package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestGroupDeliveryNameProjection(t *testing.T) {
	data, err := json.Marshal(Entry{Message: Message{
		Text: `not a name: "name":"text-only.md","bytes":"payload"`,
		Files: []Attachment{
			{Name: "build.bin", Bytes: make([]byte, 1<<20)},
			{Name: "empty", Bytes: nil},
			{Name: "blank", Bytes: []byte{}},
			{Name: "Cafe\u0301 \"春\" &.md", Bytes: []byte("read me")},
		},
	}})
	must(t, err)
	var probe groupFileNames
	query := func(term string) findInput { return findInput{Terms: []string{findFold(term)}} }
	first := bytes.NewReader(data)
	if !probe.match(first, query("BUILD")) || first.Len() < 1<<20 {
		t.Fatal("decoded or scanned the large payload before a probable first hit")
	}
	if probe.match(bytes.NewReader(data), query("text-only.md")) || cap(probe.header) > 4096 {
		t.Fatal("retained the payload or matched a caption")
	}
	// Split markers across the read buffer. Later and empty attachments
	// must remain searchable with the same Unicode folding as the final filter.
	probe.scan = bufio.NewReaderSize(bytes.NewReader(nil), 23)
	for _, term := range []string{"empty", "blank", `CAFÉ "春" &`} {
		if !probe.match(bytes.NewReader(data), query(term)) {
			t.Fatal("lost a possible match", term)
		}
	}
	if probe.match(bytes.NewReader(data), query("missing")) {
		t.Fatal("did not exclude a canonical nonmatch")
	}
	for _, other := range [][]byte{data[:len(data)-1], append(bytes.Clone(data), '\n')} {
		if !probe.match(bytes.NewReader(other), query("missing")) {
			t.Fatal("an uncertain projection excluded an original")
		}
	}
}

func TestGroupDeliveryNameRequiresOriginal(t *testing.T) {
	f := startGroupDelivery(t)
	w, r := f.worker, f.reader
	deliver(t, historyLink(t, w, r, false))
	share := filepath.Join(w.path, "share")
	must(t, os.WriteFile(filepath.Join(share, "PRIVATE_blob.bin"), make([]byte, 256<<10), 0600))
	f.file = offerChange(t, w, GroupInput{Action: "send", Group: f.job.ID, ReplyTo: f.job.TaskID, Text: "PRIVATE_caption", Files: []string{"PRIVATE_blob.bin", "totals.md"}})
	syncTaskCopies(t, w, f.lead)
	syncTaskCopies(t, w, r)
	in := f.completion()
	offerChange(t, w, GroupInput{Action: "task", Group: f.job.ID, Task: &in})
	syncTaskCopies(t, w, r)
	id := offeredCopy(t, w, f.file, r).Message.ID
	find := func(p *Profile) []GroupFindMessage {
		t.Helper()
		if p == r {
			t.Setenv("CODEX_THREAD_ID", groupDeliveryReaderThread)
			defer t.Setenv("CODEX_THREAD_ID", testChatID)
		}
		return runGroupFind(t, p, f.job.ID, GroupFindQuery{In: "deliveries", Terms: []string{"TOTals.md"}}).Messages
	}
	for _, p := range []*Profile{r, w} {
		if hits := find(p); len(hits) != 1 || hits[0].PostID != f.file.PostID || len(hits[0].Files) != 1 || hits[0].Files[0].Name != "totals.md" {
			t.Fatal("lost a later filename or disclosed a sibling")
		}
	}
	// The matching name and bytes stay unchanged. Check all attachments
	// and, for an outgoing post, every recipient's copy.
	t.Run("changed_sibling", func(t *testing.T) {
		editGroupDeliveryCopy(t, r.file("inbox", id), func(e *Entry) { e.Message.Files[0].Bytes[0]++ })
		if len(find(r)) != 0 {
			t.Fatal("returned an unverified selection")
		}
	})
	t.Run("missing_sender_receipt", func(t *testing.T) {
		second := f.file.Deliveries[1].ID
		editGroupDeliveryCopy(t, w.file("sent", second), func(e *Entry) { e.Digest = "" })
		if len(find(w)) != 0 {
			t.Fatal("accepted only the first sender copy")
		}
	})
	// Earlier noncanonical layouts still use the complete verifier.
	path := r.file("inbox", id)
	raw, err := os.ReadFile(path)
	must(t, err)
	var pretty bytes.Buffer
	must(t, json.Indent(&pretty, raw, "", "  "))
	must(t, os.WriteFile(path, pretty.Bytes(), 0600))
	if hits := find(r); len(hits) != 1 || hits[0].ReceivedID != id {
		t.Fatal("lost a verified old copy")
	}
}
