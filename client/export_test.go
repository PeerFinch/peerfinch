package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func checkExport(t *testing.T, out *bytes.Buffer, id, name, target string, data []byte) {
	t.Helper()
	var receipt exportReceipt
	dec := json.NewDecoder(out)
	dec.DisallowUnknownFields()
	must(t, dec.Decode(&receipt))
	want := exportReceipt{ID: id, From: "lin", Verified: true, File: FileView{Name: name, Size: int64(len(data)), SHA256: hash(data)}}
	if receipt != want || dec.Decode(new(any)) != io.EOF {
		t.Fatal("expected one receipt for the selected file")
	}
	got, err := os.ReadFile(target)
	must(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal("export does not match receipt")
	}
}

func TestExportNamedRevision(t *testing.T) {
	chat := identityChat(t)
	a, b := newOwned(t, "lin"), newOwned(t, "wang")
	save := func(data []byte, state, to string) string {
		return storePageEntry(t, b, "inbox", Entry{State: state, PeerFingerprint: hash(a.card().Key),
			Message: Message{ID: randomID(), From: "lin", To: to, Text: "private cover note", Files: []Attachment{
				{Name: "report", Bytes: data}, {Name: "empty", Bytes: []byte{}},
			}}})
	}
	data := []byte("requested revision")
	digest := hash(data)
	id := save(data, "received", "wang")
	other := save([]byte("later revision"), "received", "wang")
	pending := save(data, "queued", "wang")
	wrong := save(data, "received", "someone")
	must(t, chat.saveIdentity(b))
	dir := t.TempDir()
	target := filepath.Join(dir, "local-copy")
	var out bytes.Buffer
	run := func(args ...string) error {
		out.Reset()
		return selectAgent(t.Context(), append([]string{"as", "wang", "export"}, args...), nil, &out)
	}
	for _, args := range [][]string{
		{other, "report", target, "--sha256", digest}, {pending, "report", target, "--sha256", digest},
		{wrong, "report", target, "--sha256", digest}, {randomID(), "report", target, "--sha256", digest},
		{id, "Report", target, "--sha256", digest}, {id, "empty", target, "--sha256", digest},
		{id, "report", target, "--sha256", strings.ToUpper(digest)}, {id, "report", target, "--sha256", digest[1:]},
		{id, "report", target, "--sha256", ""}, {id, "report", target, "--sha256"},
		{id, "report", target, "--other", digest}, {id, "report", target, "--sha256", digest, "extra"},
		{id, "report", filepath.Join(dir, "missing", "copy"), "--sha256", digest},
	} {
		if err := run(args...); err == nil || strings.Contains(err.Error(), dir) || out.Len() != 0 {
			t.Fatal("bad export produced a receipt or exposed a path")
		}
	}
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("failed export left an attachment")
	}
	must(t, run(id, "report", target, "--sha256", digest))
	checkExport(t, &out, id, "report", target, data)
	if run(id, "empty", target, "--sha256", hash(nil)) == nil || out.Len() != 0 {
		t.Fatal("overwrote existing copy")
	}
	got, err := os.ReadFile(target)
	must(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal("existing bytes changed")
	}
	empty := filepath.Join(dir, "empty")
	must(t, run(id, "empty", empty, "--sha256", hash(nil)))
	checkExport(t, &out, id, "empty", empty, nil)
	legacy := filepath.Join(dir, "legacy")
	must(t, run(id, "report", legacy))
	if out.Len() != 0 || run(id, "report", legacy) == nil {
		t.Fatal("legacy export must stay silent and exclusive")
	}
}

func TestExportStreamRetry(t *testing.T) {
	a, b := friends(t)
	setSpace(t, a, 1)
	setSpace(t, b, 1)
	entry, data := queueStream(t, a)
	id := entry.Message.ID
	dir := t.TempDir()
	target := filepath.Join(dir, "copy")
	var out bytes.Buffer
	args := []string{id, "b", target, "--sha256", hash([]byte("last"))}
	reject := func() {
		t.Helper()
		if err := b.exportCommand(args, &out); err == nil || strings.Contains(err.Error(), dir) || out.Len() != 0 {
			t.Fatal("unexpected successful export or path in error")
		}
		entries, err := os.ReadDir(dir)
		must(t, err)
		if len(entries) != 0 {
			t.Fatal("partial copy survived a failed export")
		}
	}
	x, y := pipe(t, a, b, false)
	must(t, x.offer())
	for x.body != nil {
		must(t, x.sendPart())
	}
	must(t, x.sendPart())
	if y.rxFile.offset <= 0 {
		t.Fatal("no partial file")
	}
	reject()
	x.close()
	y.close()
	x, y = pipe(t, a, b, false)
	defer x.close()
	defer y.close()
	deliver(t, x)
	// Same-length damage is only detected while copying the selected section.
	correct := func(prefix string) {
		t.Helper()
		f, err := os.OpenFile(b.blobPath("in", id), os.O_WRONLY, 0)
		must(t, err)
		_, err = f.WriteAt([]byte(prefix), int64(len(data)))
		must(t, err)
		must(t, f.Close())
	}
	correct("x")
	reject()
	correct("l")
	must(t, b.exportCommand(args, &out))
	checkExport(t, &out, id, "b", target, []byte("last"))
	out.Reset()
	large := filepath.Join(dir, "large")
	must(t, b.exportCommand([]string{id, "a", large, "--sha256", hash(data)}, &out))
	checkExport(t, &out, id, "a", large, data)
}

func TestExportConcurrentNewPath(t *testing.T) {
	_, b := friends(t)
	data := []byte("one copy")
	id := storePageEntry(t, b, "inbox", Entry{State: "received", Message: Message{ID: randomID(), From: "lin", To: "wang", Files: []Attachment{{Name: "f", Bytes: data}}}})
	dir := t.TempDir()
	target := filepath.Join(dir, "copy")
	args := []string{id, "f", target, "--sha256", hash(data)}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- b.exportCommand(args, io.Discard) }()
	}
	if first, second := <-results, <-results; (first == nil) == (second == nil) {
		t.Fatal("expected one exclusive save")
	}
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) != 1 || entries[0].Name() != "copy" {
		t.Fatal("unexpected temporary export")
	}
}
