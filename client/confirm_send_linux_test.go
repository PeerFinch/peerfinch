//go:build linux && !devicecheck

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfirmSendReadScope(t *testing.T) {
	a, b := pendingFriends(t, Send)
	_, y := replyPipe(t, a, b)
	question, err := b.queue(a.self.Name, "PRIVATE_PARENT", nil)
	must(t, err)
	deliver(t, y)
	neighbor, err := b.queue(a.self.Name, "PRIVATE_UNRELATED_INCOMING", nil)
	must(t, err)
	deliver(t, y)
	file := filepath.Join(a.path, "share", "notes")
	must(t, os.WriteFile(file, []byte("approved snapshot"), 0600))
	draft := queueConfirmation(t, a, b.self.Name, "reply", question.Message.ID, "notes")
	other := queueConfirmation(t, a, b.self.Name, "PRIVATE_UNRELATED_OUTGOING", "")
	id := draft.Message.ID
	must(t, os.WriteFile(file, []byte("PRIVATE_REPLACEMENT"), 0600))
	must(t, os.WriteFile(a.file("sent", other.Message.ID), []byte("{"), 0600))
	var selected, unrelated []func(bool)
	for _, folder := range []string{"pending", "outbox", "sent"} {
		selected = append(selected, watchNoteFile(t, a.file(folder, id)))
		unrelated = append(unrelated, watchNoteFile(t, a.file(folder, other.Message.ID)))
	}
	selected = append(selected, watchNoteFile(t, a.file("inbox", question.Message.ID)))
	for _, path := range []string{file, a.file("inbox", neighbor.Message.ID), b.file("sent", question.Message.ID)} {
		unrelated = append(unrelated, watchNoteFile(t, path))
	}
	confirmChoice(t, a, id, "en", true, nil)
	for _, check := range selected {
		check(true)
	}
	for _, check := range unrelated {
		check(false)
	}
}

func TestConfirmSendNeverFollowsRedirectedMail(t *testing.T) {
	a, b := pendingFriends(t, Send)
	draft := queueConfirmation(t, a, b.self.Name, "reply", "")
	other := queueConfirmation(t, a, b.self.Name, "PRIVATE_OTHER", "")
	for _, dir := range []string{"sent", "pending", "outbox"} {
		path := a.file(dir, draft.Message.ID)
		name := a.file(dir, other.Message.ID)
		unrelated := watchNoteFile(t, name)
		must(t, os.Rename(path, path+".saved"))
		must(t, os.Symlink(name, path))
		rejectConfirmation(t, a, confirmArgs(draft.Message.ID, "en")...)
		unrelated(false)
		must(t, os.Remove(path))
		must(t, os.Rename(path+".saved", path))
	}
}
