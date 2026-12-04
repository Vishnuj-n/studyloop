package study

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"ai-tutor/internal/db"
	"ai-tutor/internal/models"
)

func setupFeynmanOnlyTestEnv(t *testing.T, llm LLMProvider) (*db.Repository, *StudyService) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "feynman_only_test.db")
	repo, err := db.Init(dbPath, "")
	if err != nil {
		t.Fatalf("failed to init db: %v", err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	svc := NewStudyService(Config{
		Repo:            repo,
		FastLLMProvider: llm,
	})
	return repo, svc
}

func seedFeynmanOnlyQuizTask(t *testing.T, repo *db.Repository, nbID, topicID, taskID string) {
	t.Helper()
	if err := repo.EnsureTopic(topicID, topicID+" Title"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := repo.CreateNotebook(nbID, nbID+" Name", "/tmp/"+nbID+".pdf", "pdf", topicID, "", 12, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := repo.SetNotebookQuizSynthesisMode(nbID, "feynman_only"); err != nil {
		t.Fatalf("SetNotebookQuizSynthesisMode failed: %v", err)
	}

	payloadBytes, err := json.Marshal(models.QuizTaskPayload{
		Mode:         "feynman_only",
		Questions:    []models.QuizTaskQuestion{},
		PassingScore: 70,
	})
	if err != nil {
		t.Fatalf("marshal payload failed: %v", err)
	}

	if err := repo.InsertStudyTask(models.StudyQueueTask{
		ID:          taskID,
		NotebookID:  nbID,
		TopicID:     topicID,
		TaskType:    models.StudyTaskTypeQuiz,
		Status:      models.StudyTaskStatusActive,
		Priority:    0,
		PayloadJSON: string(payloadBytes),
		StartPage:   1,
		EndPage:     4,
	}); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}
}

func TestSubmitQuizAttempt_FeynmanOnlyCalibrations(t *testing.T) {
	tests := []struct {
		name        string
		calibration string
		wantPassed  bool
		wantScore   int
	}{
		{
			name:        "solid understanding passes",
			calibration: "Solid Understanding",
			wantPassed:  true,
			wantScore:   100,
		},
		{
			name:        "partially clear passes",
			calibration: "Partially Clear",
			wantPassed:  true,
			wantScore:   100,
		},
		{
			name:        "misaligned needs review fails",
			calibration: "Misaligned / Needs Review",
			wantPassed:  false,
			wantScore:   0,
		},
	}

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			feedbackJSON, _ := json.Marshal(models.FeynmanReflectionFeedback{
				Strengths:   []string{"Point A"},
				Gaps:        []string{"Gap B"},
				Calibration: tt.calibration,
				Summary:     "Summary text",
			})
			llm := &dummyLLM{
				model:  "test-fast",
				answer: string(feedbackJSON),
			}
			repo, svc := setupFeynmanOnlyTestEnv(t, llm)
			nbID := fmt.Sprintf("nb-cal-%d", i)
			topicID := fmt.Sprintf("topic-cal-%d", i)
			taskID := fmt.Sprintf("task-cal-%d", i)
			seedFeynmanOnlyQuizTask(t, repo, nbID, topicID, taskID)

			res, err := svc.SubmitQuizAttemptWithReflection(taskID, nil, "My own words explanation.")
			if err != nil {
				t.Fatalf("SubmitQuizAttemptWithReflection returned error: %v", err)
			}
			if res.Passed != tt.wantPassed {
				t.Errorf("Passed = %v, want %v", res.Passed, tt.wantPassed)
			}
			if res.Score != tt.wantScore {
				t.Errorf("Score = %d, want %d", res.Score, tt.wantScore)
			}
			if !tt.wantPassed && res.RereadTaskID == "" && res.SocraticTaskID == "" {
				t.Errorf("expected remedial follow-up task to be created on failure, got reread=%q socratic=%q", res.RereadTaskID, res.SocraticTaskID)
			}
		})
	}
}

func TestSubmitQuizAttempt_FeynmanOnlyLLMFailureIsNonBlocking(t *testing.T) {
	llm := &dummyLLM{
		model:       "test-fast",
		errToReturn: fmt.Errorf("network offline"),
	}
	repo, svc := setupFeynmanOnlyTestEnv(t, llm)
	seedFeynmanOnlyQuizTask(t, repo, "nb-err", "topic-err", "task-err")

	res, err := svc.SubmitQuizAttemptWithReflection("task-err", nil, "My own words explanation.")
	if err != nil {
		t.Fatalf("SubmitQuizAttemptWithReflection returned error: %v", err)
	}
	if !res.Passed {
		t.Errorf("expected Passed=true on evaluation error fallback, got false")
	}
	if res.Score != 100 {
		t.Errorf("expected Score=100 on evaluation error fallback, got %d", res.Score)
	}
}

func TestTransitionTask_CompleteSocraticRescueFeynmanOnly(t *testing.T) {
	llm := &dummyLLM{
		model:       "test-fast",
		errToReturn: fmt.Errorf("should not call LLM in feynman_only socratic rescue"),
	}
	repo, svc := setupFeynmanOnlyTestEnv(t, llm)
	nbID := "nb-rescue-feynman"
	topicID := "topic-rescue-feynman"
	taskID := "task-socratic-1"

	if err := repo.EnsureTopic(topicID, "Rescue Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := repo.CreateNotebook(nbID, "Rescue NB", "/tmp/rescue.pdf", "pdf", topicID, "", 10, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := repo.SetNotebookQuizSynthesisMode(nbID, "feynman_only"); err != nil {
		t.Fatalf("SetNotebookQuizSynthesisMode failed: %v", err)
	}
	if err := repo.InsertStudyTask(models.StudyQueueTask{
		ID:         taskID,
		NotebookID: nbID,
		TopicID:    topicID,
		TaskType:   models.StudyTaskTypeSocraticRemedial,
		Status:     models.StudyTaskStatusActive,
		Priority:   0,
		StartPage:  1,
		EndPage:    5,
	}); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}

	res, err := svc.TransitionTask(context.Background(), TransitionRequest{
		TaskID: taskID,
		Event:  EventCompleteSocraticRescue,
	})
	if err != nil {
		t.Fatalf("TransitionTask failed: %v", err)
	}
	if !res.Success || res.NextTaskID == "" {
		t.Fatalf("expected successful transition with NextTaskID, got %+v", res)
	}
	if llm.generateCalls != 0 {
		t.Errorf("expected 0 LLM calls for feynman_only socratic rescue, got %d", llm.generateCalls)
	}

	followUp, err := repo.GetTaskByID(res.NextTaskID)
	if err != nil {
		t.Fatalf("GetTaskByID follow-up failed: %v", err)
	}
	if followUp.TaskType != models.StudyTaskTypeQuiz {
		t.Errorf("expected follow-up task type QUIZ, got %s", followUp.TaskType)
	}

	var payloadMap map[string]interface{}
	if err := json.Unmarshal([]byte(followUp.PayloadJSON), &payloadMap); err != nil {
		t.Fatalf("unmarshal follow-up payload failed: %v", err)
	}
	if payloadMap["source"] != "socratic_rescue_requiz" {
		t.Errorf("expected source=socratic_rescue_requiz, got %v", payloadMap["source"])
	}
	if payloadMap["mode"] != "feynman_only" {
		t.Errorf("expected mode=feynman_only, got %v", payloadMap["mode"])
	}
	if payloadMap["topic_id"] != topicID {
		t.Errorf("expected topic_id=%s, got %v", topicID, payloadMap["topic_id"])
	}
	questions, ok := payloadMap["questions"].([]interface{})
	if !ok || len(questions) != 0 {
		t.Errorf("expected empty questions slice, got %#v", payloadMap["questions"])
	}
}
