package db

import (
	"path/filepath"
	"testing"

	"ai-tutor/internal/models"
)

func TestWrittenAnswerAttemptSeparation(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "assessment_repo_test.db")
	repo, err := Init(dbPath, "")
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer func() { _ = repo.Close() }()

	if err := repo.EnsureTopic("topic-wa", "Topic WA"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	q := models.WrittenQuestion{
		ID:      "q-wa-1",
		TopicID: "topic-wa",
		Prompt:  "Explain backpropagation.",
	}
	if err := repo.CreateWrittenQuestion(q); err != nil {
		t.Fatalf("CreateWrittenQuestion failed: %v", err)
	}

	tx, err := repo.Begin()
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	initScore := 4
	if err := repo.SaveWrittenAnswerAttemptTx(tx, WrittenAnswerRecord{
		QuestionID:   q.ID,
		Score:        initScore,
		AttemptType:  "initial",
		InitialScore: &initScore,
		Feedback:     "Partial grasp",
		UserAnswer:   "First unassisted answer",
	}); err != nil {
		_ = tx.Rollback()
		t.Fatalf("save initial attempt failed: %v", err)
	}
	if err := repo.SaveWrittenAnswerAttemptTx(tx, WrittenAnswerRecord{
		QuestionID:   q.ID,
		Score:        9,
		AttemptType:  "follow_up",
		InitialScore: &initScore,
		Feedback:     "Strong follow-up",
		UserAnswer:   "First unassisted answer\n\n[Follow-up]\nClarified chain rule",
	}); err != nil {
		_ = tx.Rollback()
		t.Fatalf("save follow-up attempt failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	initAns, err := repo.GetInitialWrittenAnswerByQuestionID(q.ID)
	if err != nil {
		t.Fatalf("GetInitialWrittenAnswerByQuestionID failed: %v", err)
	}
	if initAns == nil || initAns.Score != 4 {
		t.Fatalf("expected initial score=4, got %+v", initAns)
	}

	latest, err := repo.GetLatestWrittenAnswerAttemptByQuestionID(q.ID)
	if err != nil {
		t.Fatalf("GetLatestWrittenAnswerAttemptByQuestionID failed: %v", err)
	}
	if latest == nil {
		t.Fatalf("expected latest answer record, got nil")
	}
	if latest.AttemptType != "follow_up" {
		t.Fatalf("expected attempt_type=follow_up, got %q", latest.AttemptType)
	}
	if latest.Score != 9 {
		t.Fatalf("expected latest follow-up score=9, got %d", latest.Score)
	}
	if latest.InitialScore == nil || *latest.InitialScore != 4 {
		t.Fatalf("expected preserved initial_score=4, got %+v", latest.InitialScore)
	}
}
