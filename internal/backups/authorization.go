package backups

import (
	"context"
	"database/sql"
	"errors"

	"gestor-documental/internal/domain"
	"gestor-documental/internal/storage"
)

func restoreAuthority(ctx context.Context, db storage.Querier, actor string, lock bool) (display, hash string, err error) {
	query := `SELECT u.display_name,u.password_hash FROM users u
	 JOIN global_role_assignments admin ON admin.user_id=u.id AND admin.role_id='installation_admin'
	 JOIN global_role_assignments g ON g.user_id=u.id
	 JOIN role_permissions p ON p.role_id=g.role_id AND p.permission_key='restore.manage'
	 WHERE u.id=? AND u.disabled_at IS NULL ORDER BY g.role_id LIMIT 1`
	if lock {
		query += " FOR SHARE OF u,admin,g,p"
	}
	err = db.QueryRowContext(ctx, query, actor).Scan(&display, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.Failure("RESTORE_ADMIN_REQUIRED", "La restauración requiere autorización vigente del administrador que la confirmó.", 403)
	}
	return
}
