package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Each observer owns one queue. Only its polling goroutine calls prepare
// and emit, in sequence. A refresh never changes the destination thread.
type codexQueue struct {
	thread  string
	resolve func() (string, error)
	path    string
	info    os.FileInfo
}

func (t chatTarget) codexAdapter(ctx context.Context) (chatAdapter, error) {
	path, err := codexBinary()
	if err != nil {
		return chatAdapter{}, errQueue
	}
	q := &codexQueue{thread: t.Session, resolve: codexResolver(path, bundledCodex)}
	if err := q.prepare(ctx); err != nil {
		return chatAdapter{}, errQueue
	}
	return chatAdapter{result: "queued", prepare: q.prepare, emit: q.emit, recheck: func(ctx context.Context) error {
		q.info = nil
		return q.prepare(ctx)
	}}, nil
}

// A Store update replaces a versioned directory. A long-lived process
// cannot rely on its inherited PATH to point at the newly registered app.
// Never fall through from that app to an unrelated command in PATH.
func codexResolver(original string, bundle func() string) func() (string, error) {
	initial, err := os.Stat(original)
	if err != nil {
		return func() (string, error) { return "", err }
	}
	if path := bundle(); path != "" {
		// SameFile may need an exclusive handle on Windows. An exact
		// registered path is sufficient even when the running app holds it.
		same := path == original || runtime.GOOS == "windows" && strings.EqualFold(path, original)
		if !same {
			app, err := os.Stat(path)
			same = err == nil && os.SameFile(initial, app)
		}
		if same {
			return func() (string, error) {
				if path := bundle(); path != "" {
					return path, nil
				}
				return "", os.ErrNotExist
			}
		}
	}

	// Standalone CLI installations normally update in place. Accept a
	// different location only for a previously present, identical copy.
	// Do not execute an arbitrary new PATH match, even for queue --help.
	var copies []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) || (runtime.GOOS == "windows" && len(filepath.VolumeName(dir)) != 2) {
			continue
		}
		path := filepath.Join(dir, filepath.Base(original))
		if path == original {
			continue
		}
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && info.Size() == initial.Size() && !os.SameFile(info, initial) {
			copies = append(copies, path)
		}
	}
	var digest string
	if len(copies) > 0 {
		digest = codexDigest(original, initial.Size())
	}
	return func() (string, error) {
		_, err := os.Stat(original)
		if !errors.Is(err, os.ErrNotExist) {
			return original, err
		}
		for _, path := range copies {
			if digest != "" && installedCodex(path) != "" && codexDigest(path, initial.Size()) == digest {
				return path, nil
			}
		}
		return "", err
	}
}

func codexDigest(path string, size int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return ""
	}
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(f, size+1)); err != nil || n != size {
		return ""
	}
	return string(h.Sum(nil))
}

func codexCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = os.TempDir()
	cmd.Env = alertEnv("codex")
	hideAlertWindow(cmd)
	return cmd
}

// Probe only a new or changed executable. No thread or cue is passed
// until both queue flags have been verified.
func (q *codexQueue) prepare(ctx context.Context) error {
	if q.info != nil {
		info, err := os.Stat(q.path)
		if err == nil && os.SameFile(q.info, info) && q.info.Size() == info.Size() && q.info.ModTime().Equal(info.ModTime()) {
			return nil
		}
	}
	path, err := q.resolve()
	if err != nil {
		return queueError("resolve", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return queueError("resolve", err)
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := codexCommand(probe, path, "queue", "--help")
	cmd.WaitDelay = time.Second
	help, err := cmd.Output()
	if err != nil {
		if probe.Err() != nil {
			err = probe.Err()
		}
		return queueError("probe", err)
	}
	if !bytes.Contains(help, []byte("--thread")) || !bytes.Contains(help, []byte("--message")) {
		return queueError("probe", errQueue)
	}
	q.path, q.info = path, info
	return nil
}

func (q *codexQueue) emit(ctx context.Context, cue string) error {
	cmd := codexCommand(ctx, q.path, "queue", "--thread", q.thread, "--message", cue)
	if err := cmd.Start(); err != nil {
		// The updater can move the binary between the probe and Start.
		q.info = nil
		return queueError("start", err)
	}
	if err := cmd.Wait(); err != nil {
		// Even a nonzero exit can follow a successful submission.
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return queueError("wait", err)
	}
	return nil
}

// Persist only bounded diagnostics. Never retain stderr, user paths,
// session IDs, received data or the command line.
type queueFailure struct {
	Stage string `json:"stage"`
	Kind  string `json:"kind"`
	Code  int    `json:"os_code,omitempty"`
	At    int64  `json:"at"`
}

func (e *queueFailure) Error() string { return "Codex queue " + e.Stage + ": " + e.Kind }

func queueError(stage string, err error) *queueFailure {
	e := &queueFailure{Stage: stage, Kind: "unavailable", At: time.Now().UnixMilli()}
	var errno syscall.Errno
	var exit *exec.ExitError
	if errors.As(err, &errno) {
		e.Code = int(errno)
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		e.Kind = "not_found"
	case errors.Is(err, os.ErrPermission):
		e.Kind = "permission_denied"
	case errors.Is(err, context.DeadlineExceeded):
		e.Kind = "timeout"
	case errors.Is(err, errQueue):
		e.Kind = "unsupported"
	case errors.As(err, &exit):
		e.Kind = "nonzero_exit"
	}
	return e
}
