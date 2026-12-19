package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"ai-tutor/internal/db"
	"ai-tutor/internal/models"
	"ai-tutor/internal/retrieval"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type serverDeps struct {
	repo         *db.Repository
	engine       *retrieval.Engine // nil when RAG is disabled or unavailable
	ragAvailable bool
	nowFunc      func() time.Time
}

func (d *serverDeps) now() time.Time {
	if d.nowFunc != nil {
		return d.nowFunc()
	}
	return time.Now()
}

func registerTools(s *mcp.Server, deps *serverDeps) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_study_status",
		Description: "Get a compact snapshot of current study state: streak, XP/level, due flashcards, next queue task, active/pending counts, 7-day reading pace, active book count vs. limit, and non-sensitive study schedule/goals.",
	}, deps.handleGetStudyStatus)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_books",
		Description: "List notebooks/books in Studyloop with their study status, indexing status, priority, page/chunk/flashcard counts, and upload timestamp.",
	}, deps.handleListBooks)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_study_logs",
		Description: "Get recent reading task history (with detected page-range anomalies) and recent quiz attempt scores.",
	}, deps.handleGetStudyLogs)

	// Only expose RAG search when RAG is enabled and actually ready.
	if deps.ragAvailable && deps.engine != nil {
		mcp.AddTool(s, &mcp.Tool{
			Name:        "search_knowledge",
			Description: "Semantic RAG search over indexed book/notebook chunks. Returns matching excerpts with topic and page metadata.",
		}, deps.handleSearchKnowledge)
	}
}

// --- get_study_status ---

type StudyStatusInput struct {
	ProfileID string `json:"profile_id,omitempty" jsonschema:"Optional profile ID. Defaults to the active profile in user_settings."`
}

type NextTaskSummary struct {
	ID         string `json:"id"`
	NotebookID string `json:"notebook_id"`
	TopicID    string `json:"topic_id,omitempty"`
	TaskType   string `json:"task_type"`
	Status     string `json:"status"`
	Priority   int    `json:"priority"`
	Title      string `json:"title,omitempty"`
	StartPage  int    `json:"start_page,omitempty"`
	EndPage    int    `json:"end_page,omitempty"`
}

type ScheduleGoalsSummary struct {
	StudyStartTime          string `json:"study_start_time"`
	StudyEndTime            string `json:"study_end_time"`
	StudySlotsJSON          string `json:"study_slots_json"`
	TargetSessionWords      int    `json:"target_session_words"`
	MaxFlashcardsPerSession int    `json:"max_flashcards_per_session"`
	MaxActiveNotebooks      int    `json:"max_active_notebooks"`
	RAGEnabled              bool   `json:"rag_enabled"`
	RAGSearchAvailable      bool   `json:"rag_search_available"`
}

type StudyStatusOutput struct {
	ActiveProfileID           string               `json:"active_profile_id,omitempty"`
	CurrentStreakDays         int                  `json:"current_streak_days"`
	CompletedToday            bool                 `json:"completed_today"`
	StreakFreezesOwned        int                  `json:"streak_freezes_owned"`
	TotalXP                   int                  `json:"total_xp"`
	Level                     int                  `json:"level"`
	CurrentTitle              string               `json:"current_title"`
	DueFlashcards             int                  `json:"due_flashcards"`
	PendingTasks              int                  `json:"pending_tasks"`
	ActiveTasks               int                  `json:"active_tasks"`
	NextTask                  *NextTaskSummary     `json:"next_task,omitempty"`
	ReadingSessionsPast7Days  int                  `json:"reading_sessions_past_7_days"`
	ReadingWordsPast7Days     int                  `json:"reading_words_past_7_days"`
	ActiveNotebooks           int                  `json:"active_notebooks"`
	ScheduleAndGoals          ScheduleGoalsSummary `json:"schedule_and_goals"`
}

func (d *serverDeps) handleGetStudyStatus(_ context.Context, _ *mcp.CallToolRequest, input StudyStatusInput) (*mcp.CallToolResult, StudyStatusOutput, error) {
	now := d.now()
	out := StudyStatusOutput{}

	settings, err := d.repo.GetUserSettings()
	if err != nil {
		return nil, out, fmt.Errorf("failed to load user settings: %w", err)
	}

	profileID := strings.TrimSpace(input.ProfileID)
	if profileID == "" {
		profileID = strings.TrimSpace(settings.ActiveProfileID)
	}
	out.ActiveProfileID = profileID

	out.ScheduleAndGoals = ScheduleGoalsSummary{
		StudyStartTime:          settings.StudyStartTime,
		StudyEndTime:            settings.StudyEndTime,
		StudySlotsJSON:          settings.StudySlotsJSON,
		TargetSessionWords:      settings.TargetSessionWords,
		MaxFlashcardsPerSession: settings.MaxFlashcardsPerSession,
		MaxActiveNotebooks:      settings.MaxActiveNotebooks,
		RAGEnabled:              settings.RAGEnabled,
		RAGSearchAvailable:      d.ragAvailable && d.engine != nil,
	}

	prof, err := d.repo.GetGamificationProfile()
	if err != nil {
		return nil, out, fmt.Errorf("failed to load gamification profile: %w", err)
	}
	title, _, _, _, level := db.ComputeTitleInfo(prof.TotalXP)
	out.TotalXP = prof.TotalXP
	out.Level = level
	out.CurrentTitle = title
	out.StreakFreezesOwned = prof.StreakFreezesOwned

	completedTimes, err := d.repo.GetCompletedTaskTimes()
	if err != nil {
		return nil, out, fmt.Errorf("failed to load completed task times: %w", err)
	}
	frozenDates, err := d.repo.GetStreakFreezeUsageDates()
	if err != nil {
		return nil, out, fmt.Errorf("failed to load streak freeze dates: %w", err)
	}
	out.CurrentStreakDays, out.CompletedToday = computeCurrentStreak(completedTimes, frozenDates, now)

	dueCards, err := d.repo.QueryDueReviewCards(now.Unix())
	if err != nil {
		return nil, out, fmt.Errorf("failed to query due flashcards: %w", err)
	}
	out.DueFlashcards = dueCards

	pendingTasks, err := d.repo.GetAllPendingTasks()
	if err != nil {
		return nil, out, fmt.Errorf("failed to load pending tasks: %w", err)
	}
	out.PendingTasks = len(pendingTasks)

	activeTasks, err := d.repo.GetAllActiveTasks()
	if err != nil {
		return nil, out, fmt.Errorf("failed to load active tasks: %w", err)
	}
	out.ActiveTasks = len(activeTasks)

	nextTask, err := d.repo.GetNextTask("")
	if err != nil && !errors.Is(err, db.ErrNoPendingTasks) && !errors.Is(err, db.ErrTaskNotFound) {
		return nil, out, fmt.Errorf("failed to get next task: %w", err)
	}
	if err == nil && nextTask.ID != "" {
		out.NextTask = &NextTaskSummary{
			ID:         nextTask.ID,
			NotebookID: nextTask.NotebookID,
			TopicID:    nextTask.TopicID,
			TaskType:   string(nextTask.TaskType),
			Status:     string(nextTask.Status),
			Priority:   nextTask.Priority,
			Title:      nextTask.Title,
			StartPage:  nextTask.StartPage,
			EndPage:    nextTask.EndPage,
		}
	}

	words, sessions, err := d.repo.GetProfileCompletedReadingStatsPastNDays(profileID, 7)
	if err != nil {
		return nil, out, fmt.Errorf("failed to load 7-day reading stats: %w", err)
	}
	out.ReadingSessionsPast7Days = sessions
	out.ReadingWordsPast7Days = words

	activeCount, err := d.repo.CountActiveNotebooksForActiveProfile(profileID)
	if err != nil {
		return nil, out, fmt.Errorf("failed to count active notebooks: %w", err)
	}
	out.ActiveNotebooks = activeCount

	return nil, out, nil
}

// --- list_books ---

type ListBooksInput struct {
	Status    string `json:"status,omitempty" jsonschema:"Optional filter matching notebook study_status or status (case-insensitive)."`
	ProfileID string `json:"profile_id,omitempty" jsonschema:"Optional profile ID to filter notebooks."`
}

type BookSummary struct {
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	FileType       string  `json:"file_type"`
	Status         string  `json:"status"`
	StudyStatus    string  `json:"study_status,omitempty"`
	IndexingStatus string  `json:"indexing_status"`
	Priority       int     `json:"priority"`
	PageCount      int     `json:"page_count,omitempty"`
	ChunkCount     int     `json:"chunk_count"`
	FlashcardCount int     `json:"flashcard_count"`
	UploadedAt     string  `json:"uploaded_at"`
	ExamDeadline   *string `json:"exam_deadline,omitempty"`
	ProfileID      string  `json:"profile_id,omitempty"`
}

type ListBooksOutput struct {
	Count int           `json:"count"`
	Books []BookSummary `json:"books"`
}

func (d *serverDeps) handleListBooks(_ context.Context, _ *mcp.CallToolRequest, input ListBooksInput) (*mcp.CallToolResult, ListBooksOutput, error) {
	notebooks, err := d.repo.GetNotebooks("", strings.TrimSpace(input.ProfileID))
	if err != nil {
		return nil, ListBooksOutput{}, fmt.Errorf("failed to list notebooks: %w", err)
	}

	statusFilter := strings.ToLower(strings.TrimSpace(input.Status))
	books := make([]BookSummary, 0, len(notebooks))
	for _, nb := range notebooks {
		if statusFilter != "" {
			if strings.ToLower(nb.StudyStatus) != statusFilter && strings.ToLower(nb.Status) != statusFilter {
				continue
			}
		}
		books = append(books, BookSummary{
			ID:             nb.ID,
			Title:          nb.Title,
			FileType:       nb.FileType,
			Status:         nb.Status,
			StudyStatus:    nb.StudyStatus,
			IndexingStatus: nb.IndexingStatus,
			Priority:       nb.Priority,
			PageCount:      nb.PageCount,
			ChunkCount:     nb.ChunkCount,
			FlashcardCount: nb.FlashcardCount,
			UploadedAt:     nb.UploadedAt,
			ExamDeadline:   nb.ExamDeadline,
			ProfileID:      nb.ProfileID,
		})
	}

	return nil, ListBooksOutput{Count: len(books), Books: books}, nil
}

// --- get_study_logs ---

type GetStudyLogsInput struct {
	NotebookID string `json:"notebook_id,omitempty" jsonschema:"Optional notebook ID to scope reading logs and quiz attempts."`
	Limit      int    `json:"limit,omitempty" jsonschema:"Maximum number of records per section (default 20, max 100)."`
	Offset     int    `json:"offset,omitempty" jsonschema:"Pagination offset for reading logs."`
}

type GetStudyLogsOutput struct {
	TotalReadingLogs int                             `json:"total_reading_logs"`
	ReadingLogs      []models.ReadingTaskHistoryRecord `json:"reading_logs"`
	QuizAttempts     []db.QuizAttemptLogRecord       `json:"quiz_attempts"`
}

func (d *serverDeps) handleGetStudyLogs(_ context.Context, _ *mcp.CallToolRequest, input GetStudyLogsInput) (*mcp.CallToolResult, GetStudyLogsOutput, error) {
	limit := input.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	readingLogs, total, err := d.repo.GetReadingTaskHistory(input.NotebookID, limit, input.Offset)
	if err != nil {
		return nil, GetStudyLogsOutput{}, fmt.Errorf("failed to get reading task history: %w", err)
	}
	if readingLogs == nil {
		readingLogs = []models.ReadingTaskHistoryRecord{}
	}

	quizAttempts, err := d.repo.GetRecentQuizAttempts(input.NotebookID, limit)
	if err != nil {
		return nil, GetStudyLogsOutput{}, fmt.Errorf("failed to get recent quiz attempts: %w", err)
	}
	if quizAttempts == nil {
		quizAttempts = []db.QuizAttemptLogRecord{}
	}

	return nil, GetStudyLogsOutput{
		TotalReadingLogs: total,
		ReadingLogs:      readingLogs,
		QuizAttempts:     quizAttempts,
	}, nil
}

// --- search_knowledge (registered only when RAG is enabled & ready) ---

type SearchKnowledgeInput struct {
	Query      string `json:"query" jsonschema:"Search query to run against indexed book/notebook chunks."`
	NotebookID string `json:"notebook_id,omitempty" jsonschema:"Notebook ID to search within."`
	TopicID    string `json:"topic_id,omitempty" jsonschema:"Topic ID to search within (required if notebook_id is omitted)."`
	TopK       int    `json:"top_k,omitempty" jsonschema:"Maximum number of matching chunks to return (default 5, max 20)."`
}

type SearchResultSummary struct {
	ChunkID string  `json:"chunk_id"`
	TopicID string  `json:"topic_id"`
	PageNum int     `json:"page_num"`
	Score   float64 `json:"score"`
	Text    string  `json:"text"`
}

type SearchKnowledgeOutput struct {
	Count   int                   `json:"count"`
	Results []SearchResultSummary `json:"results"`
}

func (d *serverDeps) handleSearchKnowledge(_ context.Context, _ *mcp.CallToolRequest, input SearchKnowledgeInput) (*mcp.CallToolResult, SearchKnowledgeOutput, error) {
	query := strings.TrimSpace(input.Query)
	if query == "" {
		return nil, SearchKnowledgeOutput{}, fmt.Errorf("query is required")
	}
	notebookID := strings.TrimSpace(input.NotebookID)
	topicID := strings.TrimSpace(input.TopicID)
	if notebookID == "" && topicID == "" {
		return nil, SearchKnowledgeOutput{}, fmt.Errorf("either notebook_id or topic_id is required")
	}

	topK := input.TopK
	if topK <= 0 {
		topK = 5
	}
	if topK > 20 {
		topK = 20
	}

	var results []retrieval.SearchResult
	var err error
	if notebookID != "" {
		results, err = d.engine.SemanticSearchNotebook(notebookID, topicID, query, topK)
	} else {
		results, err = d.engine.SemanticSearch(topicID, query, topK, 0, 0)
	}
	if err != nil {
		return nil, SearchKnowledgeOutput{}, fmt.Errorf("knowledge search failed: %w", err)
	}

	out := make([]SearchResultSummary, 0, len(results))
	for _, r := range results {
		out = append(out, SearchResultSummary{
			ChunkID: r.ChunkID,
			TopicID: r.TopicID,
			PageNum: r.PageNum,
			Score:   r.Score,
			Text:    r.Text,
		})
	}
	return nil, SearchKnowledgeOutput{Count: len(out), Results: out}, nil
}

// computeCurrentStreak calculates consecutive active (or frozen) calendar days ending today or yesterday.
func computeCurrentStreak(completedTimes []time.Time, frozenDates []string, now time.Time) (int, bool) {
	activeDays := make(map[string]bool, len(completedTimes)+len(frozenDates))
	for _, t := range completedTimes {
		activeDays[t.Local().Format("2006-01-02")] = true
	}
	for _, d := range frozenDates {
		d = strings.TrimSpace(d)
		if d != "" {
			activeDays[d] = true
		}
	}

	today := now.Local()
	todayKey := today.Format("2006-01-02")
	completedToday := false
	for _, t := range completedTimes {
		if t.Local().Format("2006-01-02") == todayKey {
			completedToday = true
			break
		}
	}

	cursor := today
	if !activeDays[cursor.Format("2006-01-02")] {
		cursor = cursor.AddDate(0, 0, -1)
		if !activeDays[cursor.Format("2006-01-02")] {
			return 0, completedToday
		}
	}

	streak := 0
	for activeDays[cursor.Format("2006-01-02")] {
		streak++
		cursor = cursor.AddDate(0, 0, -1)
	}
	return streak, completedToday
}
