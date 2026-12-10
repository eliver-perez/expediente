package backups

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gestor-documental/internal/libraries"
)

const diskReserve = 64 << 20

type diskNeed struct {
	path  string
	bytes uint64
}

// Free-space values can differ by path on a single volume because of quotas.
// Use the most restrictive value and sum all simultaneous growth on that volume.
func (s *Service) checkSpace(needs ...diskNeed) error {
	type volume struct{ available, needed uint64 }
	volumes := map[string]volume{}
	for _, need := range needs {
		path := need.path
		for {
			if _, err := os.Stat(path); err == nil {
				break
			} else if !os.IsNotExist(err) || filepath.Dir(path) == path {
				return err
			}
			path = filepath.Dir(path)
		}
		id, free, err := s.spaceProbe(path)
		if err != nil {
			return err
		}
		v, exists := volumes[id]
		if !exists || free < v.available {
			v.available = free
		}
		v.needed += need.bytes
		volumes[id] = v
	}
	for _, v := range volumes {
		if v.needed+diskReserve > v.available {
			return fmt.Errorf("espacio insuficiente en uno de los volúmenes de respaldo o restauración")
		}
	}
	return nil
}

type budgetWriter struct {
	s          *Service
	path       string
	dest       io.Writer
	untilCheck int
}

func (w *budgetWriter) Write(p []byte) (int, error) {
	if w.untilCheck < len(p) {
		if err := w.s.checkSpace(diskNeed{w.path, uint64(len(p))}); err != nil {
			return 0, err
		}
		w.untilCheck = 8 << 20
	}
	n, err := w.dest.Write(p)
	w.untilCheck -= n
	return n, err
}

func (s *Service) databaseDirectory(ctx context.Context) (string, error) {
	var directory string
	if err := s.DB.Reader.QueryRowContext(ctx, "SHOW data_directory").Scan(&directory); err == nil {
		return directory, nil
	}
	// The non-superuser application role uses the local managed cluster.
	directory = filepath.Join(s.Config.StateDirectory, "postgresql", "data")
	if _, err := os.Stat(directory); err != nil {
		return "", err
	}
	return directory, nil
}

// Import builds relation pages, indexes and WAL beside the existing database.
// Row overhead matters when a package contains many short JSON lines.
func logicalSpace(pkg *Package) uint64 {
	var bytes uint64
	for _, entry := range pkg.Manifest.Entries {
		if strings.HasPrefix(entry.Name, "tables/") {
			bytes += 3 * uint64(entry.Size)
		}
	}
	for _, table := range tables {
		if count := pkg.Manifest.Tables[table]; count > 0 {
			bytes += uint64(count) * 1024
		}
	}
	return bytes
}

func restoredName(file *restoreFile) string {
	ext := filepath.Ext(file.Filename)
	if !extensionPattern.MatchString(ext) {
		ext = ".document"
	}
	return file.ID + ext
}
func restoredUploadName(operation, id string) string {
	return "restore-" + operation + "-" + id + ".document"
}

func (s *Service) restoreSpace(ctx context.Context, op Operation, pkg *Package, idx *restoreIndex) error {
	dbDir, err := s.databaseDirectory(ctx)
	if err != nil {
		return err
	}
	paths := map[string]uint64{s.directory: 0}
	paths[dbDir] += logicalSpace(pkg)
	if pkg.Manifest.Kind == "full" {
		rows, err := s.DB.Reader.QueryContext(ctx, "SELECT entry_key,parent_path,file_identity FROM file_publications WHERE operation_id=?", op.ID)
		if err != nil {
			return err
		}
		type key struct{ entry, parent string }
		published := map[key]string{}
		for rows.Next() {
			var k key
			var id string
			if err = rows.Scan(&k.entry, &k.parent, &id); err != nil {
				rows.Close()
				return err
			}
			published[k] = id
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, entry := range pkg.Manifest.Entries {
			if err = ctx.Err(); err != nil {
				return err
			}
			var dir, name string
			switch {
			case strings.HasPrefix(entry.Name, "files/"):
				file := idx.files[strings.TrimPrefix(entry.Name, "files/")]
				dir, name = idx.roots[file.Root].NewPath, restoredName(file)
			case strings.HasPrefix(entry.Name, "uploads/"):
				dir, name = s.Config.PrivateUploadDirectory(), restoredUploadName(op.ID, strings.TrimPrefix(entry.Name, "uploads/"))
			default:
				continue
			}
			size := uint64(entry.Size)
			var reusable uint64
			if expected := published[key{entry.Name, dir}]; expected != "" {
				// Publication rechecks the hashes. Count only entries already
				// assigned to this operation by the local identity journal.
				root, e := os.OpenRoot(dir)
				if e == nil {
					id, openErr := libraries.RecoveryFileIdentity(root, name)
					if openErr == nil && id == expected {
						root.Close()
						continue
					}
					publication := libraries.FilePublication{Database: s.DB, Operation: op.ID, Entry: entry.Name, Size: entry.Size}
					if partial, err := publication.RecoverablePartialSize(ctx, root); err == nil && partial > 0 {
						reusable = uint64(partial)
					}
					root.Close()
				}
			}
			paths[dir] += size + size/5 + 4096 - reusable
		}
	}
	needs := make([]diskNeed, 0, len(paths))
	for path, bytes := range paths {
		needs = append(needs, diskNeed{path, bytes})
	}
	return s.checkSpace(needs...)
}
