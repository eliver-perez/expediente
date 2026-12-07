package libraries

import (
	"os"
	"unsafe"

	"gestor-documental/internal/storage"
	"golang.org/x/sys/windows"
)

// Create with a protected inheritable DACL, including on shared NTFS parents.
func makePublicationDirectory(parent *os.Root) error {
	dir, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	name, err := windows.NewNTUnicodeString(stagingDirectory)
	if err != nil {
		return err
	}
	sd, err := storage.PrivateSecurityDescriptor(true)
	if err != nil {
		return err
	}
	attrs := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(dir.Fd()), ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE, SecurityDescriptor: sd}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var handle windows.Handle
	err = windows.NtCreateFile(&handle, windows.FILE_GENERIC_READ, &attrs, &windows.IO_STATUS_BLOCK{}, nil, windows.FILE_ATTRIBUTE_NORMAL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_CREATE, windows.FILE_DIRECTORY_FILE, 0, 0)
	if status, ok := err.(windows.NTStatus); ok {
		return status.Errno()
	}
	if err != nil {
		return err
	}
	return windows.CloseHandle(handle)
}

func verifyPrivateDirectory(file *os.File) error {
	want, err := storage.PrivateSecurityDescriptor(true)
	if err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	allowed, err := allowedTrustees(want)
	if err != nil {
		return err
	}
	actual, err := allowedTrustees(sd)
	if err != nil {
		return err
	}
	if control&windows.SE_DACL_PROTECTED == 0 || len(actual) != len(allowed) {
		return scanFailure("STORAGE_PATH_INVALID")
	}
	for sid := range actual {
		if !allowed[sid] {
			return scanFailure("STORAGE_PATH_INVALID")
		}
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	if !owner.Equals(user.User.Sid) && !owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) && !owner.IsWellKnown(windows.WinLocalSystemSid) {
		return scanFailure("STORAGE_PATH_INVALID")
	}
	return nil
}

// Compare the authorized trustees independently of ACE ordering and Windows'
// bookkeeping flags. Any unknown ACE type or null DACL fails closed.
func allowedTrustees(sd *windows.SECURITY_DESCRIPTOR) (map[string]bool, error) {
	list, _, err := sd.DACL()
	if err != nil {
		return nil, err
	}
	if list == nil {
		return nil, scanFailure("STORAGE_PATH_INVALID")
	}
	trustees := make(map[string]bool)
	for i := range uint32(list.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(list, i, &ace); err != nil {
			return nil, err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return nil, scanFailure("STORAGE_PATH_INVALID")
		}
		trustees[(*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()] = true
	}
	return trustees, nil
}

func linkPublication(stage *os.Root, name string, dst *os.File, final, identity string) error {
	file, err := stage.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	actual, _, err := physicalIdentity(file)
	if err != nil || identity != actual {
		return scanFailure("STORAGE_INTEGRITY_FAILED")
	}
	return linkWindowsFile(windows.Handle(file.Fd()), windows.Handle(dst.Fd()), final)
}
