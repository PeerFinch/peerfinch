//go:build linux && !devicecheck

package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestSendDialogGTKIsolation(t *testing.T) {
	t.Setenv("DISPLAY", ":98.0")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XAUTHORITY", "/local/no-open")
	t.Setenv("PATH", "/untrusted")
	for _, key := range []string{"GJS_PATH", "GJS_DEBUG_OUTPUT", "GI_TYPELIB_PATH", "XDG_DATA_DIRS", "XDG_DATA_HOME", "GTK_MODULES", "LD_PRELOAD", "BASH_ENV"} {
		t.Setenv(key, "untrusted")
	}
	s := sendDialogFixture()
	s.Text = "test-private-words\n--html\n\"$(echo x)\""
	w, err := makeSendWindow(s)
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := sendGTK(t.Context(), w)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Path != "/usr/bin/gjs" || cmd.Dir != "/" ||
		!slices.Equal(cmd.Args, []string{cmd.Path, "-c", sendGTKScript}) ||
		!slices.Contains(cmd.Env, "GDK_BACKEND=x11") {
		t.Fatal("not using the fixed plain text desktop review")
	}
	metadata := strings.Join(append(cmd.Args, cmd.Env...), "\n")
	for _, value := range []string{"test-private-words", "untrusted", "--html", "--editable", s.Filename, s.Fingerprint, s.ID, s.ReplyTo, s.SHA256} {
		if strings.Contains(metadata, value) {
			t.Fatal("unsafe command line or environment")
		}
	}
	var data sendWindow
	err = json.NewDecoder(cmd.Stdin).Decode(&data)
	if err != nil || data != w {
		t.Fatal("review must pass intact through stdin")
	}
}

func TestSendDialogGTKLocalOnly(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XAUTHORITY", "")
	for _, display := range []string{"", "localhost:10", "example.org:0", "tcp/remote:1", ":0\n", "--help"} {
		t.Setenv("DISPLAY", display)
		if cmd, err := sendGTK(t.Context(), sendWindow{}); err == nil || cmd != nil {
			t.Fatal("accepted missing or nonlocal display")
		}
	}
	t.Setenv("DISPLAY", ":0")
	t.Setenv("XDG_RUNTIME_DIR", "/local/runtime")
	t.Setenv("WAYLAND_DISPLAY", "wayland-1")
	cmd, err := sendGTK(t.Context(), sendWindow{})
	if err != nil || !slices.Contains(cmd.Env, "GDK_BACKEND=wayland") || slices.Contains(cmd.Env, "DISPLAY=:0") {
		t.Fatal("expected one local Wayland target")
	}
	t.Setenv("WAYLAND_DISPLAY", "../other")
	if _, err := sendGTK(t.Context(), sendWindow{}); err == nil {
		t.Fatal("ambiguous display")
	}
}
