//go:build development

package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gestor-documental/internal/backups"
	"gestor-documental/internal/domain"
	"gestor-documental/internal/licensefixture"
	"gestor-documental/internal/licensing"
)

func TestAID05AuditScopeAndPhysicalPathsAreIndependent(t *testing.T) {
	f := newHTTPFixture(t)
	ctx := context.Background()
	adminCookie, _ := f.login(t, "admin", testPassword)
	admin, err := f.service.Authenticate(ctx, adminCookie.Value, false, domain.RequestMetadata{})
	if err != nil {
		t.Fatal(err)
	}
	createLibrary := func(name string) string {
		t.Helper()
		id, err := f.server.libraries.Create(ctx, admin, name, "linked", admin.User.ID, domain.NewID(), domain.RequestMetadata{})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := createLibrary("Auditoría A"), createLibrary("Auditoría B")
	user := func(name string) domain.User {
		t.Helper()
		value, err := f.service.CreateUser(ctx, admin, name, name, testPassword, domain.RequestMetadata{})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	global, scoped := user("qa-global"), user("qa-scoped")
	if _, err = f.service.SetGlobalRoles(ctx, admin, global.ID, global.Revision, []string{"event_auditor"}, domain.RequestMetadata{}); err != nil {
		t.Fatal(err)
	}
	if err = f.server.libraries.SetMember(ctx, admin, a, scoped.ID, []string{"library_auditor"}, domain.RequestMetadata{}); err != nil {
		t.Fatal(err)
	}
	stamp := domain.Timestamp(time.Now())
	root, single, mixed, lifecycle, file, document := domain.NewID(), domain.NewID(), domain.NewID(), domain.NewID(), domain.NewID(), domain.NewID()
	physicalPath := filepath.Join(f.service.Config.StateDirectory, "qa-physical-audit-path")
	err = f.service.Database.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO storage_roots(id,library_id,storage_source,canonical_path,comparison_key,case_sensitive,status,watch_mode,reconcile_interval_seconds,created_at) VALUES(?,?,'linked',?,?,1,'active','paused',60,?)", root, a, physicalPath, physicalPath, stamp); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO physical_files(id,library_id,storage_source,availability,integrity_status,extraction_freshness,created_at) VALUES(?,?,'linked','available','unknown','none',?)", file, a, stamp); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO documents(id,library_id,physical_file_id,original_filename,filename_search_key,created_at) VALUES(?,?,?,?,?,?)", document, a, file, "synthetic.pdf", "synthetic.pdf", stamp); err != nil {
			return err
		}
		for _, item := range []struct {
			id        string
			libraries []string
			query     string
		}{{single, []string{a}, "alcance-individual"}, {mixed, []string{a, b}, "alcance-mixto"}} {
			consulted, _ := json.Marshal(item.libraries)
			filters, _ := json.Marshal(map[string]string{"root_id": root, "prefix": "qa-secret-prefix"})
			if _, err := tx.Exec("INSERT INTO audit_events(id,occurred_at,actor_kind,actor_user_id,event_type,details_json) VALUES(?,?,'user',?,'search.executed','{}')", item.id, stamp, admin.User.ID); err != nil {
				return err
			}
			if _, err := tx.Exec("INSERT INTO search_audit_details(event_id,exact_query_text,search_type,consulted_library_ids_json,applied_filters_json,result_count) VALUES(?,?,'general',?,?,0)", item.id, item.query, string(consulted), string(filters)); err != nil {
				return err
			}
		}
		details, _ := json.Marshal(map[string]string{"name": physicalPath, "canonical_path": physicalPath})
		_, err := tx.Exec("INSERT INTO audit_events(id,occurred_at,actor_kind,actor_user_id,event_type,library_id,details_json) VALUES(?,?,'user',?,'root.deletion_queued',?,?)", lifecycle, stamp, admin.User.ID, a, string(details))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	globalCookie, _ := f.login(t, global.Username, testPassword)
	scopedCookie, _ := f.login(t, scoped.Username, testPassword)
	libraryAudit := "/libraries/" + a + "/audit-events"
	for _, check := range []struct {
		path         string
		global       bool
		code         int
		want, hidden string
	}{
		{"/audit-events?event_type=search.executed&q=alcance-mixto", true, 200, mixed, "qa-secret-prefix"},
		{"/audit-events/" + mixed, true, 200, "alcance-mixto", "qa-physical-audit-path"},
		{libraryAudit + "?q=alcance-mixto", true, 200, mixed, "qa-secret-prefix"},
		{"/libraries/" + b + "/audit-options", true, 200, "search.executed", "qa-physical-audit-path"},
		{"/search-events", true, 200, "alcance-mixto", "qa-secret-prefix"},
		{"/documents/" + document + "/download", true, 404, "", "synthetic.pdf"},
		{"/audit-events/" + lifecycle, true, 200, lifecycle, "qa-physical-audit-path"},
		{"/audit-events?q=qa-physical-audit-path", true, 200, "", lifecycle},
		{libraryAudit + "?q=alcance-individual", false, 200, single, "qa-secret-prefix"},
		{libraryAudit + "?q=alcance-mixto", false, 200, "", mixed},
		{libraryAudit + "/" + mixed, false, 404, "", "alcance-mixto"},
		{"/libraries/" + b + "/audit-options", false, 404, "", "search.executed"},
		{"/search-events", false, 200, "alcance-individual", "alcance-mixto"},
	} {
		cookie := scopedCookie
		if check.global {
			cookie = globalCookie
		}
		res := f.request("GET", check.path, "", cookie, "")
		if res.Code != check.code || check.want != "" && !strings.Contains(res.Body.String(), check.want) || check.hidden != "" && strings.Contains(res.Body.String(), check.hidden) {
			t.Errorf("%s (global=%v): %d %s", check.path, check.global, res.Code, res.Body)
		}
	}
	if err = f.server.libraries.SetMember(ctx, admin, b, scoped.ID, []string{"library_auditor"}, domain.RequestMetadata{}); err != nil {
		t.Fatal(err)
	}
	res := f.request("GET", libraryAudit+"/"+mixed, "", scopedCookie, "")
	if res.Code != 200 || !strings.Contains(res.Body.String(), "alcance-mixto") || strings.Contains(res.Body.String(), "qa-secret-prefix") {
		t.Fatal("scoped auditor with both assignments missed the mixed search or gained path access", res.Code, res.Body)
	}
	if err = f.server.libraries.SetMember(ctx, admin, a, global.ID, []string{"library_manager"}, domain.RequestMetadata{}); err != nil {
		t.Fatal(err)
	}
	res = f.request("GET", "/audit-events?q=qa-secret-prefix", "", globalCookie, "")
	if res.Code != 200 || !strings.Contains(res.Body.String(), "qa-physical-audit-path") || !strings.Contains(res.Body.String(), mixed) {
		t.Fatalf("explicit path permission not applied to audit filters: %d %s", res.Code, res.Body)
	}
}

func TestAID08HTTPSubscriptionExpiryRecoveryAndBackup(t *testing.T) {
	f := newHTTPFixtureWithLicense(t, false)
	client, err := licensing.New(f.service.Database, f.service.Config.StateDirectory, licensing.Options{TrustedKeys: []licensing.TrustKey{licensefixture.TrustKey()}})
	if err != nil {
		t.Fatal(err)
	}
	f.service.License = client
	s, err := backups.New(f.service.Database, f.service.Config)
	if err != nil {
		t.Fatal(err)
	}
	f.handler = f.server.WithBackups(s).Handler()
	now := time.Now().UTC().Truncate(time.Second)
	client.Now = func() time.Time { return now }
	state, err := client.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	claims := licensefixture.Claims(state.Binding, now)
	expiry := now.Add(time.Hour)
	expiration := expiry.Format(time.RFC3339)
	claims.Type, claims.ExpiresAt, claims.GraceDays = "subscription", &expiration, 15
	importLicense := func() {
		t.Helper()
		if _, err := client.Import(context.Background(), []byte(licensefixture.Sign(claims)), nil, domain.RequestMetadata{}); err != nil {
			t.Fatal(err)
		}
	}
	importLicense()
	cookie, session := f.login(t, "admin", testPassword)
	now = expiry.Add(15*24*time.Hour - time.Nanosecond)
	if res := f.request("GET", "/libraries", "", cookie, ""); res.Code != 200 {
		t.Fatal("grace lost documentary access", res.Code, res.Body)
	}
	if res := f.request("POST", "/restores/inspect", "", cookie, session.CSRFToken); res.Code == 403 {
		t.Fatal("grace blocked restoration preflight", res.Body)
	}
	now = expiry.Add(15 * 24 * time.Hour)
	for _, check := range []struct{ method, path, code string }{
		{"GET", "/libraries", "LICENSE_EXPIRED"}, {"POST", "/search", "LICENSE_EXPIRED"},
		{"GET", "/documents/unknown/download", "LICENSE_EXPIRED"}, {"GET", "/system/dashboard", "LICENSE_EXPIRED"},
		{"POST", "/libraries", "LICENSE_EXPIRED"}, {"POST", "/restores/inspect", "RESTORE_LICENSE_REQUIRED"},
		{"POST", "/restores/unknown/confirm", "RESTORE_LICENSE_REQUIRED"}, {"POST", "/restores/unknown/retry", "RESTORE_LICENSE_REQUIRED"},
	} {
		res := f.request(check.method, check.path, "{}", cookie, session.CSRFToken)
		if res.Code != 403 || !strings.Contains(res.Body.String(), check.code) {
			t.Errorf("%s: %d %s", check.path, res.Code, res.Body)
		}
	}
	for _, path := range []string{"/auth/session", "/license", "/license/artifacts", "/users", "/backups"} {
		if res := f.request("GET", path, "", cookie, ""); res.Code != 200 {
			t.Errorf("%s: %d %s", path, res.Code, res.Body)
		}
	}
	if res := f.request("POST", "/users/"+session.User.ID+"/revoke-sessions", `{"reason":"Prueba de seguridad"}`, cookie, session.CSRFToken); res.Code != 204 {
		t.Fatal("expiration blocked revocation", res.Code, res.Body)
	}
	cookie, session = f.login(t, "admin", testPassword)
	res := f.request("POST", "/backups", `{"kind":"basic"}`, cookie, session.CSRFToken)
	var op backups.Operation
	if res.Code != 202 || json.Unmarshal(res.Body.Bytes(), &op) != nil {
		t.Fatal("expiration blocked backup", res.Code, res.Body)
	}
	waitHTTPBackup(t, s, op.ID, "complete")
	if res = f.request("GET", "/backups/"+op.ID+"/download", "", cookie, ""); res.Code != 200 || res.Body.Len() == 0 {
		t.Fatal("expiration blocked backup download", res.Code)
	}
	expiration = now.AddDate(0, 1, 0).Format(time.RFC3339)
	claims.Revision++
	claims.IssuedAt = now.Format(time.RFC3339)
	importLicense()
	if res = f.request("GET", "/libraries", "", cookie, ""); res.Code != 200 {
		t.Fatal("signed renewal did not restore access", res.Code, res.Body)
	}
}

func TestAID15PassiveHTTPPollingAndTrustedActivity(t *testing.T) {
	f, _ := backupHTTP(t)
	f.service.Config.SessionIdleMinutes = 1
	now := time.Now().UTC().Truncate(time.Second)
	f.service.Now = func() time.Time { return now }
	cookie, _ := f.login(t, "admin", testPassword)
	now = now.Add(35 * time.Second)
	for _, path := range []string{"/auth/session", "/license", "/license/artifacts", "/backups", "/system/dashboard", "/notifications"} {
		if res := f.request("GET", path, "", cookie, ""); res.Code != 200 {
			t.Fatalf("poll %s: %d %s", path, res.Code, res.Body)
		}
	}
	now = now.Add(25 * time.Second)
	if res := f.request("GET", "/auth/session", "", cookie, ""); res.Code != 401 || !strings.Contains(res.Body.String(), "SESSION_EXPIRED") {
		t.Fatal("passive requests extended an idle session", res.Code, res.Body)
	}
	cookie, session := f.login(t, "admin", testPassword)
	now = now.Add(30 * time.Second)
	if res := f.request("POST", "/auth/activity", "", cookie, "wrong"); res.Code != 403 {
		t.Fatal("activity accepted without CSRF", res.Code)
	}
	if res := f.request("POST", "/auth/activity", "", cookie, session.CSRFToken); res.Code != 204 {
		t.Fatal("activity not accepted", res.Code, res.Body)
	}
	now = now.Add(30 * time.Second)
	if res := f.request("GET", "/auth/session", "", cookie, ""); res.Code != 200 {
		t.Fatal("explicit activity did not extend session", res.Code, res.Body)
	}
	now = now.Add(30 * time.Second)
	if res := f.request("GET", "/license", "", cookie, ""); res.Code != 401 || !strings.Contains(res.Body.String(), "SESSION_EXPIRED") {
		t.Fatal("session failed to expire after genuine activity", res.Code, res.Body)
	}
	f.service.Config.SessionIdleMinutes = 60
	f.service.Config.SessionAbsoluteHours = 1
	cookie, session = f.login(t, "admin", testPassword)
	now = now.Add(59*time.Minute + 30*time.Second)
	if res := f.request("POST", "/auth/activity", "", cookie, session.CSRFToken); res.Code != 204 {
		t.Fatal("session expired before the absolute boundary", res.Code, res.Body)
	}
	now = now.Add(30 * time.Second)
	if res := f.request("POST", "/auth/activity", "", cookie, session.CSRFToken); res.Code != 401 || !strings.Contains(res.Body.String(), "SESSION_EXPIRED") {
		t.Fatal("genuine activity extended the absolute session lifetime", res.Code, res.Body)
	}
}
