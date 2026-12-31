//go:build linux && !devicecheck

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Watch actual opens. In particular, a previous round and the staging
// copy have the same name as the file that was sent.
func TestCompareFileReadScope(t *testing.T) {
	first := fileExchange(t, exactFriendExchange(t, Both), "blue", "", "")
	f := fileExchange(t, first, "gold", "Read the other file", first.r.Message.ID)
	must(t, os.WriteFile(compareDocument, []byte("blue"), 0600))
	must(t, os.WriteFile("chosen", []byte("gold"), 0600))
	input := f.fileInput("chosen")
	selected := watchNoteFile(t, "chosen")
	sent := watchNoteFile(t, f.a.file("sent", input.SentID))
	reply := watchNoteFile(t, f.a.file("inbox", input.ReplyID))
	for _, path := range []string{
		compareDocument,
		filepath.Join(f.a.path, "share", "pf-"+hash([]byte("gold"))+"-"+compareDocument),
		f.a.file("sent", first.q.Message.ID), f.a.file("inbox", first.r.Message.ID),
		f.b.file("sent", input.ReplyID), f.b.file("inbox", input.SentID),
		filepath.Join(f.a.aliasDir(), aliasFile),
	} {
		observe := watchNoteFile(t, path)
		defer observe(false)
	}
	var out bytes.Buffer
	if err := selectAgent(t.Context(), []string{"as", "lin", "compare-file", "@wang"}, stagedTrapReader{}, &out); err != errCompareFileUse {
		t.Fatal("missing consent")
	}
	selected(false)
	sent(false)
	reply(false)
	checkFileComparison(t, input, "same_bytes")
	selected(true)
	sent(true)
	reply(true)

	// Don't read the workspace if either receipt or permission is lost.
	unlinked := input
	unlinked.ReplyID = randomID()
	checkFileComparison(t, unlinked, "unavailable")
	selected(false)
	must(t, os.Remove(f.a.file("decisions", input.ReplyID)))
	checkFileComparison(t, input, "unavailable")
	selected(false)
	must(t, f.a.policy(f.b.self.Name, Blocked))
	checkFileComparison(t, input, "unavailable")
	selected(false)
}
