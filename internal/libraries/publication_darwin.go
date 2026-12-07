package libraries

import (
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// macOS can inherit allow ACEs independently of POSIX mode 0700. Ask for
// the extended security attribute on the opened directory. The attribute
// reference has zero length when the filesystem supplies no ACL.
func verifyStagingACL(dir *os.File) error {
	attrs := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	var header struct{ Length, Offset, ACLBytes uint32 }
	_, _, errno := syscall.Syscall6(unix.SYS_FGETATTRLIST, dir.Fd(), uintptr(unsafe.Pointer(&attrs)), uintptr(unsafe.Pointer(&header)), unsafe.Sizeof(header), 0, 0)
	if errno != 0 {
		return errno
	}
	if header.Length != uint32(unsafe.Sizeof(header)) || header.ACLBytes != 0 {
		return scanFailure("STORAGE_PATH_INVALID")
	}
	return nil
}
