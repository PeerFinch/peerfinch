package main

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// A real read handle exercises the same share mode as readJSON on Windows.
// Keep the old value visible, including if a reader outlives all retries.
func TestWaitPreviewWindowsCheckpoint(t *testing.T) {
	for _, name := range []string{alertStateFile, ".alerts-seen.json"} {
		dir := t.TempDir()
		path := filepath.Join(dir, name)
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := func(v int) error { return publishJSON(path, v, replaceAlertCheckpoint) }
				check := func(v int) {
					t.Helper()
					var got int
					if err := readJSON(path, &got); err != nil || got != v {
						t.Fatalf("checkpoint = %d, want %d: %v", got, v, err)
					}
				}
				must(t, store(1))
				reader, err := os.Open(path)
				must(t, err)
				defer reader.Close()
				done := make(chan error, 1)
				go func() { done <- store(2) }()
				synctest.Wait()
				time.Sleep(22 * time.Millisecond)
				synctest.Wait()
				check(1)
				select {
				case err := <-done:
					t.Fatalf("did not wait for reader: %v", err)
				default:
				}
				must(t, reader.Close())
				must(t, <-done)
				check(2)
				held, err := os.Open(path)
				must(t, err)
				defer held.Close()
				start := time.Now()
				if err := store(3); err == nil || time.Since(start) > alertPoll {
					t.Fatal("expected bounded failure while checkpoint was in use")
				}
				check(2)
				must(t, held.Close())
				entries, err := os.ReadDir(dir)
				must(t, err)
				if len(entries) != 1 || entries[0].Name() != name {
					t.Fatal("failed replace left a draft")
				}
				must(t, store(4))
				check(4)
			})
		})
	}
}
