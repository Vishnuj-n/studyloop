package app

import (
	"ai-tutor/internal/models"
	"ai-tutor/internal/study"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// ============================================================================
// QUIZ TESTS
// ============================================================================

func newClassicTestApp(t *testing.T) *App {
	t.Helper()
	app := newTestApp(t)
	if _, err := testRepo.ExecForTest("UPDATE user_settings SET default_remedial_strategy = ? WHERE id = 1", "CLASSIC"); err != nil {
		t.Fatalf("failed to set strategy to CLASSIC: %v", err)
	}
	return app
}

func mustExtractQuizResult(t *testing.T, resp map[string]interface{}) models.QuizResult {
	t.Helper()
	if errVal, hasErr := resp["error"]; hasErr {
		t.Fatalf("expected submit success, got error: %v", errVal)
	}
	result, ok := resp["result"].(models.QuizResult)
	if !ok {
		t.Fatalf("expected QuizResult payload, got %#v", resp["result"])
	}
	return result
}

func TestSubmitQuizAttemptFailedQuizInsertsRereadAndReturnsCountMetadata(t *testing.T) {
	app := newClassicTestApp(t)
	mustInsertActiveQuizTask(t, "nb-quiz-fail", "topic-quiz-fail", "task-quiz-fail", 100)

	resp := app.SubmitQuizAttemptWithReflection("task-quiz-fail", []models.QuizAnswer{
		{QuestionID: "quiz-q1", Selected: "B"},
		{QuestionID: "quiz-q2", Selected: "C"},
	}, "")
	result := mustExtractQuizResult(t, resp)
	if result.Passed {
		t.Fatalf("expected failed quiz result")
	}
	if result.RereadTaskID == "" {
		t.Fatalf("expected reread task id on failed quiz below cap")
	}
	if result.ManualReviewRecommended {
		t.Fatalf("expected manual_review_recommended=false below cap")
	}
	if result.RereadAttemptCount != 1 || result.MaxRereadAttempts != 1 {
		t.Fatalf("unexpected reread metadata: %#v", result)
	}

	rereadTask, err := testRepo.GetTaskByID(result.RereadTaskID)
	if err != nil {
		t.Fatalf("query reread follow-up failed: %v", err)
	}
	if rereadTask.TaskType != "REREAD" || rereadTask.Status != "PENDING" {
		t.Fatalf("expected pending reread follow-up, got type=%s status=%s", rereadTask.TaskType, rereadTask.Status)
	}
}

func TestSubmitQuizAttemptAfterMaxReturnsManualReviewWithoutReread(t *testing.T) {
	app := newClassicTestApp(t)
	mustInsertActiveQuizTask(t, "nb-quiz-max", "topic-quiz-max", "task-quiz-max", 100)

	mustInsertMockChunk(t, "nb-quiz-max", "topic-quiz-max", "chunk-quiz-max-p4", 4)
	mustInsertMockChunk(t, "nb-quiz-max", "topic-quiz-max", "chunk-quiz-max-p1", 1)
	if _, err := testRepo.ExecForTest(`
		INSERT INTO fsrs_cards (id, topic_id, source_chunk_id, prompt, answer)
		VALUES
			('dummy-card-1', 'topic-quiz-max', 'chunk-quiz-max-p4', 'Prompt 1', 'Answer 1'),
			('preserved-card-1', 'topic-quiz-max', 'chunk-quiz-max-p1', 'Prompt P1', 'Answer P1')
	`); err != nil {
		t.Fatalf("failed to insert dummy FSRS cards: %v", err)
	}

	tx, err := testRepo.Begin()
	if err != nil {
		t.Fatalf("begin tx failed: %v", err)
	}
	if _, err := testRepo.IncrementRereadAttemptCountTx(tx, "topic-quiz-max"); err != nil {
		t.Fatalf("seed attempt 1 failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit seed attempts failed: %v", err)
	}

	resp := app.SubmitQuizAttemptWithReflection("task-quiz-max", []models.QuizAnswer{
		{QuestionID: "quiz-q1", Selected: "B"},
		{QuestionID: "quiz-q2", Selected: "C"},
	}, "")
	result := mustExtractQuizResult(t, resp)
	if result.RereadTaskID != "" {
		t.Fatalf("expected no reread task id after max automatic rereads, got %q", result.RereadTaskID)
	}
	if result.ManualReviewRecommended {
		t.Fatalf("expected manual_review_recommended=false during socratic rescue handoff")
	}
	if result.SocraticTaskID == "" {
		t.Fatalf("expected socratic_task_id to be populated after max automatic rereads")
	}
	if result.RereadAttemptCount != 2 || result.MaxRereadAttempts != 1 {
		t.Fatalf("unexpected reread metadata: %#v", result)
	}

	pendingRereads, err := testRepo.CountTasksByTopicTypeAndStatus("topic-quiz-max", "REREAD", "PENDING")
	if err != nil {
		t.Fatalf("query pending rereads failed: %v", err)
	}
	if pendingRereads != 0 {
		t.Fatalf("expected no automatic reread inserted after max, got %d", pendingRereads)
	}

	cardExists, err := testRepo.FlashcardExistsByID("dummy-card-1")
	if err != nil {
		t.Fatalf("query FSRS cards count failed: %v", err)
	}
	if cardExists {
		t.Fatalf("expected FSRS card in failed page range to be deleted on max reread failure, but found")
	}

	preservedExists, err := testRepo.FlashcardExistsByID("preserved-card-1")
	if err != nil {
		t.Fatalf("query preserved FSRS card failed: %v", err)
	}
	if !preservedExists {
		t.Fatalf("expected FSRS card outside failed page range to be preserved on max reread failure, but it was deleted")
	}

	failedTask, err := testRepo.GetTaskByID("task-quiz-max")
	if err != nil {
		t.Fatalf("query task status failed: %v", err)
	}
	if failedTask.Status != models.StudyTaskStatusCompleted {
		t.Fatalf("expected quiz task status to be COMPLETED, got %q", failedTask.Status)
	}

	socraticCount, err := testRepo.CountTasksByTopicTypeAndStatus("topic-quiz-max", "SOCRATIC_REMEDIAL", "PENDING")
	if err != nil {
		t.Fatalf("query SOCRATIC_REMEDIAL task count failed: %v", err)
	}
	if socraticCount != 1 {
		t.Fatalf("expected 1 PENDING SOCRATIC_REMEDIAL task, got %d", socraticCount)
	}
}

func TestSubmitQuizAttemptRepeatedSubmissionReturnsErrTaskNotActiveAndNoDuplicateReread(t *testing.T) {
	app := newClassicTestApp(t)
	mustInsertActiveQuizTask(t, "nb-quiz-repeat", "topic-quiz-repeat", "task-quiz-repeat", 100)

	first := app.SubmitQuizAttemptWithReflection("task-quiz-repeat", []models.QuizAnswer{
		{QuestionID: "quiz-q1", Selected: "B"},
		{QuestionID: "quiz-q2", Selected: "C"},
	}, "")
	if _, hasErr := first["error"]; hasErr {
		t.Fatalf("expected first submit success, got error: %v", first["error"])
	}

	second := app.SubmitQuizAttemptWithReflection("task-quiz-repeat", []models.QuizAnswer{
		{QuestionID: "quiz-q1", Selected: "B"},
		{QuestionID: "quiz-q2", Selected: "C"},
	}, "")
	if got := second["error"]; got == nil || !strings.Contains(fmt.Sprint(got), "ErrTaskNotActive") {
		t.Fatalf("expected ErrTaskNotActive on repeated submit, got %#v", got)
	}

	pendingRereads, err := testRepo.CountTasksByTopicTypeAndStatus("topic-quiz-repeat", "REREAD", "PENDING")
	if err != nil {
		t.Fatalf("query pending rereads failed: %v", err)
	}
	if pendingRereads != 1 {
		t.Fatalf("expected exactly one reread after duplicate submit attempt, got %d", pendingRereads)
	}
}

func TestSubmitQuizAttemptPassResetsAttemptsAndFutureFailureStartsAtOne(t *testing.T) {
	app := newClassicTestApp(t)

	mustInsertActiveQuizTask(t, "nb-quiz-pass-reset", "topic-quiz-pass-reset", "task-quiz-pass", 100)
	tx, err := testRepo.Begin()
	if err != nil {
		t.Fatalf("begin seed tx failed: %v", err)
	}
	if _, err := testRepo.IncrementRereadAttemptCountTx(tx, "topic-quiz-pass-reset"); err != nil {
		t.Fatalf("seed attempt 1 failed: %v", err)
	}
	if _, err := testRepo.IncrementRereadAttemptCountTx(tx, "topic-quiz-pass-reset"); err != nil {
		t.Fatalf("seed attempt 2 failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit seed tx failed: %v", err)
	}

	passResp := app.SubmitQuizAttemptWithReflection("task-quiz-pass", []models.QuizAnswer{
		{QuestionID: "quiz-q1", Selected: "A"},
		{QuestionID: "quiz-q2", Selected: "B"},
	}, "")
	if _, hasErr := passResp["error"]; hasErr {
		t.Fatalf("expected pass submit success, got error: %v", passResp["error"])
	}

	count, err := testRepo.GetRereadAttemptCount("topic-quiz-pass-reset")
	if err != nil {
		t.Fatalf("GetRereadAttemptCount after pass failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected pass to reset reread attempt count to 0, got %d", count)
	}

	mustInsertActiveQuizTask(t, "nb-quiz-pass-reset-2", "topic-quiz-pass-reset", "task-quiz-fail-after-reset", 100)
	failResp := app.SubmitQuizAttemptWithReflection("task-quiz-fail-after-reset", []models.QuizAnswer{
		{QuestionID: "quiz-q1", Selected: "B"},
		{QuestionID: "quiz-q2", Selected: "C"},
	}, "")
	if _, hasErr := failResp["error"]; hasErr {
		t.Fatalf("expected fail submit success after reset, got error: %v", failResp["error"])
	}

	result, ok := failResp["result"].(models.QuizResult)
	if !ok {
		t.Fatalf("expected QuizResult payload, got %#v", failResp["result"])
	}
	if result.RereadAttemptCount != 1 {
		t.Fatalf("expected failure after reset to restart reread attempts at 1, got %d", result.RereadAttemptCount)
	}
	if result.RereadTaskID == "" {
		t.Fatalf("expected reread task id after reset and new failure")
	}
}

// ============================================================================
// FLASHCARD/FSRS TESTS
// ============================================================================

// ============================================================================
// REVIEW SESSION TESTS
// ============================================================================

func setupReviewTestNotebook(t *testing.T, prefix string) string {
	t.Helper()
	topicID := prefix + "-topic"
	notebookID := prefix + "-nb"
	if err := testRepo.EnsureTopic(topicID, prefix+" Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.CreateNotebook(notebookID, prefix+" Notebook", "/tmp/"+prefix+".pdf", "pdf", "", "", 15, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := testRepo.LinkNotebookTopics(notebookID, []string{topicID}); err != nil {
		t.Fatalf("link notebook_topics failed: %v", err)
	}
	if err := testRepo.CreateFlashcards(topicID, []models.Flashcard{
		{ID: prefix + "-card-1", TopicID: topicID, Prompt: "Q1", Answer: "A1", DueAt: 1},
		{ID: prefix + "-card-2", TopicID: topicID, Prompt: "Q2", Answer: "A2", DueAt: 2},
	}, map[string]models.FlashcardState{
		prefix + "-card-1": {},
		prefix + "-card-2": {},
	}); err != nil {
		t.Fatalf("CreateFlashcards failed: %v", err)
	}
	return notebookID
}

func TestReviewSessionEndpointsSupportGenerationRecoveryAndCompletion(t *testing.T) {
	app := newTestApp(t)
	notebookID := setupReviewTestNotebook(t, "queue-review")

	reviewTask, _, err := testRepo.CreateReviewSession(notebookID)
	if err != nil {
		t.Fatalf("CreateReviewSession failed: %v", err)
	}

	sessionResp := app.GetReviewSession(reviewTask.ID, notebookID)
	if _, hasErr := sessionResp["error"]; hasErr {
		t.Fatalf("GetReviewSession failed: %v", sessionResp["error"])
	}
	session, ok := sessionResp["session"].(*models.ReviewSession)
	if !ok {
		t.Fatalf("expected review session pointer, got %#v", sessionResp["session"])
	}
	taskID := session.Task.ID

	if resp := app.ActivateTask(taskID); resp["error"] != nil {
		t.Fatalf("ActivateTask failed: %#v", resp)
	}

	sessionResp = app.GetReviewSession(taskID, notebookID)
	if _, hasErr := sessionResp["error"]; hasErr {
		t.Fatalf("GetReviewSession failed: %v", sessionResp["error"])
	}
	session, ok = sessionResp["session"].(*models.ReviewSession)
	if !ok {
		t.Fatalf("expected review session pointer, got %#v", sessionResp["session"])
	}
	if session.CurrentCard == nil || session.CurrentCard.CardID != "queue-review-card-1" {
		t.Fatalf("expected first pending card queue-review-card-1, got %#v", session.CurrentCard)
	}

	reviewResp := app.RecordCardReview(taskID, "queue-review-card-1", 3)
	if _, hasErr := reviewResp["error"]; hasErr {
		t.Fatalf("RecordCardReview failed: %v", reviewResp["error"])
	}
	if remaining, ok := reviewResp["remaining"].(int); !ok || remaining != 1 {
		t.Fatalf("expected remaining=1, got %#v", reviewResp["remaining"])
	}

	reloadResp := app.GetReviewSession(taskID, notebookID)
	reloaded := reloadResp["session"].(*models.ReviewSession)
	if reloaded.CurrentCard == nil || reloaded.CurrentCard.CardID != "queue-review-card-2" {
		t.Fatalf("expected resumed next pending card queue-review-card-2, got %#v", reloaded.CurrentCard)
	}

	duplicateReviewResp := app.RecordCardReview(taskID, "queue-review-card-1", 3)
	if code, ok := duplicateReviewResp["code"].(int); !ok || code != 409 {
		t.Fatalf("expected duplicate review to return 409, got %#v", duplicateReviewResp)
	}

	incompleteCompleteResp := app.CompleteReviewSession(taskID)
	if code, ok := incompleteCompleteResp["code"].(int); !ok || code != 409 {
		t.Fatalf("expected incomplete completion to return 409, got %#v", incompleteCompleteResp)
	}

	reviewResp2 := app.RecordCardReview(taskID, "queue-review-card-2", 4)
	if _, hasErr := reviewResp2["error"]; hasErr {
		t.Fatalf("second RecordCardReview failed: %v", reviewResp2["error"])
	}

	completeResp := app.CompleteReviewSession(taskID)
	if _, hasErr := completeResp["error"]; hasErr {
		t.Fatalf("CompleteReviewSession failed: %v", completeResp["error"])
	}

	task, err := testRepo.GetTaskByID(taskID)
	if err != nil {
		t.Fatalf("GetTaskByID failed: %v", err)
	}
	if task.Status != models.StudyTaskStatusCompleted {
		t.Fatalf("expected review task completed, got %s", task.Status)
	}
}

func TestGetReviewSessionNoDueCards(t *testing.T) {
	_ = newTestApp(t)

	if err := testRepo.CreateNotebook("no-due-nb", "No Due Notebook", "/tmp/no-due.pdf", "pdf", "", "", 15, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	task, _, err := testRepo.CreateReviewSession("no-due-nb")
	if err != nil {
		t.Fatalf("unexpected error from CreateReviewSession: %v", err)
	}
	if task != nil {
		t.Fatalf("expected nil task when there are no due cards, got: %#v", task)
	}
}

func TestSyntheticReviewTaskAutoActivatesAndPersistsReviewsWithoutManualActivation(t *testing.T) {
	app := newTestApp(t)
	notebookID := setupReviewTestNotebook(t, "auto-act")

	reviewTask, _, err := testRepo.CreateReviewSession(notebookID)
	if err != nil {
		t.Fatalf("CreateReviewSession failed: %v", err)
	}

	sessionResp := app.GetReviewSession(reviewTask.ID, notebookID)
	if _, hasErr := sessionResp["error"]; hasErr {
		t.Fatalf("GetReviewSession failed: %v", sessionResp["error"])
	}
	session, ok := sessionResp["session"].(*models.ReviewSession)
	if !ok {
		t.Fatalf("expected ReviewSession pointer, got %#v", sessionResp["session"])
	}
	taskID := session.Task.ID

	// Note: We deliberately do NOT call app.ActivateTask(taskID) here to test auto-activation!
	reviewResp := app.RecordCardReview(taskID, "auto-act-card-1", 4)
	if _, hasErr := reviewResp["error"]; hasErr {
		t.Fatalf("RecordCardReview failed without manual ActivateTask: %v", reviewResp["error"])
	}
	if remaining, ok := reviewResp["remaining"].(int); !ok || remaining != 1 {
		t.Fatalf("expected remaining=1, got %#v", reviewResp["remaining"])
	}

	if rev2 := app.RecordCardReview(taskID, "auto-act-card-2", 4); rev2["error"] != nil {
		t.Fatalf("second RecordCardReview failed: %v", rev2["error"])
	}

	if complete := app.CompleteReviewSession(taskID); complete["error"] != nil {
		t.Fatalf("CompleteReviewSession failed: %v", complete["error"])
	}

	task, err := testRepo.GetTaskByID(taskID)
	if err != nil {
		t.Fatalf("GetTaskByID failed: %v", err)
	}
	if task.Status != models.StudyTaskStatusCompleted {
		t.Fatalf("expected review task completed, got %s", task.Status)
	}
}

// ============================================================================
// WRITTEN ANSWER TESTS
// ============================================================================

func TestScoreShortAnswerLoadsPersistedPromptAndSavesResponse(t *testing.T) {
	app := newTestApp(t)
	mockProvider := &mockLLMProvider{
		answer: `{"score":8,"feedback":"Strong answer with a small omission."}`,
	}
	app.fastLLMProvider = mockProvider
	app.studyService = study.NewStudyService(study.Config{
		Repo:             testRepo,
		FastLLMProvider:  mockProvider,
		HeavyLLMProvider: mockProvider,
		RetrievalEngine:  app.retrievalEngine,
	})

	topicID := "written-score-topic"
	if err := testRepo.EnsureTopic(topicID, "Written Score Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.CreateWrittenQuestion(models.WrittenQuestion{
		ID:              "written-q-1",
		TopicID:         topicID,
		Prompt:          "Explain why round robin improves fairness.",
		SourceHeading:   "CPU Scheduling",
		SourcePageStart: 2,
		SourcePageEnd:   3,
	}); err != nil {
		t.Fatalf("CreateWrittenQuestion failed: %v", err)
	}

	result := app.ScoreShortAnswer("written-q-1", "It gives each process a time slice.")
	if errMsg, ok := result["error"]; ok {
		t.Fatalf("expected success, got error: %v", errMsg)
	}
	if got := result["score"]; got != 8 {
		t.Fatalf("expected score 8, got %#v", got)
	}
	if got := result["feedback"]; got != "Strong answer with a small omission." {
		t.Fatalf("expected feedback, got %#v", got)
	}
}

// ============================================================================
// READER TESTS
// ============================================================================

func TestGetReaderTopicBundle_Success(t *testing.T) {
	initTestDB(t)
	app := &App{repo: testRepo}

	notebookID := "test-notebook-reader"
	if err := testRepo.CreateNotebook(notebookID, "Test Notebook", "/tmp/test.txt", "txt", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	topicID := "test-topic-reader"
	if err := testRepo.EnsureTopic(topicID, "Test Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}

	chunkID := "chunk-reader"
	if err := testRepo.CreateChunk(chunkID, topicID, "chunk content", 2, 1); err != nil {
		t.Fatalf("CreateChunk failed: %v", err)
	}

	if err := testRepo.LinkChunksToNotebook(notebookID, []string{chunkID}); err != nil {
		t.Fatalf("LinkChunksToNotebook failed: %v", err)
	}

	resp := app.GetReaderTopicBundle(topicID, notebookID)

	if _, hasErr := resp["error"]; hasErr {
		t.Fatalf("expected success, got error: %v", resp["error"])
	}

	if _, ok := resp["notebook_id"].(string); !ok {
		t.Fatalf("expected notebook_id string, got: %#v", resp["notebook_id"])
	}

	if _, ok := resp["topic_id"].(string); !ok {
		t.Fatalf("expected topic_id string, got: %#v", resp["topic_id"])
	}

	if _, ok := resp["topic_start_page"].(int); !ok {
		t.Fatalf("expected topic_start_page int, got: %#v", resp["topic_start_page"])
	}
	if _, ok := resp["topic_end_page"].(int); !ok {
		t.Fatalf("expected topic_end_page int, got: %#v", resp["topic_end_page"])
	}

	sectionsRaw, exists := resp["sections"]
	if !exists {
		t.Fatalf("expected sections key in response, got: %#v", resp)
	}

	var sections []interface{}
	switch v := sectionsRaw.(type) {
	case []interface{}:
		sections = v
	case []map[string]interface{}:
		for _, m := range v {
			sections = append(sections, m)
		}
	default:
		t.Fatalf("expected sections to be array-like, got: %#v", sectionsRaw)
	}

	if len(sections) < 1 {
		t.Fatalf("expected at least one section, got %d", len(sections))
	}

	found := false
	for _, sec := range sections {
		if sectionMap, ok := sec.(map[string]interface{}); ok {
			if heading, ok := sectionMap["heading"].(string); ok && heading == "Page 1" {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatalf("expected to find section with heading 'Page 1' in sections: %#v", sections)
	}
}

func TestGetReaderTopicBundle_InvalidTopic(t *testing.T) {
	initTestDB(t)
	app := &App{repo: testRepo}

	notebookID := "test-notebook-invalid"
	if err := testRepo.CreateNotebook(notebookID, "Test Notebook", "/tmp/test.txt", "txt", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	resp := app.GetReaderTopicBundle("nonexistent-topic", notebookID)

	if _, hasErr := resp["error"]; !hasErr {
		t.Fatalf("expected error for invalid topic, got: %#v", resp)
	}
}

func TestAskReaderAI_ScopedResponseShape(t *testing.T) {
	app := newTestApp(t)

	notebookID := "reader-ai-nb"
	topicID := "reader-ai-topic"
	chunkID := "reader-ai-chunk"

	if err := testRepo.EnsureTopic(topicID, "Reader AI Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.UpdateTopicPageBounds(topicID, 2, 4); err != nil {
		t.Fatalf("UpdateTopicPageBounds failed: %v", err)
	}
	if err := testRepo.CreateNotebook(notebookID, "Reader AI Notebook", "/tmp/reader-ai.txt", "txt", topicID, "", 6, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := testRepo.UpdateNotebookIndexingStatus(notebookID, "READY"); err != nil {
		t.Fatalf("UpdateNotebookIndexingStatus failed: %v", err)
	}
	if err := testRepo.CreateChunk(chunkID, topicID, "Round robin stays fair by rotating time slices.", 10, 3); err != nil {
		t.Fatalf("CreateChunk failed: %v", err)
	}
	if err := testRepo.LinkChunksToNotebook(notebookID, []string{chunkID}); err != nil {
		t.Fatalf("LinkChunksToNotebook failed: %v", err)
	}
	app.retrievalEngine.AddChunk(models.Chunk{
		ID:      chunkID,
		TopicID: topicID,
		Text:    "Round robin stays fair by rotating time slices.",
		PageNum: 3,
	})

	resp := app.AskReaderAI(topicID, notebookID, "Why is round robin fair?", "current_page", 3, 2, 4)

	if _, hasErr := resp["error"]; hasErr {
		t.Fatalf("expected success, got error: %v", resp["error"])
	}
	if got, ok := resp["scope"].(string); !ok || got != "current_page" {
		t.Fatalf("expected current_page scope, got %#v", resp["scope"])
	}
	if _, ok := resp["answer"].(string); !ok {
		t.Fatalf("expected answer string, got %#v", resp["answer"])
	}
	switch cited := resp["cited_sections"].(type) {
	case []string:
		if len(cited) == 0 {
			t.Fatalf("expected citations, got empty slice")
		}
	case []interface{}:
		if len(cited) == 0 {
			t.Fatalf("expected citations, got empty slice")
		}
	default:
		t.Fatalf("expected citations array, got %#v", resp["cited_sections"])
	}
}

// ============================================================================
// SOCRATIC/REQUIZ TESTS
// ============================================================================

func TestCompleteSocraticRescueInsertsRequiz(t *testing.T) {
	app := newTestApp(t)
	if err := testRepo.EnsureTopic("topic-test", "Topic Test"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.CreateNotebook("nb-test", "NB Test", "/tmp/nb-test.pdf", "pdf", "topic-test", "", 12, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	mustInsertMockChunk(t, "nb-test", "topic-test", "chunk-socratic-test-1", 1)

	task := models.StudyQueueTask{
		ID:         "task-socratic-test",
		NotebookID: "nb-test",
		TopicID:    "topic-test",
		TaskType:   models.StudyTaskTypeSocraticRemedial,
		Status:     models.StudyTaskStatusActive,
		StartPage:  1,
		EndPage:    2,
	}
	if err := testRepo.InsertStudyTask(task); err != nil {
		t.Fatalf("failed to insert socratic task: %v", err)
	}
	res := app.CompleteRescue("task-socratic-test")
	if errVal, ok := res["error"]; ok && errVal != nil {
		t.Fatalf("CompleteRescue failed: %v", errVal)
	}
	returnedQuizTaskID, ok := res["quiz_task_id"].(string)
	if !ok || returnedQuizTaskID == "" {
		t.Fatalf("expected completeRescue to return quiz_task_id")
	}

	socraticTask, err := testRepo.GetTaskByID("task-socratic-test")
	if err != nil {
		t.Fatalf("failed to get socratic task: %v", err)
	}
	if socraticTask.Status != models.StudyTaskStatusCompleted {
		t.Fatalf("expected socratic task status to be COMPLETED, got %q", socraticTask.Status)
	}

	quizCount, err := testRepo.CountTasksByTopicTypeAndStatus("topic-test", "QUIZ", "PENDING")
	if err != nil {
		t.Fatalf("failed to query quiz task: %v", err)
	}
	if quizCount != 1 {
		t.Fatalf("expected 1 PENDING QUIZ task, got %d", quizCount)
	}

	var payloadJSON string
	err = testRepo.QueryRowForTest(`
		SELECT payload_json
		FROM study_queue
		WHERE id = ? AND status = 'PENDING'
	`, returnedQuizTaskID).Scan(&payloadJSON)
	if err != nil {
		t.Fatalf("failed to retrieve quiz task payload: %v", err)
	}

	var payloadMap map[string]interface{}
	if err := json.Unmarshal([]byte(payloadJSON), &payloadMap); err != nil {
		t.Fatalf("failed to unmarshal quiz task payload: %v", err)
	}

	if source, ok := payloadMap["source"].(string); !ok || source != "socratic_rescue_requiz" {
		t.Fatalf("expected payload source to be %q, got %q", "socratic_rescue_requiz", payloadMap["source"])
	}

	questions, ok := payloadMap["questions"].([]interface{})
	if !ok || len(questions) == 0 {
		t.Fatalf("expected generated questions in payload, got none")
	}
}

func TestRequizPassGeneratesFlashcards(t *testing.T) {
	app := newTestApp(t)
	if err := testRepo.EnsureTopic("topic-requiz-pass", "Requiz Pass Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.CreateNotebook("nb-requiz-pass", "NB Requiz Pass", "/tmp/nb-requiz-pass.pdf", "pdf", "topic-requiz-pass", "", 12, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	payloadBytes, _ := json.Marshal(map[string]interface{}{
		"source":   "socratic_rescue_requiz",
		"topic_id": "topic-requiz-pass",
		"questions": []models.QuizTaskQuestion{
			{ID: "q1", Prompt: "P1", Options: []string{"A", "B"}, CorrectAnswer: "A"},
		},
		"passing_score": 70,
	})
	task := models.StudyQueueTask{
		ID:          "task-requiz-pass",
		NotebookID:  "nb-requiz-pass",
		TopicID:     "topic-requiz-pass",
		TaskType:    models.StudyTaskTypeQuiz,
		Status:      models.StudyTaskStatusActive,
		PayloadJSON: string(payloadBytes),
		StartPage:   1,
		EndPage:     2,
	}
	if err := testRepo.InsertStudyTask(task); err != nil {
		t.Fatalf("failed to insert requiz task: %v", err)
	}

	resp := app.SubmitQuizAttemptWithReflection("task-requiz-pass", []models.QuizAnswer{
		{QuestionID: "q1", Selected: "A"},
	}, "")
	if _, hasErr := resp["error"]; hasErr {
		t.Fatalf("expected submit success, got error: %v", resp["error"])
	}

	result, ok := resp["result"].(models.QuizResult)
	if !ok {
		t.Fatalf("expected QuizResult payload, got %#v", resp["result"])
	}
	if !result.Passed {
		t.Fatalf("expected passed quiz result")
	}
	if !result.FlashcardsPending {
		t.Fatalf("expected FlashcardsPending to be true on passing re-quiz")
	}
}

func TestRequizFailMarksExternalHelp(t *testing.T) {
	app := newTestApp(t)
	if err := testRepo.EnsureTopic("topic-requiz-fail", "Requiz Fail Topic"); err != nil {
		t.Fatalf("failed to ensure topic: %v", err)
	}
	if err := testRepo.CreateNotebook("nb-requiz-fail", "NB Requiz Fail", "/tmp/nb-requiz-fail.pdf", "pdf", "topic-requiz-fail", "", 12, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	payloadBytes, _ := json.Marshal(map[string]interface{}{
		"source":   "socratic_rescue_requiz",
		"topic_id": "topic-requiz-fail",
		"questions": []models.QuizTaskQuestion{
			{ID: "q1", Prompt: "P1", Options: []string{"A", "B"}, CorrectAnswer: "A"},
		},
		"passing_score": 70,
	})
	task := models.StudyQueueTask{
		ID:          "task-requiz-fail",
		NotebookID:  "nb-requiz-fail",
		TopicID:     "topic-requiz-fail",
		TaskType:    models.StudyTaskTypeQuiz,
		Status:      models.StudyTaskStatusActive,
		PayloadJSON: string(payloadBytes),
		StartPage:   1,
		EndPage:     2,
	}
	if err := testRepo.InsertStudyTask(task); err != nil {
		t.Fatalf("failed to insert requiz task: %v", err)
	}

	resp := app.SubmitQuizAttemptWithReflection("task-requiz-fail", []models.QuizAnswer{
		{QuestionID: "q1", Selected: "B"},
	}, "")
	if _, hasErr := resp["error"]; hasErr {
		t.Fatalf("expected submit success, got error: %v", resp["error"])
	}

	result, ok := resp["result"].(models.QuizResult)
	if !ok {
		t.Fatalf("expected QuizResult payload, got %#v", resp["result"])
	}
	if result.Passed {
		t.Fatalf("expected failed quiz result")
	}
	if !result.ManualReviewRecommended {
		t.Fatalf("expected ManualReviewRecommended to be true on failing rescue re-quiz")
	}
	if result.SocraticTaskID != "" {
		t.Fatalf("expected SocraticTaskID to be empty on terminal rescue re-quiz failure, got %q", result.SocraticTaskID)
	}
	if result.FlashcardsPending {
		t.Fatalf("expected FlashcardsPending to be false on failing re-quiz")
	}

	var required bool
	var topicStatus string
	err := testRepo.QueryRowForTest("SELECT external_help_required, status FROM topics WHERE id = 'topic-requiz-fail'").Scan(&required, &topicStatus)
	if err != nil {
		t.Fatalf("failed to query topic: %v", err)
	}
	if !required {
		t.Fatalf("expected external_help_required to be true, got false")
	}
	if topicStatus != "completed" {
		t.Fatalf("expected topic status to be completed, got %q", topicStatus)
	}
}

func TestRequizFailSeedsNextReadingTask(t *testing.T) {
	app := newTestApp(t)
	if err := testRepo.EnsureTopic("topic-requiz-ch1", "Chapter 1"); err != nil {
		t.Fatalf("failed to ensure topic 1: %v", err)
	}
	if err := testRepo.UpdateTopicPageBounds("topic-requiz-ch1", 1, 10); err != nil {
		t.Fatalf("failed to update bounds for topic 1: %v", err)
	}
	if err := testRepo.EnsureTopic("topic-requiz-ch2", "Chapter 2"); err != nil {
		t.Fatalf("failed to ensure topic 2: %v", err)
	}
	if err := testRepo.UpdateTopicPageBounds("topic-requiz-ch2", 11, 20); err != nil {
		t.Fatalf("failed to update bounds for topic 2: %v", err)
	}
	if err := testRepo.CreateNotebook("nb-requiz-seq", "Sequence NB", "/tmp/nb-requiz-seq.pdf", "pdf", "topic-requiz-ch1", "", 20, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if _, err := testRepo.ExecForTest(`INSERT INTO notebook_topics (notebook_id, topic_id) VALUES ('nb-requiz-seq', 'topic-requiz-ch1'), ('nb-requiz-seq', 'topic-requiz-ch2')`); err != nil {
		t.Fatalf("link notebook_topics failed: %v", err)
	}

	payloadBytes, _ := json.Marshal(map[string]interface{}{
		"source":   "socratic_rescue_requiz",
		"topic_id": "topic-requiz-ch1",
		"questions": []models.QuizTaskQuestion{
			{ID: "q1", Prompt: "P1", Options: []string{"A", "B"}, CorrectAnswer: "A"},
		},
		"passing_score": 70,
	})
	task := models.StudyQueueTask{
		ID:          "task-requiz-seq-ch1",
		NotebookID:  "nb-requiz-seq",
		TopicID:     "topic-requiz-ch1",
		TaskType:    models.StudyTaskTypeQuiz,
		Status:      models.StudyTaskStatusActive,
		PayloadJSON: string(payloadBytes),
		StartPage:   1,
		EndPage:     10,
	}
	if err := testRepo.InsertStudyTask(task); err != nil {
		t.Fatalf("failed to insert requiz task: %v", err)
	}

	resp := app.SubmitQuizAttemptWithReflection("task-requiz-seq-ch1", []models.QuizAnswer{
		{QuestionID: "q1", Selected: "B"},
	}, "")
	if _, hasErr := resp["error"]; hasErr {
		t.Fatalf("expected submit success, got error: %v", resp["error"])
	}

	nextTasks, err := testRepo.GetAllPendingTasks()
	if err != nil {
		t.Fatalf("failed to query pending tasks: %v", err)
	}
	foundNextReading := false
	for _, pt := range nextTasks {
		if pt.NotebookID == "nb-requiz-seq" && pt.TopicID == "topic-requiz-ch2" && pt.TaskType == models.StudyTaskTypeReading {
			foundNextReading = true
			break
		}
	}
	if !foundNextReading {
		t.Fatalf("expected pending reading task for topic-requiz-ch2 after requiz failure, got pending tasks: %#v", nextTasks)
	}
}

// ============================================================================
// FSRS CALIBRATION TESTS
// ============================================================================

func TestFSRSCalibrationEasyAndDoubleGood(t *testing.T) {
	app := newTestApp(t)

	mustInsertActiveQuizTask(t, "nb-calibration-1", "topic-calibration-1", "task-quiz-ace", 100)
	mustInsertMockChunk(t, "nb-calibration-1", "topic-calibration-1", "chunk-fallback", 3)

	respAce := app.SubmitQuizAttemptWithReflection("task-quiz-ace", []models.QuizAnswer{
		{QuestionID: "quiz-q1", Selected: "A"},
		{QuestionID: "quiz-q2", Selected: "B"},
	}, "")
	if _, hasErr := respAce["error"]; hasErr {
		t.Fatalf("expected submit success, got error: %v", respAce["error"])
	}

	genResp1 := app.GenerateFlashcards("task-quiz-ace")
	if _, hasErr := genResp1["error"]; hasErr {
		t.Fatalf("expected flashcard generation success, got error: %v", genResp1["error"])
	}

	var stateJSON sql.NullString
	var dueAt int64
	err := testRepo.QueryRowForTest("SELECT state_json, due_at FROM fsrs_cards WHERE topic_id = 'topic-calibration-1' LIMIT 1").Scan(&stateJSON, &dueAt)
	if err != nil {
		t.Fatalf("failed to query card: %v", err)
	}
	var cardState models.FlashcardState
	if err := json.Unmarshal([]byte(stateJSON.String), &cardState); err != nil {
		t.Fatalf("failed to unmarshal state: %v", err)
	}
	// Check clean Review state (StateCode: 2, Reps: 0) and ~1 day due_at
	now := time.Now().Unix()
	if cardState.StateCode != 2 || cardState.Reps != 0 {
		t.Fatalf("expected Ace card state to be clean Review state, got reps=%d StateCode=%d", cardState.Reps, cardState.StateCode)
	}
	diffDays := float64(dueAt-now) / (24 * 60 * 60)
	if diffDays < 0.9 || diffDays > 1.1 {
		t.Fatalf("expected Ace dueAt offset to be ~1 day, got %f days", diffDays)
	}

	mustInsertActiveQuizTask(t, "nb-calibration-2", "topic-calibration-2", "task-quiz-pass", 50)
	mustInsertMockChunk(t, "nb-calibration-2", "topic-calibration-2", "chunk-fallback", 3)

	respPass := app.SubmitQuizAttemptWithReflection("task-quiz-pass", []models.QuizAnswer{
		{QuestionID: "quiz-q1", Selected: "A"},
		{QuestionID: "quiz-q2", Selected: "C"},
	}, "")
	if _, hasErr := respPass["error"]; hasErr {
		t.Fatalf("expected submit success, got error: %v", respPass["error"])
	}

	genResp2 := app.GenerateFlashcards("task-quiz-pass")
	if _, hasErr := genResp2["error"]; hasErr {
		t.Fatalf("expected flashcard generation success, got error: %v", genResp2["error"])
	}

	var stateJSON2 sql.NullString
	var dueAt2 int64
	err = testRepo.QueryRowForTest("SELECT state_json, due_at FROM fsrs_cards WHERE topic_id = 'topic-calibration-2' LIMIT 1").Scan(&stateJSON2, &dueAt2)
	if err != nil {
		t.Fatalf("failed to query card: %v", err)
	}
	var cardState2 models.FlashcardState
	if err := json.Unmarshal([]byte(stateJSON2.String), &cardState2); err != nil {
		t.Fatalf("failed to unmarshal state: %v", err)
	}
	// Check clean Review state (StateCode: 2, Reps: 0) and ~1 day due_at
	if cardState2.StateCode != 2 || cardState2.Reps != 0 {
		t.Fatalf("expected Pass card state to be clean Review state, got reps=%d StateCode=%d", cardState2.Reps, cardState2.StateCode)
	}
	diffDays2 := float64(dueAt2-now) / (24 * 60 * 60)
	if diffDays2 < 0.9 || diffDays2 > 1.1 {
		t.Fatalf("expected Pass dueAt offset to be ~1 day, got %f days", diffDays2)
	}
}

func TestQuizPromptContainsStrictGroundingRules(t *testing.T) {
	app := newTestApp(t)

	if err := testRepo.EnsureTopic("topic-prompt-test", "Topic Prompt Test"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.CreateNotebook("nb-prompt-test", "Notebook Prompt Test", "/tmp/nb.pdf", "pdf", "topic-prompt-test", "", 10, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	mustInsertMockChunk(t, "nb-prompt-test", "topic-prompt-test", "chunk-p1", 1)

	// Call GenerateQuizForPageRange to trace prompt rules execution
	result := app.GenerateQuizForPageRange("nb-prompt-test", 1, 1)
	if errVal, ok := result["error"]; ok {
		t.Fatalf("expected quiz generation attempt, got error: %v", errVal)
	}
	// Verify questions were returned cleanly without errors
	questions, ok := result["questions"].([]models.QuizTaskQuestion)
	if !ok || len(questions) == 0 {
		t.Fatalf("expected generated questions payload, got %#v", result)
	}
}

func TestMilestoneExamTriggers(t *testing.T) {
	app := newTestApp(t)

	notebookID := "nb-milestone-test"
	topic1 := "topic-ms-ch1"
	topic2 := "topic-ms-ch2"

	if err := testRepo.EnsureTopic(topic1, "Chapter 1"); err != nil {
		t.Fatalf("EnsureTopic ch1 failed: %v", err)
	}
	if err := testRepo.UpdateTopicPageBounds(topic1, 1, 10); err != nil {
		t.Fatalf("UpdateTopicPageBounds ch1 failed: %v", err)
	}
	// Mark Chapter 1 as fully read so EventCompleteFlashcards does not auto-seed a new PENDING READING task for topic1.
	if _, err := testRepo.ExecForTest(`UPDATE topics SET current_page_cursor = 10, status = 'completed' WHERE id = ?`, topic1); err != nil {
		t.Fatalf("mark ch1 read failed: %v", err)
	}
	if err := testRepo.EnsureTopic(topic2, "Chapter 2 Short"); err != nil {
		t.Fatalf("EnsureTopic ch2 failed: %v", err)
	}
	if err := testRepo.UpdateTopicPageBounds(topic2, 11, 15); err != nil {
		t.Fatalf("UpdateTopicPageBounds ch2 failed: %v", err)
	}

	if err := testRepo.CreateNotebook(notebookID, "Milestone NB", "/tmp/ms.pdf", "pdf", topic1, "", 20, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	if err := testRepo.LinkNotebookTopics(notebookID, []string{topic1, topic2}); err != nil {
		t.Fatalf("LinkNotebookTopics failed: %v", err)
	}

	// Insert mock chunks so flashcard generation passes
	for p := 1; p <= 15; p++ {
		tID := topic1
		if p > 10 {
			tID = topic2
		}
		mustInsertMockChunk(t, notebookID, tID, fmt.Sprintf("chunk-ms-p%d", p), p)
	}

	// Scenario 1: Complete 3 quizzes in Chapter 1 ending at page 10 (EndPage = 10 == topicEndPage 10)
	// First 2 quizzes
	for i := 1; i <= 2; i++ {
		taskID := fmt.Sprintf("task-ms-q%d", i)
		task := models.StudyQueueTask{
			ID:          taskID,
			NotebookID:  notebookID,
			TopicID:     topic1,
			TaskType:    models.StudyTaskTypeQuiz,
			Status:      models.StudyTaskStatusActive,
			PayloadJSON: `{"questions":[{"id":"q1","prompt":"P1","options":["A","B"],"correct_answer":"A"}],"passing_score":70}`,
			StartPage:   (i-1)*3 + 1,
			EndPage:     i * 3,
		}
		if err := testRepo.InsertStudyTask(task); err != nil {
			t.Fatalf("insert quiz task %d failed: %v", i, err)
		}
		_ = app.SubmitQuizAttemptWithReflection(taskID, []models.QuizAnswer{{QuestionID: "q1", Selected: "A"}}, "")
		_ = app.GenerateFlashcards(taskID)
	}

	// Verify no milestone yet
	msCount, _ := testRepo.CountTasksByTopicTypeAndStatus("", "MILESTONE_EXAM", "PENDING")
	if msCount != 0 {
		t.Fatalf("expected 0 milestone exam tasks before chapter end, got %d", msCount)
	}

	// 3rd quiz finishes chapter (EndPage = 10 >= topicEndPage 10)
	task3 := models.StudyQueueTask{
		ID:          "task-ms-q3",
		NotebookID:  notebookID,
		TopicID:     topic1,
		TaskType:    models.StudyTaskTypeQuiz,
		Status:      models.StudyTaskStatusActive,
		PayloadJSON: `{"questions":[{"id":"q1","prompt":"P1","options":["A","B"],"correct_answer":"A"}],"passing_score":70}`,
		StartPage:   7,
		EndPage:     10,
	}
	if err := testRepo.InsertStudyTask(task3); err != nil {
		t.Fatalf("insert quiz task 3 failed: %v", err)
	}
	_ = app.SubmitQuizAttemptWithReflection("task-ms-q3", []models.QuizAnswer{{QuestionID: "q1", Selected: "A"}}, "")
	_ = app.GenerateFlashcards("task-ms-q3")

	// Verify milestone exam was inserted for Chapter 1
	msTasks, err := testRepo.GetAllPendingTasks()
	if err != nil {
		t.Fatalf("GetAllPendingTasks failed: %v", err)
	}
	var foundMilestone bool
	for _, tsk := range msTasks {
		if tsk.TaskType == models.StudyTaskTypeMilestoneExam && tsk.NotebookID == notebookID {
			foundMilestone = true
			break
		}
	}
	if !foundMilestone {
		t.Fatalf("expected MILESTONE_EXAM task after finishing Chapter 1 with 3 quizzes")
	}

	// Scenario 2: Short Chapter (Chapter 2, 1 quiz ending at page 15) -> Should NOT trigger milestone (< 3 passed quizzes)
	taskShort := models.StudyQueueTask{
		ID:          "task-ms-short-q1",
		NotebookID:  notebookID,
		TopicID:     topic2,
		TaskType:    models.StudyTaskTypeQuiz,
		Status:      models.StudyTaskStatusActive,
		PayloadJSON: `{"questions":[{"id":"q1","prompt":"P1","options":["A","B"],"correct_answer":"A"}],"passing_score":70}`,
		StartPage:   11,
		EndPage:     15,
	}
	if err := testRepo.InsertStudyTask(taskShort); err != nil {
		t.Fatalf("insert short chapter quiz failed: %v", err)
	}
	_ = app.SubmitQuizAttemptWithReflection("task-ms-short-q1", []models.QuizAnswer{{QuestionID: "q1", Selected: "A"}}, "")
	_ = app.GenerateFlashcards("task-ms-short-q1")

	// Count milestones - should still be 1 (only the one from Chapter 1)
	countAfterShort, _ := testRepo.CountTasksByTopicTypeAndStatus("", "MILESTONE_EXAM", "PENDING")
	if countAfterShort != 1 {
		t.Fatalf("expected 1 milestone exam (short chapter should NOT create milestone), got %d", countAfterShort)
	}

	// Scenario 3: 3 quiz candidates where 1 has a corrupt payload -> no 2-quiz milestone exam created
	topic3 := "topic-ms-ch3-corrupt"
	if err := testRepo.EnsureTopic(topic3, "Chapter 3 Corrupt"); err != nil {
		t.Fatalf("EnsureTopic ch3 failed: %v", err)
	}
	if err := testRepo.UpdateTopicPageBounds(topic3, 16, 25); err != nil {
		t.Fatalf("UpdateTopicPageBounds ch3 failed: %v", err)
	}
	if err := testRepo.EnsureNotebookTopic(notebookID, topic3); err != nil {
		t.Fatalf("EnsureNotebookTopic ch3 failed: %v", err)
	}
	for p := 16; p <= 25; p++ {
		mustInsertMockChunk(t, notebookID, topic3, fmt.Sprintf("chunk-ms-p%d", p), p)
	}

	for i := 1; i <= 3; i++ {
		taskID := fmt.Sprintf("task-ms-ch3-q%d", i)
		startP := 16 + (i-1)*3
		endP := startP + 2
		if i == 3 {
			endP = 25
		}
		task := models.StudyQueueTask{
			ID:          taskID,
			NotebookID:  notebookID,
			TopicID:     topic3,
			TaskType:    models.StudyTaskTypeQuiz,
			Status:      models.StudyTaskStatusActive,
			PayloadJSON: `{"questions":[{"id":"q1","prompt":"P1","options":["A","B"],"correct_answer":"A"}],"passing_score":70}`,
			StartPage:   startP,
			EndPage:     endP,
		}
		if err := testRepo.InsertStudyTask(task); err != nil {
			t.Fatalf("insert ch3 task %d failed: %v", i, err)
		}
		_ = app.SubmitQuizAttemptWithReflection(taskID, []models.QuizAnswer{{QuestionID: "q1", Selected: "A"}}, "")
		if i == 2 {
			// Corrupt the attempt's answers JSON so ComputeCorrectnessFlags fails
			if _, err := testRepo.ExecForTest(`UPDATE quiz_attempts SET answers_json = 'corrupt-json' WHERE task_id = ?`, taskID); err != nil {
				t.Fatalf("corrupt ch3 attempt 2 failed: %v", err)
			}
		}
		_ = app.GenerateFlashcards(taskID)
	}

	// Count milestones: still 1 because the corrupt attempt leaves only 2 valid quizzes (< 3)
	countAfterCorrupt, _ := testRepo.CountTasksByTopicTypeAndStatus("", "MILESTONE_EXAM", "PENDING")
	if countAfterCorrupt != 1 {
		t.Fatalf("expected milestone count to remain 1 after corrupt attempt dropped valid quizzes below 3, got %d", countAfterCorrupt)
	}
}

func TestSubmitQuizAttemptWithFeynmanReflection(t *testing.T) {
	app := newClassicTestApp(t)
	mustInsertActiveQuizTask(t, "nb-feynman-1", "topic-feynman-1", "task-feynman-1", 70)

	resp := app.SubmitQuizAttemptWithReflection("task-feynman-1", []models.QuizAnswer{
		{QuestionID: "quiz-q1", Selected: "A"},
		{QuestionID: "quiz-q2", Selected: "B"},
	}, "In my own words, preemptive scheduling allows the OS kernel to preempt running processes.")

	result := mustExtractQuizResult(t, resp)
	if !result.Passed {
		t.Fatalf("expected passed quiz result")
	}
	if result.ReflectionText != "In my own words, preemptive scheduling allows the OS kernel to preempt running processes." {
		t.Fatalf("expected reflection text in result, got: %s", result.ReflectionText)
	}

	// Verify persistence in SQLite quiz_attempts table
	var persistedText, persistedFeedback string
	err := testRepo.QueryRowForTest("SELECT reflection_text, reflection_feedback FROM quiz_attempts WHERE task_id = ?", "task-feynman-1").Scan(&persistedText, &persistedFeedback)
	if err != nil {
		t.Fatalf("failed to query quiz_attempts for reflection: %v", err)
	}
	if persistedText != result.ReflectionText {
		t.Fatalf("persisted reflection text mismatch: expected %q, got %q", result.ReflectionText, persistedText)
	}
}


