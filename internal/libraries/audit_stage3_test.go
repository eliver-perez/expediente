//go:build development

package libraries

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"gestor-documental/internal/domain"
)

func TestAID13DeferredDeletionRevalidatesAuthorityAndProtectsOriginal(t *testing.T) {
	for _, scenario := range []struct {
		name, kind, code string
		duringClaim      bool
	}{
		{"cuenta inhabilitada", "library", "DELETION_ACTOR_INACTIVE", false},
		{"permiso global retirado", "library", "DELETION_PERMISSION_REVOKED", false},
		{"permiso de raíz retirado después de la toma", "root", "DELETION_PERMISSION_REVOKED", true},
		{"suscripción vencida", "library", "LICENSE_EXPIRED", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			s, admin, directory := fixture(t)
			ctx := context.Background()
			library := addLibrary(t, s, admin, "Biblioteca sintética")
			path := filepath.Join(directory, "linked", "original.pdf")
			copyFixture(t, path, "native.pdf")
			original := stamp(t, path)
			root := addRoot(t, s, admin, library, filepath.Dir(path))
			scan(t, s, root)
			drain(t, s)
			actor, entity := admin, library
			if scenario.kind == "root" {
				actor = member(t, s, admin, library, "qa-deletion-root", "library_manager")
				entity = root
			}
			claims := attachLicense(t, s)
			plan, err := s.PlanDeletion(ctx, actor, scenario.kind, entity, domain.RequestMetadata{})
			requireNoError(t, err)
			status, err := s.ConfirmDeletion(ctx, actor, plan.ID, plan.Name, domain.RequestMetadata{})
			requireNoError(t, err)
			if status.State != "pending" {
				t.Fatal(status)
			}
			change := func(query string, args ...any) {
				t.Helper()
				_, err := s.Database.Writer.Exec(query, args...)
				requireNoError(t, err)
			}
			if scenario.duringClaim {
				requireNoError(t, s.deletionExecutionAccess(ctx, plan.ID, nil))
				change("UPDATE entity_deletions SET execution_status='running' WHERE id=?", plan.ID)
			}
			switch scenario.name {
			case "cuenta inhabilitada":
				change("UPDATE users SET disabled_at=? WHERE id=?", domain.Timestamp(time.Now()), actor.User.ID)
			case "permiso global retirado":
				change("DELETE FROM role_permissions WHERE role_id='installation_admin' AND permission_key='libraries.delete'")
			case "permiso de raíz retirado después de la toma":
				change("DELETE FROM role_permissions WHERE role_id='library_manager' AND permission_key='documents.remove_index'")
			case "suscripción vencida":
				expired := time.Now().UTC().Add(-16 * 24 * time.Hour).Format(time.RFC3339)
				claims.Type, claims.ExpiresAt, claims.GraceDays = "subscription", &expired, 15
				claims.Revision++
				applyLicense(t, s, claims)
			}
			if scenario.duringClaim {
				err = s.executeDeletion(ctx, plan.ID)
				if failureCode(err) != scenario.code {
					t.Fatalf("transaction accepted invalid authority: %v", err)
				}
				err = s.failDeletion(ctx, plan.ID, err)
			} else {
				err = s.processPendingDeletion(ctx)
			}
			if failureCode(err) != scenario.code {
				t.Fatalf("expected %s, got %v", scenario.code, err)
			}
			var persisted, reason string
			requireNoError(t, s.Database.Reader.QueryRow("SELECT execution_status,execution_error FROM entity_deletions WHERE id=?", plan.ID).Scan(&persisted, &reason))
			var count int
			requireNoError(t, s.Database.Reader.QueryRow("SELECT count(*) FROM documents WHERE library_id=? AND deleted_at IS NULL", library).Scan(&count))
			if persisted != "failed" || reason != scenario.code || count != 1 || stamp(t, path) != original {
				t.Fatalf("operation affected original or index: %s %s %d", persisted, reason, count)
			}
			requireNoError(t, s.Database.Reader.QueryRow("SELECT count(*) FROM audit_events WHERE event_type=? AND details_json::jsonb->>'operation_id'=? AND details_json::jsonb->>'error_code'=?", scenario.kind+".deletion_suspended", plan.ID, reason).Scan(&count))
			if count != 1 {
				t.Fatal("missing suspension audit")
			}
			if scenario.name == "suscripción vencida" {
				if _, err = s.RetryDeletionCleanup(ctx, actor, plan.ID, domain.RequestMetadata{}); failureCode(err) != "LICENSE_EXPIRED" {
					t.Fatal("retry bypassed licensing", err)
				}
				valid := time.Now().UTC().AddDate(0, 1, 0).Format(time.RFC3339)
				claims.ExpiresAt = &valid
				claims.Revision++
				applyLicense(t, s, claims)
				meta := domain.RequestMetadata{RequestID: "qa-aid13-retry", ObservedIP: "192.0.2.4"}
				status, err = s.RetryDeletionCleanup(ctx, actor, plan.ID, meta)
				requireNoError(t, err)
				if status.State != "pending" {
					t.Fatal("renewal did not permit reauthorization", status)
				}
				requireNoError(t, s.Database.Reader.QueryRow("SELECT count(*) FROM audit_events WHERE event_type='library.deletion_reauthorized' AND request_id=? AND actor_user_id=?", meta.RequestID, actor.User.ID).Scan(&count))
				if count != 1 {
					t.Fatal("missing retry audit correlation")
				}
				requireNoError(t, s.Identity.Logout(ctx, actor, domain.RequestMetadata{}))
				requireNoError(t, s.processPendingDeletion(ctx))
				requireNoError(t, s.Database.Reader.QueryRow("SELECT state FROM entity_deletions WHERE id=?", plan.ID).Scan(&persisted))
				if persisted != "complete" || stamp(t, path) != original {
					t.Fatal("authorized retry failed or changed original", persisted)
				}
			}
		})
	}
}

func TestAID20ArchivedLibrariesLeaveOperationalViewsUntilRestored(t *testing.T) {
	s, actor, directory := fixture(t)
	ctx := context.Background()
	a, b := addLibrary(t, s, actor, "Activa"), addLibrary(t, s, actor, "Archivable")
	originals := make(map[string]syntheticStamp)
	for _, library := range []string{a, b} {
		path := filepath.Join(directory, library, "synthetic.pdf")
		copyFixture(t, path, "native.pdf")
		originals[path] = stamp(t, path)
		scan(t, s, addRoot(t, s, actor, library, filepath.Dir(path)))
	}
	drain(t, s)
	var document, version, hash string
	requireNoError(t, s.Database.Reader.QueryRow("SELECT d.id,v.id,v.sha256 FROM documents d JOIN physical_files f ON f.id=d.physical_file_id JOIN content_versions v ON v.id=f.current_content_version_id WHERE d.library_id=?", b).Scan(&document, &version, &hash))
	notice, event := domain.NewID(), domain.NewID()
	at := domain.Timestamp(time.Now())
	_, err := s.Database.Writer.Exec("INSERT INTO audit_events(id,occurred_at,actor_kind,event_type,library_id,document_id,details_json) VALUES(?,?,'system','document.linked_changed',?,?,'{}')", event, at, b, document)
	requireNoError(t, err)
	_, err = s.Database.Writer.Exec("INSERT INTO document_notifications(id,document_id,content_version_id,event_id,notification_kind,observation_key,created_at) VALUES(?,?,?,?,'linked_changed',?,?)", notice, document, version, event, notice, at)
	requireNoError(t, err)
	_, err = s.Database.Writer.Exec("INSERT INTO preview_cache(id,document_id,content_version_id,source_hash,generator_version,requested_by,status,created_at,last_accessed_at) VALUES(?,?,?,?,?,?,'queued',?,?)", domain.NewID(), document, version, hash, "synthetic", actor.User.ID, at, at)
	requireNoError(t, err)
	checkViews := func(visible bool) {
		t.Helper()
		notices, err := s.Notifications(ctx, actor)
		requireNoError(t, err)
		if slices.ContainsFunc(notices, func(n Notice) bool { return n.ID == notice }) != visible {
			t.Fatal("notice visibility", visible, notices)
		}
		groups, err := s.DuplicateGroups(ctx, actor, a, "")
		requireNoError(t, err)
		duplicates, err := s.DuplicateDocuments(ctx, actor, a, hash, "")
		requireNoError(t, err)
		want := 0
		if visible {
			want = 2
		}
		if groups.Files != want || len(duplicates.Items) != want || groups.Groups != want/2 || len(groups.Items) != want/2 {
			t.Fatal("duplicate details or aggregates disagree", groups, duplicates.Items)
		}
		dashboard, err := s.Dashboard(ctx, actor)
		requireNoError(t, err)
		libraries, err := s.DashboardLibraries(ctx, actor, "")
		requireNoError(t, err)
		total := 1
		if visible {
			total = 2
		}
		if dashboard.Total != total || dashboard.DuplicateGroups != want/2 || dashboard.DuplicateFiles != want {
			t.Fatal("dashboard included out-of-scope documents", dashboard)
		}
		queued := slices.Contains(dashboard.Queue, MetricGroup{Key: "preview_queued", Count: 1})
		listed := slices.ContainsFunc(libraries.Items, func(row DashboardLibrary) bool { return row.ID == b })
		if queued != visible || listed != visible {
			t.Fatal("archived preview or library appeared in dashboard", dashboard.Queue, libraries.Items)
		}
		// A fast synthetic query does not ordinarily populate the slow-query cache.
		s.dashboardCached, s.dashboardCachedAt, s.dashboardValid = dashboard, time.Now(), true
		s.dashboardCachedVisibility = s.dashboardVisibility.Load()
		s.dashboardLibrariesCached, s.dashboardLibrariesCachedAt, s.dashboardLibrariesValid = libraries, time.Now(), true
		s.dashboardLibraryVisibility = s.dashboardVisibility.Load()
	}
	checkViews(true)
	var revision int64
	requireNoError(t, s.Database.Reader.QueryRow("SELECT revision FROM libraries WHERE id=?", b).Scan(&revision))
	requireNoError(t, s.ArchiveLibrary(ctx, actor, b, revision, false, domain.RequestMetadata{}))
	checkViews(false)
	if err = s.Acknowledge(ctx, actor, notice); failureCode(err) != "NOT_FOUND" {
		t.Fatal("archived notification accepted", err)
	}
	var members, history int
	requireNoError(t, s.Database.Reader.QueryRow("SELECT count(*) FROM library_role_assignments WHERE library_id=? AND user_id=?", b, actor.User.ID).Scan(&members))
	requireNoError(t, s.Database.Reader.QueryRow("SELECT count(*) FROM audit_events WHERE id=?", event).Scan(&history))
	if members == 0 || history != 1 {
		t.Fatal("archive altered memberships or history", members, history)
	}
	requireNoError(t, s.ArchiveLibrary(ctx, actor, b, revision+1, true, domain.RequestMetadata{}))
	checkViews(true)
	requireNoError(t, s.Acknowledge(ctx, actor, notice))
	for path, original := range originals {
		if stamp(t, path) != original {
			t.Fatal("archive or recovery changed original", path)
		}
	}
}
