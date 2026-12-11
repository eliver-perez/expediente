package libraries

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"gestor-documental/internal/diagnostics"
	"gestor-documental/internal/domain"
	"gestor-documental/internal/licensing"
	"gestor-documental/internal/previews"
	"gestor-documental/internal/storage"
)

type previewJob struct{ ID, DocumentID, Version, Hash, Generator, RequestedBy string }

// One independent worker bounds converter concurrency. Opening a document only
// queues a request; HTTP and indexing never wait for conversion. Failures stay in
// preview_cache and do not modify extraction, document or job records.
func (runtime *Runtime) previewWorker(ctx context.Context) {
	defer runtime.workers.Done()
	service := runtime.Service
	if !retryWorkerWrite(ctx, diagnostics.Context{Operation: "startup"}, service.recoverPreviews) {
		return
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	lastCleanup := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if time.Since(lastCleanup) > time.Hour {
			_ = service.Database.Write(ctx, func(tx *sql.Tx) error {
				settings, err := service.previewSettings(ctx, tx)
				if err != nil {
					return err
				}
				if settings.AutomaticCleanup {
					return service.trimPreviews(ctx, tx, settings, 0, true)
				}
				return nil
			})
			_ = service.reconcilePrivateFiles(ctx, "preview")
			lastCleanup = time.Now()
		}
		job, settings, err := service.claimPreview(ctx)
		if err != nil || job.ID == "" {
			continue
		}
		operation, cancel := context.WithTimeout(ctx, 120*time.Second)
		err = isolatedOperation(func() error { return service.generatePreview(operation, job, settings) })
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			code := failureCode(err)
			if code == "PROCESS_TIMEOUT" {
				code = "PREVIEW_TIMEOUT"
			}
			retryWorkerWrite(ctx, diagnostics.Context{DocumentID: job.DocumentID, Operation: "preview"}, func(writeContext context.Context) error {
				return service.Database.Write(writeContext, func(tx *sql.Tx) error {
					state := "error"
					if licenseBlocked(err) {
						state = "queued"
					}
					if _, err := tx.ExecContext(writeContext, "UPDATE preview_cache SET status=?,error_code=? WHERE id=? AND status='generating'", state, code, job.ID); err != nil {
						return err
					}
					if _, err := tx.ExecContext(writeContext, "UPDATE private_file_effects SET cleanup=true WHERE kind='preview' AND locator=? AND NOT EXISTS (SELECT 1 FROM preview_cache WHERE id=? AND status='ready')", job.ID+".preview", job.ID); err != nil {
						return err
					}
					return diagnostics.RecordTx(writeContext, tx, "preview", code, diagnostics.Context{DocumentID: job.DocumentID, Operation: "preview"})
				})
			})
			if licenseBlocked(err) {
				_ = service.reconcilePrivateFiles(ctx, "preview")
			}
		}
	}
}
func (service *Service) claimPreview(ctx context.Context) (previewJob, PreviewSettings, error) {
	var job previewJob
	var settings PreviewSettings
	if err := service.Identity.License.Check(ctx, licensing.ReadDocuments); err != nil {
		return job, settings, err
	}
	err := service.Database.Write(ctx, func(tx *sql.Tx) error {
		var err error
		settings, err = service.previewSettings(ctx, tx)
		if err != nil {
			return err
		}
		if !settings.Enabled {
			return nil
		}
		var paused bool
		if err = tx.QueryRowContext(ctx, "SELECT paused FROM processing_policy WHERE singleton=1").Scan(&paused); err != nil {
			return err
		}
		if paused {
			return nil
		}
		err = tx.QueryRowContext(ctx, `SELECT id,document_id,content_version_id,source_hash,generator_version,requested_by FROM preview_cache WHERE status='queued' AND NOT EXISTS(SELECT 1 FROM private_file_effects e WHERE e.kind='preview' AND e.locator=preview_cache.id||'.preview') AND EXISTS(SELECT 1 FROM documents d JOIN libraries b ON b.id=d.library_id WHERE d.id=preview_cache.document_id AND b.disabled_at IS NULL) ORDER BY created_at,id LIMIT 1`).Scan(&job.ID, &job.DocumentID, &job.Version, &job.Hash, &job.Generator, &job.RequestedBy)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE preview_cache SET status='generating' WHERE id=?", job.ID)
		return err
	})
	return job, settings, err
}
func (service *Service) recoverPreviews(ctx context.Context) error {
	for _, directory := range []string{service.previewDirectory(), service.previewWorkDirectory()} {
		if err := storage.PreparePrivateDirectory(directory); err != nil {
			return err
		}
	}
	// The exclusive application state lock excludes a surviving previous worker.
	if err := service.recoverPreviewWork(ctx); err != nil {
		return err
	}
	// A name in the private cache alone is insufficient evidence of ownership.
	err := service.Database.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE private_file_effects SET cleanup=true WHERE kind='preview' AND NOT EXISTS
		 (SELECT 1 FROM preview_cache p WHERE p.id||'.preview'=locator AND p.status='ready') AND NOT EXISTS (SELECT 1 FROM deletion_cleanup d WHERE d.kind='preview' AND d.locator=private_file_effects.locator AND d.status<>'complete')`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE preview_cache SET status='queued',error_code='' WHERE status='generating'"); err != nil {
			return err
		}
		settings, err := service.previewSettings(ctx, tx)
		if err != nil {
			return err
		}
		return service.trimPreviews(ctx, tx, settings, 0, settings.AutomaticCleanup)
	})
	if err != nil {
		return err
	}
	// A substituted file retains its diagnostic and cannot block unrelated jobs.
	return service.reconcilePrivateFiles(ctx, "preview")
}
func (service *Service) generatePreview(ctx context.Context, job previewJob, settings PreviewSettings) error {
	if err := service.Identity.License.Check(ctx, licensing.ReadDocuments); err != nil {
		return err
	}
	principal := domain.Principal{User: domain.User{ID: job.RequestedBy}}
	// Work was authorized by a request, but permissions and visibility may have
	// changed while queued. Recheck them before reading any private original.
	if err := service.Database.Write(ctx, func(tx *sql.Tx) error { return service.previewRead(ctx, tx, principal, job.DocumentID, job.Hash) }); err != nil {
		return err
	}
	document, err := scanDocument(service.Database.Reader.QueryRowContext(ctx, "SELECT "+documentColumns+documentJoins+" WHERE d.id=?", job.DocumentID))
	if err != nil {
		return err
	}
	settings, err = service.libraryPreviewSettings(ctx, service.Database.Reader, document.LibraryID)
	if err != nil {
		return err
	}
	if reason := previewEligibility(document, settings); reason != "" {
		return previews.Failure(reason)
	}
	if job.Generator != previews.Generator(settings.ConverterPath) {
		return previews.Failure("PREVIEW_OBSOLETE")
	}
	for _, directory := range []string{service.previewDirectory(), service.previewWorkDirectory()} {
		if err = storage.PreparePrivateDirectory(directory); err != nil {
			return previews.Failure("PREVIEW_STORAGE_ERROR")
		}
	}
	directory, err := os.MkdirTemp(service.previewWorkDirectory(), "preview-")
	if err != nil {
		return err
	}
	dirID, err := InspectRestoreFile(directory)
	if err != nil {
		return err
	}
	defer service.cleanPreviewWork(context.WithoutCancel(ctx), previewWorkspace{name: filepath.Base(directory), directoryID: dirID}, true)
	if err = storage.ProtectPrivatePath(directory, true); err != nil {
		return err
	}
	var original *os.File
	if document.Availability == "staged" {
		original, err = service.openUpload(ctx, document.FileID)
	} else {
		var root Root
		root, err = service.root(ctx, document.RootID)
		if err == nil {
			original, err = openLinked(root, document.RelativePath)
		}
	}
	if err != nil {
		return previews.Failure("DOCUMENT_UNAVAILABLE")
	}
	defer original.Close()
	originalIdentity, _, err := physicalIdentity(original)
	if err != nil || originalIdentity != document.Identity {
		return previews.Failure("PREVIEW_OBSOLETE")
	}
	before, err := original.Stat()
	if err != nil {
		return err
	}
	if before.Size() > int64(settings.MaximumSourceMB)<<20 {
		return previews.Failure("PREVIEW_SOURCE_LIMIT")
	}
	source := filepath.Join(directory, "source."+document.Format)
	snapshot, err := os.OpenFile(source, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = service.registerPreviewWork(ctx, directory, dirID, snapshot); err != nil {
		snapshot.Close()
		return err
	}
	hash := sha256.New()
	written, copyError := io.Copy(io.MultiWriter(snapshot, hash), contextReader{ctx, io.LimitReader(original, (int64(settings.MaximumSourceMB)<<20)+1)})
	closeError := snapshot.Close()
	if copyError != nil {
		return copyError
	}
	if closeError != nil {
		return closeError
	}
	if written > int64(settings.MaximumSourceMB)<<20 {
		return previews.Failure("PREVIEW_SOURCE_LIMIT")
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != job.Hash {
		return previews.Failure("PREVIEW_OBSOLETE")
	}
	output := filepath.Join(directory, "preview.pdf")
	convert := previews.Convert
	if service.previewConvert != nil {
		convert = service.previewConvert
	}
	if err = convert(ctx, source, document.Format, output, settings.ConverterPath); err != nil {
		return err
	}
	after, err := original.Stat()
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return previews.Failure("PREVIEW_OBSOLETE")
	}
	info, err := os.Lstat(output)
	if err != nil || !info.Mode().IsRegular() {
		return previews.Failure("PREVIEW_CONVERSION_FAILED")
	}
	if info.Size() > previews.MaximumOutput {
		return previews.Failure("PREVIEW_SIZE_LIMIT")
	}
	if err = storage.ProtectPrivatePath(output, false); err != nil {
		return err
	}
	file, err := os.OpenFile(output, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	id, _, idErr := physicalIdentity(file)
	digest, size, hashErr := hashFile(ctx, file, previews.MaximumOutput)
	syncErr := file.Sync()
	file.Close()
	if err = errors.Join(idErr, hashErr, syncErr); err != nil {
		return err
	}
	if _, err = service.Database.Writer.ExecContext(ctx, "UPDATE preview_workspaces SET output_identity=? WHERE name=? AND directory_identity=?", id, filepath.Base(directory), dirID); err != nil {
		return err
	}
	if err := service.Identity.License.Check(ctx, licensing.ReadDocuments); err != nil {
		return err
	}
	previewFilesMu.Lock()
	defer previewFilesMu.Unlock()
	locator := job.ID + ".preview"
	result, err := service.Database.Writer.ExecContext(ctx, `INSERT INTO private_file_effects(kind,locator,file_identity,sha256,size_bytes,cleanup)
	 SELECT 'preview',?,?,?,?,false FROM preview_cache WHERE id=? AND status='generating'`, locator, id, digest, size, job.ID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return previews.Failure("PREVIEW_OBSOLETE")
	}
	if err = os.Link(output, service.previewPath(job.ID)); err != nil {
		return err
	}
	parent, err := os.OpenRoot(service.previewDirectory())
	if err != nil {
		return err
	}
	defer parent.Close()
	if err = syncManagedDirectory(parent); err != nil {
		return err
	}
	err = service.Database.Write(ctx, func(tx *sql.Tx) error {
		if err := service.Identity.License.Check(ctx, licensing.ReadDocuments); err != nil {
			return err
		}
		if err := service.previewRead(ctx, tx, principal, job.DocumentID, job.Hash); err != nil {
			return err
		}
		current, err := service.libraryPreviewSettings(ctx, tx, document.LibraryID)
		if err != nil {
			return err
		}
		if !current.Enabled || job.Generator != previews.Generator(current.ConverterPath) {
			return previews.Failure("PREVIEW_OBSOLETE")
		}
		if written > int64(current.MaximumSourceMB)<<20 {
			return previews.Failure("PREVIEW_SOURCE_LIMIT")
		}
		var pending int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM preview_cache WHERE id=? AND status='generating' AND content_version_id=(SELECT current_content_version_id FROM physical_files WHERE id=?)", job.ID, document.FileID).Scan(&pending); err != nil {
			return err
		}
		if pending != 1 {
			return previews.Failure("PREVIEW_OBSOLETE")
		}
		if err = service.trimPreviews(ctx, tx, current, size, current.AutomaticCleanup); err != nil {
			return err
		}
		cached, actual, err := cleanupFile(parent, locator)
		if err != nil {
			return err
		}
		cachedHash, cachedSize, readErr := hashFile(ctx, cached, size)
		cached.Close()
		if actual != id || readErr != nil || cachedHash != digest || cachedSize != size {
			return scanFailure("PREVIEW_STORAGE_ERROR")
		}
		_, err = tx.ExecContext(ctx, "UPDATE preview_cache SET status='ready',media_type='application/pdf',size_bytes=?,generated_at=?,last_accessed_at=?,error_code='' WHERE id=?", size, now(), now(), job.ID)
		return err
	})
	if err != nil {
		return err
	}
	return service.drainPrivateFiles(ctx, "preview")
}
