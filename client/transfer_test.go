package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func friends(t *testing.T) (*Profile, *Profile) {
	t.Helper()
	a, err := initProfile(t.TempDir(), "lin")
	must(t, err)
	b, err := initProfile(t.TempDir(), "wang")
	must(t, err)
	must(t, a.add(b.card()))
	must(t, b.add(a.card()))
	return a, b
}
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func pipe(t *testing.T, a, b *Profile, dropAck bool) (*transfer, *transfer) {
	t.Helper()
	ca, err := a.get("wang")
	must(t, err)
	cb, err := b.get("lin")
	must(t, err)
	x, y := &transfer{p: a, peer: ca}, &transfer{p: b, peer: cb}
	x.send = func(f frame) error { return y.receive(f) }
	y.send = func(f frame) error {
		if dropAck && f.Type == "ack" {
			return nil
		}
		return x.receive(f)
	}
	return x, y
}
func deliver(t *testing.T, x *transfer) {
	t.Helper()
	must(t, x.offer())
	for x.hasData() {
		must(t, x.sendPart())
	}
}
func TestLostReceiptAndImmutableAttachment(t *testing.T) {
	a, b := friends(t)
	path := filepath.Join(a.path, "share", "orders.zip")
	must(t, os.WriteFile(path, []byte("original"), 0600))
	m, err := a.queue("wang", "build", []string{"orders.zip"})
	must(t, err)
	must(t, os.WriteFile(path, []byte("later"), 0600))
	x, _ := pipe(t, a, b, true)
	deliver(t, x)
	if a.log("", 1, false)[0].State != "awaiting_receipt" {
		t.Fatal("lost receipt marked as delivered")
	}
	x, _ = pipe(t, a, b, false)
	deliver(t, x)
	if a.log("", 1, false)[0].State != "delivered" || len(b.log("", 50, true)) != 1 {
		t.Fatal("missing or duplicate")
	}
	dst := filepath.Join(t.TempDir(), "out")
	must(t, b.export(m.Message.ID, "orders.zip", dst))
	data, err := os.ReadFile(dst)
	must(t, err)
	if string(data) != "original" {
		t.Fatal("snapshot changed")
	}
	if b.export(m.Message.ID, "orders.zip", dst) == nil {
		t.Fatal("overwritten")
	}
	info, err := os.Stat(dst)
	must(t, err)
	if info.Mode().Perm()&0111 != 0 {
		t.Fatal("unexpected execute bits")
	}
}
func TestRecheckBeforeSending(t *testing.T) {
	a, b := friends(t)
	m, err := a.queue("wang", "hello", nil)
	must(t, err)
	must(t, a.policy("wang", Send))
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	if len(b.log("", 1, true)) > 0 || a.log("", 1, false)[0].State != "awaiting_owner" {
		t.Fatal("unapproved sent")
	}
	must(t, a.decide(m.Message.ID, "approve"))
	must(t, b.policy("lin", Both))
	deliver(t, x)
	if len(b.log("", 1, true)) > 0 || a.log("", 1, false)[0].State != "awaiting_peer" {
		t.Fatal("received before approved")
	}
	must(t, b.decide(m.Message.ID, "approve"))
	deliver(t, x)
	if b.log("", 1, true)[0].Notice != Notice {
		t.Fatal("missing system notice")
	}
}
func TestDeclineAndBlock(t *testing.T) {
	a, b := friends(t)
	must(t, b.policy("lin", Both))
	m, err := a.queue("wang", "hello", nil)
	must(t, err)
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	must(t, b.decide(m.Message.ID, "deny"))
	deliver(t, x)
	if len(b.log("", 1, true)) != 0 || a.log("", 1, false)[0].State != "refused" {
		t.Fatal("declined message accepted")
	}
	_, err = a.queue("wang", "again", nil)
	must(t, err)
	must(t, a.policy("wang", Blocked))
	if _, err = a.queue("wang", "again", nil); !errors.Is(err, errBlocked) {
		t.Fatal("blocked message queued")
	}
	must(t, a.policy("wang", Free))
	if len(names(filepath.Join(a.path, "outbox"))) != 0 {
		t.Fatal("revived cancelled message")
	}
}
func TestCorruptPartialAndFakeReceipt(t *testing.T) {
	a, b := friends(t)
	m, err := a.queue("wang", "hello", nil)
	must(t, err)
	x, y := pipe(t, a, b, false)
	must(t, x.offer())
	f := frame{Type: "ack", ID: m.Message.ID, Digest: m.Digest}
	if x.receive(f) == nil {
		t.Fatal("accepted early receipt")
	}
	if y.receive(f.as("finish")) == nil {
		t.Fatal("accepted empty body")
	}
	x, y = pipe(t, a, b, false)
	must(t, x.offer())
	x.body[0] ^= 1
	must(t, x.sendPart())
	if x.sendPart() == nil || len(b.log("", 1, true)) != 0 {
		t.Fatal("saved corrupted content")
	}
	x, y = pipe(t, a, b, false)
	must(t, x.offer())
	must(t, a.cancel(m.Message.ID))
	must(t, x.sendPart())
	if len(b.log("", 1, true)) != 0 || y.incoming.ID != "" {
		t.Fatal("did not cancel")
	}
}
func TestContactAndFileBoundaries(t *testing.T) {
	a, b := friends(t)
	c, err := decodeCard(b.card().encode())
	must(t, err)
	if a.add(c) == nil || a.add(a.card()) == nil {
		t.Fatal("duplicate contact")
	}
	if _, err = a.queue("missing", "hi", nil); err == nil {
		t.Fatal("unknown accepted")
	}
	if _, err = a.queue("wang", "", nil); err == nil {
		t.Fatal("empty message")
	}
	for _, name := range []string{"", "..", "./secret", "../identity.json", "c:\\a", "a/b", "a\u202eexe"} {
		if safeName(name) {
			t.Fatal("unsafe filename accepted")
		}
	}
	if err = os.Symlink(filepath.Join(a.path, "identity.json"), filepath.Join(a.path, "share", "trap")); err == nil {
		if _, err = a.queue("wang", "", []string{"trap"}); err == nil {
			t.Fatal("read symlink")
		}
	}
	if _, err = route("http://example.org", "auto", ""); err == nil {
		t.Fatal("cleartext origin accepted")
	}
	if _, err = route("https://a:b@example.org/", "auto", ""); err == nil {
		t.Fatal("URL credentials accepted")
	}
}
