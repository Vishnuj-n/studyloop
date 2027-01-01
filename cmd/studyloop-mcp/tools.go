package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"ai-tutor/internal/db"
	"ai-tutor/internal/models"
	"ai-tutor/internal/retrieval"

	"github.com/google/jsonschema-go/jsonschema"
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
		Name:         "get_study_status",
		Description:  "Get a compact snapshot of current study state: streak, XP/level, due flashcards, next queue task, active/pending counts, 7-day reading pace, active book count vs. limit, and non-sensitive study schedule/goals.",
		OutputSchema: portableOutputSchema[StudyStatusOutput](),
	}, deps.handleGetStudyStatus)

	mcp.AddTool(s, &mcp.Tool{
		Name:         "list_books",
		Description:  "List notebooks/books in Studyloop with their study status, indexing status, priority, page/chunk/flashcard counts, and upload timestamp.",
		OutputSchema: portableOutputSchema[ListBooksOutput](),
	}, deps.handleListBooks)

	mcp.AddTool(s, &mcp.Tool{
		Name:         "list_tasks",
		Description:  "List active and/or pending tasks in the deterministic study queue (ordered active first, then queue priority order) for daily planning.",
		OutputSchema: portableOutputSchema[ListTasksOutput](),
	}, deps.handleListTasks)

	mcp.AddTool(s, &mcp.Tool{
		Name:         "list_profiles",
		Description:  "List non-sensitive study profiles (ID, name, deadline, active flag) for scoping get_study_status and list_books.",
		OutputSchema: portableOutputSchema[ListProfilesOutput](),
	}, deps.handleListProfiles)

	mcp.AddTool(s, &mcp.Tool{
		Name:         "get_study_logs",
		Description:  "Get recent reading task history (with detected page-range anomalies) and recent quiz attempt scores, optionally filtered by notebook_id, days, or since.",
		OutputSchema: portableOutputSchema[GetStudyLogsOutput](),
	}, deps.handleGetStudyLogs)

	// Only expose RAG search when RAG is enabled and actually ready.
	if deps.ragAvailable && deps.engine != nil {
		mcp.AddTool(s, &mcp.Tool{
			Name:         "search_knowledge",
			Description:  "Semantic RAG search over indexed book/notebook chunks. Returns matching excerpts with topic and page metadata.",
			OutputSchema: portableOutputSchema[SearchKnowledgeOutput](),
		}, deps.handleSearchKnowledge)
	}
}

// portableOutputSchema generates a JSON Schema for T and rewrites array-valued
// "type" fields (e.g. ["null", "object"]) into single-type "anyOf" branches so
// strict MCP clients (such as Gemini function declarations) accept the schema.
func portableOutputSchema[T any]() any {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		return nil
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return s
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return s
	}
	normalizePortableSchema(m)
	return m
}

func normalizePortableSchema(node any) {
	switch v := node.(type) {
	case map[string]any:
		for k, child := range v {
			if k != "type" {
				normalizePortableSchema(child)
			}
		}
		types, ok := v["type"].([]any)
		if !ok || len(types) <= 1 {
			return
		}
		delete(v, "type")

		// Preserve metadata keys at the outer level; move type-specific constraints
		// into the non-null branch(es).
		nonNullBase := make(map[string]any)
		for k, val := range v {
			if k == "description" || k == "title" {
				continue
			}
			nonNullBase[k] = val
			delete(v, k)
		}

		branches := make([]any, 0, len(types))
		for _, t := range types {
			typeStr, ok := t.(string)
			if !ok {
				continue
			}
			if typeStr == "null" {
				branches = append(branches, map[string]any{"type": "null"})
				continue
			}
			branch := make(map[string]any)
			for k, val := range nonNullBase {
				branch[k] = val
			}
			branch["type"] = typeStr
			branches = append(branches, branch)
		}
		v["anyOf"] = branches
	case []any:
		for _, item := range v {
			normalizePortableSchema(item)
		}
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

	dueCutoff := db.LocalEndOfDayUnix(now)
	dueSummary, err := d.repo.GetDueFlashcardSummaryForProfile(profileID, dueCutoff)
	if err != nil {
		return nil, out, fmt.Errorf("failed to query due flashcards: %w", err)
	}
	out.DueFlashcards = dueSummary.TotalDue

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

// --- list_tasks ---

type ListTasksInput struct {
	NotebookID string `json:"notebook_id,omitempty" jsonschema:"Optional notebook ID to filter tasks."`
	Status     string `json:"status,omitempty" jsonschema:"Optional status filter: 'pending', 'active', or empty for both (active listed first)."`
	Limit      int    `json:"limit,omitempty" jsonschema:"Maximum number of tasks to return (default 10, max 50)."`
}

type TaskSummary struct {
	ID         string `json:"id"`
	NotebookID string `json:"notebook_id"`
	TopicID    string `json:"topic_id,omitempty"`
	TaskType   string `json:"task_type"`
	Status     string `json:"status"`
	Priority   int    `json:"priority"`
	Title      string `json:"title,omitempty"`
	StartPage  int    `json:"start_page,omitempty"`
	EndPage    int    `json:"end_page,omitempty"`
	PageSpan   int    `json:"page_span,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
}

type ListTasksOutput struct {
	TotalMatching int           `json:"total_matching"`
	Count         int           `json:"count"`
	Tasks         []TaskSummary `json:"tasks"`
}

func (d *serverDeps) handleListTasks(_ context.Context, _ *mcp.CallToolRequest, input ListTasksInput) (*mcp.CallToolResult, ListTasksOutput, error) {
	statusFilter := strings.ToUpper(strings.TrimSpace(input.Status))
	if statusFilter != "" && statusFilter != "PENDING" && statusFilter != "ACTIVE" {
		return nil, ListTasksOutput{}, fmt.Errorf("invalid status %q: must be 'pending', 'active', or empty", input.Status)
	}

	limit := input.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}

	var combined []models.StudyQueueTask
	if statusFilter == "" || statusFilter == "ACTIVE" {
		active, err := d.repo.GetAllActiveTasks()
		if err != nil {
			return nil, ListTasksOutput{}, fmt.Errorf("failed to load active tasks: %w", err)
		}
		combined = append(combined, active...)
	}
	if statusFilter == "" || statusFilter == "PENDING" {
		pending, err := d.repo.GetAllPendingTasks()
		if err != nil {
			return nil, ListTasksOutput{}, fmt.Errorf("failed to load pending tasks: %w", err)
		}
		combined = append(combined, pending...)
	}

	notebookID := strings.TrimSpace(input.NotebookID)
	filtered := make([]TaskSummary, 0, len(combined))
	for _, task := range combined {
		if notebookID != "" && task.NotebookID != notebookID {
			continue
		}
		pageSpan := 0
		if task.StartPage > 0 && task.EndPage >= task.StartPage {
			pageSpan = task.EndPage - task.StartPage + 1
		}
		filtered = append(filtered, TaskSummary{
			ID:         task.ID,
			NotebookID: task.NotebookID,
			TopicID:    task.TopicID,
			TaskType:   string(task.TaskType),
			Status:     string(task.Status),
			Priority:   task.Priority,
			Title:      task.Title,
			StartPage:  task.StartPage,
			EndPage:    task.EndPage,
			PageSpan:   pageSpan,
			CreatedAt:  task.CreatedAt,
		})
	}

	totalMatching := len(filtered)
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}

	return nil, ListTasksOutput{
		TotalMatching: totalMatching,
		Count:         len(filtered),
		Tasks:         filtered,
	}, nil
}

// --- list_profiles ---

type ListProfilesInput struct{}

type ProfileSummary struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsActive   bool   `json:"is_active"`
	DeadlineAt int64  `json:"deadline_at,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
}

type ListProfilesOutput struct {
	ActiveProfileID string           `json:"active_profile_id,omitempty"`
	Count           int              `json:"count"`
	Profiles        []ProfileSummary `json:"profiles"`
}

func (d *serverDeps) handleListProfiles(_ context.Context, _ *mcp.CallToolRequest, _ ListProfilesInput) (*mcp.CallToolResult, ListProfilesOutput, error) {
	settings, err := d.repo.GetUserSettings()
	if err != nil {
		return nil, ListProfilesOutput{}, fmt.Errorf("failed to load user settings: %w", err)
	}
	activeID := strings.TrimSpace(settings.ActiveProfileID)

	profiles, err := d.repo.GetProfiles()
	if err != nil {
		return nil, ListProfilesOutput{}, fmt.Errorf("failed to list profiles: %w", err)
	}

	out := make([]ProfileSummary, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, ProfileSummary{
			ID:         p.ID,
			Name:       p.Name,
			IsActive:   p.ID == activeID,
			DeadlineAt: p.DeadlineAt,
			CreatedAt:  p.CreatedAt,
		})
	}

	return nil, ListProfilesOutput{
		ActiveProfileID: activeID,
		Count:           len(out),
		Profiles:        out,
	}, nil
}

// --- get_study_logs ---

type GetStudyLogsInput struct {
	NotebookID string `json:"notebook_id,omitempty" jsonschema:"Optional notebook ID to scope reading logs and quiz attempts."`
	Limit      int    `json:"limit,omitempty" jsonschema:"Maximum number of records per section (default 20, max 100)."`
	Offset     int    `json:"offset,omitempty" jsonschema:"Pagination offset for reading logs (ignored when filtering by days/since)."`
	Days       int    `json:"days,omitempty" jsonschema:"Optional rolling local-day filter (1 = today, 7 = past 7 calendar days). Mutually exclusive with since."`
	Since      string `json:"since,omitempty" jsonschema:"Optional lower-bound timestamp filter (YYYY-MM-DD in local time, or RFC3339). Mutually exclusive with days."`
}

type GetStudyLogsOutput struct {
	FilterSince      string                            `json:"filter_since,omitempty"`
	TotalReadingLogs int                               `json:"total_reading_logs"`
	ReadingLogs      []models.ReadingTaskHistoryRecord `json:"reading_logs"`
	QuizAttempts     []db.QuizAttemptLogRecord         `json:"quiz_attempts"`
}

func (d *serverDeps) handleGetStudyLogs(_ context.Context, _ *mcp.CallToolRequest, input GetStudyLogsInput) (*mcp.CallToolResult, GetStudyLogsOutput, error) {
	limit := input.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	cutoff, hasCutoff, err := resolveLogCutoff(input.Days, input.Since, d.now())
	if err != nil {
		return nil, GetStudyLogsOutput{}, err
	}

	fetchLimit := limit
	fetchOffset := input.Offset
	if hasCutoff {
		// Fetch up to the repo cap without offset so date filtering inspects recent entries accurately.
		fetchLimit = 100
		fetchOffset = 0
	}

	readingLogs, total, err := d.repo.GetReadingTaskHistory(input.NotebookID, fetchLimit, fetchOffset)
	if err != nil {
		return nil, GetStudyLogsOutput{}, fmt.Errorf("failed to get reading task history: %w", err)
	}
	if readingLogs == nil {
		readingLogs = []models.ReadingTaskHistoryRecord{}
	}

	quizAttempts, err := d.repo.GetRecentQuizAttempts(input.NotebookID, fetchLimit)
	if err != nil {
		return nil, GetStudyLogsOutput{}, fmt.Errorf("failed to get recent quiz attempts: %w", err)
	}
	if quizAttempts == nil {
		quizAttempts = []db.QuizAttemptLogRecord{}
	}

	filterSince := ""
	if hasCutoff {
		filterSince = cutoff.Format(time.RFC3339)

		filteredLogs := make([]models.ReadingTaskHistoryRecord, 0, len(readingLogs))
		for _, rec := range readingLogs {
			ts := rec.CompletedAt
			if strings.TrimSpace(ts) == "" {
				ts = rec.ActivatedAt
			}
			if strings.TrimSpace(ts) == "" {
				ts = rec.CreatedAt
			}
			parsed, ok := parseStudyLogTime(ts, d.now().Location())
			if ok && !parsed.Before(cutoff) {
				filteredLogs = append(filteredLogs, rec)
			}
		}
		total = len(filteredLogs)
		if len(filteredLogs) > limit {
			filteredLogs = filteredLogs[:limit]
		}
		readingLogs = filteredLogs

		cutoffUnix := cutoff.Unix()
		filteredQuizzes := make([]db.QuizAttemptLogRecord, 0, len(quizAttempts))
		for _, qa := range quizAttempts {
			if qa.CompletedAt >= cutoffUnix {
				filteredQuizzes = append(filteredQuizzes, qa)
			}
		}
		if len(filteredQuizzes) > limit {
			filteredQuizzes = filteredQuizzes[:limit]
		}
		quizAttempts = filteredQuizzes
	}

	return nil, GetStudyLogsOutput{
		FilterSince:      filterSince,
		TotalReadingLogs: total,
		ReadingLogs:      readingLogs,
		QuizAttempts:     quizAttempts,
	}, nil
}

func resolveLogCutoff(days int, since string, now time.Time) (time.Time, bool, error) {
	since = strings.TrimSpace(since)
	if days < 0 {
		return time.Time{}, false, fmt.Errorf("days must be >= 0")
	}
	if days > 0 && since != "" {
		return time.Time{}, false, fmt.Errorf("specify either days or since, not both")
	}
	loc := now.Location()
	if days > 0 {
		localNow := now.In(loc)
		startOfToday := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
		return startOfToday.AddDate(0, 0, -(days - 1)), true, nil
	}
	if since == "" {
		return time.Time{}, false, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", since, loc); err == nil {
		return t, true, nil
	}
	if t, err := time.Parse(time.RFC3339, since); err == nil {
		return t, true, nil
	}
	return time.Time{}, false, fmt.Errorf("invalid since value %q: expected YYYY-MM-DD or RFC3339", since)
}

func parseStudyLogTime(raw string, loc *time.Location) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, true
		}
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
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
