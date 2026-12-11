//go:build linux || darwin

package previews

import (
	"gestor-documental/internal/storage"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

func installationPaths() []string {
	if runtime.GOOS == "darwin" {
		return []string{"/Applications/LibreOffice.app/Contents/MacOS/soffice", "/Applications/LibreOfficeDev.app/Contents/MacOS/soffice"}
	}
	paths := []string{"/usr/lib/libreoffice/program/soffice", "/usr/lib64/libreoffice/program/soffice"}
	vendor, _ := filepath.Glob("/opt/libreoffice*/program/soffice")
	return append(paths, vendor...)
}

func trustedInstallation(path string) bool {
	for current := path; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || current == path && info.Mode()&0111 == 0 {
			return false
		}
		stat := info.Sys().(*syscall.Stat_t)
		// /Applications is writable by the macOS administrators group (gid 80).
		adminGroup := runtime.GOOS == "darwin" && stat.Gid == 80
		if !storage.NoExtendedAccess(current) || stat.Uid != 0 || info.Mode()&0002 != 0 || info.Mode()&0020 != 0 && !adminGroup {
			return false
		}
		if current == filepath.Dir(current) {
			return true
		}
	}
}
