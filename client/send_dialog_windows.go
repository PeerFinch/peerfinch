package main

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	sendUser32       = windows.NewLazySystemDLL("user32.dll")
	sendDialogBox    = sendUser32.NewProc("DialogBoxIndirectParamW")
	sendEndDialog    = sendUser32.NewProc("EndDialog")
	sendSetTimer     = sendUser32.NewProc("SetTimer")
	sendGetControl   = sendUser32.NewProc("GetDlgItem")
	sendGetText      = sendUser32.NewProc("GetDlgItemTextW")
	sendSetText      = sendUser32.NewProc("SetDlgItemTextW")
	sendChecked      = sendUser32.NewProc("IsDlgButtonChecked")
	sendEnable       = sendUser32.NewProc("EnableWindow")
	sendOpenDesktop  = sendUser32.NewProc("OpenInputDesktop")
	sendCloseDesktop = sendUser32.NewProc("CloseDesktop")
	sendFrame        = sendUser32.NewProc("GetWindowRect")
	sendScreen       = sendUser32.NewProc("SystemParametersInfoW")
)

const (
	sendCancelID  = 2 // IDCANCEL handles Escape as well as the default button.
	sendTextID    = 100
	sendCheckID   = 101
	sendApproveID = 102
)

func sendLocalWindowsDesktop() bool {
	var session uint32
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session) != nil ||
		session == 0 || session == 0xffffffff || session != windows.WTSGetActiveConsoleSessionId() {
		return false
	}
	// Check for an input desktop with read-only access. Never attach to it.
	desktop, _, _ := sendOpenDesktop.Call(0, 0, 1) // DESKTOP_READOBJECTS
	if desktop == 0 {
		return false
	}
	closed, _, _ := sendCloseDesktop.Call(desktop)
	return closed != 0
}

// Standard Win32 DLGTEMPLATE with DWORD-aligned DLGITEMTEMPLATEs. Only
// fixed labels go in the template. The read-only EDIT receives its full
// contents before the modal dialog is shown. It wraps and scrolls vertically.
func sendWindowsTemplate(w sendWindow) []uint16 {
	const (
		// WS_POPUP | WS_CAPTION | WS_SYSMENU | DS_MODALFRAME | DS_CENTER | DS_SETFONT
		dialog   = 0x80c808c0
		tab      = 0x50010000 // WS_CHILD | WS_VISIBLE | WS_TABSTOP
		readonly = 0x00a00844 // WS_BORDER | WS_VSCROLL | ES_READONLY | ES_MULTILINE | ES_AUTOVSCROLL
		button   = 0x80
		edit     = 0x81
	)
	t := []uint16{dialog & 0xffff, dialog >> 16, 0, 0, 4, 0, 0, 334, 218, 0, 0}
	label := func(s string) {
		data, _ := windows.UTF16FromString(s)
		t = append(t, data...)
	}
	label(w.Title)
	t = append(t, 9)
	label("Segoe UI")
	add := func(style uint32, x, y, width, height, id, class uint16, title string) {
		if len(t)%2 != 0 {
			t = append(t, 0)
		}
		t = append(t, uint16(style), uint16(style>>16), 0, 0, x, y, width, height, id, 0xffff, class)
		label(title)
		t = append(t, 0)
	}
	// First tab stop, BS_DEFPUSHBUTTON. Enter initially leaves the hold intact.
	add(tab|1, 148, 191, 86, 19, sendCancelID, button, w.Leave)
	add(tab|readonly, 8, 8, 318, 156, sendTextID, edit, "")
	add(tab|3, 9, 168, 316, 18, sendCheckID, button, w.Check)               // BS_AUTOCHECKBOX
	add(tab|0x08000000, 240, 191, 86, 19, sendApproveID, button, w.Approve) // WS_DISABLED
	return t
}

func sendWindowsTextMatches(hwnd uintptr, text []uint16) bool {
	var work, frame windows.Rect
	available, _, _ := sendScreen.Call(0x30, 0, uintptr(unsafe.Pointer(&work)), 0) // SPI_GETWORKAREA
	sized, _, _ := sendFrame.Call(hwnd, uintptr(unsafe.Pointer(&frame)))
	if available == 0 || sized == 0 || frame.Right-frame.Left > work.Right-work.Left || frame.Bottom-frame.Top > work.Bottom-work.Top {
		return false
	}
	got := make([]uint16, len(text)+1)
	n, _, _ := sendGetText.Call(hwnd, sendTextID, uintptr(unsafe.Pointer(&got[0])), uintptr(len(got)))
	return int(n) == len(text)-1 && slices.Equal(text, got[:len(text)])
}

func nativeSendDialog(ctx context.Context, w sendWindow) (bool, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var module windows.Handle
	if ctx.Err() != nil || !sendLocalWindowsDesktop() ||
		windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &module) != nil {
		return false, errSendDialog
	}
	text, err := windows.UTF16FromString(strings.ReplaceAll(w.Body, "\n", "\r\n"))
	if err != nil {
		return false, errSendDialog
	}
	template := sendWindowsTemplate(w)
	const (
		wmInit    = 0x110
		wmCommand = 0x111
		wmTimer   = 0x113
		wmClose   = 0x10
		failed    = 80
		leave     = 81
		approve   = 82
	)
	until, bounded := ctx.Deadline()
	if !bounded {
		return false, errSendDialog
	}
	var checkButton, approveButton uintptr
	checked, accepted := false, false
	handle := func(hwnd, message, wp, lp uintptr) uintptr {
		switch message {
		case wmInit:
			checkButton, _, _ = sendGetControl.Call(hwnd, sendCheckID)
			approveButton, _, _ = sendGetControl.Call(hwnd, sendApproveID)
			written, _, _ := sendSetText.Call(hwnd, sendTextID, uintptr(unsafe.Pointer(&text[0])))
			timer, _, _ := sendSetTimer.Call(hwnd, 1, 100, 0)
			if written == 0 || timer == 0 || checkButton == 0 || approveButton == 0 ||
				!sendWindowsTextMatches(hwnd, text) {
				sendEndDialog.Call(hwnd, failed)
			}
		case wmTimer:
			if ctx.Err() != nil || !time.Now().Before(until) {
				sendEndDialog.Call(hwnd, failed)
			}
		case wmClose:
			sendEndDialog.Call(hwnd, leave)
		case wmCommand:
			switch {
			case wp == sendCancelID:
				sendEndDialog.Call(hwnd, leave)
			// Accept only BN_CLICKED (high word zero) from this dialog's
			// controls, never a generic Enter/IDOK notification.
			case wp == sendCheckID && lp != 0 && lp == checkButton:
				state, _, _ := sendChecked.Call(hwnd, sendCheckID)
				checked = state == 1
				sendEnable.Call(approveButton, state&1)
			case wp == sendApproveID && lp != 0 && lp == approveButton && checked:
				state, _, _ := sendChecked.Call(hwnd, sendCheckID)
				if state == 1 && sendWindowsTextMatches(hwnd, text) && sendLocalWindowsDesktop() &&
					ctx.Err() == nil && time.Now().Before(until) {
					accepted = true
					sendEndDialog.Call(hwnd, approve)
				} else {
					sendEndDialog.Call(hwnd, failed)
				}
			default:
				return 0
			}
		default:
			return 0
		}
		return 1
	}
	// This CLI displays exactly one modal window. Go retains the native
	// procedure, so drop its reference to the review and context on return.
	proc := windows.NewCallback(func(hwnd, message, wp, lp uintptr) uintptr {
		if handle != nil {
			return handle(hwnd, message, wp, lp)
		}
		return 0
	})
	defer func() { handle = nil }()
	result, _, _ := sendDialogBox.Call(uintptr(module), uintptr(unsafe.Pointer(&template[0])), 0, proc, 0)
	if result == leave {
		return false, nil
	}
	if result == approve && accepted && ctx.Err() == nil {
		return true, nil
	}
	return false, errSendDialog
}
