//go:build development

package backups

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"gestor-documental/internal/domain"
	"gestor-documental/internal/libraries"
	"gestor-documental/internal/licensefixture"
	"gestor-documental/internal/licensing"
)

func TestAID08ScheduledRestoreWaitsForLicenseAndRechecksBeforeCommit(t *testing.T) {
	ctx := context.Background()
	source := installation(t, "license-source")
	original, hash := syntheticDocument(t, source)
	identity, err := libraries.InspectRestoreFile(original)
	mustBackup(t, err)
	_, path := generateFixture(t, source, "basic", "", time.Minute)

	target := installation(t, "license-target")
	client, err := licensing.New(target.db, target.cfg.StateDirectory, licensing.Options{TrustedKeys: []licensing.TrustKey{licensefixture.TrustKey()}})
	mustBackup(t, err)
	now := time.Now().UTC().Truncate(time.Second)
	client.Now = func() time.Time { return now }
	status, err := client.Status(ctx)
	mustBackup(t, err)
	claims := licensefixture.Claims(status.Binding, now)
	expiry := now.Add(time.Hour)
	end := expiry.Add(15 * 24 * time.Hour)
	expiration := expiry.Format(time.RFC3339)
	claims.Type, claims.ExpiresAt, claims.GraceDays = "subscription", &expiration, 15
	importLicense := func() {
		t.Helper()
		_, err := client.Import(ctx, []byte(licensefixture.Sign(claims)), nil, domain.RequestMetadata{})
		mustBackup(t, err)
	}
	importLicense()
	operation := inspectFixture(t, target, path, "")
	now = expiry
	_, err = target.svc.ScheduleRestore(ctx, operation.ID, "", target.admin, client)
	mustBackup(t, err)
	operation, err = target.svc.Get(operation.ID)
	mustBackup(t, err)
	pkg, err := target.svc.stagedPackage(ctx, operation)
	mustBackup(t, err)
	idx, err := collectIndex(ctx, pkg)
	mustBackup(t, err)
	mustBackup(t, target.svc.resolveRoots(ctx, operation, pkg.Manifest.Kind, idx.roots))
	mustBackup(t, target.svc.prepareReferences(ctx, pkg.Manifest.Kind, &idx))
	calls := 0
	client.Now = func() time.Time {
		calls++
		if calls == 1 {
			return end.Add(-time.Nanosecond)
		}
		return end
	}
	err = target.svc.importLogical(ctx, &operation, pkg, &idx, client)
	mustBackup(t, pkg.Close())
	var denied *domain.Error
	if !errors.As(err, &denied) || denied.Code != "RESTORE_LICENSE_REQUIRED" || calls < 2 {
		t.Fatalf("import should roll back when grace ends before commit: %d %v", calls, err)
	}
	var count int
	mustBackup(t, target.db.Reader.QueryRow("SELECT count(*) FROM documents").Scan(&count))
	if count != 0 || operation.RecoveryUser != "" {
		t.Fatal("expired import partially committed")
	}
	mustBackup(t, target.db.Reader.QueryRow("SELECT count(*) FROM users WHERE id=?", target.admin).Scan(&count))
	if count != 1 {
		t.Fatal("expired import changed the destination's administrator")
	}
	now = end
	client.Now = func() time.Time { return now }
	mustBackup(t, target.svc.ApplyPending(ctx, client))
	pending, err := target.svc.Get(operation.ID)
	mustBackup(t, err)
	if pending.State != "pending_restart" {
		t.Fatal("expired restore should still be pending", pending.State)
	}
	claims.Revision++
	claims.IssuedAt = now.Format(time.RFC3339)
	expiration = now.AddDate(0, 1, 0).Format(time.RFC3339)
	importLicense()
	mustBackup(t, target.svc.ApplyPending(ctx, client))
	complete, err := target.svc.Get(operation.ID)
	mustBackup(t, err)
	if complete.State != "complete" || !strings.HasPrefix(complete.RecoveryUser, "restore_") {
		t.Fatal("renewal did not permit pending restoration", complete.State, complete.Error)
	}
	after, err := libraries.InspectRestoreFile(original)
	mustBackup(t, err)
	contents, err := os.ReadFile(original)
	mustBackup(t, err)
	if after != identity || domain.Digest(string(contents)) != hash {
		t.Fatal("restore touched the source original")
	}
}
