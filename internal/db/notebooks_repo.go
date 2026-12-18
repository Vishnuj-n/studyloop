package db

import (
	"database/sql"
	"fmt"
	"strings"

	"ai-tutor/internal/models"
	"ai-tutor/internal/utils"
)

// CreateNotebook saves a notebook record to the database with optional profile association.
func (r *Repository) CreateNotebook(id, title, filePath, fileType, topicID, fileHash string, pageCount int, profileID string) error {
	var topicValue interface{}
	if topicID != "" {
		validatedTopicID, err := validateID(topicID, "topic id")
		if err != nil {
			return err
		}
		topicValue = validatedTopicID
	}

	validatedID, err := validateID(id, "notebook id")
	if err != nil {
		return err
	}

	var pID interface{} = nil
	if profileID != "" {
		pID = profileID
	}

	return r.withTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`
			INSERT INTO notebooks (id, title, file_path, file_type, topic_id, file_hash, status, indexing_status, page_count, profile_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, validatedID, title, filePath, fileType, topicValue, fileHash, "uploaded", "PENDING", pageCount, pID)
		return err
	})
}

// SetNotebookFileHash stores the SHA-256 hash of a notebook's file content.
func (r *Repository) SetNotebookFileHash(notebookID, fileHash string) error {
	_, err := r.db.Exec(`UPDATE notebooks SET file_hash = ? WHERE id = ?`, fileHash, notebookID)
	return err
}

// UpdateNotebookFilePath updates the stored file path of a notebook.
func (r *Repository) UpdateNotebookFilePath(notebookID, filePath string) error {
	notebookID = strings.TrimSpace(notebookID)
	filePath = strings.TrimSpace(filePath)
	if notebookID == "" || filePath == "" {
		return fmt.Errorf("notebook id and file path are required")
	}
	_, err := r.db.Exec(`UPDATE notebooks SET file_path = ? WHERE id = ?`, filePath, notebookID)
	return err
}

// NotebookChunkInput is a chunk row used by notebook ingestion transactions.
type NotebookChunkInput struct {
	ID         string
	Text       string
	TokenCount int
	PageNum    int
	ChunkHash  string
}

// NotebookTopicIngestionGroup contains topic-scoped chunk rows for one notebook ingestion run.
type NotebookTopicIngestionGroup struct {
	TopicID string
	Chunks  []NotebookChunkInput
}

type sqlExecer interface {
	Exec(query string, args ...interface{}) (sql.Result, error)
}

func insertChunkRow(exec sqlExecer, topicID string, chunk NotebookChunkInput) error {
	hashVal := chunk.ChunkHash
	if hashVal == "" && chunk.Text != "" {
		hashVal = utils.MD5Hex(chunk.Text)
	}
	_, err := exec.Exec(`
		INSERT INTO chunks (id, topic_id, chunk_text, chunk_hash, page_num, token_count, importance_score, weakness_score)
		VALUES (?, ?, ?, ?, ?, ?, 0, 0)
	`, chunk.ID, topicID, chunk.Text, hashVal, chunk.PageNum, chunk.TokenCount)
	return err
}

// CreateChunk inserts a chunk row.
func (r *Repository) CreateChunk(id, topicID, text string, tokenCount int, pageNum int) error {
	return insertChunkRow(r.db, topicID, NotebookChunkInput{
		ID:         id,
		Text:       text,
		PageNum:    pageNum,
		TokenCount: tokenCount,
	})
}

// UpdateNotebookStatus updates the notebook ingestion status.
func (r *Repository) UpdateNotebookStatus(notebookID string, status string) error {
	result, err := r.db.Exec(`
		UPDATE notebooks
		SET status = ?
		WHERE id = ?
	`, status, notebookID)
	if err != nil {
		return err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return sql.ErrNoRows
	}

	return nil
}

// ResetInterruptedNotebookStatuses resets any notebooks stuck in 'processing' or 'analyzing'
// back to their prior stable state upon app restart (e.g. if the user abruptly closed the app).
func (r *Repository) ResetInterruptedNotebookStatuses() error {
	// If it already had chunks, it returns to 'chunked'; otherwise back to 'uploaded'
	_, err := r.db.Exec(`
		UPDATE notebooks
		SET status = CASE 
			WHEN chunk_count > 0 THEN 'chunked'
			ELSE 'uploaded'
		END
		WHERE status IN ('processing', 'analyzing')
	`)
	return err
}

// UpdateNotebookIndexingStatus updates the notebook semantic indexing status.
func (r *Repository) UpdateNotebookIndexingStatus(notebookID string, status string) error {
	result, err := r.db.Exec(`
		UPDATE notebooks
		SET indexing_status = ?
		WHERE id = ?
	`, status, notebookID)
	if err != nil {
		return err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return sql.ErrNoRows
	}

	return nil
}

// UpdateNotebookTopic updates the notebook topic link used by UI-level notebook metadata.
func (r *Repository) UpdateNotebookTopic(notebookID string, topicID string) error {
	validatedNotebookID, err := validateID(notebookID, "notebook id")
	if err != nil {
		return err
	}

	cleanedTopicID := strings.TrimSpace(topicID)
	if cleanedTopicID == "" {
		result, err := r.db.Exec(`
			UPDATE notebooks
			SET topic_id = NULL
			WHERE id = ?
		`, validatedNotebookID)
		if err != nil {
			return err
		}

		rowsAffected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rowsAffected == 0 {
			return sql.ErrNoRows
		}

		return nil
	}

	validatedTopicID, err := validateID(cleanedTopicID, "topic id")
	if err != nil {
		return err
	}

	result, err := r.db.Exec(`
		UPDATE notebooks
		SET topic_id = ?
		WHERE id = ?
	`, validatedTopicID, validatedNotebookID)
	if err != nil {
		return err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return sql.ErrNoRows
	}

	return nil
}

// UpdateNotebookTitle updates notebook display title.
func (r *Repository) UpdateNotebookTitle(notebookID string, title string) error {
	notebookID = strings.TrimSpace(notebookID)
	title = strings.TrimSpace(title)
	if notebookID == "" {
		return fmt.Errorf("notebook id is required")
	}
	if title == "" {
		return fmt.Errorf("title is required")
	}

	result, err := r.db.Exec(`
		UPDATE notebooks
		SET title = ?
		WHERE id = ?
	`, title, notebookID)
	if err != nil {
		return err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return sql.ErrNoRows
	}

	return nil
}

// EnsureNotebookTopic links a topic to a notebook if not already linked.
func (r *Repository) EnsureNotebookTopic(notebookID, topicID string) error {
	notebookID = strings.TrimSpace(notebookID)
	topicID = strings.TrimSpace(topicID)
	if notebookID == "" || topicID == "" {
		return fmt.Errorf("notebook id and topic id are required")
	}
	_, err := r.db.Exec(`
		INSERT OR IGNORE INTO notebook_topics (notebook_id, topic_id)
		VALUES (?, ?)
	`, notebookID, topicID)
	return err
}

// LinkNotebookTopics associates a set of topics with a notebook by replacing any existing links.
func (r *Repository) LinkNotebookTopics(notebookID string, topicIDs []string) error {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return fmt.Errorf("notebook id is required")
	}

	return r.withTx(func(tx *sql.Tx) error {
		// Delete existing links for this notebook
		if _, err := tx.Exec("DELETE FROM notebook_topics WHERE notebook_id = ?", notebookID); err != nil {
			return err
		}

		// Insert new links
		for _, topicID := range topicIDs {
			topicID = strings.TrimSpace(topicID)
			if topicID == "" {
				return fmt.Errorf("topic id cannot be empty")
			}
			if _, err := tx.Exec(`
				INSERT INTO notebook_topics (notebook_id, topic_id)
				VALUES (?, ?)
			`, notebookID, topicID); err != nil {
				return err
			}
		}
		return nil
	})
}

// IngestNotebookContentByTopic ingests notebook content into multiple topic buckets in one transaction.
func (r *Repository) IngestNotebookContentByTopic(notebookID string, groups []NotebookTopicIngestionGroup) error {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return fmt.Errorf("notebook id is required")
	}
	if len(groups) == 0 {
		return fmt.Errorf("at least one ingestion group is required")
	}
	normalizedGroups := make([]NotebookTopicIngestionGroup, 0, len(groups))
	for _, group := range groups {
		group.TopicID = strings.TrimSpace(group.TopicID)
		if group.TopicID == "" {
			return fmt.Errorf("topic id is required for every ingestion group")
		}
		normalizedGroups = append(normalizedGroups, group)
	}

	return r.withTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`
			UPDATE notebooks
			SET status = ?, chunk_count = 0
			WHERE id = ?
		`, "processing", notebookID); err != nil {
			return err
		}

		var chunkIDs []string
		rows, err := tx.Query(`SELECT chunk_id FROM notebook_chunks WHERE notebook_id = ?`, notebookID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid string
			if err := rows.Scan(&cid); err != nil {
				_ = rows.Close()
				return err
			}
			chunkIDs = append(chunkIDs, cid)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		if _, err := tx.Exec("DELETE FROM notebook_chunks WHERE notebook_id = ?", notebookID); err != nil {
			return err
		}

		if len(chunkIDs) > 0 {
			placeholders := make([]string, len(chunkIDs))
			args := make([]interface{}, len(chunkIDs))
			for i, cid := range chunkIDs {
				placeholders[i] = "?"
				args[i] = cid
			}
			query := fmt.Sprintf("DELETE FROM chunks WHERE id IN (%s)", strings.Join(placeholders, ","))
			if _, err := tx.Exec(query, args...); err != nil {
				return err
			}
		}

		totalChunks := 0
		for _, group := range normalizedGroups {
			for _, chunk := range group.Chunks {
				if err := insertChunkRowRepo(tx, group.TopicID, chunk); err != nil {
					return err
				}

				if err := linkNotebookChunkRowRepo(tx, notebookID, chunk); err != nil {
					return err
				}

				totalChunks++
			}
		}

		if _, err := tx.Exec(`
			UPDATE notebooks
			SET chunk_count = ?, status = ?
			WHERE id = ?
		`, totalChunks, "chunked", notebookID); err != nil {
			return err
		}
		return nil
	})
}

// GetNotebooks retrieves all notebooks, optionally filtered by topic and profile.
// When profileID is empty, returns all notebooks (backward compatible).
// When profileID is set, returns only notebooks belonging to that profile or unassigned notebooks.
func (r *Repository) GetNotebooks(topicID, profileID string) ([]models.Notebook, error) {
	query := `SELECT 
		id, title, file_path, file_type, COALESCE(topic_id, ''), COALESCE(status, 'uploaded'), 
		COALESCE(indexing_status, 'PENDING'), page_count, chunk_count, COALESCE(priority, 5), 
		exam_deadline, uploaded_at, COALESCE(profile_id, ''), COALESCE(study_status, 'dormant'),
		COALESCE(file_hash, ''),
		COALESCE(extraction_engine, 'standard'),
		COALESCE((
			SELECT MAX(COALESCE(t.external_help_required, 0))
			FROM topics t
			WHERE t.id = notebooks.topic_id
			   OR t.id IN (SELECT topic_id FROM notebook_topics WHERE notebook_id = notebooks.id)
		), 0) AS external_help_required,
		COALESCE((SELECT MIN(nc.page_num) FROM notebook_chunks nc WHERE nc.notebook_id = notebooks.id AND nc.page_num > 0), 1) AS start_page,
		COALESCE((SELECT MAX(nc.page_num) FROM notebook_chunks nc WHERE nc.notebook_id = notebooks.id AND nc.page_num > 0), notebooks.page_count, 1) AS end_page,
		COALESCE((
			SELECT COUNT(*)
			FROM fsrs_cards fc
			WHERE fc.topic_id = notebooks.topic_id
			   OR fc.topic_id IN (SELECT topic_id FROM notebook_topics WHERE notebook_id = notebooks.id)
		), 0) AS flashcard_count,
		COALESCE((
			SELECT CASE
				WHEN SUM(CASE WHEN t.end_page > 0 THEN (t.end_page - COALESCE(NULLIF(t.start_page, 0), 1) + 1) ELSE 0 END) > 0 THEN
					MIN(100, CAST(ROUND(
						COALESCE(
							SUM(
								CASE 
									WHEN COALESCE(t.current_page_cursor, 0) >= t.end_page AND t.end_page > 0 THEN (t.end_page - COALESCE(NULLIF(t.start_page, 0), 1) + 1)
									WHEN COALESCE(t.current_page_cursor, 0) > COALESCE(NULLIF(t.start_page, 0), 1) THEN (t.current_page_cursor - COALESCE(NULLIF(t.start_page, 0), 1))
									ELSE 0
								END
							) * 100.0 / SUM(CASE WHEN t.end_page > 0 THEN (t.end_page - COALESCE(NULLIF(t.start_page, 0), 1) + 1) ELSE 0 END),
							0.0
						)
					) AS INTEGER))
				ELSE
					COALESCE((
						SELECT CASE 
							WHEN COUNT(*) > 0 THEN CAST(ROUND(SUM(CASE WHEN status = 'COMPLETED' THEN 1.0 ELSE 0.0 END) * 100.0 / COUNT(*)) AS INTEGER)
							ELSE 0 
						END 
						FROM study_queue sq 
						WHERE sq.notebook_id = notebooks.id AND sq.task_type = 'READING'
					), 0)
			END
			FROM topics t
			WHERE t.id = notebooks.topic_id 
			   OR t.id IN (SELECT topic_id FROM notebook_topics WHERE notebook_id = notebooks.id)
		), 0) AS completion_percent
	FROM notebooks`
	args := []interface{}{}
	whereClause := ""

	if topicID != "" {
		if whereClause != "" {
			whereClause += " AND "
		}
		whereClause += `(topic_id = ? OR EXISTS (SELECT 1 FROM notebook_topics nt WHERE nt.notebook_id = notebooks.id AND nt.topic_id = ?))`
		args = append(args, topicID, topicID)
	}

	// Profile isolation: filter by profile if set
	if profileID != "" {
		if whereClause != "" {
			whereClause += " AND "
		}
		// Include notebooks belonging to this profile OR unassigned notebooks (NULL profile_id)
		whereClause += `(profile_id = ? OR profile_id IS NULL OR profile_id = '')`
		args = append(args, profileID)
	}

	if whereClause != "" {
		query += " WHERE " + whereClause
	}
	query += " ORDER BY uploaded_at DESC"

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = rows.Close()
	}()

	var notebooks []models.Notebook
	for rows.Next() {
		var nb models.Notebook
		if err := rows.Scan(
			&nb.ID, &nb.Title, &nb.FilePath, &nb.FileType, &nb.TopicID, &nb.Status, &nb.IndexingStatus,
			&nb.PageCount, &nb.ChunkCount, &nb.Priority, &nb.ExamDeadline, &nb.UploadedAt, &nb.ProfileID, &nb.StudyStatus,
			&nb.FileHash, &nb.ExtractionEngine, &nb.ExternalHelpRequired, &nb.StartPage, &nb.EndPage, &nb.FlashcardCount,
			&nb.CompletionPercent,
		); err != nil {
			return nil, err
		}
		notebooks = append(notebooks, nb)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return notebooks, nil
}

// GetNotebookByID retrieves a single notebook by ID
func (r *Repository) GetNotebookByID(notebookID string) (*models.Notebook, error) {
	var nb models.Notebook
	err := r.db.QueryRow(`
		SELECT 
			id, title, file_path, file_type, COALESCE(topic_id, ''), COALESCE(status, 'uploaded'), 
			COALESCE(indexing_status, 'PENDING'), page_count, chunk_count, COALESCE(priority, 5), 
			exam_deadline, uploaded_at, COALESCE(profile_id, ''), COALESCE(study_status, 'dormant'),
			COALESCE(file_hash, ''),
			COALESCE(extraction_engine, 'standard'),
			COALESCE((
				SELECT MAX(COALESCE(t.external_help_required, 0))
				FROM topics t
				WHERE t.id = notebooks.topic_id
				   OR t.id IN (SELECT topic_id FROM notebook_topics WHERE notebook_id = notebooks.id)
			), 0) AS external_help_required,
			COALESCE((SELECT MIN(nc.page_num) FROM notebook_chunks nc WHERE nc.notebook_id = notebooks.id AND nc.page_num > 0), 1) AS start_page,
			COALESCE((SELECT MAX(nc.page_num) FROM notebook_chunks nc WHERE nc.notebook_id = notebooks.id AND nc.page_num > 0), notebooks.page_count, 1) AS end_page,
			COALESCE((
				SELECT COUNT(*)
				FROM fsrs_cards fc
				WHERE fc.topic_id = notebooks.topic_id
				   OR fc.topic_id IN (SELECT topic_id FROM notebook_topics WHERE notebook_id = notebooks.id)
			), 0) AS flashcard_count
		FROM notebooks
		WHERE id = ?
	`, notebookID).Scan(
		&nb.ID, &nb.Title, &nb.FilePath, &nb.FileType, &nb.TopicID, &nb.Status, &nb.IndexingStatus,
		&nb.PageCount, &nb.ChunkCount, &nb.Priority, &nb.ExamDeadline, &nb.UploadedAt, &nb.ProfileID, &nb.StudyStatus,
		&nb.FileHash, &nb.ExtractionEngine, &nb.ExternalHelpRequired, &nb.StartPage, &nb.EndPage, &nb.FlashcardCount,
	)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &nb, nil
}

// FindNotebookByFileHash finds an existing notebook with the same file hash in the specified profile (or unassigned).
func (r *Repository) FindNotebookByFileHash(fileHash, profileID string) (*models.Notebook, error) {
	fileHash = strings.TrimSpace(fileHash)
	if fileHash == "" {
		return nil, nil
	}

	query := `
		SELECT 
			id, title, file_path, file_type, COALESCE(topic_id, ''), COALESCE(status, 'uploaded'), 
			COALESCE(indexing_status, 'PENDING'), page_count, chunk_count, COALESCE(priority, 5), 
			exam_deadline, uploaded_at, COALESCE(profile_id, ''), COALESCE(study_status, 'dormant'),
			COALESCE(file_hash, ''),
			COALESCE(extraction_engine, 'standard'),
			COALESCE((
				SELECT MAX(COALESCE(t.external_help_required, 0))
				FROM topics t
				WHERE t.id = notebooks.topic_id
				   OR t.id IN (SELECT topic_id FROM notebook_topics WHERE notebook_id = notebooks.id)
			), 0) AS external_help_required,
			COALESCE((SELECT MIN(nc.page_num) FROM notebook_chunks nc WHERE nc.notebook_id = notebooks.id AND nc.page_num > 0), 1) AS start_page,
			COALESCE((SELECT MAX(nc.page_num) FROM notebook_chunks nc WHERE nc.notebook_id = notebooks.id AND nc.page_num > 0), notebooks.page_count, 1) AS end_page
		FROM notebooks
		WHERE file_hash = ?`

	var args []interface{}
	args = append(args, fileHash)

	if profileID != "" {
		query += ` AND (profile_id = ? OR profile_id IS NULL OR profile_id = '')`
		args = append(args, profileID)
	} else {
		query += ` AND (profile_id IS NULL OR profile_id = '')`
	}
	query += ` ORDER BY uploaded_at DESC LIMIT 1`

	var nb models.Notebook
	err := r.db.QueryRow(query, args...).Scan(
		&nb.ID, &nb.Title, &nb.FilePath, &nb.FileType, &nb.TopicID, &nb.Status, &nb.IndexingStatus,
		&nb.PageCount, &nb.ChunkCount, &nb.Priority, &nb.ExamDeadline, &nb.UploadedAt, &nb.ProfileID, &nb.StudyStatus,
		&nb.FileHash, &nb.ExtractionEngine, &nb.ExternalHelpRequired, &nb.StartPage, &nb.EndPage,
	)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &nb, nil
}

// UpdateNotebookExtractionEngine updates the extraction engine field for a notebook.
func (r *Repository) UpdateNotebookExtractionEngine(notebookID, engine string) error {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return fmt.Errorf("notebook id is required")
	}
	_, err := r.db.Exec(`UPDATE notebooks SET extraction_engine = ? WHERE id = ?`, engine, notebookID)
	return err
}

// LinkChunksToNotebook associates chunks with a notebook
func (r *Repository) LinkChunksToNotebook(notebookID string, chunkIDs []string) error {
	validatedNotebookID, err := validateID(notebookID, "notebook id")
	if err != nil {
		return err
	}

	return r.withTx(func(tx *sql.Tx) error {
		for _, chunkID := range chunkIDs {
			validatedChunkID, err := validateID(chunkID, "chunk id")
			if err != nil {
				return err
			}

			id := "nb-chunk-" + validatedNotebookID + "-" + validatedChunkID // simple composite ID
			_, err = tx.Exec(`
				INSERT OR IGNORE INTO notebook_chunks (id, notebook_id, chunk_id, page_num)
				SELECT ?, ?, ?, COALESCE(page_num, 0) FROM chunks WHERE id = ?
			`, id, validatedNotebookID, validatedChunkID, validatedChunkID)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateNotebookChunkCount updates the chunk count for a notebook
func (r *Repository) UpdateNotebookChunkCount(notebookID string, count int) error {
	result, err := r.db.Exec(`
		UPDATE notebooks
		SET chunk_count = ?
		WHERE id = ?
	`, count, notebookID)
	if err != nil {
		return err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return sql.ErrNoRows
	}

	return nil
}

// UpdateNotebookPageCount updates the page count for a notebook.
func (r *Repository) UpdateNotebookPageCount(notebookID string, count int) error {
	result, err := r.db.Exec(`
		UPDATE notebooks
		SET page_count = ?
		WHERE id = ?
	`, count, notebookID)
	if err != nil {
		return err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return sql.ErrNoRows
	}

	return nil
}

// UpdateNotebookPriority updates the notebook priority
func (r *Repository) UpdateNotebookPriority(notebookID string, priority int) error {
	result, err := r.db.Exec(`
		UPDATE notebooks
		SET priority = ?
		WHERE id = ?
	`, priority, notebookID)
	if err != nil {
		return err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return sql.ErrNoRows
	}

	return nil
}

// GetNotebookSyllabusDraft retrieves the persisted syllabus draft JSON for a notebook
func (r *Repository) GetNotebookSyllabusDraft(notebookID string) (string, error) {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return "", fmt.Errorf("notebook id is required")
	}

	var draftJSON sql.NullString
	err := r.db.QueryRow(`
		SELECT syllabus_draft_json
		FROM notebooks
		WHERE id = ?
	`, notebookID).Scan(&draftJSON)

	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}

	if !draftJSON.Valid {
		return "", nil
	}

	return draftJSON.String, nil
}

// UpdateNotebookSyllabusDraft persists the syllabus draft JSON for a notebook
func (r *Repository) UpdateNotebookSyllabusDraft(notebookID, draftJSON string) error {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return fmt.Errorf("notebook id is required")
	}

	result, err := r.db.Exec(`
		UPDATE notebooks
		SET syllabus_draft_json = ?
		WHERE id = ?
	`, draftJSON, notebookID)
	if err != nil {
		return err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return sql.ErrNoRows
	}

	return nil
}

// DeleteNotebook removes a notebook and its chunk links
func (r *Repository) DeleteNotebook(notebookID string) error {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return fmt.Errorf("notebook id is required")
	}
	return r.withTx(func(tx *sql.Tx) error {
		// Delete quiz_attempts for tasks associated with this notebook
		if _, err := tx.Exec(`
			DELETE FROM quiz_attempts
			WHERE task_id IN (
				SELECT id FROM study_queue WHERE notebook_id = ?
			)
		`, notebookID); err != nil {
			return err
		}

		// Delete study_queue entries for this notebook
		if _, err := tx.Exec(`
			DELETE FROM study_queue WHERE notebook_id = ?
		`, notebookID); err != nil {
			return err
		}

		chunkIDs := make([]string, 0)
		chunkRows, err := tx.Query(`
			SELECT DISTINCT chunk_id
			FROM notebook_chunks
			WHERE notebook_id = ?
		`, notebookID)
		if err != nil {
			return err
		}

		for chunkRows.Next() {
			var chunkID string
			if scanErr := chunkRows.Scan(&chunkID); scanErr != nil {
				_ = chunkRows.Close()
				return scanErr
			}
			chunkIDs = append(chunkIDs, chunkID)
		}
		if rowsErr := chunkRows.Err(); rowsErr != nil {
			_ = chunkRows.Close()
			return rowsErr
		}
		_ = chunkRows.Close()

		hasChunkVectors, tableErr := doesTableExistTxRepo(tx, "chunk_vectors")
		if tableErr != nil {
			return tableErr
		}

		// Vector cleanup is optional. A notebook without chunks cannot have
		// vectors, and an unavailable vec0 extension must not block deleting
		// the notebook's ordinary relational data.
		if hasChunkVectors && len(chunkIDs) > 0 {
			if _, delVecErr := tx.Exec(`
				DELETE FROM chunk_vectors
				WHERE rowid IN (
					SELECT c.rowid
					FROM chunks c
					JOIN notebook_chunks nc ON nc.chunk_id = c.id
					WHERE nc.notebook_id = ?
				)
			`, notebookID); delVecErr != nil && !isVectorUnavailableError(delVecErr) {
				return delVecErr
			}
		}

		// Delete notebook_chunks entries
		if _, err := tx.Exec(`
			DELETE FROM notebook_chunks WHERE notebook_id = ?
		`, notebookID); err != nil {
			return err
		}

		// Bulk delete chunks
		if len(chunkIDs) > 0 {
			placeholders := make([]string, len(chunkIDs))
			args := make([]interface{}, len(chunkIDs))
			for i, chunkID := range chunkIDs {
				placeholders[i] = "?"
				args[i] = chunkID
			}

			query := fmt.Sprintf(`DELETE FROM chunks WHERE id IN (%s)`, strings.Join(placeholders, ","))
			if _, delChunkErr := tx.Exec(query, args...); delChunkErr != nil {
				return delChunkErr
			}
		}

		// Gather all associated topic IDs for this notebook (via notebook_topics, direct notebooks.topic_id, and generated IDs)
		topicRows, err := tx.Query(`
			SELECT topic_id FROM notebook_topics WHERE notebook_id = ?
			UNION
			SELECT topic_id FROM notebooks WHERE id = ? AND topic_id IS NOT NULL AND topic_id != ''
			UNION
			SELECT id FROM topics WHERE id LIKE ?
		`, notebookID, notebookID, "nb-"+notebookID+"-%")
		if err != nil {
			return err
		}

		associatedTopicIDs := make([]string, 0)
		for topicRows.Next() {
			var tID string
			if scanErr := topicRows.Scan(&tID); scanErr != nil {
				_ = topicRows.Close()
				return scanErr
			}
			associatedTopicIDs = append(associatedTopicIDs, tID)
		}
		if rowsErr := topicRows.Err(); rowsErr != nil {
			_ = topicRows.Close()
			return rowsErr
		}
		_ = topicRows.Close()

		// Delete notebook_topics links for this notebook first so topic exclusivity checks below
		// will accurately reflect remaining notebook associations
		if _, err := tx.Exec(`DELETE FROM notebook_topics WHERE notebook_id = ?`, notebookID); err != nil {
			return err
		}

		// Determine which associated topics are exclusive to this notebook (not linked to any OTHER notebook)
		exclusiveTopicIDs := make([]string, 0)
		for _, topicID := range associatedTopicIDs {
			var otherLinksCount int
			err := tx.QueryRow(`
				SELECT (
					(SELECT COUNT(*) FROM notebook_topics WHERE notebook_id != ? AND topic_id = ?) +
					(SELECT COUNT(*) FROM notebooks WHERE id != ? AND topic_id = ?)
				)
			`, notebookID, topicID, notebookID, topicID).Scan(&otherLinksCount)
			if err != nil {
				return err
			}
			if otherLinksCount == 0 {
				exclusiveTopicIDs = append(exclusiveTopicIDs, topicID)
			}
		}

		// Only cascade-delete review cards, review logs, and progress for topics exclusive to this notebook
		if len(exclusiveTopicIDs) > 0 {
			tPlaceholders := make([]string, len(exclusiveTopicIDs))
			tArgs := make([]interface{}, len(exclusiveTopicIDs))
			for i, tID := range exclusiveTopicIDs {
				tPlaceholders[i] = "?"
				tArgs[i] = tID
			}
			tList := strings.Join(tPlaceholders, ",")

			if _, err := tx.Exec(fmt.Sprintf(`DELETE FROM fsrs_review_log WHERE topic_id IN (%s)`, tList), tArgs...); err != nil {
				return err
			}
			if _, err := tx.Exec(fmt.Sprintf(`DELETE FROM fsrs_cards WHERE topic_id IN (%s)`, tList), tArgs...); err != nil {
				return err
			}
			if _, err := tx.Exec(fmt.Sprintf(`DELETE FROM topic_progress WHERE topic_id IN (%s)`, tList), tArgs...); err != nil {
				return err
			}
		}

		_, err = tx.Exec("DELETE FROM notebooks WHERE id = ?", notebookID)
		if err != nil {
			return err
		}

		// Only clean up topic rows if exclusive and no remaining chunks
		for _, topicID := range exclusiveTopicIDs {
			var chunkCount int
			if chunkCountErr := tx.QueryRow(`
				SELECT COUNT(*) FROM chunks WHERE topic_id = ?
			`, topicID).Scan(&chunkCount); chunkCountErr != nil {
				return chunkCountErr
			}

			if chunkCount == 0 {
				if _, delTopicErr := tx.Exec(`
					DELETE FROM topics WHERE id = ?
				`, topicID); delTopicErr != nil {
					return delTopicErr
				}
			}
		}
		return nil
	})
}

// GetNotebookTopicTree returns notebooks with their discovered topics derived from linked chunks, optionally filtered by profile.
// profileIDs is the full list of allowed profile IDs (active + inherited). When non-empty, only notebooks belonging
// to one of those profiles (or unassigned notebooks) are returned, so inherited-profile notebooks are visible for navigation.
func (r *Repository) GetNotebookTopicTree(profileIDs []string) ([]models.NotebookTopicTreeNode, error) {
	query := `
		SELECT
			n.id,
			n.title,
			COALESCE(t.id, ''),
			COALESCE(t.title, ''),
			COALESCE(t.start_page, 0),
			COALESCE(t.end_page, 0),
			COALESCE(t.status, ''),
			COALESCE(t.current_page_cursor, 0)
		FROM notebooks n
		LEFT JOIN notebook_chunks nc ON nc.notebook_id = n.id
		LEFT JOIN chunks c ON c.id = nc.chunk_id
		LEFT JOIN topics t ON t.id = c.topic_id
	`
	var args []interface{}
	if len(profileIDs) > 0 {
		placeholders := buildInPlaceholders(len(profileIDs))
		query += fmt.Sprintf(` WHERE (n.profile_id IN (%s) OR n.profile_id IS NULL OR n.profile_id = '') `, placeholders)
		for _, p := range profileIDs {
			args = append(args, p)
		}
	}
	query += ` ORDER BY n.uploaded_at DESC, t.start_page ASC, t.title ASC, t.id ASC `

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = rows.Close()
	}()

	tree := make([]models.NotebookTopicTreeNode, 0)
	notebookIndex := make(map[string]int)
	seenTopics := make(map[string]map[string]struct{})

	for rows.Next() {
		var notebookID string
		var notebookTitle string
		var topicID string
		var topicTitle string
		var startPage, endPage int
		var status string
		var cursor int

		if err := rows.Scan(&notebookID, &notebookTitle, &topicID, &topicTitle, &startPage, &endPage, &status, &cursor); err != nil {
			return nil, err
		}

		idx, exists := notebookIndex[notebookID]
		if !exists {
			tree = append(tree, models.NotebookTopicTreeNode{
				NotebookID: notebookID,
				Title:      notebookTitle,
				Topics:     []models.NotebookTopicTreeTopic{},
			})
			idx = len(tree) - 1
			notebookIndex[notebookID] = idx
			seenTopics[notebookID] = make(map[string]struct{})
		}

		if topicID == "" || topicTitle == "" {
			continue
		}

		cleanTitle := utils.CleanTopicTitle(topicTitle)
		if startPage > 0 && endPage >= startPage {
			cleanTitle = fmt.Sprintf("%s (Pages %d to %d)", cleanTitle, startPage, endPage)
		}

		if _, duplicate := seenTopics[notebookID][topicID]; duplicate {
			continue
		}

		tree[idx].Topics = append(tree[idx].Topics, models.NotebookTopicTreeTopic{
			TopicID:           topicID,
			Title:             cleanTitle,
			StartPage:         startPage,
			EndPage:           endPage,
			Status:            status,
			CurrentPageCursor: cursor,
		})
		seenTopics[notebookID][topicID] = struct{}{}
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return tree, nil
}

func insertChunkRowRepo(exec sqlExecer, topicID string, chunk NotebookChunkInput) error {
	return insertChunkRow(exec, topicID, chunk)
}

func linkNotebookChunkRowRepo(exec sqlExecer, notebookID string, chunk NotebookChunkInput) error {
	linkID := "nb-chunk-" + notebookID + "-" + chunk.ID
	_, err := exec.Exec(`
		INSERT INTO notebook_chunks (id, notebook_id, chunk_id, page_num)
		VALUES (?, ?, ?, ?)
	`, linkID, notebookID, chunk.ID, chunk.PageNum)
	return err
}

func doesTableExistTxRepo(tx *sql.Tx, tableName string) (bool, error) {
	var count int
	err := tx.QueryRow(`
		SELECT count(1)
		FROM sqlite_master
		WHERE type = 'table' AND name = ?
	`, tableName).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// GetChunksWithContextByNotebookPageRange returns structured chunks for a notebook page range.
func (r *Repository) GetChunksWithContextByNotebookPageRange(notebookID string, startPage, endPage int) ([]models.ChunkWithContext, error) {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return nil, fmt.Errorf("notebook id is required")
	}
	if startPage <= 0 || endPage <= 0 || endPage < startPage {
		return nil, fmt.Errorf("invalid page range: start=%d end=%d", startPage, endPage)
	}

	rows, err := r.db.Query(`
		SELECT c.id, nc.page_num, c.chunk_text, COALESCE(c.compressed_text, ''), COALESCE(c.compressed_token_count, 0)
		FROM notebook_chunks nc
		JOIN chunks c ON c.id = nc.chunk_id
		WHERE nc.notebook_id = ?
		  AND nc.page_num BETWEEN ? AND ?
		ORDER BY nc.page_num ASC, nc.chunk_id ASC
	`, notebookID, startPage, endPage)
	if err != nil {
		return nil, fmt.Errorf("page-range structured query failed: %w", err)
	}
	defer func() { _ = rows.Close() }()

	chunks := make([]models.ChunkWithContext, 0)
	for rows.Next() {
		var chunk models.ChunkWithContext
		if err := rows.Scan(&chunk.ChunkID, &chunk.PageNum, &chunk.Text, &chunk.CompressedText, &chunk.CompressedTokenCount); err != nil {
			return nil, fmt.Errorf("scan structured chunk: %w", err)
		}
		chunks = append(chunks, chunk)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error: %w", err)
	}
	return chunks, nil
}

// AssignNotebookToProfile sets the profile ID for a notebook.
func (r *Repository) AssignNotebookToProfile(notebookID string, profileID string) error {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return fmt.Errorf("notebook id is required")
	}
	var pID interface{} = nil
	if profileID != "" {
		pID = profileID
	}
	_, err := r.db.Exec(`
		UPDATE notebooks
		SET profile_id = ?
		WHERE id = ?
	`, pID, notebookID)
	return err
}

// UpdateNotebookStudyStatus updates the study status of a notebook ('active', 'dormant', 'completed').
func (r *Repository) UpdateNotebookStudyStatus(notebookID string, studyStatus string) error {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return fmt.Errorf("notebook id is required")
	}
	if studyStatus != "active" && studyStatus != "dormant" && studyStatus != "completed" {
		return fmt.Errorf("invalid study status: %s", studyStatus)
	}

	return r.withTx(func(tx *sql.Tx) error {
		// If activating, enforce user-configured limit of active notebooks per profile (0 = unlimited).
		if studyStatus == "active" {
			var profileID sql.NullString
			err := tx.QueryRow(`SELECT profile_id FROM notebooks WHERE id = ?`, notebookID).Scan(&profileID)
			if err != nil {
				return err
			}
			if profileID.Valid && profileID.String != "" {
				var maxActive int
				err = tx.QueryRow(`SELECT COALESCE(max_active_notebooks, 4) FROM user_settings WHERE id = 1`).Scan(&maxActive)
				if err != nil && err != sql.ErrNoRows {
					return err
				}
				if err == sql.ErrNoRows {
					maxActive = 4
				}

				if maxActive > 0 {
					var activeCount int
					err = tx.QueryRow(`
						SELECT COUNT(*) FROM notebooks
						WHERE profile_id = ? AND study_status = 'active'
					`, profileID.String).Scan(&activeCount)
					if err != nil {
						return err
					}
					if activeCount >= maxActive {
						return fmt.Errorf("profile already has the maximum limit of %d active notebooks", maxActive)
					}
				}
			}
		}

		_, err := tx.Exec(`
			UPDATE notebooks
			SET study_status = ?
			WHERE id = ?
		`, studyStatus, notebookID)
		return err
	})
}

// GetProfileRemainingWords calculates the remaining unread words across active notebooks in a profile.
func (r *Repository) GetProfileRemainingWords(profileID string) (int, error) {
	var total int
	err := r.db.QueryRow(`
		SELECT COALESCE(SUM(
			CASE
				WHEN COALESCE(t.current_page_cursor, 0) > 0 THEN
					CASE WHEN nc.page_num > t.current_page_cursor
						THEN LENGTH(c.chunk_text) - LENGTH(REPLACE(c.chunk_text, ' ', '')) + 1
						ELSE 0 END
				ELSE
					CASE WHEN nc.page_num >= COALESCE(t.start_page, 0)
						THEN LENGTH(c.chunk_text) - LENGTH(REPLACE(c.chunk_text, ' ', '')) + 1
						ELSE 0 END
			END
		), 0)
		FROM notebooks n
		JOIN notebook_chunks nc ON nc.notebook_id = n.id
		JOIN chunks c ON c.id = nc.chunk_id
		LEFT JOIN topics t ON t.id = c.topic_id
		WHERE (n.profile_id = ? OR n.profile_id IS NULL OR n.profile_id = '')
		  AND n.study_status = 'active'
	`, profileID).Scan(&total)
	if err != nil {
		return 0, err
	}
	return total, nil
}

// ResetIndexingStatus resets any notebooks with status 'INDEXING' back to 'PENDING'.
func (r *Repository) ResetIndexingStatus() error {
	_, err := r.db.Exec(`
		UPDATE notebooks
		SET indexing_status = 'PENDING'
		WHERE indexing_status = 'INDEXING'
	`)
	return err
}

// GetPendingNotebookIDs returns IDs of all notebooks with indexing_status = 'PENDING'.
func (r *Repository) GetPendingNotebookIDs() ([]string, error) {
	rows, err := r.db.Query("SELECT id FROM notebooks WHERE indexing_status = 'PENDING'")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// GetChunkEmbeddingRefsForNotebook returns embedding_ref values for all chunks in a notebook.
func (r *Repository) GetChunkEmbeddingRefsForNotebook(notebookID string) (map[string]string, error) {
	rows, err := r.db.Query(`
		SELECT c.id, COALESCE(c.embedding_ref, '')
		FROM chunks c
		JOIN notebook_chunks nc ON nc.chunk_id = c.id
		WHERE nc.notebook_id = ?
	`, notebookID)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = rows.Close()
	}()

	refs := make(map[string]string)
	for rows.Next() {
		var chunkID string
		var hash string
		if err := rows.Scan(&chunkID, &hash); err != nil {
			return nil, err
		}
		refs[chunkID] = hash
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return refs, nil
}

// GetNotebookIndexingProgress returns the number of indexed chunks, total chunks, and indexing_status.
func (r *Repository) GetNotebookIndexingProgress(notebookID string) (int, int, string, error) {
	var indexingStatus string
	err := r.db.QueryRow("SELECT COALESCE(indexing_status, 'PENDING') FROM notebooks WHERE id = ?", notebookID).Scan(&indexingStatus)
	if err != nil {
		return 0, 0, "", err
	}

	var indexedCount int
	err = r.db.QueryRow(`
		SELECT COUNT(*)
		FROM notebook_chunks nc
		JOIN chunks c ON nc.chunk_id = c.id
		WHERE nc.notebook_id = ? AND c.embedding_ref IS NOT NULL AND c.embedding_ref != ''
	`, notebookID).Scan(&indexedCount)
	if err != nil {
		return 0, 0, indexingStatus, err
	}

	var totalCount int
	err = r.db.QueryRow(`
		SELECT COUNT(*)
		FROM notebook_chunks
		WHERE notebook_id = ?
	`, notebookID).Scan(&totalCount)
	if err != nil {
		return indexedCount, 0, indexingStatus, err
	}

	return indexedCount, totalCount, indexingStatus, nil
}

// GetNotebookIDByTopic returns a notebook ID linked to the given topic ID.
func (r *Repository) GetNotebookIDByTopic(topicID string) (string, error) {
	var notebookID string
	// Check notebook_topics first. Wrap the UNION in a subquery and sort by notebook_id to guarantee deterministic ordering.
	err := r.db.QueryRow(`
		SELECT notebook_id FROM (
			SELECT notebook_id FROM notebook_topics WHERE topic_id = ?
			UNION
			SELECT id AS notebook_id FROM notebooks WHERE topic_id = ?
		)
		ORDER BY notebook_id ASC
		LIMIT 1
	`, topicID, topicID).Scan(&notebookID)
	if err != nil {
		return "", err
	}
	return notebookID, nil
}

// CountActiveNotebooksForActiveProfile returns the count of active notebooks matching the profile ID or globally active if profile ID is empty.
func (r *Repository) CountActiveNotebooksForActiveProfile(activeProfileID string) (int, error) {
	var count int
	if activeProfileID != "" {
		err := r.db.QueryRow(`
			SELECT COUNT(*) FROM notebooks 
			WHERE study_status = 'active' 
			  AND (profile_id = ? OR profile_id IS NULL OR profile_id = '')
		`, activeProfileID).Scan(&count)
		return count, err
	}
	err := r.db.QueryRow(`SELECT COUNT(*) FROM notebooks WHERE study_status = 'active'`).Scan(&count)
	return count, err
}

// CountExactActiveNotebooksForProfile returns the count of active notebooks matching the exact profile,
// treating an empty profile ID as matching NULL or empty profile_id in the database.
func (r *Repository) CountExactActiveNotebooksForProfile(profileID string) (int, error) {
	var count int
	profileID = strings.TrimSpace(profileID)
	if profileID != "" {
		err := r.db.QueryRow(`
			SELECT COUNT(*) FROM notebooks
			WHERE study_status = 'active' AND profile_id = ?
		`, profileID).Scan(&count)
		return count, err
	}
	err := r.db.QueryRow(`
		SELECT COUNT(*) FROM notebooks
		WHERE study_status = 'active' AND (profile_id IS NULL OR profile_id = '')
	`).Scan(&count)
	return count, err
}

// AnkiDeckImportInput holds all parameters for atomic Anki deck persistence.
type AnkiDeckImportInput struct {
	IsStandalone bool
	NotebookID   string
	TopicID      string
	DeckTitle    string
	FilePath     string
	FileHash     string
	ProfileID    string
	Activate     bool
	Cards        []models.Flashcard
	CardStates   map[string]models.FlashcardState
}

// PersistAnkiDeckImport atomically executes notebook, topic, status, link, and flashcard creation.
func (r *Repository) PersistAnkiDeckImport(input AnkiDeckImportInput) ([]models.Flashcard, error) {
	var createdCards []models.Flashcard
	err := r.withTx(func(tx *sql.Tx) error {
		if input.IsStandalone {
			// Standalone notebook creation
			topicTitle := input.DeckTitle
			if topicTitle == "" {
				topicTitle = "Anki Deck"
			}
			if _, err := tx.Exec(`
				INSERT INTO topics (id, title, status)
				VALUES (?, ?, 'completed')
				ON CONFLICT(id) DO UPDATE SET title = excluded.title
			`, input.TopicID, topicTitle); err != nil {
				return fmt.Errorf("failed to create topic: %w", err)
			}

			var pID interface{} = nil
			if input.ProfileID != "" {
				pID = input.ProfileID
			}

			if _, err := tx.Exec(`
				INSERT INTO notebooks (id, title, file_path, file_type, topic_id, file_hash, status, indexing_status, page_count, profile_id)
				VALUES (?, ?, ?, 'anki', ?, ?, 'ready', 'PENDING', 0, ?)
			`, input.NotebookID, topicTitle, input.FilePath, input.TopicID, input.FileHash, pID); err != nil {
				return fmt.Errorf("failed to create notebook: %w", err)
			}

			if _, err := tx.Exec(`
				INSERT INTO notebook_topics (notebook_id, topic_id)
				VALUES (?, ?)
			`, input.NotebookID, input.TopicID); err != nil {
				return fmt.Errorf("failed to link notebook topic: %w", err)
			}

			if input.Activate {
				if _, err := tx.Exec(`UPDATE notebooks SET study_status = 'active' WHERE id = ?`, input.NotebookID); err != nil {
					return fmt.Errorf("failed to set active study status: %w", err)
				}
			}
		} else {
			// Existing notebook: ensure topic exists and link
			topicTitle := input.DeckTitle
			if topicTitle == "" {
				topicTitle = "Anki Flashcards"
			}
			if _, err := tx.Exec(`
				INSERT INTO topics (id, title, status)
				VALUES (?, ?, 'reading')
				ON CONFLICT(id) DO UPDATE SET title = excluded.title
			`, input.TopicID, topicTitle); err != nil {
				return fmt.Errorf("failed to ensure topic: %w", err)
			}

			// Add link if not already linked
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO notebook_topics (notebook_id, topic_id)
				VALUES (?, ?)
			`, input.NotebookID, input.TopicID); err != nil {
				return fmt.Errorf("failed to link notebook topic: %w", err)
			}
		}

		var err error
		createdCards, _, err = r.GetOrCreateFlashcardsForTopicTx(tx, input.TopicID, input.Cards, input.CardStates)
		if err != nil {
			return fmt.Errorf("failed to persist flashcards: %w", err)
		}

		return nil
	})

	if err != nil {
		return nil, err
	}
	return createdCards, nil
}


