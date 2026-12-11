package previews

import (
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func installationPaths() []string {
	var paths []string
	for _, folder := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86} {
		if base, err := windows.KnownFolderPath(folder, 0); err == nil {
			for _, name := range []string{"soffice.com", "soffice.exe"} {
				paths = append(paths, filepath.Join(base, "LibreOffice", "program", name))
			}
		}
	}
	return paths
}

func trustedOwner(sid *windows.SID) bool {
	return sid != nil && (sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) || sid.IsWellKnown(windows.WinLocalSystemSid) ||
		sid.String() == "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464") // TrustedInstaller
}

func trustedInstallation(path string) bool {
	for current := path; ; current = filepath.Dir(current) {
		name, err := windows.UTF16PtrFromString(current)
		if err != nil {
			return false
		}
		attr, err := windows.GetFileAttributes(name)
		if err != nil || attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
		sd, err := windows.GetNamedSecurityInfo(current, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			return false
		}
		owner, _, err := sd.Owner()
		if err != nil || !trustedOwner(owner) {
			return false
		}
		dacl, _, err := sd.DACL()
		if err != nil || dacl == nil {
			return false
		}
		const change = windows.GENERIC_ALL | windows.GENERIC_WRITE | windows.WRITE_DAC | windows.WRITE_OWNER | windows.DELETE | 0x0040 /* FILE_DELETE_CHILD */
		mask := uint32(change)
		// At the volume root, permission to create sibling directories does
		// not permit replacement of an existing protected Program Files.
		if current != filepath.Dir(current) {
			mask |= windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA | windows.FILE_WRITE_ATTRIBUTES | windows.FILE_WRITE_EA
		}
		for i := uint16(0); i < dacl.AceCount; i++ {
			var ace *windows.ACCESS_ALLOWED_ACE
			if windows.GetAce(dacl, uint32(i), &ace) != nil {
				return false
			}
			if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 || ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
				continue
			}
			if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
				return false
			}
			if uint32(ace.Mask)&mask != 0 && !trustedOwner((*windows.SID)(unsafe.Pointer(&ace.SidStart))) {
				return false
			}
		}
		if current == filepath.Dir(current) {
			return true
		}
	}
}
