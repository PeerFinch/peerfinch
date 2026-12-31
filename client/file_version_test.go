package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func stageRevision(t *testing.T, p *Profile, name string, body []byte) (string, string) {
	t.Helper()
	digest := hash(body)
	path := filepath.Join(p.path, "share", "pf-"+digest+"-"+name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(t, err)
	_, err = f.Write(body)
	must(t, err)
	must(t, f.Close())
	return "sha256:" + digest + ":" + name, path
}

func TestFileVersionRetainsOriginalOffline(t *testing.T) {
	a, b := friends(t)
	name := "产品介绍 2026.md"
	old := []byte("first")
	current := []byte("later")
	src := filepath.Join(a.path, "share", name)
	must(t, os.WriteFile(src, old, 0600))
	first, err := a.queue("wang", "review", []string{name})
	must(t, err)
	ref, path := stageRevision(t, a, name, current)
	next, err := a.queue("wang", "review", []string{ref})
	must(t, err)
	if next.Message.ID == first.Message.ID {
		t.Fatal("lost revision")
	}
	// The owner can edit or move a staged file once the queue has a snapshot.
	must(t, os.WriteFile(path, []byte("other"), 0600))
	if _, err := a.queue("wang", "review", []string{ref}); !errors.Is(err, errFileVersion) {
		t.Fatal(err)
	}
	if len(names(filepath.Join(a.path, "outbox"))) != 2 {
		t.Fatal("changed file was queued")
	}
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	deliver(t, x)
	for i, e := range []Entry{first, next} {
		body := [][]byte{old, current}[i]
		result := a.sendOutput(e)
		if len(result.Files) != 1 || result.Files[0] != (FileView{name, int64(len(body)), hash(body)}) {
			t.Fatal("wrong file receipt", i)
		}
		wire, err := json.Marshal(e.Message)
		must(t, err)
		if bytes.Contains(wire, []byte("pf-"+hash(current))) || bytes.Contains(wire, []byte(ref)) {
			t.Fatal("local staging name appeared on the wire")
		}
		out := filepath.Join(t.TempDir(), name)
		var receipt bytes.Buffer
		must(t, b.exportCommand([]string{e.Message.ID, name, out, "--sha256", hash(body)}, &receipt))
		got, err := os.ReadFile(out)
		must(t, err)
		if !bytes.Equal(got, body) {
			t.Fatal("wrong delivered bytes", i)
		}
	}
	got, err := os.ReadFile(src)
	must(t, err)
	if !bytes.Equal(got, old) {
		t.Fatal("original changed")
	}
}

func TestFileVersionRequiresExactSelection(t *testing.T) {
	p, _ := friends(t)
	name := "brief.md"
	single := []byte("body")
	must(t, os.WriteFile(filepath.Join(p.path, "share", name), single, 0600))
	digest := hash(single)
	// No fallback to an unversioned file, even when its digest would match.
	ref := "sha256:" + digest + ":" + name
	if _, err := p.snapshot([]string{ref}); err == nil {
		t.Fatal("used an unstaged file")
	}
	for _, files := range [][]string{
		{"sha256:" + strings.ToUpper(digest) + ":" + name}, {"sha256:abc:" + name}, {"sha256:" + digest + ":"},
		{"sha256:" + digest + ":folder/file"}, {"sha256:" + digest + ":dir\\name"}, {"sha256:" + digest + ":a:b"},
		{"sha256:" + digest + ":.."}, {"sha256:" + digest + ":" + strings.Repeat("z", 161)},
		{ref, name}, {ref, ref}, {ref, "pf-" + digest + "-" + name},
		{"a", "b", "c", "d", "e"},
	} {
		if _, err := parseShareItems(files); err == nil {
			t.Fatal("expected selection error", files)
		}
	}
	ref, _ = stageRevision(t, p, name, single)
	empty, _ := stageRevision(t, p, "empty.txt", nil)
	items, err := p.snapshot([]string{ref, empty})
	must(t, err)
	if len(items) != 2 || items[0].Name != name || items[1].Name != "empty.txt" || len(items[1].Bytes) != 0 {
		t.Fatal("wrong attachment names")
	}
}

func TestFileVersionGroupSnapshot(t *testing.T) {
	useHome(t)
	p, b, c := newOwned(t, "anna"), newOwned(t, "ben"), newOwned(t, "cam")
	ref, path := stageRevision(t, p, "plan.md", []byte("new"))
	targets := []groupTarget{{"ben", hash(b.card().Key)}, {"cam", hash(c.card().Key)}}
	rows, err := p.queueGroup(t.Context(), targets, "check both", []string{ref})
	must(t, err)
	if len(rows) != 2 {
		t.Fatal("delivery missing")
	}
	for _, r := range rows {
		e, ok := p.verifiedMail("sent", r.ID)
		if !ok || len(e.Message.Files) != 1 || e.Message.Files[0].Name != "plan.md" || string(e.Message.Files[0].Bytes) != "new" {
			t.Fatal("wrong group snapshot")
		}
	}
	must(t, os.WriteFile(path, []byte("old"), 0600))
	if _, err := p.queueGroup(t.Context(), targets, "review", []string{ref}); !errors.Is(err, errFileVersion) {
		t.Fatal(err)
	}
	if len(names(filepath.Join(p.path, "outbox"))) != 2 {
		t.Fatal("unexpected fan-out")
	}
}

func TestFileVersionStreamAndFailureCleanup(t *testing.T) {
	a, _ := friends(t)
	setSpace(t, a, 1)
	data := bytes.Repeat([]byte("x"), MaxFileBytes+1)
	large, _ := stageRevision(t, a, "export.bin", data)
	tail, path := stageRevision(t, a, "note.txt", []byte("tail"))
	must(t, os.WriteFile(path, []byte("oops"), 0600))
	id := randomID()
	if _, err := a.streamSnapshot(id, []string{large, tail}); !errors.Is(err, errFileVersion) {
		t.Fatal(err)
	}
	for _, draft := range []string{a.blobPath("out", id), a.notePath("out", id), a.indexPath(id)} {
		if _, err := os.Stat(draft); !os.IsNotExist(err) {
			t.Fatal("failed transfer still holds storage")
		}
	}
	must(t, os.WriteFile(path, []byte("tail"), 0600))
	written, err := a.queue("wang", "", []string{large, tail})
	must(t, err)
	out := a.sendOutput(written)
	if !written.Message.streamed() || len(out.Files) != 2 || out.Files[0] != (FileView{"export.bin", int64(len(data)), hash(data)}) || out.Files[1] != (FileView{"note.txt", 4, hash([]byte("tail"))}) {
		t.Fatal("wrong stream receipt")
	}
}

func TestFileVersionPrivateReceiptMatchesDigest(t *testing.T) {
	pair := handoffAuditStart(t)
	ref, path := stageRevision(t, pair.worker.Profile, "brief.md", []byte("approved"))
	in := PrivateTaskInput{Op: "deliver", TaskID: pair.task, Files: []string{ref}, Approved: true, RequestID: randomID()}
	r := handoffAuditRequire(t, pair.worker, "@wang", in)
	if r.Reused || len(r.Delivery.Files) != 1 || r.Delivery.Files[0].Name != "brief.md" {
		t.Fatal("wrong task receipt")
	}
	must(t, os.Remove(path))
	again := handoffAuditRequire(t, pair.worker, "@wang", in)
	if !again.Reused || again.Delivery.ID != r.Delivery.ID {
		t.Fatal("task retry replaced the file")
	}
	other, _ := stageRevision(t, pair.worker.Profile, "brief.md", []byte("other"))
	in.Files = []string{other}
	if _, err := handoffAuditCall(t, pair.worker, "@wang", in); err == nil {
		t.Fatal("wrong version returned for a reused request")
	}
}
