package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

type exportReceipt struct {
	ID       string   `json:"id"`
	From     string   `json:"from"`
	File     FileView `json:"file"`
	Verified bool     `json:"verified"`
}

func (p *Profile) exportCommand(args []string, out io.Writer) error {
	if len(args) == 3 {
		return p.export(args[0], args[1], args[2])
	}
	if len(args) != 5 || args[3] != "--sha256" || !validHash.MatchString(args[4]) {
		return errors.New("expected export INCOMING_ID NAME NEW_PATH [--sha256 64-lowercase-hex-digits]")
	}
	id, name, target, expected := args[0], args[1], args[2], args[4]
	e, ok := p.verifiedMail("inbox", id)
	if !ok || e.State != "received" || e.Message.To != p.self.Name {
		return errors.New("received message unavailable or incomplete")
	}
	for _, file := range e.view().Files {
		if file.Name != name {
			continue
		}
		if file.SHA256 != expected {
			return errors.New("attachment does not match the expected SHA-256")
		}
		if err := p.exportVerified(e.Message, file, target); err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(exportReceipt{id, e.Message.From, file, true})
	}
	return errors.New("attachment not found")
}

// Read back the new copy, never the original stream. Publish only after
// verification, using a hard link so a competing export cannot be replaced.
func (p *Profile) exportVerified(m Message, file FileView, target string) error {
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		return errors.New("choose a new export path")
	}
	draft := filepath.Join(filepath.Dir(target), ".peerfinch-export-"+randomID())
	if err := p.writeAttachment(m, file.Name, draft); err != nil {
		return errors.New("could not save a complete attachment")
	}
	defer os.Remove(draft)
	f, err := os.Open(draft)
	if err != nil {
		return errors.New("could not verify the saved attachment")
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, file.Size+1))
	if closeErr := f.Close(); err != nil || closeErr != nil || n != file.Size || hex.EncodeToString(h.Sum(nil)) != file.SHA256 {
		return errors.New("export incomplete or corrupt")
	}
	if err := os.Link(draft, target); err != nil {
		return errors.New("could not save the attachment at a new path")
	}
	return nil
}
