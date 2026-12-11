package httpapi

import (
	"encoding/json"
	"gestor-documental/internal/audit"
	"gestor-documental/internal/domain"
	"net/http"
	"strings"
)

var auditTable = `(SELECT a.id,a.occurred_at,a.actor_kind,a.actor_user_id,a.session_id,a.observed_ip,a.request_id,a.event_type,a.library_id,a.document_id,
coalesce(u.display_name,CASE a.actor_kind WHEN 'system' THEN 'Sistema' WHEN 'anonymous' THEN 'Sin sesión' ELSE 'Usuario retirado' END) AS actor_name,
coalesce(b.name,'') AS library_name,coalesce(nullif(d.title,''),d.original_filename,'') AS document_name,
(CASE WHEN ` + audit.ViewPathsSQL("a.library_id") + ` THEN a.details_json::jsonb ELSE a.details_json::jsonb
 - ARRAY['path','canonical_path','server_path','relative_path','locations','paths','root_path','destination','prefix']
 - CASE WHEN a.event_type LIKE 'root.deletion_%' THEN 'name' ELSE '' END END)::text AS details_json,
CASE WHEN ` + audit.SearchScopeSQL + ` THEN s.consulted_library_ids_json::jsonb END AS audited_libraries,
CASE WHEN s.event_id IS NOT NULL AND ` + audit.SearchScopeSQL + ` THEN json_build_object('query',s.exact_query_text,'type',s.search_type,
'libraries',(SELECT json_agg(coalesce(lb.name,'Biblioteca no disponible')) FROM json_array_elements_text(s.consulted_library_ids_json::json) AS scope(value) LEFT JOIN libraries lb ON lb.id=scope.value),
'filters',` + audit.SearchFiltersSQL() + `,'category',(SELECT name FROM categories WHERE id=(s.applied_filters_json::jsonb #>> '{category_id}')),
'document_type',(SELECT name FROM document_types WHERE id=(s.applied_filters_json::jsonb #>> '{document_type_id}')),
'case_name',(SELECT identifier FROM cases WHERE id=(s.applied_filters_json::jsonb #>> '{case_id}')),
'root',` + audit.SearchRootPathSQL() + `,'view',(SELECT name FROM logical_folder_views WHERE id=(s.applied_filters_json::jsonb #>> '{view_id}'))) END AS search_details_json
FROM audit_events a LEFT JOIN users u ON u.id=a.actor_user_id LEFT JOIN libraries b ON b.id=a.library_id
LEFT JOIN documents d ON d.id=a.document_id LEFT JOIN search_audit_details s ON s.event_id=a.id
` + audit.RightsSQL + audit.SearchRootJoinSQL + `) events`

const auditColumns = "id,occurred_at,actor_kind,actor_user_id,actor_name,session_id,observed_ip,request_id,event_type,library_id,library_name,document_id,document_name,details_json,search_details_json"

func (server *Server) auditScope(r *http.Request, p domain.Principal) (string, []any, error) {
	args := audit.RightsArgs(p)
	library := r.PathValue("library")
	if library == "" {
		if !p.Can("audit.read_global") {
			return "", nil, domain.Failure("FORBIDDEN", "No tienes permiso para consultar la auditoría global.", 403)
		}
		return "1=1", args, nil
	}
	// Explicit audit access is historical and survives library archiving.
	var allowed bool
	err := server.identity.Database.Reader.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM libraries l WHERE l.id=? AND
		(? OR EXISTS(SELECT 1 FROM library_role_assignments a JOIN role_permissions p USING(role_id)
		WHERE a.library_id=l.id AND a.user_id=? AND p.permission_key='audit.read_library')))`, library, p.Can("audit.read_global"), p.User.ID).Scan(&allowed)
	if err != nil {
		return "", nil, err
	}
	if !allowed {
		return "", nil, domain.Failure("NOT_FOUND", "No se encontró la biblioteca.", 404)
	}
	return "(library_id=? OR audited_libraries @> jsonb_build_array(?::text))", append(args, library, library), nil
}
func (server *Server) auditList(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	where, args, err := server.auditScope(r, p)
	if err != nil {
		server.fail(w, r, err)
		return
	}
	for _, field := range []string{"event_type", "actor_user_id", "actor_kind"} {
		if value := r.URL.Query().Get(field); value != "" {
			where += " AND " + field + "=?"
			args = append(args, value)
		}
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(query) > 200 {
		server.fail(w, r, domain.Failure("INVALID_REQUEST", "La búsqueda admite hasta 200 caracteres.", 400))
		return
	}
	if query != "" {
		where += " AND (strpos(lower(event_type),lower(?))>0 OR strpos(lower(actor_name),lower(?))>0 OR strpos(lower(details_json),lower(?))>0 OR strpos(lower(coalesce(document_id,'')),lower(?))>0 OR strpos(lower(coalesce(search_details_json::text,'')),lower(?))>0)"
		args = append(args, query, query, query, query, query)
	}
	dates, values, err := dateFilters(r, "occurred_at")
	if err != nil {
		server.fail(w, r, err)
		return
	}
	where += dates
	args = append(args, values...)
	column := "occurred_at"
	switch r.URL.Query().Get("sort") {
	case "actor":
		column = "actor_name"
	case "event":
		column = "event_type"
	case "", "date":
	default:
		server.fail(w, r, domain.Failure("INVALID_REQUEST", "Orden no válido.", 400))
		return
	}
	result, err := server.readPage(r, p, auditColumns, auditTable, column, where, args)
	if err != nil {
		server.fail(w, r, err)
		return
	}
	writeJSON(w, 200, result)
}
func (server *Server) auditOptions(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	where, args, err := server.auditScope(r, p)
	if err != nil {
		server.fail(w, r, err)
		return
	}
	rows, err := server.identity.Database.Reader.QueryContext(r.Context(), "SELECT DISTINCT event_type FROM "+auditTable+" WHERE "+where+" ORDER BY event_type", args...)
	if err != nil {
		server.fail(w, r, err)
		return
	}
	types, err := readMaps(rows)
	if err != nil {
		server.fail(w, r, err)
		return
	}
	rows, err = server.identity.Database.Reader.QueryContext(r.Context(), "SELECT DISTINCT actor_user_id AS id,actor_name AS name FROM "+auditTable+" WHERE "+where+" AND actor_user_id IS NOT NULL ORDER BY actor_name", args...)
	if err != nil {
		server.fail(w, r, err)
		return
	}
	users, err := readMaps(rows)
	if err != nil {
		server.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"types": types, "users": users})
}
func (server *Server) auditDetail(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	where, args, err := server.auditScope(r, p)
	if err != nil {
		server.fail(w, r, err)
		return
	}
	id := r.PathValue("event")
	if id == "" {
		id = r.PathValue("id")
	}
	args = append(args, id)
	rows, err := server.identity.Database.Reader.QueryContext(r.Context(), "SELECT "+auditColumns+" FROM "+auditTable+" WHERE "+where+" AND id=?", args...)
	if err != nil {
		server.fail(w, r, err)
		return
	}
	items, err := readMaps(rows)
	if err != nil {
		server.fail(w, r, err)
		return
	}
	if len(items) == 0 {
		server.fail(w, r, domain.Failure("NOT_FOUND", "Evento no encontrado.", 404))
		return
	}
	var details any
	err = json.Unmarshal([]byte(items[0]["details_json"].(string)), &details)
	if err != nil {
		server.fail(w, r, err)
		return
	}
	delete(items[0], "details_json")
	items[0]["details"] = details
	writeJSON(w, 200, items[0])
}
