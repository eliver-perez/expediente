//go:build linux || darwin

package network

import (
	"os"
	"syscall"

	"gestor-documental/internal/storage"
)

func privateTLSPath(path string, info os.FileInfo) bool {
	owner := info.Sys().(*syscall.Stat_t).Uid
	return (owner == uint32(os.Geteuid()) || owner == 0) && info.Mode().Perm()&0077 == 0 && storage.NoExtendedAccess(path)
}

func protectTLSPath(path string, directory bool) error {
	return storage.ProtectPrivatePath(path, directory)
}
