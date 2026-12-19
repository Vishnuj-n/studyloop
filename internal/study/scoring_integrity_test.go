package study

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"ai-tutor/internal/db"
	"ai-tutor/internal/models"
)

func setupScoringIntegrityTestEnv(t *testing.T, llm LLMProvider) (*db.Repository, *StudyService) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "scoring_integrity_test.db")
	repo, err := db.Init(dbPath, "")
	if err != nil {
		t.Fatalf("failed to init db: %v", err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	if settings, err := repo.GetUserSettings(); err == nil && settings != nil {
		settings.AnalyticsEnabled = true
		if err := repo.UpdateUserSettings(*settings); err != nil {
			t.Fatalf("failed to enable analytics for test: %v", err)
		}
	}

	svc := NewStudyService(Config{
		Repo:            repo,
		FastLLMProvider: llm,
	})
	return repo, svc
}

func TestEvaluateFeynmanReflection_FailsFastOnMalformedJSON(t *testing.T) {
	llm := &dummyLLM{
		model:  "test-fast",
		answer: "not valid json at all",
	}
	_, svc := setupScoringIntegrityTestEnv(t, llm)

	fb, err := svc.EvaluateFeynmanReflection("", 0, 0, "I learned how gradients flow backward.")
	if err == nil {
		t.Fatalf("expected error on malformed JSON, got nil (feedback=%+v)", fb)
	}
	if fb != nil {
		t.Fatalf("expected nil feedback on malformed JSON, got %+v", fb)
	}
}

func TestEvaluateFeynmanReflection_FailsFastOnMissingCalibration(t *testing.T) {
	cases := []struct {
		name   string
		answer string
	}{
		{
			name:   "missing_field",
			answer: `{"strengths":["Good"],"gaps":[],"summary":"Ok"}`,
		},
		{
			name:   "empty_string",
			answer: `{"strengths":["Good"],"gaps":[],"calibration":"","summary":"Ok"}`,
		},
		{
			name:   "whitespace_only",
			answer: `{"strengths":["Good"],"gaps":[],"calibration":"   ","summary":"Ok"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, svc := setupScoringIntegrityTestEnv(t, &dummyLLM{
				model:  "test-fast",
				answer: tc.answer,
			})
			fb, err := svc.EvaluateFeynmanReflection("", 0, 0, "I understand backprop.")
			if err == nil {
				t.Fatalf("expected error when calibration is missing/empty, got nil (feedback=%+v)", fb)
			}
			if fb != nil {
				t.Fatalf("expected nil feedback when calibration is missing/empty, got %+v", fb)
			}
		})
	}
}

func TestEvaluateFeynmanReflection_ValidJSON(t *testing.T) {
	_, svc := setupScoringIntegrityTestEnv(t, &dummyLLM{
		model:  "test-fast",
		answer: `{"strengths":["Clear intuition"],"gaps":["Missed chain rule"],"calibration":" Partially Clear ","summary":"Mostly accurate."}`,
	})
	fb, err := svc.EvaluateFeynmanReflection("", 0, 0, "Gradients propagate backward.")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fb.Calibration != "Partially Clear" {
		t.Fatalf("expected trimmed calibration 'Partially Clear', got %q", fb.Calibration)
	}
}

func seedMilestoneExamTask(t *testing.T, repo *db.Repository, taskID string) {
	t.Helper()
	nbID := "nb-" + taskID
	topicID := "topic-" + taskID
	if err := repo.EnsureTopic(topicID, "Milestone Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := repo.CreateNotebook(nbID, "Milestone NB", "/tmp/ms.pdf", "pdf", topicID, "", 10, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := repo.InsertStudyTask(models.StudyQueueTask{
		ID:         taskID,
		NotebookID: nbID,
		TopicID:    topicID,
		TaskType:   models.StudyTaskTypeMilestoneExam,
		Status:     models.StudyTaskStatusActive,
		Priority:   0,
		StartPage:  1,
		EndPage:    5,
	}); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}
}

func TestEventCompleteMilestoneExam_ScoreValidationAndNoFakePass(t *testing.T) {
	t.Run("zero_score_does_not_become_100", func(t *testing.T) {
		repo, svc := setupScoringIntegrityTestEnv(t, nil)
		seedMilestoneExamTask(t, repo, "ms-zero")

		res, err := svc.TransitionTask(context.Background(), TransitionRequest{
			TaskID: "ms-zero",
			Event:  EventCompleteMilestoneExam,
			Score:  0,
		})
		if err != nil {
			t.Fatalf("unexpected error for score=0: %v", err)
		}
		if !res.Success {
			t.Fatalf("expected success=true, got %+v", res)
		}

		events, _, err := repo.GetUnsyncedAnalyticsEvents()
		if err != nil {
			t.Fatalf("GetUnsyncedAnalyticsEvents failed: %v", err)
		}
		var found bool
		for _, ev := range events {
			if ev.EventType != "milestone_exam_complete" {
				continue
			}
			var meta map[string]interface{}
			if err := json.Unmarshal([]byte(ev.Metadata), &meta); err != nil {
				t.Fatalf("unmarshal metadata failed: %v", err)
			}
			if meta["score"] != float64(0) {
				t.Fatalf("expected recorded score=0, got %v", meta["score"])
			}
			if meta["passed"] != false {
				t.Fatalf("expected recorded passed=false, got %v", meta["passed"])
			}
			found = true
		}
		if !found {
			t.Fatalf("expected milestone_exam_complete analytics event")
		}
		if res.Rewards != nil {
			t.Fatalf("expected nil rewards on failed milestone exam (score=0), got %+v", res.Rewards)
		}
	})

	t.Run("uses_configured_passing_score_and_ties_rewards_to_pass_fail", func(t *testing.T) {
		repo, svc := setupScoringIntegrityTestEnv(t, nil)
		settings, err := repo.GetUserSettings()
		if err != nil || settings == nil {
			t.Fatalf("GetUserSettings failed: %v", err)
		}
		settings.QuizPassingScore = 85
		if err := repo.UpdateUserSettings(*settings); err != nil {
			t.Fatalf("UpdateUserSettings failed: %v", err)
		}

		// 80 < 85 -> fail, no rewards
		seedMilestoneExamTask(t, repo, "ms-cfg-fail")
		failRes, err := svc.TransitionTask(context.Background(), TransitionRequest{
			TaskID: "ms-cfg-fail",
			Event:  EventCompleteMilestoneExam,
			Score:  80,
		})
		if err != nil {
			t.Fatalf("unexpected error for score=80: %v", err)
		}
		if failRes.Rewards != nil {
			t.Fatalf("expected nil rewards when score=80 < configured passing_score=85, got %+v", failRes.Rewards)
		}

		// 85 >= 85 -> pass, receives rewards
		seedMilestoneExamTask(t, repo, "ms-cfg-pass")
		passRes, err := svc.TransitionTask(context.Background(), TransitionRequest{
			TaskID: "ms-cfg-pass",
			Event:  EventCompleteMilestoneExam,
			Score:  85,
		})
		if err != nil {
			t.Fatalf("unexpected error for score=85: %v", err)
		}
		if passRes.Rewards == nil || passRes.Rewards.XPEarned <= 0 {
			t.Fatalf("expected positive rewards when score=85 >= configured passing_score=85, got %+v", passRes.Rewards)
		}
	})

	t.Run("invalid_scores_fail_fast_without_completing_task", func(t *testing.T) {
		for _, invalidScore := range []int{-1, -10, 101} {
			repo, svc := setupScoringIntegrityTestEnv(t, nil)
			taskID := "ms-invalid"
			seedMilestoneExamTask(t, repo, taskID)

			_, err := svc.TransitionTask(context.Background(), TransitionRequest{
				TaskID: taskID,
				Event:  EventCompleteMilestoneExam,
				Score:  invalidScore,
			})
			if err == nil {
				t.Fatalf("expected error for invalid score %d, got nil", invalidScore)
			}

			task, getErr := repo.GetTaskByID(taskID)
			if getErr != nil {
				t.Fatalf("GetTaskByID failed: %v", getErr)
			}
			if task.Status != models.StudyTaskStatusActive {
				t.Fatalf("expected task status to remain ACTIVE after invalid score %d, got %s", invalidScore, task.Status)
			}
		}
	})

	t.Run("passing_score_recorded_accurately", func(t *testing.T) {
		repo, svc := setupScoringIntegrityTestEnv(t, nil)
		seedMilestoneExamTask(t, repo, "ms-pass")

		_, err := svc.TransitionTask(context.Background(), TransitionRequest{
			TaskID: "ms-pass",
			Event:  EventCompleteMilestoneExam,
			Score:  80,
		})
		if err != nil {
			t.Fatalf("unexpected error for score=80: %v", err)
		}

		events, _, err := repo.GetUnsyncedAnalyticsEvents()
		if err != nil {
			t.Fatalf("GetUnsyncedAnalyticsEvents failed: %v", err)
		}
		var found bool
		for _, ev := range events {
			if ev.EventType != "milestone_exam_complete" {
				continue
			}
			var meta map[string]interface{}
			if err := json.Unmarshal([]byte(ev.Metadata), &meta); err != nil {
				t.Fatalf("unmarshal metadata failed: %v", err)
			}
			if meta["score"] != float64(80) || meta["passed"] != true {
				t.Fatalf("expected score=80 passed=true, got %+v", meta)
			}
			found = true
		}
		if !found {
			t.Fatalf("expected milestone_exam_complete analytics event")
		}
	})
}

func TestCompleteExaminerTask_PreservesInitialUnassistedScore(t *testing.T) {
	repo, svc := setupScoringIntegrityTestEnv(t, nil)
	nbID := "nb-exam-sep"
	topicID := "topic-exam-sep"
	taskID := "task-exam-sep"
	qID := "q-exam-sep"

	if err := repo.EnsureTopic(topicID, "Examiner Sep Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := repo.CreateNotebook(nbID, "Examiner Sep NB", "/tmp/es.pdf", "pdf", topicID, "", 10, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := repo.InsertStudyTask(models.StudyQueueTask{
		ID:         taskID,
		NotebookID: nbID,
		TopicID:    topicID,
		TaskType:   models.StudyTaskTypeQuiz,
		Status:     models.StudyTaskStatusActive,
		Priority:   0,
		StartPage:  1,
		EndPage:    5,
		PayloadJSON: `{"mode":"examiner_only","passing_score":70}`,
	}); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}
	if err := repo.CreateWrittenQuestion(models.WrittenQuestion{
		ID:      qID,
		TopicID: topicID,
		Prompt:  "Explain why gradients vanish.",
	}); err != nil {
		t.Fatalf("CreateWrittenQuestion failed: %v", err)
	}

	tx, err := repo.Begin()
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	initScore := 4
	if err := repo.SaveWrittenAnswerAttemptTx(tx, db.WrittenAnswerRecord{
		QuestionID:   qID,
		Score:        initScore,
		AttemptType:  "initial",
		InitialScore: &initScore,
		Feedback:     "Missed chain rule",
		UserAnswer:   "Unassisted attempt",
	}); err != nil {
		_ = tx.Rollback()
		t.Fatalf("save initial attempt failed: %v", err)
	}
	if err := repo.SaveWrittenAnswerAttemptTx(tx, db.WrittenAnswerRecord{
		QuestionID:   qID,
		Score:        9,
		AttemptType:  "follow_up",
		InitialScore: &initScore,
		Feedback:     "Improved after probe",
		UserAnswer:   "Unassisted attempt\n\n[Follow-up]\nAssisted answer",
	}); err != nil {
		_ = tx.Rollback()
		t.Fatalf("save follow-up attempt failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	res := svc.CompleteExaminerTask(taskID, qID)
	if res["error"] != nil {
		t.Fatalf("CompleteExaminerTask failed: %v", res["error"])
	}
	if res["score"] != 40 || res["initial_score"] != 40 {
		t.Fatalf("expected mastery score/initial_score=40 (unassisted), got %+v", res)
	}
	if res["follow_up_score"] != 90 {
		t.Fatalf("expected follow_up_score=90, got %+v", res)
	}
	if res["is_assisted"] != true {
		t.Fatalf("expected is_assisted=true, got %+v", res)
	}
	if res["passed"] != false {
		t.Fatalf("expected passed=false based on unassisted initial score 40 < 70, got %+v", res)
	}
}
