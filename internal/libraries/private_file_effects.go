package libraries

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
)

// The service holds the installation lock across processes. HTTP and worker
// Service instances in that process share this lock around preview linking and
// cleanup, including the interval after another transaction has evicted a row.
var previewFilesMu sync.Mutex

func journalUploadRemoval(ctx context.Context, tx *sql.Tx, kind, document string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO private_file_effects(kind,locator,file_identity,sha256,size_bytes,cleanup)
	 SELECT ?,u.private_temporary_locator,coalesce(f.os_identity_key,''),u.sha256,u.size_bytes,true
	 FROM upload_items u JOIN documents d ON d.id=u.document_id JOIN physical_files f ON f.id=d.physical_file_id
	 WHERE d.id=? AND f.primary_location_id IS NULL`, kind, document)
	return err
}

func (s *Service) removePrivateEffect(ctx context.Context, kind, locator string) error {
	var identity, hash string
	var size int64
	err := s.Database.Reader.QueryRowContext(ctx, "SELECT file_identity,sha256,size_bytes FROM private_file_effects WHERE kind=? AND locator=? AND cleanup", kind, locator).Scan(&identity, &hash, &size)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	path := s.Identity.Config.PrivateUploadDirectory()
	if kind == "preview" {
		path = s.previewDirectory()
	}
	root, _, err := privateCleanupRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	err = verifyPrivateDirectory(dir)
	dir.Close()
	if err != nil {
		return err
	}
	file, id, err := cleanupFile(root, locator)
	if err == nil {
		_, stable, identityErr := physicalIdentity(file)
		if identityErr != nil || !stable || id != identity {
			file.Close()
			return scanFailure("CLEANUP_CHANGED")
		}
		digest, actual, readErr := hashFile(ctx, file, size)
		file.Close()
		if readErr != nil || digest != hash || actual != size {
			return scanFailure("CLEANUP_CHANGED")
		}
		if err = root.Remove(locator); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err = syncManagedDirectory(root); err != nil {
		return err
	}
	_, err = s.Database.Writer.ExecContext(ctx, "DELETE FROM private_file_effects WHERE kind=? AND locator=? AND file_identity=? AND cleanup", kind, locator, identity)
	return err
}

func (s *Service) reconcilePrivateFiles(ctx context.Context, kind string) error {
	if kind == "preview" {
		previewFilesMu.Lock()
		defer previewFilesMu.Unlock()
	}
	return s.drainPrivateFiles(ctx, kind)
}
func (s *Service) drainPrivateFiles(ctx context.Context, kind string) error {
	rows, err := s.Database.Reader.QueryContext(ctx, "SELECT locator FROM private_file_effects WHERE kind=? AND cleanup ORDER BY locator", kind)
	if err != nil {
		return err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return err
		}
		names = append(names, name)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	var first error
	for _, name := range names {
		if err = s.removePrivateEffect(ctx, kind, name); err != nil {
			code := failureCode(err)
			if first == nil && code != "CLEANUP_CHANGED" && code != "CLEANUP_UNSAFE_PATH" {
				first = err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if _, writeErr := s.Database.Writer.ExecContext(ctx, "UPDATE private_file_effects SET error_code=? WHERE kind=? AND locator=?", code, kind, name); writeErr != nil {
				return writeErr
			}
		}
	}
	return first
}
