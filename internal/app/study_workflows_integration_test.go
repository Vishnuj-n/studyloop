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

// newWorkflowAppWithProviders wires a real SQLite test DB with the supplied
// fast/heavy LLM providers so the exact same workflow suite can run against
// either a deterministic mock HTTP server or live API providers.
func newWorkflowAppWithProviders(t *testing.T, fastProvider, heavyProvider llm.LLMProvider) *App {
	t.Helper()
	initCleanTestDB(t)

	uploadDir := t.TempDir()
	notesDir := t.TempDir()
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
		NotesDir:         notesDir,
	})
	return app
}

// newWorkflowTestApp wires a real SQLite test DB with a deterministic mock LLM
// server that routes responses without any network calls.
func newWorkflowTestApp(t *testing.T, handler func(prompt string) string) (*App, *atomic.Int32) {
	t.Helper()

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
	return newWorkflowAppWithProviders(t, provider, provider), &calls
}

func defaultWorkflowMockHandler(chunkID string) func(prompt string) string {
	scoreCall := 0
	return func(prompt string) string {
		lower := strings.ToLower(prompt)
		switch {
		case strings.Contains(lower, "core_misconception") || strings.Contains(lower, "diagnostic ai tutor"):
			return `{"core_misconception":"Confused fixed time quanta with priority queues.","golden_rule":"Round robin preempts every ready process after an equal time slice.","actionable_tip":"Trace a 3-process Gantt chart with quantum=2.","sub_concepts":[{"name":"Time Quantum","mastery_score":35,"status":"Vulnerable"}]}`
		case strings.Contains(lower, "calibration") && strings.Contains(lower, "strengths"):
			return `{"strengths":["Captures cyclic equal time slices"],"gaps":["Could mention preemption overhead"],"calibration":"Partially Clear","summary":"Solid intuition of round robin fairness."}`
		case strings.Contains(lower, "flashcard"):
			return flashcardJSON(2, chunkID)
		case strings.Contains(lower, "wrong answers") || strings.Contains(lower, "socratic"):
			return "Round robin prevents starvation by preempting each process after its fixed time quantum. How would fairness change if the quantum were infinite?"
		case strings.Contains(lower, "correct_answer") || strings.Contains(lower, "multiple-choice") || strings.Contains(lower, "\"questions\""):
			return questionJSON(3, chunkID)
		case strings.Contains(lower, "quiz"):
			return questionJSON(3, chunkID)
		case strings.Contains(lower, "study note") || strings.Contains(lower, "notes"):
			return "## Round Robin Scheduling\n\nEach ready process receives an equal fixed time quantum in cyclic order before preemption."
		default:
			scoreCall++
			if scoreCall == 1 {
				return `{"score":5,"feedback":"Partial explanation; missing time quantum trade-off."}`
			}
			return `{"score":9,"feedback":"Clear explanation after follow-up prompt."}`
		}
	}
}

func seedWorkflowReadingTask(t *testing.T, app *App, nbID, topicID, readingTaskID, mode string) {
	t.Helper()
	if err := testRepo.EnsureTopic(topicID, "Workflow Topic"); err != nil {
		t.Fatalf("EnsureTopic: %v", err)
	}
	if err := testRepo.CreateNotebook(nbID, "Workflow Notebook", "/tmp/"+nbID+".pdf", "pdf", topicID, "", 10, ""); err != nil {
		t.Fatalf("CreateNotebook: %v", err)
	}
	if _, err := testRepo.ExecForTest("UPDATE notebooks SET indexing_status = 'READY' WHERE id = ?", nbID); err != nil {
		t.Fatalf("set notebook indexing_status READY: %v", err)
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
	chunkText := "Round robin scheduling allocates equal fixed time quanta to each ready process in cyclic order. When a process's time quantum expires, it is preempted and placed at the back of the ready queue, preventing starvation."
	if err := testRepo.CreateChunk(chunkID, topicID, chunkText, 35, 1); err != nil {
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

func wrongOptionForQuestion(q models.QuizTaskQuestion) string {
	for _, opt := range q.Options {
		if strings.TrimSpace(opt) != "" && !strings.EqualFold(strings.TrimSpace(opt), strings.TrimSpace(q.CorrectAnswer)) {
			return opt
		}
	}
	return "WRONG_OPTION"
}

func runWorkflowStandardQuizFlashcardsReview(t *testing.T, app *App, prefix string) {
	t.Helper()
	nbID := prefix + "-quiz"
	topicID := "topic-" + prefix + "-quiz"
	readingTaskID := "task-read-" + prefix + "-quiz"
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
	t.Logf("persisted %d flashcards in fsrs_cards", cardCount)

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

func runWorkflowExaminerOnlyWrittenAssessment(t *testing.T, app *App, prefix string, llmCalls *atomic.Int32) {
	t.Helper()
	nbID := prefix + "-examiner"
	topicID := "topic-" + prefix + "-examiner"
	readingTaskID := "task-read-" + prefix + "-examiner"
	seedWorkflowReadingTask(t, app, nbID, topicID, readingTaskID, "examiner_only")

	// 1. Complete reading in examiner_only mode -> zero LLM calls, inserts examiner task.
	completeResp := app.CompleteReading(readingTaskID, 0)
	if errVal, hasErr := completeResp["error"]; hasErr {
		t.Fatalf("CompleteReading(examiner_only) failed: %v", errVal)
	}
	if llmCalls != nil && llmCalls.Load() != 0 {
		t.Fatalf("expected 0 LLM calls when completing reading in examiner_only mode, got %d", llmCalls.Load())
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

	// 3. Initial answer + follow-up answer -> both rows persisted in written_user_answers.
	initResp := app.ScoreShortAnswer(questionID, "It cycles through processes.")
	if errVal, hasErr := initResp["error"]; hasErr {
		t.Fatalf("ScoreShortAnswer failed: %v", errVal)
	}
	t.Logf("initial score=%v", initResp["score"])

	followResp := app.ScoreShortAnswerFollowUp(
		questionID,
		"It cycles through processes.",
		"Each ready process receives a fixed time quantum in cyclic order before preemption.",
		"What mechanism limits each process's CPU turn?",
	)
	if errVal, hasErr := followResp["error"]; hasErr {
		t.Fatalf("ScoreShortAnswerFollowUp failed: %v", errVal)
	}
	t.Logf("follow-up score=%v", followResp["score"])

	var answerCount int
	if err := testRepo.QueryRowForTest("SELECT COUNT(*) FROM written_user_answers WHERE written_question_id = ?", questionID).Scan(&answerCount); err != nil {
		t.Fatalf("count written_user_answers: %v", err)
	}
	if answerCount != 2 {
		t.Fatalf("expected 2 written_user_answers rows (initial + follow_up), got %d", answerCount)
	}

	// 4. Complete examiner task -> preserves unassisted initial score and completes task.
	doneResp := app.CompleteExaminerTask(examinerTaskID, questionID)
	if errVal, hasErr := doneResp["error"]; hasErr {
		t.Fatalf("CompleteExaminerTask failed: %v", errVal)
	}
	if doneResp["is_assisted"] != true {
		t.Fatalf("expected is_assisted=true, got %#v", doneResp)
	}
	if doneResp["initial_score"] != doneResp["score"] {
		t.Fatalf("expected preserved initial score=%v to match score=%v", doneResp["initial_score"], doneResp["score"])
	}
	doneTask, err := testRepo.GetTaskByID(examinerTaskID)
	if err != nil {
		t.Fatalf("GetTaskByID(done examiner): %v", err)
	}
	if doneTask.Status != models.StudyTaskStatusCompleted {
		t.Fatalf("expected examiner task COMPLETED, got %s", doneTask.Status)
	}
}

func runWorkflowFastFlowFailedQuizSocraticRescue(t *testing.T, app *App, prefix string) {
	t.Helper()
	if _, err := testRepo.ExecForTest("UPDATE user_settings SET default_remedial_strategy = ? WHERE id = 1", "FAST"); err != nil {
		t.Fatalf("set strategy FAST: %v", err)
	}

	nbID := prefix + "-fast"
	topicID := "topic-" + prefix + "-fast"
	readingTaskID := "task-read-" + prefix + "-fast"
	seedWorkflowReadingTask(t, app, nbID, topicID, readingTaskID, "quiz")

	completeResp := app.CompleteReading(readingTaskID, 0)
	if errVal, hasErr := completeResp["error"]; hasErr {
		t.Fatalf("CompleteReading failed: %v", errVal)
	}
	quizTaskID := completeResp["quiz_task_id"].(string)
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
		t.Fatalf("expected quiz questions, got 0")
	}

	// Submit all wrong answers to trigger FAST remedial flow.
	wrongAnswers := make([]models.QuizAnswer, 0, len(payload.Questions))
	for _, q := range payload.Questions {
		wrongAnswers = append(wrongAnswers, models.QuizAnswer{
			QuestionID: q.ID,
			Selected:   wrongOptionForQuestion(q),
		})
	}
	submitResp := app.SubmitQuizAttemptWithReflection(quizTaskID, wrongAnswers, "")
	result := mustExtractQuizResult(t, submitResp)
	if result.Passed {
		t.Fatalf("expected failed quiz result, got %#v", result)
	}
	if result.RereadTaskID != "" {
		t.Fatalf("FAST flow must skip REREAD task, got %q", result.RereadTaskID)
	}

	// Verify SOCRATIC_REMEDIAL task created and NO REREAD task in DB.
	var socraticTaskID string
	if err := testRepo.QueryRowForTest(
		"SELECT id FROM study_queue WHERE topic_id = ? AND task_type = ? AND status = ? LIMIT 1",
		topicID, models.StudyTaskTypeSocraticRemedial, models.StudyTaskStatusPending,
	).Scan(&socraticTaskID); err != nil || socraticTaskID == "" {
		t.Fatalf("expected pending SOCRATIC_REMEDIAL task, err=%v", err)
	}
	pendingRereads, err := testRepo.CountTasksByTopicTypeAndStatus(topicID, string(models.StudyTaskTypeReread), string(models.StudyTaskStatusPending))
	if err != nil || pendingRereads != 0 {
		t.Fatalf("expected 0 pending REREAD tasks in FAST flow, got %d (err=%v)", pendingRereads, err)
	}

	// Activate SOCRATIC_REMEDIAL and run a 2-turn Socratic tutor conversation.
	if resp := app.ActivateTask(socraticTaskID); resp["error"] != nil {
		t.Fatalf("ActivateTask(socratic): %v", resp["error"])
	}
	turn1 := app.AskSocratic(nbID, topicID, "__START__", nil)
	if errVal, hasErr := turn1["error"]; hasErr {
		t.Fatalf("AskSocratic turn 1 failed: %v", errVal)
	}
	reply1 := strings.TrimSpace(fmt.Sprint(turn1["answer"]))
	if reply1 == "" || reply1 == "<nil>" {
		t.Fatalf("expected non-empty Socratic reply on turn 1, got %#v", turn1)
	}
	t.Logf("socratic turn1 len=%d", len(reply1))

	history := []map[string]string{
		{"role": "assistant", "content": reply1},
	}
	turn2 := app.AskSocratic(nbID, topicID, "It gives each process a fixed time slice before switching.", history)
	if errVal, hasErr := turn2["error"]; hasErr {
		t.Fatalf("AskSocratic turn 2 failed: %v", errVal)
	}
	reply2 := strings.TrimSpace(fmt.Sprint(turn2["answer"]))
	if reply2 == "" || reply2 == "<nil>" {
		t.Fatalf("expected non-empty Socratic reply on turn 2, got %#v", turn2)
	}
	t.Logf("socratic turn2 len=%d", len(reply2))

	// Complete rescue -> completes SOCRATIC_REMEDIAL and queues re-quiz task.
	rescueResp := app.CompleteRescue(socraticTaskID)
	if errVal, hasErr := rescueResp["error"]; hasErr {
		t.Fatalf("CompleteRescue failed: %v", errVal)
	}
	reQuizID := fmt.Sprint(rescueResp["quiz_task_id"])
	if reQuizID == "" || reQuizID == "<nil>" {
		t.Fatalf("expected re-quiz task ID from CompleteRescue, got %#v", rescueResp)
	}
	socraticTask, err := testRepo.GetTaskByID(socraticTaskID)
	if err != nil {
		t.Fatalf("GetTaskByID(socratic): %v", err)
	}
	if socraticTask.Status != models.StudyTaskStatusCompleted {
		t.Fatalf("expected SOCRATIC_REMEDIAL COMPLETED, got %s", socraticTask.Status)
	}
}

func runWorkflowClassicFlowFailedQuizRereadAndDiagnosis(t *testing.T, app *App, prefix string) {
	t.Helper()
	if _, err := testRepo.ExecForTest("UPDATE user_settings SET default_remedial_strategy = ? WHERE id = 1", "CLASSIC"); err != nil {
		t.Fatalf("set strategy CLASSIC: %v", err)
	}

	nbID := prefix + "-classic"
	topicID := "topic-" + prefix + "-classic"
	readingTaskID := "task-read-" + prefix + "-classic"
	seedWorkflowReadingTask(t, app, nbID, topicID, readingTaskID, "quiz")

	completeResp := app.CompleteReading(readingTaskID, 0)
	if errVal, hasErr := completeResp["error"]; hasErr {
		t.Fatalf("CompleteReading failed: %v", errVal)
	}
	quizTaskID := completeResp["quiz_task_id"].(string)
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
		t.Fatalf("expected quiz questions, got 0")
	}

	wrongAnswers := make([]models.QuizAnswer, 0, len(payload.Questions))
	for _, q := range payload.Questions {
		wrongAnswers = append(wrongAnswers, models.QuizAnswer{
			QuestionID: q.ID,
			Selected:   wrongOptionForQuestion(q),
		})
	}
	submitResp := app.SubmitQuizAttemptWithReflection(quizTaskID, wrongAnswers, "")
	result := mustExtractQuizResult(t, submitResp)
	if result.Passed {
		t.Fatalf("expected failed quiz result, got %#v", result)
	}
	if result.RereadTaskID == "" {
		t.Fatalf("CLASSIC flow must insert REREAD task, got empty RereadTaskID")
	}
	pendingRereads, err := testRepo.CountTasksByTopicTypeAndStatus(topicID, string(models.StudyTaskTypeReread), string(models.StudyTaskStatusPending))
	if err != nil || pendingRereads != 1 {
		t.Fatalf("expected 1 pending REREAD task in CLASSIC flow, got %d (err=%v)", pendingRereads, err)
	}

	// Run LLM root-cause failure diagnosis for the missed question.
	q0 := payload.Questions[0]
	failedJSON, err := json.Marshal([]models.FailedQuestionDetail{
		{
			Prompt:        q0.Prompt,
			UserAnswer:    wrongAnswers[0].Selected,
			CorrectAnswer: q0.CorrectAnswer,
		},
	})
	if err != nil {
		t.Fatalf("marshal failed questions: %v", err)
	}
	diagResp := app.AnalyzeQuizFailure(nbID, topicID, 1, 2, string(failedJSON), true)
	if errVal, hasErr := diagResp["error"]; hasErr {
		t.Fatalf("AnalyzeQuizFailure failed: %v", errVal)
	}
	diag, ok := diagResp["result"].(*models.QuizDiagnosticResult)
	if !ok || diag == nil || strings.TrimSpace(diag.CoreMisconception) == "" {
		t.Fatalf("expected non-empty QuizDiagnosticResult from AnalyzeQuizFailure, got %#v", diagResp)
	}
	t.Logf("diagnostic core_misconception=%q", diag.CoreMisconception)
}

func runWorkflowFeynmanReflectionAndStudyNotes(t *testing.T, app *App, prefix string) {
	t.Helper()
	nbID := prefix + "-feynman"
	topicID := "topic-" + prefix + "-feynman"
	readingTaskID := "task-read-" + prefix + "-feynman"
	seedWorkflowReadingTask(t, app, nbID, topicID, readingTaskID, "quiz")

	completeResp := app.CompleteReading(readingTaskID, 0)
	if errVal, hasErr := completeResp["error"]; hasErr {
		t.Fatalf("CompleteReading failed: %v", errVal)
	}
	quizTaskID := completeResp["quiz_task_id"].(string)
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
		t.Fatalf("expected quiz questions, got 0")
	}

	answers := make([]models.QuizAnswer, 0, len(payload.Questions))
	for _, q := range payload.Questions {
		answers = append(answers, models.QuizAnswer{
			QuestionID: q.ID,
			Selected:   q.CorrectAnswer,
		})
	}
	reflection := "Round robin gives every ready process the same fixed time quantum in cyclic order and preempts it when the slice expires so no process starves."
	submitResp := app.SubmitQuizAttemptWithReflection(quizTaskID, answers, reflection)
	result := mustExtractQuizResult(t, submitResp)
	if !result.Passed {
		t.Fatalf("expected passing quiz result, got %#v", result)
	}
	if result.ReflectionFeedback == nil {
		t.Fatalf("expected ReflectionFeedback when reflectionText is provided, got nil")
	}
	if strings.TrimSpace(result.ReflectionFeedback.Calibration) == "" {
		t.Fatalf("expected non-empty Feynman calibration, got %#v", result.ReflectionFeedback)
	}
	t.Logf("feynman calibration=%q", result.ReflectionFeedback.Calibration)

	// Generate and verify range study note persists in SQLite.
	noteResp := app.GenerateStudyNoteForRange(topicID, nbID, 1, 2)
	if errVal, hasErr := noteResp["error"]; hasErr {
		t.Fatalf("GenerateStudyNoteForRange failed: %v", errVal)
	}
	savedResp := app.GetStudyNoteForRange(topicID, 1, 2)
	if errVal, hasErr := savedResp["error"]; hasErr {
		t.Fatalf("GetStudyNoteForRange failed: %v", errVal)
	}
	note, ok := savedResp["note"].(*models.TopicStudyNote)
	if !ok || note == nil || strings.TrimSpace(note.Content) == "" {
		t.Fatalf("expected persisted study note content, got %#v", savedResp)
	}
	t.Logf("persisted study note len=%d", len(note.Content))
}

func TestWorkflow_StandardReadingQuizFlashcardsReview(t *testing.T) {
	app, llmCalls := newWorkflowTestApp(t, defaultWorkflowMockHandler("chunk-wf-quiz-1"))
	runWorkflowStandardQuizFlashcardsReview(t, app, "wf")
	if llmCalls.Load() == 0 {
		t.Fatalf("expected LLM calls during standard quiz + flashcard flow")
	}
}

func TestWorkflow_ExaminerOnlyReadingAndWrittenAssessment(t *testing.T) {
	app, llmCalls := newWorkflowTestApp(t, defaultWorkflowMockHandler("chunk-wf-examiner-1"))
	runWorkflowExaminerOnlyWrittenAssessment(t, app, "wf", llmCalls)
}

func TestWorkflow_FastFlowFailedQuizSocraticRescue(t *testing.T) {
	app, _ := newWorkflowTestApp(t, defaultWorkflowMockHandler("chunk-wf-fast-1"))
	runWorkflowFastFlowFailedQuizSocraticRescue(t, app, "wf")
}

func TestWorkflow_ClassicFlowFailedQuizRereadAndDiagnosis(t *testing.T) {
	app, _ := newWorkflowTestApp(t, defaultWorkflowMockHandler("chunk-wf-classic-1"))
	runWorkflowClassicFlowFailedQuizRereadAndDiagnosis(t, app, "wf")
}

func TestWorkflow_FeynmanReflectionAndStudyNotes(t *testing.T) {
	app, _ := newWorkflowTestApp(t, defaultWorkflowMockHandler("chunk-wf-feynman-1"))
	runWorkflowFeynmanReflectionAndStudyNotes(t, app, "wf")
}

func submitQuizWithOutcome(t *testing.T, app *App, quizTaskID string, pass bool) models.QuizResult {
	t.Helper()
	if resp := app.ActivateTask(quizTaskID); resp["error"] != nil {
		t.Fatalf("ActivateTask(%s): %v", quizTaskID, resp["error"])
	}
	quizTask, err := testRepo.GetTaskByID(quizTaskID)
	if err != nil {
		t.Fatalf("GetTaskByID(%s): %v", quizTaskID, err)
	}
	var payload models.QuizTaskPayload
	if err := json.Unmarshal([]byte(quizTask.PayloadJSON), &payload); err != nil {
		t.Fatalf("unmarshal quiz payload (%s): %v", quizTaskID, err)
	}
	if len(payload.Questions) == 0 {
		t.Fatalf("expected quiz questions for %s, got 0", quizTaskID)
	}
	answers := make([]models.QuizAnswer, 0, len(payload.Questions))
	for _, q := range payload.Questions {
		sel := wrongOptionForQuestion(q)
		if pass {
			sel = q.CorrectAnswer
		}
		answers = append(answers, models.QuizAnswer{
			QuestionID: q.ID,
			Selected:   sel,
		})
	}
	submitResp := app.SubmitQuizAttemptWithReflection(quizTaskID, answers, "")
	return mustExtractQuizResult(t, submitResp)
}

func runRescueAndComplete(t *testing.T, app *App, nbID, topicID, socraticTaskID string) string {
	t.Helper()
	if resp := app.ActivateTask(socraticTaskID); resp["error"] != nil {
		t.Fatalf("ActivateTask(socratic): %v", resp["error"])
	}
	turn1 := app.AskSocratic(nbID, topicID, "__START__", nil)
	if errVal, hasErr := turn1["error"]; hasErr {
		t.Fatalf("AskSocratic turn 1 failed: %v", errVal)
	}
	reply1 := strings.TrimSpace(fmt.Sprint(turn1["answer"]))
	turn2 := app.AskSocratic(nbID, topicID, "It gives each process a fixed time slice before switching.", []map[string]string{
		{"role": "assistant", "content": reply1},
	})
	if errVal, hasErr := turn2["error"]; hasErr {
		t.Fatalf("AskSocratic turn 2 failed: %v", errVal)
	}
	rescueResp := app.CompleteRescue(socraticTaskID)
	if errVal, hasErr := rescueResp["error"]; hasErr {
		t.Fatalf("CompleteRescue failed: %v", errVal)
	}
	reQuizID := fmt.Sprint(rescueResp["quiz_task_id"])
	if reQuizID == "" || reQuizID == "<nil>" {
		t.Fatalf("expected re-quiz task ID from CompleteRescue, got %#v", rescueResp)
	}
	socraticTask, err := testRepo.GetTaskByID(socraticTaskID)
	if err != nil {
		t.Fatalf("GetTaskByID(socratic): %v", err)
	}
	if socraticTask.Status != models.StudyTaskStatusCompleted {
		t.Fatalf("expected SOCRATIC_REMEDIAL COMPLETED, got %s", socraticTask.Status)
	}
	return reQuizID
}

func assertRequizTerminalOutcome(t *testing.T, app *App, topicID, reQuizID string, pass bool) {
	t.Helper()
	res := submitQuizWithOutcome(t, app, reQuizID, pass)
	if res.Passed != pass {
		t.Fatalf("expected requiz passed=%v, got %v (%#v)", pass, res.Passed, res)
	}
	var extHelp int
	if err := testRepo.QueryRowForTest("SELECT COALESCE(external_help_required, 0) FROM topics WHERE id = ?", topicID).Scan(&extHelp); err != nil {
		t.Fatalf("query external_help_required: %v", err)
	}
	if pass {
		if !res.FlashcardsPending {
			t.Fatalf("expected flashcards_pending=true on passing re-quiz")
		}
		if extHelp != 0 {
			t.Fatalf("expected external_help_required=0 on passing re-quiz, got %d", extHelp)
		}
		fcResp := app.GenerateFlashcards(reQuizID)
		if errVal, hasErr := fcResp["error"]; hasErr {
			t.Fatalf("GenerateFlashcards after passing re-quiz failed: %v", errVal)
		}
		var cardCount int
		if err := testRepo.QueryRowForTest("SELECT COUNT(*) FROM fsrs_cards WHERE topic_id = ?", topicID).Scan(&cardCount); err != nil {
			t.Fatalf("count fsrs_cards: %v", err)
		}
		if cardCount == 0 {
			t.Fatalf("expected persisted flashcards after passing re-quiz, got 0")
		}
		var rereadCount int
		_ = testRepo.QueryRowForTest("SELECT COALESCE(attempt_count, 0) FROM reread_attempts WHERE topic_id = ?", topicID).Scan(&rereadCount)
		if rereadCount != 0 {
			t.Fatalf("expected reread_attempts reset to 0 after passing re-quiz, got %d", rereadCount)
		}
		return
	}

	if !res.ManualReviewRecommended {
		t.Fatalf("expected ManualReviewRecommended=true on failed rescue re-quiz")
	}
	if res.SocraticTaskID != "" {
		t.Fatalf("expected no second SOCRATIC_REMEDIAL on terminal failure, got %q", res.SocraticTaskID)
	}
	if res.RereadTaskID != "" {
		t.Fatalf("expected no REREAD on terminal failure, got %q", res.RereadTaskID)
	}
	if extHelp != 1 {
		t.Fatalf("expected external_help_required=1 on failed rescue re-quiz, got %d", extHelp)
	}
}

func TestWorkflow_ClassicFlowFullLadder(t *testing.T) {
	for _, tc := range []struct {
		name      string
		requizPass bool
	}{
		{name: "RequizPass", requizPass: true},
		{name: "RequizFailTerminal", requizPass: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			suffix := strings.ToLower(tc.name)
			nbID := "wf-classic-full-" + suffix
			topicID := "topic-" + nbID
			readingTaskID := "task-read-" + nbID
			app, _ := newWorkflowTestApp(t, defaultWorkflowMockHandler("chunk-"+nbID+"-1"))

			if _, err := testRepo.ExecForTest("UPDATE user_settings SET default_remedial_strategy = ? WHERE id = 1", "CLASSIC"); err != nil {
				t.Fatalf("set strategy CLASSIC: %v", err)
			}
			seedWorkflowReadingTask(t, app, nbID, topicID, readingTaskID, "quiz")

			// Reading -> Quiz #1 (Fail) -> REREAD #1
			r1 := app.CompleteReading(readingTaskID, 0)
			if errVal, hasErr := r1["error"]; hasErr {
				t.Fatalf("CompleteReading(initial) failed: %v", errVal)
			}
			quiz1ID := fmt.Sprint(r1["quiz_task_id"])
			res1 := submitQuizWithOutcome(t, app, quiz1ID, false)
			if res1.Passed || res1.RereadTaskID == "" || res1.SocraticTaskID != "" {
				t.Fatalf("expected CLASSIC strike 1 to queue REREAD only, got %#v", res1)
			}

			// Activate & complete REREAD #1 -> Quiz #2
			if resp := app.ActivateTask(res1.RereadTaskID); resp["error"] != nil {
				t.Fatalf("ActivateTask(reread): %v", resp["error"])
			}
			r2 := app.CompleteReading(res1.RereadTaskID, 0)
			if errVal, hasErr := r2["error"]; hasErr {
				t.Fatalf("CompleteReading(reread) failed: %v", errVal)
			}
			quiz2ID := fmt.Sprint(r2["quiz_task_id"])
			if quiz2ID == "" || quiz2ID == "<nil>" {
				t.Fatalf("expected quiz_task_id after completing REREAD, got %#v", r2)
			}

			// Quiz #2 (Fail) -> SOCRATIC_REMEDIAL (no second REREAD)
			res2 := submitQuizWithOutcome(t, app, quiz2ID, false)
			if res2.Passed || res2.SocraticTaskID == "" || res2.RereadTaskID != "" {
				t.Fatalf("expected CLASSIC strike 2 to escalate to SOCRATIC_REMEDIAL, got %#v", res2)
			}

			// Rescue -> Re-quiz (Pass or Terminal Fail)
			reQuizID := runRescueAndComplete(t, app, nbID, topicID, res2.SocraticTaskID)
			assertRequizTerminalOutcome(t, app, topicID, reQuizID, tc.requizPass)
		})
	}
}

func TestWorkflow_FastFlowFullLadder(t *testing.T) {
	for _, tc := range []struct {
		name       string
		requizPass bool
	}{
		{name: "RequizPass", requizPass: true},
		{name: "RequizFailTerminal", requizPass: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			suffix := strings.ToLower(tc.name)
			nbID := "wf-fast-full-" + suffix
			topicID := "topic-" + nbID
			readingTaskID := "task-read-" + nbID
			app, _ := newWorkflowTestApp(t, defaultWorkflowMockHandler("chunk-"+nbID+"-1"))

			if _, err := testRepo.ExecForTest("UPDATE user_settings SET default_remedial_strategy = ? WHERE id = 1", "FAST"); err != nil {
				t.Fatalf("set strategy FAST: %v", err)
			}
			seedWorkflowReadingTask(t, app, nbID, topicID, readingTaskID, "quiz")

			// Reading -> Quiz #1 (Fail) -> direct SOCRATIC_REMEDIAL (no REREAD)
			r1 := app.CompleteReading(readingTaskID, 0)
			if errVal, hasErr := r1["error"]; hasErr {
				t.Fatalf("CompleteReading(initial) failed: %v", errVal)
			}
			quiz1ID := fmt.Sprint(r1["quiz_task_id"])
			res1 := submitQuizWithOutcome(t, app, quiz1ID, false)
			if res1.Passed || res1.SocraticTaskID == "" || res1.RereadTaskID != "" {
				t.Fatalf("expected FAST failure to skip REREAD and queue SOCRATIC_REMEDIAL, got %#v", res1)
			}

			// Rescue -> Re-quiz (Pass or Terminal Fail)
			reQuizID := runRescueAndComplete(t, app, nbID, topicID, res1.SocraticTaskID)
			assertRequizTerminalOutcome(t, app, topicID, reQuizID, tc.requizPass)
		})
	}
}

func TestWorkflow_ClassicFlowSkipReread(t *testing.T) {
	nbID := "wf-classic-skip"
	topicID := "topic-" + nbID
	readingTaskID := "task-read-" + nbID
	app, _ := newWorkflowTestApp(t, defaultWorkflowMockHandler("chunk-"+nbID+"-1"))

	if _, err := testRepo.ExecForTest("UPDATE user_settings SET default_remedial_strategy = ? WHERE id = 1", "CLASSIC"); err != nil {
		t.Fatalf("set strategy CLASSIC: %v", err)
	}
	seedWorkflowReadingTask(t, app, nbID, topicID, readingTaskID, "quiz")

	r1 := app.CompleteReading(readingTaskID, 0)
	if errVal, hasErr := r1["error"]; hasErr {
		t.Fatalf("CompleteReading failed: %v", errVal)
	}
	res1 := submitQuizWithOutcome(t, app, fmt.Sprint(r1["quiz_task_id"]), false)
	if res1.RereadTaskID == "" {
		t.Fatalf("expected REREAD task in CLASSIC flow, got %#v", res1)
	}

	skipResp := app.SkipReadingTask(res1.RereadTaskID)
	if errVal, hasErr := skipResp["error"]; hasErr {
		t.Fatalf("SkipReadingTask(reread) failed: %v", errVal)
	}
	rereadTask, err := testRepo.GetTaskByID(res1.RereadTaskID)
	if err != nil {
		t.Fatalf("GetTaskByID(reread): %v", err)
	}
	if rereadTask.Status != models.StudyTaskStatusSkipped {
		t.Fatalf("expected REREAD task SKIPPED, got %s", rereadTask.Status)
	}
}
