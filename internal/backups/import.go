package backups

import (
	"archive/zip"
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"gestor-documental/internal/audit"
	"gestor-documental/internal/domain"
	"gestor-documental/internal/licensing"
)

func stringValue(v any) string {
	if value, ok := v.(string); ok {
		return value
	}
	return ""
}
func intValue(v any) int64 {
	if n, ok := v.(json.Number); ok {
		x, _ := n.Int64()
		return x
	}
	return 0
}

// Decode bounded JSON-lines without trusting archive-provided column names.
func decodeTable(ctx context.Context, pkg *Package, name string, visit func(map[string]any) error) error {
	if !tableSet[name] {
		return fmt.Errorf("unlisted table")
	}
	entry := pkg.Files["tables/"+name+".jsonl"]
	if entry == nil {
		return fmt.Errorf("missing table")
	}
	file, err := entry.Open()
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(&contextReader{ctx, file})
	scanner.Buffer(make([]byte, 64*1024), maxTableLine)
	if !scanner.Scan() {
		return fmt.Errorf("missing table header")
	}
	var columns []string
	if err = json.Unmarshal(scanner.Bytes(), &columns); err != nil {
		return err
	}
	if len(columns) == 0 || len(columns) > 128 {
		return fmt.Errorf("invalid table header")
	}
	seen := map[string]bool{}
	for _, column := range columns {
		if column == "" || seen[column] {
			return fmt.Errorf("invalid table column")
		}
		seen[column] = true
	}
	var count int64
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			return fmt.Errorf("empty table row")
		}
		decoder := json.NewDecoder(strings.NewReader(string(line)))
		decoder.UseNumber()
		var values []any
		if err = decoder.Decode(&values); err != nil {
			return err
		}
		if len(values) != len(columns) {
			return fmt.Errorf("invalid table row")
		}
		row := make(map[string]any, len(columns))
		for i, column := range columns {
			row[column] = values[i]
		}
		if err = visit(row); err != nil {
			return err
		}
		count++
		if count > pkg.Manifest.Tables[name] {
			return fmt.Errorf("table row count mismatch: %s", name)
		}
	}
	if err = scanner.Err(); err != nil {
		return err
	}
	if count != pkg.Manifest.Tables[name] {
		return fmt.Errorf("table row count mismatch: %s", name)
	}
	return nil
}

func (s *Service) importLogical(ctx context.Context, op *Operation, pkg *Package, idx *restoreIndex, license *licensing.Client) error {
	// Restore under one transaction, deferring cyclic references until validation.
	tx, err := s.DB.Writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SET CONSTRAINTS ALL DEFERRED"); err != nil {
		return err
	}
	display, hash, err := restoreAuthority(ctx, tx, op.Actor, true)
	if err != nil {
		return err
	}
	if err = license.CheckLocked(ctx, tx, licensing.RestoreDocuments); err != nil {
		return err
	}
	// Local identities cannot authorize cleanup against the newly imported installation.
	if _, err = tx.ExecContext(ctx, "DELETE FROM file_publications WHERE entry_key='materialization' OR operation_id=?", op.ID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM private_file_effects WHERE kind <> 'preview'"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE private_file_effects SET cleanup=true WHERE kind='preview'"); err != nil {
		return err
	}
	// Delete only recoverable data and transient state. Never touch license_*.
	transient := []string{"sessions", "authentication_attempts", "authentication_throttles", "idempotency_requests", "file_scan_cache", "root_watch_recovery", "preview_cache", "diagnostic_events"}
	for _, table := range transient {
		if _, err = tx.ExecContext(ctx, "DELETE FROM \""+table+"\""); err != nil {
			return err
		}
	}
	for i := len(tables) - 1; i >= 0; i-- {
		table := tables[i]
		if table == "audit_events" {
			continue
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM \""+table+"\""); err != nil {
			return fmt.Errorf("clear %s: %w", table, err)
		}
	}
	dbPath, err := s.databaseDirectory(ctx)
	if err != nil {
		return err
	}
	checkSpace := func() error { return s.checkSpace(diskNeed{dbPath, 0}) }
	for _, table := range tables {
		if err = ctx.Err(); err != nil {
			return err
		}
		columns, err := tableColumns(ctx, tx, table)
		if err != nil {
			return err
		}
		entry := pkg.Files["tables/"+table+".jsonl"]
		if entry == nil {
			return fmt.Errorf("missing required table")
		}
		if err = importTable(ctx, tx, pkg, entry, table, columns, idx, checkSpace); err != nil {
			return fmt.Errorf("restore %s: %w", table, err)
		}
	}
	// Preserve a working local administrator even if the source came from another
	// machine or was captured before this administrator changed credentials.
	newID := domain.NewID()
	newUser := "restore_" + strings.ToLower(strings.ReplaceAll(op.ID[:12], "-", ""))
	_, err = tx.ExecContext(ctx, `INSERT INTO users(id,username,username_key,display_name,password_hash,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`, newID, newUser, newUser, display+" (recuperación)", hash, domain.Timestamp(time.Now()), domain.Timestamp(time.Now()))
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO role_permissions(role_id,permission_key) VALUES ('installation_admin','backup.manage'),('installation_admin','restore.manage') ON CONFLICT DO NOTHING"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO global_role_assignments(user_id,role_id) VALUES(?,'installation_admin')", newID); err != nil {
		return err
	}
	if err = postImport(ctx, tx, op, idx, pkg.Manifest.Kind, newID); err != nil {
		return err
	}
	// Explicit IDs from an archive do not advance PostgreSQL identity sequences.
	// Advance both generators before workers can publish new extraction pages.
	for _, table := range []string{"extraction_pages", "indexed_pages"} {
		if _, err = tx.ExecContext(ctx, "SELECT setval(pg_get_serial_sequence(?, 'id'),coalesce(max(id),1),max(id) IS NOT NULL) FROM "+table, table); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); err != nil {
		return err
	}
	if err = audit.Append(ctx, tx, time.Now(), audit.Event{Type: "backup.restore_committed", SystemActor: true, Metadata: eventMetadata(op.Metadata), Details: map[string]any{"operation_id": op.ID, "kind": pkg.Manifest.Kind, "requested_by": op.Actor, "recovery_user": newUser, "user_agent": op.Metadata.UserAgent}}); err != nil {
		return err
	}
	if err = license.Check(ctx, licensing.RestoreDocuments); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	op.RecoveryUser = newUser
	return nil
}

func importTable(ctx context.Context, tx *sql.Tx, pkg *Package, entry *zip.File, table string, columns []string, idx *restoreIndex, spaceCheck func() error) error {
	// Validate against the destination schema, not the archive's self-description.
	file, err := entry.Open()
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), maxTableLine)
	if !scanner.Scan() {
		return fmt.Errorf("table header missing")
	}
	var header []string
	if err = json.Unmarshal(scanner.Bytes(), &header); err != nil {
		return err
	}
	if len(header) != len(columns) {
		return fmt.Errorf("column count mismatch")
	}
	for i := range header {
		if header[i] != columns[i] {
			return fmt.Errorf("column mismatch")
		}
	}
	placeholders := make([]string, len(header))
	quoted := make([]string, len(header))
	for i, name := range header {
		placeholders[i] = "?"
		quoted[i] = "\"" + name + "\""
	}
	suffix := ""
	if table == "audit_events" {
		suffix = " ON CONFLICT(id) DO NOTHING"
	}
	const batchRows = 128
	const batchBytes = 4 << 20
	rowSQL := "(" + strings.Join(placeholders, ",") + ")"
	prefix := "INSERT INTO \"" + table + "\"(" + strings.Join(quoted, ",") + ") VALUES "
	params := make([]any, 0, batchRows*len(header))
	flush := func() error {
		if len(params) == 0 {
			return nil
		}
		values := strings.Repeat(rowSQL+",", len(params)/len(header))
		_, err := tx.ExecContext(ctx, prefix+strings.TrimSuffix(values, ",")+suffix, params...)
		params = params[:0]
		return err
	}
	var buffered int
	var count int64
	var bytesSinceSpaceCheck int
	for scanner.Scan() {
		bytesSinceSpaceCheck += len(scanner.Bytes())
		if spaceCheck != nil && (count%1024 == 0 || bytesSinceSpaceCheck >= 16<<20) {
			if err = spaceCheck(); err != nil {
				return err
			}
			bytesSinceSpaceCheck = 0
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		decoder := json.NewDecoder(strings.NewReader(scanner.Text()))
		decoder.UseNumber()
		var values []any
		if err = decoder.Decode(&values); err != nil {
			return err
		}
		if len(values) != len(header) {
			return fmt.Errorf("invalid row")
		}
		row := map[string]any{}
		for i, name := range header {
			row[name] = values[i]
		}
		if table == "audit_events" && strings.HasPrefix(stringValue(row["event_type"]), "license.") {
			return fmt.Errorf("license evidence forbidden")
		}
		normalizeRow(table, row, idx, pkg.Manifest.Kind)
		for i, name := range header {
			value := row[name]
			if number, ok := value.(json.Number); ok {
				if integer, e := number.Int64(); e == nil {
					value = integer
				} else if floating, e := number.Float64(); e == nil {
					value = floating
				} else {
					return e
				}
			}
			values[i] = value
		}
		params = append(params, values...)
		buffered += len(scanner.Bytes())
		if len(params) >= batchRows*len(header) || buffered >= batchBytes {
			if err = flush(); err != nil {
				return err
			}
			buffered = 0
		}
		count++
		if count > pkg.Manifest.Tables[table] {
			return fmt.Errorf("table count mismatch")
		}
	}
	if err = scanner.Err(); err != nil {
		return err
	}
	if err = flush(); err != nil {
		return err
	}
	if count != pkg.Manifest.Tables[table] {
		return fmt.Errorf("table count mismatch")
	}
	return nil
}

func normalizeRow(table string, row map[string]any, idx *restoreIndex, kind string) {
	switch table {
	case "preview_settings":
		// Ignore executable selections in legacy packages.
		row["converter_path"] = ""
	case "storage_roots":
		root := idx.roots[stringValue(row["id"])]
		if root == nil {
			return
		}
		row["directory_identity"] = ""
		row["volume_identity"] = nil
		row["last_verified_at"] = nil
		row["last_scan_at"] = nil
		row["last_error_code"] = "RESTORE_REVERIFY"
		if root.Verified {
			row["canonical_path"] = root.NewPath
			row["comparison_key"] = comparison(root.NewPath, root.Sensitive)
			row["directory_identity"] = root.Identity
			row["case_sensitive"] = boolInt(root.Sensitive)
			if root.NewPath != root.OldPath {
				row["configuration_revision"] = root.Revision + 1
			}
			if root.Status == "active" || root.Status == "inaccessible" {
				row["status"] = "active"
				row["last_error_code"] = nil
				if stringValue(row["watch_mode"]) == "paused" {
					row["watch_mode"] = "polling"
				}
			}
		}
		if !root.Verified && (root.Status == "active" || root.Status == "inaccessible") {
			row["status"] = "inaccessible"
			row["watch_mode"] = "paused"
		}
	case "physical_files":
		file := idx.files[stringValue(row["id"])]
		if file != nil && file.Confirmed {
			row["availability"] = "available"
			row["os_identity_key"] = file.Identity
			row["integrity_status"] = "verified"
		} else {
			row["availability"] = "missing"
			row["os_identity_key"] = nil
			row["integrity_status"] = "unknown"
		}
	case "physical_file_locations":
		file := idx.files[stringValue(row["physical_file_id"])]
		if kind == "full" && file != nil && file.NewPath != "" {
			if stringValue(row["id"]) != file.PrimaryLocation {
				if row["retired_at"] == nil {
					row["retired_at"] = domain.Timestamp(time.Now())
				}
				return
			}
			if stringValue(row["root_id"]) != file.Root {
				return
			}
			row["canonical_path"] = file.NewPath
			row["comparison_key"] = comparison(file.NewPath, idx.roots[file.Root].Sensitive)
			row["relative_path"] = file.Relative
			row["root_configuration_revision"] = idx.roots[file.Root].Revision + 1
			return
		}
		root := idx.roots[stringValue(row["root_id"])]
		if root != nil && root.Verified && root.NewPath != root.OldPath {
			relative := filepath.FromSlash(stringValue(row["relative_path"]))
			row["canonical_path"] = filepath.Join(root.NewPath, relative)
			row["comparison_key"] = comparison(stringValue(row["canonical_path"]), root.Sensitive)
			row["root_configuration_revision"] = root.Revision + 1
		}
	case "upload_items":
		upload := idx.uploads[stringValue(row["id"])]
		if upload == nil {
			return
		}
		if kind == "full" && upload.NewLocator != "" {
			row["private_temporary_locator"] = upload.NewLocator
		} else {
			row["status"] = "failed"
			row["error_code"] = "RESTORE_FILE_MISSING"
		}
	case "jobs":
		if status := stringValue(row["status"]); status == "queued" || status == "running" || status == "retry_wait" {
			row["status"] = "cancelled"
			row["lease_owner"] = nil
			row["lease_expires_at"] = nil
			row["last_error_code"] = "RESTORE_REVIEW"
		}
	case "root_scans":
		if stringValue(row["status"]) == "running" {
			row["status"] = "failed"
			row["completed_at"] = domain.Timestamp(time.Now())
			row["can_confirm_absence"] = int64(0)
		}
	case "root_operations":
		if status := stringValue(row["state"]); status == "running" || status == "confirmed" || status == "planned" {
			row["state"] = "failed"
		}
	case "materializations":
		if stringValue(row["state"]) == "planned" {
			row["state"] = "failed"
			row["error_code"] = "RESTORE_REVIEW"
		}
	case "entity_deletions":
		if stringValue(row["execution_status"]) != "completed" {
			row["execution_status"] = "failed"
			row["execution_error"] = "RESTORE_REPLAN_REQUIRED"
		}
		if stringValue(row["state"]) == "cleanup_pending" {
			row["state"] = "complete"
		}
	case "deletion_cleanup":
		row["status"] = "attention"
		row["error_code"] = "CLEANUP_RESTORE_REVIEW"
		row["container_path"] = ""
		row["container_identity"] = ""
		row["file_identity"] = ""
		row["sha256"] = ""
		row["quarantine"] = ""
	}
}
func boolInt(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
func comparison(path string, sensitive bool) string {
	if sensitive {
		return path
	}
	return strings.ToLower(path)
}

func postImport(ctx context.Context, tx *sql.Tx, op *Operation, idx *restoreIndex, kind, actor string) error {
	for _, root := range idx.roots {
		if !root.Verified || root.NewPath == root.OldPath {
			continue
		}
		var configJSON string
		err := tx.QueryRowContext(ctx, "SELECT configuration_json FROM storage_root_configuration_versions WHERE root_id=? ORDER BY revision DESC LIMIT 1", root.ID).Scan(&configJSON)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO storage_root_configuration_versions(root_id,revision,canonical_path,comparison_key,configuration_json,created_at,created_by) VALUES(?,?,?,?,?,?,?)", root.ID, root.Revision+1, root.NewPath, comparison(root.NewPath, root.Sensitive), configJSON, domain.Timestamp(time.Now()), actor); err != nil {
			return err
		}
	}
	if kind == "full" {
		for _, file := range idx.files {
			if file.NewPath == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, "UPDATE physical_files SET availability='available',os_identity_key=?,integrity_status='verified' WHERE id=?", file.Identity, file.ID); err != nil {
				return err
			}
		}
		for _, upload := range idx.uploads {
			if upload.NewLocator == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, "UPDATE physical_files SET os_identity_key=?,availability='staged' WHERE id=(SELECT physical_file_id FROM documents WHERE id=(SELECT document_id FROM upload_items WHERE id=?)) AND primary_location_id IS NULL", upload.Identity, upload.ID); err != nil {
				return err
			}
		}
	}
	// No old leases or source OS identities are allowed to execute automatically.
	if _, err := tx.ExecContext(ctx, "UPDATE job_attempts SET finished_at=?,error_code='RESTORE_REVIEW' WHERE finished_at IS NULL", domain.Timestamp(time.Now())); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE root_plans SET expires_at=? WHERE committed_root_id IS NULL", domain.Timestamp(time.Unix(0, 0))); err != nil {
		return err
	}
	return nil
}
