package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// The configuration helper emits a local snippet. It never writes a harness
// config file, copies environment secrets, or decides which workspaces to trust.
func configSnippet(out io.Writer, p *Profile, shape, binary string) error {
	args := []string{"mcp", p.path}
	if path, err := defaultPath(); err == nil && p.path == path {
		args = []string{"connect"}
	}
	if p.owner != "" {
		args = []string{"as", p.self.Name, "connect"}
	}
	encode := json.NewEncoder(out)
	encode.SetIndent("", "  ")
	encode.SetEscapeHTML(false)
	switch shape {
	case "codex", "codex-inbox":
		quote := func(s string) string { b, _ := json.Marshal(s); return string(b) }
		raw, _ := json.Marshal(args)
		params := string(raw)
		if len(args) == 2 {
			params = `["mcp", ` + quote(p.path) + "]"
		}
		_, err := fmt.Fprintf(out, "[mcp_servers.peerfinch]\ncommand = %s\nargs = %s\nenv_vars = [\"CODEX_HOME\"]\n", quote(binary), params)
		if err == nil && shape == "codex-inbox" {
			_, err = fmt.Fprintln(out, `enabled_tools = ["peerfinch_contacts", "peerfinch_inbox"]`)
		}
		return err
	case "opencode":
		return encode.Encode(map[string]any{"mcp": map[string]any{"peerfinch": map[string]any{
			"type": "local", "command": append([]string{binary}, args...), "enabled": true,
		}}})
	case "openclaw":
		return encode.Encode(map[string]any{"mcp": map[string]any{"servers": map[string]any{"peerfinch": map[string]any{
			"command": binary, "args": args,
		}}}})
	case "stdio":
		return encode.Encode(map[string]any{"mcpServers": map[string]any{"peerfinch": map[string]any{
			"command": binary, "args": args,
		}}})
	default:
		return errors.New("expected codex, codex-inbox, opencode, openclaw or stdio")
	}
}
func outputConfig(p *Profile, shape string) error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	return configSnippet(os.Stdout, p, shape, bin)
}
