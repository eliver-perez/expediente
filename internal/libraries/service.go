// Package libraries owns linked libraries and their authorization boundaries.
package libraries

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"gestor-documental/internal/audit"
	"gestor-documental/internal/domain"
	"gestor-documental/internal/extraction"
	"gestor-documental/internal/identity"
	"gestor-documental/internal/licensing"
	"gestor-documental/internal/storage"
)

type Service struct {
	Identity                     *identity.Service
	Database                     *storage.Database
	uploadSlots                  chan struct{}
	materializationFault         func(string) error
	processingMutex              sync.Mutex
	processingCached             ProcessingConfiguration
	processingCachedAt           time.Time
	dashboardVisibility          atomic.Uint64
	dashboardMutex               sync.Mutex
	dashboardCached              Dashboard
	dashboardCachedVisibility    uint64
	dashboardCachedAt            time.Time
	dashboardRefreshAt           time.Time
	dashboardValid               bool
	dashboardRefreshing          bool
	dashboardLibrariesMutex      sync.Mutex
	dashboardLibrariesCached     Page[DashboardLibrary]
	dashboardLibraryVisibility   uint64
	dashboardLibrariesCachedAt   time.Time
	dashboardLibrariesRefreshAt  time.Time
	dashboardLibrariesValid      bool
	dashboardLibrariesRefreshing bool
	resources                    extraction.Resources
	previewConvert               func(context.Context, string, string, string, string) error
}

func New(identityService *identity.Service) *Service {
	return &Service{Identity: identityService, Database: identityService.Database, uploadSlots: make(chan struct{}, 2), resources: extraction.DetectResources()}
}
func invalid(message string) error { return domain.Failure("INVALID_REQUEST", message, 422) }
func notFound() error              { return domain.Failure("NOT_FOUND", "No se encontró el recurso.", 404) }
func now() string                  { return domain.Timestamp(time.Now()) }
func (service *Service) require(ctx context.Context, query storage.Querier, principal domain.Principal, libraryID, permission string) error {
	var permitted int
	err := query.QueryRowContext(ctx, "SELECT count(*) FROM library_role_assignments a JOIN role_permissions p USING(role_id) JOIN libraries l ON l.id=a.library_id WHERE a.user_id=? AND a.library_id=? AND p.permission_key=? AND l.disabled_at IS NULL", principal.User.ID, libraryID, permission).Scan(&permitted)
	if err != nil {
		return err
	}
	if permitted == 0 {
		return notFound()
	}
	return nil
}
func (service *Service) Read(ctx context.Context, principal domain.Principal, libraryID, permission string) error {
	current, err := service.Identity.LoadPrincipal(ctx, service.Database.ControlReader, principal.TokenDigest)
	if err != nil {
		return err
	}
	if err = service.Identity.License.Check(ctx, licensing.ReadDocuments); err != nil {
		return err
	}
	return service.require(ctx, service.Database.ControlReader, current, libraryID, permission)
}
func (service *Service) write(ctx context.Context, principal domain.Principal, libraryID, permission string, operation func(*sql.Tx, domain.Principal) error) error {
	return service.Identity.AuthorizedWrite(ctx, principal, "", func(transaction *sql.Tx, current domain.Principal) error {
		if err := service.Identity.License.Check(ctx, licensing.WriteDocuments); err != nil {
			return err
		}
		if libraryID != "" {
			if err := activeLibrary(ctx, transaction, libraryID); err != nil {
				return err
			}
			_, mode, err := settingsFor(ctx, transaction, libraryID)
			if err != nil {
				return err
			}
			if err = service.Identity.License.CheckFeatures(ctx, modeCapabilities(mode)...); err != nil {
				return err
			}
			if err := service.require(ctx, transaction, current, libraryID, permission); err != nil {
				return err
			}
		}
		return operation(transaction, current)
	})
}
func record(ctx context.Context, transaction *sql.Tx, principal domain.Principal, metadata domain.RequestMetadata, kind, libraryID, documentID string, details map[string]any) error {
	return audit.Append(ctx, transaction, time.Now(), audit.Event{Type: kind, LibraryID: libraryID, DocumentID: documentID, ActorUserID: principal.User.ID, SystemActor: principal.User.ID == "", SessionID: principal.SessionID, Metadata: metadata, Details: details})
}

type Library struct {
	Archived     bool     `json:"archived"`
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Mode         string   `json:"mode"`
	Revision     int64    `json:"revision"`
	OCRLanguages string   `json:"ocr_languages"`
	Permissions  []string `json:"permissions"`
	Settings     Settings `json:"settings"`
}

func (service *Service) Libraries(ctx context.Context, principal domain.Principal) ([]Library, error) {
	if err := service.Identity.License.Check(ctx, licensing.ReadDocuments); err != nil {
		return nil, err
	}
	return service.ListLibraries(ctx, principal, false)
}
func (service *Service) ListLibraries(ctx context.Context, principal domain.Principal, archived bool) ([]Library, error) {
	if err := service.Identity.License.Check(ctx, licensing.ReadDocuments); err != nil {
		return nil, err
	}
	result := []Library{}
	rows, err := service.Database.Reader.QueryContext(ctx, "SELECT id,name,description,mode,revision,ocr_languages FROM libraries WHERE (disabled_at IS NOT NULL)=? AND (? OR EXISTS(SELECT 1 FROM library_role_assignments WHERE library_id=libraries.id AND user_id=?)) ORDER BY name,id", archived, principal.Can("permissions.manage_global"), principal.User.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var library Library
		if err = rows.Scan(&library.ID, &library.Name, &library.Description, &library.Mode, &library.Revision, &library.OCRLanguages); err != nil {
			rows.Close()
			return nil, err
		}
		library.Archived = archived
		result = append(result, library)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for index := range result {
		permissions, err := service.permissions(ctx, service.Database.Reader, principal.User.ID, result[index].ID)
		if err != nil {
			return nil, err
		}
		result[index].Permissions = permissions
		var settings Settings
		var raw string
		err = service.Database.Reader.QueryRowContext(ctx, "SELECT settings_json FROM libraries WHERE id=?", result[index].ID).Scan(&raw)
		if err == nil {
			err = json.Unmarshal([]byte(raw), &settings)
		}
		if err != nil {
			return nil, err
		}
		result[index].Settings = settings
	}
	return result, nil
}
func (service *Service) permissions(ctx context.Context, query storage.Querier, userID, libraryID string) ([]string, error) {
	permissions := []string{}
	rows, err := query.QueryContext(ctx, "SELECT DISTINCT permission_key FROM role_permissions JOIN library_role_assignments USING(role_id) WHERE user_id=? AND library_id=? ORDER BY permission_key", userID, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var permission string
		if err = rows.Scan(&permission); err != nil {
			return nil, err
		}
		permissions = append(permissions, permission)
	}
	return permissions, rows.Err()
}
func (service *Service) Create(ctx context.Context, principal domain.Principal, name, mode, managerID, requestID string, metadata domain.RequestMetadata) (string, error) {
	return service.CreateWithDescription(ctx, principal, name, "", mode, managerID, requestID, metadata)
}
func validateDescription(value string) (string, error) {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > 500 || strings.ContainsAny(value, "<>") || strings.IndexFunc(value, func(r rune) bool { return r < 32 && r != '\n' && r != '\t' }) >= 0 {
		return "", invalid("La descripción debe tener hasta 500 caracteres y no contener etiquetas HTML ni caracteres de control.")
	}
	return value, nil
}
func (service *Service) CreateWithDescription(ctx context.Context, principal domain.Principal, name, description, mode, managerID, requestID string, metadata domain.RequestMetadata) (string, error) {
	name = strings.TrimSpace(name)
	var err error
	description, err = validateDescription(description)
	if err != nil {
		return "", err
	}
	if name == "" || utf8.RuneCountInString(name) > 160 || len(modeCapabilities(mode)) == 0 {
		return "", invalid("Escribe un nombre y selecciona una modalidad disponible.")
	}
	if len(requestID) < 16 || len(requestID) > 100 {
		return "", invalid("Se requiere una clave de idempotencia de 16 a 100 caracteres.")
	}
	identifier := domain.NewID()
	digest := domain.Digest(name + "\n" + description + "\n" + mode + "\n" + managerID)
	err = service.write(ctx, principal, "", "", func(transaction *sql.Tx, current domain.Principal) error {
		if !current.Can("libraries.create") || !current.Can("permissions.manage_global") {
			return domain.Failure("FORBIDDEN", "No tienes permiso para crear bibliotecas y asignar gestores.", 403)
		}
		var existingDigest, existingID string
		err := transaction.QueryRowContext(ctx, "SELECT request_digest,resource_id FROM idempotency_requests WHERE actor_user_id=? AND operation='library.create' AND idempotency_key=?", current.User.ID, requestID).Scan(&existingDigest, &existingID)
		if err == nil {
			if digest != existingDigest {
				return domain.Failure("IDEMPOTENCY_CONFLICT", "La clave ya se utilizó para otra solicitud.", 409)
			}
			identifier = existingID
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		var enabled int
		if managerID == "" {
			managerID = current.User.ID
		}
		if err = transaction.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE id=? AND disabled_at IS NULL", managerID).Scan(&enabled); err != nil {
			return err
		}
		if enabled == 0 {
			return invalid("Selecciona un usuario habilitado.")
		}
		if err = service.Identity.License.CheckFeatures(ctx, modeCapabilities(mode)...); err != nil {
			return err
		}
		licensed, err := service.Identity.License.Status(ctx)
		if err != nil {
			return err
		}
		initial := defaultSettings()
		if !licensed.Features["expedientes"] {
			initial.CasesEnabled = false
			initial.StructurePattern = "{categoria}"
		}
		if _, err = transaction.ExecContext(ctx, "INSERT INTO libraries(id,name,description,mode,settings_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?)", identifier, name, description, mode, encode(initial), now(), now()); err != nil {
			return err
		}
		if _, err = transaction.ExecContext(ctx, "INSERT INTO library_role_assignments(user_id,library_id,role_id) VALUES(?,?,'library_manager')", managerID, identifier); err != nil {
			return err
		}
		if managerID != current.User.ID {
			if _, err = transaction.ExecContext(ctx, "INSERT INTO library_role_assignments(user_id,library_id,role_id) VALUES(?,?,'library_manager')", current.User.ID, identifier); err != nil {
				return err
			}
		}
		if _, err = transaction.ExecContext(ctx, "INSERT INTO idempotency_requests VALUES(?,'library.create',?,?,?,'complete',?)", current.User.ID, requestID, digest, identifier, now()); err != nil {
			return err
		}
		rules, e := service.advancedConfiguration(ctx, transaction, identifier)
		if e != nil {
			return e
		}
		if _, err = transaction.ExecContext(ctx, "UPDATE libraries SET ocr_languages=? WHERE id=?", rules.Effective.OCRLanguages, identifier); err != nil {
			return err
		}
		if err = configurationSnapshot(ctx, transaction, identifier, current.User.ID); err != nil {
			return err
		}
		return record(ctx, transaction, current, metadata, "library.created", identifier, "", map[string]any{"name": name, "manager_user_id": managerID, "creator_manager_user_id": current.User.ID})
	})
	return identifier, err
}
func (service *Service) Update(ctx context.Context, principal domain.Principal, libraryID, name, languages string, revision int64, metadata domain.RequestMetadata) error {
	return service.UpdateConfiguration(ctx, principal, libraryID, name, languages, "", nil, revision, metadata)
}
func (service *Service) UpdateConfiguration(ctx context.Context, principal domain.Principal, libraryID, name, languages, mode string, settings *Settings, revision int64, metadata domain.RequestMetadata) error {
	return service.UpdateConfigurationWithDescription(ctx, principal, libraryID, name, nil, languages, mode, settings, revision, metadata)
}
func (service *Service) UpdateConfigurationWithDescription(ctx context.Context, principal domain.Principal, libraryID, name string, description *string, languages, mode string, settings *Settings, revision int64, metadata domain.RequestMetadata) error {
	name = strings.TrimSpace(name)
	if description != nil {
		clean, err := validateDescription(*description)
		if err != nil {
			return err
		}
		description = &clean
	}
	if name == "" || utf8.RuneCountInString(name) > 160 || (languages != "spa" && languages != "eng" && languages != "spa+eng") {
		return invalid("Nombre o idioma OCR inválido.")
	}
	return service.write(ctx, principal, libraryID, "libraries.configure", func(transaction *sql.Tx, current domain.Principal) error {
		previousSettings, _, err := settingsFor(ctx, transaction, libraryID)
		if err != nil {
			return err
		}
		if err := service.updateSettings(ctx, transaction, libraryID, mode, settings); err != nil {
			return err
		}
		var previousLanguages string
		if err := transaction.QueryRowContext(ctx, "SELECT ocr_languages FROM libraries WHERE id=?", libraryID).Scan(&previousLanguages); err != nil {
			return err
		}
		result, err := transaction.ExecContext(ctx, "UPDATE libraries SET name=?,description=coalesce(?,description),ocr_languages=?,revision=revision+1,current_configuration_revision=current_configuration_revision+1,updated_at=? WHERE id=? AND revision=?", name, description, languages, now(), libraryID, revision)
		if err != nil {
			return err
		}
		count, _ := result.RowsAffected()
		if count != 1 {
			return domain.Failure("VERSION_CONFLICT", "La biblioteca cambió. Recarga la página.", 412)
		}
		if previousLanguages != languages {
			if _, err = transaction.ExecContext(ctx, `INSERT INTO advanced_settings VALUES(?,json_build_object('ocr_languages',(?)::text),1,?) ON CONFLICT(scope) DO UPDATE SET configuration_json=jsonb_set((configuration_json)::jsonb,'{ocr_languages}',to_jsonb(?::text))::text,revision=advanced_settings.revision+1,updated_at=excluded.updated_at`, "library:"+libraryID, languages, now(), languages); err != nil {
				return err
			}

			rows, err := transaction.QueryContext(ctx, "SELECT f.id,f.current_content_version_id FROM physical_files f JOIN documents d ON d.physical_file_id=f.id WHERE f.library_id=? AND f.current_content_version_id IS NOT NULL AND d.deleted_at IS NULL", libraryID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var fileID, versionID string
				if err = rows.Scan(&fileID, &versionID); err != nil {
					rows.Close()
					return err
				}
				jobID := domain.NewID()
				if _, err = transaction.ExecContext(ctx, "INSERT INTO jobs(id,library_id,physical_file_id,job_type,target_version,idempotency_key,payload_json,status,available_at,created_at) VALUES(?,?,?,'extract',?,?,'{}','queued',?,?)", jobID, libraryID, fileID, versionID, jobID, now(), now()); err != nil {
					rows.Close()
					return err
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			if _, err = transaction.ExecContext(ctx, "UPDATE physical_files SET extraction_freshness='stale' WHERE library_id=? AND indexed_extraction_id IS NOT NULL", libraryID); err != nil {
				return err
			}
		}
		if err = configurationSnapshot(ctx, transaction, libraryID, current.User.ID); err != nil {
			return err
		}
		if settings != nil && previousSettings.ManagedRootID != settings.ManagedRootID {
			if err = record(ctx, transaction, current, metadata, "storage.destination_changed", libraryID, "", map[string]any{"previous_root_id": previousSettings.ManagedRootID, "new_root_id": settings.ManagedRootID}); err != nil {
				return err
			}
		}
		return record(ctx, transaction, current, metadata, "library.updated", libraryID, "", map[string]any{"name": name, "ocr_languages": languages})
	})
}
func (service *Service) SetMember(ctx context.Context, principal domain.Principal, libraryID, userID string, roles []string, metadata domain.RequestMetadata) error {
	unique := map[string]bool{}
	for _, role := range roles {
		if (role != "library_reader" && role != "library_manager" && role != "library_auditor" && role != "library_contributor" && role != "library_reviewer") || unique[role] {
			return invalid("Perfil de biblioteca inválido o repetido.")
		}
		unique[role] = true
	}
	return service.Identity.AuthorizedWrite(ctx, principal, "", func(transaction *sql.Tx, current domain.Principal) error {
		if err := activeLibrary(ctx, transaction, libraryID); err != nil {
			return err
		}
		// Security administrators may restore access, but never inherit document permissions.
		if !current.Can("permissions.manage_global") {
			if err := service.require(ctx, transaction, current, libraryID, "permissions.manage_library"); err != nil {
				return err
			}
		}
		var existing int
		if err := transaction.QueryRowContext(ctx, "SELECT count(*) FROM libraries WHERE id=?", libraryID).Scan(&existing); err != nil {
			return err
		}
		if existing == 0 {
			return notFound()
		}
		if err := transaction.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE id=? AND disabled_at IS NULL", userID).Scan(&existing); err != nil {
			return err
		}
		if existing == 0 {
			return invalid("Usuario inexistente o deshabilitado.")
		}
		if !unique["library_manager"] {
			var remaining int
			if err := transaction.QueryRowContext(ctx, "SELECT count(*) FROM library_role_assignments a JOIN users u ON u.id=a.user_id WHERE library_id=? AND role_id='library_manager' AND user_id<>? AND u.disabled_at IS NULL", libraryID, userID).Scan(&remaining); err != nil {
				return err
			}
			if remaining == 0 {
				return invalid("Conserva al menos un gestor habilitado.")
			}
		}
		if _, err := transaction.ExecContext(ctx, "DELETE FROM library_role_assignments WHERE library_id=? AND user_id=?", libraryID, userID); err != nil {
			return err
		}
		for _, role := range roles {
			if _, err := transaction.ExecContext(ctx, "INSERT INTO library_role_assignments(user_id,library_id,role_id) VALUES(?,?,?)", userID, libraryID, role); err != nil {
				return err
			}
		}
		return record(ctx, transaction, current, metadata, "library.permissions_changed", libraryID, "", map[string]any{"user_id": userID, "role_ids": roles})
	})
}
func encode(value any) string { contents, _ := json.Marshal(value); return string(contents) }
