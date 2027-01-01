package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ai-tutor/internal/llm"
	"ai-tutor/internal/models"
	"ai-tutor/internal/notebook"
	"ai-tutor/internal/retrieval"
	"ai-tutor/internal/scheduler"
	"ai-tutor/internal/study"
)

// newWorkflowTestApp wires a real SQLite test DB with a deterministic mock LLM
// server that returns valid quiz, flashcard, and examiner grading JSON without
// any network calls.
func newWorkflowTestApp(t *testing.T, handler func(prompt string) string) (*App, *atomic.Int32) {
	t.Helper()
	initCleanTestDB(t)

	var calls atomic.Int32
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" && r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		prompt := ""
		for _, m := range body.Messages {
			prompt += m.Content + "\n"
		}
		content := handler(prompt)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{
					"message": map[string]string{"content": content},
				},
			},
		})
	}))
	t.Cleanup(mockLLM.Close)

	t.Setenv("LLM_BASE_URL", mockLLM.URL)
	t.Setenv("LLM_API_KEY", "test-key")
	t.Setenv("LLM_MODEL", "test-workflow-model")

	provider := llm.NewProvider(llm.LoadConfigFromEnvForPrefix(""))
	uploadDir := t.TempDir()
	engine := retrieval.NewEngine(testRepo, nil)

	app := &App{
		ctx:               context.Background(),
		repo:              testRepo,
		fastLLMProvider:   provider,
		heavyLLMProvider:  provider,
		scheduler:         scheduler.New(testRepo, scheduler.Dependencies{}),
		notebookService:   notebook.NewService(uploadDir),
		notebookUploadDir: uploadDir,
		retrievalEngine:   engine,
		aiReady:           true,
	}
	app.studyService = study.NewStudyService(study.Config{
		Repo:             testRepo,
		FastLLMProvider:  provider,
		HeavyLLMProvider: provider,
		RetrievalEngine:  engine,
	})
	return app, &calls
}

func seedWorkflowReadingTask(t *testing.T, app *App, nbID, topicID, readingTaskID, mode string) {
	t.Helper()
	if err := testRepo.EnsureTopic(topicID, "Workflow Topic"); err != nil {
		t.Fatalf("EnsureTopic: %v", err)
	}
	if err := testRepo.CreateNotebook(nbID, "Workflow Notebook", "/tmp/"+nbID+".pdf", "pdf", topicID, "", 10, ""); err != nil {
		t.Fatalf("CreateNotebook: %v", err)
	}
	if err := testRepo.LinkNotebookTopics(nbID, []string{topicID}); err != nil {
		t.Fatalf("LinkNotebookTopics: %v", err)
	}
	if mode != "" {
		if err := testRepo.SetNotebookQuizSynthesisMode(nbID, mode); err != nil {
			t.Fatalf("SetNotebookQuizSynthesisMode(%s): %v", mode, err)
		}
	}
	chunkID := "chunk-" + nbID + "-1"
	chunkText := "Round robin scheduling allocates equal fixed time quanta to each ready process in cyclic order."
	if err := testRepo.CreateChunk(chunkID, topicID, chunkText, 20, 1); err != nil {
		t.Fatalf("CreateChunk: %v", err)
	}
	if err := testRepo.LinkChunksToNotebook(nbID, []string{chunkID}); err != nil {
		t.Fatalf("LinkChunksToNotebook: %v", err)
	}
	app.retrievalEngine.AddChunk(models.Chunk{
		ID:      chunkID,
		TopicID: topicID,
		Text:    chunkText,
		PageNum: 1,
	})
	if err := testRepo.InsertStudyTask(models.StudyQueueTask{
		ID:         readingTaskID,
		NotebookID: nbID,
		TopicID:    topicID,
		TaskType:   models.StudyTaskTypeReading,
		Status:     models.StudyTaskStatusActive,
		StartPage:  1,
		EndPage:    2,
	}); err != nil {
		t.Fatalf("InsertStudyTask(READING): %v", err)
	}
}

func TestWorkflow_StandardReadingQuizFlashcardsReview(t *testing.T) {
	app, llmCalls := newWorkflowTestApp(t, func(prompt string) string {
		lower := strings.ToLower(prompt)
		chunkID := "chunk-wf-quiz-1"
		switch {
		case strings.Contains(lower, "flashcard"):
			return flashcardJSON(2, chunkID)
		case strings.Contains(lower, "quiz"):
			return questionJSON(2, chunkID)
		default:
			return `{"score":8,"feedback":"ok"}`
		}
	})

	const (
		nbID          = "wf-quiz"
		topicID       = "topic-wf-quiz"
		readingTaskID = "task-read-wf-quiz"
	)
	seedWorkflowReadingTask(t, app, nbID, topicID, readingTaskID, "quiz")

	// 1. Complete reading -> generates QUIZ task via LLM and transitions queue.
	completeResp := app.CompleteReading(readingTaskID, 0)
	if errVal, hasErr := completeResp["error"]; hasErr {
		t.Fatalf("CompleteReading failed: %v", errVal)
	}
	quizTaskID, ok := completeResp["quiz_task_id"].(string)
	if !ok || quizTaskID == "" {
		t.Fatalf("expected non-empty quiz_task_id, got %#v", completeResp)
	}
	if llmCalls.Load() == 0 {
		t.Fatalf("expected LLM call to synthesize quiz questions")
	}

	readingTask, err := testRepo.GetTaskByID(readingTaskID)
	if err != nil {
		t.Fatalf("GetTaskByID(reading): %v", err)
	}
	if readingTask.Status != models.StudyTaskStatusCompleted {
		t.Fatalf("expected reading task COMPLETED, got %s", readingTask.Status)
	}

	// 2. Activate and inspect generated quiz payload, then submit all correct answers.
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
		t.Fatalf("expected generated quiz questions, got 0")
	}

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
	if !result.FlashcardsPending {
		t.Fatalf("expected flashcards_pending=true after passing quiz")
	}

	// 3. Generate flashcards -> verify rows actually persist in fsrs_cards in SQLite.
	fcResp := app.GenerateFlashcards(quizTaskID)
	if errVal, hasErr := fcResp["error"]; hasErr {
		t.Fatalf("GenerateFlashcards failed: %v", errVal)
	}
	if genOK, _ := fcResp["flashcards_gen_ok"].(bool); !genOK {
		t.Fatalf("expected flashcards_gen_ok=true, got %#v", fcResp)
	}
	var cardCount int
	if err := testRepo.QueryRowForTest("SELECT COUNT(*) FROM fsrs_cards WHERE topic_id = ?", topicID).Scan(&cardCount); err != nil {
		t.Fatalf("count fsrs_cards: %v", err)
	}
	if cardCount == 0 {
		t.Fatalf("expected generated flashcards persisted in fsrs_cards, got 0")
	}

	// 4. Make generated cards due and complete a full FSRS review session.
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
		recResp := app.RecordCardReview(revTask.ID, sess.CurrentCard.CardID, 4)
		if recResp["error"] != nil {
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

func TestWorkflow_ExaminerOnlyReadingAndWrittenAssessment(t *testing.T) {
	scoreCall := 0
	app, llmCalls := newWorkflowTestApp(t, func(prompt string) string {
		scoreCall++
		if scoreCall == 1 {
			return `{"score":5,"feedback":"Partial explanation; missing time quantum trade-off."}`
		}
		return `{"score":9,"feedback":"Clear explanation after follow-up prompt."}`
	})

	const (
		nbID          = "wf-examiner"
		topicID       = "topic-wf-examiner"
		readingTaskID = "task-read-wf-examiner"
	)
	seedWorkflowReadingTask(t, app, nbID, topicID, readingTaskID, "examiner_only")

	// 1. Complete reading in examiner_only mode -> zero LLM calls, inserts examiner task.
	completeResp := app.CompleteReading(readingTaskID, 0)
	if errVal, hasErr := completeResp["error"]; hasErr {
		t.Fatalf("CompleteReading(examiner_only) failed: %v", errVal)
	}
	if got := llmCalls.Load(); got != 0 {
		t.Fatalf("expected 0 LLM calls when completing reading in examiner_only mode, got %d", got)
	}
	examinerTaskID, ok := completeResp["quiz_task_id"].(string)
	if !ok || examinerTaskID == "" {
		t.Fatalf("expected examiner task id, got %#v", completeResp)
	}

	task, err := testRepo.GetTaskByID(examinerTaskID)
	if err != nil {
		t.Fatalf("GetTaskByID(examiner): %v", err)
	}
	var payload models.QuizTaskPayload
	if err := json.Unmarshal([]byte(task.PayloadJSON), &payload); err != nil {
		t.Fatalf("unmarshal examiner payload: %v", err)
	}
	if payload.Mode != "examiner_only" {
		t.Fatalf("expected payload mode=examiner_only, got %q", payload.Mode)
	}

	// 2. Activate examiner task and create a written question persisted in SQLite.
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

	// 3. Initial answer + follow-up answer -> both rows persisted in written_answers.
	initResp := app.ScoreShortAnswer(questionID, "It cycles through processes.")
	if errVal, hasErr := initResp["error"]; hasErr {
		t.Fatalf("ScoreShortAnswer failed: %v", errVal)
	}
	if initResp["score"] != 5 {
		t.Fatalf("expected initial score=5, got %#v", initResp["score"])
	}

	followResp := app.ScoreShortAnswerFollowUp(
		questionID,
		"It cycles through processes.",
		"Each process receives a fixed time quantum before preemption.",
		"What mechanism limits each process's CPU turn?",
	)
	if errVal, hasErr := followResp["error"]; hasErr {
		t.Fatalf("ScoreShortAnswerFollowUp failed: %v", errVal)
	}
	if followResp["score"] != 9 {
		t.Fatalf("expected follow-up score=9, got %#v", followResp["score"])
	}

	var answerCount int
	if err := testRepo.QueryRowForTest("SELECT COUNT(*) FROM written_user_answers WHERE written_question_id = ?", questionID).Scan(&answerCount); err != nil {
		t.Fatalf("count written_user_answers: %v", err)
	}
	if answerCount != 2 {
		t.Fatalf("expected 2 written_user_answers rows (initial + follow_up), got %d", answerCount)
	}

	// 4. Complete examiner task -> preserves unassisted initial score (50) and completes task.
	doneResp := app.CompleteExaminerTask(examinerTaskID, questionID)
	if errVal, hasErr := doneResp["error"]; hasErr {
		t.Fatalf("CompleteExaminerTask failed: %v", errVal)
	}
	if doneResp["initial_score"] != 50 || doneResp["score"] != 50 {
		t.Fatalf("expected unassisted initial score=50 preserved, got %#v", doneResp)
	}
	if doneResp["follow_up_score"] != 90 || doneResp["is_assisted"] != true {
		t.Fatalf("expected follow_up_score=90 and is_assisted=true, got %#v", doneResp)
	}
	doneTask, err := testRepo.GetTaskByID(examinerTaskID)
	if err != nil {
		t.Fatalf("GetTaskByID(done examiner): %v", err)
	}
	if doneTask.Status != models.StudyTaskStatusCompleted {
		t.Fatalf("expected examiner task COMPLETED, got %s", doneTask.Status)
	}
}
