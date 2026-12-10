//go:build development

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"gestor-documental/internal/backups"
)

func backupHTTP(t *testing.T) (httpFixture, *backups.Service) {
	t.Helper()
	f := newHTTPFixture(t)
	s, err := backups.New(f.service.Database, f.service.Config)
	if err != nil {
		t.Fatal(err)
	}
	f.handler = f.server.WithBackups(s).Handler()
	return f, s
}

func waitHTTPBackup(t *testing.T, s *backups.Service, id, state string) backups.Operation {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		op, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if op.State == state {
			return op
		}
		if op.State == "failed" || op.State == "attention" {
			t.Fatal(op.Error)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("operation did not reach", state)
	return backups.Operation{}
}

func TestAID16BackupAuditingIsRequiredAndCorrelated(t *testing.T) {
	f, s := backupHTTP(t)
	db := f.service.Database
	cookie, login := f.login(t, "admin", testPassword)
	_, err := db.Writer.Exec(`CREATE FUNCTION qa_reject_backup_event() RETURNS trigger LANGUAGE plpgsql AS $$
	 BEGIN RAISE EXCEPTION 'synthetic audit write failure'; END $$;
	 CREATE TRIGGER qa_reject_backup_event BEFORE INSERT ON audit_events
	 FOR EACH ROW WHEN (NEW.event_type='backup.generation_started') EXECUTE FUNCTION qa_reject_backup_event()`)
	if err != nil {
		t.Fatal(err)
	}
	response := f.request("POST", "/backups", `{"kind":"basic"}`, cookie, login.CSRFToken)
	if response.Code < 400 {
		t.Fatal("generation started without a durable event", response.Code)
	}
	if items, err := s.List(); err != nil || len(items) != 0 {
		t.Fatal("unaudited generation was queued", err, items)
	}
	if _, err = db.Writer.Exec("DROP TRIGGER qa_reject_backup_event ON audit_events"); err != nil {
		t.Fatal(err)
	}
	response = f.request("POST", "/backups", `{"kind":"basic"}`, cookie, login.CSRFToken)
	if response.Code != 202 {
		t.Fatal(response.Code, response.Body.String())
	}
	var op backups.Operation
	if err = json.Unmarshal(response.Body.Bytes(), &op); err != nil {
		t.Fatal(err)
	}
	waitHTTPBackup(t, s, op.ID, "complete")
	assertEvents := func(requestID string, want int) {
		t.Helper()
		var count int
		err := db.Reader.QueryRow("SELECT count(*) FROM audit_events WHERE request_id=? AND observed_ip='192.0.2.4' AND actor_user_id=? AND details_json::jsonb #>> '{operation_id}'=?", requestID, login.User.ID, op.ID).Scan(&count)
		if err != nil || count != want {
			t.Fatal("missing correlated audit records", count, want, err)
		}
	}
	assertEvents(response.Header().Get("X-Request-ID"), 2)
	if _, err = db.Writer.Exec(`CREATE TRIGGER qa_reject_backup_event BEFORE INSERT ON audit_events
	 FOR EACH ROW WHEN (NEW.event_type='backup.download_started') EXECUTE FUNCTION qa_reject_backup_event()`); err != nil {
		t.Fatal(err)
	}
	response = f.request("GET", "/backups/"+op.ID+"/download", "", cookie, "")
	if response.Code < 400 || bytes.Contains(response.Body.Bytes(), []byte("AIDEXBK1")) || response.Header().Get("Content-Disposition") != "" {
		t.Fatal("backup bytes were sent without download audit", response.Code)
	}
	assertEvents(response.Header().Get("X-Request-ID"), 0)
	if _, err = db.Writer.Exec("DROP TRIGGER qa_reject_backup_event ON audit_events"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Writer.Exec(`CREATE TRIGGER qa_reject_backup_event BEFORE INSERT ON audit_events
	 FOR EACH ROW WHEN (NEW.event_type='backup.download_finished') EXECUTE FUNCTION qa_reject_backup_event()`); err != nil {
		t.Fatal(err)
	}
	response = f.request("GET", "/backups/"+op.ID+"/download", "", cookie, "")
	if response.Code != 200 || !bytes.HasPrefix(response.Body.Bytes(), []byte("AIDEXBK1")) {
		t.Fatal(response.Code)
	}
	assertEvents(response.Header().Get("X-Request-ID"), 2)
	if _, err = db.Writer.Exec("DROP TRIGGER qa_reject_backup_event ON audit_events"); err != nil {
		t.Fatal(err)
	}
	if _, err = backups.New(db, f.service.Config); err != nil {
		t.Fatal(err)
	}
	assertEvents(response.Header().Get("X-Request-ID"), 3)
	var outcome, bytesWritten string
	if err = db.Reader.QueryRow(`SELECT details_json::jsonb #>> '{outcome}',details_json::jsonb #>> '{bytes}' FROM audit_events WHERE request_id=? AND event_type='backup.download_finished'`, response.Header().Get("X-Request-ID")).Scan(&outcome, &bytesWritten); err != nil || outcome != "completed" || bytesWritten == "0" {
		t.Fatal(outcome, bytesWritten, err)
	}
}

type delayedBackupWriter struct{ http.ResponseWriter }

func (w delayedBackupWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w delayedBackupWriter) Write(p []byte) (int, error) {
	time.Sleep(250 * time.Millisecond)
	return w.ResponseWriter.Write(p)
}

func TestAID23SlowTransferAndAsynchronousInspection(t *testing.T) {
	f, s := backupHTTP(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cookie, session := f.login(t, "admin", testPassword)
	op, err := s.Start("basic", "synthetic-password", session.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitHTTPBackup(t, s, op.ID, "complete")
	path, err := s.Path(op.ID)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/download") {
			w = delayedBackupWriter{w}
		}
		f.handler.ServeHTTP(w, r)
	}))
	server.Config.ReadTimeout = 150 * time.Millisecond
	server.Config.WriteTimeout = 150 * time.Millisecond
	server.Start()
	defer server.Close()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/v1/backups/"+op.ID+"/download", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "127.0.0.1:8090"
	req.AddCookie(cookie)
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	downloaded, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || !bytes.Equal(content, downloaded) {
		t.Fatal("slow download", response.StatusCode, len(downloaded), err)
	}

	reader, writer := io.Pipe()
	mp := multipart.NewWriter(writer)
	go func() {
		err := mp.WriteField("password", "synthetic-password")
		if err == nil {
			var body io.Writer
			body, err = mp.CreateFormFile("file", "backup.aidexbak")
			if err == nil {
				_, err = body.Write(content[:len(content)/2])
			}
			if err == nil {
				time.Sleep(350 * time.Millisecond)
				_, err = body.Write(content[len(content)/2:])
			}
		}
		if err == nil {
			err = mp.Close()
		}
		writer.CloseWithError(err)
	}()
	defer reader.Close()
	req, err = http.NewRequestWithContext(ctx, "POST", server.URL+"/api/v1/restores/inspect", reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "127.0.0.1:8090"
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", session.CSRFToken)
	req.Header.Set("Origin", f.service.Config.PublicURL)
	req.Header.Set("Content-Type", mp.FormDataContentType())
	response, err = server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 202 {
		t.Fatal("slow upload", response.StatusCode, string(body), err)
	}
	var inspection backups.Operation
	if err = json.Unmarshal(body, &inspection); err != nil || inspection.State != "inspecting" || inspection.Manifest != nil {
		t.Fatal("receipt must precede verification", inspection, err)
	}
	waitHTTPBackup(t, s, inspection.ID, "inspected")
	var count int
	err = f.service.Database.Reader.QueryRow(`SELECT count(*) FROM audit_events WHERE request_id=? AND observed_ip='127.0.0.1' AND event_type IN ('backup.inspection_started','backup.inspected')`, response.Header.Get("X-Request-ID")).Scan(&count)
	if err != nil || count != 2 {
		t.Fatal("inspection audit", count, err)
	}
	result := f.request("POST", "/restores/"+inspection.ID+"/discard", "", cookie, session.CSRFToken)
	if result.Code != 200 {
		t.Fatal(result.Code, result.Body.String())
	}
	waitHTTPBackup(t, s, inspection.ID, "cancelled")
}
