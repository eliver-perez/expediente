package libraries

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"gestor-documental/internal/domain"
	"gestor-documental/internal/storage"
)

const stagingDirectory = ".aidex-staging"

func singleComponent(name string) bool {
	return relativeSafe(name) && !strings.ContainsAny(name, `/\:`)
}

// FilePublication is local to an installation and an opened destination. Its
// evidence is never imported from a portable backup.
type FilePublication struct {
	Database               *storage.Database
	Operation, Entry, Hash string
	Size                   int64
	// A pre-journal materialization may already have recorded its final identity.
	PublishedIdentity string
}

type publicationRecord struct {
	path, parent, directory, name, identity string
}

func (p FilePublication) record(ctx context.Context, parent *os.Root) (r publicationRecord, err error) {
	file, err := parent.Open(".")
	if err != nil {
		return r, err
	}
	defer file.Close()
	r.path = parent.Name()
	r.parent, _, err = physicalIdentity(file)
	if err != nil {
		return r, err
	}
	var recordedParent string
	err = p.Database.Reader.QueryRowContext(ctx, "SELECT parent_identity,directory_identity,partial_name,file_identity FROM file_publications WHERE operation_id=? AND entry_key=? AND parent_path=?", p.Operation, p.Entry, r.path).Scan(&recordedParent, &r.directory, &r.name, &r.identity)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err == nil && recordedParent != r.parent {
		return r, scanFailure("STORAGE_PATH_INVALID")
	}
	return r, err
}

func openStaging(parent *os.Root, recorded string) (*os.Root, string, error) {
	if recorded == "" {
		if err := makePublicationDirectory(parent); err == nil {
			if err = syncManagedDirectory(parent); err != nil {
				return nil, "", err
			}
		} else if !os.IsExist(err) {
			return nil, "", err
		}
	}
	info, err := parent.Lstat(stagingDirectory)
	if err != nil {
		return nil, "", err
	}
	if !info.IsDir() {
		return nil, "", scanFailure("STORAGE_PATH_INVALID")
	}
	stage, err := parent.OpenRoot(stagingDirectory)
	if err != nil {
		return nil, "", err
	}
	dir, err := stage.Open(".")
	if err != nil {
		stage.Close()
		return nil, "", err
	}
	defer dir.Close()
	after, err := dir.Stat()
	id, _, idErr := physicalIdentity(dir)
	if err != nil || idErr != nil || !os.SameFile(info, after) || (recorded != "" && recorded != id) {
		stage.Close()
		return nil, "", scanFailure("STORAGE_PATH_INVALID")
	}
	if err = verifyPrivateDirectory(dir); err != nil {
		stage.Close()
		return nil, "", err
	}
	return stage, id, nil
}

func (p FilePublication) verify(ctx context.Context, file *os.File, identity string) error {
	actual, _, err := physicalIdentity(file)
	if err != nil || identity == "" || actual != identity {
		return scanFailure("STORAGE_COLLISION")
	}
	digest, size, err := hashFile(ctx, file, p.Size)
	if err != nil {
		return err
	}
	if digest != p.Hash || size != p.Size {
		return scanFailure("STORAGE_INTEGRITY_FAILED")
	}
	return nil
}

// Never resume writes into an existing partial. Interrupted copies are unlinked only in
// the pinned private directory, and a new exclusive name is used for each copy.
func (p FilePublication) copy(ctx context.Context, stage *os.Root, r *publicationRecord, source func() (io.ReadCloser, error)) error {
	input, err := source()
	if err != nil {
		return err
	}
	defer input.Close()
	name := domain.NewID() + ".part"
	f, err := stage.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	id, strong, err := physicalIdentity(f)
	if err != nil || !strong {
		return scanFailure("STORAGE_INTEGRITY_FAILED")
	}
	// No payload is written until its identity is durable. A crash before this
	// INSERT can leave only an empty, unidentified name, which is preserved.
	err = p.Database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `INSERT INTO file_publications(operation_id,entry_key,parent_path,parent_identity,directory_identity,partial_name,file_identity) VALUES(?,?,?,?,?,?,?)
	 ON CONFLICT(operation_id,entry_key,parent_path) DO UPDATE SET directory_identity=excluded.directory_identity,partial_name=excluded.partial_name,file_identity=excluded.file_identity WHERE file_publications.file_identity=? AND file_publications.parent_identity=excluded.parent_identity`, p.Operation, p.Entry, r.path, r.parent, r.directory, name, id, r.identity)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil || count != 1 {
			return scanFailure("VERSION_SUPERSEDED")
		}
		if p.Entry == "materialization" {
			_, err = tx.ExecContext(ctx, `UPDATE materializations SET partial_relative_path=regexp_replace(target_relative_path,'[^/]+$','')||? WHERE id=?`, stagingDirectory+"/"+name, p.Operation)
		}
		return err
	})
	if err != nil {
		return err
	}
	r.name, r.identity = name, id
	hash := sha256.New()
	size, err := copyDocument(ctx, io.MultiWriter(f, hash), io.LimitReader(input, p.Size+1))
	if err != nil {
		return err
	}
	if size != p.Size || fmt.Sprintf("%x", hash.Sum(nil)) != p.Hash {
		return scanFailure("STORAGE_INTEGRITY_FAILED")
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return syncManagedDirectory(stage)
}

// Publish resumes a verified copy or creates one, then links it without replacement.
// A final name can only be adopted with independently recorded OS identity and bytes.
func (p FilePublication) Publish(ctx context.Context, parent *os.Root, name string, source func() (io.ReadCloser, error), checkpoint func(string) error) (string, error) {
	if !singleComponent(name) {
		return "", scanFailure("STORAGE_PATH_INVALID")
	}
	r, err := p.record(ctx, parent)
	if err != nil {
		return "", err
	}
	if f, err := materializationFile(parent, name); err == nil {
		defer f.Close()
		id := r.identity
		if p.PublishedIdentity != "" {
			id = p.PublishedIdentity
		}
		if err = p.verify(ctx, f, id); err != nil {
			return "", err
		}
		return id, syncManagedDirectory(parent)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if p.PublishedIdentity != "" {
		return "", scanFailure("STORAGE_INTEGRITY_FAILED")
	}
	stage, dirID, err := openStaging(parent, r.directory)
	if os.IsNotExist(err) && r.directory != "" {
		if err = makePublicationDirectory(parent); err != nil {
			return "", err
		}
		if err = syncManagedDirectory(parent); err != nil {
			return "", err
		}
		stage, dirID, err = openStaging(parent, "")
		r.name = "" // Any displaced directory and its entries are left intact.
	}
	if err != nil {
		return "", err
	}
	defer stage.Close()
	r.directory = dirID
	verified := false
	if r.name != "" {
		file, id, err := cleanupFile(stage, r.name)
		if err == nil {
			if id != r.identity {
				file.Close()
				return "", scanFailure("STORAGE_COLLISION")
			}
			digest, size, readErr := hashFile(ctx, file, p.Size)
			// A fully written copy may have been interrupted before its fsync.
			verified = readErr == nil && digest == p.Hash && size == p.Size
			file.Close()
			if readErr != nil {
				return "", readErr
			}
			if !verified {
				if err = stage.Remove(r.name); err != nil {
					return "", err
				}
			}
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	if !verified {
		if checkpoint != nil {
			if err = checkpoint("before_copy"); err != nil {
				return "", err
			}
		}
		if err = p.copy(ctx, stage, &r, source); err != nil {
			return "", err
		}
	}
	if checkpoint != nil {
		if err = checkpoint("before_publish"); err != nil {
			return "", err
		}
	}
	f, err := materializationFile(stage, r.name)
	if err != nil {
		return "", err
	}
	if err = p.verify(ctx, f, r.identity); err != nil {
		f.Close()
		return "", err
	}
	f.Close()
	// New copies were flushed by copy. Reused bytes may have survived a
	// stop before that flush, so sync a write-capable handle on recovery.
	if verified {
		writer, err := stage.OpenFile(r.name, os.O_WRONLY, 0)
		if err != nil {
			return "", err
		}
		actual, _, idErr := physicalIdentity(writer)
		if idErr != nil || actual != r.identity {
			writer.Close()
			return "", scanFailure("STORAGE_COLLISION")
		}
		err = writer.Sync()
		writer.Close()
		if err != nil {
			return "", err
		}
	}
	dir, err := parent.Open(".")
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if err = linkPublication(stage, r.name, dir, name, r.identity); err != nil {
		return "", scanFailure("STORAGE_PUBLICATION_FAILED")
	}
	if err = syncManagedDirectory(parent); err != nil {
		return "", err
	}
	if checkpoint != nil {
		if err = checkpoint("after_publish"); err != nil {
			return "", err
		}
	}
	final, err := materializationFile(parent, name)
	if err != nil {
		return "", err
	}
	defer final.Close()
	return r.identity, p.verify(ctx, final, r.identity)
}

// CleanPartial never unlinks a documentary name or an unjournaled legacy partial.
// Keep the identity record until the caller commits the entire logical operation.
func (p FilePublication) CleanPartial(ctx context.Context, parent *os.Root) error {
	r, err := p.record(ctx, parent)
	if err != nil || r.name == "" {
		return err
	}
	stage, _, err := openStaging(parent, r.directory)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer stage.Close()
	file, identity, err := cleanupFile(stage, r.name)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	file.Close()
	if identity != r.identity {
		return scanFailure("STORAGE_COLLISION")
	}
	if err = stage.Remove(r.name); err != nil {
		return err
	}
	return syncManagedDirectory(stage)
}

// RecoverablePartialSize supplies space planning with the footprint of a
// partial that this same publication can reuse or remove. Unknown entries
// contribute no credit.
func (p FilePublication) RecoverablePartialSize(ctx context.Context, parent *os.Root) (int64, error) {
	record, err := p.record(ctx, parent)
	if err != nil || record.name == "" {
		return 0, err
	}
	stage, _, err := openStaging(parent, record.directory)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer stage.Close()
	file, identity, err := cleanupFile(stage, record.name)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer file.Close()
	if identity != record.identity {
		return 0, nil
	}
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	return min(info.Size(), p.Size), nil
}
