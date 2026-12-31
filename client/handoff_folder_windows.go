package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func handoffFolderID() (string, error) {
	folder, err := os.Open(".")
	if err != nil {
		return "", errHandoffFile
	}
	defer folder.Close()
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(folder.Fd()), &info) != nil {
		return "", errHandoffFile
	}
	return fmt.Sprintf("%d/%d/%d/%d/%d", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, info.CreationTime.HighDateTime, info.CreationTime.LowDateTime), nil
}
