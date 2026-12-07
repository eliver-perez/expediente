package libraries

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// Only the live converter owns all contents of its private workspace. After a
// restart the recorded input and output can be reclaimed individually. Preserve
// unknown profile files and substitutions for inspection.
type previewWorkspace struct {
	name, directoryID, source, sourceID, outputID string
}

func (s *Service) cleanPreviewWork(ctx context.Context, work previewWorkspace, live bool) error {
	name, dirID := work.name, work.directoryID
	if !singleComponent(name) {
		return scanFailure("CLEANUP_UNSAFE_PATH")
	}
	parent, _, err := privateCleanupRoot(s.previewWorkDirectory())
	if err != nil {
		return err
	}
	defer parent.Close()
	info, err := parent.Lstat(name)
	if err == nil {
		if !info.IsDir() {
			return nil
		}
		root, err := parent.OpenRoot(name)
		if err != nil {
			return err
		}
		defer root.Close()
		dir, err := root.Open(".")
		if err != nil {
			return err
		}
		actual, stable, err := physicalIdentity(dir)
		dir.Close()
		if err != nil {
			return err
		}
		if actual != dirID || !stable && !live {
			return nil
		}
		if !live {
			for filename, expected := range map[string]string{work.source: work.sourceID, "preview.pdf": work.outputID} {
				if expected == "" {
					continue
				}
				file, id, err := cleanupFile(root, filename)
				if os.IsNotExist(err) || failureCode(err) == "CLEANUP_UNSAFE_PATH" {
					continue
				}
				if err != nil {
					return err
				}
				_, stable, identityErr := physicalIdentity(file)
				file.Close()
				if identityErr != nil || !stable || id != expected {
					continue
				}
				if err = root.Remove(filename); err != nil {
					return err
				}
			}
		}
		root.Close()
		if live {
			err = parent.RemoveAll(name)
		} else {
			err = parent.Remove(name)
		}
		if errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) {
			return nil
		}
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	_, err = s.Database.Writer.ExecContext(ctx, "DELETE FROM preview_workspaces WHERE name=? AND directory_identity=?", name, dirID)
	return err
}

func (s *Service) recoverPreviewWork(ctx context.Context) error {
	rows, err := s.Database.Reader.QueryContext(ctx, "SELECT name,directory_identity,source_name,source_identity,output_identity FROM preview_workspaces")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var work previewWorkspace
		if err = rows.Scan(&work.name, &work.directoryID, &work.source, &work.sourceID, &work.outputID); err != nil {
			return err
		}
		if err = s.cleanPreviewWork(ctx, work, false); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Service) registerPreviewWork(ctx context.Context, directory, dirID string, source *os.File) error {
	identity, _, err := physicalIdentity(source)
	if err != nil {
		return err
	}
	_, err = s.Database.Writer.ExecContext(ctx, "INSERT INTO preview_workspaces(name,directory_identity,source_name,source_identity) VALUES(?,?,?,?)", filepath.Base(directory), dirID, filepath.Base(source.Name()), identity)
	return err
}
