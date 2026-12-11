// Package licensing implements only the local V1.0 license client.
package licensing

import (
	"context"
	"database/sql"

	"gestor-documental/internal/domain"
)

type Operation string

const (
	SecurityAdministration Operation = "security_administration"
	ReadDocuments          Operation = "read_documents"
	WriteDocuments         Operation = "write_documents"
	VerifyIntegrity        Operation = "verify_integrity"
	BackupExport           Operation = "backup_export"
	RestoreDocuments       Operation = "restore_documents"
)

func DevelopmentEnabled() bool { return developmentEnabled }
func (client *Client) Check(ctx context.Context, operation Operation) error {
	if operation == SecurityAdministration || operation == BackupExport {
		return nil
	}
	status, err := client.Status(ctx)
	if err != nil {
		return err
	}
	return checkStatus(status, operation)
}

// CheckLocked keeps the signed revision stable through a transaction that
// commits deferred documentary work. Check again before commit for time expiry.
func (client *Client) CheckLocked(ctx context.Context, tx *sql.Tx, operation Operation) error {
	var singleton int
	if err := tx.QueryRowContext(ctx, "SELECT singleton FROM license_state WHERE singleton=1 FOR SHARE").Scan(&singleton); err != nil {
		return err
	}
	return client.Check(ctx, operation)
}

func (status Status) RestoreAllowed() bool {
	return status.State == "active" || status.State == "grace" || (status.State == "development" && DevelopmentEnabled())
}

func checkStatus(status Status, operation Operation) error {
	if operation == RestoreDocuments {
		if status.RestoreAllowed() {
			return nil
		}
		return domain.Failure("RESTORE_LICENSE_REQUIRED", "Se necesita una licencia válida y activa en esta instalación para restaurar.", 403)
	}
	if (operation == ReadDocuments || operation == VerifyIntegrity) && status.ReadAllowed {
		return nil
	}
	if operation == WriteDocuments && status.WriteAllowed {
		return nil
	}
	if status.State == "deactivated" {
		return domain.Failure("ACTIVATION_DEACTIVATED", "Esta instalación fue desactivada. Actívala nuevamente para acceder a sus documentos.", 403)
	}
	if status.State == "expired" || status.State == "revoked" && !status.ReadAllowed {
		return domain.Failure("LICENSE_EXPIRED", "Terminó el periodo de tolerancia. Renueva la licencia para volver a usar las funciones documentales.", 403)
	}
	if status.State == "revoked" {
		return domain.Failure("LICENSE_READ_ONLY", "La licencia permite consulta y descarga; las modificaciones están suspendidas.", 403)
	}
	return domain.Failure("LICENSE_RECOVERY_REQUIRED", "Se requiere activar o recuperar la licencia. La administración sigue disponible.", 403)
}
func (client *Client) CheckFeatures(ctx context.Context, features ...string) error {
	status, err := client.Status(ctx)
	if err != nil {
		return err
	}
	if err = checkStatus(status, WriteDocuments); err != nil {
		return err
	}
	for _, feature := range features {
		known := false
		for _, name := range FeatureNames {
			known = known || feature == name
		}
		if !known || !status.Features[feature] {
			return domain.Failure("LICENSE_FEATURE", "La licencia no habilita el módulo necesario para esta operación.", 403)
		}
	}
	return nil
}
