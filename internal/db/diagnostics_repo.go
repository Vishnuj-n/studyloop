package db

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	maxDiagnosticIssueRows = 500
	maxDiagnosticAuditRows = 300
	maxDiagnosticMsgLen    = 500
	maxDiagnosticDetailLen = 4096
)

var (
	reUUID   = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	reDigits = regexp.MustCompile(`\b\d{4,}\b`)
)

// DiagnosticEvent represents a runtime error, warning, RPC failure, or flow audit event.
type DiagnosticEvent struct {
	Fingerprint string
	Kind        string // "error" | "warning" | "rpc_error" | "flow_audit"
	Level       string // "INFO" | "WARN" | "ERROR"
	Source      string // "backend" | "frontend" | "rpc" | "db_audit"
	Component   string
	Message     string
	Details     string
}

// DiagnosticRecord is a persisted row from runtime_diagnostics.
type DiagnosticRecord struct {
	Fingerprint   string `json:"fingerprint"`
	Kind          string `json:"kind"`
	Level         string `json:"level"`
	Source        string `json:"source"`
	Component     string `json:"component"`
	Message       string `json:"message"`
	SampleDetails string `json:"sample_details"`
	Count         int    `json:"count"`
	FirstSeenAt   int64  `json:"first_seen_at"`
	LastSeenAt    int64  `json:"last_seen_at"`
	Resolved      bool   `json:"resolved"`
}

// DiagnosticsSummary provides aggregated counts for the Observability KPI strip and tab badge.
type DiagnosticsSummary struct {
	UnresolvedErrors  int `json:"unresolved_errors"`
	RecurringErrors   int `json:"recurring_errors"`
	RPCErrors         int `json:"rpc_errors"`
	FailedFlowAudits  int `json:"failed_flow_audits"`
	Last24HoursCount  int `json:"last_24h_count"`
	TotalAuditRecords int `json:"total_audit_records"`
}

// HealthCheckResult describes a single on-demand flow/DB health check.
type HealthCheckResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"` // "pass" | "warn" | "fail"
	Message string `json:"message"`
	Details string `json:"details"`
}

// ComputeDiagnosticFingerprint generates a stable fingerprint by normalizing dynamic IDs and large numbers.
func ComputeDiagnosticFingerprint(kind, source, component, message string) string {
	norm := strings.ToLower(strings.TrimSpace(message))
	norm = reUUID.ReplaceAllString(norm, "<id>")
	norm = reDigits.ReplaceAllString(norm, "<num>")
	if len(norm) > 220 {
		norm = norm[:220]
	}
	raw := strings.Join([]string{
		strings.ToLower(strings.TrimSpace(kind)),
		strings.ToLower(strings.TrimSpace(source)),
		strings.ToLower(strings.TrimSpace(component)),
		norm,
	}, "|")
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:12])
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "...(truncated)"
}

// RecordDiagnosticEvent upserts a diagnostic event by fingerprint and enforces row caps.
func (r *Repository) RecordDiagnosticEvent(evt DiagnosticEvent) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("repository not initialized")
	}

	kind := strings.ToLower(strings.TrimSpace(evt.Kind))
	if kind == "" {
		kind = "error"
	}
	level := strings.ToUpper(strings.TrimSpace(evt.Level))
	if level == "" {
		switch kind {
		case "warning":
			level = "WARN"
		case "flow_audit":
			level = "INFO"
		default:
			level = "ERROR"
		}
	}
	source := strings.ToLower(strings.TrimSpace(evt.Source))
	if source == "" {
		source = "backend"
	}
	component := truncateString(strings.TrimSpace(evt.Component), 120)
	message := truncateString(strings.TrimSpace(evt.Message), maxDiagnosticMsgLen)
	if message == "" {
		message = "(empty diagnostic message)"
	}
	details := truncateString(strings.TrimSpace(evt.Details), maxDiagnosticDetailLen)

	fp := strings.TrimSpace(evt.Fingerprint)
	if fp == "" {
		fp = ComputeDiagnosticFingerprint(kind, source, component, message)
	}

	nowMs := time.Now().UnixMilli()

	_, err := r.db.Exec(`
		INSERT INTO runtime_diagnostics (
			fingerprint, kind, level, source, component, message, sample_details,
			count, first_seen_at, last_seen_at, resolved
		) VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, ?, 0)
		ON CONFLICT(fingerprint) DO UPDATE SET
			count = runtime_diagnostics.count + 1,
			last_seen_at = excluded.last_seen_at,
			level = excluded.level,
			sample_details = CASE
				WHEN excluded.sample_details <> '' THEN excluded.sample_details
				ELSE runtime_diagnostics.sample_details
			END,
			resolved = 0
	`, fp, kind, level, source, component, message, details, nowMs, nowMs)
	if err != nil {
		return err
	}

	// Enforce soft retention caps so the SQLite database never grows unbounded.
	if kind == "flow_audit" {
		_, _ = r.db.Exec(`
			DELETE FROM runtime_diagnostics
			WHERE kind = 'flow_audit' AND fingerprint NOT IN (
				SELECT fingerprint FROM runtime_diagnostics
				WHERE kind = 'flow_audit'
				ORDER BY last_seen_at DESC
				LIMIT ?
			)
		`, maxDiagnosticAuditRows)
	} else {
		_, _ = r.db.Exec(`
			DELETE FROM runtime_diagnostics
			WHERE kind <> 'flow_audit' AND fingerprint NOT IN (
				SELECT fingerprint FROM runtime_diagnostics
				WHERE kind <> 'flow_audit'
				ORDER BY last_seen_at DESC
				LIMIT ?
			)
		`, maxDiagnosticIssueRows)
	}

	return nil
}

// ListDiagnostics returns persisted diagnostic events ordered by most recently seen.
func (r *Repository) ListDiagnostics(kind string, includeResolved bool, limit int) ([]DiagnosticRecord, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("repository not initialized")
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}

	var conditions []string
	var args []interface{}

	k := strings.ToLower(strings.TrimSpace(kind))
	switch k {
	case "", "all":
		// no filter
	case "issues":
		conditions = append(conditions, "kind <> 'flow_audit'")
	default:
		conditions = append(conditions, "kind = ?")
		args = append(args, k)
	}

	if !includeResolved && k != "flow_audit" {
		conditions = append(conditions, "resolved = 0")
	}

	whereClause := ""
	if len(conditions) > 0 {
		whereClause = "WHERE " + strings.Join(conditions, " AND ")
	}
	args = append(args, limit)

	query := fmt.Sprintf(`
		SELECT fingerprint, kind, level, source, component, message, sample_details,
		       count, first_seen_at, last_seen_at, resolved
		FROM runtime_diagnostics
		%s
		ORDER BY last_seen_at DESC
		LIMIT ?
	`, whereClause)

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	records := make([]DiagnosticRecord, 0)
	for rows.Next() {
		var rec DiagnosticRecord
		var resolvedInt int
		if err := rows.Scan(
			&rec.Fingerprint,
			&rec.Kind,
			&rec.Level,
			&rec.Source,
			&rec.Component,
			&rec.Message,
			&rec.SampleDetails,
			&rec.Count,
			&rec.FirstSeenAt,
			&rec.LastSeenAt,
			&resolvedInt,
		); err != nil {
			return nil, err
		}
		rec.Resolved = resolvedInt != 0
		records = append(records, rec)
	}
	return records, rows.Err()
}

// GetDiagnosticsSummary returns aggregated counts for the Observability KPI strip and tab badge.
func (r *Repository) GetDiagnosticsSummary() (DiagnosticsSummary, error) {
	var summary DiagnosticsSummary
	if r == nil || r.db == nil {
		return summary, fmt.Errorf("repository not initialized")
	}

	since24h := time.Now().Add(-24 * time.Hour).UnixMilli()
	err := r.db.QueryRow(`
		SELECT
			COALESCE(SUM(CASE WHEN kind <> 'flow_audit' AND resolved = 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN kind <> 'flow_audit' AND resolved = 0 AND count > 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN kind = 'rpc_error' AND resolved = 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN kind = 'flow_audit' AND level IN ('WARN', 'ERROR') THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN kind <> 'flow_audit' AND last_seen_at >= ? THEN count ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN kind = 'flow_audit' THEN 1 ELSE 0 END), 0)
		FROM runtime_diagnostics
	`, since24h).Scan(
		&summary.UnresolvedErrors,
		&summary.RecurringErrors,
		&summary.RPCErrors,
		&summary.FailedFlowAudits,
		&summary.Last24HoursCount,
		&summary.TotalAuditRecords,
	)
	return summary, err
}

// ResolveDiagnostic marks a diagnostic fingerprint resolved or unresolved.
func (r *Repository) ResolveDiagnostic(fingerprint string, resolved bool) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("repository not initialized")
	}
	fp := strings.TrimSpace(fingerprint)
	if fp == "" {
		return fmt.Errorf("fingerprint is required")
	}
	resolvedInt := 0
	if resolved {
		resolvedInt = 1
	}
	_, err := r.db.Exec(`UPDATE runtime_diagnostics SET resolved = ? WHERE fingerprint = ?`, resolvedInt, fp)
	return err
}

// ClearDiagnostics clears diagnostic rows by mode: "resolved", "audits", or "all".
func (r *Repository) ClearDiagnostics(mode string) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("repository not initialized")
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "resolved":
		_, err := r.db.Exec(`DELETE FROM runtime_diagnostics WHERE resolved = 1 AND kind <> 'flow_audit'`)
		return err
	case "audits":
		_, err := r.db.Exec(`DELETE FROM runtime_diagnostics WHERE kind = 'flow_audit'`)
		return err
	case "all":
		_, err := r.db.Exec(`DELETE FROM runtime_diagnostics`)
		return err
	default:
		return fmt.Errorf("invalid clear mode %q: must be resolved, audits, or all", mode)
	}
}

// RunFlowHealthChecks executes proactive read-only & transaction-rolled-back sanity checks across core flows.
func (r *Repository) RunFlowHealthChecks() ([]HealthCheckResult, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("repository not initialized")
	}

	results := make([]HealthCheckResult, 0, 5)

	// 1. SQLite Read/Write transaction sanity (always rolls back)
	txCheck := HealthCheckResult{ID: "sqlite_rw", Name: "SQLite Read/Write Transaction"}
	tx, err := r.db.Begin()
	if err != nil {
		txCheck.Status = "fail"
		txCheck.Message = "Failed to begin SQLite transaction"
		txCheck.Details = err.Error()
	} else {
		_, execErr := tx.Exec(`
			INSERT INTO runtime_diagnostics (fingerprint, kind, level, source, component, message, sample_details, count, first_seen_at, last_seen_at, resolved)
			VALUES ('__healthcheck_probe__', 'flow_audit', 'INFO', 'db_audit', 'healthcheck', 'probe', '', 1, 0, 0, 1)
			ON CONFLICT(fingerprint) DO UPDATE SET last_seen_at = 0
		`)
		_ = tx.Rollback()
		if execErr != nil {
			txCheck.Status = "fail"
			txCheck.Message = "SQLite write probe failed"
			txCheck.Details = execErr.Error()
		} else {
			txCheck.Status = "pass"
			txCheck.Message = "Database accepts transactional writes and rollbacks cleanly"
		}
	}
	results = append(results, txCheck)

	// 2. Study Queue invariants
	qCheck := HealthCheckResult{ID: "study_queue_invariants", Name: "Study Queue Invariants"}
	var orphanQueueCount, invalidBoundsCount, activeTaskCount int
	qErr1 := r.db.QueryRow(`
		SELECT COUNT(*) FROM study_queue sq
		LEFT JOIN notebooks n ON n.id = sq.notebook_id
		WHERE n.id IS NULL
	`).Scan(&orphanQueueCount)
	qErr2 := r.db.QueryRow(`
		SELECT COUNT(*) FROM study_queue
		WHERE start_page IS NOT NULL AND end_page IS NOT NULL
		  AND start_page > 0 AND end_page > 0 AND start_page > end_page
	`).Scan(&invalidBoundsCount)
	qErr3 := r.db.QueryRow(`SELECT COUNT(*) FROM study_queue WHERE status = 'ACTIVE'`).Scan(&activeTaskCount)
	if qErr1 != nil || qErr2 != nil || qErr3 != nil {
		qCheck.Status = "fail"
		qCheck.Message = "Failed to inspect study_queue invariants"
		qCheck.Details = fmt.Sprintf("orphanErr=%v boundsErr=%v activeErr=%v", qErr1, qErr2, qErr3)
	} else if orphanQueueCount > 0 || invalidBoundsCount > 0 {
		qCheck.Status = "warn"
		qCheck.Message = fmt.Sprintf("%d orphaned tasks, %d inverted page ranges (%d ACTIVE)", orphanQueueCount, invalidBoundsCount, activeTaskCount)
		qCheck.Details = "Orphaned study_queue rows or start_page > end_page detected."
	} else {
		qCheck.Status = "pass"
		qCheck.Message = fmt.Sprintf("Queue consistent (%d ACTIVE tasks, 0 orphans, 0 bad bounds)", activeTaskCount)
	}
	results = append(results, qCheck)

	// 3. Flashcard persistence integrity
	fcCheck := HealthCheckResult{ID: "flashcard_integrity", Name: "Flashcard Persistence Integrity"}
	var totalCards, emptyCards, orphanReviewCards int
	fErr1 := r.db.QueryRow(`SELECT COUNT(*) FROM fsrs_cards`).Scan(&totalCards)
	fErr2 := r.db.QueryRow(`SELECT COUNT(*) FROM fsrs_cards WHERE TRIM(prompt) = '' OR TRIM(answer) = ''`).Scan(&emptyCards)
	fErr3 := r.db.QueryRow(`
		SELECT COUNT(*) FROM review_task_cards rtc
		LEFT JOIN fsrs_cards fc ON fc.id = rtc.card_id
		WHERE fc.id IS NULL
	`).Scan(&orphanReviewCards)
	if fErr1 != nil || fErr2 != nil || fErr3 != nil {
		fcCheck.Status = "fail"
		fcCheck.Message = "Failed to inspect fsrs_cards integrity"
		fcCheck.Details = fmt.Sprintf("totalErr=%v emptyErr=%v orphanErr=%v", fErr1, fErr2, fErr3)
	} else if emptyCards > 0 || orphanReviewCards > 0 {
		fcCheck.Status = "warn"
		fcCheck.Message = fmt.Sprintf("%d cards total; %d blank prompt/answer, %d orphan review links", totalCards, emptyCards, orphanReviewCards)
	} else {
		fcCheck.Status = "pass"
		fcCheck.Message = fmt.Sprintf("%d flashcards intact (0 blank, 0 orphan review links)", totalCards)
	}
	results = append(results, fcCheck)

	// 4. Quiz completion consistency
	quizCheck := HealthCheckResult{ID: "quiz_consistency", Name: "Quiz Completion Consistency"}
	var completedQuizzes, missingAttemptQuizzes int
	qzErr1 := r.db.QueryRow(`SELECT COUNT(*) FROM study_queue WHERE task_type = 'QUIZ' AND status = 'COMPLETED'`).Scan(&completedQuizzes)
	qzErr2 := r.db.QueryRow(`
		SELECT COUNT(*) FROM study_queue sq
		LEFT JOIN quiz_attempts qa ON qa.task_id = sq.id
		WHERE sq.task_type = 'QUIZ' AND sq.status = 'COMPLETED' AND qa.id IS NULL
	`).Scan(&missingAttemptQuizzes)
	if qzErr1 != nil || qzErr2 != nil {
		quizCheck.Status = "fail"
		quizCheck.Message = "Failed to inspect quiz completion consistency"
		quizCheck.Details = fmt.Sprintf("completedErr=%v missingErr=%v", qzErr1, qzErr2)
	} else if missingAttemptQuizzes > 0 {
		quizCheck.Status = "warn"
		quizCheck.Message = fmt.Sprintf("%d of %d completed quizzes lack a quiz_attempts record", missingAttemptQuizzes, completedQuizzes)
	} else {
		quizCheck.Status = "pass"
		quizCheck.Message = fmt.Sprintf("%d completed quizzes backed by attempt records", completedQuizzes)
	}
	results = append(results, quizCheck)

	// 5. Recent recurring error status
	errCheck := HealthCheckResult{ID: "recurring_errors", Name: "Unresolved Recurring Errors"}
	summary, sErr := r.GetDiagnosticsSummary()
	if sErr != nil {
		errCheck.Status = "fail"
		errCheck.Message = "Failed to summarize runtime_diagnostics"
		errCheck.Details = sErr.Error()
	} else if summary.RecurringErrors > 0 || summary.UnresolvedErrors > 0 {
		errCheck.Status = "warn"
		errCheck.Message = fmt.Sprintf("%d unresolved (%d recurring, %d RPC errors)", summary.UnresolvedErrors, summary.RecurringErrors, summary.RPCErrors)
	} else {
		errCheck.Status = "pass"
		errCheck.Message = "No unresolved runtime or recurring errors"
	}
	results = append(results, errCheck)

	return results, nil
}
