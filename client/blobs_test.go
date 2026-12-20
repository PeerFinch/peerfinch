package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func setSpace(t *testing.T, p *Profile, gb int) {
	t.Helper()
	must(t, p.storageCommand([]string{strconv.Itoa(gb)}, io.Discard))
}
func queueStream(t *testing.T, a *Profile) (Entry, []byte) {
	t.Helper()
	data := bytes.Repeat([]byte{0xff, 0xbb, 0, 3, 8}, (MaxFileBytes/5)+32)
	path := filepath.Join(a.path, "share")
	must(t, os.WriteFile(filepath.Join(path, "a"), data, 0600))
	must(t, os.WriteFile(filepath.Join(path, "b"), []byte("last"), 0600))
	m, err := a.queue("wang", "file", []string{"a", "b"})
	must(t, err)
	if !m.Message.streamed() || len(m.Message.Files[0].Bytes) != 0 {
		t.Fatal("not streamed")
	}
	must(t, os.WriteFile(filepath.Join(path, "a"), []byte("later"), 0600))
	return m, data
}
func TestStreamRestartResumesByVerifiedReceipt(t *testing.T) {
	a, b := friends(t)
	setSpace(t, a, 1)
	setSpace(t, b, 1)
	m, data := queueStream(t, a)
	x, y := pipe(t, a, b, false)
	must(t, x.offer())
	for i := 0; i < 40; i++ {
		must(t, x.sendPart())
	}
	prefix := y.rxFile.offset
	if prefix <= 0 || prefix >= int64(len(data)) || len(b.log("", 1, true)) > 0 {
		t.Fatal("partial in inbox")
	}
	x.close()
	y.close()
	a, err := openProfile(a.path)
	must(t, err)
	b, err = openProfile(b.path)
	must(t, err)
	x, y = pipe(t, a, b, true)
	must(t, x.offer())
	for x.body != nil {
		must(t, x.sendPart())
	}
	if x.txFile.offset != prefix {
		t.Fatalf("want resume at %d, got %d", prefix, x.txFile.offset)
	}
	for x.hasData() {
		must(t, x.sendPart())
	}
	if len(b.log("", 5, true)) != 1 || a.log("", 5, false)[0].State != "awaiting_receipt" {
		t.Fatal("lost receipt mishandled")
	}
	x.close()
	y.close()
	x, y = pipe(t, a, b, false)
	defer x.close()
	defer y.close()
	deliver(t, x)
	if a.log("", 5, false)[0].State != "delivered" || len(b.log("", 5, true)) != 1 {
		t.Fatal("receipt recovery failed")
	}
	for n, orig := range map[string][]byte{"a": data, "b": []byte("last")} {
		dst := filepath.Join(t.TempDir(), "out")
		must(t, b.export(m.Message.ID, n, dst))
		got, err := os.ReadFile(dst)
		must(t, err)
		if !bytes.Equal(got, orig) {
			t.Fatal("wrong exported bytes")
		}
		if err := b.export(m.Message.ID, n, dst); err == nil {
			t.Fatal("overwrote")
		}
	}
}
func TestStorageRejectsAndReleases(t *testing.T) {
	a, b := friends(t)
	must(t, os.WriteFile(filepath.Join(a.path, "share", "large"), make([]byte, MaxFileBytes+1), 0600))
	if _, err := a.queue("wang", "", []string{"large"}); !errors.Is(err, errQuota) {
		t.Fatal(err)
	}
	setSpace(t, a, 1)
	m, _ := queueStream(t, a)
	x, y := pipe(t, a, b, false)
	deliver(t, x)
	if a.log("", 1, false)[0].State != "awaiting_storage" || len(b.log("", 1, true)) != 0 {
		t.Fatal("expected receiver quota hold")
	}
	setSpace(t, b, 1)
	x.deferred = nil
	must(t, x.offer())
	for i := 0; i < 4; i++ {
		must(t, x.sendPart())
	}
	must(t, a.cancel(m.Message.ID))
	must(t, x.sendPart())
	if x.hasData() || y.rxFile.file != nil {
		t.Fatal("aborted file open")
	}
	n, err := b.reserved()
	must(t, err)
	if n != 0 {
		t.Fatal("receiver quota held", n)
	}
}
func TestCorruptStreamNeverDelivered(t *testing.T) {
	a, b := friends(t)
	setSpace(t, a, 1)
	setSpace(t, b, 1)
	m, _ := queueStream(t, a)
	x, y := pipe(t, a, b, false)
	defer x.close()
	defer y.close()
	must(t, x.offer())
	for x.body != nil {
		must(t, x.sendPart())
	}
	if err := y.receive(frame{Type: "finish", ID: m.Message.ID, Digest: m.Digest}); err == nil {
		t.Fatal("accepted truncated blob")
	}
	x.close()
	y.close()
	x, y = pipe(t, a, b, false)
	defer x.close()
	defer y.close()
	x.send = func(f frame) error {
		if f.Type == "binary" {
			f.Data[0] ^= 1
		}
		return y.receive(f)
	}
	must(t, x.offer())
	var err error
	for x.hasData() && err == nil {
		err = x.sendPart()
	}
	if err == nil || len(b.log("", 1, true)) != 0 {
		t.Fatal("corrupt blob accepted")
	}
	if _, err := os.Stat(b.blobPath("in", m.Message.ID)); !os.IsNotExist(err) {
		t.Fatal("corrupt blob retained")
	}
}
func TestMaxSizeAndMalformedMetadata(t *testing.T) {
	m := Message{ID: randomID(), From: "lin", To: "wang", Files: []Attachment{{Name: "build", Size: maxStreamBytes, SHA256: hash(nil), Blocks: hash(nil)}}}
	must(t, validate(m))
	m.Files[0].Size++
	if validate(m) == nil {
		t.Fatal("over 300GB")
	}
	m.Files[0].Size = maxStreamBytes
	m.Files[0].Bytes = []byte{1}
	if validate(m) == nil {
		t.Fatal("mixed format")
	}
	m.Files[0].Bytes = nil
	m.Files[0].Size = -1
	if validate(m) == nil {
		t.Fatal("negative length")
	}
}

func TestSnapshotCorruptionStoppedAtSender(t *testing.T) {
	for _, index := range []bool{false, true} {
		a, b := friends(t)
		setSpace(t, a, 1)
		setSpace(t, b, 1)
		item, _ := queueStream(t, a)
		path := a.blobPath("out", item.Message.ID)
		if index {
			path = a.indexPath(item.Message.ID)
		}
		f, err := os.OpenFile(path, os.O_RDWR, 0600)
		must(t, err)
		var first [1]byte
		_, err = f.ReadAt(first[:], 0)
		must(t, err)
		first[0] ^= 1
		_, err = f.WriteAt(first[:], 0)
		must(t, err)
		must(t, f.Close())
		x, y := pipe(t, a, b, false)
		sent := false
		x.send = func(f frame) error {
			if f.Type == "binary" {
				sent = true
			}
			return y.receive(f)
		}
		must(t, x.offer())
		for x.hasData() && err == nil {
			err = x.sendPart()
		}
		x.close()
		y.close()
		if err == nil || sent || len(b.log("", 1, true)) != 0 {
			t.Fatal("changed block left the sender")
		}
	}
}
func TestEndpointLockAndOutgoingPrune(t *testing.T) {
	a, b := friends(t)
	setSpace(t, a, 1)
	setSpace(t, b, 1)
	item, data := queueStream(t, a)
	lock, err := a.endpointLock()
	must(t, err)
	if other, e := a.endpointLock(); e == nil {
		_ = other.Close()
		t.Fatal("shared writer")
	}
	if a.pruneOutgoing() == nil {
		t.Fatal("prune while endpoint active")
	}
	must(t, lock.Close())
	must(t, a.pruneOutgoing())
	n, err := a.reserved()
	must(t, err)
	if n == 0 {
		t.Fatal("lost active data")
	}
	x, y := pipe(t, a, b, false)
	deliver(t, x)
	x.close()
	y.close()
	must(t, a.pruneOutgoing())
	n, err = a.reserved()
	must(t, err)
	if n != 0 || len(a.log("", 1, false)) != 1 {
		t.Fatal("prune erased history or leaked quota")
	}
	must(t, b.pruneOutgoing())
	path := filepath.Join(t.TempDir(), "file")
	must(t, b.export(item.Message.ID, "a", path))
	got, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(data, got) {
		t.Fatal("received bytes lost")
	}
}
