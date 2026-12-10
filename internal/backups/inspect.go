package backups

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gestor-documental/internal/domain"
	"gestor-documental/internal/libraries"
)

// Inspect is the synchronous entry point used by maintenance and tests.
func (s *Service) Inspect(ctx context.Context, source io.Reader, password, actor string) (Operation, error) {
	op, err := s.receiveInspection(ctx, source, actor, domain.RequestMetadata{})
	if err != nil {
		return op, err
	}
	defer s.release()
	return s.finishInspection(ctx, op, password)
}

// StartInspection receives the body on the request context, then hands off
// verification to the operation worker so the response can carry the ID.
func (s *Service) StartInspection(ctx context.Context, source io.Reader, password, actor string, metadata domain.RequestMetadata) (Operation, error) {
	op, err := s.receiveInspection(ctx, source, actor, metadata)
	if err != nil {
		return op, err
	}
	worker, cancel := context.WithTimeout(context.Background(), 8*time.Hour)
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()
	go func() {
		defer s.release()
		defer cancel()
		_, _ = s.finishInspection(worker, op, password)
	}()
	return op, nil
}

func (s *Service) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active = ""
	s.cancel = nil
}

func (s *Service) receiveInspection(ctx context.Context, source io.Reader, actor string, metadata domain.RequestMetadata) (Operation, error) {
	s.mu.Lock()
	if s.active != "" {
		s.mu.Unlock()
		return Operation{}, domain.Failure("BACKUP_BUSY", "Hay otra generación o inspección en curso.", 409)
	}
	id := domain.NewID()
	s.active = id
	s.mu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	op := Operation{ID: id, Kind: "restore", State: "receiving", Stage: "Recibiendo el paquete", Actor: actor, CreatedAt: now, UpdatedAt: now, Metadata: eventMetadata(metadata)}
	if err := s.audit(ctx, actor, "backup.inspection_started", operationDetails(op), op.Metadata); err != nil {
		s.release()
		return Operation{}, err
	}
	if err := s.writeOperation(op); err != nil {
		s.release()
		return Operation{}, err
	}
	if err := s.receivePackage(ctx, &op, source); err != nil {
		defer s.release()
		s.logAuditFailure(id, s.cleanRestoreFiles(op))
		s.operationFailed(op, err, "backup.inspection_failed")
		return Operation{}, err
	}
	op.State = "inspecting"
	op.Stage = "Verificando el paquete"
	op.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := s.writeOperation(op); err != nil {
		s.release()
		s.logAuditFailure(id, s.cleanRestoreFiles(op))
		return Operation{}, err
	}
	return op, nil
}

func (s *Service) receivePackage(ctx context.Context, op *Operation, source io.Reader) error {
	f, err := s.createRestoreFile(op, ".incoming")
	if err != nil {
		return err
	}
	defer f.Close()
	writer := &budgetWriter{s: s, path: s.directory, dest: f}
	op.Bytes, err = io.Copy(writer, io.LimitReader(&contextReader{ctx, source}, MaxPackage+1))
	if err != nil {
		return err
	}
	if op.Bytes > MaxPackage {
		return fmt.Errorf("el paquete excede el límite del formato")
	}
	return f.Sync()
}

func (s *Service) finishInspection(ctx context.Context, op Operation, password string) (_ Operation, result error) {
	defer func() {
		if result != nil {
			s.logAuditFailure(op.ID, s.cleanRestoreFiles(op))
			s.operationFailed(op, result, "backup.inspection_failed")
		}
	}()
	path, err := s.decodeInspection(ctx, &op, password)
	if err != nil {
		return Operation{}, err
	}
	pkg, err := readZip(ctx, path, true)
	if err != nil {
		return Operation{}, err
	}
	defer pkg.Close()
	if err = validateInventory(pkg); err != nil {
		return Operation{}, err
	}
	s.progress(&op, "Validando datos en PostgreSQL", op.Bytes)
	if err = s.validateLogical(ctx, pkg, op.ID); err != nil {
		return Operation{}, fmt.Errorf("validación lógica del respaldo: %w", err)
	}
	if err = s.audit(ctx, op.Actor, "backup.inspected", map[string]any{"operation_id": op.ID, "kind": pkg.Manifest.Kind}, op.Metadata); err != nil {
		return Operation{}, err
	}
	op.State = "inspected"
	op.Stage = "Verificado y pendiente de confirmación"
	op.Manifest = manifestSummary(pkg.Manifest)
	op.ManifestDigest = pkg.ManifestDigest
	op.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return op, s.writeOperation(op)
}

func (s *Service) decodeInspection(ctx context.Context, op *Operation, password string) (string, error) {
	incoming := filepath.Join(s.directory, op.ID+".incoming")
	f, err := os.Open(incoming)
	if err != nil {
		return "", err
	}
	defer f.Close()
	encrypted, err := packageEncryption(f, password)
	if err != nil {
		return "", err
	}
	if !encrypted {
		return incoming, nil
	}
	if err = s.checkSpace(diskNeed{s.directory, uint64(op.Bytes)}); err != nil {
		return "", err
	}
	s.progress(op, "Descifrando paquete", op.Bytes)
	plain, err := s.createRestoreFile(op, ".plain")
	if err != nil {
		return "", err
	}
	defer plain.Close()
	if err = decryptPackage(ctx, f, &budgetWriter{s: s, path: s.directory, dest: plain}, password); err != nil {
		return "", err
	}
	if err = plain.Sync(); err != nil {
		return "", err
	}
	if err = plain.Close(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if err = s.removeRestoreFile(op.ID, ".incoming", op.IncomingIdentity); err != nil {
		return "", err
	}
	return filepath.Join(s.directory, op.ID+".plain"), nil
}

// Inspect in a disposable PostgreSQL schema to catch malformed rows, constraints,
// broken references and schema drift before a restore is scheduled. This
// scratch database has a blank license state and never enters the archive.
func (s *Service) validateLogical(ctx context.Context, pkg *Package, operation string) error {
	idx, err := collectIndex(ctx, pkg)
	if err != nil {
		return err
	}
	if len(pkg.Manifest.Roots) != len(idx.roots) {
		return fmt.Errorf("root inventory mismatch")
	}
	for _, entry := range pkg.Manifest.Roots {
		root := idx.roots[entry.ID]
		if root == nil || root.LibraryID != entry.LibraryID || root.Source != entry.Source || root.OldPath != entry.Path || root.Status != entry.Status {
			return fmt.Errorf("root inventory mismatch")
		}
	}
	dbPath, err := s.databaseDirectory(ctx)
	if err != nil {
		return err
	}
	if err = s.checkSpace(diskNeed{dbPath, logicalSpace(pkg)}); err != nil {
		return err
	}
	db, cleanup, err := s.DB.Scratch(ctx, operation)
	if err != nil {
		return err
	}
	defer cleanup()
	transaction, err := db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	if _, err = transaction.ExecContext(ctx, "SET CONSTRAINTS ALL DEFERRED"); err != nil {
		return err
	}
	for i := len(tables) - 1; i >= 0; i-- {
		if tables[i] == "audit_events" {
			continue
		}
		if _, err = transaction.ExecContext(ctx, "DELETE FROM \""+tables[i]+"\""); err != nil {
			return err
		}
	}
	for _, table := range tables {
		columns, e := tableColumns(ctx, transaction, table)
		if e != nil {
			return e
		}
		if e = importTable(ctx, transaction, pkg, pkg.Files["tables/"+table+".jsonl"], table, columns, &idx, func() error { return s.checkSpace(diskNeed{dbPath, 0}) }); e != nil {
			return fmt.Errorf("%s: %w", table, e)
		}
	}
	// Force every deferred foreign key to be checked before accepting a package.
	_, err = transaction.ExecContext(ctx, "SET CONSTRAINTS ALL IMMEDIATE")
	return err
}

func validateInventory(pkg *Package) error {
	for _, table := range tables {
		name := "tables/" + table + ".jsonl"
		if pkg.Files[name] == nil {
			return fmt.Errorf("missing required table: %s", table)
		}
		if count, ok := pkg.Manifest.Tables[table]; !ok || count < 0 || uint64(count) > pkg.Files[name].UncompressedSize64/3 {
			return fmt.Errorf("invalid table count: %s", table)
		}
	}
	for _, entry := range pkg.Manifest.Entries {
		if strings.HasPrefix(entry.Name, "tables/") {
			table := strings.TrimSuffix(strings.TrimPrefix(entry.Name, "tables/"), ".jsonl")
			if !strings.HasSuffix(entry.Name, ".jsonl") || !tableSet[table] {
				return fmt.Errorf("unexpected database component")
			}
		} else if strings.HasPrefix(entry.Name, "files/") || strings.HasPrefix(entry.Name, "uploads/") {
			if pkg.Manifest.Kind != "full" {
				return fmt.Errorf("physical file in basic backup")
			}
			id := strings.TrimPrefix(strings.TrimPrefix(entry.Name, "files/"), "uploads/")
			if !validID(id) || strings.Contains(id, "/") {
				return fmt.Errorf("invalid physical file identity")
			}
		} else {
			return fmt.Errorf("unauthorized archive component")
		}
	}
	if pkg.Manifest.Kind == "basic" && pkg.Manifest.PhysicalFiles != 0 {
		return fmt.Errorf("basic backup claims physical files")
	}
	return nil
}

func (s *Service) stagedPackage(ctx context.Context, op Operation) (*Package, error) {
	suffix, expected := ".incoming", op.IncomingIdentity
	if op.PlainIdentity != "" {
		suffix, expected = ".plain", op.PlainIdentity
	}
	if expected == "" { // Legacy operations remain readable without claiming their files for removal.
		if _, err := os.Lstat(filepath.Join(s.directory, op.ID+".plain")); err == nil {
			suffix = ".plain"
		}
	} else {
		root, err := os.OpenRoot(s.directory)
		if err != nil {
			return nil, err
		}
		actual, err := libraries.RecoveryFileIdentity(root, op.ID+suffix)
		root.Close()
		if err != nil || actual != expected {
			return nil, fmt.Errorf("staged package identity changed")
		}
	}
	pkg, err := readZip(ctx, filepath.Join(s.directory, op.ID+suffix), true)
	if err != nil {
		return nil, err
	}
	if err = validateInventory(pkg); err == nil && op.Manifest != nil &&
		(op.Manifest.CreatedAt != pkg.Manifest.CreatedAt || op.Manifest.Kind != pkg.Manifest.Kind || op.ManifestDigest != "" && op.ManifestDigest != pkg.ManifestDigest) {
		err = fmt.Errorf("backup changed since inspection")
	}
	if err != nil {
		pkg.Close()
		return nil, err
	}
	return pkg, nil
}

func (s *Service) CancelInspection(ctx context.Context, id, actor string, metadata domain.RequestMetadata) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, err := s.Get(id)
	if err != nil {
		return err
	}
	if op.Kind != "restore" || op.Actor != actor {
		return fmt.Errorf("cannot cancel this operation")
	}
	switch op.State {
	case "inspected", "failed", "attention", "interrupted", "inspecting":
	default:
		return fmt.Errorf("cannot cancel this operation")
	}
	if err = s.audit(ctx, actor, "backup.inspection_discard_requested", operationDetails(op), metadata); err != nil {
		return err
	}
	if s.active == id {
		if s.cancel == nil {
			return fmt.Errorf("inspection is still receiving the package")
		}
		s.cancel()
		return nil
	}
	op.State = "cancelled"
	op.Stage = "Vista previa descartada"
	op.Manifest = nil
	op.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err = s.writeOperation(op); err != nil {
		return err
	}
	return s.cleanRestoreFiles(op)
}
