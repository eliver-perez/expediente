package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gestor-documental/internal/backups"
	"gestor-documental/internal/domain"
	"gestor-documental/internal/licensing"
)

func (s *Server) backupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/backups", s.protected("", licensing.BackupExport, s.backupList))
	mux.HandleFunc("POST /api/v1/backups", s.protected("backup.manage", licensing.BackupExport, s.backupCreate))
	mux.HandleFunc("GET /api/v1/backups/{id}", s.protected("backup.manage", licensing.BackupExport, s.backupGet))
	mux.HandleFunc("POST /api/v1/backups/{id}/cancel", s.protected("backup.manage", licensing.BackupExport, s.backupCancel))
	mux.HandleFunc("GET /api/v1/backups/{id}/download", s.protected("backup.manage", licensing.BackupExport, s.backupDownload))
	mux.HandleFunc("POST /api/v1/restores/inspect", s.protected("restore.manage", licensing.RestoreDocuments, s.restoreInspect))
	mux.HandleFunc("POST /api/v1/restores/{id}/confirm", s.protected("restore.manage", licensing.RestoreDocuments, s.restoreConfirm))
	mux.HandleFunc("POST /api/v1/restores/{id}/retry", s.protected("restore.manage", licensing.RestoreDocuments, s.restoreRetry))
	mux.HandleFunc("POST /api/v1/restores/{id}/discard", s.protected("restore.manage", licensing.BackupExport, s.restoreDiscard))
}

func (s *Server) backupList(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	if !p.Can("backup.manage") && !p.Can("restore.manage") {
		s.fail(w, r, domain.Failure("FORBIDDEN", "No tienes permiso para consultar respaldos.", 403))
		return
	}
	if s.backups == nil {
		s.fail(w, r, domain.Failure("BACKUP_UNAVAILABLE", "Respaldos no disponibles.", 503))
		return
	}
	canRestore := p.Can("restore.manage")
	if canRestore {
		err := s.identity.License.Check(r.Context(), licensing.RestoreDocuments)
		if err != nil && !p.Can("backup.manage") {
			s.fail(w, r, err)
			return
		}
		canRestore = err == nil
	}
	items, err := s.backups.List()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	visible := items[:0]
	for _, op := range items {
		if op.Kind == "restore" && (!canRestore || op.Actor != p.User.ID) {
			continue
		}
		visible = append(visible, op)
	}
	writeJSON(w, 200, map[string]any{"items": visible})
}
func (s *Server) backupGet(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	op, err := s.backups.Get(r.PathValue("id"))
	if err != nil || op.Kind == "restore" && (!p.Can("restore.manage") || op.Actor != p.User.ID || s.identity.License.Check(r.Context(), licensing.RestoreDocuments) != nil) {
		s.fail(w, r, domain.Failure("BACKUP_NOT_FOUND", "No se encontró la operación.", 404))
		return
	}
	writeJSON(w, 200, op)
}
func (s *Server) backupCreate(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	var input struct {
		Kind     string `json:"kind"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.fail(w, r, err)
		return
	}
	if len(input.Password) > 4096 {
		s.fail(w, r, domain.Failure("INVALID_REQUEST", "La contraseña es demasiado larga.", 422))
		return
	}
	op, err := s.backups.Start(input.Kind, input.Password, p.User.ID, metadata(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 202, op)
}
func (s *Server) backupCancel(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	if err := s.backups.Cancel(r.PathValue("id"), p.User.ID, metadata(r)); err != nil {
		s.fail(w, r, domain.Failure("BACKUP_CONFLICT", err.Error(), 409))
		return
	}
	writeJSON(w, 202, map[string]string{"status": "cancelling"})
}
func (s *Server) backupDownload(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	pathname, err := s.backups.Path(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.Failure("BACKUP_NOT_FOUND", "El respaldo no está disponible.", 404))
		return
	}
	file, err := os.Open(pathname)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !info.Mode().IsRegular() {
		s.fail(w, r, domain.Failure("BACKUP_NOT_FOUND", "El respaldo no está disponible.", 404))
		return
	}
	finish, err := s.backups.BeginDownload(r.Context(), p.User.ID, r.PathValue("id"), r.Method, metadata(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	controller := http.NewResponseController(w)
	transfer := &backupResponse{ResponseWriter: w, deadline: controller.SetWriteDeadline, end: time.Now().Add(backupTransferLimit), ctx: r.Context()}
	defer controller.SetWriteDeadline(time.Time{})
	defer func() {
		outcome := "completed"
		switch {
		case transfer.err != nil || r.Context().Err() != nil:
			outcome = "interrupted"
		case transfer.status >= 400:
			outcome = "rejected"
		case r.Method == "HEAD" || transfer.status == 304:
			outcome = "no_body"
		default:
			if size, e := strconv.ParseInt(w.Header().Get("Content-Length"), 10, 64); e == nil && size != transfer.bytes {
				outcome = "interrupted"
			}
		}
		finish(transfer.status, transfer.bytes, outcome)
	}()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s.aidexbak\"", filepath.Base(r.PathValue("id"))))
	http.ServeContent(transfer, r, "", info.ModTime(), file)
	if transfer.err == nil {
		if err = controller.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			transfer.err = err
		}
	}
}
func (s *Server) restoreInspect(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	if s.backups == nil {
		s.fail(w, r, domain.Failure("BACKUP_UNAVAILABLE", "Restauración no disponible.", 503))
		return
	}
	controller := http.NewResponseController(w)
	defer controller.SetReadDeadline(time.Time{})
	defer controller.SetWriteDeadline(time.Time{})
	end := time.Now().Add(backupTransferLimit)
	_ = controller.SetWriteDeadline(end)
	r.Body = http.MaxBytesReader(w, r.Body, backups.MaxPackage+(1<<20))
	r.Body = &backupBody{ReadCloser: r.Body, deadline: controller.SetReadDeadline, end: end, ctx: r.Context()}
	multipart, err := r.MultipartReader()
	if err != nil {
		s.fail(w, r, domain.Failure("INVALID_REQUEST", "Adjunta un archivo de respaldo.", 400))
		return
	}
	password := ""
	part, err := multipart.NextPart()
	if err != nil {
		s.fail(w, r, domain.Failure("INVALID_REQUEST", "Falta el archivo.", 400))
		return
	}
	if part.FormName() == "password" {
		raw, e := io.ReadAll(io.LimitReader(part, 4097))
		if e != nil || len(raw) > 4096 {
			s.fail(w, r, domain.Failure("INVALID_REQUEST", "Contraseña no válida.", 422))
			return
		}
		password = string(raw)
		part, err = multipart.NextPart()
		if err != nil {
			s.fail(w, r, domain.Failure("INVALID_REQUEST", "Falta el archivo.", 400))
			return
		}
	}
	if part.FormName() != "file" {
		s.fail(w, r, domain.Failure("INVALID_REQUEST", "Falta el archivo.", 400))
		return
	}
	op, err := s.backups.StartInspection(r.Context(), part, password, p.User.ID, metadata(r))
	_ = controller.SetWriteDeadline(time.Now().Add(backupIdleTimeout))
	if err != nil {
		var failure *domain.Error
		if !errors.As(err, &failure) {
			err = domain.Failure("BACKUP_INVALID", err.Error(), 422)
		}
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 202, op)
}
func (s *Server) restoreConfirm(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	var input struct {
		Destination  string            `json:"destination"`
		Confirmation string            `json:"confirmation"`
		Mappings     map[string]string `json:"mappings"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.fail(w, r, err)
		return
	}
	if strings.TrimSpace(input.Confirmation) != "RESTAURAR" {
		s.fail(w, r, domain.Failure("RESTORE_CONFIRMATION_REQUIRED", "Confirma expresamente la restauración.", 422))
		return
	}
	op, err := s.backups.ScheduleRestoreWithMappings(r.Context(), r.PathValue("id"), strings.TrimSpace(input.Destination), input.Mappings, p.User.ID, s.identity.License, metadata(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 202, op)
}
func (s *Server) restoreDiscard(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	op, err := s.backups.Get(r.PathValue("id"))
	if err != nil || op.Actor != p.User.ID {
		s.fail(w, r, domain.Failure("BACKUP_NOT_FOUND", "No se encontró la vista previa.", 404))
		return
	}
	if err = s.backups.CancelInspection(r.Context(), op.ID, p.User.ID, metadata(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]string{"status": "cancelled"})
}
func (s *Server) restoreRetry(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	op, err := s.backups.Get(r.PathValue("id"))
	if err != nil || op.State != "attention" || op.Actor != p.User.ID {
		s.fail(w, r, domain.Failure("BACKUP_NOT_FOUND", "No se encontró una restauración reintentable.", 404))
		return
	}
	result, err := s.backups.ScheduleRestoreWithMappings(r.Context(), op.ID, op.Destination, op.Mappings, p.User.ID, s.identity.License, metadata(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 202, result)
}

const backupIdleTimeout = 2 * time.Minute
const backupTransferLimit = 72 * time.Hour

func transferDeadline(ctx context.Context, end time.Time, set func(time.Time) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !time.Now().Before(end) {
		return context.DeadlineExceeded
	}
	deadline := time.Now().Add(backupIdleTimeout)
	if end.Before(deadline) {
		deadline = end
	}
	err := set(deadline)
	if errors.Is(err, http.ErrNotSupported) {
		return nil
	}
	return err
}

type backupBody struct {
	io.ReadCloser
	deadline func(time.Time) error
	end      time.Time
	ctx      context.Context
}

func (r *backupBody) Read(p []byte) (int, error) {
	if err := transferDeadline(r.ctx, r.end, r.deadline); err != nil {
		return 0, err
	}
	return r.ReadCloser.Read(p)
}

type backupResponse struct {
	http.ResponseWriter
	deadline func(time.Time) error
	end      time.Time
	ctx      context.Context
	status   int
	bytes    int64
	err      error
}

func (w *backupResponse) WriteHeader(code int) {
	if w.status != 0 {
		return
	}
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}
func (w *backupResponse) Write(p []byte) (int, error) {
	if w.err = transferDeadline(w.ctx, w.end, w.deadline); w.err != nil {
		return 0, w.err
	}
	if w.status == 0 {
		w.WriteHeader(200)
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	w.err = err
	return n, err
}
