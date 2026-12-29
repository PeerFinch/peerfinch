package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestMailBufferReuse(t *testing.T) {
	a, b := friends(t)
	var buf mailBuffer
	save := func(text string, n int) string {
		t.Helper()
		msg := Message{ID: randomID(), From: "lin", To: "wang", Text: text}
		if n != 0 {
			msg.Files = []Attachment{{Name: "plan.txt", Bytes: bytes.Repeat([]byte{'x'}, n)}}
		}
		return storePageEntry(t, a, "sent", Entry{State: "delivered", PeerFingerprint: hash(b.card().Key), Message: msg})
	}
	short := save("first", 12)
	first, files, ok := buf.summary(a, "sent", short)
	if !ok || !files || len(first.Message.Files) != 1 {
		t.Fatal("missing inline attachment")
	}
	for _, text := range []string{"small", strings.Repeat("<", MaxText)} {
		id := save(text, 128<<10)
		row, files, ok := buf.summary(a, "sent", id)
		if !ok || !files || row.Message.Text != text || len(row.Message.Files) != 0 {
			t.Fatal("bad projection after reuse")
		}
		must(t, os.WriteFile(a.file("sent", id), []byte("{"), 0600))
		if _, _, ok := buf.summary(a, "sent", id); ok {
			t.Fatal("truncated JSON reused prior data")
		}
		plain := save("last", 0)
		row, files, ok = buf.summary(a, "sent", plain)
		if !ok || files || row.Message.Text != "last" || len(row.Message.Files) != 0 {
			t.Fatal("stale projection")
		}
	}
	if first.Message.ID != short || first.Message.Text != "first" || !bytes.Equal(first.Message.Files[0].Bytes, []byte("xxxxxxxxxxxx")) {
		t.Fatal("buffer reuse changed an earlier decoded entry")
	}
}
