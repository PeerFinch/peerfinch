package main

import (
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Ask Windows for the signed Store app registered to the current user. No
// directory search under WindowsApps, execution alias or shell is required.
func bundledCodex() string {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	list := kernel.NewProc("GetPackagesByPackageFamily")
	locate := kernel.NewProc("GetPackagePathByFullName")
	if list.Find() != nil || locate.Find() != nil {
		return ""
	}
	family, err := windows.UTF16PtrFromString("OpenAI.Codex_2p2nqsd0c76g0")
	if err != nil {
		return ""
	}
	var count, units uint32
	rc, _, _ := list.Call(uintptr(unsafe.Pointer(family)), uintptr(unsafe.Pointer(&count)), 0, uintptr(unsafe.Pointer(&units)), 0)
	if rc != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || count < 1 || count > 128 || units < 1 || units > 1<<18 {
		return ""
	}
	names := make([]*uint16, count)
	data := make([]uint16, units)
	rc, _, _ = list.Call(uintptr(unsafe.Pointer(family)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&names[0])), uintptr(unsafe.Pointer(&units)), uintptr(unsafe.Pointer(&data[0])))
	if rc != 0 || count > uint32(len(names)) {
		return ""
	}
	defer runtime.KeepAlive(data)
	for _, name := range names[:count] {
		if name == nil {
			continue
		}
		var size uint32
		rc, _, _ = locate.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&size)), 0)
		if rc != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || size < 1 || size > 32768 {
			continue
		}
		root := make([]uint16, size)
		rc, _, _ = locate.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&root[0])))
		if rc != 0 {
			continue
		}
		dir := windows.UTF16ToString(root)
		if !filepath.IsAbs(dir) || len(filepath.VolumeName(dir)) != 2 {
			continue
		}
		if path := installedCodex(filepath.Join(dir, "app", "resources", "codex.exe")); path != "" {
			return path
		}
	}
	return ""
}
