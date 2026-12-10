package backups

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"gestor-documental/internal/libraries"
	"gestor-documental/internal/storage"
)

func (s *Service) createRestoreFile(op *Operation, suffix string) (*os.File, error) {
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.OpenFile(op.ID+suffix, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	id, err := libraries.CaptureRecoveryIdentity(file)
	if err == nil {
		if suffix == ".incoming" {
			op.IncomingIdentity = id
		} else {
			op.PlainIdentity = id
		}
		err = s.writeOperation(*op)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func (s *Service) removeRestoreFile(id, suffix, identity string) error {
	if identity == "" {
		return nil
	}
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return err
	}
	defer root.Close()
	actual, err := libraries.RecoveryFileIdentity(root, id+suffix)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if actual != identity {
		return fmt.Errorf("restore temporary identity changed")
	}
	if err = root.Remove(id + suffix); err != nil && !os.IsNotExist(err) {
		return err
	}
	return storage.SyncDirectory(s.directory)
}

func (s *Service) cleanRestoreFiles(op Operation) error {
	return errors.Join(s.removeRestoreFile(op.ID, ".incoming", op.IncomingIdentity), s.removeRestoreFile(op.ID, ".plain", op.PlainIdentity))
}

func (s *Service) reconcileOperation(op Operation) error {
	if op.State == "running" || op.State == "inspecting" || op.State == "receiving" || op.State == "interrupted" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.DB.DropScratch(ctx, op.ID); err != nil {
			return err
		}
		if op.State != "interrupted" {
			op.State = "interrupted"
			op.Stage = "Interrumpida por el reinicio del servicio"
			op.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			if err := s.writeOperation(op); err != nil {
				return err
			}
		}
		if op.Kind != "restore" {
			_ = os.Remove(filepath.Join(s.directory, op.ID+".aidexbak"))
		}
	}
	if op.Kind == "restore" && (op.State == "complete" || op.State == "failed" || op.State == "cancelled" || op.State == "interrupted") {
		if err := s.cleanRestoreFiles(op); err != nil {
			slog.Warn("restore temporary requires review", "operation_id", op.ID, "error", err)
		}
	}
	return nil
}
