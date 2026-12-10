package backups

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"gestor-documental/internal/audit"
	"gestor-documental/internal/domain"
)

type downloadRecord struct {
	ID, Actor, Operation, Method, Outcome string
	Metadata                              domain.RequestMetadata
	Status                                int
	Bytes                                 int64
}

func (s *Service) BeginDownload(ctx context.Context, actor, operation, method string, metadata domain.RequestMetadata) (func(int, int64, string), error) {
	select {
	case s.networkDownloads <- struct{}{}:
	default:
		return nil, domain.Failure("BACKUP_BUSY", "Hay otras descargas en curso. Vuelve a intentar.", 429)
	}
	record := downloadRecord{ID: domain.NewID(), Actor: actor, Operation: operation, Method: method, Outcome: "interrupted", Metadata: metadata}
	path := s.downloadPath(record.ID)
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		for _, kind := range []string{"backup.download_authorized", "backup.download_started"} {
			if err := audit.Append(ctx, tx, time.Now(), audit.Event{Type: kind, ActorUserID: actor, Metadata: metadata, Details: map[string]any{"operation_id": operation, "method": method, "user_agent": metadata.UserAgent}}); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		err = s.writeRecord(path, record)
	}
	if err != nil {
		<-s.networkDownloads
		return nil, err
	}
	return func(status int, bytes int64, outcome string) {
		defer func() { <-s.networkDownloads }()
		record.Status, record.Bytes, record.Outcome = status, bytes, outcome
		s.logAuditFailure(operation, s.writeRecord(path, record))
		s.logAuditFailure(operation, s.completeDownload(record))
	}, nil
}

func (s *Service) downloadPath(id string) string {
	return filepath.Join(s.directory, ".download-"+id+".json")
}

func (s *Service) completeDownload(record downloadRecord) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var found bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM audit_events WHERE id=?)", record.ID).Scan(&found); err != nil || found {
			return err
		}
		details := map[string]any{"operation_id": record.Operation, "method": record.Method, "outcome": record.Outcome, "status": record.Status, "bytes": record.Bytes, "user_agent": record.Metadata.UserAgent}
		return audit.Append(ctx, tx, time.Now(), audit.Event{ID: record.ID, Type: "backup.download_finished", ActorUserID: record.Actor, Metadata: record.Metadata, Details: details})
	})
	if err != nil {
		return err
	}
	if err = os.Remove(s.downloadPath(record.ID)); os.IsNotExist(err) {
		return nil
	}
	return err
}

func (s *Service) replayDownload(name string) {
	data, err := os.ReadFile(filepath.Join(s.directory, name))
	if err != nil {
		return
	}
	var record downloadRecord
	if json.Unmarshal(data, &record) == nil && validID(record.ID) && filepath.Base(s.downloadPath(record.ID)) == name {
		s.logAuditFailure(record.Operation, s.completeDownload(record))
	}
}
