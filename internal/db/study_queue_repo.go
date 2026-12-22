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

	"github.com/google/uuid"
)

var (
	ErrNoPendingTasks = errors.New("no pending tasks in queue")
	ErrTaskNotPending = errors.New("task is not in PENDING status")
	ErrTaskNotActive  = errors.New("task is not in ACTIVE status")
	ErrTaskNotFound   = errors.New("task not found")
)

// InsertStudyTask inserts one task row in study_queue.
func (r *Repository) InsertStudyTask(task models.StudyQueueTask) error {
	return r.withTx(func(tx *sql.Tx) error {
		return r.InsertStudyTaskTx(tx, task)
	})
}

// InsertStudyTaskTx inserts one task row in study_queue inside an existing transaction.
func (r *Repository) InsertStudyTaskTx(tx *sql.Tx, task models.StudyQueueTask) error {
	task.ID = strings.TrimSpace(task.ID)
	task.NotebookID = strings.TrimSpace(task.NotebookID)
	task.TopicID = strings.TrimSpace(task.TopicID)
	task.PayloadJSON = strings.TrimSpace(task.PayloadJSON)
	if task.ID == "" {
		return fmt.Errorf("task id is required")
	}
	if task.NotebookID == "" {
		return fmt.Errorf("notebook id is required")
	}
	if strings.TrimSpace(string(task.TaskType)) == "" {
		return fmt.Errorf("task type is required")
	}
	if strings.TrimSpace(string(task.Status)) == "" {
		task.Status = models.StudyTaskStatusPending
	}

	_, err := tx.Exec(`
	INSERT INTO study_queue (
		id, notebook_id, topic_id, task_type, status, priority, payload_json, start_page, end_page
	) VALUES (?, ?, NULLIF(?, ''), ?, ?, ?, NULLIF(?, ''), ?, ?)
`, task.ID, task.NotebookID, task.TopicID, string(task.TaskType), string(task.Status), task.Priority, task.PayloadJSON, task.StartPage, task.EndPage)
	if err == nil {
		utils.LogQueueTaskCreated(task.ID, string(task.TaskType), task.NotebookID, task.TopicID)
	}
	return err
}

// ActivateTaskTx moves one task from PENDING to ACTIVE within a transaction.
func (r *Repository) ActivateTaskTx(tx *sql.Tx, taskID string) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return fmt.Errorf("task id is required")
	}
	var beforeStatus string
	var taskType string
	var topicID string
	var startPage int
	if err := tx.QueryRow(`
	SELECT COALESCE(status, ''), COALESCE(task_type, ''), COALESCE(topic_id, ''), COALESCE(start_page, 0)
	FROM study_queue WHERE id = ?
`, taskID).Scan(&beforeStatus, &taskType, &topicID, &startPage); err == nil {
		utils.Debugf("[QUEUE] ActivateTaskTx before update taskID=%s status=%s taskType=%s topicID=%s startPage=%d", taskID, beforeStatus, taskType, topicID, startPage)
	} else {
		utils.Warnf("[QUEUE] ActivateTaskTx before update taskID=%s statusLoadErr=%v", taskID, err)
	}
	res, err := tx.Exec(`
	UPDATE study_queue
	SET status = 'ACTIVE', activated_at = CURRENT_TIMESTAMP
	WHERE id = ? AND status = 'PENDING'
`, taskID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 1 {
		if (taskType == string(models.StudyTaskTypeReading) || taskType == string(models.StudyTaskTypeReread)) && startPage > 0 {
			if _, err := tx.Exec(`
			UPDATE study_queue
			SET current_page = ?
			WHERE id = ?
		`, startPage, taskID); err != nil {
				utils.Warnf("[QUEUE] ActivateTaskTx failed to set task current_page taskID=%s startPage=%d err=%v", taskID, startPage, err)
			}
			if topicID != "" {
				if _, err := tx.Exec(`
				UPDATE topics
				SET current_page_cursor = ?, updated_at = CURRENT_TIMESTAMP
				WHERE id = ? AND current_page_cursor < ?
			`, startPage, topicID, startPage); err != nil {
					utils.Warnf("[QUEUE] ActivateTaskTx failed to align topic page cursor taskID=%s topicID=%s startPage=%d err=%v", taskID, topicID, startPage, err)
				}
			}
		}
		utils.LogQueueTransition(taskID, taskType, string(models.StudyTaskStatusPending), string(models.StudyTaskStatusActive), "task_activated")
		return nil
	}
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM study_queue WHERE id = ?`, taskID).Scan(&exists); err != nil {
		utils.Warnf("[QUEUE] ActivateTaskTx existence check error taskID=%s err=%v", taskID, err)
		return err
	}
	if exists == 0 {
		utils.Warnf("[QUEUE] ActivateTaskTx rejected taskID=%s reason=not_found", taskID)
		return ErrTaskNotFound
	}
	utils.Warnf("[QUEUE] ActivateTaskTx rejected taskID=%s reason=not_pending status=%s", taskID, beforeStatus)
	return ErrTaskNotPending
}

// ActivateTask moves one task from PENDING to ACTIVE.
func (r *Repository) ActivateTask(taskID string) error {
	return r.withTx(func(tx *sql.Tx) error {
		return r.ActivateTaskTx(tx, taskID)
	})
}

// CompleteTaskTx marks ACTIVE task as terminal and inserts explicit follow-up tasks transactionally.
func (r *Repository) CompleteTaskTx(tx *sql.Tx, taskID string, result models.CompletionResult) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return fmt.Errorf("task id is required")
	}
	utils.Debugf("[QUEUE] CompleteTaskTx reading task completion update start taskID=%s", taskID)
	status := strings.TrimSpace(string(result.Status))
	if status == "" {
		status = string(models.StudyTaskStatusCompleted)
	}
	if status != string(models.StudyTaskStatusCompleted) && status != string(models.StudyTaskStatusFailed) {
		return fmt.Errorf("completion status must be COMPLETED or FAILED")
	}

	// Empty string preserves existing payload; non-empty string overwrites it.
	payloadVal := strings.TrimSpace(result.Payload)
	res, err := tx.Exec(`
	UPDATE study_queue
	SET status = ?, completed_at = CURRENT_TIMESTAMP,
		payload_json = CASE WHEN ? = '' THEN payload_json ELSE ? END
	WHERE id = ? AND status IN ('ACTIVE', 'RESERVED')
`, status, payloadVal, payloadVal, taskID)
	if err != nil {
		utils.Warnf("[QUEUE] CompleteTaskTx reading task completion update error taskID=%s err=%v", taskID, err)
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		utils.Warnf("[QUEUE] CompleteTaskTx reading task completion rows affected error taskID=%s err=%v", taskID, err)
		return err
	}
	if affected == 0 {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM study_queue WHERE id = ?`, taskID).Scan(&exists); err != nil {
			utils.Warnf("[QUEUE] CompleteTaskTx reading task completion existence check error taskID=%s err=%v", taskID, err)
			return err
		}
		if exists == 0 {
			utils.Warnf("[QUEUE] CompleteTaskTx reading task completion task not found taskID=%s", taskID)
			return ErrTaskNotFound
		}
		utils.Warnf("[QUEUE] CompleteTaskTx reading task completion task not active taskID=%s", taskID)
		return ErrTaskNotActive
	}
	var taskType string
	if err := tx.QueryRow(`SELECT COALESCE(task_type, '') FROM study_queue WHERE id = ?`, taskID).Scan(&taskType); err != nil {
		utils.Warnf("[QUEUE] CompleteTaskTx task_type lookup error taskID=%s err=%v", taskID, err)
		return err
	}
	utils.LogQueueTransition(taskID, taskType, "ACTIVE", status, "task_completed")

	for _, followUp := range result.FollowUps {
		followUp.ID = strings.TrimSpace(followUp.ID)
		followUp.NotebookID = strings.TrimSpace(followUp.NotebookID)
		followUp.TopicID = strings.TrimSpace(followUp.TopicID)
		followUp.PayloadJSON = strings.TrimSpace(followUp.PayloadJSON)
		if followUp.ID == "" {
			return fmt.Errorf("follow-up task id is required")
		}
		if followUp.NotebookID == "" {
			return fmt.Errorf("follow-up notebook id is required")
		}
		if strings.TrimSpace(string(followUp.TaskType)) == "" {
			return fmt.Errorf("follow-up task type is required")
		}
		if strings.TrimSpace(string(followUp.Status)) == "" {
			followUp.Status = models.StudyTaskStatusPending
		}

		if _, err := tx.Exec(`
		INSERT INTO study_queue (
			id, notebook_id, topic_id, task_type, status, priority, payload_json, start_page, end_page
		) VALUES (?, ?, NULLIF(?, ''), ?, ?, ?, NULLIF(?, ''), ?, ?)
	`, followUp.ID, followUp.NotebookID, followUp.TopicID, string(followUp.TaskType), string(followUp.Status), followUp.Priority, followUp.PayloadJSON, followUp.StartPage, followUp.EndPage); err != nil {
			utils.Warnf("[QUEUE] CompleteTaskTx follow-up insertion error taskID=%s followUpID=%s err=%v", taskID, followUp.ID, err)
			return err
		}
		utils.Warnf("[FLASHCARD_PIPELINE] queue_insertion source=completion_followup parentTaskID=%s followUpID=%s taskType=%s notebookID=%s topicID=%s", taskID, followUp.ID, followUp.TaskType, followUp.NotebookID, followUp.TopicID)
		utils.LogQueueTaskCreated(followUp.ID, string(followUp.TaskType), followUp.NotebookID, followUp.TopicID)
	}

	return nil
}

// UpdateTaskEndPage updates the end_page of an active reading task (e.g. for split sessions).
func (r *Repository) UpdateTaskEndPage(taskID string, endPage int) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return fmt.Errorf("task id is required")
	}
	res, err := r.db.Exec(`UPDATE study_queue SET end_page = ? WHERE id = ? AND status = 'ACTIVE'`, endPage, taskID)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrTaskNotActive
	}
	return nil
}

// CompleteTask marks ACTIVE task as terminal and inserts explicit follow-up tasks transactionally.
func (r *Repository) CompleteTask(taskID string, result models.CompletionResult) error {
	utils.Warnf("[QUEUE] CompleteTask transaction start taskID=%s", strings.TrimSpace(taskID))
	err := r.withTx(func(tx *sql.Tx) error {
		if err := r.CompleteTaskTx(tx, taskID, result); err != nil {
			utils.Warnf("[QUEUE] CompleteTask transaction error taskID=%s err=%v", strings.TrimSpace(taskID), err)
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	utils.Warnf("[QUEUE] CompleteTask tx commit success taskID=%s", strings.TrimSpace(taskID))
	return nil
}

// SkipReadingTask marks a READING task as SKIPPED and advances the topic's
// current_page_cursor to task.EndPage so EnsurePendingReadingTaskForNotebook
// does not re-seed the identical session on the next queue replenishment.
func (r *Repository) SkipReadingTask(taskID string) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return fmt.Errorf("task id is required")
	}
	return r.withTx(func(tx *sql.Tx) error {
		var topicID string
		var endPage int
		err := tx.QueryRow(`
		SELECT COALESCE(topic_id,''), COALESCE(end_page,0)
		FROM study_queue WHERE id = ? AND task_type IN ('READING', 'REREAD')
	`, taskID).Scan(&topicID, &endPage)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTaskNotFound
		}
		if err != nil {
			return fmt.Errorf("SkipReadingTask query: %w", err)
		}
		res, err := tx.Exec(`
		UPDATE study_queue SET status = 'SKIPPED', completed_at = CURRENT_TIMESTAMP
		WHERE id = ? AND status IN ('PENDING','ACTIVE') AND task_type IN ('READING', 'REREAD')
	`, taskID)
		if err != nil {
			return fmt.Errorf("SkipReadingTask: status update failed: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("SkipReadingTask: check affected rows failed: %w", err)
		}
		if affected == 0 {
			return fmt.Errorf("SkipReadingTask: zero rows affected for task %s", taskID)
		}
		if topicID != "" && endPage > 0 {
			if _, err := tx.Exec(`
			UPDATE topics SET current_page_cursor = MAX(COALESCE(current_page_cursor,0), ?)
			WHERE id = ?
		`, endPage, topicID); err != nil {
				return fmt.Errorf("SkipReadingTask: cursor advance failed: %w", err)
			}
		}
		utils.Warnf("[QUEUE] SkipReadingTask taskID=%s topicID=%s cursorAdvancedTo=%d", taskID, topicID, endPage)
		return nil
	})
}

// PersistReadingProgress persists page progress directly to study_queue.current_page and topics.current_page_cursor.
// Used in trust-based completion model where user decides when reading is complete.
func (r *Repository) PersistReadingProgress(taskID string, finalPage int) (bool, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return false, fmt.Errorf("task id is required")
	}

	var reachedEnd bool
	err := r.withTx(func(tx *sql.Tx) error {
		var startPage, endPage int
		var topicID string
		err := tx.QueryRow(`
		SELECT COALESCE(start_page, 0), COALESCE(end_page, 0), COALESCE(topic_id, '')
		FROM study_queue
		WHERE id = ?
	`, taskID).Scan(&startPage, &endPage, &topicID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTaskNotFound
		}
		if err != nil {
			return err
		}

		reachedEnd = finalPage >= endPage
		if finalPage < startPage {
			finalPage = startPage
		}
		if finalPage > endPage {
			finalPage = endPage
		}

		if _, err := tx.Exec(`
		UPDATE study_queue
		SET current_page = ?
		WHERE id = ?
	`, finalPage, taskID); err != nil {
			return err
		}
		if topicID != "" {
			_, err = tx.Exec(`
			UPDATE topics
			SET current_page_cursor = ?,
				updated_at = CURRENT_TIMESTAMP
			WHERE id = ? AND current_page_cursor < ?
		`, finalPage, topicID, finalPage)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}

	return reachedEnd, nil
}

// CompleteReadingWithGeneratedQuiz completes an ACTIVE reader-compatible task and inserts a QUIZ follow-up with payload.
func (r *Repository) CompleteReadingWithGeneratedQuiz(taskID string, quizPayload models.QuizTaskPayload) (string, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return "", fmt.Errorf("task id is required")
	}
	if len(quizPayload.Questions) == 0 && quizPayload.Mode != "examiner_only" {
		return "", fmt.Errorf("quiz payload must include questions")
	}
	if quizPayload.PassingScore <= 0 {
		quizPayload.PassingScore = 70
	}
	payloadBytes, err := json.Marshal(quizPayload)
	if err != nil {
		return "", fmt.Errorf("failed to marshal quiz payload: %w", err)
	}

	type completionSeed struct {
		ID         string
		NotebookID string
		TopicID    string
		StartPage  int
		EndPage    int
	}
	seed := completionSeed{}
	var currentPage int
	var status string

	err = r.db.QueryRow(`
	SELECT
		sq.id,
		sq.notebook_id,
		COALESCE(sq.topic_id, ''),
		COALESCE(sq.start_page, 0),
		COALESCE(sq.end_page, 0),
		sq.status,
		COALESCE(t.current_page_cursor, COALESCE(sq.start_page, 0))
	FROM study_queue sq
	LEFT JOIN topics t ON t.id = sq.topic_id
	WHERE sq.id = ? AND sq.task_type IN ('READING', 'REREAD')
`, taskID).Scan(
		&seed.ID,
		&seed.NotebookID,
		&seed.TopicID,
		&seed.StartPage,
		&seed.EndPage,
		&status,
		&currentPage,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrTaskNotFound
	}
	if err != nil {
		return "", err
	}
	if status != string(models.StudyTaskStatusActive) && status != string(models.StudyTaskStatusReserved) {
		return "", ErrTaskNotActive
	}

	quizTaskID := uuid.NewString()
	err = r.withTx(func(tx *sql.Tx) error {
		// Update topics.current_page_cursor to task end_page upon completion.
		// Completion is authoritative for the assigned reading window, so cursor must
		// advance to at least end_page to prevent scheduler rematerializing the same window.
		if seed.TopicID != "" {
			cursorAfterCompletion := currentPage
			if seed.EndPage > cursorAfterCompletion {
				cursorAfterCompletion = seed.EndPage
			}
			_, err = tx.Exec(`
			UPDATE topics
			SET current_page_cursor = ?,
				updated_at = CURRENT_TIMESTAMP
			WHERE id = ? AND current_page_cursor < ?
		`, cursorAfterCompletion, seed.TopicID, cursorAfterCompletion)
			if err != nil {
				return fmt.Errorf("failed to synchronize topic cursor: %w", err)
			}
		}

		err = r.CompleteTaskTx(tx, seed.ID, models.CompletionResult{
			Status: models.StudyTaskStatusCompleted,
			FollowUps: []models.StudyQueueTask{
				{
					ID:          quizTaskID,
					NotebookID:  seed.NotebookID,
					TopicID:     seed.TopicID,
					TaskType:    models.StudyTaskTypeQuiz,
					Status:      models.StudyTaskStatusPending,
					Priority:    0,
					PayloadJSON: string(payloadBytes),
					StartPage:   seed.StartPage,
					EndPage:     seed.EndPage,
				},
			},
		})
		if err != nil {
			return err
		}
		return nil
	})

	if err != nil {
		return "", err
	}
	return quizTaskID, nil
}

// SaveQuizAttemptTx saves one quiz attempt record transactionally.
func (r *Repository) SaveQuizAttemptTx(tx *sql.Tx, attempt models.QuizAttemptRecord) error {
	attempt.ID = strings.TrimSpace(attempt.ID)
	attempt.TaskID = strings.TrimSpace(attempt.TaskID)
	attempt.AnswersJSON = strings.TrimSpace(attempt.AnswersJSON)
	if attempt.ID == "" {
		return fmt.Errorf("attempt id is required")
	}
	if attempt.TaskID == "" {
		return fmt.Errorf("task id is required")
	}
	if attempt.AnswersJSON == "" {
		return fmt.Errorf("answers json is required")
	}
	if attempt.CompletedAt <= 0 {
		return fmt.Errorf("completed at is required")
	}
	if tx == nil {
		return fmt.Errorf("nil tx passed to SaveQuizAttemptTx")
	}
	_, err := tx.Exec(`
	INSERT INTO quiz_attempts (id, task_id, score, passed, answers_json, feedback, reflection_text, reflection_feedback, completed_at)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
`, attempt.ID, attempt.TaskID, attempt.Score, boolToInt(attempt.Passed), attempt.AnswersJSON, attempt.Feedback, attempt.ReflectionText, attempt.ReflectionFeedback, attempt.CompletedAt)
	return err
}

// InsertMilestoneExamTask inserts a MILESTONE_EXAM task into the queue.
func (r *Repository) InsertMilestoneExamTask(notebookID string, payload models.MilestoneExamPayload) error {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return fmt.Errorf("notebook ID is required")
	}
	if len(payload.Quizzes) == 0 {
		return fmt.Errorf("milestone exam payload must include quizzes")
	}

	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal milestone exam payload: %w", err)
	}

	task := models.StudyQueueTask{
		ID:          uuid.NewString(),
		NotebookID:  notebookID,
		TaskType:    models.StudyTaskTypeMilestoneExam,
		Status:      models.StudyTaskStatusPending,
		Priority:    0,
		PayloadJSON: string(payloadJSON),
	}
	return r.InsertStudyTask(task)
}

// InsertMilestoneExamTaskIfMissing checks representativeAttemptID and inserts a milestone exam task atomically if missing.
func (r *Repository) InsertMilestoneExamTaskIfMissing(notebookID, representativeAttemptID string, payload models.MilestoneExamPayload) (bool, error) {
	notebookID = strings.TrimSpace(notebookID)
	representativeAttemptID = strings.TrimSpace(representativeAttemptID)
	if notebookID == "" {
		return false, fmt.Errorf("notebook ID is required")
	}
	if representativeAttemptID == "" {
		return false, fmt.Errorf("attempt ID is required")
	}
	if len(payload.Quizzes) == 0 {
		return false, fmt.Errorf("milestone exam payload must include quizzes")
	}

	var inserted bool
	err := r.withTx(func(tx *sql.Tx) error {
		rows, err := tx.Query(`
		SELECT COALESCE(payload_json, '')
		FROM study_queue
		WHERE notebook_id = ?
			AND task_type = 'MILESTONE_EXAM'
	`, notebookID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		for rows.Next() {
			var payloadJSON string
			if err := rows.Scan(&payloadJSON); err != nil {
				return err
			}
			if payloadJSON == "" {
				continue
			}
			var existingPayload models.MilestoneExamPayload
			if err := json.Unmarshal([]byte(payloadJSON), &existingPayload); err != nil {
				return err
			}
			if _, ok := existingPayload.Quizzes[representativeAttemptID]; ok {
				return nil
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		_ = rows.Close()

		payloadJSON, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("failed to marshal milestone exam payload: %w", err)
		}

		task := models.StudyQueueTask{
			ID:          uuid.NewString(),
			NotebookID:  notebookID,
			TaskType:    models.StudyTaskTypeMilestoneExam,
			Status:      models.StudyTaskStatusPending,
			Priority:    0,
			PayloadJSON: string(payloadJSON),
		}
		if err := r.InsertStudyTaskTx(tx, task); err != nil {
			return err
		}
		inserted = true
		return nil
	})
	return inserted, err
}

// EnsurePendingFlashcardGenerateTask inserts a new FLASHCARD_GENERATE task if none exists in PENDING or ACTIVE status for the topic.
func (r *Repository) EnsurePendingFlashcardGenerateTask(notebookID, topicID string, startPage, endPage int, title string) error {
	notebookID = strings.TrimSpace(notebookID)
	topicID = strings.TrimSpace(topicID)
	if notebookID == "" {
		return fmt.Errorf("notebook ID is required")
	}

	return r.withTx(func(tx *sql.Tx) error {
		var count int
		var err error
		if topicID == "" {
			err = tx.QueryRow(`
			SELECT COUNT(*) FROM study_queue
			WHERE task_type = 'FLASHCARD_GENERATE' AND notebook_id = ? AND (topic_id IS NULL OR topic_id = '') AND status IN ('PENDING', 'ACTIVE')
		`, notebookID).Scan(&count)
		} else {
			err = tx.QueryRow(`
			SELECT COUNT(*) FROM study_queue
			WHERE task_type = 'FLASHCARD_GENERATE' AND topic_id = ? AND status IN ('PENDING', 'ACTIVE')
		`, topicID).Scan(&count)
		}
		if err != nil {
			return err
		}
		if count > 0 {
			return nil // Already exists
		}

		task := models.StudyQueueTask{
			ID:         uuid.NewString(),
			NotebookID: notebookID,
			TopicID:    topicID,
			TaskType:   models.StudyTaskTypeFlashcardGenerate,
			Status:     models.StudyTaskStatusPending,
			Priority:   0,
			Title:      title,
			StartPage:  startPage,
			EndPage:    endPage,
		}
		return r.InsertStudyTaskTx(tx, task)
	})
}

// ResolveFlashcardGenerateTasksForTopic marks all pending/active FLASHCARD_GENERATE tasks for a topic as COMPLETED.
func (r *Repository) ResolveFlashcardGenerateTasksForTopic(topicID string) error {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		// ponytail: topic-less tasks are notebook-scoped or global; resolving without a topicID is a no-op to avoid cross-notebook mutation.
		return nil
	}
	return r.withTx(func(tx *sql.Tx) error {
		rows, err := tx.Query(`
		SELECT id, status FROM study_queue
		WHERE task_type = 'FLASHCARD_GENERATE' AND topic_id = ? AND status IN ('PENDING', 'ACTIVE')
	`, topicID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		type taskInfo struct {
			id     string
			status string
		}
		var tasks []taskInfo
		for rows.Next() {
			var t taskInfo
			if err := rows.Scan(&t.id, &t.status); err != nil {
				return err
			}
			tasks = append(tasks, t)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		for _, t := range tasks {
			if t.status == string(models.StudyTaskStatusPending) {
				if err := r.ActivateTaskTx(tx, t.id); err != nil {
					return err
				}
			}

			if err := r.CompleteTaskTx(tx, t.id, models.CompletionResult{
				Status: models.StudyTaskStatusCompleted,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// EnsurePendingReadingTaskForNotebook ensures at least one PENDING/ACTIVE READING task exists in study_queue for an active notebook.
func (r *Repository) EnsurePendingReadingTaskForNotebook(notebookID string, targetSessionWords int, maxSessionWords ...int) error {
	return r.ensurePendingReadingTaskForNotebookInternal(notebookID, targetSessionWords, false, maxSessionWords...)
}

// ForceSeedPendingReadingTaskForNotebook seeds a pending reading task ignoring pending/active QUIZ tasks (e.g. when user chooses to defer the quiz and continue reading).
func (r *Repository) ForceSeedPendingReadingTaskForNotebook(notebookID string, targetSessionWords int, maxSessionWords ...int) error {
	return r.ensurePendingReadingTaskForNotebookInternal(notebookID, targetSessionWords, true, maxSessionWords...)
}

func (r *Repository) ensurePendingReadingTaskForNotebookInternal(notebookID string, targetSessionWords int, allowDeferredQuiz bool, maxSessionWords ...int) error {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return fmt.Errorf("notebook id is required")
	}

	if targetSessionWords <= 0 {
		return fmt.Errorf("targetSessionWords must be greater than 0, got %d", targetSessionWords)
	}

	maxWordsCeiling := 0
	if len(maxSessionWords) > 0 && maxSessionWords[0] > 0 {
		maxWordsCeiling = maxSessionWords[0]
	}

	return r.withTx(func(tx *sql.Tx) error {
		var count int
		var err error
		if allowDeferredQuiz {
			err = tx.QueryRow(`
			SELECT COUNT(*) FROM study_queue
			WHERE notebook_id = ? 
				AND task_type IN ('READING', 'REREAD')
				AND status IN ('PENDING', 'ACTIVE')
		`, notebookID).Scan(&count)
		} else {
			err = tx.QueryRow(`
			SELECT COUNT(*) FROM study_queue
			WHERE notebook_id = ? 
				AND task_type IN ('READING', 'REREAD', 'QUIZ', 'MILESTONE_EXAM', 'SOCRATIC_REMEDIAL', 'FLASHCARD_GENERATE')
				AND status IN ('PENDING', 'ACTIVE')
		`, notebookID).Scan(&count)
		}
		if err != nil {
			return err
		}
		if count > 0 {
			return nil // Reading task already exists in queue
		}

		var topicID, topicTitle, notebookTitle string
		var topicStartPage, topicEndPage, topicCursorPage int
		err = tx.QueryRow(`
		SELECT
			t.id,
			COALESCE(t.title, ''),
			COALESCE(n.title, ''),
			COALESCE(NULLIF(t.start_page, 0), 1),
			COALESCE(NULLIF(t.end_page, 0), 1),
			COALESCE(t.current_page_cursor, 0)
		FROM topics t
		JOIN notebook_topics nt ON t.id = nt.topic_id
		JOIN notebooks n ON n.id = nt.notebook_id
		WHERE nt.notebook_id = ?
			AND COALESCE(t.status, 'unseen') != 'completed'
			AND (COALESCE(t.end_page, 0) = 0 OR COALESCE(t.current_page_cursor, 0) < COALESCE(t.end_page, 0))
		ORDER BY t.start_page ASC, t.id ASC
		LIMIT 1
	`, notebookID).Scan(&topicID, &topicTitle, &notebookTitle, &topicStartPage, &topicEndPage, &topicCursorPage)
		if errors.Is(err, sql.ErrNoRows) {
			return nil // No uncompleted topics found
		}
		if err != nil {
			return err
		}

		// Calculate soft-capped page window based on targetSessionWords
		topicCursor := models.ReadingTopicCursor{
			ID:                topicID,
			Title:             topicTitle,
			StartPage:         topicStartPage,
			EndPage:           topicEndPage,
			CurrentPageCursor: topicCursorPage,
			NotebookID:        notebookID,
		}

		var queryErr error
		startPage, endPage, ok, wordMap := ResolvePageWindow(topicCursor, targetSessionWords, func(tID string, sp int, ep int) (map[int]int, error) {
			query := `
			SELECT page_num, COALESCE(token_count, 0), COALESCE(chunk_text, '')
			FROM chunks
			WHERE topic_id = ? AND page_num BETWEEN ? AND ?
			ORDER BY page_num
		`
			rows, qErr := tx.Query(query, tID, sp, ep)
			if qErr != nil {
				queryErr = qErr
				return nil, qErr
			}
			defer func() { _ = rows.Close() }()

			wMap := make(map[int]int)
			for rows.Next() {
				var pNum, tCount int
				var cText string
				if sErr := rows.Scan(&pNum, &tCount, &cText); sErr == nil {
					if tCount <= 0 {
						tCount = utf8.RuneCountInString(cText) / 4
					}
					wMap[pNum] += tCount
				}
			}
			if rErr := rows.Err(); rErr != nil {
				queryErr = rErr
				return nil, rErr
			}
			return wMap, nil
		})
		if queryErr != nil {
			return queryErr
		}

		if !ok {
			startPage = topicStartPage
			endPage = topicEndPage
		} else {
			// Calculate current total word count for startPage..endPage using wordMap
			var currentWords int
			for p := startPage; p <= endPage; p++ {
				pWords := wordMap[p]
				if pWords <= 0 {
					pWords = FallbackWordsPerPage
				}
				currentWords += pWords
			}

			// Semantic extension: check up to +3 additional pages
			const maxExtensionPages = 3
			const minSimilarityThreshold = 0.85
			const minExtensionPageWords = 50
			maxTotalWords := maxWordsCeiling
			if maxTotalWords < targetSessionWords {
				maxTotalWords = targetSessionWords + int(float64(targetSessionWords)*0.5)
			}

			baseEndPage := endPage
			stopReason := "max_pages"
			for ext := 1; ext <= maxExtensionPages; ext++ {
				nextPage := endPage + 1
				if nextPage > topicEndPage {
					stopReason = "topic_end"
					break
				}

				// Get word count for nextPage from wordMap
				nextPageWords := wordMap[nextPage]
				if nextPageWords <= 0 {
					nextPageWords = FallbackWordsPerPage
				}
				if wordMap[nextPage] > 0 && wordMap[nextPage] < minExtensionPageWords {
					stopReason = "sparse_page"
					break
				}

				if currentWords+nextPageWords > maxTotalWords {
					stopReason = "word_limit"
					break
				}

				sim, simErr := r.GetPageBoundaryCosineSimilarityTx(tx, topicID, endPage, nextPage)
				if simErr != nil {
					utils.Warnf("[SEMANTIC_EXTENSION] GetPageBoundaryCosineSimilarityTx failed topicID=%s pageA=%d pageB=%d: %v", topicID, endPage, nextPage, simErr)
					stopReason = "query_err"
					break
				}
				if sim < minSimilarityThreshold {
					stopReason = fmt.Sprintf("similarity_low(%.2f)", sim)
					break
				}

				// Absorbed! Extend endPage
				endPage = nextPage
				currentWords += nextPageWords
			}

			if endPage > baseEndPage {
				utils.Warnf("[SEMANTIC_EXTENSION] absorbed=%d topicID=%q range=%d-%d words=%d maxCeiling=%d reason=%s", endPage-baseEndPage, topicID, startPage, endPage, currentWords, maxTotalWords, stopReason)
			} else {
				utils.Warnf("[SEMANTIC_EXTENSION] absorbed=0 topicID=%q endPage=%d words=%d maxCeiling=%d reason=%s", topicID, baseEndPage, currentWords, maxTotalWords, stopReason)
			}
		}

		taskID := fmt.Sprintf("task-read-%s-%s", notebookID, topicID)
		var idExists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM study_queue WHERE id = ?`, taskID).Scan(&idExists); err == nil && idExists > 0 {
			taskID = fmt.Sprintf("task-read-%s-%s-%d", notebookID, topicID, time.Now().UnixNano())
		}
		task := models.StudyQueueTask{
			ID:         taskID,
			NotebookID: notebookID,
			TopicID:    topicID,
			TaskType:   models.StudyTaskTypeReading,
			Status:     models.StudyTaskStatusPending,
			Priority:   1,
			StartPage:  startPage,
			EndPage:    endPage,
		}
		assignTaskTitle(&task, topicTitle, notebookTitle)
		return r.InsertStudyTaskTx(tx, task)
	})
}

// ReconcileReadingTasksForNotebook refreshes cached topic/page metadata after
// syllabus confirmation. Pending orphan tasks are removed so the normal queue
// seeding path can create tasks from the new bookmark-defined syllabus.
func (r *Repository) ReconcileReadingTasksForNotebook(notebookID string) error {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return fmt.Errorf("notebook id is required")
	}
	return r.withTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`
		UPDATE study_queue
		SET start_page = CASE WHEN start_page IS NULL OR start_page <= 0 THEN COALESCE((SELECT start_page FROM topics WHERE id = study_queue.topic_id), 0) ELSE start_page END,
			end_page = CASE WHEN end_page IS NULL OR end_page <= 0 THEN COALESCE((SELECT end_page FROM topics WHERE id = study_queue.topic_id), 0) ELSE end_page END
		WHERE notebook_id = ?
			AND task_type IN ('READING', 'REREAD')
			AND status IN ('PENDING', 'ACTIVE')
			AND EXISTS (
			SELECT 1 FROM notebook_topics nt
			WHERE nt.notebook_id = study_queue.notebook_id
				AND nt.topic_id = study_queue.topic_id
			)
	`, notebookID); err != nil {
			return err
		}
		_, err := tx.Exec(`
		DELETE FROM study_queue
		WHERE notebook_id = ?
			AND task_type IN ('READING', 'REREAD')
			AND status = 'PENDING'
			AND NOT EXISTS (
			SELECT 1 FROM notebook_topics nt
			WHERE nt.notebook_id = study_queue.notebook_id
				AND nt.topic_id = study_queue.topic_id
			)
	`, notebookID)
		return err
	})
}

// EnsurePendingReadingTasksForActiveNotebooks ensures all active notebooks for a profile have at least one PENDING/ACTIVE task.
func (r *Repository) EnsurePendingReadingTasksForActiveNotebooks(activeProfileID string) error {
	settings, err := r.GetUserSettings()
	if err != nil {
		return fmt.Errorf("failed to load user settings for reading tasks: %w", err)
	}
	if settings == nil || settings.TargetSessionWords <= 0 {
		return fmt.Errorf("invalid target_session_words in user settings")
	}
	targetWords := settings.TargetSessionWords
	minWords := settings.MinSessionWords

	rows, err := r.db.Query(`
	SELECT n.id FROM notebooks n
	WHERE n.study_status = 'active'
		AND n.status = 'chunked'
		AND (? = '' OR n.profile_id = ? OR n.profile_id IS NULL OR n.profile_id = '')
		AND NOT EXISTS (
		SELECT 1 FROM study_queue sq
		WHERE sq.notebook_id = n.id
			AND sq.task_type IN ('READING', 'REREAD', 'QUIZ', 'MILESTONE_EXAM', 'SOCRATIC_REMEDIAL', 'FLASHCARD_GENERATE')
			AND sq.status IN ('PENDING', 'ACTIVE')
		)
`, activeProfileID, activeProfileID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	var notebookIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		notebookIDs = append(notebookIDs, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, nID := range notebookIDs {
		if err := r.EnsurePendingReadingTaskForNotebook(nID, targetWords, minWords); err != nil {
			utils.Warnf("[QUEUE] failed to ensure reading task for active notebook %s: %v", nID, err)
		}
	}
	return nil
}

// ReserveTask updates a task status from ACTIVE to RESERVED.
func (r *Repository) ReserveTask(taskID string) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return fmt.Errorf("task id is required")
	}
	return r.withTx(func(tx *sql.Tx) error {
		var status string
		err := tx.QueryRow(`SELECT COALESCE(status, '') FROM study_queue WHERE id = ?`, taskID).Scan(&status)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrTaskNotFound
			}
			return err
		}
		if status != string(models.StudyTaskStatusActive) {
			return fmt.Errorf("task %s cannot be reserved because it is in status %s (expected ACTIVE)", taskID, status)
		}

		_, err = tx.Exec(`UPDATE study_queue SET status = ? WHERE id = ?`, models.StudyTaskStatusReserved, taskID)
		return err
	})
}

// RevertTaskReservation reverts a task status from RESERVED to ACTIVE.
func (r *Repository) RevertTaskReservation(taskID string) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return fmt.Errorf("task id is required")
	}
	return r.withTx(func(tx *sql.Tx) error {
		var status string
		err := tx.QueryRow(`SELECT COALESCE(status, '') FROM study_queue WHERE id = ?`, taskID).Scan(&status)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrTaskNotFound
			}
			return err
		}
		if status != string(models.StudyTaskStatusReserved) {
			return fmt.Errorf("task %s is not reserved (status: %s)", taskID, status)
		}

		_, err = tx.Exec(`UPDATE study_queue SET status = ? WHERE id = ?`, models.StudyTaskStatusActive, taskID)
		return err
	})
}

// RecoverReservedTasks reverts any study_queue tasks left in RESERVED status after an unexpected exit back to ACTIVE.
func (r *Repository) RecoverReservedTasks() (int64, error) {
	res, err := r.db.Exec(`
		UPDATE study_queue
		SET status = ?
		WHERE status = ?
	`, models.StudyTaskStatusActive, models.StudyTaskStatusReserved)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// GetRereadAttemptCount returns the retry/reread count for a given topic.
func (r *Repository) GetRereadAttemptCount(topicID string) (int, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return 0, fmt.Errorf("topic id is required")
	}

	var count int
	err := r.db.QueryRow(`
	SELECT COALESCE(attempt_count, 0)
	FROM reread_attempts
	WHERE topic_id = ?
`, topicID).Scan(&count)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return count, nil
}

// IncrementRereadAttemptCountTx increments the retry/reread count for a topic within a transaction.
func (r *Repository) IncrementRereadAttemptCountTx(tx *sql.Tx, topicID string) (int, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return 0, fmt.Errorf("topic id is required")
	}

	var count int
	if err := tx.QueryRow(`
	INSERT INTO reread_attempts (topic_id, attempt_count, last_attempt_at)
	VALUES (?, 1, CURRENT_TIMESTAMP)
	ON CONFLICT(topic_id) DO UPDATE
	SET attempt_count = reread_attempts.attempt_count + 1,
		last_attempt_at = CURRENT_TIMESTAMP
	RETURNING attempt_count
`, topicID).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// ResetRereadAttemptCountTx resets the retry/reread count for a topic within a transaction.
func (r *Repository) ResetRereadAttemptCountTx(tx *sql.Tx, topicID string) error {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return fmt.Errorf("topic id is required")
	}

	_, err := tx.Exec(`
	INSERT INTO reread_attempts (topic_id, attempt_count, last_attempt_at)
	VALUES (?, 0, CURRENT_TIMESTAMP)
	ON CONFLICT(topic_id) DO UPDATE
	SET attempt_count = 0,
		last_attempt_at = CURRENT_TIMESTAMP
`, topicID)
	return err
}

type QuizAttemptWithPayload struct {
	ID           string
	Score        int
	Passed       bool
	AnswersJSON  string
	CompletedAt  int64
	QuizPayload  string
	PassingScore int
}

func scanQuizAttemptsWithPayload(rows *sql.Rows) ([]QuizAttemptWithPayload, error) {
	var attempts []QuizAttemptWithPayload
	for rows.Next() {
		var attempt QuizAttemptWithPayload
		if err := rows.Scan(
			&attempt.ID,
			&attempt.Score,
			&attempt.Passed,
			&attempt.AnswersJSON,
			&attempt.CompletedAt,
			&attempt.QuizPayload,
		); err != nil {
			return nil, err
		}

		var payload models.QuizTaskPayload
		if err := json.Unmarshal([]byte(attempt.QuizPayload), &payload); err == nil && payload.PassingScore > 0 {
			attempt.PassingScore = payload.PassingScore
		} else {
			attempt.PassingScore = 70
		}

		attempts = append(attempts, attempt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return attempts, nil
}

// readActiveProfileID fetches only the active_profile_id from user_settings.
func (r *Repository) readActiveProfileID() (string, error) {
	var activeProfileID sql.NullString
	if err := r.db.QueryRow(`
	SELECT COALESCE(active_profile_id, '') FROM user_settings WHERE id = 1
`).Scan(&activeProfileID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("reading user_settings: %w", err)
	}
	if activeProfileID.Valid {
		return activeProfileID.String, nil
	}
	return "", nil
}

// assignTaskTitle sets task.Title based on task type and available topic/notebook titles.
func assignTaskTitle(task *models.StudyQueueTask, topicTitle, notebookTitle string) {
	if task.TaskType == models.StudyTaskTypeFlashcardReview {
		task.Title = notebookTitle
	} else if topicTitle != "" {
		task.Title = topicTitle
	} else if notebookTitle != "" {
		task.Title = notebookTitle
	} else {
		task.Title = "Task"
	}
}

func parseSQLiteTimestamp(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.UTC); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
}
