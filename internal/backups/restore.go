package backups

import (
	"context"
	"database/sql"
	"errors"

	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"gestor-documental/internal/domain"
	"gestor-documental/internal/libraries"
	"gestor-documental/internal/licensing"
	"gestor-documental/internal/storage"
	"golang.org/x/sync/errgroup"
)

var extensionPattern = regexp.MustCompile(`^\.[a-zA-Z0-9]{1,10}$`)

func activeLicense(ctx context.Context, license *licensing.Client) error {
	status, err := license.Status(ctx)
	if err != nil {
		return err
	}
	if status.State == "active" || status.State == "grace" || (status.State == "development" && licensing.DevelopmentEnabled()) {
		return nil
	}
	return domain.Failure("RESTORE_LICENSE_REQUIRED", "Se necesita una licencia válida y activa en esta instalación para restaurar.", 403)
}

func safeDirectory(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("destination must be absolute")
	}
	for at := filepath.Clean(path); ; at = filepath.Dir(at) {
		info, err := os.Lstat(at)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("destination traverses a link or non-directory")
		}
		if filepath.Dir(at) == at {
			break
		}
	}
	return nil
}
func isWithin(parent, child string) bool {
	relative, err := filepath.Rel(parent, child)
	return err == nil && (relative == "." || relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative))
}

// ScheduleRestore performs no mutation to application data. ApplyPending runs
// on the next startup, while state lock is held and before workers are started.
func (s *Service) ScheduleRestore(ctx context.Context, id, destination, actor string, license *licensing.Client) (Operation, error) {
	return s.ScheduleRestoreWithMappings(ctx, id, destination, nil, actor, license)
}

func (s *Service) ScheduleRestoreWithMappings(ctx context.Context, id, destination string, mappings map[string]string, actor string, license *licensing.Client, request ...domain.RequestMetadata) (Operation, error) {
	if err := activeLicense(ctx, license); err != nil {
		return Operation{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != "" {
		return Operation{}, fmt.Errorf("backup generation in progress")
	}
	op, err := s.Get(id)
	if err != nil {
		return Operation{}, err
	}
	if op.Kind != "restore" || (op.State != "inspected" && op.State != "attention") || op.Actor != actor {
		return Operation{}, fmt.Errorf("restore preview expired or not owned by this administrator")
	}
	list, err := s.allOperations()
	if err != nil {
		return Operation{}, err
	}
	for _, other := range list {
		if other.ID != id && (other.State == "pending_restart" || other.State == "applying") {
			return Operation{}, fmt.Errorf("another restore is pending")
		}
	}
	if _, _, err = restoreAuthority(ctx, s.DB.Reader, actor, false); err != nil {
		return Operation{}, err
	}
	if op.Manifest == nil {
		return Operation{}, fmt.Errorf("backup has no verified inventory")
	}
	if op.Manifest.Kind == "full" {
		if err = s.validateDestination(ctx, destination); err != nil {
			return Operation{}, err
		}
	} else {
		destination = ""
	}
	known := map[string]RootSummary{}
	for _, root := range op.Manifest.Roots {
		known[root.ID] = root
	}
	cleanMappings := map[string]string{}
	for id, pathname := range mappings {
		root, exists := known[id]
		if !exists || (op.Manifest.Kind == "full" && root.Source == "managed") {
			return Operation{}, fmt.Errorf("invalid root mapping")
		}
		pathname = filepath.Clean(strings.TrimSpace(pathname))
		if err := safeDirectory(pathname); err != nil {
			return Operation{}, fmt.Errorf("root mapping is not an accessible directory: %w", err)
		}
		if isWithin(s.Config.StateDirectory, pathname) || isWithin(pathname, s.Config.StateDirectory) || isWithin(s.Config.PrivateUploadDirectory(), pathname) || isWithin(pathname, s.Config.PrivateUploadDirectory()) || destination != "" && (isWithin(destination, pathname) || isWithin(pathname, destination)) {
			return Operation{}, fmt.Errorf("root mapping overlaps private application data or restore destination")
		}
		cleanMappings[id] = pathname
	}
	op.Destination = destination
	op.Mappings = cleanMappings
	roots := map[string]*restoreRoot{}
	for id, r := range known {
		roots[id] = &restoreRoot{ID: id, LibraryID: r.LibraryID, Source: r.Source, OldPath: r.Path, Status: r.Status}
	}
	if err = s.resolveRoots(ctx, op, op.Manifest.Kind, roots); err != nil {
		return Operation{}, err
	}
	op.Metadata = eventMetadata(request...)
	if err = s.audit(ctx, actor, "backup.restore_scheduled", map[string]any{"operation_id": id, "kind": op.Manifest.Kind, "mapped_roots": len(cleanMappings)}, op.Metadata); err != nil {
		return Operation{}, err
	}

	op.Error = ""
	op.State = "pending_restart"
	op.Stage = "Programada; reinicia el servicio para aplicarla"
	op.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err = s.writeOperation(op); err != nil {
		return Operation{}, err
	}
	return op, nil
}

func (s *Service) validateDestination(ctx context.Context, destination string) error {
	if err := safeDirectory(destination); err != nil {
		return err
	}
	if pathsOverlap(s.Config.StateDirectory, destination) || pathsOverlap(s.Config.PrivateUploadDirectory(), destination) {
		return fmt.Errorf("destination overlaps private application data")
	}
	rows, err := s.DB.Reader.QueryContext(ctx, "SELECT canonical_path FROM storage_roots WHERE status NOT IN ('retired','superseded')")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var root string
		if err = rows.Scan(&root); err != nil {
			return err
		}
		if filepath.IsAbs(root) && pathsOverlap(root, destination) {
			return fmt.Errorf("destination overlaps an existing documentary root")
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return nil
}

func (s *Service) ApplyPending(ctx context.Context, license *licensing.Client) error {
	list, err := s.allOperations()
	if err != nil {
		return err
	}
	for _, op := range list {
		if op.State != "pending_restart" && op.State != "applying" {
			continue
		}
		committed, err := s.reconcileCommitted(ctx, &op)
		if err != nil {
			return err
		}
		if committed {
			continue
		}
		if err := activeLicense(ctx, license); err != nil {
			// Keep the prepared operation for a later valid activation. The normal
			// administration UI must remain available for recovery.
			continue
		}
		if err = s.apply(ctx, &op); err != nil {
			op.State = "attention"
			op.Stage = "Restauración detenida; revisar diagnóstico"
			op.Error = err.Error()
			op.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			_ = s.writeOperation(op)
			s.logAuditFailure(op.ID, s.audit(ctx, op.Actor, "backup.restore_failed", map[string]any{"operation_id": op.ID, "error_code": "RESTORE_APPLY_FAILED"}, op.Metadata))
			continue
		}
	}
	return nil
}

type restoreRoot struct {
	ID, LibraryID, Source, OldPath, Status string
	NewPath, Identity                      string
	Sensitive                              bool
	Verified                               bool
	Revision                               int64
}
type restoreFile struct {
	ID, Root, Filename           string
	NewPath, Relative, Identity  string
	PrimaryLocation              string
	CurrentVersion, Hash         string
	Size                         int64
	Managed, Available, Document bool
	Confirmed                    bool
}
type restoreUpload struct {
	ID, Locator          string
	NewLocator, Identity string
	Document, Hash       string
	Size                 int64
}
type restoreIndex struct {
	roots   map[string]*restoreRoot
	files   map[string]*restoreFile
	uploads map[string]*restoreUpload
}

func collectIndex(ctx context.Context, pkg *Package) (restoreIndex, error) {
	idx := restoreIndex{roots: map[string]*restoreRoot{}, files: map[string]*restoreFile{}, uploads: map[string]*restoreUpload{}}
	err := decodeTable(ctx, pkg, "storage_roots", func(row map[string]any) error {
		r := &restoreRoot{ID: stringValue(row["id"]), LibraryID: stringValue(row["library_id"]), Source: stringValue(row["storage_source"]), OldPath: stringValue(row["canonical_path"]), Status: stringValue(row["status"]), Revision: intValue(row["configuration_revision"])}
		if !validID(r.ID) {
			return fmt.Errorf("invalid root identity")
		}
		idx.roots[r.ID] = r
		return nil
	})
	if err != nil {
		return idx, err
	}
	err = decodeTable(ctx, pkg, "physical_files", func(row map[string]any) error {
		id := stringValue(row["id"])
		if !validID(id) {
			return fmt.Errorf("invalid file identity")
		}
		idx.files[id] = &restoreFile{ID: id, PrimaryLocation: stringValue(row["primary_location_id"]), CurrentVersion: stringValue(row["current_content_version_id"]), Managed: stringValue(row["storage_source"]) == "managed", Available: stringValue(row["availability"]) == "available"}
		return nil
	})
	if err != nil {
		return idx, err
	}
	err = decodeTable(ctx, pkg, "content_versions", func(row map[string]any) error {
		file := idx.files[stringValue(row["physical_file_id"])]
		if file != nil && file.CurrentVersion == stringValue(row["id"]) {
			file.Hash = stringValue(row["sha256"])
			file.Size = intValue(row["size_bytes"])
		}
		return nil
	})
	if err != nil {
		return idx, err
	}
	err = decodeTable(ctx, pkg, "physical_file_locations", func(row map[string]any) error {
		relative := stringValue(row["relative_path"])
		if relative == "" || strings.Contains(relative, "\\") || !filepath.IsLocal(filepath.FromSlash(relative)) || filepath.ToSlash(filepath.Clean(filepath.FromSlash(relative))) != relative {
			return fmt.Errorf("invalid relative file location")
		}
		file := idx.files[stringValue(row["physical_file_id"])]
		if file == nil {
			return fmt.Errorf("location without file")
		}
		if row["retired_at"] != nil || stringValue(row["id"]) != file.PrimaryLocation {
			return nil
		}
		id := stringValue(row["physical_file_id"])
		if !validID(id) {
			return fmt.Errorf("invalid file identity")
		}
		file.Root = stringValue(row["root_id"])
		file.Filename = stringValue(row["relative_path"])
		return nil
	})
	if err != nil {
		return idx, err
	}
	documents := map[string]*restoreFile{}
	err = decodeTable(ctx, pkg, "documents", func(row map[string]any) error {
		if row["deleted_at"] == nil {
			if file := idx.files[stringValue(row["physical_file_id"])]; file != nil {
				file.Document = true
				documents[stringValue(row["id"])] = file
			}
		}
		return nil
	})
	if err != nil {
		return idx, err
	}
	err = decodeTable(ctx, pkg, "upload_items", func(row map[string]any) error {
		status := stringValue(row["status"])
		if status == "staged" || status == "retained" {
			id := stringValue(row["id"])
			if !validID(id) {
				return fmt.Errorf("invalid upload identity")
			}
			idx.uploads[id] = &restoreUpload{ID: id, Locator: stringValue(row["private_temporary_locator"]), Document: stringValue(row["document_id"]), Hash: stringValue(row["sha256"]), Size: intValue(row["size_bytes"])}
		}
		return nil
	})
	if err != nil {
		return idx, err
	}
	if pkg.Manifest.Kind == "full" {
		entries := make(map[string]Entry, len(pkg.Manifest.Entries))
		for _, entry := range pkg.Manifest.Entries {
			entries[entry.Name] = entry
			switch {
			case strings.HasPrefix(entry.Name, "files/"):
				file := idx.files[strings.TrimPrefix(entry.Name, "files/")]
				if file == nil || !file.Managed || !file.Available || !file.Document || idx.roots[file.Root] == nil || idx.roots[file.Root].Source != "managed" || !matchesVersion(entry, file) {
					return idx, fmt.Errorf("managed entry %s does not match its current version", entry.Name)
				}
			case strings.HasPrefix(entry.Name, "uploads/"):
				upload := idx.uploads[strings.TrimPrefix(entry.Name, "uploads/")]
				if upload == nil || entry.Size != upload.Size || entry.SHA256 != upload.Hash || !matchesVersion(entry, documents[upload.Document]) {
					return idx, fmt.Errorf("private entry %s does not match its current version", entry.Name)
				}
			}
		}
		if pkg.Manifest.PhysicalFiles != int64(len(entries)-len(tables)) {
			return idx, fmt.Errorf("physical inventory count mismatch")
		}
		for _, file := range idx.files {
			if file.Managed && file.Available && file.Document && pkg.Files["files/"+file.ID] == nil {
				return idx, fmt.Errorf("managed document missing from complete backup")
			}
		}
		for id := range idx.uploads {
			if pkg.Files["uploads/"+id] == nil {
				return idx, fmt.Errorf("private upload missing from complete backup")
			}
		}
	}
	return idx, nil
}

func matchesVersion(entry Entry, file *restoreFile) bool {
	return file != nil && file.CurrentVersion != "" && len(file.Hash) == 64 && entry.Size == file.Size && entry.SHA256 == file.Hash
}

// A previous commit requires bookkeeping and cleanup only. License checks
// govern applying a restore, not reclaiming its already-consumed staging files.
func (s *Service) reconcileCommitted(ctx context.Context, op *Operation) (bool, error) {
	var recovered string
	err := s.DB.Reader.QueryRowContext(ctx, "SELECT coalesce(details_json::jsonb #>> '{recovery_user}','') FROM audit_events WHERE event_type='backup.restore_committed' AND details_json::jsonb #>> '{operation_id}'=? ORDER BY occurred_at DESC LIMIT 1", op.ID).Scan(&recovered)
	if err == nil {
		op.RecoveryUser = recovered
		op.State = "complete"
		op.Error = ""
		op.Stage = "Restauración aplicada"
		op.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if err = s.writeOperation(*op); err != nil {
			return true, err
		}
		if err = s.cleanRestoreFiles(*op); err != nil {
			s.logAuditFailure(op.ID, err)
		}
		return true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return false, err
}

func (s *Service) apply(ctx context.Context, op *Operation) error {
	if _, _, err := restoreAuthority(ctx, s.DB.Reader, op.Actor, false); err != nil {
		return err
	}
	if err := s.audit(ctx, op.Actor, "backup.restore_started", map[string]any{"operation_id": op.ID}, op.Metadata); err != nil {
		return err
	}
	pkg, err := s.stagedPackage(ctx, *op)
	if err != nil {
		return err
	}
	defer pkg.Close()
	idx, err := collectIndex(ctx, pkg)
	if err != nil {
		return err
	}
	if pkg.Manifest.Kind == "full" {
		if err = s.validateDestination(ctx, op.Destination); err != nil {
			return err
		}
	}
	if err = s.resolveRoots(ctx, *op, pkg.Manifest.Kind, idx.roots); err != nil {
		return err
	}
	op.State = "applying"
	op.Stage = "Preparando documentos aislados"
	op.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err = s.writeOperation(*op); err != nil {
		return err
	}
	if err = s.restoreSpace(ctx, *op, pkg, &idx); err != nil {
		return err
	}
	op.Stage = "Guardando punto lógico de recuperación"
	_ = s.writeOperation(*op)
	if err = s.writeRecoveryPoint(ctx, op.ID); err != nil {
		return err
	}
	if err = s.restoreSpace(ctx, *op, pkg, &idx); err != nil {
		return err
	}
	if pkg.Manifest.Kind == "full" {
		if err = s.prepareFiles(ctx, op, pkg, &idx); err != nil {
			return err
		}
	}
	if err = s.resolveRoots(ctx, *op, pkg.Manifest.Kind, idx.roots); err != nil {
		return err
	}
	op.Stage = "Comprobando referencias físicas"
	_ = s.writeOperation(*op)
	if err = s.prepareReferences(ctx, pkg.Manifest.Kind, &idx); err != nil {
		return err
	}
	op.Stage = "Aplicando datos lógicos"
	_ = s.writeOperation(*op)
	if pkg.Manifest.Kind == "full" {
		if err = s.verifyPreparedFiles(ctx, pkg, &idx); err != nil {
			return err
		}
	}
	if err = s.importLogical(ctx, op, pkg, &idx); err != nil {
		return err
	}
	op.State = "complete"
	op.Stage = "Restauración aplicada; inicia sesión nuevamente"
	op.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err = s.writeOperation(*op); err != nil {
		return err
	}
	pkg.Close()
	if err = s.cleanRestoreFiles(*op); err != nil {
		s.logAuditFailure(op.ID, err)
	}
	return nil
}

func (s *Service) prepareReferences(ctx context.Context, kind string, idx *restoreIndex) error {
	for _, file := range idx.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if kind == "full" && file.Managed {
			file.Confirmed = file.NewPath != ""
			continue
		}
		root := idx.roots[file.Root]
		if !file.Available || root == nil || !root.Verified {
			continue
		}
		identity, err := libraries.VerifyRestoreReference(root.NewPath, root.Identity, file.Filename, file.Hash, file.Size)
		if err != nil {
			continue
		}
		file.Identity, file.Confirmed = identity, true
	}
	return nil
}

func (s *Service) prepareFiles(ctx context.Context, op *Operation, pkg *Package, idx *restoreIndex) error {
	var err error
	destination := filepath.Join(op.Destination, "aidex-restore-"+op.ID)
	if err := os.Mkdir(destination, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if err := safeDirectory(destination); err != nil {
		return err
	}
	for _, root := range idx.roots {
		if root.Source != "managed" {
			continue
		}
		root.NewPath = filepath.Join(destination, root.ID)
		if err := os.Mkdir(root.NewPath, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		if err := safeDirectory(root.NewPath); err != nil {
			return err
		}
		root.NewPath, root.Identity, root.Sensitive, err = libraries.InspectRestoreDirectory(root.NewPath)
		if err != nil {
			return err
		}
	}
	if err = s.resolveRoots(ctx, *op, pkg.Manifest.Kind, idx.roots); err != nil {
		return err
	}
	if len(idx.uploads) > 0 {
		if err = storage.PrepareLocalPrivateDirectory(s.Config.PrivateUploadDirectory()); err != nil {
			return err
		}
	}
	// All entries have unique output paths and ownership records. Keep a
	// small number of copies in flight so filesystem flushes can overlap.
	group, copyCtx := errgroup.WithContext(ctx)
	group.SetLimit(4)
	var progress sync.Mutex
	copied := int64(0)
	for _, entry := range pkg.Manifest.Entries {
		if copyCtx.Err() != nil {
			break
		}
		prefix, id, _ := strings.Cut(entry.Name, "/")
		if prefix != "files" && prefix != "uploads" {
			continue
		}
		group.Go(func() error {
			if err := copyCtx.Err(); err != nil {
				return err
			}
			var target string
			var identity *string
			if prefix == "files" {
				file := idx.files[id]
				file.Relative = restoredName(file)
				file.NewPath = filepath.Join(idx.roots[file.Root].NewPath, file.Relative)
				target, identity = file.NewPath, &file.Identity
			} else {
				upload := idx.uploads[id]
				upload.NewLocator = restoredUploadName(op.ID, id)
				target, identity = filepath.Join(s.Config.PrivateUploadDirectory(), upload.NewLocator), &upload.Identity
			}
			value, err := s.publishEntry(copyCtx, op.ID, pkg, target, entry)
			if err != nil {
				return err
			}
			*identity = value
			progress.Lock()
			defer progress.Unlock()
			copied++
			if copied%256 == 0 || copied == pkg.Manifest.PhysicalFiles {
				s.progress(op, fmt.Sprintf("Archivos recuperados: %d de %d", copied, pkg.Manifest.PhysicalFiles), op.Bytes)
			}
			return nil
		})
	}
	if err = group.Wait(); err != nil {
		return err
	}
	return ctx.Err()
}

func (s *Service) publishEntry(ctx context.Context, operation string, pkg *Package, target string, expected Entry) (string, error) {
	entry := pkg.Files[expected.Name]
	if entry == nil {
		return "", fmt.Errorf("missing archive file")
	}
	folder := filepath.Dir(target)
	if err := safeDirectory(folder); err != nil {
		return "", err
	}
	parent, err := os.OpenRoot(folder)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	publication := libraries.FilePublication{Database: s.DB, Operation: operation, Entry: expected.Name, Hash: expected.SHA256, Size: expected.Size}
	id, err := publication.Publish(ctx, parent, filepath.Base(target), func() (io.ReadCloser, error) {
		size := uint64(expected.Size)
		if err := s.checkSpace(diskNeed{folder, size + size/5 + 4096}); err != nil {
			return nil, err
		}
		return entry.Open()
	}, nil)
	if err != nil {
		return "", err
	}
	return id, publication.CleanPartial(ctx, parent)
}

// The logical recovery point can take time to write. Check the prepared names
// again immediately before importing, using the archive entries' recorded bytes.
func (s *Service) verifyPreparedFiles(ctx context.Context, pkg *Package, idx *restoreIndex) error {
	var uploadRoot string
	for _, entry := range pkg.Manifest.Entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		var directory, rootID, name, want string
		switch {
		case strings.HasPrefix(entry.Name, "files/"):
			f := idx.files[strings.TrimPrefix(entry.Name, "files/")]
			r := idx.roots[f.Root]
			directory, rootID, name, want = r.NewPath, r.Identity, f.Relative, f.Identity
		case strings.HasPrefix(entry.Name, "uploads/"):
			u := idx.uploads[strings.TrimPrefix(entry.Name, "uploads/")]
			directory = s.Config.PrivateUploadDirectory()
			if uploadRoot == "" {
				_, id, _, err := libraries.InspectRestoreDirectory(directory)
				if err != nil {
					return err
				}
				uploadRoot = id
			}
			rootID, name, want = uploadRoot, u.NewLocator, u.Identity
		default:
			continue
		}
		id, err := libraries.VerifyRestoreReference(directory, rootID, name, entry.SHA256, entry.Size)
		if err != nil {
			return err
		}
		if id != want {
			return fmt.Errorf("restored file identity changed before import")
		}
	}
	return nil
}
