package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// This entry point is local CLI only. No file names are accepted by MCP or
// obtained from messages. The owner must identify a trusted, fully local
// checkout and a trusted Git on PATH. Only regular text changes are supported.
const stagedLimit = 128 << 10
const stagedNearbyLines = 40

var (
	errStagedRepo    = errors.New("use the root of an approved local Git checkout with a trusted system Git. No review sent")
	errStagedFiles   = errors.New("select one to four exact, visible, non-sensitive paths with staged text changes in each. If you only saved a file, check the staged changes in your editor. Check additions, deletions or folder replacements. No review sent")
	errStagedRead    = errors.New("could not verify the selected staged changes locally. Check Git and the selection without sharing the raw error. No review sent")
	errStagedChanged = errors.New("the staged selection changed while being read. Check the selection again. No review sent")
	errStagedText    = errors.New("the selection needs nonempty UTF-8 text changes, files up to 8 MiB and a patch up to 128 KiB. No review sent")
	stagedSensitive  = regexp.MustCompile(`(?i)(^|[/_. -])(id_(rsa|dsa|ecdsa|ed25519)|credentials?|tokens?|secrets?|keychain|private[-_ ]?key|passwords?|passwd|kubeconfig|service[-_ ]?account|keystore)([/_. -]|$)|\.(p12|pfx|pem|key|jks|kdbx|crt|der|env)$`)
)

type stagedChange struct {
	Path          string `json:"path"`
	FileNumber    int    `json:"file_number,omitempty"`
	Citation      string `json:"citation,omitempty"`
	Status        string `json:"status"`
	BeforeMode    string `json:"before_mode"`
	AfterMode     string `json:"after_mode"`
	Patch         string `json:"patch"`
	before, after string // Full local object IDs. Never shown or sent.
	nearbyHunks   string // Only for an explicitly extended local review. Never saved.
	afterSHA256   string // Raw index content for local comparison only. Excluded from stagedVersion.
}

func stagedVersion(changes []stagedChange) string {
	// Bind the exact ordered set, modes and both complete object identities as
	// well as the actual hunks. Differences outside hunk context matter too.
	var data bytes.Buffer
	data.WriteString("PeerFinch local staged changes v1\n")
	enc := json.NewEncoder(&data)
	for _, c := range changes {
		_ = enc.Encode([7]string{c.Path, c.Status, c.BeforeMode, c.AfterMode, c.before, c.after, c.Patch})
	}
	return hash(data.Bytes())
}

func validStagedFiles(files []string) bool {
	if !validHandoffPaths(files) {
		return false
	}
	for _, path := range files {
		if stagedSensitive.MatchString(path) {
			return false
		}
	}
	return true
}

// Capture Git output in memory only. A warning, a truncation, a prompt or
// any other error fails the whole capture. Git diagnostics can contain paths.
type stagedOutput struct {
	data  []byte
	limit int
	over  bool
}

func (o *stagedOutput) Write(p []byte) (int, error) {
	if len(p) > o.limit-len(o.data) {
		o.over = true
		return 0, errStagedRead
	}
	o.data = append(o.data, p...)
	return len(p), nil
}

type stagedGitReader struct {
	exe, dir, empty string
	committed       bool
}

func (g stagedGitReader) run(ctx context.Context, limit int, input string, args ...string) ([]byte, error) {
	// Reset the monitor. Git 2.35.1 and older can execute a hook named
	// "false" for a boolean override. An empty value disables both modes.
	pre := []string{"--git-dir=" + g.dir, "--work-tree=" + g.empty, "--no-pager", "--no-optional-locks", "--no-replace-objects", "--literal-pathspecs",
		"-c", "core.fsmonitor=", "-c", "core.hooksPath=" + g.empty, "-c", "core.attributesFile=" + os.DevNull,
		"-c", "diff.orderFile=" + os.DevNull, "-c", "protocol.allow=never"}
	cmd := exec.CommandContext(ctx, g.exe, append(pre, args...)...)
	cmd.Dir = g.empty
	cmd.Env = []string{"PATH=" + filepath.Dir(g.exe), "HOME=" + g.empty, "USERPROFILE=" + g.empty, "XDG_CONFIG_HOME=" + g.empty, "LC_ALL=C", "LANG=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL="}
	if g.committed {
		// Ignore checkout attributes from the index and local rewrites
		// of commit ancestry through a legacy graft file.
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+filepath.Join(g.empty, "index"), "GIT_GRAFT_FILE="+filepath.Join(g.empty, "grafts"))
	}
	for _, name := range []string{"SYSTEMROOT", "WINDIR"} {
		if value := os.Getenv(name); value != "" {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdin = strings.NewReader(input)
	out, warn := stagedOutput{limit: limit}, stagedOutput{}
	cmd.Stdout, cmd.Stderr = &out, &warn
	if err := cmd.Run(); err != nil || ctx.Err() != nil || warn.over || out.over {
		if out.over && limit >= stagedLimit {
			return nil, errStagedText
		}
		return nil, errStagedRead
	}
	return out.data, nil
}

func (g stagedGitReader) metadata(ctx context.Context, files []string, view stagedView) ([]byte, []byte, error) {
	// A literal path can still name a directory on one side of the diff.
	// Require the complete, NUL-delimited set BEFORE generating any patch.
	args := []string{"diff", "--cached", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--no-abbrev", "--raw", "-z", "--"}
	diff, err := g.run(ctx, 8192, "", append(args, files...)...)
	if err != nil || view != stagedReportIndex {
		return diff, nil, err
	}
	// A cached diff does not identify unchanged entries. Pin every selected
	// stage-zero object before reading any blob, and again after the reads.
	args = []string{"ls-files", "--stage", "-z", "--"}
	index, err := g.run(ctx, 8192, "", append(args, files...)...)
	return diff, index, err
}

func stagedID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	for _, x := range id {
		if (x < '0' || x > '9') && (x < 'a' || x > 'f') {
			return false
		}
	}
	return true
}
func stagedRecords(raw []byte, files []string, view stagedView) ([]stagedChange, error) {
	fields := bytes.Split(raw, []byte{0})
	if len(fields) != 2*len(files)+1 || len(fields[len(fields)-1]) != 0 {
		return nil, errStagedFiles
	}
	expected := slices.Clone(files)
	slices.Sort(expected)
	list := make([]stagedChange, 0, len(files))
	for i, name := range expected {
		meta := strings.Split(string(fields[2*i]), " ")
		if string(fields[2*i+1]) != name || len(meta) != 5 || !strings.HasPrefix(meta[0], ":") || len(meta[2]) != len(meta[3]) || !stagedID(meta[2]) || !stagedID(meta[3]) {
			return nil, errStagedFiles
		}
		c := stagedChange{Path: name, Status: meta[4], BeforeMode: meta[0][1:], AfterMode: meta[1], before: meta[2], after: meta[3]}
		valid := func(mode, id string, absent bool) bool {
			zero := strings.Trim(id, "0") == ""
			if absent {
				return mode == "000000" && zero
			}
			return !zero && (mode == "100644" || mode == "100755")
		}
		// Byte-only comparisons can include toggling the executable bit.
		// Patch views still require an actual change to the file contents.
		canMatch := view == stagedReportIndex && c.Status == "M" && c.BeforeMode != c.AfterMode
		if (c.Status != "A" && c.Status != "D" && c.Status != "M") || (c.before == c.after && !canMatch) ||
			!valid(c.BeforeMode, c.before, c.Status == "A") || !valid(c.AfterMode, c.after, c.Status == "D") {
			return nil, errStagedFiles
		}
		list = append(list, c)
	}
	return list, nil
}

func (g stagedGitReader) checkBlobs(ctx context.Context, changes []stagedChange) error {
	var ids []string
	for _, c := range changes {
		if c.Status != "A" && c.Status != reportUnchanged {
			ids = append(ids, c.before)
		}
		if c.Status != "D" {
			ids = append(ids, c.after)
		}
	}
	data, err := g.run(ctx, 2048, strings.Join(ids, "\n")+"\n", "cat-file", "--batch-check")
	if err != nil {
		return err
	}
	rows := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(rows) != len(ids) {
		return errStagedRead
	}
	for i, id := range ids {
		size, ok := strings.CutPrefix(rows[i], id+" blob ")
		n, e := strconv.ParseUint(size, 10, 64)
		if !ok || e != nil {
			return errStagedRead
		}
		if n > handoffFileLimit {
			return errStagedText
		}
	}
	return nil
}

// Compare only the selected immutable blobs. A concurrently replaced index
// cannot cause an unselected child of a directory to be read for the patch.
func (g stagedGitReader) hunks(ctx context.Context, c *stagedChange, view stagedView) ([]byte, error) {
	lines := 3
	if view == stagedNearby {
		lines = stagedNearbyLines
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--full-index", "--diff-algorithm=myers", "--unified=" + strconv.Itoa(lines)}
	if view != stagedConnected {
		args = append(args, "--inter-hunk-context=0")
	}
	args = append(args, c.before, c.after, "--")
	raw, err := g.run(ctx, stagedLimit+2048, "", args...)
	if err != nil {
		return nil, err
	}
	i := bytes.Index(raw, []byte("\n@@ -"))
	if i < 0 || !bytes.Contains(raw[:i], []byte("\nindex "+c.before+".."+c.after+" ")) {
		return nil, errStagedText
	}
	hunks := raw[i+1:]
	if view != stagedConnected {
		// Git can include a guessed function name from outside the
		// permitted window in each hunk header. Retain only the ranges.
		var out bytes.Buffer
		for len(hunks) > 0 {
			line, rest, newline := bytes.Cut(hunks, []byte{'\n'})
			if bytes.HasPrefix(line, []byte("@@ -")) {
				end := bytes.Index(line, []byte(" @@"))
				if end < 0 {
					return nil, errStagedText
				}
				line = line[:end+3]
			}
			out.Write(line)
			if newline {
				out.WriteByte('\n')
			}
			hunks = rest
		}
		return out.Bytes(), nil
	}
	return hunks, nil
}

func (g stagedGitReader) patch(ctx context.Context, c *stagedChange, view stagedView, lf lineEndingDigests) ([]byte, error) {
	if view == stagedReportIndex && (c.Status == reportUnchanged || c.before == c.after) {
		// No hunk and no patch budget for a file unchanged from HEAD.
		raw, err := g.run(ctx, handoffFileLimit, "", "cat-file", "blob", c.after)
		if err != nil {
			return nil, err
		}
		if len(raw) == 0 || !stagedText(raw) {
			return nil, errStagedText
		}
		c.setIndexHashes(raw, lf)
		return nil, nil
	}
	if c.Status == "M" {
		// A hunk can be valid UTF-8 while unchanged lines are binary. Validate
		// both pinned regular objects privately. Only the selected hunks leave
		// this function. checkBlobs already bounded the size of each object.
		for _, id := range []string{c.before, c.after} {
			original, err := g.run(ctx, handoffFileLimit, "", "cat-file", "blob", id)
			if err != nil {
				return nil, err
			}
			if !stagedText(original) {
				return nil, errStagedText
			}
			if id == c.after {
				c.setIndexHashes(original, lf)
			}
		}
		// The canonical local version always uses the narrow view.
		if view == stagedNearby {
			view = stagedLocal
		}
		return g.hunks(ctx, c, view)
	}
	id, sign := c.after, byte('+')
	if c.Status == "D" {
		id, sign = c.before, '-'
	}
	raw, err := g.run(ctx, stagedLimit, "", "cat-file", "blob", id)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, errStagedText
	}
	count := bytes.Count(raw, []byte{'\n'})
	if raw[len(raw)-1] != '\n' {
		count++
	}
	if len(raw)+count > stagedLimit {
		return nil, errStagedText
	}
	var patch bytes.Buffer
	if sign == '+' {
		c.setIndexHashes(raw, lf)
		fmt.Fprintf(&patch, "@@ -0,0 +1,%d @@\n", count)
	} else {
		fmt.Fprintf(&patch, "@@ -1,%d +0,0 @@\n", count)
	}
	for _, line := range bytes.SplitAfter(raw, []byte{'\n'}) {
		if len(line) > 0 {
			patch.WriteByte(sign)
			patch.Write(line)
		}
	}
	if raw[len(raw)-1] != '\n' {
		patch.WriteString("\n\\ No newline at end of file\n")
	}
	return patch.Bytes(), nil
}

func stagedText(data []byte) bool {
	return utf8.Valid(data) && !bytes.ContainsAny(data, "\x00\x1b")
}

func stagedOutside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))) || err != nil && !strings.EqualFold(filepath.VolumeName(root), filepath.VolumeName(path))
}

type stagedView uint8

const (
	stagedConnected   stagedView = iota // Preserve versions for existing connected reviews.
	stagedLocal                         // Bound hunk windows independently of repository settings.
	stagedNearby                        // Also return the explicitly approved local context.
	stagedReportIndex                   // Only local index comparisons can include unchanged files.
)

func readStagedChanges(ctx context.Context, files []string) ([]stagedChange, error) {
	return readStagedContext(ctx, files, stagedConnected, "")
}

// Always derive the canonical three-line patch for version and handoff checks.
// A separate view, generated from the same blob IDs before the final index
// check, may replace it only in an approved local reviewer's response.
func readStagedContext(ctx context.Context, files []string, view stagedView, expected string) ([]stagedChange, error) {
	return readStagedContextWithLF(ctx, files, view, expected, nil)
}

// Callers remove the isolated work tree after the final verification.
func newStagedGitReader(committed bool) (stagedGitReader, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return stagedGitReader{}, errStagedRepo
	}
	root, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return stagedGitReader{}, errStagedRepo
	}
	dir, err := stagedDirectory(root, committed)
	if err != nil {
		return stagedGitReader{}, err
	}
	exe, err := exec.LookPath("git")
	if err != nil || !filepath.IsAbs(exe) {
		return stagedGitReader{}, errStagedRepo
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil || !stagedOutside(root, exe) {
		return stagedGitReader{}, errStagedRepo
	}
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil || !filepath.IsAbs(tmp) || !stagedOutside(root, tmp) {
		return stagedGitReader{}, errStagedRepo
	}
	empty, err := os.MkdirTemp(tmp, "peerfinch-selection-")
	if err != nil {
		return stagedGitReader{}, errStagedRepo
	}
	return stagedGitReader{exe, dir, empty, committed}, nil
}

func (g stagedGitReader) patches(ctx context.Context, changes []stagedChange, view stagedView, lf lineEndingDigests) error {
	if err := g.checkBlobs(ctx, changes); err != nil {
		return err
	}
	total := 0
	for i := range changes {
		patch, err := g.patch(ctx, &changes[i], view, lf)
		if err != nil {
			return err
		}
		total += len(patch)
		if total > stagedLimit || !stagedText(patch) {
			return errStagedText
		}
		changes[i].Patch = string(patch)
	}
	return nil
}

func readStagedContextWithLF(ctx context.Context, files []string, view stagedView, expected string, lf lineEndingDigests) ([]stagedChange, error) {
	if !validStagedFiles(files) {
		return nil, errStagedFiles
	}
	if ctx.Err() != nil {
		return nil, errStagedRead
	}
	g, err := newStagedGitReader(false)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(g.empty)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	meta, index, err := g.metadata(ctx, files, view)
	if err != nil {
		return nil, err
	}
	var changes []stagedChange
	if view == stagedReportIndex {
		changes, err = reportIndexRecords(meta, index, files)
	} else {
		changes, err = stagedRecords(meta, files, view)
	}
	if err != nil {
		return nil, err
	}
	if err := g.patches(ctx, changes, view, lf); err != nil {
		return nil, err
	}
	if view == stagedNearby {
		// Do not produce an expanded patch for a different version, even
		// for an internal comparison. Pin the entire selection first.
		if expected != "" && stagedVersion(changes) != expected {
			return nil, errStagedChanged
		}
		expanded := 0
		for i := range changes {
			c := &changes[i]
			// Added and deleted files already contain all their lines.
			c.nearbyHunks = c.Patch
			if c.Status == "M" {
				patch, err := g.hunks(ctx, c, stagedNearby)
				if err != nil {
					return nil, err
				}
				if !stagedText(patch) {
					return nil, errStagedText
				}
				c.nearbyHunks = string(patch)
			}
			expanded += len(c.nearbyHunks)
			if expanded > stagedLimit {
				return nil, errStagedText
			}
		}
	}
	final, finalIndex, err := g.metadata(ctx, files, view)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(meta, final) || !bytes.Equal(index, finalIndex) || ctx.Err() != nil {
		return nil, errStagedChanged
	}
	return changes, nil
}
