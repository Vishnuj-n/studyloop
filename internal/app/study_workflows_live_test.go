//go:build live_llm

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"ai-tutor/internal/llm"
	"ai-tutor/internal/models"
	"ai-tutor/internal/notebook"
	"ai-tutor/internal/retrieval"
	"ai-tutor/internal/scheduler"
	"ai-tutor/internal/study"

	"github.com/joho/godotenv"
)

func newLiveWorkflowTestApp(t *testing.T) *App {
	t.Helper()
	initCleanTestDB(t)

	if err := godotenv.Load("../../.env"); err != nil {
		t.Fatalf("failed to load ../../.env: %v", err)
	}

	fastCfg := llm.LoadConfigFromEnvForPrefix("FAST_LLM")
	heavyCfg := llm.LoadConfigFromEnvForPrefix("HEAVY_LLM")
	if fastCfg.BaseURL == "" || fastCfg.APIKey == "" || fastCfg.Model == "" {
		t.Fatalf("FAST_LLM config incomplete in .env (need FAST_LLM_BASE_URL, FAST_LLM_API_KEY, FAST_LLM_MODEL)")
	}
	if heavyCfg.BaseURL == "" || heavyCfg.APIKey == "" || heavyCfg.Model == "" {
		t.Fatalf("HEAVY_LLM config incomplete in .env (need HEAVY_LLM_BASE_URL, HEAVY_LLM_API_KEY, HEAVY_LLM_MODEL)")
	}

	t.Logf("FAST_LLM: model=%s base_url=%s", fastCfg.Model, fastCfg.BaseURL)
	t.Logf("HEAVY_LLM: model=%s base_url=%s", heavyCfg.Model, heavyCfg.BaseURL)

	fastProvider := llm.NewProvider(fastCfg)
	heavyProvider := llm.NewProvider(heavyCfg)
	uploadDir := t.TempDir()
	engine := retrieval.NewEngine(testRepo, nil)

	app := &App{
		ctx:               context.Background(),
		repo:              testRepo,
		fastLLMProvider:   fastProvider,
		heavyLLMProvider:  heavyProvider,
		scheduler:         scheduler.New(testRepo, scheduler.Dependencies{}),
		notebookService:   notebook.NewService(uploadDir),
		notebookUploadDir: uploadDir,
		retrievalEngine:   engine,
		aiReady:           true,
	}
	app.studyService = study.NewStudyService(study.Config{
		Repo:             testRepo,
		FastLLMProvider:  fastProvider,
		HeavyLLMProvider: heavyProvider,
		RetrievalEngine:  engine,
	})
	return app
}

func TestLiveWorkflow_StandardReadingQuizFlashcardsReview(t *testing.T) {
	app := newLiveWorkflowTestApp(t)

	const (
		nbID          = "live-wf-quiz"
		topicID       = "topic-live-wf-quiz"
		readingTaskID = "task-read-live-wf-quiz"
	)
	seedWorkflowReadingTask(t, app, nbID, topicID, readingTaskID, "quiz")

	// 1. Complete reading -> real LLM synthesizes QUIZ task.
	completeResp := app.CompleteReading(readingTaskID, 0)
	if errVal, hasErr := completeResp["error"]; hasErr {
		t.Fatalf("CompleteReading failed: %v", errVal)
	}
	quizTaskID, ok := completeResp["quiz_task_id"].(string)
	if !ok || quizTaskID == "" {
		t.Fatalf("expected non-empty quiz_task_id, got %#v", completeResp)
	}

	// 2. Activate quiz, inspect LLM-generated questions, submit all correct answers.
	if resp := app.ActivateTask(quizTaskID); resp["error"] != nil {
		t.Fatalf("ActivateTask(quiz): %v", resp["error"])
	}
	quizTask, err := testRepo.GetTaskByID(quizTaskID)
	if err != nil {
		t.Fatalf("GetTaskByID(quiz): %v", err)
	}
	var payload models.QuizTaskPayload
	if err := json.Unmarshal([]byte(quizTask.PayloadJSON), &payload); err != nil {
		t.Fatalf("unmarshal quiz payload: %v", err)
	}
	if len(payload.Questions) == 0 {
		t.Fatalf("expected LLM-generated quiz questions, got 0")
	}
	t.Logf("generated %d quiz questions", len(payload.Questions))

	answers := make([]models.QuizAnswer, 0, len(payload.Questions))
	for _, q := range payload.Questions {
		answers = append(answers, models.QuizAnswer{
			QuestionID: q.ID,
			Selected:   q.CorrectAnswer,
		})
	}
	submitResp := app.SubmitQuizAttemptWithReflection(quizTaskID, answers, "")
	result := mustExtractQuizResult(t, submitResp)
	if !result.Passed {
		t.Fatalf("expected passing quiz result, got %#v", result)
	}

	// 3. Generate flashcards via real LLM -> verify fsrs_cards persistence.
	fcResp := app.GenerateFlashcards(quizTaskID)
	if errVal, hasErr := fcResp["error"]; hasErr {
		t.Fatalf("GenerateFlashcards failed: %v", errVal)
	}
	var cardCount int
	if err := testRepo.QueryRowForTest("SELECT COUNT(*) FROM fsrs_cards WHERE topic_id = ?", topicID).Scan(&cardCount); err != nil {
		t.Fatalf("count fsrs_cards: %v", err)
	}
	if cardCount == 0 {
		t.Fatalf("expected generated flashcards persisted in fsrs_cards, got 0")
	}
	t.Logf("persisted %d flashcards in fsrs_cards", cardCount)

	// 4. Complete FSRS review session on the generated cards.
	past := time.Now().Unix() - 3600
	if _, err := testRepo.ExecForTest("UPDATE fsrs_cards SET due_at = ? WHERE topic_id = ?", past, topicID); err != nil {
		t.Fatalf("backdate fsrs_cards due_at: %v", err)
	}
	revTask, _, err := testRepo.CreateReviewSession(nbID)
	if err != nil || revTask == nil {
		t.Fatalf("CreateReviewSession: task=%v err=%v", revTask, err)
	}
	for i := 0; i < cardCount; i++ {
		sessResp := app.GetReviewSession(revTask.ID, nbID)
		if sessResp["error"] != nil {
			t.Fatalf("GetReviewSession(%d): %v", i, sessResp["error"])
		}
		sess := sessResp["session"].(*models.ReviewSession)
		if sess.CurrentCard == nil {
			t.Fatalf("expected current card at index %d", i)
		}
		if recResp := app.RecordCardReview(revTask.ID, sess.CurrentCard.CardID, 4); recResp["error"] != nil {
			t.Fatalf("RecordCardReview(%s): %v", sess.CurrentCard.CardID, recResp["error"])
		}
	}
	if doneResp := app.CompleteReviewSession(revTask.ID); doneResp["error"] != nil {
		t.Fatalf("CompleteReviewSession: %v", doneResp["error"])
	}
	finalRev, err := testRepo.GetTaskByID(revTask.ID)
	if err != nil {
		t.Fatalf("GetTaskByID(review): %v", err)
	}
	if finalRev.Status != models.StudyTaskStatusCompleted {
		t.Fatalf("expected review task COMPLETED, got %s", finalRev.Status)
	}
}

func TestLiveWorkflow_ExaminerOnlyReadingAndWrittenAssessment(t *testing.T) {
	app := newLiveWorkflowTestApp(t)

	const (
		nbID          = "live-wf-examiner"
		topicID       = "topic-live-wf-examiner"
		readingTaskID = "task-read-live-wf-examiner"
	)
	seedWorkflowReadingTask(t, app, nbID, topicID, readingTaskID, "examiner_only")

	// 1. Complete reading in examiner_only mode.
	completeResp := app.CompleteReading(readingTaskID, 0)
	if errVal, hasErr := completeResp["error"]; hasErr {
		t.Fatalf("CompleteReading(examiner_only) failed: %v", errVal)
	}
	examinerTaskID, ok := completeResp["quiz_task_id"].(string)
	if !ok || examinerTaskID == "" {
		t.Fatalf("expected examiner task id, got %#v", completeResp)
	}

	// 2. Activate and create written exam question.
	if resp := app.ActivateTask(examinerTaskID); resp["error"] != nil {
		t.Fatalf("ActivateTask(examiner): %v", resp["error"])
	}
	qResp := app.CreateInstantExamQuestion(nbID, 1, 2, "Explain how round robin scheduling enforces fairness.")
	if errVal, hasErr := qResp["error"]; hasErr {
		t.Fatalf("CreateInstantExamQuestion failed: %v", errVal)
	}
	questionID := fmt.Sprint(qResp["questionID"])
	if questionID == "" || questionID == "<nil>" {
		t.Fatalf("expected questionID from CreateInstantExamQuestion, got %#v", qResp)
	}

	// 3. Initial answer + follow-up answer scored by real LLM.
	initResp := app.ScoreShortAnswer(questionID, "It cycles through processes.")
	if errVal, hasErr := initResp["error"]; hasErr {
		t.Fatalf("ScoreShortAnswer failed: %v", errVal)
	}
	t.Logf("initial score=%v feedback=%q", initResp["score"], initResp["feedback"])

	followResp := app.ScoreShortAnswerFollowUp(
		questionID,
		"It cycles through processes.",
		"Each ready process receives a fixed time quantum in cyclic order before preemption.",
		"What mechanism limits each process's CPU turn?",
	)
	if errVal, hasErr := followResp["error"]; hasErr {
		t.Fatalf("ScoreShortAnswerFollowUp failed: %v", errVal)
	}
	t.Logf("follow-up score=%v feedback=%q", followResp["score"], followResp["feedback"])

	var answerCount int
	if err := testRepo.QueryRowForTest("SELECT COUNT(*) FROM written_user_answers WHERE written_question_id = ?", questionID).Scan(&answerCount); err != nil {
		t.Fatalf("count written_user_answers: %v", err)
	}
	if answerCount != 2 {
		t.Fatalf("expected 2 written_user_answers rows, got %d", answerCount)
	}

	// 4. Complete examiner task.
	doneResp := app.CompleteExaminerTask(examinerTaskID, questionID)
	if errVal, hasErr := doneResp["error"]; hasErr {
		t.Fatalf("CompleteExaminerTask failed: %v", errVal)
	}
	t.Logf("completed examiner task: initial=%v follow_up=%v is_assisted=%v", doneResp["initial_score"], doneResp["follow_up_score"], doneResp["is_assisted"])
	doneTask, err := testRepo.GetTaskByID(examinerTaskID)
	if err != nil {
		t.Fatalf("GetTaskByID(done examiner): %v", err)
	}
	if doneTask.Status != models.StudyTaskStatusCompleted {
		t.Fatalf("expected examiner task COMPLETED, got %s", doneTask.Status)
	}
}
