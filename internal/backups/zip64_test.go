package backups

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestAID03ZIP64InventoryCapacity(t *testing.T) {
	// Enough entries to cross both the original manifest size and ZIP32's
	// directory count. The payload is empty to keep this a format check.
	const count = 65_537
	dir := t.TempDir()
	raw, err := os.Create(filepath.Join(dir, "archive.zip"))
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(raw)
	manifest := Manifest{Product: "AIDEX", Format: 1, Schema: 1, Kind: "full", Entries: make([]Entry, 0, count)}
	digest := fmt.Sprintf("%x", sha256.Sum256(nil))
	for i := range count {
		name := fmt.Sprintf("files/40000000-0000-4000-8000-%012d", i)
		header := &zip.FileHeader{Name: name, Method: zip.Store}
		header.SetMode(0600)
		if _, err = w.CreateHeader(header); err != nil {
			t.Fatal(err)
		}
		manifest.Entries = append(manifest.Entries, Entry{Name: name, SHA256: digest})
	}
	encoded, err := encodeManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if encoded.Len() <= 4<<20 {
		t.Fatal("fixture is below the former manifest limit")
	}
	if _, err = addZipEntry(w, "manifest.json", encoded); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	if err = raw.Close(); err != nil {
		t.Fatal(err)
	}
	final := filepath.Join(dir, "archive.aidexbak")
	if err = seal(context.Background(), raw.Name(), final, ""); err != nil {
		t.Fatal(err)
	}
	pkg, err := inspectZip(final)
	if err != nil {
		t.Fatal(err)
	}
	defer pkg.Close()
	if len(pkg.Manifest.Entries) != count || len(pkg.Files) != count+1 {
		t.Fatal("ZIP64 inventory was truncated")
	}
}
