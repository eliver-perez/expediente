package audit

import "gestor-documental/internal/domain"

// Both audit views bind these rights before selecting or filtering any row.
const RightsSQL = ` CROSS JOIN (SELECT ?::text AS user_id, ?::boolean AS global_audit, ?::boolean AS global_paths) rights `

func RightsArgs(principal domain.Principal) []any {
	return []any{principal.User.ID, principal.Can("audit.read_global"), principal.Can("storage.view_paths")}
}

const SearchScopeSQL = `(rights.global_audit OR (
	jsonb_array_length(s.consulted_library_ids_json::jsonb)>0 AND NOT EXISTS (
		SELECT 1 FROM jsonb_array_elements_text(s.consulted_library_ids_json::jsonb) scope(library_id)
		WHERE (SELECT count(DISTINCT p.permission_key)
			FROM library_role_assignments a JOIN role_permissions p USING(role_id)
			WHERE a.user_id=rights.user_id AND a.library_id=scope.library_id
				AND p.permission_key IN ('audit.read_library','audit.search_details')) <> 2)))`

func ViewPathsSQL(libraryColumn string) string {
	return `(rights.global_paths OR EXISTS (
		SELECT 1 FROM library_role_assignments a JOIN role_permissions p USING(role_id)
		WHERE a.user_id=rights.user_id AND a.library_id=` + libraryColumn + ` AND p.permission_key='storage.view_paths'))`
}

const SearchRootJoinSQL = ` LEFT JOIN storage_roots search_root ON search_root.id=coalesce(
	nullif(s.applied_filters_json::jsonb #>> '{root_id}',''),
	(SELECT root_id FROM logical_folder_views WHERE id=s.applied_filters_json::jsonb #>> '{view_id}')) `

func SearchFiltersSQL() string {
	return `CASE WHEN ` + ViewPathsSQL("search_root.library_id") + ` THEN s.applied_filters_json::jsonb
		ELSE s.applied_filters_json::jsonb - 'prefix' END`
}

func SearchRootPathSQL() string {
	return `CASE WHEN ` + ViewPathsSQL("search_root.library_id") + ` THEN search_root.canonical_path END`
}
