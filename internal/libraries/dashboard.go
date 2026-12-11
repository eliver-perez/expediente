package libraries

import (
	"context"
	"database/sql"
	"encoding/json"
	"gestor-documental/internal/domain"
	"log/slog"
	"os"
	"time"
)

// Aggregates never include names, paths or text from private documents. This
// administrative overview does not grant document access or bypass library ACLs.
const dashboardFiles = `WITH base AS (
 SELECT d.id,d.created_at,d.approval_status,f.library_id,f.storage_source,f.extraction_freshness,
 coalesce(v.document_format,'unknown') AS format,coalesce(v.sha256,'') AS hash,coalesce(v.index_block_reason,'') AS reason,
 coalesce(j.status,'') AS job_status,coalesce(e.result_code,'') AS result,
 CASE WHEN jsonb_typeof((e.summary_json)::jsonb #> '{ocr_pages}') IS NOT NULL
 THEN (((e.summary_json)::jsonb #>> '{ocr_pages}')::bigint)>0
 ELSE EXISTS(SELECT 1 FROM extraction_pages ep WHERE ep.extraction_id=f.indexed_extraction_id AND ep.extraction_method IN ('ocr','empty')) END AS ocr,
 ((SELECT paused<>0 FROM processing_policy WHERE singleton=1) OR NOT coalesce((1=1 ` + advancedJobEligibility + `),true)) AS paused
 FROM documents d JOIN physical_files f ON f.id=d.physical_file_id JOIN libraries b ON b.id=d.library_id
 LEFT JOIN content_versions v ON v.id=f.current_content_version_id LEFT JOIN extraction_runs e ON e.id=f.indexed_extraction_id
 LEFT JOIN jobs j ON j.id=(SELECT id FROM jobs WHERE physical_file_id=f.id AND target_version=f.current_content_version_id AND job_type='extract' ORDER BY created_at DESC,id DESC LIMIT 1)
 WHERE d.deleted_at IS NULL AND b.disabled_at IS NULL
), files AS MATERIALIZED (SELECT *,CASE
 WHEN reason<>'' AND extraction_freshness<>'current' THEN 'stored_only'
 WHEN job_status='failed' THEN 'error'
 WHEN job_status='running' THEN 'processing'
 WHEN job_status='paused' OR (job_status IN ('queued','retry_wait') AND paused) THEN 'paused'
 WHEN job_status IN ('queued','retry_wait') THEN 'pending'
 WHEN job_status='cancelled' THEN 'cancelled'
 WHEN extraction_freshness='current' THEN CASE WHEN result='complete_with_warnings' THEN 'completed_with_warnings' ELSE 'completed' END
 ELSE 'pending' END AS state FROM base) `

// Reuse one materialized document view for totals and groups. Separate statements
// used to repeat the per-file job and OCR lookups for each chart on every request.
const dashboardSummary = dashboardFiles + `SELECT count(*),
 coalesce(sum((created_at>=? AND created_at<=?)::int),0),coalesce(sum((created_at>=? AND created_at<=?)::int),0),
 coalesce(sum((created_at>=? AND created_at<=?)::int),0),coalesce(sum((storage_source='linked')::int),0),
 coalesce(sum((storage_source='managed')::int),0),coalesce(sum((extraction_freshness='current')::int),0),
 coalesce(sum((extraction_freshness='current' AND ocr)::int),0),
 (SELECT coalesce(json_agg(json_build_object('key',format,'count',n)),'[]') FROM
  (SELECT format,count(*) n FROM files GROUP BY format ORDER BY n DESC,format)),
 (SELECT coalesce(json_agg(json_build_object('key',state,'count',n)),'[]') FROM
  (SELECT state,count(*) n FROM files GROUP BY state ORDER BY n DESC,state)),
 (SELECT coalesce(json_agg(json_build_object('key',approval_status,'count',n)),'[]') FROM
  (SELECT approval_status,count(*) n FROM files GROUP BY approval_status ORDER BY n DESC,approval_status)),
 (SELECT json_build_array(count(*),coalesce(sum(copies),0),coalesce(sum(copies-1),0)) FROM
  (SELECT count(*) copies FROM files WHERE hash<>'' GROUP BY hash HAVING count(*)>1))
 FROM files`

type MetricGroup struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}
type DashboardDay struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}
type DashboardLibrary struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Mode    string `json:"mode"`
	Total   int    `json:"total"`
	Indexed int    `json:"indexed"`
	Errors  int    `json:"errors"`
}
type Dashboard struct {
	Generated       string            `json:"generated_at"`
	Timezone        string            `json:"timezone"`
	Today           int               `json:"today"`
	Week            int               `json:"week"`
	Month           int               `json:"month"`
	Total           int               `json:"total"`
	Indexed         int               `json:"indexed"`
	OCR             int               `json:"ocr"`
	Linked          int               `json:"linked"`
	Managed         int               `json:"managed"`
	DuplicateGroups int               `json:"duplicate_groups"`
	DuplicateFiles  int               `json:"duplicate_files"`
	ExtraCopies     int               `json:"extra_copies"`
	Queue           []MetricGroup     `json:"queue"`
	Formats         []MetricGroup     `json:"formats"`
	States          []MetricGroup     `json:"states"`
	Approval        []MetricGroup     `json:"approval"`
	CacheBytes      int64             `json:"cache_bytes"`
	CacheLimitMB    int               `json:"cache_limit_mb"`
	CacheEntries    int               `json:"cache_entries"`
	AverageSeconds  *float64          `json:"average_seconds"`
	TimingSamples   int               `json:"timing_samples"`
	Paused          bool              `json:"paused"`
	Recent          []DiagnosticEvent `json:"recent_errors"`
	Daily           []DashboardDay    `json:"daily"`
}

// Use calendar days in the server's zone, including DST transitions. Bucketing
// UTC substrings or subtracting 24-hour durations would misplace local-midnight
// documents. Only timestamps are read; document names/content never leave SQL.
func dashboardDays(ctx context.Context, tx *sql.Tx, instant time.Time) ([]DashboardDay, error) {
	day := time.Date(instant.Year(), instant.Month(), instant.Day(), 0, 0, 0, 0, instant.Location())
	first := day.AddDate(0, 0, -29)
	result := make([]DashboardDay, 30)
	positions := make(map[string]int, 30)
	for i := range result {
		result[i].Date = first.AddDate(0, 0, i).Format("2006-01-02")
		positions[result[i].Date] = i
	}
	rows, err := tx.QueryContext(ctx, `SELECT d.created_at FROM documents d JOIN libraries b ON b.id=d.library_id WHERE d.deleted_at IS NULL AND b.disabled_at IS NULL AND d.created_at>=? AND d.created_at<=?`, domain.Timestamp(first), domain.Timestamp(instant))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		at, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return nil, err
		}
		if index, exists := positions[at.In(instant.Location()).Format("2006-01-02")]; exists {
			result[index].Count++
		}
	}
	return result, rows.Err()
}

func metricGroups(ctx context.Context, tx *sql.Tx, query string) ([]MetricGroup, error) {
	result := []MetricGroup{}
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var g MetricGroup
		if err = rows.Scan(&g.Key, &g.Count); err != nil {
			return result, err
		}
		result = append(result, g)
	}
	return result, rows.Err()
}
func (s *Service) Dashboard(ctx context.Context, p domain.Principal) (Dashboard, error) {
	if err := systemAccess(p); err != nil {
		return Dashboard{}, err
	}
	s.dashboardMutex.Lock()
	visibility := s.dashboardVisibility.Load()
	if s.dashboardValid && s.dashboardCachedVisibility == visibility {
		cached := s.dashboardCached
		refresh := time.Since(s.dashboardCachedAt) >= 30*time.Second && !s.dashboardRefreshing && time.Since(s.dashboardRefreshAt) >= 15*time.Second
		if refresh {
			s.dashboardRefreshing = true
			s.dashboardRefreshAt = time.Now()
		}
		s.dashboardMutex.Unlock()
		if refresh {
			go func() {
				background, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				updated, err := s.computeDashboard(background, p)
				s.dashboardMutex.Lock()
				if err == nil && s.dashboardVisibility.Load() == visibility {
					s.dashboardCached, s.dashboardCachedAt, s.dashboardValid = updated, time.Now(), true
					s.dashboardCachedVisibility = visibility
				}
				s.dashboardRefreshing = false
				s.dashboardMutex.Unlock()
			}()
		}
		return cached, nil
	}
	s.dashboardMutex.Unlock()
	started := time.Now()
	result, err := s.computeDashboard(ctx, p)
	if err == nil && time.Since(started) >= time.Second {
		s.dashboardMutex.Lock()
		if s.dashboardVisibility.Load() == visibility {
			s.dashboardCached, s.dashboardCachedAt, s.dashboardValid = result, time.Now(), true
			s.dashboardCachedVisibility = visibility
		}
		s.dashboardMutex.Unlock()
	}
	return result, err
}

func (s *Service) computeDashboard(ctx context.Context, p domain.Principal) (Dashboard, error) {
	result := Dashboard{}
	if err := systemAccess(p); err != nil {
		return result, err
	}
	started, previous := time.Now(), time.Now()
	var poolMS, summaryMS, queueMS, cacheMS, policyMS, attemptsMS, errorsMS, dailyMS, commitMS int64
	mark := func(target *int64) { *target = time.Since(previous).Milliseconds(); previous = time.Now() }
	defer func() {
		if time.Since(started) >= 2*time.Second || os.Getenv("AIDEX_DIAG_TIMINGS") == "1" {
			slog.Warn("dashboard timing", "total_ms", time.Since(started).Milliseconds(), "pool_ms", poolMS,
				"summary_ms", summaryMS, "queue_ms", queueMS, "cache_ms", cacheMS, "policy_ms", policyMS,
				"attempts_ms", attemptsMS, "errors_ms", errorsMS, "daily_ms", dailyMS, "commit_ms", commitMS)
		}
	}()
	instant := s.Identity.Now()
	day := time.Date(instant.Year(), instant.Month(), instant.Day(), 0, 0, 0, 0, instant.Location())
	week := day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	month := time.Date(instant.Year(), instant.Month(), 1, 0, 0, 0, 0, instant.Location())
	result.Generated = domain.Timestamp(instant)
	result.Timezone, _ = instant.Zone()
	tx, err := s.Database.AnalyticsReader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	mark(&poolMS)
	var formats, states, approval, duplicates string
	err = tx.QueryRowContext(ctx, dashboardSummary, domain.Timestamp(day), result.Generated, domain.Timestamp(week), result.Generated, domain.Timestamp(month), result.Generated).Scan(&result.Total, &result.Today, &result.Week, &result.Month, &result.Linked, &result.Managed, &result.Indexed, &result.OCR, &formats, &states, &approval, &duplicates)
	if err != nil {
		return result, err
	}
	if err = json.Unmarshal([]byte(formats), &result.Formats); err != nil {
		return result, err
	}
	if err = json.Unmarshal([]byte(states), &result.States); err != nil {
		return result, err
	}
	if err = json.Unmarshal([]byte(approval), &result.Approval); err != nil {
		return result, err
	}
	var duplicateCounts [3]int
	if err = json.Unmarshal([]byte(duplicates), &duplicateCounts); err != nil {
		return result, err
	}
	result.DuplicateGroups, result.DuplicateFiles, result.ExtraCopies = duplicateCounts[0], duplicateCounts[1], duplicateCounts[2]
	mark(&summaryMS)
	if result.Queue, err = metricGroups(ctx, tx, `SELECT status,count(*) FROM jobs j JOIN libraries b ON b.id=j.library_id WHERE b.disabled_at IS NULL AND status IN ('queued','retry_wait','paused','running') GROUP BY status UNION ALL SELECT 'preview_'||p.status,count(*) FROM preview_cache p JOIN documents d ON d.id=p.document_id JOIN libraries b ON b.id=d.library_id WHERE d.deleted_at IS NULL AND b.disabled_at IS NULL AND p.status IN ('queued','generating') GROUP BY p.status`); err != nil {
		return result, err
	}
	mark(&queueMS)
	if err = tx.QueryRowContext(ctx, `SELECT (SELECT coalesce(sum(size_bytes),0) FROM preview_cache),(SELECT count(*) FROM preview_cache WHERE status='ready'),maximum_cache_mb FROM preview_settings WHERE singleton=1`).Scan(&result.CacheBytes, &result.CacheEntries, &result.CacheLimitMB); err != nil {
		return result, err
	}
	mark(&cacheMS)
	if err = tx.QueryRowContext(ctx, `SELECT paused FROM processing_policy WHERE singleton=1`).Scan(&result.Paused); err != nil {
		return result, err
	}
	mark(&policyMS)
	// Final successful attempts only, with valid recorded times. Excludes interrupted
	// or failed attempts and time spent waiting in the queue before acquisition.
	if err = tx.QueryRowContext(ctx, `SELECT count(*),avg((extract(epoch from (a.finished_at)::timestamptz)/86400.0-extract(epoch from (a.started_at)::timestamptz)/86400.0)*86400) FROM job_attempts a JOIN jobs j ON j.id=a.job_id AND j.fencing_token=a.fencing_token JOIN libraries b ON b.id=j.library_id WHERE b.disabled_at IS NULL AND j.job_type='extract' AND j.status='succeeded' AND coalesce(a.error_code,'')='' AND a.finished_at IS NOT NULL AND a.finished_at>=? AND a.finished_at<=? AND extract(epoch from (a.finished_at)::timestamptz)/86400.0>=extract(epoch from (a.started_at)::timestamptz)/86400.0`, domain.Timestamp(instant.Add(-24*time.Hour)), result.Generated).Scan(&result.TimingSamples, &result.AverageSeconds); err != nil {
		return result, err
	}
	mark(&attemptsMS)
	if result.Recent, err = recentDiagnostics(ctx, tx); err != nil {
		return result, err
	}
	mark(&errorsMS)
	if result.Daily, err = dashboardDays(ctx, tx, instant); err != nil {
		return result, err
	}
	mark(&dailyMS)
	err = tx.Commit()
	mark(&commitMS)
	return result, err
}
func (s *Service) DashboardLibraries(ctx context.Context, p domain.Principal, cursor string) (Page[DashboardLibrary], error) {
	if err := systemAccess(p); err != nil {
		return Page[DashboardLibrary]{}, err
	}
	if cursor != "" {
		return s.computeDashboardLibraries(ctx, p, cursor)
	}
	s.dashboardLibrariesMutex.Lock()
	visibility := s.dashboardVisibility.Load()
	if s.dashboardLibrariesValid && s.dashboardLibraryVisibility == visibility {
		cached := s.dashboardLibrariesCached
		refresh := time.Since(s.dashboardLibrariesCachedAt) >= 30*time.Second && !s.dashboardLibrariesRefreshing && time.Since(s.dashboardLibrariesRefreshAt) >= 15*time.Second
		if refresh {
			s.dashboardLibrariesRefreshing = true
			s.dashboardLibrariesRefreshAt = time.Now()
		}
		s.dashboardLibrariesMutex.Unlock()
		if refresh {
			go func() {
				background, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				updated, err := s.computeDashboardLibraries(background, p, "")
				s.dashboardLibrariesMutex.Lock()
				if err == nil && s.dashboardVisibility.Load() == visibility {
					s.dashboardLibrariesCached, s.dashboardLibrariesCachedAt, s.dashboardLibrariesValid = updated, time.Now(), true
					s.dashboardLibraryVisibility = visibility
				}
				s.dashboardLibrariesRefreshing = false
				s.dashboardLibrariesMutex.Unlock()
			}()
		}
		return cached, nil
	}
	s.dashboardLibrariesMutex.Unlock()
	started := time.Now()
	result, err := s.computeDashboardLibraries(ctx, p, "")
	if err == nil && time.Since(started) >= time.Second {
		s.dashboardLibrariesMutex.Lock()
		if s.dashboardVisibility.Load() == visibility {
			s.dashboardLibrariesCached, s.dashboardLibrariesCachedAt, s.dashboardLibrariesValid = result, time.Now(), true
			s.dashboardLibraryVisibility = visibility
		}
		s.dashboardLibrariesMutex.Unlock()
	}
	return result, err
}

func (s *Service) computeDashboardLibraries(ctx context.Context, p domain.Principal, cursor string) (Page[DashboardLibrary], error) {
	result := Page[DashboardLibrary]{Items: []DashboardLibrary{}}
	if err := systemAccess(p); err != nil {
		return result, err
	}
	started, previous := time.Now(), time.Now()
	var poolMS, queryMS, cursorMS int64
	mark := func(target *int64) { *target = time.Since(previous).Milliseconds(); previous = time.Now() }
	defer func() {
		if time.Since(started) >= 2*time.Second || os.Getenv("AIDEX_DIAG_TIMINGS") == "1" {
			slog.Warn("dashboard libraries timing", "total_ms", time.Since(started).Milliseconds(),
				"pool_ms", poolMS, "query_ms", queryMS, "cursor_ms", cursorMS)
		}
	}()
	scope := p.User.ID + ":dashboard-libraries"
	after, err := parseListCursor(cursor, scope)
	if err != nil {
		return result, err
	}
	connection, err := s.Database.AnalyticsReader.Conn(ctx)
	if err != nil {
		return result, err
	}
	defer connection.Close()
	mark(&poolMS)
	// Only the requested page needs document counts. The complete dashboard view
	// also probes OCR and processing policy, neither of which affects these cards.
	rows, err := connection.QueryContext(ctx, `WITH page AS MATERIALIZED (
 SELECT b.id,b.name,b.mode,b.created_at FROM libraries b
 WHERE b.disabled_at IS NULL AND (?='' OR b.created_at<? OR (b.created_at=? AND b.id<?))
 ORDER BY b.created_at DESC,b.id DESC LIMIT 26
) SELECT b.id,b.name,b.mode,count(d.id),
 coalesce(sum((f.extraction_freshness='current')::int),0),
 coalesce(sum(CASE WHEN j.status='failed' AND NOT (coalesce(v.index_block_reason,'')<>'' AND f.extraction_freshness<>'current') THEN 1 ELSE 0 END),0)
 FROM page b LEFT JOIN documents d ON d.library_id=b.id AND d.deleted_at IS NULL
 LEFT JOIN physical_files f ON f.id=d.physical_file_id
 LEFT JOIN content_versions v ON v.id=f.current_content_version_id
 LEFT JOIN jobs j ON j.id=(SELECT id FROM jobs WHERE physical_file_id=f.id AND target_version=f.current_content_version_id AND job_type='extract' ORDER BY created_at DESC,id DESC LIMIT 1)
 GROUP BY b.id,b.name,b.mode,b.created_at ORDER BY b.created_at DESC,b.id DESC`, after.Time, after.Time, after.Time, after.ID)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var library DashboardLibrary
		if err = rows.Scan(&library.ID, &library.Name, &library.Mode, &library.Total, &library.Indexed, &library.Errors); err != nil {
			return result, err
		}
		result.Items = append(result.Items, library)
	}
	if err = rows.Err(); err != nil {
		return result, err
	}
	rows.Close()
	mark(&queryMS)
	if len(result.Items) > 25 {
		result.Items = result.Items[:25]
		last := result.Items[24]
		var created string
		if err = connection.QueryRowContext(ctx, "SELECT created_at FROM libraries WHERE id=?", last.ID).Scan(&created); err != nil {
			return result, err
		}
		result.Next = nextListCursor(scope, created, last.ID)
	}
	mark(&cursorMS)
	return result, nil
}
