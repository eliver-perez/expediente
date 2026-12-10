package backups

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"gestor-documental/internal/audit"
	"gestor-documental/internal/domain"
)

func eventMetadata(request ...domain.RequestMetadata) domain.RequestMetadata {
	if len(request) > 0 && request[0].RequestID != "" {
		return request[0]
	}
	return domain.RequestMetadata{RequestID: domain.NewID(), ObservedIP: "local"}
}

func operationDetails(op Operation) map[string]any {
	return map[string]any{"operation_id": op.ID, "kind": op.Kind}
}

func (s *Service) audit(ctx context.Context, actor, kind string, details map[string]any, request ...domain.RequestMetadata) error {
	metadata := eventMetadata(request...)
	if metadata.UserAgent != "" {
		details["user_agent"] = metadata.UserAgent
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		return audit.Append(ctx, tx, time.Now(), audit.Event{Type: kind, ActorUserID: actor, SystemActor: actor == "", Metadata: metadata, Details: details})
	})
}
func (s *Service) RecordEvent(ctx context.Context, actor, kind string, details map[string]any, metadata domain.RequestMetadata) error {
	return s.audit(ctx, actor, kind, details, metadata)
}
func (s *Service) logAuditFailure(id string, err error) {
	if err != nil {
		slog.Error("backup audit unavailable", "operation_id", id, "error", err)
	}
}
func (s *Service) operationFailed(op Operation, err error, event string) {
	op.State = "failed"
	op.Stage = "Operación detenida"
	if errors.Is(err, context.Canceled) {
		op.State = "cancelled"
		op.Stage = "Cancelada"
	}
	op.Error = err.Error()
	op.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s.logAuditFailure(op.ID, s.audit(ctx, op.Actor, event, map[string]any{"operation_id": op.ID, "kind": op.Kind, "state": op.State}, op.Metadata))
	if err = s.writeOperation(op); err != nil {
		slog.Error("backup status unavailable", "operation_id", op.ID, "error", err)
	}
}
