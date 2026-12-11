package storage

import (
	"encoding/binary"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Darwin ACL grants are independent of POSIX mode bits. getattrlist returns
// {length, attrreference.offset, attrreference.length} before the ACL data.
// A nonempty ACL requires the host administrator to review the installation.
func NoExtendedAccess(path string) bool {
	name, err := unix.BytePtrFromString(path)
	if err != nil {
		return false
	}
	attrs := unix.Attrlist{Bitmapcount: 5, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	var ref [12]byte
	_, _, errno := syscall.Syscall6(unix.SYS_GETATTRLIST, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&attrs)), uintptr(unsafe.Pointer(&ref)), uintptr(len(ref)), unix.FSOPT_NOFOLLOW, 0)
	return errno == 0 && binary.NativeEndian.Uint32(ref[0:4]) == uint32(len(ref)) && binary.NativeEndian.Uint32(ref[8:12]) == 0
}
