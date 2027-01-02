package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"ai-tutor/internal/db"
	"ai-tutor/internal/llm"
	"ai-tutor/internal/models"
	"ai-tutor/internal/notebook"
	"ai-tutor/internal/retrieval"
	"ai-tutor/internal/scheduler"
	"ai-tutor/internal/study"
)

var testRepo *db.Repository

func initTestDB(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	tempDB := filepath.Join(t.TempDir(), "studyloop-test.db")
	repo, err := db.Init(tempDB, "")
	if err != nil {
		t.Fatalf("failed to init test db: %v", err)
	}
	testRepo = repo
	t.Cleanup(func() {
		if err := testRepo.Close(); err != nil {
			t.Fatalf("failed to close test db: %v", err)
		}
		testRepo = nil
	})
	if err := testRepo.SeedDemoDataForTests(); err != nil {
		t.Fatalf("failed to seed test data: %v", err)
	}
}

func initCleanTestDB(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	tempDB := filepath.Join(t.TempDir(), "studyloop-test.db")
	repo, err := db.Init(tempDB, "")
	if err != nil {
		t.Fatalf("failed to init clean test db: %v", err)
	}
	testRepo = repo
	t.Cleanup(func() {
		if err := testRepo.Close(); err != nil {
			t.Fatalf("failed to close clean test db: %v", err)
		}
		testRepo = nil
	})
}

func initTestProvider(t *testing.T) *llm.Provider {
	t.Helper()

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" && r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}

		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		content := "Round Robin gives each process a fixed time slice."
		if len(body.Messages) > 0 {
			prompt := body.Messages[0].Content
			promptLower := strings.ToLower(prompt)
			switch {
			case strings.Contains(promptLower, "flashcard"):
				count := extractRequestedCount(prompt, "Generate up to ")
				if count == 1 {
					count = extractRequestedCount(prompt, "Generate exactly ")
				}
				content = flashcardJSON(count, extractFirstChunkID(prompt))
			case strings.Contains(promptLower, "quiz"):
				count := extractRequestedCount(prompt, "Generate exactly ")
				if count <= 0 {
					count = extractRequestedCount(prompt, "Generate up to ")
				}
				if count <= 0 {
					count = 3
				}
				content = questionJSON(count, extractFirstChunkID(prompt))
			}
		}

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
	t.Setenv("LLM_MODEL", "test-model")

	return llm.NewProvider(llm.LoadConfigFromEnvForPrefix(""))
}

// newTestApp provides canonical test App initialization with all dependencies wired.
func newTestApp(t *testing.T) *App {
	t.Helper()
	initTestDB(t)

	provider := initTestProvider(t)
	uploadDir := t.TempDir()

	app := &App{
		ctx:               context.Background(),
		repo:              testRepo,
		fastLLMProvider:   provider,
		heavyLLMProvider:  provider,
		scheduler:         scheduler.New(testRepo, scheduler.Dependencies{}),
		notebookService:   notebook.NewService(uploadDir),
		notebookUploadDir: uploadDir,
		aiReady:           true,
		aiInitError:       "",
	}

	topicIDs, err := testRepo.GetAllTopicIDs()
	if err != nil {
		t.Fatalf("failed to list topic IDs: %v", err)
	}
	for _, topicID := range topicIDs {
		chunks, chunksErr := testRepo.GetChunksForTopic(topicID)
		if chunksErr != nil {
			t.Fatalf("failed to get chunks for topic %s: %v", topicID, chunksErr)
		}
		for _, chunk := range chunks {
			if app.retrievalEngine == nil {
				app.retrievalEngine = retrieval.NewEngine(testRepo, nil)
			}
			app.retrievalEngine.AddChunk(chunk)
		}
	}
	if app.retrievalEngine == nil {
		app.retrievalEngine = retrieval.NewEngine(testRepo, nil)
	}

	app.studyService = study.NewStudyService(study.Config{
		Repo:             testRepo,
		FastLLMProvider:  provider,
		HeavyLLMProvider: provider,
		RetrievalEngine:  app.retrievalEngine,
	})

	return app
}

func mustInsertActiveQuizTask(t *testing.T, notebookID, topicID, taskID string, passingScore int) {
	t.Helper()
	if err := testRepo.EnsureTopic(topicID, topicID+"-title"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.CreateNotebook(notebookID, notebookID+"-name", "/tmp/"+notebookID+".pdf", "pdf", topicID, "", 12, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	payloadBytes, err := json.Marshal(models.QuizTaskPayload{
		Questions: []models.QuizTaskQuestion{
			{
				ID:            "quiz-q1",
				Prompt:        "Question 1",
				Options:       []string{"A", "B", "C", "D"},
				CorrectAnswer: "A",
			},
			{
				ID:            "quiz-q2",
				Prompt:        "Question 2",
				Options:       []string{"A", "B", "C", "D"},
				CorrectAnswer: "B",
			},
		},
		PassingScore: passingScore,
	})
	if err != nil {
		t.Fatalf("marshal quiz payload failed: %v", err)
	}

	if err := testRepo.InsertStudyTask(models.StudyQueueTask{
		ID:          taskID,
		NotebookID:  notebookID,
		TopicID:     topicID,
		TaskType:    models.StudyTaskTypeQuiz,
		Status:      models.StudyTaskStatusActive,
		Priority:    0,
		PayloadJSON: string(payloadBytes),
		StartPage:   3,
		EndPage:     6,
	}); err != nil {
		t.Fatalf("InsertStudyTask quiz failed: %v", err)
	}
}

func mustInsertMockChunk(t *testing.T, notebookID, topicID, chunkID string, pageNum int) {
	t.Helper()
	if _, err := testRepo.ExecForTest(`
		INSERT OR IGNORE INTO chunks (id, topic_id, chunk_text, page_num)
		VALUES (?, ?, 'Mock chunk text for calibration test', ?)
	`, chunkID, topicID, pageNum); err != nil {
		t.Fatalf("failed to insert chunk: %v", err)
	}

	if _, err := testRepo.ExecForTest(`
		INSERT OR IGNORE INTO notebook_chunks (id, notebook_id, chunk_id, page_num)
		VALUES (?, ?, ?, ?)
	`, uuid.NewString(), notebookID, chunkID, pageNum); err != nil {
		t.Fatalf("failed to insert notebook_chunk link: %v", err)
	}
}

type mockLLMProvider struct {
	answer string
	err    error
}

func (m *mockLLMProvider) GenerateAnswer(prompt string) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	return m.answer, nil
}

func (m *mockLLMProvider) ModelName() string {
	return "mock-model"
}

func (m *mockLLMProvider) GetLimits() llm.ModelLimits {
	return llm.ModelLimits{MaxInputTokens: 30000, MaxOutputTokens: 3000}
}

func extractRequestedCount(prompt string, prefix string) int {
	idx := strings.Index(prompt, prefix)
	if idx < 0 {
		return 1
	}
	rest := prompt[idx+len(prefix):]
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return 1
	}
	count, err := strconv.Atoi(fields[0])
	if err != nil || count <= 0 {
		return 1
	}
	return count
}

func questionJSON(count int, sourceChunkID string) string {
	if strings.TrimSpace(sourceChunkID) == "" {
		sourceChunkID = "chunk-fallback"
	}
	items := make([]string, 0, count)
	correct := []string{"A", "B", "C", "D"}
	for i := 0; i < count; i++ {
		answer := correct[i%len(correct)]
		items = append(items, fmt.Sprintf(`{"source_chunk_id":"%s","prompt":"Question %d?","options":["A","B","C","D"],"correct_answer":"%s","explanation":"Explanation %d.","hint":"Hint %d.","source_heading":"Complete Section","source_snippet":"Snippet %d."}`, sourceChunkID, i+1, answer, i+1, i+1, i+1))
	}
	return `{"questions":[` + strings.Join(items, ",") + `]}`
}

func flashcardJSON(count int, sourceChunkID string) string {
	if strings.TrimSpace(sourceChunkID) == "" {
		sourceChunkID = "chunk-fallback"
	}
	items := make([]string, 0, count)
	for i := 0; i < count; i++ {
		items = append(items, fmt.Sprintf(`{"source_chunk_id":"%s","prompt":"Flashcard %d prompt?","answer":"Flashcard %d answer."}`, sourceChunkID, i+1, i+1))
	}
	return `{"cards":[` + strings.Join(items, ",") + `]}`
}

func extractFirstChunkID(prompt string) string {
	const marker = "chunk_id: "
	idx := strings.Index(prompt, marker)
	if idx < 0 {
		return ""
	}
	rest := prompt[idx+len(marker):]
	end := strings.Index(rest, " |")
	if end < 0 {
		end = strings.Index(rest, "\n")
	}
	if end < 0 {
		end = len(rest)
	}
	return strings.TrimSpace(rest[:end])
}

// ============================================================================
// QUEUE CONTRACT TESTS
// ============================================================================

func TestActivateTask_TransitionsPendingToActive(t *testing.T) {
	app := newTestApp(t)

	notebookID := "activate-test-nb"
	if err := testRepo.CreateNotebook(notebookID, "Activate Test Notebook", "/tmp/activate.txt", "txt", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	task := models.StudyQueueTask{
		ID:         "task-activate-1",
		NotebookID: notebookID,
		TaskType:   models.StudyTaskTypeReading,
		Status:     models.StudyTaskStatusPending,
		Priority:   1,
	}
	if err := testRepo.InsertStudyTask(task); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}

	resp := app.ActivateTask("task-activate-1")
	if _, hasErr := resp["error"]; hasErr {
		t.Fatalf("expected success, got error: %v", resp["error"])
	}

	_, err := testRepo.GetNextTask(notebookID)
	if err != db.ErrNoPendingTasks {
		t.Fatalf("expected no pending tasks after activation, got: %v", err)
	}
}

func TestActivateTask_RejectsNonPendingTask(t *testing.T) {
	app := newTestApp(t)

	notebookID := "activate-reject-nb"
	if err := testRepo.CreateNotebook(notebookID, "Activate Reject Notebook", "/tmp/activate-reject.txt", "txt", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	task := models.StudyQueueTask{
		ID:         "task-already-completed",
		NotebookID: notebookID,
		TaskType:   models.StudyTaskTypeQuiz,
		Status:     models.StudyTaskStatusCompleted,
		Priority:   1,
	}
	if err := testRepo.InsertStudyTask(task); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}

	resp := app.ActivateTask("task-already-completed")
	if code, ok := resp["code"].(int); !ok || code != 409 {
		t.Fatalf("expected code 409 for completed task, got: %#v", resp)
	}
}


// ============================================================================
// DETERMINISTIC ORDERING TESTS
// ============================================================================

func TestOrdering_TaskTypePriority(t *testing.T) {
	initTestDB(t)

	notebookID := "ordering-type-nb"
	if err := testRepo.CreateNotebook(notebookID, "Ordering Type Notebook", "/tmp/ordering-type.txt", "txt", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	tasks := []models.StudyQueueTask{
		{ID: "task-4", NotebookID: notebookID, TaskType: models.StudyTaskTypeReading, Status: models.StudyTaskStatusPending, Priority: 1},
		{ID: "task-3", NotebookID: notebookID, TaskType: models.StudyTaskTypeQuiz, Status: models.StudyTaskStatusPending, Priority: 1},
		{ID: "task-2", NotebookID: notebookID, TaskType: models.StudyTaskTypeReread, Status: models.StudyTaskStatusPending, Priority: 1},
		{ID: "task-1", NotebookID: notebookID, TaskType: models.StudyTaskTypeFlashcardReview, Status: models.StudyTaskStatusPending, Priority: 1},
	}

	for _, task := range tasks {
		if err := testRepo.InsertStudyTask(task); err != nil {
			t.Fatalf("InsertStudyTask failed: %v", err)
		}
	}

	nextTask, err := testRepo.GetNextTask(notebookID)
	if err != nil {
		t.Fatalf("GetNextTask failed: %v", err)
	}
	if nextTask.TaskType != models.StudyTaskTypeFlashcardReview {
		t.Fatalf("expected FLASHCARD_REVIEW first, got: %s", nextTask.TaskType)
	}

	if err := testRepo.ActivateTask("task-1"); err != nil {
		t.Fatalf("ActivateTask failed: %v", err)
	}
	if err := testRepo.CompleteTask("task-1", models.CompletionResult{Status: models.StudyTaskStatusCompleted}); err != nil {
		t.Fatalf("CompleteTask failed: %v", err)
	}

	nextTask, err = testRepo.GetNextTask(notebookID)
	if err != nil {
		t.Fatalf("GetNextTask failed: %v", err)
	}
	if nextTask.TaskType != models.StudyTaskTypeReread {
		t.Fatalf("expected REREAD second, got: %s", nextTask.TaskType)
	}
}

func TestOrdering_NotebookPriority(t *testing.T) {
	t.Skip("db.UpdateNotebookPriority method does not exist - notebook priority ordering is preserved in query but cannot be tested")
}

func TestOrdering_FIFOFallback(t *testing.T) {
	initTestDB(t)

	notebookID := "ordering-fifo-nb"
	if err := testRepo.CreateNotebook(notebookID, "FIFO Notebook", "/tmp/fifo.txt", "txt", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	task1 := models.StudyQueueTask{ID: "task-fifo-1", NotebookID: notebookID, TaskType: models.StudyTaskTypeReading, Status: models.StudyTaskStatusPending, Priority: 5}
	task2 := models.StudyQueueTask{ID: "task-fifo-2", NotebookID: notebookID, TaskType: models.StudyTaskTypeReading, Status: models.StudyTaskStatusPending, Priority: 5}
	task3 := models.StudyQueueTask{ID: "task-fifo-3", NotebookID: notebookID, TaskType: models.StudyTaskTypeReading, Status: models.StudyTaskStatusPending, Priority: 5}

	if err := testRepo.InsertStudyTask(task1); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}
	if err := testRepo.InsertStudyTask(task2); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}
	if err := testRepo.InsertStudyTask(task3); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}

	nextTask, err := testRepo.GetNextTask(notebookID)
	if err != nil {
		t.Fatalf("GetNextTask failed: %v", err)
	}
	if nextTask.ID != "task-fifo-1" {
		t.Fatalf("expected task-fifo-1 first (FIFO), got: %s", nextTask.ID)
	}
}

func TestOrdering_AntiStarvation(t *testing.T) {
	initTestDB(t)

	notebookID := "anti-starvation-nb"
	if err := testRepo.CreateNotebook(notebookID, "Anti Starvation Notebook", "/tmp/anti-starvation.txt", "txt", "", "", 1, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}

	tasks := []models.StudyQueueTask{
		{ID: "task-a", NotebookID: notebookID, TaskType: models.StudyTaskTypeReading, Status: models.StudyTaskStatusPending, Priority: 10},
		{ID: "task-b", NotebookID: notebookID, TaskType: models.StudyTaskTypeFlashcardReview, Status: models.StudyTaskStatusPending, Priority: 10},
		{ID: "task-c", NotebookID: notebookID, TaskType: models.StudyTaskTypeReading, Status: models.StudyTaskStatusPending, Priority: 1},
	}

	for _, task := range tasks {
		if err := testRepo.InsertStudyTask(task); err != nil {
			t.Fatalf("InsertStudyTask failed: %v", err)
		}
	}

	var firstTaskID string
	for i := 0; i < 3; i++ {
		nextTask, err := testRepo.GetNextTask(notebookID)
		if err != nil {
			t.Fatalf("GetNextTask failed on iteration %d: %v", i, err)
		}
		if i == 0 {
			firstTaskID = nextTask.ID
		} else if nextTask.ID != firstTaskID {
			t.Fatalf("deterministic ordering violated: iteration 0 returned %s, iteration %d returned %s", firstTaskID, i, nextTask.ID)
		}
	}

	if firstTaskID != "task-b" {
		t.Fatalf("expected task-b to win due to task type precedence, got: %s", firstTaskID)
	}
}

// ============================================================================
// CLOUD SYNC TESTS
// ============================================================================

func TestTriggerCloudSyncRetriesAndFailSafe(t *testing.T) {
	_ = newTestApp(t)

	if err := testRepo.CreateNotebook("os-notebook-sync", "OS Notebook", "/tmp/os-notebook.pdf", "pdf", "", "", 12, ""); err != nil {
		t.Fatalf("failed to create notebook: %v", err)
	}

	var attempts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"new_notebooks": []interface{}{},
		})
	}))
	defer server.Close()

	if _, err := testRepo.ExecForTest(`
		UPDATE user_settings
		SET cloud_sync_url = ?, cloud_api_token = 'token', classroom_code = 'TESTCLASS'
		WHERE id = 1
	`, server.URL); err != nil {
		t.Fatalf("failed to update user settings: %v", err)
	}

	err := study.TriggerCloudSync(testRepo)
	if err != nil {
		t.Fatalf("expected cloud sync to succeed, got error: %v", err)
	}
	if attempts != 3 {
		t.Fatalf("expected exactly 3 attempts, got %d", attempts)
	}

	syncCount, err := testRepo.CountTasksByTopicTypeAndStatus("", "FLASHCARD_GENERATE", "PENDING")
	if err != nil {
		t.Fatalf("failed to query sync task: %v", err)
	}
	if syncCount != 0 {
		t.Fatalf("expected no PENDING FLASHCARD_GENERATE task, got %d", syncCount)
	}

	serverFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer serverFail.Close()

	if _, err := testRepo.ExecForTest(`
		UPDATE user_settings
		SET cloud_sync_url = ?
		WHERE id = 1
	`, serverFail.URL); err != nil {
		t.Fatalf("failed to update user settings: %v", err)
	}

	err = study.TriggerCloudSync(testRepo)
	if err == nil {
		t.Fatalf("expected sync to fail, but it succeeded")
	}

	syncCount, err = testRepo.CountTasksByTopicTypeAndStatus("", "FLASHCARD_GENERATE", "PENDING")
	if err != nil {
		t.Fatalf("failed to query sync task: %v", err)
	}
	// ponytail: cloud sync does not inject flashcard generate tasks into study queue
	if syncCount != 0 {
		t.Fatalf("expected 0 PENDING FLASHCARD_GENERATE task, got %d", syncCount)
	}

	serverSuccess := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"new_notebooks": []interface{}{},
		})
	}))
	defer serverSuccess.Close()

	if _, err := testRepo.ExecForTest(`
		UPDATE user_settings
		SET cloud_sync_url = ?
		WHERE id = 1
	`, serverSuccess.URL); err != nil {
		t.Fatalf("failed to update user settings: %v", err)
	}

	err = study.TriggerCloudSync(testRepo)
	if err != nil {
		t.Fatalf("expected sync to succeed, got %v", err)
	}
}

// TestSyncDoesNotMutateStudyQueue enforces that cloud sync failures or successes
// never inject or manipulate tasks in the study_queue table.
func TestSyncDoesNotMutateStudyQueue(t *testing.T) {
	initTestDB(t)

	// Count initial tasks in study_queue
	var initialCount int
	if err := testRepo.QueryRowForTest("SELECT COUNT(*) FROM study_queue").Scan(&initialCount); err != nil {
		t.Fatalf("failed to count study queue tasks: %v", err)
	}

	// 1. Trigger sync failure with broken server
	serverFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer serverFail.Close()

	if _, err := testRepo.ExecForTest(`UPDATE user_settings SET cloud_sync_url = ?, classroom_code = 'TESTCLASS' WHERE id = 1`, serverFail.URL); err != nil {
		t.Fatalf("failed to update user settings: %v", err)
	}

	// Sync fails after retries
	_ = study.TriggerCloudSync(testRepo)

	// Verify study_queue was NOT mutated
	var afterFailCount int
	if err := testRepo.QueryRowForTest("SELECT COUNT(*) FROM study_queue").Scan(&afterFailCount); err != nil {
		t.Fatalf("failed to count study queue tasks after failure: %v", err)
	}
	if afterFailCount != initialCount {
		t.Fatalf("architectural invariant violated: sync failure mutated study_queue (expected %d, got %d)", initialCount, afterFailCount)
	}

	// 2. Trigger sync success
	serverSuccess := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"new_notebooks": []interface{}{}})
	}))
	defer serverSuccess.Close()

	if _, err := testRepo.ExecForTest(`UPDATE user_settings SET cloud_sync_url = ? WHERE id = 1`, serverSuccess.URL); err != nil {
		t.Fatalf("failed to update user settings: %v", err)
	}

	if err := study.TriggerCloudSync(testRepo); err != nil {
		t.Fatalf("sync success expected, got: %v", err)
	}

	// Verify study_queue count remains untouched
	var afterSuccessCount int
	if err := testRepo.QueryRowForTest("SELECT COUNT(*) FROM study_queue").Scan(&afterSuccessCount); err != nil {
		t.Fatalf("failed to count study queue tasks after success: %v", err)
	}
	if afterSuccessCount != initialCount {
		t.Fatalf("architectural invariant violated: sync success mutated study_queue (expected %d, got %d)", initialCount, afterSuccessCount)
	}
}

// TestTriggerCloudSyncSkipsLocalProfileWhenGlobalURLSet verifies that a global
// cloud_sync_url left in user_settings does not trigger classroom sync when the
// active profile has no classroom_code.
func TestTriggerCloudSyncSkipsLocalProfileWhenGlobalURLSet(t *testing.T) {
	initTestDB(t)

	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	if _, err := testRepo.ExecForTest(`
		UPDATE user_settings
		SET cloud_sync_url = ?, classroom_code = ''
		WHERE id = 1
	`, server.URL); err != nil {
		t.Fatalf("failed to update user settings: %v", err)
	}

	if err := study.TriggerCloudSync(testRepo); err != nil {
		t.Fatalf("expected nil error for local profile without classroom code, got %v", err)
	}
	if called {
		t.Fatalf("expected classroom sync to be skipped when active profile has empty classroom_code")
	}
}

// ============================================================================
// HELPER FUNCTION UNIT TESTS
// ============================================================================

func TestCalculateDailyStudyMinutes(t *testing.T) {
	tests := []struct {
		name     string
		start    string
		end      string
		expected int
	}{
		{"normal range", "9:00", "11:30", 150},
		{"same hour", "10:00", "10:30", 30},
		{"midnight wrap", "22:00", "2:00", 240},
		{"full day", "0:00", "23:59", 1439},
		{"invalid start", "bad", "10:00", 60},
		{"invalid end", "9:00", "bad", 60},
		{"both invalid", "x", "y", 60},
		{"zero diff", "10:00", "10:00", 60},
		{"single minute", "9:00", "9:01", 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := calculateDailyStudyMinutes(tt.start, tt.end)
			if got != tt.expected {
				t.Errorf("calculateDailyStudyMinutes(%q, %q) = %d, want %d", tt.start, tt.end, got, tt.expected)
			}
		})
	}
}

func TestCalculateFlashcardBudgets(t *testing.T) {
	tests := []struct {
		name                string
		dueCards            int
		maxFlashcards       int
		wantMaterialized    int
		wantDeferred        int
		wantSafeReviewBudget int
	}{
		{"under max", 5, 20, 5, 0, 3},
		{"at max", 10, 10, 10, 0, 5},
		{"over max", 30, 20, 20, 10, 10},
		{"zero cards", 0, 10, 0, 0, 0},
		{"zero max", 5, 0, 0, 5, 0},
		{"both zero", 0, 0, 0, 0, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mat, deferred, budget := calculateFlashcardBudgets(tt.dueCards, tt.maxFlashcards)
			if mat != tt.wantMaterialized || deferred != tt.wantDeferred || budget != tt.wantSafeReviewBudget {
				t.Errorf("calculateFlashcardBudgets(%d, %d) = (%d, %d, %d), want (%d, %d, %d)",
					tt.dueCards, tt.maxFlashcards, mat, deferred, budget,
					tt.wantMaterialized, tt.wantDeferred, tt.wantSafeReviewBudget)
			}
		})
	}
}

func TestAggregateQueueTasks(t *testing.T) {
	t.Run("empty inputs", func(t *testing.T) {
		tasks, topics, minutes, actions := aggregateQueueTasks(nil, nil, nil)
		if len(tasks) != 0 {
			t.Errorf("expected 0 tasks, got %d", len(tasks))
		}
		if len(topics) != 0 {
			t.Errorf("expected 0 topics, got %d", len(topics))
		}
		if minutes != 0 {
			t.Errorf("expected 0 minutes, got %d", minutes)
		}
		if len(actions) != 0 {
			t.Errorf("expected 0 actions, got %d", len(actions))
		}
	})

	t.Run("active and pending combined", func(t *testing.T) {
		active := []models.StudyQueueTask{
			{ID: "a1", TaskType: models.StudyTaskTypeReading, Status: models.StudyTaskStatusActive, Title: "Topic A", StartPage: 1, EndPage: 5},
		}
		pending := []models.StudyQueueTask{
			{ID: "p1", TaskType: models.StudyTaskTypeQuiz, Status: models.StudyTaskStatusPending, Title: "Topic B", StartPage: 1, EndPage: 3},
		}
		tasks, topics, minutes, actions := aggregateQueueTasks(nil, active, pending)

		if len(tasks) != 2 {
			t.Fatalf("expected 2 tasks, got %d", len(tasks))
		}
		if len(topics) != 2 {
			t.Errorf("expected 2 active topics, got %d", len(topics))
		}
		if minutes == 0 {
			t.Errorf("expected non-zero learning minutes")
		}
		if actions["reading"] != 1 || actions["quiz"] != 1 {
			t.Errorf("expected reading=1, quiz=1, got %v", actions)
		}
	})

	t.Run("empty title defaults to Task", func(t *testing.T) {
		active := []models.StudyQueueTask{
			{ID: "a1", TaskType: models.StudyTaskTypeReading, Status: models.StudyTaskStatusActive, Title: "", StartPage: 1, EndPage: 5},
		}
		tasks, _, _, _ := aggregateQueueTasks(nil, active, nil)
		if tasks[0].Title != "Read: Task" {
			t.Errorf("expected 'Read: Task', got %q", tasks[0].Title)
		}
	})
}

func TestLoginStudent_AutomaticProfileCreation(t *testing.T) {
	initCleanTestDB(t)

	// Mock Supabase login server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"session_token":  "mock-session-token-123",
			"role":           "student",
			"classroom_code": "BCD601",
			"username":       "testing_user",
		})
	}))
	defer ts.Close()

	app := &App{
		ctx:  context.Background(),
		repo: testRepo,
	}

	// Set CloudSyncURL to point to mock server
	settings, err := testRepo.GetUserSettings()
	if err != nil {
		t.Fatalf("GetUserSettings failed: %v", err)
	}
	settings.CloudSyncURL = ts.URL + "/rest/v1/rpc/handle_cloud_sync"
	if err := testRepo.UpdateUserSettings(*settings); err != nil {
		t.Fatalf("UpdateUserSettings failed: %v", err)
	}

	// 1. First login to BCD601 -> Should automatically create a new study profile named BCD601
	res := app.LoginStudent("testing_user", "password123")
	if res["error"] != nil {
		t.Fatalf("LoginStudent failed: %v", res["error"])
	}

	profiles, err := testRepo.GetProfiles()
	if err != nil {
		t.Fatalf("GetProfiles failed: %v", err)
	}
	if len(profiles) != 1 {
		t.Fatalf("expected 1 profile automatically created, got %d", len(profiles))
	}
	p1 := profiles[0]
	if p1.ClassroomCode != "BCD601" {
		t.Errorf("expected classroom code BCD601, got %q", p1.ClassroomCode)
	}
	if p1.Name != "BCD601" {
		t.Errorf("expected profile name BCD601, got %q", p1.Name)
	}

	updatedSettings, err := testRepo.GetUserSettings()
	if err != nil {
		t.Fatalf("GetUserSettings after login failed: %v", err)
	}
	if updatedSettings.ActiveProfileID != p1.ID {
		t.Errorf("expected active_profile_id %s, got %s", p1.ID, updatedSettings.ActiveProfileID)
	}

	// 2. Login again to the SAME classroom BCD601 -> Should reuse the existing BCD601 profile
	res2 := app.LoginStudent("testing_user", "password123")
	if res2["error"] != nil {
		t.Fatalf("LoginStudent 2 failed: %v", res2["error"])
	}

	profilesAfter, err := testRepo.GetProfiles()
	if err != nil {
		t.Fatalf("GetProfiles after second login failed: %v", err)
	}
	if len(profilesAfter) != 1 {
		t.Fatalf("expected still 1 profile, got %d", len(profilesAfter))
	}
}

func TestGetStreakState_CompletedToday(t *testing.T) {
	app := newTestApp(t)

	// Initially 0 completed today
	initialState := app.getStreakState(0)
	if initialState["error"] != nil {
		t.Fatalf("getStreakState failed: %v", initialState["error"])
	}
	if count, ok := initialState["completed_today"].(int); !ok || count != 0 {
		t.Fatalf("expected 0 completed_today initially, got %v", initialState["completed_today"])
	}

	// Insert and complete a task
	taskID := "streak-test-task-1"
	task := models.StudyQueueTask{
		ID:         taskID,
		NotebookID: "os-notebook",
		TaskType:   models.StudyTaskTypeReading,
		Status:     models.StudyTaskStatusPending,
		Priority:   1,
	}
	if err := testRepo.InsertStudyTask(task); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}
	if err := testRepo.ActivateTask(taskID); err != nil {
		t.Fatalf("ActivateTask failed: %v", err)
	}
	if err := testRepo.CompleteTask(taskID, models.CompletionResult{Status: models.StudyTaskStatusCompleted}); err != nil {
		t.Fatalf("CompleteTask failed: %v", err)
	}

	state := app.getStreakState(0)
	if state["error"] != nil {
		t.Fatalf("getStreakState failed: %v", state["error"])
	}
	if count, ok := state["completed_today"].(int); !ok || count != 1 {
		t.Fatalf("expected 1 completed_today, got %v", state["completed_today"])
	}
	if todayCompleted, ok := state["today_completed"].(bool); !ok || !todayCompleted {
		t.Fatalf("expected today_completed to be true, got %v", state["today_completed"])
	}

	// Insert and complete another task (QUIZ) - should also increment completed_today count
	taskID2 := "streak-test-task-2"
	task2 := models.StudyQueueTask{
		ID:         taskID2,
		NotebookID: "os-notebook",
		TaskType:   models.StudyTaskTypeQuiz,
		Status:     models.StudyTaskStatusPending,
		Priority:   1,
	}
	if err := testRepo.InsertStudyTask(task2); err != nil {
		t.Fatalf("InsertStudyTask 2 failed: %v", err)
	}
	if err := testRepo.ActivateTask(taskID2); err != nil {
		t.Fatalf("ActivateTask 2 failed: %v", err)
	}
	if err := testRepo.CompleteTask(taskID2, models.CompletionResult{Status: models.StudyTaskStatusCompleted}); err != nil {
		t.Fatalf("CompleteTask 2 failed: %v", err)
	}

	state2 := app.getStreakState(0)
	if state2["error"] != nil {
		t.Fatalf("getStreakState failed: %v", state2["error"])
	}
	// Total study tasks completed today should be 2
	if count, ok := state2["completed_today"].(int); !ok || count != 2 {
		t.Fatalf("expected 2 completed_today, got %v", state2["completed_today"])
	}
}

func TestGetStreakState_StreakFreezeAutoConsume(t *testing.T) {
	app := newTestApp(t)

	// Ensure gamification profile has at least 1 freeze
	prof, err := testRepo.GetGamificationProfile()
	if err != nil {
		t.Fatalf("GetGamificationProfile failed: %v", err)
	}
	if prof.StreakFreezesOwned == 0 {
		_, _, err = testRepo.AddXPAndCoins(100, 200)
		if err != nil {
			t.Fatalf("AddXPAndCoins failed: %v", err)
		}
		_, err = testRepo.BuyStreakFreeze(150, 0)
		if err != nil {
			t.Fatalf("BuyStreakFreeze failed: %v", err)
		}
	}

	state := app.getStreakState(0)
	if state["error"] != nil {
		t.Fatalf("getStreakState failed: %v", state["error"])
	}
}

func TestApp_TestLLMConnection(t *testing.T) {
	t.Setenv("FAST_LLM_BASE_URL", "http://env-override-url.invalid")
	t.Setenv("FAST_LLM_MODEL", "env-model")
	t.Setenv("FAST_LLM_API_KEY", "env-key")

	var receivedModel, receivedAuth string
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if m, ok := body["model"].(string); ok {
			receivedModel = m
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]string{"content": "Hello!"}},
			},
		})
	}))
	t.Cleanup(mockLLM.Close)

	app := newTestApp(t)
	res := app.TestLLMConnection("fast", "custom", mockLLM.URL, "test-model", "test-key")
	if res["ok"] != true {
		t.Fatalf("expected ok: true, got %v", res)
	}
	if receivedAuth != "Bearer test-key" {
		t.Fatalf("expected Authorization header Bearer test-key, got %q", receivedAuth)
	}
	if receivedModel != "test-model" {
		t.Fatalf("expected model test-model, got %q", receivedModel)
	}
}

func TestApp_GetUserSettings_IncludesAllConfiguredFields(t *testing.T) {
	app := newTestApp(t)

	// Update settings with specific non-default values
	updateRes := app.UpdateUserSettings(models.UserSettings{
		MaxFlashcardsPerSession: 45,
		StudyStartTime:          "09:00",
		StudyEndTime:            "10:30",
		StudySlotsJSON:          `[{"name":"Morning","start":"09:00","end":"10:30"}]`,
		RemindersEnabled:        true,
		ShowRewardNotifications: false,
		DefaultRemedialStrategy: "CLASSIC",
		TargetSessionWords:      4000,
		MinSessionWords:         2500,
		MaxActiveNotebooks:      6,
		QuizQuestionCount:       6,
		QuizPassingScore:        80,
		TutorStyle:              "direct",
		QuizSynthesisMode:       "examiner_only",
	})
	if updateRes["error"] != nil {
		t.Fatalf("UpdateUserSettings failed: %v", updateRes["error"])
	}

	// Fetch via RPC handler GetUserSettings
	fetched := app.GetUserSettings()
	if fetched["error"] != nil {
		t.Fatalf("GetUserSettings failed: %v", fetched["error"])
	}

	if fetched["quiz_question_count"] != 6 {
		t.Errorf("expected quiz_question_count 6, got %v", fetched["quiz_question_count"])
	}
	if fetched["quiz_passing_score"] != 80 {
		t.Errorf("expected quiz_passing_score 80, got %v", fetched["quiz_passing_score"])
	}
	if fetched["tutor_style"] != "direct" {
		t.Errorf("expected tutor_style direct, got %v", fetched["tutor_style"])
	}
	if fetched["show_reward_notifications"] != false {
		t.Errorf("expected show_reward_notifications false, got %v", fetched["show_reward_notifications"])
	}
	if fetched["study_slots_json"] != `[{"name":"Morning","start":"09:00","end":"10:30"}]` {
		t.Errorf("expected study_slots_json populated, got %v", fetched["study_slots_json"])
	}
	if fetched["target_session_words"] != 4000 {
		t.Errorf("expected target_session_words 4000, got %v", fetched["target_session_words"])
	}
	if fetched["min_session_words"] != 2500 {
		t.Errorf("expected min_session_words 2500, got %v", fetched["min_session_words"])
	}
	if fetched["quiz_synthesis_mode"] != "examiner_only" {
		t.Errorf("expected quiz_synthesis_mode examiner_only, got %v", fetched["quiz_synthesis_mode"])
	}

	// Verify legacy mode normalization
	if got := db.NormalizeQuizSynthesisMode("viva"); got != "quiz_only" {
		t.Errorf("expected legacy viva to normalize to quiz_only, got %q", got)
	}
	if got := db.NormalizeQuizSynthesisMode("feynman_only"); got != "examiner_only" {
		t.Errorf("expected legacy feynman_only to normalize to examiner_only, got %q", got)
	}
}

func TestApp_LLMPromptLogging_RPCs(t *testing.T) {
	app := newTestApp(t)

	// Enable via RPC
	enabled := app.SetLLMPromptLogging(true)
	if !enabled {
		t.Fatalf("expected SetLLMPromptLogging(true) to return true")
	}

	// Verify GetLLMPromptLogging
	if !app.GetLLMPromptLogging() {
		t.Fatalf("expected GetLLMPromptLogging to return true")
	}

	// Verify persistence in SQLite
	persisted, err := testRepo.GetLLMPromptLogging()
	if err != nil || !persisted {
		t.Fatalf("expected SQLite to have llm_prompt_logging=true, got %v (err: %v)", persisted, err)
	}

	// Disable via RPC
	enabled = app.SetLLMPromptLogging(false)
	if enabled {
		t.Fatalf("expected SetLLMPromptLogging(false) to return false")
	}

	if app.GetLLMPromptLogging() {
		t.Fatalf("expected GetLLMPromptLogging to return false")
	}

	persisted, err = testRepo.GetLLMPromptLogging()
	if err != nil || persisted {
		t.Fatalf("expected SQLite to have llm_prompt_logging=false, got %v (err: %v)", persisted, err)
	}
}

func TestCompleteReading_SplitPage(t *testing.T) {
	app := newTestApp(t)

	notebookID := "split-test-nb"
	topicID := "split-test-topic"
	taskID := "task-split-reading-1"

	if err := testRepo.EnsureTopic(topicID, "Split Topic"); err != nil {
		t.Fatalf("EnsureTopic failed: %v", err)
	}
	if err := testRepo.UpdateTopicPageBounds(topicID, 1, 10); err != nil {
		t.Fatalf("UpdateTopicPageBounds failed: %v", err)
	}
	if err := testRepo.CreateNotebook(notebookID, "Split Notebook", "/tmp/split.pdf", "pdf", topicID, "", 20, ""); err != nil {
		t.Fatalf("CreateNotebook failed: %v", err)
	}
	_ = testRepo.LinkNotebookTopics(notebookID, []string{topicID})

	mustInsertMockChunk(t, notebookID, topicID, "chunk-p1", 1)
	mustInsertMockChunk(t, notebookID, topicID, "chunk-p2", 2)
	mustInsertMockChunk(t, notebookID, topicID, "chunk-p3", 3)
	mustInsertMockChunk(t, notebookID, topicID, "chunk-p4", 4)
	mustInsertMockChunk(t, notebookID, topicID, "chunk-p5", 5)

	task := models.StudyQueueTask{
		ID:         taskID,
		NotebookID: notebookID,
		TopicID:    topicID,
		TaskType:   models.StudyTaskTypeReading,
		Status:     models.StudyTaskStatusActive,
		Priority:   1,
		StartPage:  1,
		EndPage:    5,
	}
	if err := testRepo.InsertStudyTask(task); err != nil {
		t.Fatalf("InsertStudyTask failed: %v", err)
	}

	// Complete at page 3 (split session)
	res := app.CompleteReading(taskID, 3)
	if res["error"] != nil {
		t.Fatalf("CompleteReading split failed: %v", res["error"])
	}
	if res["ok"] != true {
		t.Fatalf("expected ok: true, got %v", res)
	}

	// Verify task completed with end_page = 3
	completedTask, err := testRepo.GetTaskByID(taskID)
	if err != nil {
		t.Fatalf("GetTaskByID failed: %v", err)
	}
	if completedTask.Status != models.StudyTaskStatusCompleted {
		t.Fatalf("expected status COMPLETED, got %s", completedTask.Status)
	}
	if completedTask.EndPage != 3 {
		t.Fatalf("expected endPage 3, got %d", completedTask.EndPage)
	}
	nextTask, ok := res["next_reading_task"].(map[string]interface{})
	if !ok || nextTask["id"] == "" {
		t.Fatalf("expected next_reading_task to be populated, got %v", res["next_reading_task"])
	}
}

func TestSetActiveProfileID_PreservesProfileSettings(t *testing.T) {
	app := newTestApp(t)

	// Create profile 1 with distinct theme and tutor style
	res1 := app.CreateProfile("Profile 1", "2026-12-31")
	if res1["error"] != nil {
		t.Fatalf("CreateProfile 1 failed: %v", res1["error"])
	}
	p1 := res1["profile"].(models.StudyProfile)

	// Create profile 2 with different theme and tutor style
	res2 := app.CreateProfile("Profile 2", "2026-12-31")
	if res2["error"] != nil {
		t.Fatalf("CreateProfile 2 failed: %v", res2["error"])
	}
	p2 := res2["profile"].(models.StudyProfile)

	// Set distinct settings on Profile 1
	app.SetActiveProfileID(p1.ID)
	s1 := models.UserSettings{
		ActiveProfileID:    p1.ID,
		Theme:              "dark-obsidian",
		TutorStyle:         "direct",
		TargetSessionWords: 4000,
	}
	if err := testRepo.UpdateUserSettings(s1); err != nil {
		t.Fatalf("UpdateUserSettings for p1 failed: %v", err)
	}

	// Set distinct settings on Profile 2
	app.SetActiveProfileID(p2.ID)
	s2 := models.UserSettings{
		ActiveProfileID:    p2.ID,
		Theme:              "light-warm",
		TutorStyle:         "socratic",
		TargetSessionWords: 2000,
	}
	if err := testRepo.UpdateUserSettings(s2); err != nil {
		t.Fatalf("UpdateUserSettings for p2 failed: %v", err)
	}

	// Switch back to Profile 1 via SetActiveProfileID
	setRes := app.SetActiveProfileID(p1.ID)
	if setRes["ok"] != true {
		t.Fatalf("SetActiveProfileID failed: %v", setRes["error"])
	}

	// Verify effective user settings loaded for Profile 1 without being clobbered by Profile 2
	loaded := app.GetUserSettings()
	if loaded["error"] != nil {
		t.Fatalf("GetUserSettings failed: %v", loaded["error"])
	}
	if loaded["theme"] != "dark-obsidian" {
		t.Errorf("expected Profile 1 theme 'dark-obsidian', got %v", loaded["theme"])
	}
	if loaded["tutor_style"] != "direct" {
		t.Errorf("expected Profile 1 tutor_style 'direct', got %v", loaded["tutor_style"])
	}
	if loaded["target_session_words"] != 4000 {
		t.Errorf("expected Profile 1 target_session_words 4000, got %v", loaded["target_session_words"])
	}
}




