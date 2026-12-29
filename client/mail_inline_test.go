package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

// Compare the reader with the original full JSON decode, validation and
// canonical digest. The same reader handles failures and later messages.
func TestVerifiedInlineMail(t *testing.T) {
	p, other := friends(t)
	id := randomID()
	path := p.file("inbox", id)
	var reader verifiedMailReader
	format := func(files []Attachment, text string) []byte {
		t.Helper()
		m := Message{ID: id, From: other.self.Name, To: p.self.Name, Created: 100, Text: text, Files: files, ReplyTo: randomID()}
		body, err := json.Marshal(m)
		must(t, err)
		e := Entry{Message: m, Digest: hash(body), State: "received", PeerFingerprint: hash(other.card().Key), Replies: true, Route: "local", ReceivedAt: 105}
		data, err := json.Marshal(e)
		must(t, err)
		return data
	}
	check := func(name string, data []byte, want, fast bool) {
		t.Helper()
		var old Entry
		valid := json.Unmarshal(data, &old) == nil && old.Message.ID == id && validate(old.Message) == nil
		raw, err := json.Marshal(old.Message)
		must(t, err)
		valid = valid && hash(raw) == old.Digest
		if valid != want {
			t.Fatalf("%s: incorrect reference fixture", name)
		}
		decoded, original, ok := reader.canonicalInlineMail(data)
		if ok != fast || ok && (!bytes.Equal(raw, original) || !reflect.DeepEqual(decoded, old)) {
			t.Fatalf("%s: fast decode differed from JSON, fast=%v", name, ok)
		}
		must(t, os.WriteFile(path, data, 0600))
		got, ok := reader.read(p, "inbox", id)
		if ok != valid || ok && !reflect.DeepEqual(got, old) {
			t.Fatalf("%s: verified mail differs from original", name)
		}
	}
	text := "🪶 \"message\":{\"id\":1},\"bytes\":\"abc\" <&>\n"
	large := bytes.Repeat([]byte{1, 6, 255}, 48<<10)
	files := []Attachment{{Name: "消息 \"a\" &.txt", Bytes: large}}
	data := format(files, text)
	check("large", data, true, true)
	check("max text", format(files, strings.Repeat("\x01", MaxText)), true, true)
	for i := range 3 {
		files = append(files, Attachment{Name: fmt.Sprint(i), Bytes: bytes.Repeat([]byte{7}, i)})
		check("multiple", format(files, text), true, true)
	}
	check("fifth attachment", format(append(files, Attachment{Name: "extra", Bytes: []byte{1}}), text), false, false)
	check("null plus inline", format([]Attachment{files[0], {Name: "empty", Bytes: nil}}, text), true, false)
	check("normal", format(nil, "short"), true, false)
	check("stream", format([]Attachment{{Name: "stream", Size: MaxFileBytes + 1, SHA256: hash(nil), Blocks: hash(nil)}}, ""), true, false)
	check("unsafe name", format([]Attachment{{Name: "../file", Bytes: large}}, text), false, true)
	check("duplicate name", format([]Attachment{files[0], files[0]}, text), false, true)
	var pretty bytes.Buffer
	must(t, json.Indent(&pretty, data, "", "  "))
	check("indented", pretty.Bytes(), true, false)
	check("trailing whitespace", append(bytes.Clone(data), '\n'), true, false)
	check("unknown field", append([]byte(`{"old":true,`), data[1:]...), true, false)
	check("marker in another field", append([]byte(`{"old":true,"bytes":"abcd",`), data[1:]...), true, false)
	check("truncated", data[:len(data)-1], false, false)
	check("changed message", bytes.Replace(data, []byte("🪶"), []byte("🌰"), 1), false, true)
	index := bytes.Index(data, []byte(`,"bytes":"`)) + len(`,"bytes":"`)
	alter := func(replacement string) []byte {
		return append(append(bytes.Clone(data[:index]), replacement...), data[index+4:]...)
	}
	check("changed bytes", alter("AAAA"), false, true)
	check("invalid alphabet", alter("A*_!"), false, false)
	check("raw newline", alter("\n\r\n\r"+string(data[index:index+4])), false, false)
	check("escaped newline", alter(`\n`+string(data[index:index+4])), true, false)
	check("escaped base64", alter(`\u0041`+string(data[index+1:index+4])), true, false)
	check("duplicate property", bytes.Replace(data, []byte(`,"bytes":"`), []byte(`,"bytes":"AA==","bytes":"`), 1), true, false)
	check("noncanonical padding", bytes.Replace(format(files, text), []byte(`"bytes":"Bw=="`), []byte(`"bytes":"Bx=="`), 1), true, false)
	check("after failures", data, true, true)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, ok := reader.read(p, "inbox", id); ok {
		t.Fatal("returned a deleted message")
	}
}

func TestVerifiedInlineSize(t *testing.T) {
	p, other := friends(t)
	var reader verifiedMailReader
	for _, size := range []int{MaxFileBytes, MaxFileBytes + 1, 1} {
		m := Message{ID: randomID(), From: other.self.Name, To: p.self.Name, Created: 100, Files: []Attachment{{Name: "payload", Bytes: make([]byte, size)}}}
		data, err := json.Marshal(m)
		must(t, err)
		e := Entry{Message: m, State: "received", Digest: hash(data), PeerFingerprint: hash(other.card().Key)}
		must(t, writeJSON(p.file("inbox", m.ID), e))
		got, ok := reader.read(p, "inbox", m.ID)
		if ok != (size <= MaxFileBytes) || ok && !reflect.DeepEqual(got, e) {
			t.Fatal("changed attachment limit", size, ok)
		}
	}
}
