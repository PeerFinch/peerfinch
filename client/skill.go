package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

//go:embed plugins/peerfinch/skills/peerfinch/SKILL.md
var skillDocument []byte
var errSkill = errors.New("use skill status|install|remove [claude|codex] inside the intended host")
var errSkillExists = errors.New("there is a different PeerFinch skill here. No changes made")

// A text-only skill. Never edit a workspace, shell profile, hook, startup
// command, host permissions, or another skill. Only remove the exact file
// installed by this version. A plugin installed by the host is host-managed.
func skillCommand(args []string, out io.Writer) error {
	if len(args) < 1 || len(args) > 2 || args[0] != "status" && args[0] != "install" && args[0] != "remove" {
		return errSkill
	}
	var host string
	if len(args) == 2 {
		host = args[1]
	} else if t, err := detectChat(""); err == nil {
		host = t.Host
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return errSkill
	}
	var root string
	switch host {
	case "claude":
		root = os.Getenv("CLAUDE_CONFIG_DIR")
		if root == "" {
			root = filepath.Join(home, ".claude")
		}
	case "codex":
		root = filepath.Join(home, ".agents")
	default:
		return errSkill
	}
	if !filepath.IsAbs(root) {
		return errSkill
	}
	dir := filepath.Join(root, "skills", "peerfinch")
	file := filepath.Join(dir, "SKILL.md")
	for _, component := range []string{root, filepath.Dir(dir), dir} {
		info, e := os.Lstat(component)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errSkillExists
		}
	}
	state := "missing"
	if s, e := os.Lstat(file); e == nil {
		state = "different"
		if s.Mode().IsRegular() && s.Size() == int64(len(skillDocument)) {
			if content, e := os.ReadFile(file); e == nil && bytes.Equal(content, skillDocument) {
				state = "installed"
			}
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if state == "different" && args[0] != "status" {
		return errSkillExists
	}
	if args[0] == "install" && state == "missing" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		f, e := os.OpenFile(file, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, e = f.Write(skillDocument)
		ce := f.Close()
		if e != nil || ce != nil {
			_ = os.Remove(file)
			return errors.New("cannot save the skill")
		}
		state = "installed"
	}
	if args[0] == "remove" && state == "installed" {
		if err := os.Remove(file); err != nil {
			return err
		}
		_ = os.Remove(dir)
		state = "missing"
	}
	return json.NewEncoder(out).Encode(map[string]string{"host": host, "skill": "peerfinch", "state": state})
}
