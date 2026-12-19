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
