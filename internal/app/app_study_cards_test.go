package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ai-tutor/internal/models"
)

func TestBuildSocraticRemedialPrompt_Integration(t *testing.T) {
	app := newTestApp(t)

	if err := app.repo.EnsureTopic("topic-1", "Topic 1"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := app.repo.CreateNotebook("nb-1", "Notebook 1", "/path", "pdf", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	task := models.StudyQueueTask{
		ID:          "task-1",
		TopicID:     "topic-1",
		NotebookID:  "nb-1",
		PayloadJSON: `{"failed_questions":[{"prompt":"What is a queue?","options":["A","B"],"user_answer":"B","correct_answer":"A"},{"prompt":"Why?","correct_answer":"Because"}]}`,
	}

	got, err := buildSocraticRemedialPrompt(app.repo, task)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wantPhrases := []string{
		"You are an expert, encouraging, and highly adaptive AI Tutor (Feynman / Socratic method).",
		"1. Question: What is a queue?",
		"   Options: A, B",
		"   My Answer: B",
		"   Correct Answer: A",
		"2. Question: Why?",
		"   My Answer: (No answer)",
		"   Correct Answer: Because",
		"1. Identify the Patterns:",
		"2. Teach the Missing Concepts:",
		"3. Check for Understanding (Active Recall):",
	}

	for _, phrase := range wantPhrases {
		if !strings.Contains(got, phrase) {
			t.Errorf("expected prompt to contain %q, but was not found.\nGot:\n%s", phrase, got)
		}
	}
}

func TestDayBoundaryReviewScheduling(t *testing.T) {
	app := newTestApp(t)

	// Verify clientEndOfDayUnix calculates a future cutoff for today
	tzOffset := -330 // IST is UTC+5:30 -> offset -330
	cutoff := clientEndOfDayUnix(tzOffset)
	nowUnix := time.Now().Unix()
	if cutoff <= nowUnix {
		t.Fatalf("expected cutoff %d to be strictly in future relative to %d", cutoff, nowUnix)
	}

	// Create notebook and cards with due_at set within today's window
	if err := app.repo.EnsureTopic("topic-day-boundary", "Topic Day Boundary"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := app.repo.CreateNotebook("nb-day-boundary", "Notebook Day Boundary", "/path", "pdf", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := app.repo.EnsureNotebookTopic("nb-day-boundary", "topic-day-boundary"); err != nil {
		t.Fatalf("EnsureNotebookTopic failed: %v", err)
	}

	// Card due strictly between current Unix time and cutoff
	cardID := "card-day-boundary-1"
	cardDue := nowUnix + (cutoff-nowUnix)/2
	if cardDue <= nowUnix {
		cardDue = nowUnix + 1
	}
	_, err := testRepo.ExecForTest(`
		INSERT INTO fsrs_cards (id, topic_id, prompt, answer, due_at, state_json)
		VALUES (?, ?, ?, ?, ?, ?)
	`, cardID, "topic-day-boundary", "Q", "A", cardDue, `{"state_code":2,"stability":1,"difficulty":5}`)
	if err != nil {
		t.Fatalf("insert card failed: %v", err)
	}

	// GetTodayPlan with timezoneOffsetMinutes should detect card due today
	planRes := app.GetTodayPlan(tzOffset)
	dueCards, _ := planRes["due_review_cards"].(int)
	if dueCards < 1 {
		t.Fatalf("expected at least 1 due card under day-boundary, got %d (plan: %#v)", dueCards, planRes)
	}
}

func TestTodayPlanReflectsRemainingReviewCardsAfterPartialReview(t *testing.T) {
	app := newTestApp(t)

	if err := app.repo.EnsureTopic("topic-partial", "Topic Partial"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := app.repo.CreateNotebook("nb-partial", "Notebook Partial", "/path", "pdf", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := app.repo.EnsureNotebookTopic("nb-partial", "topic-partial"); err != nil {
		t.Fatalf("EnsureNotebookTopic failed: %v", err)
	}

	nowUnix := time.Now().Unix()
	cards := []string{"card-p1", "card-p2", "card-p3"}
	for i, cid := range cards {
		_, err := testRepo.ExecForTest(`
			INSERT INTO fsrs_cards (id, topic_id, prompt, answer, due_at, state_json)
			VALUES (?, ?, ?, ?, ?, ?)
		`, cid, "topic-partial", fmt.Sprintf("Q%d", i+1), "A", nowUnix-10, `{"state_code":2,"stability":1,"difficulty":5}`)
		if err != nil {
			t.Fatalf("insert card failed: %v", err)
		}
	}

	// 1. Initial plan creates the review task with 3 cards
	plan1 := app.GetTodayPlan(0)
	if dueCards, _ := plan1["due_review_cards"].(int); dueCards != 3 {
		t.Fatalf("expected 3 due cards initially, got %d", dueCards)
	}

	taskID := ""
	tasks, ok := plan1["tasks"].([]models.ScheduledTask)
	if !ok || len(tasks) == 0 {
		t.Fatalf("expected tasks in plan: %#v", plan1)
	}
	for _, tk := range tasks {
		if tk.ActionType == "flashcard_review" {
			taskID = tk.ID
			break
		}
	}
	if taskID == "" {
		t.Fatalf("expected flashcard_review task in plan")
	}

	// 2. User reviews 1 card out of 3
	revRes := app.RecordCardReview(taskID, "card-p1", 3)
	if revRes["error"] != nil {
		t.Fatalf("RecordCardReview failed: %v", revRes["error"])
	}

	// 3. Re-querying GetTodayPlan should immediately reflect 2 cards remaining
	plan2 := app.GetTodayPlan(0)
	if dueCards, _ := plan2["due_review_cards"].(int); dueCards != 2 {
		t.Fatalf("expected 2 due cards after reviewing 1 card, got %d", dueCards)
	}
}

func TestDueFlashcardCountConsistencyOddSessionAndEndOfDay(t *testing.T) {
	app := newTestApp(t)

	// Reproduces the exact reported drift:
	// - 19 pending cards linked to an active FLASHCARD_REVIEW task (odd count previously rounded up to 20 via estimate_minutes)
	// - 2 unlinked cards due before now
	// - 1 unlinked card due later today (between now and local end-of-day)
	// - 1 unlinked card due tomorrow (excluded)
	// - 1 suspended card due before now (excluded)
	const tzOffset = -330 // IST (UTC+05:30)
	cutoff := clientEndOfDayUnix(tzOffset)
	nowUnix := time.Now().Unix()

	if err := app.repo.EnsureTopic("topic-drift", "Topic Drift"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := app.repo.CreateNotebook("nb-drift", "Notebook Drift", "/path", "pdf", "topic-drift", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := app.repo.EnsureNotebookTopic("nb-drift", "topic-drift"); err != nil {
		t.Fatalf("EnsureNotebookTopic failed: %v", err)
	}

	// Create an active review session task with 19 pending linked cards.
	if err := app.repo.InsertStudyTask(models.StudyQueueTask{
		ID:          "task-review-19",
		NotebookID:  "nb-drift",
		TopicID:     "topic-drift",
		TaskType:    models.StudyTaskTypeFlashcardReview,
		Status:      models.StudyTaskStatusActive,
		Priority:    1,
		PayloadJSON: `{"card_count":19}`,
	}); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}
	for i := 1; i <= 19; i++ {
		cid := fmt.Sprintf("card-session-%d", i)
		if _, err := testRepo.ExecForTest(`
			INSERT INTO fsrs_cards (id, topic_id, prompt, answer, due_at, suspended, state_json)
			VALUES (?, 'topic-drift', ?, 'A', ?, 0, '{"state_code":2,"stability":1,"difficulty":5}')
		`, cid, fmt.Sprintf("SQ%d", i), nowUnix-3600); err != nil {
			t.Fatalf("insert session card %s: %v", cid, err)
		}
		if _, err := testRepo.ExecForTest(`
			INSERT INTO review_task_cards (task_id, card_id, status)
			VALUES ('task-review-19', ?, 'pending')
		`, cid); err != nil {
			t.Fatalf("link session card %s: %v", cid, err)
		}
	}

	// 2 unlinked cards already past due
	for i := 1; i <= 2; i++ {
		if _, err := testRepo.ExecForTest(`
			INSERT INTO fsrs_cards (id, topic_id, prompt, answer, due_at, suspended, state_json)
			VALUES (?, 'topic-drift', ?, 'A', ?, 0, '{"state_code":2,"stability":1,"difficulty":5}')
		`, fmt.Sprintf("card-overdue-%d", i), fmt.Sprintf("OQ%d", i), nowUnix-120); err != nil {
			t.Fatalf("insert overdue card: %v", err)
		}
	}
	// 1 unlinked card due later today before local midnight
	laterToday := nowUnix + (cutoff-nowUnix)/2
	if laterToday <= nowUnix {
		laterToday = nowUnix + 1
	}
	if _, err := testRepo.ExecForTest(`
		INSERT INTO fsrs_cards (id, topic_id, prompt, answer, due_at, suspended, state_json)
		VALUES ('card-later-today', 'topic-drift', 'LQ', 'A', ?, 0, '{"state_code":2,"stability":1,"difficulty":5}')
	`, laterToday); err != nil {
		t.Fatalf("insert later-today card: %v", err)
	}
	// 1 unlinked card due tomorrow (must NOT count)
	if _, err := testRepo.ExecForTest(`
		INSERT INTO fsrs_cards (id, topic_id, prompt, answer, due_at, suspended, state_json)
		VALUES ('card-tomorrow', 'topic-drift', 'TQ', 'A', ?, 0, '{"state_code":2,"stability":1,"difficulty":5}')
	`, cutoff+3600); err != nil {
		t.Fatalf("insert tomorrow card: %v", err)
	}
	// 1 suspended card due in the past (must NOT count)
	if _, err := testRepo.ExecForTest(`
		INSERT INTO fsrs_cards (id, topic_id, prompt, answer, due_at, suspended, state_json)
		VALUES ('card-suspended', 'topic-drift', 'XQ', 'A', ?, 1, '{"state_code":2,"stability":1,"difficulty":5}')
	`, nowUnix-3600); err != nil {
		t.Fatalf("insert suspended card: %v", err)
	}

	plan := app.GetTodayPlan(tzOffset)
	dueReviewCards, _ := plan["due_review_cards"].(int)
	totalDueReviewCards, _ := plan["total_due_review_cards"].(int)
	remainingOverdue := totalDueReviewCards - dueReviewCards

	if dueReviewCards != 19 {
		t.Fatalf("expected due_review_cards=19 (matching session card count), got %d", dueReviewCards)
	}
	if totalDueReviewCards != 22 {
		t.Fatalf("expected total_due_review_cards=22 (19 in-session + 3 unlinked), got %d", totalDueReviewCards)
	}
	if remainingOverdue != 3 {
		t.Fatalf("expected remaining overdue=3, got %d", remainingOverdue)
	}

	// Verify subtitle matches big counter exactly.
	tasks, _ := plan["tasks"].([]models.ScheduledTask)
	foundReviewTask := false
	for _, tk := range tasks {
		if tk.ID == "task-review-19" {
			foundReviewTask = true
			wantMeta := "Spaced repetition review (19 cards)"
			if tk.Meta != wantMeta {
				t.Fatalf("expected review task meta %q, got %q", wantMeta, tk.Meta)
			}
		}
	}
	if !foundReviewTask {
		t.Fatalf("expected task-review-19 in TodayPlan tasks")
	}

	// Verify the shared source-of-truth helper agrees identically.
	summary, err := app.repo.GetDueFlashcardSummaryForProfile("", cutoff)
	if err != nil {
		t.Fatalf("GetDueFlashcardSummaryForProfile failed: %v", err)
	}
	if summary.InSessionPending != dueReviewCards || summary.UnlinkedDue != remainingOverdue || summary.TotalDue != totalDueReviewCards {
		t.Fatalf("summary %+v does not match plan (due=%d remaining=%d total=%d)", summary, dueReviewCards, remainingOverdue, totalDueReviewCards)
	}
}

func TestCompleteMilestoneExam_WiresScoreAndTiesRewards(t *testing.T) {
	app := newTestApp(t)

	if err := app.repo.EnsureTopic("topic-ms-app", "Topic MS"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := app.repo.CreateNotebook("nb-ms-app", "NB MS", "/path", "pdf", "topic-ms-app", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	// Failing score (50 < default 70) -> no rewards
	if err := app.repo.InsertStudyTask(models.StudyQueueTask{
		ID:         "ms-app-fail",
		NotebookID: "nb-ms-app",
		TopicID:    "topic-ms-app",
		TaskType:   models.StudyTaskTypeMilestoneExam,
		Status:     models.StudyTaskStatusActive,
		StartPage:  1,
		EndPage:    5,
	}); err != nil {
		t.Fatalf("InsertStudyTask fail task failed: %v", err)
	}
	failRes := app.CompleteMilestoneExam("ms-app-fail", 50)
	if failRes["error"] != nil {
		t.Fatalf("CompleteMilestoneExam(fail) unexpected error: %v", failRes["error"])
	}
	if failRes["rewards"] != (*models.RewardPayload)(nil) && failRes["rewards"] != nil {
		t.Fatalf("expected nil rewards on failed milestone exam, got %#v", failRes["rewards"])
	}

	// Passing score (85 >= default 70) -> positive rewards
	if err := app.repo.InsertStudyTask(models.StudyQueueTask{
		ID:         "ms-app-pass",
		NotebookID: "nb-ms-app",
		TopicID:    "topic-ms-app",
		TaskType:   models.StudyTaskTypeMilestoneExam,
		Status:     models.StudyTaskStatusActive,
		StartPage:  1,
		EndPage:    5,
	}); err != nil {
		t.Fatalf("InsertStudyTask pass task failed: %v", err)
	}
	passRes := app.CompleteMilestoneExam("ms-app-pass", 85)
	if passRes["error"] != nil {
		t.Fatalf("CompleteMilestoneExam(pass) unexpected error: %v", passRes["error"])
	}
	rewards, ok := passRes["rewards"].(*models.RewardPayload)
	if !ok || rewards == nil || rewards.XPEarned <= 0 {
		t.Fatalf("expected positive rewards on passing milestone exam, got %#v", passRes["rewards"])
	}
}

