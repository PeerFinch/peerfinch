package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

// A static GTK dialog. Use direct bindings so Enter on a focused Cancel
// button always leaves the send pending, even after checking the box.
const sendGTKScript = `
imports.gi.versions.Gtk = "3.0";
imports.gi.versions.Gdk = "3.0";
const {Gdk, Gio, Gtk} = imports.gi;

function review() {
    const input = new Gio.DataInputStream({
        base_stream: new Gio.UnixInputStream({fd: 0, close_fd: false})
    });
    const doc = JSON.parse(input.read_line_utf8(null)[0]);
    if (input.read_line_utf8(null)[0] !== null) return "unavailable";

    Gtk.init(null);
    const dialog = new Gtk.Dialog({
        title: doc.Title, modal: true, window_position: Gtk.WindowPosition.CENTER,
        default_width: 600, default_height: 420, border_width: 8
    });
    const scroll = new Gtk.ScrolledWindow({
        shadow_type: Gtk.ShadowType.IN, overlay_scrolling: false,
        hscrollbar_policy: Gtk.PolicyType.NEVER, vscrollbar_policy: Gtk.PolicyType.ALWAYS
    });
    const view = new Gtk.TextView({
        editable: false, monospace: true, wrap_mode: Gtk.WrapMode.WORD_CHAR,
        top_margin: 6, bottom_margin: 6, left_margin: 8, right_margin: 8
    });
    const buffer = view.get_buffer();
    buffer.set_text(doc.Body, -1);
    buffer.place_cursor(buffer.get_start_iter());
    const intact = () => buffer.get_text(buffer.get_start_iter(), buffer.get_end_iter(), true) === doc.Body;
    if (!intact()) return "unavailable";
    scroll.add(view);
    const area = dialog.get_content_area();
    area.pack_start(scroll, true, true, 0);
    const check = new Gtk.CheckButton({label: doc.Check, active: false});
    area.pack_start(check, false, false, 6);
    const leave = dialog.add_button(doc.Leave, Gtk.ResponseType.CANCEL);
    const approve = dialog.add_button(doc.Approve, Gtk.ResponseType.OK);
    approve.sensitive = false;
    check.connect("toggled", () => { approve.sensitive = check.active; });
    dialog.set_default_response(Gtk.ResponseType.CANCEL);
    dialog.connect("key-press-event", (_, event) => {
        const [valid, key] = event.get_keyval();
        if (!valid || (key !== Gdk.KEY_Return && key !== Gdk.KEY_KP_Enter && key !== Gdk.KEY_ISO_Enter))
            return false;
        if (dialog.get_focus() === approve && check.active && approve.sensitive) approve.clicked();
        else leave.clicked();
        return true;
    });
    dialog.show_all();
    const fits = () => {
        const monitor = dialog.get_display().get_monitor_at_window(dialog.get_window());
        const area = monitor.get_workarea();
        const [width, height] = dialog.get_size();
        return width <= area.width && height <= area.height && view.get_allocated_height() > 0;
    };
    if (!fits()) return "unavailable";
    leave.grab_focus();
    const response = dialog.run();
    const yes = response === Gtk.ResponseType.OK && check.active && approve.sensitive && intact() && fits();
    dialog.destroy();
    return yes ? "approve" : "leave";
}
try { print(review()); } catch (_) { print("unavailable"); }
`

func sendGTK(ctx context.Context, w sendWindow) (*exec.Cmd, error) {
	data, err := json.Marshal(w)
	if err != nil {
		return nil, errSendDialog
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/gjs", "-c", sendGTKScript)
	cmd.Dir = "/"
	cmd.Stdin = bytes.NewReader(data)
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	// No project or home module search paths, loader settings or agent
	// credentials. Allow only the local display connection.
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C.UTF-8", "GSETTINGS_BACKEND=memory",
		"HOME=/dev/null", "XDG_CONFIG_HOME=/dev/null", "XDG_DATA_HOME=/dev/null",
		"XDG_DATA_DIRS=/usr/share", "GIO_USE_VFS=local",
		// Read-only review needs no input method service or bus autolaunch.
		"GTK_IM_MODULE=gtk-im-context-simple", "DBUS_SESSION_BUS_ADDRESS=unix:path=/dev/null"}
	display, wayland := os.Getenv("DISPLAY"), os.Getenv("WAYLAND_DISPLAY")
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if filepath.IsAbs(runtimeDir) {
		cmd.Env = append(cmd.Env, "XDG_RUNTIME_DIR="+runtimeDir)
	}
	if wayland != "" {
		if !filepath.IsAbs(runtimeDir) || !regexp.MustCompile("^wayland-[0-9]+$").MatchString(wayland) {
			return nil, errSendDialog
		}
		cmd.Env = append(cmd.Env, "GDK_BACKEND=wayland", "WAYLAND_DISPLAY="+wayland)
	} else {
		if !regexp.MustCompile("^:[0-9]+([.][0-9]+)?$").MatchString(display) {
			return nil, errSendDialog
		}
		cmd.Env = append(cmd.Env, "GDK_BACKEND=x11", "DISPLAY="+display)
		authority := os.Getenv("XAUTHORITY")
		if authority == "" && filepath.IsAbs(os.Getenv("HOME")) {
			authority = filepath.Join(os.Getenv("HOME"), ".Xauthority")
		}
		if authority != "" {
			if !filepath.IsAbs(authority) {
				return nil, errSendDialog
			}
			cmd.Env = append(cmd.Env, "XAUTHORITY="+authority)
		}
	}
	return cmd, nil
}

func nativeSendDialog(ctx context.Context, w sendWindow) (bool, error) {
	cmd, err := sendGTK(ctx, w)
	if err != nil {
		return false, err
	}
	// On Ubuntu the system gjs is a symlink to gjs-console.
	path, err := filepath.EvalSymlinks(cmd.Path)
	if err != nil || path != "/usr/bin/gjs" && path != "/usr/bin/gjs-console" {
		return false, errSendDialog
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&022 != 0 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return false, errSendDialog
	}
	cmd.Path = path
	result, err := cmd.Output()
	if err != nil || ctx.Err() != nil {
		return false, errSendDialog
	}
	switch string(result) {
	case "approve\n":
		return true, nil
	case "leave\n":
		return false, nil
	default:
		return false, errSendDialog
	}
}
