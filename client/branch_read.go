package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Require an exact local ref. Never guess a remote or pass revision syntax
// from the request to Git. A remote-tracking ref is only a local snapshot.
var branchRefPart = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}_.-]*$`)

func validBranchBase(base string) bool {
	if len(base) > 512 || strings.Contains(base, "..") {
		return false
	}
	name, local := strings.CutPrefix(base, "refs/heads/")
	if !local {
		var remote bool
		name, remote = strings.CutPrefix(base, "refs/remotes/")
		if !remote || !strings.Contains(name, "/") {
			return false
		}
	}
	for part := range strings.SplitSeq(name, "/") {
		if !branchRefPart.MatchString(part) || part == "HEAD" || strings.HasSuffix(part, ".") ||
			strings.HasSuffix(part, ".lock") || stagedID(strings.ToLower(part)) {
			return false
		}
	}
	return true
}

type branchTips struct {
	base, head string
}

// Verify both exact ref names together. Only direct commit refs qualify.
// The HEAD marker also catches a checkout of another branch at the same tip.
func (g stagedGitReader) branchTips(ctx context.Context, base, head string) (branchTips, error) {
	raw, err := g.run(ctx, 4096, "", "for-each-ref", "--count=3",
		"--format=%(HEAD)%00%(refname)%00%(objectname)%00%(objecttype)%00%(symref)", base, head)
	if stagedReferenceText(filepath.Join(g.dir, "HEAD"), "ref: ") != head {
		return branchTips{}, errStagedChanged
	}
	if err != nil {
		return branchTips{}, err
	}
	var tips branchTips
	for row := range strings.SplitSeq(strings.TrimSuffix(string(raw), "\n"), "\n") {
		fields := strings.Split(row, "\x00")
		if len(fields) != 5 || !stagedID(fields[2]) || fields[3] != "commit" || fields[4] != "" {
			return branchTips{}, errStagedRead
		}
		switch {
		case fields[0] == " " && fields[1] == base && tips.base == "":
			tips.base = fields[2]
		case fields[0] == "*" && fields[1] == head && tips.head == "":
			tips.head = fields[2]
		default:
			return branchTips{}, errStagedRead
		}
	}
	if tips.base == "" || len(tips.base) != len(tips.head) {
		return branchTips{}, errStagedRead
	}
	return tips, nil
}

func (g stagedGitReader) checkBranchHistory(ctx context.Context) error {
	// The marker gives --get-regexp a known match. Reject partial clones
	// before asking Git for object types, even if some objects are local.
	config, err := g.run(ctx, 256, "", "-c", "peerfinch.branchreader=local", "config", "--name-only", "--get-regexp",
		`^(peerfinch\.branchreader|extensions\.partialclone|remote\..*\.(promisor|partialclonefilter))$`)
	if err != nil || string(config) != "peerfinch.branchreader\n" {
		return errStagedRead
	}
	shallow, err := g.run(ctx, 16, "", "rev-parse", "--is-shallow-repository")
	if err != nil || string(shallow) != "false\n" {
		return errStagedRead
	}
	return nil
}

func (g stagedGitReader) branchMergeBase(ctx context.Context, tips branchTips) (string, error) {
	// Without --all Git could silently choose one of several best ancestors.
	raw, err := g.run(ctx, 65, "", "merge-base", "--all", tips.base, tips.head)
	merge := strings.TrimSuffix(string(raw), "\n")
	if err != nil || !stagedID(merge) || len(merge) != len(tips.head) {
		return "", errStagedRead
	}
	return merge, nil
}

func (g stagedGitReader) branchMetadata(ctx context.Context, files []string, merge, head string) ([]byte, error) {
	args := []string{"diff-tree", "-r", "--no-commit-id", "--no-ext-diff", "--no-textconv", "--no-color",
		"--no-renames", "--no-abbrev", "--raw", "-z", merge, head, "--"}
	return g.run(ctx, 8192, "", append(args, files...)...)
}

func readBranchChanges(ctx context.Context, files []string, base string) ([]stagedChange, string, error) {
	if !validStagedFiles(files) {
		return nil, "", errStagedFiles
	}
	if !validBranchBase(base) || ctx.Err() != nil {
		return nil, "", errStagedRead
	}
	if !patchOutsideCheckout(os.TempDir()) {
		return nil, "", errStagedRepo
	}
	g, err := newStagedGitReader(true)
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(g.empty)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	// Read the direct target, including on Git without symbolic-ref --no-recurse.
	head := stagedReferenceText(filepath.Join(g.dir, "HEAD"), "ref: ")
	if !strings.HasPrefix(head, "refs/heads/") || !validBranchBase(head) {
		return nil, "", errStagedRead
	}
	if base == head {
		return nil, "", errStagedFiles
	}
	if err := g.checkBranchHistory(ctx); err != nil {
		return nil, "", err
	}
	tips, err := g.branchTips(ctx, base, head)
	if err != nil {
		return nil, "", err
	}
	merge, err := g.branchMergeBase(ctx, tips)
	if err != nil {
		return nil, "", err
	}
	meta, err := g.branchMetadata(ctx, files, merge, tips.head)
	if err != nil {
		return nil, "", err
	}
	changes, err := stagedRecords(meta, files, stagedLocal)
	if err != nil {
		return nil, "", err
	}
	if err := g.patches(ctx, changes, stagedLocal, nil); err != nil {
		return nil, "", err
	}
	version := hash([]byte(strings.Join([]string{
		"PeerFinch local branch changes v1", base, head, tips.base, tips.head, merge, stagedVersion(changes),
	}, "\n")))

	// Recheck in reverse order. Identical hunks cannot stand in for the
	// original branch, base or commits if either ref moved during capture.
	final, err := g.branchMetadata(ctx, files, merge, tips.head)
	if err != nil || !bytes.Equal(meta, final) {
		return nil, "", errStagedChanged
	}
	if err := g.checkBranchHistory(ctx); err != nil {
		return nil, "", errStagedChanged
	}
	if current, err := g.branchMergeBase(ctx, tips); err != nil || current != merge {
		return nil, "", errStagedChanged
	}
	if current, err := g.branchTips(ctx, base, head); err != nil || current != tips || ctx.Err() != nil {
		return nil, "", errStagedChanged
	}
	return changes, version, nil
}
