package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"time"
)

// Static JavaScript for Automation uses AppKit in osascript's own process.
// It never asks another application to open or display anything. Only the
// pipe carries the JSON document. Nothing in it is interpreted as source.
const sendMacScript = `
ObjC.import("AppKit")
ObjC.import("CoreGraphics")
function onConsole(uid) {
    var s = ObjC.deepUnwrap($.CGSessionCopyCurrentDictionary())
    return !!s && !!s.kCGSSessionOnConsoleKey && !!s.kCGSessionLoginDoneKey &&
        s.kCGSSessionUserIDKey === uid && !s.CGSSessionScreenIsLocked
}
function run() {
    var input = $.NSFileHandle.fileHandleWithStandardInput.readDataToEndOfFile
    var doc = JSON.parse(ObjC.unwrap($.NSString.alloc.initWithDataEncoding(input, $.NSUTF8StringEncoding)))
    if (!onConsole(doc.UID)) return "unavailable"
    var app = $.NSApplication.sharedApplication
    app.setActivationPolicy($.NSApplicationActivationPolicyAccessory)

    var scroll = $.NSScrollView.alloc.initWithFrame($.NSMakeRect(0, 0, 540, 340))
    scroll.hasVerticalScroller = true
    scroll.hasHorizontalScroller = false
    scroll.borderType = $.NSBezelBorder
    var size = scroll.contentSize
    var view = $.NSTextView.alloc.initWithFrame($.NSMakeRect(0, 0, size.width, size.height))
    view.minSize = $.NSMakeSize(0, size.height)
    view.maxSize = $.NSMakeSize(1000000, 1000000)
    view.verticallyResizable = true
    view.horizontallyResizable = false
    view.autoresizingMask = $.NSViewWidthSizable
    view.textContainer.containerSize = $.NSMakeSize(size.width, 1000000)
    view.textContainer.widthTracksTextView = true
    view.editable = false
    view.richText = false
    view.importsGraphics = false
    view.automaticLinkDetectionEnabled = false
    view.font = $.NSFont.systemFontOfSize(14)
    view.string = doc.Body
    scroll.documentView = view
    if (ObjC.unwrap(view.string) !== doc.Body) return "unavailable"

    var alert = $.NSAlert.alloc.init
    alert.messageText = doc.Title
    alert.accessoryView = scroll
    alert.showsSuppressionButton = true
    var box = alert.suppressionButton
    box.title = doc.Check
    box.state = 0
    var leave = alert.addButtonWithTitle(doc.Leave)
    var approve = alert.addButtonWithTitle(doc.Approve)
    approve.bindToObjectWithKeyPathOptions("enabled", box, "objectValue", null)
    alert.layout
    var window = alert.window
    window.restorable = false
    approve.keyEquivalent = ""
    leave.keyEquivalent = "\r"
    window.defaultButtonCell = leave.cell
    var bounds = $.NSScreen.mainScreen.visibleFrame.size
    if (window.frame.size.width > bounds.width || window.frame.size.height > bounds.height ||
        approve.enabled || box.state !== 0) return "unavailable"
    app.activateIgnoringOtherApps(true)
    var response = alert.runModal
    if (response !== $.NSAlertSecondButtonReturn || box.state !== 1) return "leave"
    return onConsole(doc.UID) && ObjC.unwrap(view.string) === doc.Body ? "approve" : "unavailable"
}
`

func nativeSendDialog(ctx context.Context, w sendWindow) (bool, error) {
	data, err := json.Marshal(struct {
		sendWindow
		UID int
	}{w, os.Getuid()})
	if err != nil {
		return false, errSendDialog
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", sendMacScript)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=en_US.UTF-8"}
	cmd.Stdin = bytes.NewReader(data)
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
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
