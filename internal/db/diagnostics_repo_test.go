package db

import (
	"testing"
)

func TestDiagnosticsRepoLifecycle(t *testing.T) {
	repo := setupTestRepo(t)

	// Record same error twice with different UUIDs -> should deduplicate into 1 recurring row.
	err := repo.RecordDiagnosticEvent(DiagnosticEvent{
		Kind:      "error",
		Level:     "ERROR",
		Source:    "backend",
		Component: "flashcard_repo",
		Message:   "failed to save card 11111111-2222-3333-4444-555555555555",
		Details:   "sql: busy",
	})
	if err != nil {
		t.Fatalf("RecordDiagnosticEvent #1 failed: %v", err)
	}
	err = repo.RecordDiagnosticEvent(DiagnosticEvent{
		Kind:      "error",
		Level:     "ERROR",
		Source:    "backend",
		Component: "flashcard_repo",
		Message:   "failed to save card aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		Details:   "sql: busy retry",
	})
	if err != nil {
		t.Fatalf("RecordDiagnosticEvent #2 failed: %v", err)
	}

	records, err := repo.ListDiagnostics("issues", false, 50)
	if err != nil {
		t.Fatalf("ListDiagnostics failed: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("expected 1 deduplicated record, got %d", len(records))
	}
	if records[0].Count != 2 {
		t.Fatalf("expected count=2, got %d", records[0].Count)
	}

	summary, err := repo.GetDiagnosticsSummary()
	if err != nil {
		t.Fatalf("GetDiagnosticsSummary failed: %v", err)
	}
	if summary.UnresolvedErrors != 1 || summary.RecurringErrors != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	// Resolve and verify it disappears from unresolved list.
	if err := repo.ResolveDiagnostic(records[0].Fingerprint, true); err != nil {
		t.Fatalf("ResolveDiagnostic failed: %v", err)
	}
	unresolved, err := repo.ListDiagnostics("issues", false, 50)
	if err != nil {
		t.Fatalf("ListDiagnostics unresolved failed: %v", err)
	}
	if len(unresolved) != 0 {
		t.Fatalf("expected 0 unresolved records, got %d", len(unresolved))
	}

	// Re-emitting a resolved error marks it unresolved again.
	if err := repo.RecordDiagnosticEvent(DiagnosticEvent{
		Kind:      "error",
		Level:     "ERROR",
		Source:    "backend",
		Component: "flashcard_repo",
		Message:   "failed to save card 99999999-8888-7777-6666-555555555555",
	}); err != nil {
		t.Fatalf("RecordDiagnosticEvent #3 failed: %v", err)
	}
	reopened, err := repo.ListDiagnostics("issues", false, 50)
	if err != nil {
		t.Fatalf("ListDiagnostics reopened failed: %v", err)
	}
	if len(reopened) != 1 || reopened[0].Count != 3 || reopened[0].Resolved {
		t.Fatalf("expected reopened count=3 unresolved, got %+v", reopened)
	}

	// Flow health checks should succeed without leaving probe rows behind.
	checks, err := repo.RunFlowHealthChecks()
	if err != nil {
		t.Fatalf("RunFlowHealthChecks failed: %v", err)
	}
	if len(checks) < 4 {
		t.Fatalf("expected at least 4 health checks, got %d", len(checks))
	}

	if err := repo.ClearDiagnostics("all"); err != nil {
		t.Fatalf("ClearDiagnostics failed: %v", err)
	}
}
