//go:build darwin || linux

package storage

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func AvailableBytes(directory string) (uint64, error) {
	var stats unix.Statfs_t
	if err := unix.Statfs(directory, &stats); err != nil {
		return 0, err
	}
	return uint64(stats.Bavail) * uint64(stats.Bsize), nil
}

func FilesystemSpace(directory string) (string, uint64, error) {
	var stat unix.Stat_t
	if err := unix.Stat(directory, &stat); err != nil {
		return "", 0, err
	}
	bytes, err := AvailableBytes(directory)
	return fmt.Sprintf("%d", stat.Dev), bytes, err
}

func SyncDirectory(directory string) error {
	file, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
