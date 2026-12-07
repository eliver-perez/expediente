//go:build development

package libraries

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gestor-documental/internal/domain"
)

type syntheticStamp struct {
	id   string
	hash [32]byte
}

func stamp(t *testing.T, path string) syntheticStamp {
	t.Helper()
	file, err := os.Open(path)
	requireNoError(t, err)
	defer file.Close()
	id, _, err := physicalIdentity(file)
	requireNoError(t, err)
	bytes, err := os.ReadFile(path)
	requireNoError(t, err)
	return syntheticStamp{id, sha256.Sum256(bytes)}
}

func requireStamp(t *testing.T, path string, want syntheticStamp) {
	t.Helper()
	if actual := stamp(t, path); actual != want {
		t.Fatalf("physical evidence changed at %s: got %+v, want %+v", path, actual, want)
	}
}

// Keep the displaced file alive so this is a distinct file even on filesystems
// that immediately recycle an unlinked inode.
func substituteCopy(t *testing.T, path string) (string, syntheticStamp) {
	t.Helper()
	original := stamp(t, path)
	data, err := os.ReadFile(path)
	requireNoError(t, err)
	displaced := path + ".saved"
	requireNoError(t, os.Rename(path, displaced))
	requireNoError(t, os.WriteFile(path, data, 0600))
	replacement := stamp(t, path)
	if original.id == replacement.id || original.hash != replacement.hash {
		t.Fatal("invalid substitution fixture")
	}
	return displaced, replacement
}

func TestAID01ReplacedPartialAndPrivateSource(t *testing.T) {
	for _, point := range []string{"before_publish", "before_cleanup", "private_source"} {
		t.Run(point, func(t *testing.T) {
			ctx := context.Background()
			mode := "hybrid"
			if point == "before_publish" {
				mode = "managed"
			}
			f := workflowSetupForMode(t, false, mode)
			s := f.service
			source := temporaryPath(t, f)
			before := stamp(t, source)
			op, err := s.FinalizeDocument(ctx, f.author, f.document.ID, f.document.Revision, domain.RequestMetadata{})
			requireNoError(t, err)
			job, err := s.claim(ctx)
			requireNoError(t, err)
			root, err := s.root(ctx, f.root)
			requireNoError(t, err)
			m, err := s.Materialization(ctx, f.author, op)
			requireNoError(t, err)
			final := filepath.Join(root.Path, filepath.FromSlash(m.Relative))
			// Simulate the legacy layout. Its shared name carries no ownership evidence.
			legacy := filepath.Join(filepath.Dir(final), ".aidex-"+op+".part")
			requireNoError(t, os.MkdirAll(filepath.Dir(final), 0700))
			requireNoError(t, os.WriteFile(legacy, []byte("original institucional sintético"), 0600))
			legacyID := stamp(t, legacy)
			_, err = s.Database.Writer.Exec("UPDATE materializations SET partial_relative_path=? WHERE id=?", filepath.Base(legacy), op)
			requireNoError(t, err)
			stop := errors.New("interrumpido")
			s.materializationFault = func(at string) error {
				if at == point || point == "private_source" && at == "before_cleanup" {
					return stop
				}
				return nil
			}
			if err = s.Materialize(ctx, job); !errors.Is(err, stop) {
				t.Fatalf("checkpoint: %v", err)
			}
			m, err = s.Materialization(ctx, f.author, op)
			requireNoError(t, err)
			partial := filepath.Join(root.Path, filepath.FromSlash(m.Partial))
			target := partial
			if point == "private_source" {
				target = source
			}
			saved, foreign := substituteCopy(t, target)
			var published syntheticStamp
			if point != "before_publish" {
				published = stamp(t, final)
			}
			s = New(s.Identity)
			if err = s.Materialize(ctx, job); err == nil {
				t.Fatal("substituted entry accepted")
			}
			requireStamp(t, target, foreign)
			requireStamp(t, legacy, legacyID)
			if point == "private_source" {
				requireStamp(t, saved, before)
			} else {
				requireStamp(t, source, before)
			}
			if point == "before_publish" {
				if _, err = os.Lstat(final); !os.IsNotExist(err) {
					t.Fatal("foreign file published", err)
				}
			} else {
				requireStamp(t, final, published)
			}
			// Only the fixture owner moves the ambiguous file. Recovery can now finish.
			requireNoError(t, os.Rename(target, target+".foreign"))
			requireNoError(t, os.Rename(saved, target))
			requireNoError(t, s.Materialize(ctx, job))
			requireNoError(t, s.Materialize(ctx, job))
			requireStamp(t, target+".foreign", foreign)
			requireStamp(t, legacy, legacyID)
			if stamp(t, final).hash != before.hash {
				t.Fatal("wrong final bytes")
			}
			if point != "before_publish" {
				requireStamp(t, final, published)
			}
			if _, err = os.Lstat(source); !os.IsNotExist(err) {
				t.Fatal("owned source not cleaned", err)
			}
		})
	}
}

// Reject at COMMIT, after all application SQL in the transaction has succeeded.
func rejectCommit(t *testing.T, s *Service, table, event, predicate string) func() {
	t.Helper()
	_, err := s.Database.Writer.Exec("CREATE FUNCTION qa_reject() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic commit failure'; END $$")
	requireNoError(t, err)
	_, err = s.Database.Writer.Exec("CREATE CONSTRAINT TRIGGER qa_reject AFTER " + event + " ON " + table + " DEFERRABLE INITIALLY DEFERRED FOR EACH ROW " + predicate + " EXECUTE FUNCTION qa_reject()")
	requireNoError(t, err)
	return func() {
		_, err := s.Database.Writer.Exec("DROP TRIGGER qa_reject ON " + table)
		requireNoError(t, err)
		_, err = s.Database.Writer.Exec("DROP FUNCTION qa_reject()")
		requireNoError(t, err)
	}
}

func TestAID19RetentionCommitAndReconciliation(t *testing.T) {
	ctx := context.Background()
	f := workflowSetup(t, false)
	s := f.service
	path := temporaryPath(t, f)
	before := stamp(t, path)
	requireNoError(t, s.CancelUpload(ctx, f.author, f.document.ID, "Prueba de retención", f.document.Revision, domain.RequestMetadata{}))
	_, err := s.Database.Writer.Exec("UPDATE upload_items SET retain_until='2000-01-01' WHERE document_id=?", f.document.ID)
	requireNoError(t, err)
	undo := rejectCommit(t, s, "upload_items", "UPDATE", "WHEN (NEW.status='cleaned')")
	if err = s.cleanExpiredUploads(ctx); err == nil {
		t.Fatal("commit fault missed")
	}
	requireStamp(t, path, before)
	var pending, events int
	requireNoError(t, s.Database.Reader.QueryRow("SELECT count(*) FROM private_file_effects").Scan(&pending))
	if pending != 0 || workflowDocumentFor(t, f).Availability != "staged" {
		t.Fatal("rollback changed retention")
	}
	undo()
	saved, foreign := substituteCopy(t, path)
	requireNoError(t, s.cleanExpiredUploads(ctx))
	requireStamp(t, path, foreign)
	requireStamp(t, saved, before)
	var code string
	requireNoError(t, s.Database.Reader.QueryRow("SELECT error_code FROM private_file_effects WHERE kind='upload'").Scan(&code))
	if code != "CLEANUP_CHANGED" {
		t.Fatal(code)
	}
	requireNoError(t, os.Rename(path, path+".foreign"))
	requireNoError(t, os.Rename(saved, path))
	undo = rejectCommit(t, s, "private_file_effects", "DELETE", "")
	if err = s.cleanExpiredUploads(ctx); err == nil {
		t.Fatal("post-unlink SQL fault missed")
	}
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("expected owned file to have been removed", err)
	}
	requireNoError(t, s.Database.Reader.QueryRow("SELECT count(*) FROM private_file_effects WHERE cleanup").Scan(&pending))
	if pending != 1 || workflowDocumentFor(t, f).Availability != "missing" {
		t.Fatal("lost committed intent", pending)
	}
	undo()
	requireNoError(t, New(s.Identity).cleanExpiredUploads(ctx))
	requireNoError(t, s.cleanExpiredUploads(ctx))
	requireNoError(t, s.Database.Reader.QueryRow("SELECT count(*) FROM private_file_effects").Scan(&pending))
	requireNoError(t, s.Database.Reader.QueryRow("SELECT count(*) FROM audit_events WHERE document_id=? AND event_type='document.temporary_cleaned'", f.document.ID).Scan(&events))
	if pending != 0 || events != 1 {
		t.Fatal("duplicate or unfinished cleanup", pending, events)
	}
	requireStamp(t, path+".foreign", foreign)
}

func TestAID19PreviewPublicationEvictionAndRetry(t *testing.T) {
	ctx := context.Background()
	s, admin, _, document := previewFixture(t)
	var locator string
	requireNoError(t, s.Database.Reader.QueryRow("SELECT private_temporary_locator FROM upload_items WHERE document_id=?", document).Scan(&locator))
	source := filepath.Join(s.Identity.Config.PrivateUploadDirectory(), locator)
	original := stamp(t, source)
	p, err := s.RequestPreview(ctx, admin, document, false, domain.RequestMetadata{})
	requireNoError(t, err)
	job, settings, err := s.claimPreview(ctx)
	requireNoError(t, err)
	undo := rejectCommit(t, s, "preview_cache", "UPDATE", "WHEN (NEW.status='ready')")
	if err = s.generatePreview(ctx, job, settings); err == nil {
		t.Fatal("ready rollback missed")
	}
	path := s.previewPath(p.ID)
	before := stamp(t, path)
	state, err := s.Preview(ctx, admin, document)
	requireNoError(t, err)
	if state.State != "generating" || state.URL != "" {
		t.Fatal(state)
	}
	undo()
	restarted := New(s.Identity)
	calls := 0
	restarted.previewConvert = func(ctx context.Context, source, format, output, program string) error {
		calls++
		return s.previewConvert(ctx, source, format, output, program)
	}
	// An unrelated directory with the previous cleanup prefix must survive startup.
	foreignWork := filepath.Join(s.previewWorkDirectory(), "preview-independent")
	requireNoError(t, os.Mkdir(foreignWork, 0700))
	workFile := filepath.Join(foreignWork, "original.txt")
	requireNoError(t, os.WriteFile(workFile, []byte("Otro archivo sintético"), 0600))
	workStamp := stamp(t, workFile)
	requireNoError(t, restarted.recoverPreviews(ctx))
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("aborted publication not reconciled", err)
	}
	// Sequence increments survive rollback. Exactly one deferred SQLSTATE 40001
	// forces Database.Write to replay publication of the same physical output.
	_, err = s.Database.Writer.Exec(`CREATE SEQUENCE qa_attempts;
	CREATE FUNCTION qa_retry() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
	IF nextval('qa_attempts')=1 THEN RAISE EXCEPTION 'retry' USING ERRCODE='40001'; END IF; RETURN NEW; END $$;
	CREATE CONSTRAINT TRIGGER qa_retry AFTER UPDATE ON preview_cache DEFERRABLE INITIALLY DEFERRED
	FOR EACH ROW WHEN (NEW.status='ready') EXECUTE FUNCTION qa_retry()`)
	requireNoError(t, err)
	generateRequestedPreview(t, restarted)
	var attempts int
	requireNoError(t, s.Database.Reader.QueryRow("SELECT last_value FROM qa_attempts").Scan(&attempts))
	if calls != 1 || attempts != 2 {
		t.Fatal("expected one conversion, two commit attempts", calls, attempts)
	}
	cache := stamp(t, path)
	if cache.hash != before.hash {
		t.Fatal("regenerated preview differs")
	}
	undo = rejectCommit(t, s, "preview_cache", "DELETE", "")
	if err = s.ClearPreviews(ctx, admin, domain.RequestMetadata{}); err == nil {
		t.Fatal("eviction rollback missed")
	}
	requireStamp(t, path, cache)
	state, err = s.Preview(ctx, admin, document)
	requireNoError(t, err)
	if state.State != "ready" {
		t.Fatal(state)
	}
	undo()
	saved, foreign := substituteCopy(t, path)
	requireNoError(t, s.ClearPreviews(ctx, admin, domain.RequestMetadata{}))
	requireNoError(t, restarted.recoverPreviews(ctx))
	requireStamp(t, path, foreign)
	requireStamp(t, saved, cache)
	requireStamp(t, workFile, workStamp)
	requireStamp(t, source, original)
}
