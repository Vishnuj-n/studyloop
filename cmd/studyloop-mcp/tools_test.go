package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ai-tutor/internal/db"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func newTestRepo(t *testing.T) *db.Repository {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	repo, err := db.Init(dbPath, "")
	if err != nil {
		t.Fatalf("db.Init failed: %v", err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	return repo
}

func TestComputeCurrentStreak(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	d := func(daysAgo int) time.Time { return now.AddDate(0, 0, -daysAgo) }

	t.Run("consecutive ending today", func(t *testing.T) {
		streak, today := computeCurrentStreak([]time.Time{d(0), d(1), d(2)}, nil, now)
		if streak != 3 || !today {
			t.Fatalf("got streak=%d today=%v, want 3, true", streak, today)
		}
	})

	t.Run("yesterday keeps streak alive", func(t *testing.T) {
		streak, today := computeCurrentStreak([]time.Time{d(1), d(2)}, nil, now)
		if streak != 2 || today {
			t.Fatalf("got streak=%d today=%v, want 2, false", streak, today)
		}
	})

	t.Run("freeze bridges a missed day", func(t *testing.T) {
		freeze := d(1).Format("2006-01-02")
		streak, today := computeCurrentStreak([]time.Time{d(0), d(2)}, []string{freeze}, now)
		if streak != 3 || !today {
			t.Fatalf("got streak=%d today=%v, want 3, true", streak, today)
		}
	})

	t.Run("gap breaks streak", func(t *testing.T) {
		streak, today := computeCurrentStreak([]time.Time{d(2), d(3)}, nil, now)
		if streak != 0 || today {
			t.Fatalf("got streak=%d today=%v, want 0, false", streak, today)
		}
	})
}

func TestToolsEndToEnd(t *testing.T) {
	repo := newTestRepo(t)
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	// Seed profile, topic, notebook, and settings with a secret token that must NEVER be returned.
	if _, err := repo.ExecForTest(`INSERT INTO study_profiles (id, name, deadline_at, cloud_api_token) VALUES ('prof-1', 'Default', ?, 'profile-secret-xyz')`, now.AddDate(0, 1, 0).Unix()); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	if _, err := repo.ExecForTest(`
		UPDATE user_settings
		SET active_profile_id = 'prof-1',
		    cloud_api_token = 'super-secret-token-xyz',
		    target_session_words = 2500,
		    max_active_notebooks = 3
		WHERE id = 1
	`); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	if _, err := repo.ExecForTest(`
		INSERT INTO topics (id, title, start_page, end_page) VALUES ('top-1', 'Chapter 1', 1, 20)
	`); err != nil {
		t.Fatalf("insert topic: %v", err)
	}
	if err := repo.CreateNotebook("nb-1", "Designing Data-Intensive Apps", "/tmp/ddia.pdf", "pdf", "top-1", "hash1", 100, "prof-1"); err != nil {
		t.Fatalf("CreateNotebook: %v", err)
	}
	if err := repo.UpdateNotebookStudyStatus("nb-1", "active"); err != nil {
		t.Fatalf("UpdateNotebookStudyStatus nb-1: %v", err)
	}
	if err := repo.CreateNotebook("nb-2", "Completed Book", "/tmp/done.pdf", "pdf", "top-1", "hash2", 50, "prof-1"); err != nil {
		t.Fatalf("CreateNotebook 2: %v", err)
	}
	if err := repo.UpdateNotebookStudyStatus("nb-2", "completed"); err != nil {
		t.Fatalf("UpdateNotebookStudyStatus: %v", err)
	}

	// Seed one completed reading task (today), one old completed task (5 days ago), and one quiz attempt, plus one pending task.
	todayStr := now.Format("2006-01-02 15:04:05")
	oldDate := now.AddDate(0, 0, -5)
	oldStr := oldDate.Format("2006-01-02 15:04:05")
	if _, err := repo.ExecForTest(`
		INSERT INTO study_queue (id, notebook_id, topic_id, task_type, status, priority, start_page, end_page, created_at, completed_at)
		VALUES ('task-old', 'nb-1', 'top-1', 'READING', 'COMPLETED', 5, 1, 5, ?, ?)
	`, oldStr, oldStr); err != nil {
		t.Fatalf("insert old completed task: %v", err)
	}
	if _, err := repo.ExecForTest(`
		INSERT INTO study_queue (id, notebook_id, topic_id, task_type, status, priority, start_page, end_page, created_at, completed_at)
		VALUES ('task-done', 'nb-1', 'top-1', 'READING', 'COMPLETED', 5, 1, 10, ?, ?)
	`, todayStr, todayStr); err != nil {
		t.Fatalf("insert completed task: %v", err)
	}
	if _, err := repo.ExecForTest(`
		INSERT INTO study_queue (id, notebook_id, topic_id, task_type, status, priority, start_page, end_page, created_at)
		VALUES ('task-pending', 'nb-1', 'top-1', 'READING', 'PENDING', 5, 11, 20, ?)
	`, todayStr); err != nil {
		t.Fatalf("insert pending task: %v", err)
	}
	if _, err := repo.ExecForTest(`
		INSERT INTO quiz_attempts (id, task_id, score, passed, answers_json, completed_at)
		VALUES ('qa-old', 'task-old', 60, 0, '[]', ?)
	`, oldDate.Unix()); err != nil {
		t.Fatalf("insert old quiz attempt: %v", err)
	}
	if _, err := repo.ExecForTest(`
		INSERT INTO quiz_attempts (id, task_id, score, passed, answers_json, completed_at)
		VALUES ('qa-1', 'task-done', 85, 1, '[]', ?)
	`, now.Unix()); err != nil {
		t.Fatalf("insert quiz attempt: %v", err)
	}

	deps := &serverDeps{
		repo:         repo,
		ragAvailable: false,
		nowFunc:      func() time.Time { return now },
	}

	// 1. get_study_status
	_, statusOut, err := deps.handleGetStudyStatus(context.Background(), nil, StudyStatusInput{})
	if err != nil {
		t.Fatalf("handleGetStudyStatus: %v", err)
	}
	if statusOut.ActiveProfileID != "prof-1" {
		t.Fatalf("expected active profile prof-1, got %q", statusOut.ActiveProfileID)
	}
	if statusOut.CurrentStreakDays != 1 || !statusOut.CompletedToday {
		t.Fatalf("unexpected streak: days=%d today=%v", statusOut.CurrentStreakDays, statusOut.CompletedToday)
	}
	if statusOut.PendingTasks != 1 || statusOut.NextTask == nil || statusOut.NextTask.ID != "task-pending" {
		t.Fatalf("unexpected queue state: pending=%d next=%+v", statusOut.PendingTasks, statusOut.NextTask)
	}
	if statusOut.ScheduleAndGoals.TargetSessionWords != 2500 || statusOut.ScheduleAndGoals.MaxActiveNotebooks != 3 {
		t.Fatalf("unexpected schedule/goals: %+v", statusOut.ScheduleAndGoals)
	}
	if statusOut.ScheduleAndGoals.RAGSearchAvailable {
		t.Fatalf("expected RAGSearchAvailable to be false")
	}
	raw, _ := json.Marshal(statusOut)
	if strings.Contains(string(raw), "super-secret-token-xyz") {
		t.Fatalf("secret token leaked in get_study_status output!")
	}

	// 2. list_books
	_, allBooks, err := deps.handleListBooks(context.Background(), nil, ListBooksInput{})
	if err != nil {
		t.Fatalf("handleListBooks: %v", err)
	}
	if allBooks.Count != 2 {
		t.Fatalf("expected 2 books, got %d", allBooks.Count)
	}
	_, completedBooks, err := deps.handleListBooks(context.Background(), nil, ListBooksInput{Status: "completed"})
	if err != nil {
		t.Fatalf("handleListBooks filtered: %v", err)
	}
	if completedBooks.Count != 1 || completedBooks.Books[0].ID != "nb-2" {
		t.Fatalf("expected only nb-2, got %+v", completedBooks)
	}

	// 3. list_tasks
	_, tasksOut, err := deps.handleListTasks(context.Background(), nil, ListTasksInput{Status: "pending", Limit: 5})
	if err != nil {
		t.Fatalf("handleListTasks: %v", err)
	}
	if tasksOut.TotalMatching != 1 || tasksOut.Count != 1 || tasksOut.Tasks[0].ID != "task-pending" || tasksOut.Tasks[0].PageSpan != 10 {
		t.Fatalf("unexpected tasksOut: %+v", tasksOut)
	}
	if _, _, err := deps.handleListTasks(context.Background(), nil, ListTasksInput{Status: "invalid"}); err == nil {
		t.Fatalf("expected error for invalid status filter")
	}

	// 4. list_profiles (must omit cloud_api_token)
	_, profilesOut, err := deps.handleListProfiles(context.Background(), nil, ListProfilesInput{})
	if err != nil {
		t.Fatalf("handleListProfiles: %v", err)
	}
	if profilesOut.ActiveProfileID != "prof-1" || profilesOut.Count != 1 || !profilesOut.Profiles[0].IsActive {
		t.Fatalf("unexpected profilesOut: %+v", profilesOut)
	}
	profRaw, _ := json.Marshal(profilesOut)
	if strings.Contains(string(profRaw), "profile-secret-xyz") || strings.Contains(string(profRaw), "super-secret-token-xyz") {
		t.Fatalf("secret token leaked in list_profiles output!")
	}

	// 5. get_study_logs (unfiltered)
	_, logsOut, err := deps.handleGetStudyLogs(context.Background(), nil, GetStudyLogsInput{Limit: 10})
	if err != nil {
		t.Fatalf("handleGetStudyLogs: %v", err)
	}
	if len(logsOut.ReadingLogs) != 3 {
		t.Fatalf("expected 3 reading logs, got %d", len(logsOut.ReadingLogs))
	}
	if len(logsOut.QuizAttempts) != 2 || logsOut.QuizAttempts[0].Score != 85 || !logsOut.QuizAttempts[0].Passed {
		t.Fatalf("unexpected quiz attempts: %+v", logsOut.QuizAttempts)
	}

	// 6. get_study_logs (filtered by days=1 -> today only)
	_, todayLogs, err := deps.handleGetStudyLogs(context.Background(), nil, GetStudyLogsInput{Days: 1, Limit: 10})
	if err != nil {
		t.Fatalf("handleGetStudyLogs days=1: %v", err)
	}
	if todayLogs.FilterSince == "" || len(todayLogs.ReadingLogs) != 2 || len(todayLogs.QuizAttempts) != 1 || todayLogs.QuizAttempts[0].ID != "qa-1" {
		t.Fatalf("unexpected today logs: %+v", todayLogs)
	}
	if _, _, err := deps.handleGetStudyLogs(context.Background(), nil, GetStudyLogsInput{Days: 1, Since: "2026-12-19"}); err == nil {
		t.Fatalf("expected error when both days and since are set")
	}
}

func TestSearchKnowledgeOmittedWhenRAGDisabled(t *testing.T) {
	repo := newTestRepo(t)
	s := mcp.NewServer(&mcp.Implementation{Name: "studyloop", Version: "test"}, nil)
	registerTools(s, &serverDeps{repo: repo, ragAvailable: false})

	t1, t2 := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() { _ = s.Run(ctx, t1) }()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0"}, nil)
	session, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}
	defer func() { _ = session.Close() }()

	res, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	names := make(map[string]bool, len(res.Tools))
	for _, tool := range res.Tools {
		names[tool.Name] = true
	}
	for _, required := range []string{"get_study_status", "list_books", "list_tasks", "list_profiles", "get_study_logs"} {
		if !names[required] {
			t.Fatalf("missing required tool %q in %v", required, names)
		}
	}
	if names["search_knowledge"] {
		t.Fatalf("search_knowledge must NOT be registered when RAG is disabled")
	}

	for _, tool := range res.Tools {
		raw, err := json.Marshal(tool.OutputSchema)
		if err != nil {
			t.Fatalf("marshal OutputSchema for %s: %v", tool.Name, err)
		}
		var doc any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("unmarshal OutputSchema for %s: %v", tool.Name, err)
		}
		assertNoArrayTypes(t, tool.Name, doc)
	}
}

func assertNoArrayTypes(t *testing.T, path string, node any) {
	t.Helper()
	switch v := node.(type) {
	case map[string]any:
		if typ, ok := v["type"].([]any); ok {
			t.Fatalf("%s has non-portable array type %v; expected anyOf branches", path, typ)
		}
		for k, child := range v {
			assertNoArrayTypes(t, path+"."+k, child)
		}
	case []any:
		for _, item := range v {
			assertNoArrayTypes(t, path+"[]", item)
		}
	}
}

func TestGetStudyStatusDueFlashcardsMatchesSharedSummary(t *testing.T) {
	repo := newTestRepo(t)
	ist := time.FixedZone("IST", 5*3600+30*60)
	now := time.Date(2027, 1, 1, 18, 12, 52, 0, ist)
	endOfDay := db.LocalEndOfDayUnix(now)

	// Profiles, topics, notebooks
	for _, p := range []string{"prof-a", "prof-b"} {
		if _, err := repo.ExecForTest(`INSERT INTO study_profiles (id, name, deadline_at) VALUES (?, ?, ?)`, p, p, now.AddDate(0, 1, 0).Unix()); err != nil {
			t.Fatalf("insert profile %s: %v", p, err)
		}
	}
	if _, err := repo.ExecForTest(`UPDATE user_settings SET active_profile_id = 'prof-a' WHERE id = 1`); err != nil {
		t.Fatalf("update active profile: %v", err)
	}
	for _, top := range []string{"top-a", "top-b"} {
		if _, err := repo.ExecForTest(`INSERT INTO topics (id, title, start_page, end_page) VALUES (?, ?, 1, 10)`, top, top); err != nil {
			t.Fatalf("insert topic %s: %v", top, err)
		}
	}
	if err := repo.CreateNotebook("nb-a", "NB A", "/tmp/a.pdf", "pdf", "top-a", "hash-a", 10, "prof-a"); err != nil {
		t.Fatalf("CreateNotebook nb-a: %v", err)
	}
	if err := repo.CreateNotebook("nb-b", "NB B", "/tmp/b.pdf", "pdf", "top-b", "hash-b", 10, "prof-b"); err != nil {
		t.Fatalf("CreateNotebook nb-b: %v", err)
	}

	// Active review task in prof-a with 19 pending cards
	if _, err := repo.ExecForTest(`
		INSERT INTO study_queue (id, notebook_id, topic_id, task_type, status, priority, payload_json)
		VALUES ('task-rev-a', 'nb-a', 'top-a', 'FLASHCARD_REVIEW', 'ACTIVE', 1, '{"card_count":19}')
	`); err != nil {
		t.Fatalf("insert review task: %v", err)
	}
	for i := 1; i <= 19; i++ {
		cid := "card-a-sess-" + string(rune('a'+i-1))
		if _, err := repo.ExecForTest(`
			INSERT INTO fsrs_cards (id, topic_id, prompt, answer, due_at, suspended, state_json)
			VALUES (?, 'top-a', ?, 'A', ?, 0, '{"state_code":2,"stability":1,"difficulty":5}')
		`, cid, "Prompt "+cid, now.Unix()-3600); err != nil {
			t.Fatalf("insert session card: %v", err)
		}
		if _, err := repo.ExecForTest(`
			INSERT INTO review_task_cards (task_id, card_id, status) VALUES ('task-rev-a', ?, 'pending')
		`, cid); err != nil {
			t.Fatalf("link session card: %v", err)
		}
	}

	// 2 unlinked cards due before now + 1 due later today (before IST midnight) + 1 due tomorrow + 1 suspended
	for _, tc := range []struct {
		id        string
		due       int64
		suspended int
	}{
		{"card-a-past-1", now.Unix() - 600, 0},
		{"card-a-past-2", now.Unix() - 120, 0},
		{"card-a-later-today", now.Unix() + 3600, 0}, // 19:12 IST (same day, after now)
		{"card-a-tomorrow", endOfDay + 60, 0},
		{"card-a-suspended", now.Unix() - 600, 1},
	} {
		if _, err := repo.ExecForTest(`
			INSERT INTO fsrs_cards (id, topic_id, prompt, answer, due_at, suspended, state_json)
			VALUES (?, 'top-a', ?, 'A', ?, ?, '{"state_code":2,"stability":1,"difficulty":5}')
		`, tc.id, "Prompt "+tc.id, tc.due, tc.suspended); err != nil {
			t.Fatalf("insert card %s: %v", tc.id, err)
		}
	}

	// 4 due cards in prof-b (must NOT bleed into prof-a, and must be returned when profile_id='prof-b')
	for i := 1; i <= 4; i++ {
		cid := "card-b-" + string(rune('0'+i))
		if _, err := repo.ExecForTest(`
			INSERT INTO fsrs_cards (id, topic_id, prompt, answer, due_at, suspended, state_json)
			VALUES (?, 'top-b', ?, 'A', ?, 0, '{"state_code":2,"stability":1,"difficulty":5}')
		`, cid, "Prompt "+cid, now.Unix()-60); err != nil {
			t.Fatalf("insert prof-b card: %v", err)
		}
	}

	deps := &serverDeps{
		repo:    repo,
		nowFunc: func() time.Time { return now },
	}

	_, statusA, err := deps.handleGetStudyStatus(context.Background(), nil, StudyStatusInput{})
	if err != nil {
		t.Fatalf("handleGetStudyStatus prof-a: %v", err)
	}
	wantA, err := repo.GetDueFlashcardSummaryForProfile("prof-a", endOfDay)
	if err != nil {
		t.Fatalf("GetDueFlashcardSummaryForProfile prof-a: %v", err)
	}
	if wantA.InSessionPending != 19 || wantA.UnlinkedDue != 3 || wantA.TotalDue != 22 {
		t.Fatalf("unexpected shared summary for prof-a: %+v", wantA)
	}
	if statusA.DueFlashcards != wantA.TotalDue {
		t.Fatalf("MCP due_flashcards=%d does not match shared summary TotalDue=%d", statusA.DueFlashcards, wantA.TotalDue)
	}

	_, statusB, err := deps.handleGetStudyStatus(context.Background(), nil, StudyStatusInput{ProfileID: "prof-b"})
	if err != nil {
		t.Fatalf("handleGetStudyStatus prof-b: %v", err)
	}
	if statusB.DueFlashcards != 4 {
		t.Fatalf("expected prof-b due_flashcards=4, got %d", statusB.DueFlashcards)
	}
}
