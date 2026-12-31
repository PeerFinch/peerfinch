//go:build !windows && !darwin

package main

import "os"

// Dot-prefixed path components are already excluded by validHandoffPaths.
func handoffVisible(_ os.FileInfo) bool { return true }
