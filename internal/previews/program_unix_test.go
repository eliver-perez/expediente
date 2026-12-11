//go:build darwin || linux

package previews

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAID06TrustedInstallationAndSelection(t *testing.T) {
	// Exercise the same path/permissions resolution using an OS-owned fixture
	// executable; the production allowlist contains only LibreOffice layouts.
	path := "/usr/bin/true"
	if !trustedInstallation(path) || selectProgram(path, []string{path}) != path || selectProgram("", []string{path}) != path {
		t.Fatal("OS-owned program rejected by provenance check")
	}
	dir := t.TempDir()
	other := filepath.Join(dir, "soffice")
	if err := os.WriteFile(other, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if Program(other) != "" || Program(path) != "" || trustedInstallation(other) || selectProgram(other, []string{other}) != "" {
		t.Fatal("unauthorized path accepted")
	}
	link := filepath.Join(dir, "libreoffice")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if selectProgram(link, []string{link}) != "" {
		t.Fatal("redirected installation accepted")
	}
}
