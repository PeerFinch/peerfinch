//go:build !windows

package main

import "runtime"

func bundledCodex() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	return installedCodex(
		"/Applications/Codex.app/Contents/Resources/codex",
		"/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex",
	)
}
