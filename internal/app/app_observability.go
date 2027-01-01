package app

import (
	"encoding/json"
	"fmt"
	stdruntime "runtime"
	"strings"
	"sync"
	"time"

	"ai-tutor/internal/db"
	appRuntime "ai-tutor/internal/runtime"
	"ai-tutor/internal/utils"
)

const diagQueueSize = 256

var (
	diagInitOnce sync.Once
	diagChan     chan db.DiagnosticEvent
)

// initDiagnosticHook registers a non-blocking async slog hook that persists WARN/ERROR logs into runtime_diagnostics.
func (a *App) initDiagnosticHook() {
	diagInitOnce.Do(func() {
		diagChan = make(chan db.DiagnosticEvent, diagQueueSize)
		go func() {
			for evt := range diagChan {
				repo := a.getRepoDirect()
				if repo == nil {
					continue
				}
				_ = repo.RecordDiagnosticEvent(evt)
			}
		}()
	})

	utils.SetDiagnosticHook(func(level, source, component, message, details string) {
		if strings.HasPrefix(message, "[CLIENT_ERROR]") {
			// Frontend errors are recorded directly with structured source/component in LogClientError.
			return
		}
		kind := "warning"
		if strings.EqualFold(level, "ERROR") {
			kind = "error"
		}
		a.enqueueDiagnostic(db.DiagnosticEvent{
			Kind:      kind,
			Level:     strings.ToUpper(level),
			Source:    source,
			Component: component,
			Message:   message,
			Details:   details,
		})
	})
}

func (a *App) enqueueDiagnostic(evt db.DiagnosticEvent) {
	if diagChan == nil {
		if repo := a.getRepoDirect(); repo != nil {
			_ = repo.RecordDiagnosticEvent(evt)
		}
		return
	}
	select {
	case diagChan <- evt:
	default:
		// Drop rather than block callers when burst logging saturates the buffer.
	}
}

func (a *App) recordFlowAudit(level, component, message, details string) {
	lvl := strings.ToUpper(strings.TrimSpace(level))
	if lvl == "" {
		lvl = "INFO"
	}
	a.enqueueDiagnostic(db.DiagnosticEvent{
		Kind:      "flow_audit",
		Level:     lvl,
		Source:    "db_audit",
		Component: component,
		Message:   message,
		Details:   details,
	})
}

// GetDiagnosticsSummary returns aggregated counts for the Observability KPI strip and tab badge.
func (a *App) GetDiagnosticsSummary() map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	summary, err := repo.GetDiagnosticsSummary()
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{"summary": summary}
}

// ListDiagnostics returns persisted diagnostic events ordered by last seen descending.
func (a *App) ListDiagnostics(kind string, includeResolved bool, limit int) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	records, err := repo.ListDiagnostics(kind, includeResolved, limit)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{"records": records}
}

// ResolveDiagnostic marks a recurring diagnostic fingerprint as resolved or active again.
func (a *App) ResolveDiagnostic(fingerprint string, resolved bool) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	if err := repo.ResolveDiagnostic(fingerprint, resolved); err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{"ok": true}
}

// ClearDiagnostics clears diagnostic rows by mode: "resolved", "audits", or "all".
func (a *App) ClearDiagnostics(mode string) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	if err := repo.ClearDiagnostics(mode); err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{"ok": true}
}

// RecordClientDiagnostic persists a frontend runtime or Wails3 RPC failure into runtime_diagnostics.
func (a *App) RecordClientDiagnostic(kind, level, component, message, details string) {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k != "rpc_error" && k != "warning" && k != "error" {
		k = "error"
	}
	lvl := strings.ToUpper(strings.TrimSpace(level))
	if lvl != "WARN" && lvl != "ERROR" && lvl != "INFO" {
		lvl = "ERROR"
	}
	source := "frontend"
	if k == "rpc_error" {
		source = "rpc"
	}
	a.enqueueDiagnostic(db.DiagnosticEvent{
		Kind:      k,
		Level:     lvl,
		Source:    source,
		Component: component,
		Message:   message,
		Details:   details,
	})
}

// TailLogFile returns the latest filtered lines from an allow-listed log file.
func (a *App) TailLogFile(fileName string, maxLines int, levelFilter, search string) map[string]interface{} {
	appDir, err := appRuntime.ResolveAppDir()
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	lines, err := utils.TailLogFile(appDir, fileName, maxLines, levelFilter, search)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{
		"file":  fileName,
		"lines": lines,
	}
}

// RunFlowHealthChecks runs proactive DB/flow invariant checks and returns pass/warn/fail results.
func (a *App) RunFlowHealthChecks() map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	checks, err := repo.RunFlowHealthChecks()
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{
		"checks":     checks,
		"checked_at": time.Now().UnixMilli(),
	}
}

// BuildDiagnosticBundle produces a copyable JSON report combining summary, issues, audits, health checks, and recent log tail.
func (a *App) BuildDiagnosticBundle() map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}

	summary, _ := repo.GetDiagnosticsSummary()
	issues, _ := repo.ListDiagnostics("issues", false, 100)
	audits, _ := repo.ListDiagnostics("flow_audit", true, 50)
	checks, _ := repo.RunFlowHealthChecks()

	var appLogTail []string
	var queueLogTail []string
	if appDir, err := appRuntime.ResolveAppDir(); err == nil {
		appLogTail, _ = utils.TailLogFile(appDir, "app.log", 60, "ALL", "")
		queueLogTail, _ = utils.TailLogFile(appDir, "queue.log", 60, "ALL", "")
	}

	bundle := map[string]interface{}{
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"app_version":  getAppVersion(),
		"os":           stdruntime.GOOS,
		"arch":         stdruntime.GOARCH,
		"log_level":    utils.GetLogLevel(),
		"summary":      summary,
		"health":       checks,
		"issues":       issues,
		"flow_audits":  audits,
		"app_log_tail": appLogTail,
		"queue_tail":   queueLogTail,
	}

	raw, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("failed to marshal diagnostic bundle: %v", err)}
	}
	return map[string]interface{}{
		"json": string(raw),
	}
}
