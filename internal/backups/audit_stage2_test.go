//go:build development

package backups

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gestor-documental/internal/domain"
	"gestor-documental/internal/libraries"
	"gestor-documental/internal/storage"
)

func mustBackup(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func generateFixture(t *testing.T, s *testInstallation, kind, password string, wait time.Duration) (Operation, string) {
	t.Helper()
	op, err := s.svc.Start(kind, password, s.admin)
	mustBackup(t, err)
	op = awaitBackup(t, s.svc, op.ID, "complete", wait)
	path, err := s.svc.Path(op.ID)
	mustBackup(t, err)
	return op, path
}

func awaitBackup(t *testing.T, s *Service, id, state string, wait time.Duration) Operation {
	t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		op, err := s.Get(id)
		mustBackup(t, err)
		if op.State == state {
			return op
		}
		if op.State == "failed" || op.State == "attention" || op.State == "cancelled" {
			t.Fatalf("wanted %s, got %+v", state, op)
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("operation %s did not reach %s", id, state)
	return Operation{}
}

func inspectFixture(t *testing.T, d *testInstallation, path, password string) Operation {
	t.Helper()
	f, err := os.Open(path)
	mustBackup(t, err)
	defer f.Close()
	op, err := d.svc.Inspect(context.Background(), f, password, d.admin)
	mustBackup(t, err)
	return op
}

func TestAID02RestoreAuthorityRevalidated(t *testing.T) {
	ctx := context.Background()
	source := installation(t, "auth-source")
	original, _ := syntheticDocument(t, source)
	id, err := libraries.InspectRestoreFile(original)
	mustBackup(t, err)
	_, path := generateFixture(t, source, "full", "", time.Minute)
	for _, tc := range []struct{ name, query string }{
		{"disabled", "UPDATE users SET disabled_at='2026-01-01' WHERE id=?"},
		{"role_removed", "DELETE FROM global_role_assignments WHERE user_id=?"},
		{"permission_removed", "DELETE FROM role_permissions WHERE permission_key='restore.manage' AND EXISTS(SELECT 1 FROM users WHERE id=?)"},
		{"active", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := installation(t, "auth-target")
			op := inspectFixture(t, d, path, "")
			base := filepath.Join(d.home, "recovered")
			mustBackup(t, os.Mkdir(base, 0700))
			_, err := d.svc.ScheduleRestore(ctx, op.ID, base, d.admin, d.identity.License)
			mustBackup(t, err)
			if tc.query != "" {
				_, err = d.db.Writer.Exec(tc.query, d.admin)
				mustBackup(t, err)
				pkg, err := d.svc.stagedPackage(ctx, op)
				mustBackup(t, err)
				if err = d.svc.importLogical(ctx, &op, pkg, &restoreIndex{}, d.identity.License); err == nil || !strings.Contains(err.Error(), "RESTORE_ADMIN_REQUIRED") {
					t.Fatalf("transaction accepted revoked authority: %v", err)
				}
				pkg.Close()
			}
			mustBackup(t, d.svc.ApplyPending(ctx, d.identity.License))
			result, err := d.svc.Get(op.ID)
			mustBackup(t, err)
			if tc.query == "" {
				if result.State != "complete" || result.RecoveryUser == "" {
					t.Fatal(result)
				}
			} else {
				if result.State != "attention" || result.RecoveryUser != "" {
					t.Fatal(result)
				}
				entries, err := os.ReadDir(base)
				mustBackup(t, err)
				if len(entries) != 0 {
					t.Fatal("revoked restore published files")
				}
				var users int
				mustBackup(t, d.db.Reader.QueryRow("SELECT count(*) FROM users").Scan(&users))
				if users != 1 {
					t.Fatal("revoked restore changed users")
				}
			}
			final, err := libraries.InspectRestoreFile(original)
			mustBackup(t, err)
			if final != id {
				t.Fatal("original identity changed")
			}
		})
	}
}

func TestAID03LargeRootInventoryRemainsRestorable(t *testing.T) {
	ctx := context.Background()
	s := installation(t, "manifest-source")
	syntheticDocument(t, s)
	syntheticPrivateUpload(t, s)
	stamp := domain.Timestamp(time.Now())
	library := domain.NewID()
	_, err := s.db.Writer.Exec("INSERT INTO libraries(id,name,mode,created_at,updated_at) VALUES(?,'Linked inventories','linked',?,?)", library, stamp, stamp)
	mustBackup(t, err)
	prefix := "/synthetic-old-tree/" + strings.Repeat(strings.Repeat("region", 22)+"/", 8)
	_, err = s.db.Writer.Exec(`INSERT INTO storage_roots(id,library_id,storage_source,canonical_path,comparison_key,case_sensitive,status,watch_mode,reconcile_interval_seconds,created_at)
	 SELECT 'synthetic-root-'||n,?,'linked',?||n,?||n,1,'inaccessible','paused',3600,? FROM generate_series(1,4000) n`, library, prefix, prefix, stamp)
	mustBackup(t, err)
	_, archive := generateFixture(t, s, "full", "", time.Minute)
	pkg, err := inspectZip(archive)
	mustBackup(t, err)
	size := pkg.Files["manifest.json"].UncompressedSize64
	pkg.Close()
	if size <= 4<<20 {
		t.Fatalf("manifest too small: %d", size)
	}
	t.Logf("manifest=%d bytes with 4001 roots", size)
	d := installation(t, "manifest-target")
	op := inspectFixture(t, d, archive, "")
	base := filepath.Join(d.home, "dest")
	mustBackup(t, os.Mkdir(base, 0700))
	_, err = d.svc.ScheduleRestore(ctx, op.ID, base, d.admin, d.identity.License)
	mustBackup(t, err)
	mustBackup(t, d.svc.ApplyPending(ctx, d.identity.License))
	awaitBackup(t, d.svc, op.ID, "complete", time.Second)
	var roots, files int
	mustBackup(t, d.db.Reader.QueryRow("SELECT count(*) FROM storage_roots").Scan(&roots))
	mustBackup(t, d.db.Reader.QueryRow("SELECT count(*) FROM physical_files WHERE os_identity_key IS NOT NULL AND availability IN ('available','staged')").Scan(&files))
	if roots != 4001 || files != 2 {
		t.Fatal("incomplete restored inventory", roots, files)
	}
}

func TestAID03LargeManifestGenerationInspectionAndRestore(t *testing.T) {
	// This opt-in case does tens of thousands of real filesystem operations.
	if os.Getenv("AIDEX_TEST_LARGE_BACKUP") != "1" {
		t.Skip("set AIDEX_TEST_LARGE_BACKUP=1 to restore 32,000 synthetic documents")
	}
	const documents = 32_000
	ctx := context.Background()
	s := installation(t, "large-source")
	syntheticDocument(t, s)
	syntheticPrivateUpload(t, s)
	var library, batch, locator, hash string
	var bytes int64
	mustBackup(t, s.db.Reader.QueryRow("SELECT library_id,batch_id,private_temporary_locator,sha256,size_bytes FROM upload_items").Scan(&library, &batch, &locator, &hash, &bytes))
	// A small synthetic payload keeps disk traffic low while exercising real
	// per-document rows, ZIP entries, identities and restored files at scale.
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`CREATE TEMP TABLE large_fixture ON COMMIT DROP AS
		 SELECT concat('10000000-0000-4000-8000-',lpad(i::text,12,'0')) file_id,
		        concat('20000000-0000-4000-8000-',lpad(i::text,12,'0')) version_id,
		        concat('30000000-0000-4000-8000-',lpad(i::text,12,'0')) document_id,
		        concat('40000000-0000-4000-8000-',lpad(i::text,12,'0')) upload_id
		 FROM generate_series(1,?::int) i`, documents)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("SET CONSTRAINTS ALL DEFERRED"); err != nil {
			return err
		}
		stamp := domain.Timestamp(time.Now())
		for _, item := range []struct {
			q    string
			args []any
		}{
			{"INSERT INTO physical_files(id,library_id,storage_source,availability,integrity_status,current_content_version_id,created_at) SELECT file_id,?,'managed','staged','verified',version_id,? FROM large_fixture", []any{library, stamp}},
			{"INSERT INTO content_versions(id,physical_file_id,generation,size_bytes,os_modified_at,sha256,observed_change_key,observed_at,change_origin) SELECT version_id,file_id,1,?,?,?,version_id,?,'upload' FROM large_fixture", []any{bytes, stamp, hash, stamp}},
			{"INSERT INTO documents(id,library_id,physical_file_id,original_filename,filename_search_key,created_at) SELECT document_id,?,file_id,'Synthetic.docx','synthetic.docx',? FROM large_fixture", []any{library, stamp}},
			{"INSERT INTO upload_items(id,batch_id,library_id,client_file_id,original_filename,document_id,private_temporary_locator,status,size_bytes,sha256,created_at) SELECT upload_id,?, ?,upload_id,'Synthetic.docx',document_id,?,'retained',?,?,? FROM large_fixture", []any{batch, library, locator, bytes, hash, stamp}},
		} {
			if _, err = tx.Exec(item.q, item.args...); err != nil {
				return err
			}
		}
		return nil
	})
	mustBackup(t, err)
	op, archive := generateFixture(t, s, "full", "", 4*time.Minute)
	pkg, err := inspectZip(archive)
	mustBackup(t, err)
	size := pkg.Files["manifest.json"].UncompressedSize64
	count := len(pkg.Manifest.Entries)
	pkg.Close()
	if size <= 4<<20 || op.Manifest.PhysicalFiles != documents+2 {
		t.Fatalf("large inventory fixture: manifest=%d entries=%d physical=%d", size, count, op.Manifest.PhysicalFiles)
	}
	t.Logf("manifest=%d bytes; inventory=%d; physical=%d", size, count, op.Manifest.PhysicalFiles)
	d := installation(t, "large-target")
	inspected := inspectFixture(t, d, archive, "")
	base := filepath.Join(d.home, "dest")
	mustBackup(t, os.Mkdir(base, 0700))
	_, err = d.svc.ScheduleRestore(ctx, inspected.ID, base, d.admin, d.identity.License)
	mustBackup(t, err)
	mustBackup(t, d.svc.ApplyPending(ctx, d.identity.License))
	awaitBackup(t, d.svc, inspected.ID, "complete", time.Second)
	var restored int
	mustBackup(t, d.db.Reader.QueryRow(`SELECT count(*) FROM upload_items u JOIN documents d ON d.id=u.document_id
	 JOIN physical_files f ON f.id=d.physical_file_id JOIN content_versions v ON v.id=f.current_content_version_id
	 WHERE f.availability='staged' AND f.os_identity_key IS NOT NULL AND v.size_bytes=u.size_bytes AND v.sha256=u.sha256`).Scan(&restored))
	if restored != documents+1 {
		t.Fatalf("restored %d of %d private files", restored, documents+1)
	}
}

func badVersionArchive(t *testing.T, s *testInstallation, archive, change string) string {
	t.Helper()
	pkg, err := inspectZip(archive)
	mustBackup(t, err)
	defer pkg.Close()
	raw := filepath.Join(t.TempDir(), "raw.zip")
	target, err := os.Create(raw)
	mustBackup(t, err)
	w := zip.NewWriter(target)
	m := pkg.Manifest
	m.Entries = nil
	for _, entry := range pkg.Manifest.Entries {
		input, err := pkg.Files[entry.Name].Open()
		mustBackup(t, err)
		var reader io.Reader = input
		if entry.Name == "tables/content_versions.jsonl" {
			body, err := io.ReadAll(input)
			mustBackup(t, err)
			reader = strings.NewReader(changeVersion(t, s, string(body), change))
		}
		e, err := addZipEntry(w, entry.Name, reader)
		input.Close()
		mustBackup(t, err)
		m.Entries = append(m.Entries, e)
	}
	encoded, err := encodeManifest(m)
	mustBackup(t, err)
	_, err = addZipEntry(w, "manifest.json", encoded)
	mustBackup(t, err)
	mustBackup(t, w.Close())
	mustBackup(t, target.Close())
	final := filepath.Join(t.TempDir(), "altered.aidexbak")
	mustBackup(t, seal(context.Background(), raw, final, ""))
	return final
}

func changeVersion(t *testing.T, s *testInstallation, table, change string) string {
	t.Helper()
	var hash string
	if change == "private" {
		mustBackup(t, s.db.Reader.QueryRow("SELECT sha256 FROM upload_items").Scan(&hash))
	} else {
		mustBackup(t, s.db.Reader.QueryRow("SELECT v.sha256 FROM content_versions v JOIN physical_files f ON f.current_content_version_id=v.id WHERE f.availability='available'").Scan(&hash))
	}
	if !strings.Contains(table, hash) {
		t.Fatal("test digest absent from table")
	}
	if change == "private" {
		return strings.ReplaceAll(table, hash, strings.Repeat("a", 64))
	}
	lines := strings.Split(table, "\n")
	var columns []string
	mustBackup(t, json.Unmarshal([]byte(lines[0]), &columns))
	for i, line := range lines[1:] {
		if !strings.Contains(line, hash) {
			continue
		}
		var values []json.RawMessage
		mustBackup(t, json.Unmarshal([]byte(line), &values))
		for j, col := range columns {
			if col == "size_bytes" {
				values[j] = json.RawMessage("1")
			}
		}
		encoded, err := json.Marshal(values)
		mustBackup(t, err)
		lines[i+1] = string(encoded)
	}
	return strings.Join(lines, "\n")
}

func TestAID04RestorationBindsDocumentAndUploadVersions(t *testing.T) {
	ctx := context.Background()
	s := installation(t, "version-source")
	syntheticDocument(t, s)
	syntheticPrivateUpload(t, s)
	_, archive := generateFixture(t, s, "full", "", time.Minute)
	d := installation(t, "version-target")
	for _, which := range []string{"managed", "private"} {
		t.Run(which, func(t *testing.T) {
			path := badVersionArchive(t, s, archive, which)
			pkg, err := inspectZip(path)
			mustBackup(t, err)
			pkg.Close()
			f, err := os.Open(path)
			mustBackup(t, err)
			defer f.Close()
			if _, err = d.svc.Inspect(ctx, f, "", d.admin); err == nil || !strings.Contains(err.Error(), "current version") {
				t.Fatalf("internally consistent ZIP accepted: %v", err)
			}
		})
	}
	op := inspectFixture(t, d, archive, "")
	if op.Manifest.PhysicalFiles != 2 {
		t.Fatal(op)
	}
}

func TestAID12RestorePreflightRejectsOverlapAndAliases(t *testing.T) {
	ctx := context.Background()
	d := installation(t, "root-target")
	parent := filepath.Join(d.home, "documentos")
	child := filepath.Join(parent, "hijo")
	separate := filepath.Join(d.home, "otro")
	mustBackup(t, os.MkdirAll(child, 0700))
	mustBackup(t, os.Mkdir(separate, 0700))
	for _, tc := range []struct {
		name, path string
		accepted   bool
	}{
		{"disjoint", separate, true}, {"nested", child, false}, {"alias", filepath.Join(parent, "."), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := domain.Timestamp(time.Now())
			id1, id2 := domain.NewID(), domain.NewID()
			roots := []RootSummary{{ID: id1, LibraryID: domain.NewID(), Source: "linked", Path: parent, Status: "active"}, {ID: id2, LibraryID: domain.NewID(), Source: "linked", Path: "/old-unavailable", Status: "active"}}
			op := Operation{ID: domain.NewID(), Kind: "restore", State: "inspected", Actor: d.admin, CreatedAt: now, UpdatedAt: now, Manifest: &Manifest{Kind: "basic", Roots: roots}}
			mustBackup(t, d.svc.writeOperation(op))
			_, err := d.svc.ScheduleRestoreWithMappings(ctx, op.ID, "", map[string]string{id2: tc.path}, d.admin, d.identity.License)
			if (err == nil) != tc.accepted {
				t.Fatalf("wrong root isolation: %v", err)
			}
			after, err := d.svc.Get(op.ID)
			mustBackup(t, err)
			if !tc.accepted && after.State != "inspected" {
				t.Fatal("invalid mapping changed operation")
			}
			after.State = "cancelled"
			mustBackup(t, d.svc.writeOperation(after))
		})
	}
}

func TestAID17RestartsCleanOnlyIdentifiedInspectionFiles(t *testing.T) {
	ctx := context.Background()
	d := installation(t, "temp")
	now := domain.Timestamp(time.Now())
	ops := map[string]Operation{}
	for _, state := range []string{"receiving", "inspecting", "inspected", "applying", "substituted"} {
		op := Operation{ID: domain.NewID(), Kind: "restore", State: state, CreatedAt: now, Actor: d.admin}
		if state == "substituted" {
			op.State = "inspecting"
		}
		mustBackup(t, d.svc.writeOperation(op))
		for _, suffix := range []string{".incoming", ".plain"} {
			f, err := d.svc.createRestoreFile(&op, suffix)
			mustBackup(t, err)
			_, err = f.WriteString("sensitive synthetic data")
			mustBackup(t, err)
			mustBackup(t, f.Close())
		}
		ops[state] = op
	}
	scratch, _, err := d.db.Scratch(ctx, ops["inspecting"].ID)
	mustBackup(t, err)
	var scratchName string
	mustBackup(t, scratch.Reader.QueryRow("SELECT current_schema()").Scan(&scratchName))
	mustBackup(t, scratch.Close())
	op := ops["substituted"]
	substituted := filepath.Join(d.svc.directory, op.ID+".plain")
	mustBackup(t, os.Rename(substituted, substituted+".saved"))
	mustBackup(t, os.WriteFile(substituted, []byte("foreign original"), 0600))
	unowned := filepath.Join(d.svc.directory, domain.NewID()+".plain")
	mustBackup(t, os.WriteFile(unowned, []byte("unowned"), 0600))
	committed := ops["applying"]
	mustBackup(t, d.svc.RecordEvent(ctx, d.admin, "backup.restore_committed", map[string]any{"operation_id": committed.ID, "recovery_user": "recover-admin"}, domain.RequestMetadata{}))
	restarted, err := New(d.db, d.cfg)
	mustBackup(t, err)
	var found bool
	mustBackup(t, d.db.Reader.QueryRow("SELECT EXISTS(SELECT 1 FROM pg_namespace WHERE nspname=?)", scratchName).Scan(&found))
	if found {
		t.Fatal("abandoned scratch schema survived")
	}
	d.identity.License.Options.DevelopmentBypass = false
	mustBackup(t, restarted.ApplyPending(ctx, d.identity.License))
	committed, err = restarted.Get(committed.ID)
	mustBackup(t, err)
	if committed.RecoveryUser != "recover-admin" {
		t.Fatal(committed)
	}
	for state, op := range ops {
		for _, suffix := range []string{".incoming", ".plain"} {
			body, err := os.ReadFile(filepath.Join(d.svc.directory, op.ID+suffix))
			switch {
			case state == "inspected":
				if err != nil || string(body) != "sensitive synthetic data" {
					t.Fatal(state, suffix, err)
				}
			case state == "substituted" && suffix == ".plain":
				if err != nil || string(body) != "foreign original" {
					t.Fatal(state, suffix, err)
				}
			default:
				if !os.IsNotExist(err) {
					t.Fatal("orphan left after restart", state, suffix, err)
				}
			}
		}
	}
	if body, err := os.ReadFile(unowned); err != nil || string(body) != "unowned" {
		t.Fatal("unowned file changed", err)
	}
}

func TestAID24SpaceByVolumeBeforePublication(t *testing.T) {
	ctx := context.Background()
	s := installation(t, "space-source")
	syntheticDocument(t, s)
	syntheticPrivateUpload(t, s)
	_, archive := generateFixture(t, s, "full", "", time.Minute)
	d := installation(t, "space-target")
	op := inspectFixture(t, d, archive, "")
	base := filepath.Join(d.home, "restore")
	mustBackup(t, os.Mkdir(base, 0700))
	uploads := d.cfg.PrivateUploadDirectory()
	mustBackup(t, storage.PreparePrivateDirectory(uploads))
	_, err := d.svc.ScheduleRestore(ctx, op.ID, base, d.admin, d.identity.License)
	mustBackup(t, err)
	d.svc.spaceProbe = func(path string) (string, uint64, error) {
		if path == uploads {
			return "upload-volume", diskReserve, nil
		}
		return "main-volume", 1 << 40, nil
	}
	mustBackup(t, d.svc.ApplyPending(ctx, d.identity.License))
	failed, err := d.svc.Get(op.ID)
	mustBackup(t, err)
	if failed.State != "attention" || !strings.Contains(failed.Error, "espacio") {
		t.Fatal(failed)
	}
	entries, err := os.ReadDir(base)
	mustBackup(t, err)
	if len(entries) != 0 {
		t.Fatal("documents published before checking the upload volume")
	}
	d.svc.spaceProbe = func(path string) (string, uint64, error) { return "same-volume", diskReserve + 100, nil }
	if err = d.svc.checkSpace(diskNeed{uploads, 80}, diskNeed{base, 80}); err == nil {
		t.Fatal("same-volume allocations evaluated separately")
	}
	dbPath, err := d.svc.databaseDirectory(ctx)
	mustBackup(t, err)
	d.svc.spaceProbe = func(path string) (string, uint64, error) {
		if path == dbPath {
			return "database-volume", diskReserve, nil
		}
		return "staging-volume", 1 << 40, nil
	}
	f, err := os.Open(archive)
	mustBackup(t, err)
	defer f.Close()
	if _, err = d.svc.Inspect(ctx, f, "", d.admin); err == nil || !strings.Contains(err.Error(), "espacio") {
		t.Fatalf("scratch volume was omitted: %v", err)
	}
	_, encrypted := generateFixture(t, s, "basic", "synthetic-password", time.Minute)
	input, err := os.Open(encrypted)
	mustBackup(t, err)
	defer input.Close()
	info, err := input.Stat()
	mustBackup(t, err)
	var measurements int
	d.svc.spaceProbe = func(path string) (string, uint64, error) {
		measurements++
		if measurements > 1 {
			return "staging-volume", diskReserve + uint64(info.Size()) - 1, nil
		}
		return "staging-volume", 1 << 40, nil
	}
	if _, err = d.svc.Inspect(ctx, input, "synthetic-password", d.admin); err == nil || !strings.Contains(err.Error(), "espacio") {
		t.Fatalf("inspection missed simultaneous ciphertext and plaintext: %v", err)
	}

}

func TestAID25PortableDeletionEvidenceCannotRun(t *testing.T) {
	ctx := context.Background()
	s := installation(t, "delete-source")
	original, hash := syntheticDocument(t, s)
	syntheticLifecycleEvidence(t, s, hash)
	var sample string
	mustBackup(t, s.db.Reader.QueryRow("SELECT id FROM entity_deletions").Scan(&sample))
	_, err := s.db.Writer.Exec(`UPDATE entity_deletions SET execution_status='completed' WHERE id=?`, sample)
	mustBackup(t, err)
	for _, status := range []string{"pending", "running", "failed", "unconfirmed"} {
		_, err = s.db.Writer.Exec(`INSERT INTO entity_deletions(id,kind,entity_id,library_id,actor_user_id,name,library_name,fingerprint,summary_json,state,created_at,execution_status)
		 SELECT ?,kind,?,library_id,actor_user_id,name,library_name,fingerprint,summary_json,'planned',created_at,? FROM entity_deletions WHERE id=?`, domain.NewID(), domain.NewID(), status, sample)
		mustBackup(t, err)
	}
	_, archive := generateFixture(t, s, "basic", "", time.Minute)
	d := installation(t, "delete-target")
	op := inspectFixture(t, d, archive, "")
	_, err = d.svc.ScheduleRestore(ctx, op.ID, "", d.admin, d.identity.License)
	mustBackup(t, err)
	mustBackup(t, d.svc.ApplyPending(ctx, d.identity.License))
	awaitBackup(t, d.svc, op.ID, "complete", time.Second)
	runtime, err := libraries.New(d.identity).Start(ctx)
	mustBackup(t, err)
	defer runtime.Close()
	var historical, complete, recorded, docs int
	mustBackup(t, d.db.Reader.QueryRow("SELECT count(*) FILTER(WHERE execution_status='failed' AND execution_error='RESTORE_REPLAN_REQUIRED'),count(*) FILTER(WHERE execution_status='completed' AND state='complete') FROM entity_deletions").Scan(&historical, &complete))
	mustBackup(t, d.db.Reader.QueryRow("SELECT count(*) FROM deletion_documents").Scan(&recorded))
	mustBackup(t, d.db.Reader.QueryRow("SELECT count(*) FROM documents").Scan(&docs))
	if historical != 4 || complete != 1 || recorded != 1 || docs != 1 {
		t.Fatal(fmt.Sprintf("unexpected history or document state: %d %d %d %d", historical, complete, recorded, docs))
	}
	if body, err := os.ReadFile(original); err != nil || string(body) != "synthetic managed document" {
		t.Fatal("original modified", err)
	}
}
