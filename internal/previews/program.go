package previews

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// A missing or untrusted explicit selection disables the converter. Never
// search the working directory, a login PATH, or a portable database setting.
func Program(configured string) string {
	return selectProgram(configured, installationPaths())
}

func selectProgram(configured string, candidates []string) string {
	for _, path := range candidates {
		if configured != "" && !samePath(configured, path) {
			continue
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil || !samePath(resolved, path) {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && trustedInstallation(path) {
			return path
		}
	}
	return ""
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
