//go:build development

package backups

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"

	"gestor-documental/internal/domain"
	"gestor-documental/internal/libraries"
)

func TestAID18InterruptedEntryAndIdenticalForeignFiles(t *testing.T) {
	inst := installation(t, "partial")
	ctx := context.Background()
	for _, prefix := range []string{"files/", "uploads/"} {
		t.Run(prefix[:len(prefix)-1], func(t *testing.T) {
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			type stamp struct{ id, hash string }
			snapshot := func(path string) stamp {
				t.Helper()
				id, err := libraries.InspectRestoreFile(path)
				must(err)
				data, err := os.ReadFile(path)
				must(err)
				return stamp{id, fmt.Sprintf("%x", sha256.Sum256(data))}
			}

			operation := domain.NewID()
			name := prefix + domain.NewID()
			payload := []byte("Documento sintético para restauración interrumpida")
			expected := Entry{Name: name, SHA256: fmt.Sprintf("%x", sha256.Sum256(payload)), Size: int64(len(payload))}
			var archive bytes.Buffer
			w := zip.NewWriter(&archive)
			out, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
			must(err)
			_, err = out.Write(payload)
			must(err)
			must(w.Close())
			zipHash := sha256.Sum256(archive.Bytes())
			reader, err := zip.NewReader(bytes.NewReader(archive.Bytes()), int64(archive.Len()))
			must(err)
			stop := errors.New("synthetic interrupted stream")
			reader.RegisterDecompressor(zip.Store, func(r io.Reader) io.ReadCloser {
				return io.NopCloser(io.MultiReader(io.LimitReader(r, 7), iotest.ErrReader(stop)))
			})
			pkg := &Package{Files: map[string]*zip.File{name: reader.File[0]}}
			dir, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			final := filepath.Join(dir, "document.pdf")
			if _, err = inst.svc.publishEntry(ctx, operation, pkg, final, expected); !errors.Is(err, stop) {
				t.Fatalf("copy interruption: %v", err)
			}
			if _, err = os.Lstat(final); !os.IsNotExist(err) {
				t.Fatal("partial exposed at final name", err)
			}
			var partialName, journalID string
			must(inst.db.Reader.QueryRow("SELECT partial_name,file_identity FROM file_publications WHERE operation_id=? AND entry_key=?", operation, name).Scan(&partialName, &journalID))
			path := filepath.Join(dir, ".aidex-staging", partialName)
			partial := snapshot(path)
			if partial.id != journalID || partial.hash != fmt.Sprintf("%x", sha256.Sum256(payload[:7])) {
				t.Fatal("wrong partial evidence", partial)
			}
			container, err := os.OpenRoot(dir)
			must(err)
			defer container.Close()
			publication := libraries.FilePublication{Database: inst.db, Operation: operation, Entry: name, Size: expected.Size}
			credit, err := publication.RecoverablePartialSize(ctx, container)
			must(err)
			if credit != 7 {
				t.Fatal("owned partial not counted", credit)
			}
			must(os.Rename(path, path+".saved"))
			// A foreign temporary can even have the complete expected payload.
			must(os.WriteFile(path, payload, 0600))
			foreign := snapshot(path)
			credit, err = publication.RecoverablePartialSize(ctx, container)
			must(err)
			if credit != 0 {
				t.Fatal("foreign partial counted", credit)
			}
			restarted, err := New(inst.db, inst.cfg)
			must(err)
			reader.RegisterDecompressor(zip.Store, io.NopCloser)
			if _, err = restarted.publishEntry(ctx, operation, pkg, final, expected); err == nil {
				t.Fatal("foreign partial adopted")
			}
			if snapshot(path) != foreign || snapshot(path+".saved") != partial {
				t.Fatal("substituted partial changed")
			}
			must(os.Rename(path, path+".foreign"))
			must(os.Rename(path+".saved", path))
			// The operator has restored the genuine, interrupted seven-byte partial.
			id, err := restarted.publishEntry(ctx, operation, pkg, final, expected)
			must(err)
			complete := snapshot(final)
			if id != complete.id || complete.hash != expected.SHA256 {
				t.Fatal("bad recovered document", complete)
			}
			replayed, err := restarted.publishEntry(ctx, operation, pkg, final, expected)
			must(err)
			if replayed != id || snapshot(final) != complete {
				t.Fatal("non-idempotent publication")
			}
			must(os.Rename(final, final+".saved"))
			must(os.WriteFile(final, payload, 0600))
			foreignFinal := snapshot(final)
			if _, err = restarted.publishEntry(ctx, operation, pkg, final, expected); err == nil {
				t.Fatal("same-content foreign final adopted")
			}
			if snapshot(final) != foreignFinal || snapshot(final+".saved") != complete || snapshot(path+".foreign") != foreign || sha256.Sum256(archive.Bytes()) != zipHash {
				t.Fatal("physical evidence changed")
			}
		})
	}
}
