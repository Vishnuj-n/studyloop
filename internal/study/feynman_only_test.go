package study

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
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

func TestTransitionTask_CompleteSocraticRescueExaminerOnly(t *testing.T) {
	llm := &dummyLLM{
		model:       "test-fast",
		errToReturn: fmt.Errorf("should not call LLM in examiner_only socratic rescue"),
	}
	repo, svc := setupFeynmanOnlyTestEnv(t, llm)
	nbID := "nb-rescue-examiner"
	topicID := "topic-rescue-examiner"
	taskID := "task-socratic-1"

	if err := repo.EnsureTopic(topicID, "Rescue Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := repo.CreateNotebook(nbID, "Rescue NB", "/tmp/rescue.pdf", "pdf", topicID, "", 10, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := repo.SetNotebookQuizSynthesisMode(nbID, "examiner_only"); err != nil {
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
		t.Errorf("expected 0 LLM calls for examiner_only socratic rescue, got %d", llm.generateCalls)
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
	if payloadMap["mode"] != "examiner_only" {
		t.Errorf("expected mode=examiner_only, got %v", payloadMap["mode"])
	}
	if payloadMap["topic_id"] != topicID {
		t.Errorf("expected topic_id=%s, got %v", topicID, payloadMap["topic_id"])
	}
	questions, ok := payloadMap["questions"].([]interface{})
	if !ok || len(questions) != 0 {
		t.Errorf("expected empty questions slice, got %#v", payloadMap["questions"])
	}
}

func TestPassedQuizPersistsPendingFlashcardGenerateTask(t *testing.T) {
	cases := []struct {
		name      string
		payload   string
		answers   []models.QuizAnswer
		reflect   string
	}{
		{
			name:    "standard_mcq",
			payload: `{"mode":"off","questions":[{"id":"q1","prompt":"P1","options":["A","B"],"correct_answer":"A"}],"passing_score":70}`,
			answers: []models.QuizAnswer{{QuestionID: "q1", Selected: "A"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			llm := &dummyLLM{
				model:  "test-fast",
				answer: `{"strengths":["Clear"],"gaps":[],"calibration":"Solid Understanding","summary":"Good"}`,
			}
			repo, svc := setupFeynmanOnlyTestEnv(t, llm)

			nbID := "nb-persist-" + tc.name
			topicID := "topic-persist-" + tc.name
			taskID := "task-quiz-" + tc.name
			if err := repo.EnsureTopic(topicID, "Persist Topic"); err != nil {
				t.Fatalf("EnsureTopic failed: %v", err)
			}
			if err := repo.CreateNotebook(nbID, "Persist NB", "/tmp/persist.pdf", "pdf", topicID, "", 20, ""); err != nil {
				t.Fatalf("CreateNotebook failed: %v", err)
			}
			if err := repo.InsertStudyTask(models.StudyQueueTask{
				ID:          taskID,
				NotebookID:  nbID,
				TopicID:     topicID,
				TaskType:    models.StudyTaskTypeQuiz,
				Status:      models.StudyTaskStatusActive,
				Priority:    0,
				PayloadJSON: tc.payload,
				StartPage:   31,
				EndPage:     35,
			}); err != nil {
				t.Fatalf("InsertStudyTask failed: %v", err)
			}

			res, err := svc.SubmitQuizAttemptWithReflection(taskID, tc.answers, tc.reflect)
			if err != nil {
				t.Fatalf("SubmitQuizAttemptWithReflection failed: %v", err)
			}
			if !res.Passed || !res.FlashcardsPending {
				t.Fatalf("expected passed=true and flashcards_pending=true, got %+v", res)
			}

			pendingCount, err := repo.CountTasksByTopicTypeAndStatus(topicID, string(models.StudyTaskTypeFlashcardGenerate), string(models.StudyTaskStatusPending))
			if err != nil {
				t.Fatalf("CountTasksByTopicTypeAndStatus failed: %v", err)
			}
			if pendingCount != 1 {
				t.Fatalf("expected 1 PENDING FLASHCARD_GENERATE task in DB, got %d", pendingCount)
			}

			var startP, endP int
			if err := repo.QueryRowForTest(
				"SELECT start_page, end_page FROM study_queue WHERE topic_id = ? AND task_type = 'FLASHCARD_GENERATE' AND status = 'PENDING'",
				topicID,
			).Scan(&startP, &endP); err != nil {
				t.Fatalf("failed to query FLASHCARD_GENERATE bounds: %v", err)
			}
			if startP != 31 || endP != 35 {
				t.Errorf("expected page bounds 31-35, got %d-%d", startP, endP)
			}

			if _, err := svc.TransitionTask(context.Background(), TransitionRequest{
				TaskID:     taskID,
				Event:      EventCompleteFlashcards,
				TopicID:    topicID,
				NotebookID: nbID,
				CardCount:  4,
			}); err != nil {
				t.Fatalf("EventCompleteFlashcards failed: %v", err)
			}

			remainingPending, err := repo.CountTasksByTopicTypeAndStatus(topicID, string(models.StudyTaskTypeFlashcardGenerate), string(models.StudyTaskStatusPending))
			if err != nil {
				t.Fatalf("CountTasksByTopicTypeAndStatus failed: %v", err)
			}
			if remainingPending != 0 {
				t.Errorf("expected 0 PENDING FLASHCARD_GENERATE tasks after completion, got %d", remainingPending)
			}
		})
	}
}

func TestParseShortAnswerScoreLLMResponse_FailFast(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantErr bool
		wantVal int
	}{
		{"valid", `{"score":8,"probe_hint":"","probe_question":"","feedback":"Good explanation."}`, false, 8},
		{"missing_score", `{"feedback":"Good explanation."}`, true, 0},
		{"score_zero", `{"score":0,"feedback":"Too low."}`, true, 0},
		{"score_eleven", `{"score":11,"feedback":"Too high."}`, true, 0},
		{"empty_feedback", `{"score":7,"feedback":"   "}`, true, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := parseShortAnswerScoreLLMResponse(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %s, got %+v", tc.name, parsed)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if parsed.Score == nil || *parsed.Score != tc.wantVal {
				t.Fatalf("expected score %d, got %+v", tc.wantVal, parsed.Score)
			}
		})
	}
}

func TestCompleteExaminerTask_ServerAuthoritativeAndSideEffects(t *testing.T) {
	repo, svc := setupFeynmanOnlyTestEnv(t, &dummyLLM{model: "test-fast"})
	nbID := "nb-examiner-complete"
	topicID := "topic-examiner-complete"
	questionID := "q-examiner-1"
	taskID := "task-examiner-pass"

	if err := repo.EnsureTopic(topicID, "Examiner Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := repo.CreateNotebook(nbID, "Examiner NB", "/tmp/exam.pdf", "pdf", topicID, "", 10, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := repo.CreateWrittenQuestion(models.WrittenQuestion{
		ID:              questionID,
		TopicID:         topicID,
		Prompt:          "Explain gradient descent conceptually.",
		SourcePageStart: 1,
		SourcePageEnd:   5,
	}); err != nil {
		t.Fatalf("CreateWrittenQuestion failed: %v", err)
	}

	// Missing persisted answer must fail fast
	if err := repo.InsertStudyTask(models.StudyQueueTask{
		ID:          taskID,
		NotebookID:  nbID,
		TopicID:     topicID,
		TaskType:    models.StudyTaskTypeQuiz,
		Status:      models.StudyTaskStatusPending,
		PayloadJSON: `{"mode":"examiner_only","questions":[],"passing_score":80}`,
		StartPage:   1,
		EndPage:     5,
	}); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}
	if res := svc.CompleteExaminerTask(taskID, questionID); res["error"] == nil {
		t.Fatalf("expected error when no persisted written answer exists, got %+v", res)
	}

	// Persist attempt 1 (score 6 -> fails 80 threshold) then attempt 2 (score 8 -> passes 80 threshold)
	tx, err := repo.Begin()
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if err := repo.SaveWrittenAnswerTx(tx, models.WrittenAnswer{
		QuestionID: questionID,
		UserAnswer: "Attempt 1",
		Score:      6,
		Feedback:   "Initial gaps.",
	}); err != nil {
		_ = tx.Rollback()
		t.Fatalf("SaveWrittenAnswerTx 1 failed: %v", err)
	}
	if err := repo.SaveWrittenAnswerTx(tx, models.WrittenAnswer{
		QuestionID: questionID,
		UserAnswer: "Attempt 2",
		Score:      8,
		Feedback:   "Clear intuition.",
	}); err != nil {
		_ = tx.Rollback()
		t.Fatalf("SaveWrittenAnswerTx 2 failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	res := svc.CompleteExaminerTask(taskID, questionID)
	if res["error"] != nil {
		t.Fatalf("CompleteExaminerTask failed: %v", res["error"])
	}
	if res["score"] != 80 || res["passed"] != true || res["passing_score"] != 80 || res["flashcards_pending"] != true || res["remediation_action"] != "none" {
		t.Fatalf("unexpected CompleteExaminerTask result: %+v", res)
	}
	if res["rewards"] == nil {
		t.Errorf("expected non-nil rewards on pass")
	}

	pendingFG, err := repo.CountTasksByTopicTypeAndStatus(topicID, string(models.StudyTaskTypeFlashcardGenerate), string(models.StudyTaskStatusPending))
	if err != nil || pendingFG != 1 {
		t.Fatalf("expected 1 PENDING FLASHCARD_GENERATE task, got %d (err=%v)", pendingFG, err)
	}

	var answersJSON string
	if err := repo.QueryRowForTest("SELECT answers_json FROM quiz_attempts WHERE task_id = ?", taskID).Scan(&answersJSON); err != nil {
		t.Fatalf("failed to query quiz_attempts: %v", err)
	}
	if answersJSON != "[]" {
		t.Errorf("expected answers_json='[]', got %q", answersJSON)
	}
}

func TestCompleteExaminerTask_RescueRequizFailMarksExternalHelp(t *testing.T) {
	repo, svc := setupFeynmanOnlyTestEnv(t, &dummyLLM{model: "test-fast"})
	nbID := "nb-examiner-rescue"
	topicID := "topic-examiner-rescue"
	questionID := "q-examiner-rescue"
	taskID := "task-examiner-rescue-fail"

	if err := repo.EnsureTopic(topicID, "Rescue Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := repo.CreateNotebook(nbID, "Rescue NB", "/tmp/rescue.pdf", "pdf", topicID, "", 10, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := repo.CreateWrittenQuestion(models.WrittenQuestion{
		ID:              questionID,
		TopicID:         topicID,
		Prompt:          "Explain entropy.",
		SourcePageStart: 1,
		SourcePageEnd:   3,
	}); err != nil {
		t.Fatalf("CreateWrittenQuestion failed: %v", err)
	}
	tx, err := repo.Begin()
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if err := repo.SaveWrittenAnswerTx(tx, models.WrittenAnswer{
		QuestionID: questionID,
		UserAnswer: "Still confused.",
		Score:      5,
		Feedback:   "Core gap remains.",
	}); err != nil {
		_ = tx.Rollback()
		t.Fatalf("SaveWrittenAnswerTx failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	if err := repo.InsertStudyTask(models.StudyQueueTask{
		ID:          taskID,
		NotebookID:  nbID,
		TopicID:     topicID,
		TaskType:    models.StudyTaskTypeQuiz,
		Status:      models.StudyTaskStatusActive,
		PayloadJSON: `{"source":"socratic_rescue_requiz","mode":"examiner_only","questions":[],"passing_score":70}`,
		StartPage:   1,
		EndPage:     3,
	}); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}

	res := svc.CompleteExaminerTask(taskID, questionID)
	if res["error"] != nil {
		t.Fatalf("CompleteExaminerTask failed: %v", res["error"])
	}
	if res["passed"] != false || res["remediation_action"] != "external_help_required" {
		t.Fatalf("expected external_help_required on failed rescue requiz, got %+v", res)
	}
}

type recordingLLM struct {
	dummyLLM
	lastPrompt string
}

func (r *recordingLLM) GenerateAnswer(prompt string) (string, error) {
	r.lastPrompt = prompt
	return r.dummyLLM.GenerateAnswer(prompt)
}

func TestScoreShortAnswer_DynamicProbeThresholdAndSchemaOrder(t *testing.T) {
	llm := &recordingLLM{
		dummyLLM: dummyLLM{
			model:  "test-fast",
			answer: `{"score":7,"probe_hint":"Should be stripped.","probe_question":"Should be stripped?","feedback":"Passing conceptual answer."}`,
		},
	}
	repo, svc := setupFeynmanOnlyTestEnv(t, llm)
	questionID := "q-non-bounded"
	topicID := "topic-non-bounded"
	if err := repo.EnsureTopic(topicID, "Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := repo.CreateWrittenQuestion(models.WrittenQuestion{
		ID:      questionID,
		TopicID: topicID,
		Prompt:  "Explain momentum.",
	}); err != nil {
		t.Fatalf("CreateWrittenQuestion failed: %v", err)
	}

	res := svc.ScoreShortAnswer(questionID, "Mass times velocity intuition.")
	if res["error"] != nil {
		t.Fatalf("ScoreShortAnswer failed: %v", res["error"])
	}
	if res["score"] != 7 {
		t.Fatalf("expected score 7, got %v", res["score"])
	}
	// Default passingScore is 70 -> score 7 (70%) passes, so probe must be empty!
	if res["probe_hint"] != "" || res["probe_question"] != "" {
		t.Fatalf("expected empty probe for passing score 7/10 at 70%% threshold, got hint=%q q=%q", res["probe_hint"], res["probe_question"])
	}
	if !strings.Contains(llm.lastPrompt, `{"score":number,"probe_hint":"...","probe_question":"...","feedback":"..."}`) {
		t.Errorf("expected probe fields before feedback in prompt schema")
	}
}

func TestScoreShortAnswer_FailsFastOnMissingSourceContext(t *testing.T) {
	llm := &dummyLLM{
		model:  "test-fast",
		answer: `{"score":8,"probe_hint":"","probe_question":"","feedback":"Good."}`,
	}
	repo, svc := setupFeynmanOnlyTestEnv(t, llm)
	topicID := "comprehensive-missing-nb-p1-5"
	questionID := "q-missing-src"
	if err := repo.EnsureTopic(topicID, "Comprehensive Missing"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := repo.CreateWrittenQuestion(models.WrittenQuestion{
		ID:              questionID,
		TopicID:         topicID,
		Prompt:          "Explain X.",
		SourcePageStart: 1,
		SourcePageEnd:   5,
	}); err != nil {
		t.Fatalf("CreateWrittenQuestion failed: %v", err)
	}

	res := svc.ScoreShortAnswer(questionID, "My answer.")
	if res["error"] == nil {
		t.Fatalf("expected error when page-bounded source context is missing, got %+v", res)
	}
	if llm.generateCalls != 0 {
		t.Errorf("expected 0 LLM calls when source context is missing, got %d", llm.generateCalls)
	}
}
