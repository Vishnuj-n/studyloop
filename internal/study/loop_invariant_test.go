package study

import (
	"testing"
	"time"

	"ai-tutor/internal/models"
	"ai-tutor/internal/scheduler"
)

// TestFullLearnerLoopInvariants guards against silent P0 regressions across
// multi-session flashcards, range-scoped rescue deletion, and Again lapses.
// (Examiner unassisted score preservation and Milestone pass/fail rewards are
// asserted in scoring_integrity_test.go.)
func TestFullLearnerLoopInvariants(t *testing.T) {
	repo, svc := setupScoringIntegrityTestEnv(t, nil)
	now := time.Now().Unix()

	const (
		nbID    = "nb-loop"
		topicID = "topic-loop"
	)
	if err := repo.EnsureTopic(topicID, "Loop Chapter"); err != nil {
		t.Fatalf("EnsureTopic: %v", err)
	}
	if err := repo.CreateNotebook(nbID, "Loop NB", "/tmp/loop.pdf", "pdf", topicID, "", 30, ""); err != nil {
		t.Fatalf("CreateNotebook: %v", err)
	}
	if err := repo.LinkNotebookTopics(nbID, []string{topicID}); err != nil {
		t.Fatalf("LinkNotebookTopics: %v", err)
	}

	// Seed two chunks in different page ranges (Session 1: p.1-10, Session 2: p.11-20).
	if _, err := repo.ExecForTest(`
		INSERT INTO chunks (id, topic_id, chunk_text, page_num) VALUES
			('chunk-s1', ?, 'Session 1 concept: replication logs.', 2),
			('chunk-s2', ?, 'Session 2 concept: consensus quorums.', 15)
	`, topicID, topicID); err != nil {
		t.Fatalf("seed chunks: %v", err)
	}

	defaultState := models.FlashcardState{StateCode: 2, Stability: 1.0, Difficulty: 5.0}

	// 1. Session 1 + Session 2 cards in same topic must BOTH persist (no whole-topic discard).
	c1 := models.Flashcard{ID: "card-s1", TopicID: topicID, SourceChunkID: "chunk-s1", Prompt: "Q1?", Answer: "A1", DueAt: now - 3600}
	if _, _, err := repo.GetOrCreateFlashcardsForTopic(topicID, []models.Flashcard{c1}, map[string]models.FlashcardState{c1.ID: defaultState}); err != nil {
		t.Fatalf("insert session 1 card: %v", err)
	}
	c2 := models.Flashcard{ID: "card-s2", TopicID: topicID, SourceChunkID: "chunk-s2", Prompt: "Q2?", Answer: "A2", DueAt: now - 3600}
	if _, _, err := repo.GetOrCreateFlashcardsForTopic(topicID, []models.Flashcard{c2}, map[string]models.FlashcardState{c2.ID: defaultState}); err != nil {
		t.Fatalf("insert session 2 card: %v", err)
	}
	total, err := repo.CountFlashcardsForTopic(topicID)
	if err != nil {
		t.Fatalf("CountFlashcardsForTopic: %v", err)
	}
	if total != 2 {
		t.Fatalf("expected 2 cards across sessions 1 & 2, got %d", total)
	}

	// 2. Failing Session 2 triggers rescue: deletes ONLY p.11-20, Session 1 card survives.
	failedTask := models.StudyQueueTask{
		ID:         "quiz-s2",
		NotebookID: nbID,
		TopicID:    topicID,
		TaskType:   models.StudyTaskTypeQuiz,
		Status:     models.StudyTaskStatusActive,
		StartPage:  11,
		EndPage:    20,
	}
	if err := repo.InsertStudyTask(failedTask); err != nil {
		t.Fatalf("InsertStudyTask quiz-s2: %v", err)
	}
	tx, err := repo.Begin()
	if err != nil {
		t.Fatalf("Begin tx: %v", err)
	}
	attempt := models.QuizAttemptRecord{ID: "att-s2", TaskID: failedTask.ID, Score: 40, Passed: false, CompletedAt: now}
	_, _, _, _ = svc.triggerSocraticRescueHandoffTx(tx, failedTask, &attempt, []models.FailedQuestionDetail{
		{Prompt: "Define quorum", UserAnswer: "wrong", CorrectAnswer: "majority"},
	})
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit rescue tx: %v", err)
	}
	remainingTotal, err := repo.CountFlashcardsForTopic(topicID)
	if err != nil {
		t.Fatalf("CountFlashcardsForTopic after rescue: %v", err)
	}
	if remainingTotal != 1 {
		t.Fatalf("expected only session 1 card to survive rescue, got total=%d", remainingTotal)
	}

	// 3. Pressing Again on surviving card keeps it pending in review session and logs FSRS lapse.
	revTask, _, err := repo.CreateReviewSession(nbID)
	if err != nil || revTask == nil {
		t.Fatalf("CreateReviewSession: task=%v err=%v", revTask, err)
	}
	remaining, err := svc.RecordCardReview(revTask.ID, c1.ID, scheduler.Again)
	if err != nil {
		t.Fatalf("RecordCardReview(Again): %v", err)
	}
	if remaining != 1 {
		t.Fatalf("expected remaining=1 after Again, got %d", remaining)
	}
	session, err := svc.GetReviewSession(revTask.ID)
	if err != nil {
		t.Fatalf("GetReviewSession: %v", err)
	}
	if session.CurrentCard == nil || session.CurrentCard.CardID != c1.ID || session.CurrentCard.Status != models.ReviewTaskCardStatusPending {
		t.Fatalf("expected surviving card %s to stay pending after Again, got %#v", c1.ID, session.CurrentCard)
	}
}
