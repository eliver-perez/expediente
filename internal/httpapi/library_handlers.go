package httpapi

import (
	"mime"
	"net/http"
	"strconv"
	"strings"

	"gestor-documental/internal/domain"
	"gestor-documental/internal/libraries"
	"gestor-documental/internal/licensing"
)

func (server *Server) libraryRoutes(mux *http.ServeMux) {
	server.organizationRoutes(mux)
	server.workflowRoutes(mux)
	for route, handler := range map[string]authorizedHandler{
		"GET /api/v1/libraries/{library}/file-skips":           server.processingTable,
		"GET /api/v1/libraries/{library}/job-history":          server.processingTable,
		"GET /api/v1/deletions":                                server.deletionList,
		"GET /api/v1/deletions/{operation}":                    server.entityDeletion,
		"GET /api/v1/deletions/{operation}/manifest":           server.deletionManifest,
		"GET /api/v1/libraries/{library}/file-settings":        server.fileConfiguration,
		"GET /api/v1/libraries/{library}":                      server.getLibrary,
		"GET /api/v1/jobs/{job}":                               server.getJob,
		"POST /api/v1/storage/path-inspections":                server.inspectPath,
		"GET /api/v1/libraries/{library}/folders":              server.libraryFolders,
		"GET /api/v1/search-events":                            server.searchEvents,
		"GET /api/v1/libraries/{library}/member-candidates":    server.memberCandidates,
		"GET /api/v1/libraries":                                server.listLibraries,
		"GET /api/v1/libraries/{library}/members":              server.libraryMembers,
		"GET /api/v1/libraries/{library}/roots":                server.libraryRoots,
		"GET /api/v1/libraries/{library}/folder-views":         server.libraryViews,
		"GET /api/v1/libraries/{library}/explorer":             server.explorer,
		"POST /api/v1/search":                                  server.search,
		"GET /api/v1/documents/{document}":                     server.document,
		"GET /api/v1/documents/{document}/content":             server.documentContent,
		"GET /api/v1/documents/{document}/download":            server.documentContent,
		"GET /api/v1/documents/{document}/pages/{page}/text":   server.documentText,
		"GET /api/v1/documents/{document}/history":             server.documentHistory,
		"GET /api/v1/libraries/{library}/processing":           server.processing,
		"GET /api/v1/libraries/{library}/processing/stats":     server.processingStats,
		"GET /api/v1/libraries/{library}/duplicates":           server.duplicateGroups,
		"GET /api/v1/libraries/{library}/duplicates/{hash}":    server.duplicateDocuments,
		"GET /api/v1/libraries/{library}/jobs":                 server.libraryJobs,
		"GET /api/v1/notifications":                            server.notifications,
		"GET /api/v1/libraries/{library}/audit-events":         server.auditList,
		"GET /api/v1/libraries/{library}/audit-options":        server.auditOptions,
		"GET /api/v1/libraries/{library}/audit-events/{event}": server.auditDetail,
	} {
		mux.HandleFunc(route, server.protected("", licensing.ReadDocuments, handler))
	}
	for route, handler := range map[string]authorizedHandler{
		"POST /api/v1/libraries/{library}/archive":             server.libraryLifecycle,
		"POST /api/v1/libraries/{library}/restore":             server.libraryLifecycle,
		"PUT /api/v1/libraries/{library}/managed-destination":  server.managedDestination,
		"POST /api/v1/roots/{root}/resume":                     server.resumeRoot,
		"POST /api/v1/libraries/{library}/deletion-plans":      server.planEntityDeletion,
		"POST /api/v1/roots/{root}/deletion-plans":             server.planEntityDeletion,
		"POST /api/v1/deletions/{operation}/confirm":           server.entityDeletion,
		"POST /api/v1/deletions/{operation}/retry":             server.entityDeletion,
		"PUT /api/v1/libraries/{library}/file-settings":        server.fileConfiguration,
		"POST /api/v1/libraries":                               server.createLibrary,
		"PATCH /api/v1/libraries/{library}":                    server.updateLibrary,
		"PUT /api/v1/libraries/{library}/members/{user}":       server.setLibraryMember,
		"POST /api/v1/libraries/{library}/root-plans":          server.planRoot,
		"POST /api/v1/libraries/{library}/roots":               server.confirmRoot,
		"POST /api/v1/libraries/{library}/root-consolidations": server.confirmRoot,
		"PATCH /api/v1/roots/{root}":                           server.configureRoot,
		"POST /api/v1/roots/{root}/retirement-plans":           server.retirementPlan,
		"POST /api/v1/roots/{root}/retire":                     server.retireRoot,
		"POST /api/v1/libraries/{library}/folder-views":        server.addView,
		"POST /api/v1/libraries/{library}/verify":              server.verifyLibrary,
		"POST /api/v1/documents/{document}/reindex":            server.reindexDocument,
		"POST /api/v1/documents/{document}/remove-index":       server.removeDocumentIndex,
		"POST /api/v1/jobs/{job}/cancel":                       server.cancelJob,
		"POST /api/v1/jobs/{job}/pause":                        server.pauseJob,
		"POST /api/v1/roots/{root}/retry-errors":               server.retryScanErrors,
		"POST /api/v1/jobs/{job}/retry":                        server.retryJob,
		"POST /api/v1/notifications/{notice}/acknowledge":      server.acknowledgeNotice,
	} {
		mux.HandleFunc(route, server.protected("", licensing.WriteDocuments, handler))
	}
}
func (server *Server) libraryResult(writer http.ResponseWriter, request *http.Request, status int, result any, err error) {
	if err != nil {
		server.fail(writer, request, err)
		return
	}
	if status == 204 {
		writer.WriteHeader(204)
		return
	}
	writeJSON(writer, status, result)
}
func (server *Server) listLibraries(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	items, err := server.libraries.ListLibraries(request.Context(), principal, request.URL.Query().Get("archived") == "true")
	server.libraryResult(writer, request, 200, map[string]any{"items": items}, err)
}
func (server *Server) createLibrary(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Mode        string `json:"mode"`
		Manager     string `json:"manager_user_id"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	identifier, err := server.libraries.CreateWithDescription(request.Context(), principal, input.Name, input.Description, input.Mode, principal.User.ID, request.Header.Get("Idempotency-Key"), metadata(request))
	server.libraryResult(writer, request, 201, map[string]string{"id": identifier}, err)
}
func (server *Server) updateLibrary(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input struct {
		Name        string              `json:"name"`
		Description *string             `json:"description"`
		Languages   string              `json:"ocr_languages"`
		Mode        string              `json:"mode"`
		Settings    *libraries.Settings `json:"settings"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	revision, err := expectedRevision(request)
	if err != nil {
		server.fail(writer, request, err)
		return
	}
	err = server.libraries.UpdateConfigurationWithDescription(request.Context(), principal, request.PathValue("library"), input.Name, input.Description, input.Languages, input.Mode, input.Settings, revision, metadata(request))
	server.libraryResult(writer, request, 204, nil, err)
}
func (server *Server) libraryMembers(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	items, err := server.libraries.Members(request.Context(), principal, request.PathValue("library"))
	server.libraryResult(writer, request, 200, map[string]any{"items": items}, err)
}
func (server *Server) setLibraryMember(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input struct {
		Roles []string `json:"role_ids"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	err := server.libraries.SetMember(request.Context(), principal, request.PathValue("library"), request.PathValue("user"), input.Roles, metadata(request))
	server.libraryResult(writer, request, 204, nil, err)
}
func (server *Server) planRoot(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input struct {
		Path   string `json:"server_path"`
		Source string `json:"storage_source"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	if input.Source != "" && input.Source != "linked" && input.Source != "managed" {
		server.fail(writer, request, domain.Failure("INVALID_REQUEST", "Selecciona un origen válido.", 422))
		return
	}
	if input.Source == "" {
		input.Source = "linked"
	}
	result, err := server.libraries.PlanStorageRoot(request.Context(), principal, request.PathValue("library"), input.Path, input.Source, metadata(request))
	server.libraryResult(writer, request, 201, result, err)
}
func (server *Server) confirmRoot(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input struct {
		Plan     string `json:"plan_id"`
		Revision int64  `json:"expected_configuration_revision"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	identifier, err := server.libraries.ConfirmRoot(request.Context(), principal, request.PathValue("library"), input.Plan, input.Revision, strings.HasSuffix(request.URL.Path, "root-consolidations"), metadata(request))
	server.libraryResult(writer, request, 202, map[string]string{"root_id": identifier}, err)
}
func (server *Server) libraryRoots(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	items, err := server.libraries.Roots(request.Context(), principal, request.PathValue("library"))
	server.libraryResult(writer, request, 200, map[string]any{"items": items}, err)
}
func (server *Server) configureRoot(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input struct {
		Enabled  bool `json:"enabled"`
		Interval int  `json:"reconcile_interval_seconds"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	revision, err := expectedRevision(request)
	if err != nil {
		server.fail(writer, request, err)
		return
	}
	err = server.libraries.ConfigureRoot(request.Context(), principal, request.PathValue("root"), input.Enabled, input.Interval, revision, metadata(request))
	server.libraryResult(writer, request, 204, nil, err)
}
func (server *Server) retirementPlan(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	result, err := server.libraries.RetirementPlan(request.Context(), principal, request.PathValue("root"))
	server.libraryResult(writer, request, 201, result, err)
}
func (server *Server) retireRoot(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input struct {
		Plan   string `json:"plan_id"`
		Policy string `json:"reference_policy"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	err := server.libraries.Retire(request.Context(), principal, request.PathValue("root"), input.Plan, input.Policy, metadata(request))
	server.libraryResult(writer, request, 204, nil, err)
}
func (server *Server) libraryViews(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	items, err := server.libraries.Views(request.Context(), principal, request.PathValue("library"))
	server.libraryResult(writer, request, 200, map[string]any{"items": items}, err)
}
func (server *Server) addView(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input struct {
		Root   string `json:"root_id"`
		Prefix string `json:"relative_prefix"`
		Name   string `json:"name"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	identifier, err := server.libraries.AddView(request.Context(), principal, request.PathValue("library"), input.Root, input.Prefix, input.Name, metadata(request))
	server.libraryResult(writer, request, 201, map[string]string{"id": identifier}, err)
}
func (server *Server) verifyLibrary(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input struct {
		Root string `json:"root_id"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	err := server.libraries.Verify(request.Context(), principal, request.PathValue("library"), input.Root, metadata(request))
	server.libraryResult(writer, request, 202, map[string]string{"status": "queued"}, err)
}
func (server *Server) search(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input libraries.SearchInput
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	result, err := server.libraries.Search(request.Context(), principal, input, metadata(request), true)
	server.libraryResult(writer, request, 200, result, err)
}
func (server *Server) explorer(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	query := request.URL.Query()
	limit := 50
	if value := query.Get("limit"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			server.fail(writer, request, domain.Failure("INVALID_REQUEST", "Límite inválido.", 422))
			return
		}
		limit = parsed
	}
	input := libraries.SearchInput{Query: query.Get("q"), Type: query.Get("search_type"), Libraries: []string{request.PathValue("library")}, Limit: limit, Cursor: query.Get("cursor"), SkipCount: query.Get("include_total") == "false", Filters: libraries.Filters{Classification: query.Get("classification_status"), Format: query.Get("format"), DirectChildren: query.Get("direct_children") == "true", RootID: query.Get("root_id"), ViewID: query.Get("view_id"), Prefix: query.Get("prefix"), Availability: query.Get("availability"), CaseID: query.Get("case_id"), CategoryID: query.Get("category_id"), TypeID: query.Get("document_type_id"), Exercise: query.Get("exercise"), Source: query.Get("storage_source"), Unassigned: query.Get("unassigned") == "true"}}
	result, err := server.libraries.Search(request.Context(), principal, input, metadata(request), input.Query != "")
	server.libraryResult(writer, request, 200, result, err)
}
func (server *Server) document(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	result, err := server.libraries.Document(request.Context(), principal, request.PathValue("document"))
	server.libraryResult(writer, request, 200, result, err)
}
func (server *Server) documentContent(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	download := strings.HasSuffix(request.URL.Path, "/download")
	file, document, err := server.libraries.OpenDocument(request.Context(), principal, request.PathValue("document"), download, metadata(request))
	if err != nil {
		server.fail(writer, request, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		server.fail(writer, request, err)
		return
	}
	disposition := "inline"
	if download {
		disposition = "attachment"
	}
	writer.Header().Set("Content-Type", document.MIME)
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": document.Filename}))
	writer.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; frame-ancestors 'self'")
	writer.Header().Set("X-Frame-Options", "SAMEORIGIN")
	http.ServeContent(writer, request, document.Filename, info.ModTime(), file)
}
func (server *Server) documentText(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	number, err := strconv.Atoi(request.PathValue("page"))
	if err != nil || number < 1 {
		server.fail(writer, request, domain.Failure("INVALID_REQUEST", "Página inválida.", 422))
		return
	}
	result, err := server.libraries.Page(request.Context(), principal, request.PathValue("document"), number)
	server.libraryResult(writer, request, 200, result, err)
}
func (server *Server) documentHistory(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	items, err := server.libraries.Events(request.Context(), principal, "", request.PathValue("document"), request.URL.Query().Get("cursor"))
	server.libraryResult(writer, request, 200, items, err)
}
func (server *Server) removeDocumentIndex(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input struct {
		Reason string `json:"reason"`
		CaseID string `json:"expected_case_id"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	revision, err := expectedRevision(request)
	if err != nil {
		server.fail(writer, request, err)
		return
	}
	err = server.libraries.RemoveIndexConfirmed(request.Context(), principal, request.PathValue("document"), input.Reason, input.CaseID, revision, metadata(request))
	server.libraryResult(writer, request, 204, nil, err)
}
func (server *Server) duplicates(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	items, err := server.libraries.Duplicates(request.Context(), principal, request.PathValue("library"))
	server.libraryResult(writer, request, 200, map[string]any{"items": items}, err)
}
func (server *Server) libraryJobs(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	items, err := server.libraries.Jobs(request.Context(), principal, request.PathValue("library"), request.URL.Query().Get("cursor"))
	server.libraryResult(writer, request, 200, items, err)
}
func (server *Server) retryJob(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	identifier, err := server.libraries.Retry(request.Context(), principal, request.PathValue("job"), input.Reason, metadata(request))
	server.libraryResult(writer, request, 202, map[string]string{"id": identifier}, err)
}
func (server *Server) notifications(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	items, err := server.libraries.Notifications(request.Context(), principal)
	server.libraryResult(writer, request, 200, map[string]any{"items": items}, err)
}
func (server *Server) acknowledgeNotice(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	err := server.libraries.Acknowledge(request.Context(), principal, request.PathValue("notice"))
	server.libraryResult(writer, request, 204, nil, err)
}
func (server *Server) libraryEvents(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	items, err := server.libraries.Events(request.Context(), principal, request.PathValue("library"), "", request.URL.Query().Get("cursor"))
	server.libraryResult(writer, request, 200, items, err)
}

func (server *Server) searchEvents(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	items, next, err := server.libraries.SearchEvents(request.Context(), principal, request.URL.Query().Get("cursor"))
	server.libraryResult(writer, request, 200, map[string]any{"items": items, "next_cursor": next}, err)
}
func (server *Server) memberCandidates(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	items, err := server.libraries.Candidates(request.Context(), principal, request.PathValue("library"), request.URL.Query().Get("q"))
	server.libraryResult(writer, request, 200, map[string]any{"items": items}, err)
}

func (server *Server) libraryFolders(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	query := request.URL.Query()
	items, next, err := server.libraries.Folders(request.Context(), principal, request.PathValue("library"), query.Get("root_id"), query.Get("view_id"), query.Get("prefix"), query.Get("cursor"))
	server.libraryResult(writer, request, 200, map[string]any{"items": items, "next_cursor": next}, err)
}

func (server *Server) getLibrary(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	items, err := server.libraries.Libraries(request.Context(), principal)
	if err != nil {
		server.fail(writer, request, err)
		return
	}
	for _, library := range items {
		if library.ID == request.PathValue("library") {
			writeJSON(writer, 200, library)
			return
		}
	}
	server.fail(writer, request, domain.Failure("NOT_FOUND", "No se encontró la biblioteca.", 404))
}
func (server *Server) getJob(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	job, err := server.libraries.Job(request.Context(), principal, request.PathValue("job"))
	server.libraryResult(writer, request, 200, job, err)
}
func (server *Server) inspectPath(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	var input struct {
		Library string `json:"library_id"`
		Path    string `json:"server_path"`
		Source  string `json:"storage_source"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		server.fail(writer, request, err)
		return
	}
	if input.Source != "linked" && input.Source != "managed" {
		server.fail(writer, request, domain.Failure("INVALID_REQUEST", "Selecciona almacenamiento vinculado o administrado.", 422))
		return
	}
	result, err := server.libraries.PlanStorageRoot(request.Context(), principal, input.Library, input.Path, input.Source, metadata(request))
	server.libraryResult(writer, request, 200, result, err)
}

func (server *Server) processing(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	var report libraries.ProcessingReport
	var err error
	if r.URL.Query().Get("view") == "activity" {
		report, err = server.libraries.ProcessingActivity(r.Context(), p, r.PathValue("library"))
	} else {
		report, err = server.libraries.Processing(r.Context(), p, r.PathValue("library"))
	}
	if err != nil {
		server.fail(w, r, err)
		return
	}
	writeJSON(w, 200, report)
}
func (server *Server) processingStats(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	report, err := server.libraries.ProcessingStatistics(r.Context(), p, r.PathValue("library"))
	server.libraryResult(w, r, 200, report, err)
}
func (server *Server) cancelJob(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	err := server.libraries.CancelJob(r.Context(), p, r.PathValue("job"), metadata(r))
	if err != nil {
		server.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func (server *Server) pauseJob(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	err := server.libraries.PauseJob(r.Context(), p, r.PathValue("job"), metadata(r))
	if err != nil {
		server.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func (server *Server) retryScanErrors(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	err := server.libraries.RetryScanErrors(r.Context(), p, r.PathValue("root"), metadata(r))
	if err != nil {
		server.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (server *Server) duplicateGroups(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	result, err := server.libraries.DuplicateGroups(r.Context(), p, r.PathValue("library"), r.URL.Query().Get("cursor"))
	if err != nil {
		server.fail(w, r, err)
		return
	}
	writeJSON(w, 200, result)
}
func (server *Server) duplicateDocuments(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	result, err := server.libraries.DuplicateDocuments(r.Context(), p, r.PathValue("library"), r.PathValue("hash"), r.URL.Query().Get("cursor"))
	if err != nil {
		server.fail(w, r, err)
		return
	}
	writeJSON(w, 200, result)
}

func (server *Server) reindexDocument(writer http.ResponseWriter, request *http.Request, principal domain.Principal) {
	identifier, err := server.libraries.ReindexDocument(request.Context(), principal, request.PathValue("document"), request.Header.Get("Idempotency-Key"), metadata(request))
	server.libraryResult(writer, request, 202, map[string]string{"id": identifier}, err)
}

func (server *Server) managedDestination(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	var input struct {
		RootID string `json:"root_id"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		server.fail(w, r, err)
		return
	}
	revision, err := expectedRevision(r)
	if err != nil {
		server.fail(w, r, err)
		return
	}
	err = server.libraries.SetManagedDestination(r.Context(), p, r.PathValue("library"), input.RootID, revision, metadata(r))
	server.libraryResult(w, r, 204, nil, err)
}
