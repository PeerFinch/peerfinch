package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func isolateTrial(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"TEMP", "TMP", "TMPDIR"} {
		t.Setenv(name, dir)
	}
	t.Setenv("PEERFINCH_SERVER", "https://unused.invalid")
	t.Setenv("PEERFINCH_ROUTE", "relay")
	t.Setenv("PEERFINCH_PILOT", "no external signaling in this test")
	return dir
}
func checkClean(t *testing.T, root string) {
	t.Helper()
	entries, err := filepath.Glob(filepath.Join(root, "peerfinch-try-*"))
	if err != nil || len(entries) != 0 {
		t.Fatal("temporary contacts left behind", err)
	}
}
func TestTryReceipt(t *testing.T) {
	root := isolateTrial(t)
	t.Chdir(t.TempDir())
	secret := []byte("unrelated project data")
	must(t, os.WriteFile(trialFile, secret, 0600))
	var ids []string
	for range 2 {
		var out bytes.Buffer
		must(t, firstDelivery(t.Context(), &out))
		var r trialReceipt
		must(t, json.Unmarshal(out.Bytes(), &r))
		if r.Mode != "local-test" || r.From != trialSelf || r.To != trialPeer || !validID.MatchString(r.ID) || r.State != "delivered" || !r.Verified || r.File != trialFile || r.Bytes != len(trialData) || slices.Contains(ids, r.ID) || bytes.Contains(out.Bytes(), secret) {
			t.Fatal("invalid or reused trial receipt")
		}
		ids = append(ids, r.ID)
		got, err := os.ReadFile(trialFile)
		must(t, err)
		if !bytes.Equal(got, secret) {
			t.Fatal("modified project file")
		}
		checkClean(t, root)
	}
}
func TestTryInteractive(t *testing.T) {
	root := isolateTrial(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	err := withTrial(ctx, func(ctx context.Context, a, b *Profile) error {
		client, err := localClient(ctx, a, messageTools(a, true))
		if err != nil {
			return err
		}
		defer client.Close()
		var contacts ContactList
		if err = invoke(ctx, client, "contacts", struct{}{}, &contacts); err != nil {
			return err
		}
		if contacts.Self != trialSelf || !slices.Equal(contacts.Contacts, []FriendView{{Name: trialPeer, Policy: Free}}) {
			t.Fatal("unexpected test contacts")
		}
		var inbox History
		if err = invoke(ctx, client, "inbox", Filter{Peer: trialPeer}, &inbox); err != nil {
			return err
		}
		if len(inbox.Messages) != 1 || inbox.Messages[0].From != trialPeer || inbox.Messages[0].Text != trialNote || inbox.Messages[0].State != "received" || inbox.Messages[0].Notice != Notice {
			t.Fatal("missing greeting")
		}
		// Even a second valid card or a file present in this trial's temporary
		// share must not turn the practice tools into a real sending endpoint.
		other, err := initProfile(filepath.Join(filepath.Dir(a.path), "another"), "wang")
		if err != nil {
			return err
		}
		if err = a.add(other.card()); err != nil {
			return err
		}
		if err = invoke(ctx, client, "contacts", struct{}{}, &contacts); err != nil || len(contacts.Contacts) != 1 || contacts.Contacts[0].Name != trialPeer {
			t.Fatal("unexpected extra contact")
		}
		for _, bad := range []Filter{{Peer: "wang"}, {Wake: true}} {
			if invoke(ctx, client, "inbox", bad, &inbox) == nil {
				t.Fatal("trial exposed a non-trial inbox")
			}
		}
		// A same-named file must not replace the built-in sample, even if it
		// appears inside the temporary share during a session.
		if err = os.WriteFile(filepath.Join(a.path, "share", trialFile), []byte("private"), 0600); err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(a.path, "share", "other.txt"), []byte("private"), 0600); err != nil {
			return err
		}
		var sent SendOutput
		for _, bad := range []SendInput{
			{To: "wang", Text: "wrong destination"},
			{To: trialPeer, Files: []string{"other.txt"}},
			{To: trialPeer, Files: []string{"../build.txt"}},
			{To: trialPeer, Files: []string{trialFile, trialFile}},
			{To: trialPeer},
		} {
			if invoke(ctx, client, "send", bad, &sent) == nil {
				t.Fatal("accepted an unsupported trial send")
			}
		}
		if len(a.log("", 10, false)) != 1 {
			t.Fatal("a rejected message was stored")
		}
		for _, input := range []SendInput{{To: trialPeer, Text: "Hello!"}, {To: trialPeer, Files: []string{trialFile}}, {To: trialPeer, Text: "Sample only", Files: []string{trialFile}}} {
			if err = invoke(ctx, client, "send", input, &sent); err != nil {
				return err
			}
			if !validID.MatchString(sent.ID) || sent.State != "queued" {
				t.Fatal("invalid queue response")
			}
			v, err := waitFor(ctx, client, sent.ID)
			if err != nil {
				return err
			}
			if v.State != "delivered" || v.RelayApproved || v.To != trialPeer || v.Text != input.Text {
				t.Fatal("invalid delivery")
			}
			got := b.log(trialSelf, 1, true)
			if len(got) != 1 || got[0].ID != sent.ID || got[0].Text != input.Text || len(got[0].Files) != len(input.Files) {
				t.Fatal("destination mismatch")
			}
			if len(input.Files) > 0 && got[0].Files[0].SHA256 != hash([]byte(trialData)) {
				t.Fatal("unexpected attachment bytes")
			}
		}
		if len(b.log(trialSelf, 20, true)) != 3 || len(a.log(trialPeer, 20, true)) != 1 {
			t.Fatal("duplicate receipt or automatic reply")
		}
		return nil
	})
	must(t, err)
	checkClean(t, root)
}
func TestTryCancellationAndArguments(t *testing.T) {
	root := isolateTrial(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var output bytes.Buffer
	if err := firstDelivery(ctx, &output); !errors.Is(err, context.Canceled) || output.Len() != 0 {
		t.Fatal("receipt on canceled request")
	}
	for _, args := range [][]string{{"try", "some-profile"}, {"try", "mcp", "dir"}, {"try", "--file", "keys"}} {
		if cli(t.Context(), args) == nil {
			t.Fatal("unexpected arguments accepted")
		}
	}
	expected := errors.New("deliberately interrupted")
	if err := withTrial(t.Context(), func(context.Context, *Profile, *Profile) error { return expected }); !errors.Is(err, expected) {
		t.Fatal(err)
	}
	checkClean(t, root)
}
