//go:build windows

package storage

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func AvailableBytes(directory string) (uint64, error) {
	path, err := windows.UTF16PtrFromString(directory)
	if err != nil {
		return 0, err
	}
	var available, total, free uint64
	err = windows.GetDiskFreeSpaceEx(path, &available, &total, &free)
	return available, err
}

func FilesystemSpace(directory string) (string, uint64, error) {
	path, err := windows.UTF16PtrFromString(directory)
	if err != nil {
		return "", 0, err
	}
	handle, err := windows.CreateFile(path, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", 0, err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(handle, &info); err != nil {
		return "", 0, err
	}
	bytes, err := AvailableBytes(directory)
	return fmt.Sprintf("%d", info.VolumeSerialNumber), bytes, err
}

// File.Sync flushes content and the restart journal verifies file identities.
func SyncDirectory(string) error { return nil }
