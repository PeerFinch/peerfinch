package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
)

// Linked worktrees have one independent index per checkout. Accept only a
// standard local worktree with a backlink to this exact folder, never a
// parent checkout, submodule or an arbitrary redirected Git directory.
func stagedDirectory(root string, committed bool) (string, error) {
	marker := filepath.Join(root, ".git")
	info, err := os.Lstat(marker)
	if err != nil {
		return "", errStagedRepo
	}
	dir := marker
	if info.IsDir() {
		if _, err := os.Lstat(filepath.Join(dir, "commondir")); !os.IsNotExist(err) {
			return "", errStagedRepo
		}
	} else {
		admin := stagedReference(marker, "gitdir: ")
		entries := filepath.Dir(admin)
		common := filepath.Dir(entries)
		if admin == "" || filepath.Base(entries) != "worktrees" || filepath.Base(common) != ".git" {
			return "", errStagedRepo
		}
		for _, d := range []string{admin, entries, common} {
			if stat, err := os.Lstat(d); err != nil || !stat.IsDir() {
				return "", errStagedRepo
			}
		}
		if stagedReference(filepath.Join(admin, "commondir"), "") != common {
			return "", errStagedRepo
		}
		back := stagedReference(filepath.Join(admin, "gitdir"), "")
		other, err := os.Lstat(back)
		if err != nil || !os.SameFile(info, other) {
			return "", errStagedRepo
		}
		dir = admin
	}
	for _, name := range []string{"index", "HEAD"} {
		if committed && name == "index" {
			continue
		}
		if stat, err := os.Lstat(filepath.Join(dir, name)); err != nil || !stat.Mode().IsRegular() {
			return "", errStagedRepo
		}
	}
	return dir, nil
}

func stagedReference(filename, prefix string) string {
	ref := stagedReferenceText(filename, prefix)
	if ref == "" {
		return ""
	}
	target := filepath.FromSlash(ref)
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(filename), target)
	}
	return filepath.Clean(target)
}

func stagedReferenceText(filename, prefix string) string {
	stat, err := os.Lstat(filename)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > 8192 {
		return ""
	}
	f, err := os.Open(filename)
	if err != nil {
		return ""
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(stat, opened) {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || int64(len(data)) != stat.Size() {
		return ""
	}
	ref, ok := bytes.CutPrefix(data, []byte(prefix))
	if !ok {
		return ""
	}
	ref = bytes.TrimSuffix(bytes.TrimSuffix(ref, []byte("\n")), []byte("\r"))
	if len(ref) == 0 || bytes.ContainsAny(ref, "\r\n\x00") {
		return ""
	}
	return string(ref)
}
