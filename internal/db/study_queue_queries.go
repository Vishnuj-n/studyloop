package db

import (
	"ai-tutor/internal/models"
	"ai-tutor/internal/utils"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultTargetWords            = 3000
	defaultCompletedFallbackWords = 2500
)

// GetTaskByID returns one queue task by id.
func (r *Repository) GetTaskByID(taskID string) (models.StudyQueueTask, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return models.StudyQueueTask{}, fmt.Errorf("task id is required")
	}
	task := models.StudyQueueTask{}
	err := r.db.QueryRow(`
		SELECT
			id, notebook_id, COALESCE(topic_id, ''), task_type, status, priority,
			COALESCE(created_at, ''), COALESCE(activated_at, ''), COALESCE(completed_at, ''),
			COALESCE(payload_json, ''), COALESCE(start_page, 0), COALESCE(end_page, 0)
		FROM study_queue
		WHERE id = ?
	`, taskID).Scan(
		&task.ID, &task.NotebookID, &task.TopicID, &task.TaskType, &task.Status, &task.Priority,
		&task.CreatedAt, &task.ActivatedAt, &task.CompletedAt, &task.PayloadJSON, &task.StartPage, &task.EndPage,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return models.StudyQueueTask{}, ErrTaskNotFound
	}
	if err != nil {
		return models.StudyQueueTask{}, err
	}
	return task, nil
}

const queueTaskSelectColumns = `
	sq.id, sq.notebook_id, COALESCE(sq.topic_id, ''), sq.task_type, sq.status, sq.priority,
	COALESCE(sq.created_at, ''), COALESCE(sq.activated_at, ''), COALESCE(sq.completed_at, ''),
	COALESCE(sq.payload_json, ''),
	COALESCE(NULLIF(sq.start_page, 0), COALESCE(t.start_page, 0)),
	COALESCE(NULLIF(sq.end_page, 0), COALESCE(t.end_page, 0)),
	COALESCE(t.title, ''), COALESCE(n.title, ''), COALESCE(n.priority, 5)
`

const queueTaskOrderBy = `
	ORDER BY
		CASE sq.task_type
			WHEN 'FLASHCARD_GENERATE' THEN 7 WHEN 'SOCRATIC_REMEDIAL' THEN 6
			WHEN 'FLASHCARD_REVIEW' THEN 5 WHEN 'REREAD' THEN 4
			WHEN 'QUIZ' THEN 3 WHEN 'MILESTONE_EXAM' THEN 2
			WHEN 'READING' THEN 1 ELSE 0
		END DESC,
		COALESCE(n.priority, 5) DESC,
		sq.priority DESC,
		(SELECT COALESCE(MAX(sq2.completed_at), '') FROM study_queue sq2 WHERE sq2.notebook_id = sq.notebook_id AND sq2.status = 'COMPLETED') ASC,
		COALESCE(sq.created_at, '') ASC, sq.id ASC
`

// GetAllPendingTasks returns all pending tasks ordered by deterministic queue rules.
func (r *Repository) GetAllPendingTasks() ([]models.StudyQueueTask, error) {
	activeProfileID, err := r.readActiveProfileID()
	if err != nil {
		return nil, fmt.Errorf("GetAllPendingTasks: %w", err)
	}

	query := `
		SELECT ` + queueTaskSelectColumns + `
		FROM study_queue sq
		JOIN notebooks n ON sq.notebook_id = n.id
		LEFT JOIN topics t ON sq.topic_id = t.id
		WHERE sq.status = 'PENDING'
	`
	var args []interface{}
	if activeProfileID != "" {
		allowedProfiles, err := r.GetAllowedFlashcardProfileIDs(activeProfileID)
		if err != nil {
			return nil, fmt.Errorf("GetAllPendingTasks: failed to get allowed profile IDs: %w", err)
		}
		if len(allowedProfiles) > 1 {
			query += fmt.Sprintf(` AND ((n.profile_id = ? AND (sq.task_type IN ('FLASHCARD_GENERATE', 'SOCRATIC_REMEDIAL', 'REREAD', 'QUIZ', 'MILESTONE_EXAM') OR n.study_status = 'active')) OR (sq.task_type = 'FLASHCARD_REVIEW' AND (n.profile_id IN (%s) OR n.profile_id IS NULL OR n.profile_id = '')))`, buildInPlaceholders(len(allowedProfiles)))
			args = append(args, activeProfileID)
			for _, p := range allowedProfiles {
				args = append(args, p)
			}
		} else {
			query += ` AND n.profile_id = ? AND (sq.task_type IN ('FLASHCARD_REVIEW', 'FLASHCARD_GENERATE', 'SOCRATIC_REMEDIAL', 'REREAD', 'QUIZ', 'MILESTONE_EXAM') OR n.study_status = 'active')`
			args = append(args, activeProfileID)
		}
	}
	query += queueTaskOrderBy

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return r.scanPendingTaskRows(rows)
}

// scanPendingTaskRows scans rows with topic_title, notebook_title, notebook_priority columns and assigns titles.
func (r *Repository) scanPendingTaskRows(rows *sql.Rows) ([]models.StudyQueueTask, error) {
	tasks := make([]models.StudyQueueTask, 0)
	for rows.Next() {
		var task models.StudyQueueTask
		var topicTitle, notebookTitle string
		var notebookPriority int
		if err := rows.Scan(
			&task.ID, &task.NotebookID, &task.TopicID, &task.TaskType, &task.Status, &task.Priority,
			&task.CreatedAt, &task.ActivatedAt, &task.CompletedAt, &task.PayloadJSON,
			&task.StartPage, &task.EndPage, &topicTitle, &notebookTitle, &notebookPriority,
		); err != nil {
			return nil, err
		}
		assignTaskTitle(&task, topicTitle, notebookTitle)
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

// GetProfilePendingTaskCount counts pending study queue tasks scoped to a specific profile.
func (r *Repository) GetProfilePendingTaskCount(profileID string) (int, error) {
	query := `
		SELECT COUNT(*)
		FROM study_queue sq
		JOIN notebooks n ON sq.notebook_id = n.id
		WHERE sq.status = 'PENDING'
	`
	var args []interface{}
	if profileID != "" {
		allowedProfiles, err := r.GetAllowedFlashcardProfileIDs(profileID)
		if err != nil {
			return 0, fmt.Errorf("GetProfilePendingTaskCount: failed to get allowed profile IDs: %w", err)
		}
		if len(allowedProfiles) > 1 {
			query += fmt.Sprintf(` AND ((n.profile_id = ? AND (sq.task_type IN ('FLASHCARD_GENERATE', 'SOCRATIC_REMEDIAL', 'REREAD', 'QUIZ', 'MILESTONE_EXAM') OR n.study_status = 'active')) OR (sq.task_type = 'FLASHCARD_REVIEW' AND (n.profile_id IN (%s) OR n.profile_id IS NULL OR n.profile_id = '')))`, buildInPlaceholders(len(allowedProfiles)))
			args = append(args, profileID)
			for _, p := range allowedProfiles {
				args = append(args, p)
			}
		} else {
			query += ` AND n.profile_id = ? AND (sq.task_type IN ('FLASHCARD_REVIEW', 'FLASHCARD_GENERATE', 'SOCRATIC_REMEDIAL', 'REREAD', 'QUIZ', 'MILESTONE_EXAM') OR n.study_status = 'active')`
			args = append(args, profileID)
		}
	}
	var count int
	err := r.db.QueryRow(query, args...).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("GetProfilePendingTaskCount: %w", err)
	}
	return count, nil
}

// GetAllActiveTasks returns all active tasks ordered by activation time.
func (r *Repository) GetAllActiveTasks() ([]models.StudyQueueTask, error) {
	activeProfileID, err := r.readActiveProfileID()
	if err != nil {
		return nil, fmt.Errorf("GetAllActiveTasks: %w", err)
	}

	query := `
		SELECT ` + queueTaskSelectColumns + `
		FROM study_queue sq
		JOIN notebooks n ON sq.notebook_id = n.id
		LEFT JOIN topics t ON sq.topic_id = t.id
		WHERE sq.status = 'ACTIVE'
	`
	var args []interface{}
	if activeProfileID != "" {
		allowedProfiles, err := r.GetAllowedFlashcardProfileIDs(activeProfileID)
		if err != nil {
			return nil, fmt.Errorf("GetAllActiveTasks: failed to get allowed profile IDs: %w", err)
		}
		if len(allowedProfiles) > 1 {
			query += fmt.Sprintf(` AND ((n.profile_id = ? AND (sq.task_type IN ('FLASHCARD_GENERATE', 'SOCRATIC_REMEDIAL', 'REREAD', 'QUIZ', 'MILESTONE_EXAM') OR n.study_status = 'active')) OR (sq.task_type = 'FLASHCARD_REVIEW' AND (n.profile_id IN (%s) OR n.profile_id IS NULL OR n.profile_id = '')))`, buildInPlaceholders(len(allowedProfiles)))
			args = append(args, activeProfileID)
			for _, p := range allowedProfiles {
				args = append(args, p)
			}
		} else {
			query += ` AND n.profile_id = ? AND (sq.task_type IN ('FLASHCARD_REVIEW', 'FLASHCARD_GENERATE', 'SOCRATIC_REMEDIAL', 'REREAD', 'QUIZ', 'MILESTONE_EXAM') OR n.study_status = 'active')`
			args = append(args, activeProfileID)
		}
	}
	query += ` ORDER BY sq.activated_at ASC, sq.id ASC`

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return r.scanPendingTaskRows(rows)
}

// GetNextTask returns the next pending task ordered by deterministic queue rules.
func (r *Repository) GetNextTask(notebookID string) (models.StudyQueueTask, error) {
	notebookID = strings.TrimSpace(notebookID)
	utils.Debugf("[QUEUE] GetNextTask filter status=PENDING notebookID=%q", notebookID)

	activeProfileID, err := r.readActiveProfileID()
	if err != nil {
		return models.StudyQueueTask{}, fmt.Errorf("GetNextTask: %w", err)
	}

	query := `
		SELECT ` + queueTaskSelectColumns + `
		FROM study_queue sq
		JOIN notebooks n ON sq.notebook_id = n.id
		LEFT JOIN topics t ON sq.topic_id = t.id
		WHERE sq.status = 'PENDING'
	`
	var args []interface{}
	if activeProfileID != "" {
		allowedProfiles, err := r.GetAllowedFlashcardProfileIDs(activeProfileID)
		if err != nil {
			return models.StudyQueueTask{}, fmt.Errorf("GetNextTask: failed to get allowed profile IDs: %w", err)
		}
		if len(allowedProfiles) > 1 {
			if notebookID != "" {
				query += ` AND sq.notebook_id = ?`
				args = append(args, notebookID)
			}
			query += fmt.Sprintf(` AND ((n.profile_id = ? AND (sq.task_type IN ('FLASHCARD_GENERATE', 'SOCRATIC_REMEDIAL', 'REREAD', 'QUIZ', 'MILESTONE_EXAM') OR n.study_status = 'active')) OR (sq.task_type = 'FLASHCARD_REVIEW' AND (n.profile_id IN (%s) OR n.profile_id IS NULL OR n.profile_id = '')))`, buildInPlaceholders(len(allowedProfiles)))
			args = append(args, activeProfileID)
			for _, p := range allowedProfiles {
				args = append(args, p)
			}
		} else {
			query += ` AND n.profile_id = ?`
			args = append(args, activeProfileID)
			if notebookID != "" {
				query += ` AND sq.notebook_id = ?`
				args = append(args, notebookID)
			} else {
				query += ` AND (sq.task_type IN ('FLASHCARD_REVIEW', 'FLASHCARD_GENERATE', 'SOCRATIC_REMEDIAL', 'REREAD', 'QUIZ', 'MILESTONE_EXAM') OR n.study_status = 'active')`
			}
		}
	} else if notebookID != "" {
		query += ` AND sq.notebook_id = ?`
		args = append(args, notebookID)
	}

	query += queueTaskOrderBy + ` LIMIT 1`
	return r.scanNextPendingTask(query, args...)
}

// scanNextPendingTask executes a query expecting one row and returns a title-assigned task.
func (r *Repository) scanNextPendingTask(query string, args ...interface{}) (models.StudyQueueTask, error) {
	task := models.StudyQueueTask{}
	var topicTitle, notebookTitle string
	var notebookPriority int
	err := r.db.QueryRow(query, args...).Scan(
		&task.ID, &task.NotebookID, &task.TopicID, &task.TaskType, &task.Status, &task.Priority,
		&task.CreatedAt, &task.ActivatedAt, &task.CompletedAt, &task.PayloadJSON,
		&task.StartPage, &task.EndPage, &topicTitle, &notebookTitle, &notebookPriority,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return models.StudyQueueTask{}, ErrNoPendingTasks
	}
	if err != nil {
		return models.StudyQueueTask{}, err
	}
	assignTaskTitle(&task, topicTitle, notebookTitle)
	return task, nil
}

// GetReadingTask returns one reader-compatible task with locked bounds and persisted cursor.
func (r *Repository) GetReadingTask(taskID string) (models.ReadingTask, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return models.ReadingTask{}, fmt.Errorf("task id is required")
	}

	task := models.ReadingTask{}
	err := r.db.QueryRow(`
		SELECT
			sq.id,
			sq.notebook_id,
			COALESCE(sq.topic_id, ''),
			COALESCE(sq.start_page, 0),
			COALESCE(sq.end_page, 0),
			COALESCE(sq.current_page, COALESCE(sq.start_page, 0)),
			COALESCE(nb.file_hash, '')
		FROM study_queue sq
		LEFT JOIN topics t ON t.id = sq.topic_id
		LEFT JOIN notebooks nb ON nb.id = sq.notebook_id
		WHERE sq.id = ? AND sq.task_type IN ('READING', 'REREAD')
	`, taskID).Scan(
		&task.TaskID,
		&task.NotebookID,
		&task.TopicID,
		&task.StartPage,
		&task.EndPage,
		&task.CurrentPage,
		&task.FileHash,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return models.ReadingTask{}, ErrTaskNotFound
	}
	if err != nil {
		return models.ReadingTask{}, err
	}

	// Resolve and validate bounds using helper functions
	originalStart := task.StartPage
	originalEnd := task.EndPage
	resolvedStart, resolvedEnd, err := r.resolveReadingBounds(task.TopicID, task.StartPage, task.EndPage)
	if err != nil {
		return models.ReadingTask{}, err
	}
	if err := validateReadingBounds(resolvedStart, resolvedEnd); err != nil {
		return models.ReadingTask{}, err
	}

	task.StartPage = resolvedStart
	task.EndPage = resolvedEnd

	// Persist resolved bounds with explicit repository update if they were modified
	if originalStart != resolvedStart || originalEnd != resolvedEnd {
		_, updateErr := r.db.Exec(`
			UPDATE study_queue
			SET start_page = ?, end_page = ?
			WHERE id = ?
		`, resolvedStart, resolvedEnd, task.TaskID)
		if updateErr != nil {
			return models.ReadingTask{}, fmt.Errorf("failed to persist resolved task bounds: %w", updateErr)
		}
	}

	// Clamp current page to bounds
	if task.CurrentPage < task.StartPage {
		task.CurrentPage = task.StartPage
	}
	if task.CurrentPage > task.EndPage {
		task.CurrentPage = task.EndPage
	}
	return task, nil
}

func (r *Repository) countWordsInPageRange(topicID string, startPage, endPage int) int {
	rows, err := r.db.Query(`
		SELECT chunk_text FROM chunks WHERE topic_id = ? AND page_num BETWEEN ? AND ?
	`, topicID, startPage, endPage)
	if err != nil {
		return 0
	}
	defer func() { _ = rows.Close() }()
	totalWords := 0
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err == nil {
			totalWords += countWords(text)
		}
	}
	if err := rows.Err(); err != nil {
		return 0
	}
	return totalWords
}

func (r *Repository) capEndPageByWordBudget(topicID string, startPage, maxEndPage, targetWords int) int {
	currentEnd := startPage
	accumulatedWords := 0

	rows, err := r.db.Query(`
		SELECT page_num, chunk_text FROM chunks
		WHERE topic_id = ? AND page_num BETWEEN ? AND ?
		ORDER BY page_num ASC
	`, topicID, startPage, maxEndPage)
	if err != nil {
		return maxEndPage
	}
	defer func() { _ = rows.Close() }()

	pageWords := make(map[int]int)
	for rows.Next() {
		var pNum int
		var text string
		if err := rows.Scan(&pNum, &text); err == nil {
			pageWords[pNum] += countWords(text)
		}
	}
	if err := rows.Err(); err != nil {
		return maxEndPage
	}

	if len(pageWords) == 0 {
		return maxEndPage
	}

	for p := startPage; p <= maxEndPage; p++ {
		w := pageWords[p]
		if p > startPage && (accumulatedWords+w > int(float64(targetWords)*1.3)) {
			break
		}
		accumulatedWords += w
		currentEnd = p
	}

	return currentEnd
}

// countWords estimates word count reliably across whitespace-delimited (English) and CJK text.
func countWords(text string) int {
	words := len(strings.Fields(text))
	if words == 0 {
		return 0
	}
	// ponytail: if space-split yields words return it, otherwise fallback to rune count / 4 for non-spaced scripts
	if runes := utf8.RuneCountInString(text); runes > words*4 {
		return runes / 4
	}
	return words
}

func (r *Repository) resolveReadingBounds(topicID string, startPage, endPage int) (int, int, error) {
	if topicID == "" {
		return startPage, endPage, nil
	}
	var topicStart, topicEnd, currentCursor int
	err := r.db.QueryRow(`
		SELECT COALESCE(start_page, 1), COALESCE(end_page, start_page), COALESCE(current_page_cursor, 0)
		FROM topics WHERE id = ?
	`, topicID).Scan(&topicStart, &topicEnd, &currentCursor)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return startPage, endPage, nil
		}
		return 0, 0, err
	}

	resolvedStart := startPage
	resolvedEnd := endPage

	if resolvedStart <= 0 {
		if currentCursor >= topicStart && currentCursor <= topicEnd {
			resolvedStart = currentCursor
		} else {
			resolvedStart = topicStart
		}
	}

	targetWords := defaultTargetWords
	if settings, sErr := r.GetUserSettings(); sErr == nil && settings != nil && settings.TargetSessionWords > 0 {
		targetWords = settings.TargetSessionWords
	}

	if resolvedEnd <= 0 || resolvedEnd < resolvedStart || (topicEnd > 0 && resolvedEnd > topicEnd) {
		if topicEnd > 0 {
			resolvedEnd = topicEnd
		}
	}

	words := r.countWordsInPageRange(topicID, resolvedStart, resolvedEnd)
	if words > int(float64(targetWords)*1.3) && resolvedEnd > resolvedStart {
		cappedEnd := r.capEndPageByWordBudget(topicID, resolvedStart, resolvedEnd, targetWords)
		if cappedEnd >= resolvedStart {
			resolvedEnd = cappedEnd
		}
	}

	return resolvedStart, resolvedEnd, nil
}

func validateReadingBounds(startPage, endPage int) error {
	if startPage <= 0 || endPage <= 0 {
		return fmt.Errorf("reading task has no valid page bounds: startPage=%d, endPage=%d — set start_page/end_page on the task or ensure topic has page bounds", startPage, endPage)
	}
	if endPage < startPage {
		return fmt.Errorf("reading task has invalid page bounds: endPage=%d must be >= startPage=%d", endPage, startPage)
	}
	return nil
}

// GetReadingProgressPage retrieves the current page progress for a task from the topic cursor.
func (r *Repository) GetReadingProgressPage(taskID string) (int, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return 0, fmt.Errorf("task id is required")
	}
	var currentPage int
	err := r.db.QueryRow(`
		SELECT COALESCE(t.current_page_cursor, sq.start_page, 0)
		FROM study_queue sq
		LEFT JOIN topics t ON t.id = sq.topic_id
		WHERE sq.id = ?
	`, taskID).Scan(&currentPage)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrTaskNotFound
	}
	return currentPage, err
}

// CountTasksByTopicTypeAndStatus counts study_queue tasks matching the given filters.
// Pass empty string for any filter to skip it.
func (r *Repository) CountTasksByTopicTypeAndStatus(topicID, taskType, status string) (int, error) {
	var count int
	err := r.db.QueryRow(`
		SELECT COUNT(*)
		FROM study_queue
		WHERE (? = '' OR topic_id = ?)
		  AND (? = '' OR task_type = ?)
		  AND (? = '' OR status = ?)
	`, topicID, topicID, taskType, taskType, status, status).Scan(&count)
	return count, err
}

// GetLatestQuizAttemptScoreByTopic returns the score and passed status of the latest completed quiz attempt for a topic.
func (r *Repository) GetLatestQuizAttemptScoreByTopic(topicID string) (int, bool, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return 0, false, fmt.Errorf("topic ID is required")
	}
	var score int
	var passed bool
	err := r.db.QueryRow(`
		SELECT qa.score, qa.passed
		FROM quiz_attempts qa
		JOIN study_queue sq ON qa.task_id = sq.id
		WHERE sq.topic_id = ? AND sq.task_type = 'QUIZ'
		ORDER BY qa.completed_at DESC, qa.id DESC
		LIMIT 1
	`, topicID).Scan(&score, &passed)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, false, nil
		}
		return 0, false, err
	}
	return score, passed, nil
}

// CountCompletedQuizzesByNotebook returns the count of passed quiz attempts for a notebook.
func (r *Repository) CountCompletedQuizzesByNotebook(notebookID string) (int, error) {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return 0, fmt.Errorf("notebook ID is required")
	}

	var count int
	err := r.db.QueryRow(`
		SELECT COUNT(*)
		FROM quiz_attempts qa
		JOIN study_queue sq ON qa.task_id = sq.id
		WHERE sq.notebook_id = ?
		  AND sq.task_type = 'QUIZ'
		  AND qa.passed = 1
	`, notebookID).Scan(&count)
	return count, err
}

// GetLastNQuizAttemptsWithCorrectness returns recent passed quiz attempts with original quiz payloads.
func (r *Repository) GetLastNQuizAttemptsWithCorrectness(notebookID string, n int) ([]QuizAttemptWithPayload, error) {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return nil, fmt.Errorf("notebook ID is required")
	}
	if n <= 0 {
		return nil, fmt.Errorf("n must be positive")
	}

	rows, err := r.db.Query(`
		SELECT
			qa.id,
			qa.score,
			qa.passed,
			qa.answers_json,
			qa.completed_at,
			COALESCE(sq.payload_json, '')
		FROM quiz_attempts qa
		JOIN study_queue sq ON qa.task_id = sq.id
		WHERE sq.notebook_id = ?
		  AND sq.task_type = 'QUIZ'
		  AND qa.passed = 1
		ORDER BY qa.completed_at DESC, qa.id DESC
		LIMIT ?
	`, notebookID, n)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return scanQuizAttemptsWithPayload(rows)
}

// HasMilestoneExamForAttemptID reports whether a milestone exam already includes the given quiz attempt.
func (r *Repository) HasMilestoneExamForAttemptID(notebookID, attemptID string) (bool, error) {
	notebookID = strings.TrimSpace(notebookID)
	attemptID = strings.TrimSpace(attemptID)
	if notebookID == "" {
		return false, fmt.Errorf("notebook ID is required")
	}
	if attemptID == "" {
		return false, fmt.Errorf("attempt ID is required")
	}

	rows, err := r.db.Query(`
		SELECT COALESCE(payload_json, '')
		FROM study_queue
		WHERE notebook_id = ?
		  AND task_type = 'MILESTONE_EXAM'
	`, notebookID)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var payloadJSON string
		if err := rows.Scan(&payloadJSON); err != nil {
			return false, err
		}
		if payloadJSON == "" {
			continue
		}
		var payload models.MilestoneExamPayload
		if err := json.Unmarshal([]byte(payloadJSON), &payload); err != nil {
			return false, err
		}
		if _, ok := payload.Quizzes[attemptID]; ok {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return false, nil
}

// GetPassedQuizAttempts returns all passed quiz attempts for a notebook, ordered by completed_at ASC.
func (r *Repository) GetPassedQuizAttempts(notebookID string) ([]QuizAttemptWithPayload, error) {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return nil, fmt.Errorf("notebook ID is required")
	}

	rows, err := r.db.Query(`
		SELECT
			qa.id,
			qa.score,
			qa.passed,
			qa.answers_json,
			qa.completed_at,
			COALESCE(sq.payload_json, '')
		FROM quiz_attempts qa
		JOIN study_queue sq ON qa.task_id = sq.id
		WHERE sq.notebook_id = ?
		  AND sq.task_type = 'QUIZ'
		  AND qa.passed = 1
		ORDER BY qa.completed_at ASC, qa.id ASC
	`, notebookID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return scanQuizAttemptsWithPayload(rows)
}

// GetCompletedTaskTimes returns a list of completion times in UTC for completed study queue tasks, optionally filtered by task types.
func (r *Repository) GetCompletedTaskTimes(taskTypes ...string) ([]time.Time, error) {
	query := `
		SELECT completed_at
		FROM study_queue
		WHERE status = 'COMPLETED' 
		  AND completed_at IS NOT NULL 
		  AND completed_at != ''
	`
	var args []interface{}
	if len(taskTypes) > 0 {
		placeholders := make([]string, len(taskTypes))
		for i, tt := range taskTypes {
			placeholders[i] = "?"
			args = append(args, tt)
		}
		query += fmt.Sprintf(" AND task_type IN (%s)", strings.Join(placeholders, ","))
	}

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("GetCompletedTaskTimes query: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var times []time.Time
	for rows.Next() {
		var completedAtStr string
		if err := rows.Scan(&completedAtStr); err != nil {
			return nil, fmt.Errorf("GetCompletedTaskTimes scan: %w", err)
		}
		t, err := parseSQLiteTimestamp(completedAtStr)
		if err != nil {
			utils.Warnf("[QUEUE] GetCompletedTaskTimes failed to parse completed_at %q: %v", completedAtStr, err)
			continue
		}
		times = append(times, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("GetCompletedTaskTimes rows error: %w", err)
	}
	return times, nil
}

// GetProfileCompletedReadingStatsPastNDays returns the completed reading word count and session count in the last N days for a profile.
func (r *Repository) GetProfileCompletedReadingStatsPastNDays(profileID string, days int) (int, int, error) {
	if days <= 0 {
		days = 7
	}
	cutoff := time.Now().AddDate(0, 0, -days).Format("2006-01-02 15:04:05")

	rows, err := r.db.Query(`
		SELECT
			sq.id,
			COALESCE(SUM(
				CASE
					WHEN c.chunk_text IS NOT NULL THEN (LENGTH(c.chunk_text) - LENGTH(REPLACE(c.chunk_text, ' ', '')) + 1)
					ELSE 0
				END
			), 0) AS chunk_words
		FROM study_queue sq
		JOIN notebooks n ON sq.notebook_id = n.id
		LEFT JOIN chunks c ON c.topic_id = sq.topic_id
			AND sq.start_page > 0
			AND sq.end_page >= sq.start_page
			AND c.page_num BETWEEN sq.start_page AND sq.end_page
		WHERE sq.status = 'COMPLETED'
		  AND sq.task_type IN ('READING', 'REREAD')
		  AND sq.completed_at >= ?
		  AND ( ? = '' OR n.profile_id = ? )
		GROUP BY sq.id
	`, cutoff, profileID, profileID)
	if err != nil {
		return 0, 0, fmt.Errorf("GetProfileCompletedReadingStatsPastNDays query error: %w", err)
	}
	defer func() { _ = rows.Close() }()

	sessionCount := 0
	totalWords := 0

	for rows.Next() {
		var taskID string
		var words int
		if err := rows.Scan(&taskID, &words); err != nil {
			return 0, 0, err
		}
		sessionCount++
		if words > 0 {
			totalWords += words
		} else {
			totalWords += defaultCompletedFallbackWords
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}

	return totalWords, sessionCount, nil
}

// GetPendingReadingTaskForNotebook finds the earliest pending reading task for a notebook.
func (r *Repository) GetPendingReadingTaskForNotebook(notebookID string) (models.StudyQueueTask, error) {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return models.StudyQueueTask{}, fmt.Errorf("notebook id is required")
	}
	var task models.StudyQueueTask
	var topicTitle, notebookTitle string
	var notebookPriority int
	err := r.db.QueryRow(`
		SELECT
			sq.id, sq.notebook_id, COALESCE(sq.topic_id, ''), sq.task_type, sq.status, sq.priority,
			COALESCE(sq.created_at, ''), COALESCE(sq.activated_at, ''), COALESCE(sq.completed_at, ''),
			COALESCE(sq.payload_json, ''),
			COALESCE(NULLIF(sq.start_page, 0), COALESCE(t.start_page, 0)),
			COALESCE(NULLIF(sq.end_page, 0), COALESCE(t.end_page, 0)),
			COALESCE(t.title, ''), COALESCE(n.title, ''), COALESCE(n.priority, 5)
		FROM study_queue sq
		JOIN notebooks n ON sq.notebook_id = n.id
		LEFT JOIN topics t ON sq.topic_id = t.id
		WHERE sq.notebook_id = ? AND sq.task_type = 'READING' AND sq.status = 'PENDING'
		ORDER BY sq.start_page ASC, sq.created_at ASC
		LIMIT 1
	`, notebookID).Scan(
		&task.ID, &task.NotebookID, &task.TopicID, &task.TaskType, &task.Status, &task.Priority,
		&task.CreatedAt, &task.ActivatedAt, &task.CompletedAt, &task.PayloadJSON,
		&task.StartPage, &task.EndPage, &topicTitle, &notebookTitle, &notebookPriority,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return models.StudyQueueTask{}, ErrNoPendingTasks
	}
	if err != nil {
		return models.StudyQueueTask{}, err
	}
	assignTaskTitle(&task, topicTitle, notebookTitle)
	return task, nil
}

func buildInPlaceholders(count int) string {
	if count <= 0 {
		return ""
	}
	return strings.TrimRight(strings.Repeat("?,", count), ",")
}

// DueFlashcardSummary is the single source of truth for due flashcard counts
// across the dashboard ("Today's Tasks") and the MCP get_study_status tool.
//
// Definitions (for a resolved profile and inclusive cutoff Unix timestamp):
//   - UnlinkedDue: non-suspended cards with due_at <= cutoff not linked to any
//     PENDING or ACTIVE FLASHCARD_REVIEW task.
//   - InSessionPending: distinct pending review_task_cards links belonging to
//     PENDING or ACTIVE FLASHCARD_REVIEW tasks for the allowed profiles.
//   - TotalDue: UnlinkedDue + InSessionPending.
type DueFlashcardSummary struct {
	UnlinkedDue      int
	InSessionPending int
	TotalDue         int
}

// LocalEndOfDayUnix returns the Unix timestamp for the end of the current local day
// (00:00:00 of the next calendar day in now.Location()).
func LocalEndOfDayUnix(now time.Time) int64 {
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location()).AddDate(0, 0, 1).Unix()
}

func (r *Repository) allowedFlashcardProfiles(profileID string) ([]string, error) {
	resolved := strings.TrimSpace(profileID)
	if resolved == "" {
		var activeProfileID sql.NullString
		if err := r.db.QueryRow(`
			SELECT COALESCE(active_profile_id, '') FROM user_settings WHERE id = 1
		`).Scan(&activeProfileID); err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if activeProfileID.Valid {
			resolved = activeProfileID.String
		}
	}
	return r.GetAllowedFlashcardProfileIDs(resolved)
}

func (r *Repository) countUnlinkedDueReviewCards(allowedProfiles []string, dueCondition string, dueArgs ...interface{}) (int, error) {
	var count int
	query := `
		SELECT COUNT(DISTINCT fc.id)
		FROM fsrs_cards fc
		JOIN topics t ON t.id = fc.topic_id
		JOIN notebooks n ON (
			n.topic_id = t.id
			OR EXISTS (
				SELECT 1 FROM notebook_topics nt
				WHERE nt.notebook_id = n.id AND nt.topic_id = t.id
			)
		)
		WHERE fc.suspended = 0
		  AND fc.due_at IS NOT NULL
		  ` + dueCondition + `
		  AND NOT EXISTS (
			SELECT 1
			FROM review_task_cards rtc
			JOIN study_queue sq ON sq.id = rtc.task_id
			WHERE rtc.card_id = fc.id
			  AND sq.task_type = 'FLASHCARD_REVIEW'
			  AND sq.status IN ('PENDING', 'ACTIVE')
		  )
	`
	args := append([]interface{}{}, dueArgs...)
	if len(allowedProfiles) > 0 {
		query += fmt.Sprintf(` AND (n.profile_id IN (%s) OR n.profile_id IS NULL OR n.profile_id = '') `, buildInPlaceholders(len(allowedProfiles)))
		for _, p := range allowedProfiles {
			args = append(args, p)
		}
	}

	err := r.db.QueryRow(query, args...).Scan(&count)
	return count, err
}

func (r *Repository) countInSessionPendingReviewCards(allowedProfiles []string) (int, error) {
	var count int
	query := `
		SELECT COUNT(DISTINCT rtc.card_id)
		FROM review_task_cards rtc
		JOIN study_queue sq ON sq.id = rtc.task_id
		JOIN notebooks n ON n.id = sq.notebook_id
		WHERE rtc.status = 'pending'
		  AND sq.task_type = 'FLASHCARD_REVIEW'
		  AND sq.status IN ('PENDING', 'ACTIVE')
	`
	var args []interface{}
	if len(allowedProfiles) > 0 {
		query += fmt.Sprintf(` AND (n.profile_id IN (%s) OR n.profile_id IS NULL OR n.profile_id = '') `, buildInPlaceholders(len(allowedProfiles)))
		for _, p := range allowedProfiles {
			args = append(args, p)
		}
	}

	err := r.db.QueryRow(query, args...).Scan(&count)
	return count, err
}

// GetDueFlashcardSummaryForProfile returns exact unlinked, in-session pending, and total
// due flashcard counts for the given profile (or active_profile_id if empty) using the
// inclusive cutoff timestamp.
func (r *Repository) GetDueFlashcardSummaryForProfile(profileID string, cutoff int64) (DueFlashcardSummary, error) {
	allowedProfiles, err := r.allowedFlashcardProfiles(profileID)
	if err != nil {
		return DueFlashcardSummary{}, fmt.Errorf("GetDueFlashcardSummaryForProfile: reading allowed profiles: %w", err)
	}
	unlinkedDue, err := r.countUnlinkedDueReviewCards(allowedProfiles, "AND fc.due_at <= ?", cutoff)
	if err != nil {
		return DueFlashcardSummary{}, fmt.Errorf("GetDueFlashcardSummaryForProfile: counting unlinked due cards: %w", err)
	}
	inSessionPending, err := r.countInSessionPendingReviewCards(allowedProfiles)
	if err != nil {
		return DueFlashcardSummary{}, fmt.Errorf("GetDueFlashcardSummaryForProfile: counting in-session pending cards: %w", err)
	}
	return DueFlashcardSummary{
		UnlinkedDue:      unlinkedDue,
		InSessionPending: inSessionPending,
		TotalDue:         unlinkedDue + inSessionPending,
	}, nil
}

func (r *Repository) queryDueReviewCardsHelper(dueCondition string, dueArgs ...interface{}) (int, error) {
	allowedProfiles, err := r.allowedFlashcardProfiles("")
	if err != nil {
		return 0, err
	}
	return r.countUnlinkedDueReviewCards(allowedProfiles, dueCondition, dueArgs...)
}

// QueryDueReviewCards counts cards due by the given time, scoped to existing topics.
// Excludes cards already linked to pending/active review tasks to avoid double-counting.
func (r *Repository) QueryDueReviewCards(now int64) (int, error) {
	count, err := r.queryDueReviewCardsHelper("AND fc.due_at <= ?", now)
	if err != nil {
		return 0, fmt.Errorf("QueryDueReviewCards: reading active_profile_id: %w", err)
	}
	return count, nil
}

// QueryDueReviewCardsForRange counts cards due within a specific time range (start, end], scoped to the active profile.
// Excludes cards already linked to pending/active review tasks to avoid double-counting.
func (r *Repository) QueryDueReviewCardsForRange(start int64, end int64) (int, error) {
	count, err := r.queryDueReviewCardsHelper("AND fc.due_at > ? AND fc.due_at <= ?", start, end)
	if err != nil {
		return 0, fmt.Errorf("QueryDueReviewCardsForRange: reading active_profile_id: %w", err)
	}
	return count, nil
}

// QueryDueReviewCardsTimeline counts cards due across a 7-day timeline in a single query.
// Returns an array of 7 counts corresponding to Day 0 (<= endOfToday) and Days 1-6.
func (r *Repository) QueryDueReviewCardsTimeline(endOfToday int64) ([]int, error) {
	var activeProfileID sql.NullString
	err := r.db.QueryRow(`SELECT active_profile_id FROM user_settings WHERE id = 1`).Scan(&activeProfileID)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("QueryDueReviewCardsTimeline: reading active_profile_id: %w", err)
	}

	activeProfileStr := ""
	if activeProfileID.Valid {
		activeProfileStr = activeProfileID.String
	}

	allowedProfiles, err := r.GetAllowedFlashcardProfileIDs(activeProfileStr)
	if err != nil {
		return nil, fmt.Errorf("QueryDueReviewCardsTimeline: reading allowed profiles: %w", err)
	}

	query := `
		SELECT
			COUNT(DISTINCT CASE WHEN fc.due_at <= ? THEN fc.id END),
			COUNT(DISTINCT CASE WHEN fc.due_at > ? AND fc.due_at <= ? THEN fc.id END),
			COUNT(DISTINCT CASE WHEN fc.due_at > ? AND fc.due_at <= ? THEN fc.id END),
			COUNT(DISTINCT CASE WHEN fc.due_at > ? AND fc.due_at <= ? THEN fc.id END),
			COUNT(DISTINCT CASE WHEN fc.due_at > ? AND fc.due_at <= ? THEN fc.id END),
			COUNT(DISTINCT CASE WHEN fc.due_at > ? AND fc.due_at <= ? THEN fc.id END),
			COUNT(DISTINCT CASE WHEN fc.due_at > ? AND fc.due_at <= ? THEN fc.id END)
		FROM fsrs_cards fc
		JOIN topics t ON t.id = fc.topic_id
		JOIN notebooks n ON (
			n.topic_id = t.id
			OR EXISTS (
				SELECT 1 FROM notebook_topics nt
				WHERE nt.notebook_id = n.id AND nt.topic_id = t.id
			)
		)
		WHERE fc.suspended = 0
		  AND fc.due_at IS NOT NULL
	`
	args := []interface{}{
		endOfToday,
		endOfToday, endOfToday + 1*86400,
		endOfToday + 1*86400, endOfToday + 2*86400,
		endOfToday + 2*86400, endOfToday + 3*86400,
		endOfToday + 3*86400, endOfToday + 4*86400,
		endOfToday + 4*86400, endOfToday + 5*86400,
		endOfToday + 5*86400, endOfToday + 6*86400,
	}
	if len(allowedProfiles) > 0 {
		query += fmt.Sprintf(` AND (n.profile_id IN (%s) OR n.profile_id IS NULL OR n.profile_id = '') `, buildInPlaceholders(len(allowedProfiles)))
		for _, p := range allowedProfiles {
			args = append(args, p)
		}
	}

	counts := make([]int, 7)
	err = r.db.QueryRow(query, args...).Scan(
		&counts[0], &counts[1], &counts[2], &counts[3], &counts[4], &counts[5], &counts[6],
	)
	if err != nil {
		return nil, fmt.Errorf("QueryDueReviewCardsTimeline: %w", err)
	}
	return counts, nil
}
