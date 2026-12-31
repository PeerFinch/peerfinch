package main

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

func openSingleLink(root *os.Root, name string, _ os.FileInfo) (*os.File, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) != nil || info.NumberOfLinks != 1 {
		f.Close()
		return nil, errHandoffFile
	}
	return f, nil
}

func handoffDirectory() (string, string, error) {
	folder, err := os.Open(".")
	if err != nil {
		return "", "", errHandoffFile
	}
	defer folder.Close()
	handle := windows.Handle(folder.Fd())
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(handle, &info) != nil {
		return "", "", errHandoffFile
	}
	// Query the target of an ancestor junction using the same directory
	// handle. Keep the extended DOS/UNC path for the SameFile checks.
	buf := make([]uint16, 512)
	n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
	if err == nil && n >= uint32(len(buf)) && n <= 32768 {
		buf = make([]uint16, n)
		n, err = windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
	}
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		return "", "", errHandoffFile
	}
	return windows.UTF16ToString(buf[:n]), fmt.Sprintf("%d/%d/%d/%d/%d", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, info.CreationTime.HighDateTime, info.CreationTime.LowDateTime), nil
}

func handoffVisible(info os.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_REPARSE_POINT) == 0
}
