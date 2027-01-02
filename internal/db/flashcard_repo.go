package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"ai-tutor/internal/models"
)

// CreateFlashcards stores a new set of flashcards for one topic.
// Used by: app_contract_test.go (test-only coverage, production code path utilizes GetOrCreateFlashcardsForTopic)
func (r *Repository) CreateFlashcards(topicID string, cards []models.Flashcard, states map[string]models.FlashcardState) error {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return fmt.Errorf("topic id is required")
	}
	if len(cards) == 0 {
		return fmt.Errorf("at least one flashcard is required")
	}
	if len(states) == 0 {
		return fmt.Errorf("flashcard states are required")
	}

	normalizedCards, err := normalizeValidateFlashcards(topicID, cards, states)
	if err != nil {
		return err
	}

	return r.withTx(func(tx *sql.Tx) error {
		for _, card := range normalizedCards {
			stateJSON, marshalErr := json.Marshal(states[card.ID])
			if marshalErr != nil {
				return fmt.Errorf("failed to encode flashcard state for %s: %w", card.ID, marshalErr)
			}

			_, execErr := tx.Exec(`
				INSERT OR IGNORE INTO fsrs_cards (id, topic_id, source_chunk_id, prompt, answer, state_json, due_at, suspended)
				VALUES (?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?)
			`, card.ID, card.TopicID, card.SourceChunkID, card.Prompt, card.Answer, string(stateJSON), card.DueAt, boolToInt(card.Suspended))
			if execErr != nil {
				return execErr
			}
		}
		return nil
	})
}

// GetFlashcardByID returns one flashcard and its scheduler state.
func (r *Repository) GetFlashcardByID(cardID string) (*models.Flashcard, *models.FlashcardState, error) {
	cardID = strings.TrimSpace(cardID)
	if cardID == "" {
		return nil, nil, fmt.Errorf("flashcard id is required")
	}
	return r.getFlashcardByIDQuerier(r.db, cardID)
}

func (r *Repository) GetFlashcardByIDTx(tx *sql.Tx, cardID string) (*models.Flashcard, *models.FlashcardState, error) {
	cardID = strings.TrimSpace(cardID)
	if cardID == "" {
		return nil, nil, fmt.Errorf("flashcard id is required")
	}
	return r.getFlashcardByIDQuerier(tx, cardID)
}

func (r *Repository) getFlashcardByIDQuerier(q querier, cardID string) (*models.Flashcard, *models.FlashcardState, error) {
	var card models.Flashcard
	var stateJSON sql.NullString
	var suspended bool

	err := q.QueryRow(`
		SELECT id, topic_id, COALESCE(source_chunk_id, ''), prompt, answer, COALESCE(due_at, 0), suspended, state_json
		FROM fsrs_cards
		WHERE id = ?
	`, cardID).Scan(&card.ID, &card.TopicID, &card.SourceChunkID, &card.Prompt, &card.Answer, &card.DueAt, &suspended, &stateJSON)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	card.Suspended = suspended

	state := models.FlashcardState{}
	if stateJSON.Valid && stateJSON.String != "" {
		if unmarshalErr := json.Unmarshal([]byte(stateJSON.String), &state); unmarshalErr != nil {
			return nil, nil, fmt.Errorf("failed to decode flashcard state for %s: %w", card.ID, unmarshalErr)
		}
	}

	return &card, &state, nil
}

// GetFlashcardStatesByIDs returns a map of flashcard states keyed by card ID for the given card IDs
func (r *Repository) GetFlashcardStatesByIDs(cardIDs []string) (map[string]models.FlashcardState, error) {
	if len(cardIDs) == 0 {
		return make(map[string]models.FlashcardState), nil
	}

	// Trim and validate card IDs
	trimmedIDs := make([]string, 0, len(cardIDs))
	for _, id := range cardIDs {
		trimmedID := strings.TrimSpace(id)
		if trimmedID != "" {
			trimmedIDs = append(trimmedIDs, trimmedID)
		}
	}

	if len(trimmedIDs) == 0 {
		return make(map[string]models.FlashcardState), nil
	}

	// Create placeholders for the IN clause
	placeholders := make([]string, len(trimmedIDs))
	args := make([]interface{}, len(trimmedIDs))
	for i, id := range trimmedIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	query := fmt.Sprintf(`
		SELECT id, state_json
		FROM fsrs_cards
		WHERE id IN (%s)
	`, strings.Join(placeholders, ","))

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = rows.Close()
	}()

	states := make(map[string]models.FlashcardState)
	for rows.Next() {
		var cardID string
		var stateJSON sql.NullString

		if err := rows.Scan(&cardID, &stateJSON); err != nil {
			return nil, err
		}

		state := models.FlashcardState{}
		if stateJSON.Valid && stateJSON.String != "" {
			if unmarshalErr := json.Unmarshal([]byte(stateJSON.String), &state); unmarshalErr != nil {
				return nil, fmt.Errorf("failed to decode flashcard state for %s: %w", cardID, unmarshalErr)
			}
		}

		states[cardID] = state
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return states, nil
}

// UpdateFlashcardReview updates scheduling state after a review grade.
func (r *Repository) UpdateFlashcardReview(cardID string, dueAt int64, expectedDueAt int64, expectedStateJSON string, state models.FlashcardState, reviewLog models.FSRSReviewLog) error {
	return r.withTx(func(tx *sql.Tx) error {
		return r.UpdateFlashcardReviewTx(tx, cardID, dueAt, expectedDueAt, expectedStateJSON, state, reviewLog)
	})
}

func (r *Repository) UpdateFlashcardReviewTx(tx *sql.Tx, cardID string, dueAt int64, expectedDueAt int64, expectedStateJSON string, state models.FlashcardState, reviewLog models.FSRSReviewLog) error {
	cardID = strings.TrimSpace(cardID)
	if cardID == "" {
		return fmt.Errorf("flashcard id is required")
	}
	if dueAt <= 0 {
		return fmt.Errorf("due time is required")
	}
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("failed to encode flashcard state for %s: %w", cardID, err)
	}

	result, err := tx.Exec(`
		UPDATE fsrs_cards
		SET state_json = ?, due_at = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND due_at = ?
	`, string(stateJSON), dueAt, cardID, expectedDueAt)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return fmt.Errorf("flashcard %s was modified concurrently", cardID)
	}

	var validatedTopicID string
	if err = tx.QueryRow(`
		SELECT t.id
		FROM fsrs_cards c
		JOIN topics t ON t.id = c.topic_id
		WHERE c.id = ?
	`, cardID).Scan(&validatedTopicID); err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("topic not found for flashcard %s", cardID)
		}
		return err
	}

	if _, err = tx.Exec(`
		INSERT INTO fsrs_review_log (
			id, topic_id, activity_type, reference_id, reviewed_at, rating,
			scheduled_days, state_before_json, state_after_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, reviewLog.ID, validatedTopicID, reviewLog.ActivityType, cardID,
		reviewLog.ReviewedAt, reviewLog.Rating, reviewLog.ScheduledDays,
		reviewLog.StateBeforeJSON, string(stateJSON)); err != nil {
		return err
	}
	return nil
}

// CountFlashcardsForTopic returns how many flashcards exist for a topic.
func (r *Repository) CountFlashcardsForTopic(topicID string) (int, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return 0, fmt.Errorf("topic id is required")
	}
	var count int
	err := r.db.QueryRow(`SELECT COUNT(*) FROM fsrs_cards WHERE topic_id = ? AND suspended = 0`, topicID).Scan(&count)
	return count, err
}

// GetFlashcardsForTopicByPageRange returns non-suspended flashcards for a topic whose source chunk falls in [startPage, endPage].
func (r *Repository) GetFlashcardsForTopicByPageRange(topicID string, startPage, endPage int) ([]models.Flashcard, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return nil, fmt.Errorf("topic id is required")
	}
	if startPage <= 0 || endPage < startPage {
		return nil, fmt.Errorf("invalid page range: start=%d end=%d", startPage, endPage)
	}

	rows, err := r.db.Query(`
		SELECT c.id, c.topic_id, COALESCE(c.source_chunk_id, ''), c.prompt, c.answer, COALESCE(c.due_at, 0), c.suspended
		FROM fsrs_cards c
		JOIN chunks ch ON ch.id = c.source_chunk_id
		WHERE c.topic_id = ? AND c.suspended = 0 AND ch.page_num BETWEEN ? AND ?
		ORDER BY
			CASE WHEN c.due_at IS NULL THEN 1 ELSE 0 END,
			c.due_at ASC,
			c.created_at ASC,
			c.id ASC
	`, topicID, startPage, endPage)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = rows.Close()
	}()

	cards := make([]models.Flashcard, 0)
	for rows.Next() {
		var card models.Flashcard
		var suspended bool
		if err := rows.Scan(&card.ID, &card.TopicID, &card.SourceChunkID, &card.Prompt, &card.Answer, &card.DueAt, &suspended); err != nil {
			return nil, err
		}
		card.Suspended = suspended
		cards = append(cards, card)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return cards, nil
}

// GetOrCreateFlashcardsForTopic atomically fetches existing non-suspended flashcards or creates new ones.
func (r *Repository) GetOrCreateFlashcardsForTopic(topicID string, cardsIfNotExist []models.Flashcard, statesIfNotExist map[string]models.FlashcardState) ([]models.Flashcard, bool, error) {
	var cards []models.Flashcard
	var existing bool
	err := r.withTx(func(tx *sql.Tx) error {
		var txErr error
		cards, existing, txErr = r.GetOrCreateFlashcardsForTopicTx(tx, topicID, cardsIfNotExist, statesIfNotExist)
		return txErr
	})
	if err != nil {
		return nil, false, err
	}
	return cards, existing, nil
}

// GetOrCreateFlashcardsForTopicTx fetches existing non-suspended flashcards or creates new ones inside a transaction.
// When incoming cards specify source_chunk_id values, deduplication is scoped to those source chunks so that
// later reading sessions within the same topic keep their newly generated cards instead of discarding them.
func (r *Repository) GetOrCreateFlashcardsForTopicTx(tx *sql.Tx, topicID string, cardsIfNotExist []models.Flashcard, statesIfNotExist map[string]models.FlashcardState) ([]models.Flashcard, bool, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return nil, false, fmt.Errorf("topic id is required")
	}

	if len(cardsIfNotExist) == 0 {
		return nil, false, fmt.Errorf("at least one flashcard is required to create")
	}
	if len(statesIfNotExist) == 0 {
		return nil, false, fmt.Errorf("flashcard states are required to create")
	}

	normalizedCards, err := normalizeValidateFlashcards(topicID, cardsIfNotExist, statesIfNotExist)
	if err != nil {
		return nil, false, err
	}

	chunkIDSet := make(map[string]struct{}, len(normalizedCards))
	chunkIDs := make([]string, 0, len(normalizedCards))
	for _, card := range normalizedCards {
		if card.SourceChunkID == "" {
			continue
		}
		if _, seen := chunkIDSet[card.SourceChunkID]; !seen {
			chunkIDSet[card.SourceChunkID] = struct{}{}
			chunkIDs = append(chunkIDs, card.SourceChunkID)
		}
	}

	// Chunk-scoped path: only treat cards from the same source_chunk_id as already existing.
	if len(chunkIDs) > 0 {
		placeholders := make([]string, len(chunkIDs))
		args := make([]interface{}, 0, len(chunkIDs)+1)
		args = append(args, topicID)
		for i, id := range chunkIDs {
			placeholders[i] = "?"
			args = append(args, id)
		}
		inClause := strings.Join(placeholders, ",")

		existingChunkRows, err := tx.Query(fmt.Sprintf(`
			SELECT DISTINCT source_chunk_id
			FROM fsrs_cards
			WHERE topic_id = ? AND suspended = 0 AND source_chunk_id IN (%s)
		`, inClause), args...)
		if err != nil {
			return nil, false, err
		}
		existingChunkIDs := make(map[string]struct{})
		for existingChunkRows.Next() {
			var chunkID string
			if err := existingChunkRows.Scan(&chunkID); err != nil {
				_ = existingChunkRows.Close()
				return nil, false, err
			}
			existingChunkIDs[chunkID] = struct{}{}
		}
		if err := existingChunkRows.Err(); err != nil {
			_ = existingChunkRows.Close()
			return nil, false, err
		}
		_ = existingChunkRows.Close()

		insertedAny := false
		for _, card := range normalizedCards {
			if card.SourceChunkID != "" {
				if _, alreadyExists := existingChunkIDs[card.SourceChunkID]; alreadyExists {
					continue
				}
			}
			stateJSON, marshalErr := json.Marshal(statesIfNotExist[card.ID])
			if marshalErr != nil {
				return nil, false, fmt.Errorf("failed to encode flashcard state for %s: %w", card.ID, marshalErr)
			}
			_, execErr := tx.Exec(`
				INSERT OR IGNORE INTO fsrs_cards (id, topic_id, source_chunk_id, prompt, answer, state_json, due_at, suspended)
				VALUES (?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?)
			`, card.ID, card.TopicID, card.SourceChunkID, card.Prompt, card.Answer, string(stateJSON), card.DueAt, boolToInt(card.Suspended))
			if execErr != nil {
				return nil, false, execErr
			}
			insertedAny = true
		}

		rows, err := tx.Query(fmt.Sprintf(`
			SELECT id, topic_id, COALESCE(source_chunk_id, ''), prompt, answer, COALESCE(due_at, 0), suspended
			FROM fsrs_cards
			WHERE topic_id = ? AND suspended = 0 AND source_chunk_id IN (%s)
			ORDER BY
				CASE WHEN due_at IS NULL THEN 1 ELSE 0 END,
				due_at ASC,
				created_at ASC,
				id ASC
		`, inClause), args...)
		if err != nil {
			return nil, false, err
		}
		defer func() {
			_ = rows.Close()
		}()

		cards := make([]models.Flashcard, 0)
		for rows.Next() {
			var card models.Flashcard
			var suspended bool
			if err := rows.Scan(&card.ID, &card.TopicID, &card.SourceChunkID, &card.Prompt, &card.Answer, &card.DueAt, &suspended); err != nil {
				return nil, false, err
			}
			card.Suspended = suspended
			cards = append(cards, card)
		}
		if err := rows.Err(); err != nil {
			return nil, false, err
		}
		return cards, !insertedAny, nil
	}

	// Non-chunk-scoped path (e.g., standalone Anki imports without source_chunk_id).
	var count int
	err = tx.QueryRow(`SELECT COUNT(*) FROM fsrs_cards WHERE topic_id = ? AND suspended = 0`, topicID).Scan(&count)
	if err != nil {
		return nil, false, err
	}

	if count > 0 {
		rows, err := tx.Query(`
			SELECT id, topic_id, COALESCE(source_chunk_id, ''), prompt, answer, COALESCE(due_at, 0), suspended
			FROM fsrs_cards
			WHERE topic_id = ? AND suspended = 0
			ORDER BY
				CASE WHEN due_at IS NULL THEN 1 ELSE 0 END,
				due_at ASC,
				created_at ASC,
				id ASC
		`, topicID)
		if err != nil {
			return nil, false, err
		}
		defer func() {
			_ = rows.Close()
		}()

		cards := make([]models.Flashcard, 0)
		for rows.Next() {
			var card models.Flashcard
			var suspended bool
			if err := rows.Scan(&card.ID, &card.TopicID, &card.SourceChunkID, &card.Prompt, &card.Answer, &card.DueAt, &suspended); err != nil {
				return nil, false, err
			}
			card.Suspended = suspended
			cards = append(cards, card)
		}
		if err := rows.Err(); err != nil {
			return nil, false, err
		}
		return cards, true, nil
	}

	for _, card := range normalizedCards {
		stateJSON, marshalErr := json.Marshal(statesIfNotExist[card.ID])
		if marshalErr != nil {
			return nil, false, fmt.Errorf("failed to encode flashcard state for %s: %w", card.ID, marshalErr)
		}

		_, execErr := tx.Exec(`
			INSERT OR IGNORE INTO fsrs_cards (id, topic_id, source_chunk_id, prompt, answer, state_json, due_at, suspended)
			VALUES (?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?)
		`, card.ID, card.TopicID, card.SourceChunkID, card.Prompt, card.Answer, string(stateJSON), card.DueAt, boolToInt(card.Suspended))
		if execErr != nil {
			return nil, false, execErr
		}
	}

	rows, err := tx.Query(`
		SELECT id, topic_id, COALESCE(source_chunk_id, ''), prompt, answer, COALESCE(due_at, 0), suspended
		FROM fsrs_cards
		WHERE topic_id = ? AND suspended = 0
		ORDER BY
			CASE WHEN due_at IS NULL THEN 1 ELSE 0 END,
			due_at ASC,
			created_at ASC,
			id ASC
	`, topicID)
	if err != nil {
		return nil, false, err
	}
	defer func() {
		_ = rows.Close()
	}()

	cards := make([]models.Flashcard, 0)
	for rows.Next() {
		var card models.Flashcard
		var suspended bool
		if err := rows.Scan(&card.ID, &card.TopicID, &card.SourceChunkID, &card.Prompt, &card.Answer, &card.DueAt, &suspended); err != nil {
			return nil, false, err
		}
		card.Suspended = suspended
		cards = append(cards, card)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}

	return cards, false, nil
}

// GetLastFlashcardReviewTime retrieves the last review time for a flashcard.
func (r *Repository) GetLastFlashcardReviewTime(cardID string) (int64, error) {
	cardID = strings.TrimSpace(cardID)
	if cardID == "" {
		return 0, fmt.Errorf("flashcard id is required")
	}
	var lastReviewedAt int64
	err := r.db.QueryRow(`
		SELECT COALESCE(MAX(reviewed_at), 0)
		FROM fsrs_review_log
		WHERE activity_type = 'flashcard' AND reference_id = ?
	`, cardID).Scan(&lastReviewedAt)
	return lastReviewedAt, err
}

// GetLastFlashcardReviewTimeTx retrieves the last review time for a flashcard within a transaction.
func (r *Repository) GetLastFlashcardReviewTimeTx(tx *sql.Tx, cardID string) (int64, error) {
	cardID = strings.TrimSpace(cardID)
	if cardID == "" {
		return 0, fmt.Errorf("flashcard id is required")
	}
	var lastReviewedAt int64
	err := tx.QueryRow(`
		SELECT COALESCE(MAX(reviewed_at), 0)
		FROM fsrs_review_log
		WHERE activity_type = 'flashcard' AND reference_id = ?
	`, cardID).Scan(&lastReviewedAt)
	return lastReviewedAt, err
}

// GetLastFlashcardReviewTimesByIDs retrieves the latest review timestamp per flashcard ID in one query.
func (r *Repository) GetLastFlashcardReviewTimesByIDs(cardIDs []string) (map[string]int64, error) {
	result := make(map[string]int64, len(cardIDs))
	if len(cardIDs) == 0 {
		return result, nil
	}
	placeholders := make([]string, 0, len(cardIDs))
	args := make([]interface{}, 0, len(cardIDs))
	seen := make(map[string]struct{}, len(cardIDs))
	for _, id := range cardIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	if len(args) == 0 {
		return result, nil
	}
	rows, err := r.db.Query(
		`SELECT reference_id, COALESCE(MAX(reviewed_at), 0)
		FROM fsrs_review_log
		WHERE activity_type = 'flashcard' AND reference_id IN (`+strings.Join(placeholders, ",")+`)
		GROUP BY reference_id`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var lastReviewedAt int64
		if err := rows.Scan(&id, &lastReviewedAt); err != nil {
			return nil, err
		}
		result[id] = lastReviewedAt
	}
	return result, rows.Err()
}

// SaveManualFlashcardsBatch handles the storage of sandbox flashcards.
func (r *Repository) SaveManualFlashcardsBatch(notebookID string, cards []models.Flashcard) error {
	return r.withTx(func(tx *sql.Tx) error {
		// Clean out the old manual sandbox cards for this specific notebook
		_, err := tx.Exec(`DELETE FROM manual_flashcards WHERE notebook_id = ?`, notebookID)
		if err != nil {
			return err
		}

		// Insert the fresh sandbox generation batch
		for _, card := range cards {
			_, err = tx.Exec(`
				INSERT INTO manual_flashcards (id, notebook_id, prompt, answer)
				VALUES (?, ?, ?, ?)
			`, card.ID, notebookID, card.Prompt, card.Answer)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func normalizeValidateFlashcards(topicID string, cards []models.Flashcard, states map[string]models.FlashcardState) ([]models.Flashcard, error) {
	normalizedCards := make([]models.Flashcard, 0, len(cards))
	seenIDs := make(map[string]bool)
	seenTopicPrompts := make(map[string]bool)

	for _, card := range cards {
		card.ID = strings.TrimSpace(card.ID)
		card.TopicID = strings.TrimSpace(card.TopicID)
		if card.TopicID == "" {
			card.TopicID = topicID
		} else if card.TopicID != topicID {
			return nil, fmt.Errorf("flashcard topic id must match topic id")
		}
		card.Prompt = strings.TrimSpace(card.Prompt)
		card.Answer = strings.TrimSpace(card.Answer)
		if card.ID == "" {
			return nil, fmt.Errorf("flashcard id is required")
		}
		if card.Prompt == "" || card.Answer == "" {
			return nil, fmt.Errorf("flashcard prompt and answer are required")
		}
		if _, ok := states[card.ID]; !ok {
			return nil, fmt.Errorf("flashcard state is required for %s", card.ID)
		}

		// Check for duplicate IDs
		if seenIDs[card.ID] {
			return nil, fmt.Errorf("duplicate flashcard id found: %s", card.ID)
		}
		seenIDs[card.ID] = true

		// Check for duplicate (topic_id, prompt) pairs
		topicPromptKey := card.TopicID + "|" + card.Prompt
		if seenTopicPrompts[topicPromptKey] {
			return nil, fmt.Errorf("duplicate (topic_id, prompt) pair found: topic_id=%s, prompt=%s", card.TopicID, card.Prompt)
		}
		seenTopicPrompts[topicPromptKey] = true

		normalizedCards = append(normalizedCards, card)
	}

	return normalizedCards, nil
}

// FlashcardExistsByID returns true if a flashcard with the given ID exists.
func (r *Repository) FlashcardExistsByID(cardID string) (bool, error) {
	var exists int
	err := r.db.QueryRow(`SELECT COUNT(*) FROM fsrs_cards WHERE id = ?`, cardID).Scan(&exists)
	return exists > 0, err
}

// SuspendFlashcard sets the suspended flag on a flashcard, removing it from all future review sessions.
func (r *Repository) SuspendFlashcard(cardID string) error {
	return r.withTx(func(tx *sql.Tx) error {
		return r.SuspendFlashcardTx(tx, cardID)
	})
}

// SuspendFlashcardTx sets the suspended flag on a flashcard within a transaction.
func (r *Repository) SuspendFlashcardTx(tx *sql.Tx, cardID string) error {
	cardID = strings.TrimSpace(cardID)
	if cardID == "" {
		return fmt.Errorf("flashcard id is required")
	}
	var suspended bool
	err := tx.QueryRow(`SELECT suspended FROM fsrs_cards WHERE id = ?`, cardID).Scan(&suspended)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("flashcard %s not found", cardID)
		}
		return err
	}
	if suspended {
		return nil // already suspended, success
	}
	result, err := tx.Exec(`
		UPDATE fsrs_cards
		SET suspended = 1, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND suspended = 0
	`, cardID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking affected rows: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("flashcard %s was not updated, potentially due to a concurrent update or missing row", cardID)
	}
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// InsertFSRSReviewLog inserts one generic FSRS review event.
func (r *Repository) InsertFSRSReviewLog(reviewLog models.FSRSReviewLog) error {
	reviewLog.ID = strings.TrimSpace(reviewLog.ID)
	reviewLog.TopicID = strings.TrimSpace(reviewLog.TopicID)
	reviewLog.ActivityType = strings.TrimSpace(reviewLog.ActivityType)
	reviewLog.ReferenceID = strings.TrimSpace(reviewLog.ReferenceID)
	reviewLog.StateBeforeJSON = strings.TrimSpace(reviewLog.StateBeforeJSON)
	reviewLog.StateAfterJSON = strings.TrimSpace(reviewLog.StateAfterJSON)

	if reviewLog.ID == "" {
		return fmt.Errorf("review log id is required")
	}
	if reviewLog.TopicID == "" {
		return fmt.Errorf("topic id is required")
	}
	if reviewLog.ActivityType == "" {
		return fmt.Errorf("activity type is required")
	}
	if reviewLog.ReferenceID == "" {
		return fmt.Errorf("reference id is required")
	}
	if reviewLog.ReviewedAt <= 0 {
		return fmt.Errorf("reviewed at is required")
	}
	if reviewLog.Rating < 1 || reviewLog.Rating > 4 {
		return fmt.Errorf("rating must be between 1 and 4")
	}
	if reviewLog.StateBeforeJSON == "" || reviewLog.StateAfterJSON == "" {
		return fmt.Errorf("review state json values are required")
	}
	if reviewLog.ScheduledDays < 0 {
		return fmt.Errorf("scheduled days must be non-negative")
	}

	return r.withTx(func(tx *sql.Tx) error {
		var validatedTopicID string
		if err := tx.QueryRow(`SELECT id FROM topics WHERE id = ?`, reviewLog.TopicID).Scan(&validatedTopicID); err != nil {
			if err == sql.ErrNoRows {
				return fmt.Errorf("topic not found for review log topic_id=%q", reviewLog.TopicID)
			}
			return err
		}

		if _, err := tx.Exec(`
			INSERT INTO fsrs_review_log (
				id, topic_id, activity_type, reference_id, reviewed_at, rating,
				scheduled_days, state_before_json, state_after_json
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, reviewLog.ID, validatedTopicID, reviewLog.ActivityType, reviewLog.ReferenceID,
			reviewLog.ReviewedAt, reviewLog.Rating, reviewLog.ScheduledDays,
			reviewLog.StateBeforeJSON, reviewLog.StateAfterJSON); err != nil {
			return err
		}
		return nil
	})
}

// GetRecentReviewLogs retrieves recent FSRS review logs.
func (r *Repository) GetRecentReviewLogs(limit int) ([]models.FSRSReviewLog, error) {
	rows, err := r.db.Query(`
		SELECT id, topic_id, activity_type, reference_id, reviewed_at, rating, scheduled_days, state_before_json, state_after_json
		FROM fsrs_review_log
		ORDER BY reviewed_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = rows.Close()
	}()

	var logs []models.FSRSReviewLog
	for rows.Next() {
		var log models.FSRSReviewLog
		if err := rows.Scan(
			&log.ID, &log.TopicID, &log.ActivityType, &log.ReferenceID,
			&log.ReviewedAt, &log.Rating, &log.ScheduledDays,
			&log.StateBeforeJSON, &log.StateAfterJSON,
		); err != nil {
			return nil, err
		}
		logs = append(logs, log)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return logs, nil
}

// GetReviewLogsSince returns all review logs with reviewed_at > since (Unix seconds).
// Used for delta sync: only unsent events are included, eliminating duplicates and the
// arbitrary 100-row cap.
func (r *Repository) GetReviewLogsSince(since int64) ([]models.FSRSReviewLog, error) {
	rows, err := r.db.Query(`
		SELECT id, topic_id, activity_type, reference_id, reviewed_at, rating, scheduled_days, state_before_json, state_after_json
		FROM fsrs_review_log
		WHERE reviewed_at > ?
		ORDER BY reviewed_at ASC, id ASC
	`, since)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var logs []models.FSRSReviewLog
	for rows.Next() {
		var log models.FSRSReviewLog
		if err := rows.Scan(
			&log.ID, &log.TopicID, &log.ActivityType, &log.ReferenceID,
			&log.ReviewedAt, &log.Rating, &log.ScheduledDays,
			&log.StateBeforeJSON, &log.StateAfterJSON,
		); err != nil {
			return nil, err
		}
		logs = append(logs, log)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return logs, nil
}

// GetReviewLogsSinceWithFileInfo returns review logs joined with chunk and notebook data
// to provide file_hash and page_number for cloud sync.
// If profileID is non-empty, only returns logs for notebooks belonging to that profile
// or linked via inherited_flashcard_profile_ids_json.
func (r *Repository) GetReviewLogsSinceWithFileInfo(since int64, profileID string) ([]models.SyncLogEntry, error) {
	query := `
		SELECT
			r.id,
			COALESCE(n.file_hash, '') AS file_hash,
			COALESCE(c.page_num, 0) AS page_num,
			r.activity_type,
			r.reference_id,
			r.reviewed_at,
			r.rating,
			r.scheduled_days,
			r.state_before_json,
			r.state_after_json
		FROM fsrs_review_log r
		LEFT JOIN fsrs_cards f ON f.id = r.reference_id AND r.activity_type = 'flashcard'
		LEFT JOIN chunks c ON c.id = f.source_chunk_id
		LEFT JOIN notebook_chunks nc ON nc.chunk_id = f.source_chunk_id
		LEFT JOIN notebooks n ON n.id = nc.notebook_id
		WHERE r.reviewed_at > ?
	`
	var args []interface{}
	args = append(args, since)

	profileID = strings.TrimSpace(profileID)
	if profileID != "" {
		allowedProfiles, err := r.GetAllowedFlashcardProfileIDs(profileID)
		if err != nil {
			return nil, fmt.Errorf("failed to get allowed profile IDs for sync: %w", err)
		}
		if len(allowedProfiles) > 0 {
			query += fmt.Sprintf(` AND (n.profile_id IN (%s) OR n.profile_id IS NULL OR n.profile_id = '') `, buildInPlaceholders(len(allowedProfiles)))
			for _, p := range allowedProfiles {
				args = append(args, p)
			}
		}
	}

	query += ` ORDER BY r.reviewed_at ASC, r.id ASC `

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var logs []models.SyncLogEntry
	for rows.Next() {
		var entry models.SyncLogEntry
		if err := rows.Scan(
			&entry.ID, &entry.FileHash, &entry.PageNumber, &entry.ActivityType,
			&entry.ReferenceID, &entry.ReviewedAt, &entry.Rating,
			&entry.ScheduledDays, &entry.StateBeforeJSON, &entry.StateAfterJSON,
		); err != nil {
			return nil, err
		}
		logs = append(logs, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return logs, nil
}

// GetAllFlashcardsDeckOverview queries all cards grouped by notebook and topic, calculating retention metrics
// using the inclusive dueCutoff Unix timestamp.
func (r *Repository) GetAllFlashcardsDeckOverview(profileID string, dueCutoff int64) (*models.DeckOverviewResponse, error) {
	query := `
		WITH notebook_topic_links AS (
			SELECT notebook_id, topic_id FROM notebook_topics
			UNION
			SELECT id AS notebook_id, topic_id FROM notebooks WHERE topic_id IS NOT NULL AND topic_id != ''
		)
		SELECT 
			c.id, 
			c.topic_id, 
			COALESCE(t.title, 'General') AS topic_title, 
			COALESCE(n.id, '') AS notebook_id, 
			COALESCE(n.title, 'Standalone Decks') AS notebook_title,
			c.prompt, 
			c.answer, 
			COALESCE(c.due_at, 0) AS due_at, 
			c.suspended, 
			COALESCE(c.created_at, '') AS created_at,
			COALESCE(c.state_json, '') AS state_json,
			COALESCE(n.profile_id, '') AS profile_id,
			COALESCE(sp.name, '') AS profile_name
		FROM fsrs_cards c
		JOIN topics t ON c.topic_id = t.id
		LEFT JOIN notebook_topic_links ntl ON t.id = ntl.topic_id
		LEFT JOIN notebooks n ON ntl.notebook_id = n.id
		LEFT JOIN study_profiles sp ON n.profile_id = sp.id
	`
	var args []interface{}
	profileID = strings.TrimSpace(profileID)
	var allowedProfiles []string
	if profileID != "" {
		var err error
		allowedProfiles, err = r.GetAllowedFlashcardProfileIDs(profileID)
		if err != nil {
			return nil, fmt.Errorf("failed to get allowed profile IDs: %w", err)
		}
		if len(allowedProfiles) > 0 {
			query += fmt.Sprintf(` WHERE (n.profile_id IN (%s) OR n.profile_id IS NULL OR n.profile_id = '') `, buildInPlaceholders(len(allowedProfiles)))
			for _, p := range allowedProfiles {
				args = append(args, p)
			}
		}
	}
	query += ` ORDER BY notebook_title ASC, topic_title ASC, c.due_at ASC, c.created_at ASC `

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query flashcards deck overview: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var metrics models.DeckMetrics
	notebookMap := make(map[string]*models.NotebookDeckGroup)
	notebookOrder := make([]string, 0)
	topicMap := make(map[string]map[string]*models.DeckTopicGroup)
	seenCardIDs := make(map[string]bool)

	for rows.Next() {
		var card models.DeckCardDetail
		var stateJSON string
		if err := rows.Scan(
			&card.ID, &card.TopicID, &card.TopicTitle,
			&card.NotebookID, &card.NotebookTitle,
			&card.Prompt, &card.Answer,
			&card.DueAt, &card.Suspended, &card.CreatedAt, &stateJSON,
			&card.ProfileID, &card.ProfileName,
		); err != nil {
			return nil, fmt.Errorf("failed to scan flashcard detail: %w", err)
		}

		if stateJSON != "" {
			var state models.FlashcardState
			if jsonErr := json.Unmarshal([]byte(stateJSON), &state); jsonErr == nil {
				card.Stability = state.Stability
				card.Difficulty = state.Difficulty
				card.Reps = state.Reps
				card.Lapses = state.Lapses
				card.StateCode = state.StateCode
			}
		}

		// Only increment global DeckMetrics once per unique card ID, even if the card's topic
		// is linked to multiple notebooks via notebook_topic_links.
		if !seenCardIDs[card.ID] {
			seenCardIDs[card.ID] = true
			metrics.TotalCards++
			if card.Suspended {
				metrics.SuspendedCards++
			} else {
				metrics.ActiveCards++
				if card.DueAt <= dueCutoff {
					metrics.DueToday++
				}
			}

			// Retention breakdown
			if card.Reps == 0 || card.StateCode == 0 {
				metrics.NewCards++
			} else if card.Stability < 21.0 {
				metrics.LearningCards++
			} else if card.Stability < 60.0 {
				metrics.YoungCards++
			} else {
				metrics.MatureCards++
			}
		}

		// Grouping
		nbID := card.NotebookID
		if nbID == "" {
			nbID = "standalone"
		}
		if _, exists := notebookMap[nbID]; !exists {
			notebookMap[nbID] = &models.NotebookDeckGroup{
				NotebookID:    card.NotebookID,
				NotebookTitle: card.NotebookTitle,
				ProfileID:     card.ProfileID,
				ProfileName:   card.ProfileName,
				Topics:        make([]models.DeckTopicGroup, 0),
			}
			notebookOrder = append(notebookOrder, nbID)
			topicMap[nbID] = make(map[string]*models.DeckTopicGroup)
		}

		nbGroup := notebookMap[nbID]
		nbGroup.TotalCards++
		if card.Suspended {
			nbGroup.SuspendedCards++
		}
		if !card.Suspended && card.DueAt <= dueCutoff {
			nbGroup.DueCards++
		}

		topMap := topicMap[nbID]
		if _, exists := topMap[card.TopicID]; !exists {
			topMap[card.TopicID] = &models.DeckTopicGroup{
				TopicID:    card.TopicID,
				TopicTitle: card.TopicTitle,
				Cards:      make([]models.DeckCardDetail, 0),
			}
		}
		topicGroup := topMap[card.TopicID]
		topicGroup.TotalCards++
		if !card.Suspended && card.DueAt <= dueCutoff {
			topicGroup.DueCards++
		}
		topicGroup.Cards = append(topicGroup.Cards, card)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	notebooks := make([]models.NotebookDeckGroup, 0, len(notebookOrder))
	for _, nbID := range notebookOrder {
		nbGroup := notebookMap[nbID]
		nbGroup.IsAllSuspended = nbGroup.TotalCards > 0 && nbGroup.SuspendedCards == nbGroup.TotalCards
		topMap := topicMap[nbID]
		for _, topicGroup := range topMap {
			nbGroup.Topics = append(nbGroup.Topics, *topicGroup)
		}
		notebooks = append(notebooks, *nbGroup)
	}

	// Calculate profile breakdown
	profileSummaries := make([]models.ProfileDeckSummary, 0)
	inheritedMap := make(map[string]bool)
	for _, p := range allowedProfiles {
		if p != profileID {
			inheritedMap[p] = true
		}
	}

	pRows, pErr := r.db.Query(`
		WITH notebook_topic_links AS (
			SELECT notebook_id, topic_id FROM notebook_topics
			UNION
			SELECT id AS notebook_id, topic_id FROM notebooks WHERE topic_id IS NOT NULL AND topic_id != ''
		)
		SELECT
			sp.id,
			sp.name,
			COUNT(DISTINCT c.id) AS total_cards,
			COUNT(DISTINCT CASE WHEN c.suspended = 0 AND c.due_at <= ? THEN c.id END) AS due_cards
		FROM study_profiles sp
		LEFT JOIN notebooks n ON n.profile_id = sp.id
		LEFT JOIN notebook_topic_links ntl ON ntl.notebook_id = n.id
		LEFT JOIN fsrs_cards c ON c.topic_id = ntl.topic_id
		GROUP BY sp.id, sp.name
		ORDER BY sp.name ASC
	`, dueCutoff)
	if pErr != nil {
		return nil, fmt.Errorf("failed to query profile deck summaries: %w", pErr)
	}
	defer func() { _ = pRows.Close() }()
	for pRows.Next() {
		var ps models.ProfileDeckSummary
		if scanErr := pRows.Scan(&ps.ProfileID, &ps.ProfileName, &ps.TotalCards, &ps.DueCards); scanErr != nil {
			return nil, fmt.Errorf("failed to scan profile deck summary: %w", scanErr)
		}
		ps.IsActive = (ps.ProfileID == profileID)
		ps.IsInherited = inheritedMap[ps.ProfileID]
		profileSummaries = append(profileSummaries, ps)
	}
	if pRowsErr := pRows.Err(); pRowsErr != nil {
		return nil, pRowsErr
	}

	return &models.DeckOverviewResponse{
		Metrics:   metrics,
		Notebooks: notebooks,
		Profiles:  profileSummaries,
	}, nil
}

// SetCardSuspension sets a single flashcard's suspended flag (0 or 1).
func (r *Repository) SetCardSuspension(cardID string, suspended bool) error {
	cardID = strings.TrimSpace(cardID)
	if cardID == "" {
		return fmt.Errorf("flashcard id is required")
	}
	suspVal := boolToInt(suspended)
	res, err := r.db.Exec(`
		UPDATE fsrs_cards
		SET suspended = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, suspVal, cardID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("card not found: %s", cardID)
	}
	return nil
}

// SetNotebookCardsSuspension sets the suspended status for all cards associated with a notebook.
func (r *Repository) SetNotebookCardsSuspension(notebookID string, suspended bool) error {
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return fmt.Errorf("notebook id is required")
	}
	suspVal := boolToInt(suspended)
	_, err := r.db.Exec(`
		UPDATE fsrs_cards
		SET suspended = ?, updated_at = CURRENT_TIMESTAMP
		WHERE topic_id IN (
			SELECT topic_id FROM notebook_topics WHERE notebook_id = ?
			UNION
			SELECT topic_id FROM notebooks WHERE id = ? AND topic_id IS NOT NULL
		)
	`, suspVal, notebookID, notebookID)
	return err
}

// DeleteFlashcardByID permanently deletes a flashcard and removes any linked review tasks.
func (r *Repository) DeleteFlashcardByID(cardID string) error {
	cardID = strings.TrimSpace(cardID)
	if cardID == "" {
		return fmt.Errorf("flashcard id is required")
	}
	return r.withTx(func(tx *sql.Tx) error {
		// Clean session link first
		if _, err := tx.Exec(`DELETE FROM review_task_cards WHERE card_id = ?`, cardID); err != nil {
			return fmt.Errorf("failed to delete review task card link: %w", err)
		}
		// Clean review log if any
		if _, err := tx.Exec(`DELETE FROM fsrs_review_log WHERE activity_type = 'flashcard' AND reference_id = ?`, cardID); err != nil {
			return fmt.Errorf("failed to delete review logs: %w", err)
		}
		// Delete the card itself
		res, err := tx.Exec(`DELETE FROM fsrs_cards WHERE id = ?`, cardID)
		if err != nil {
			return fmt.Errorf("failed to delete card: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return fmt.Errorf("card not found: %s", cardID)
		}
		return nil
	})
}

// UpdateFlashcardContent updates the prompt and answer text of an existing flashcard.
func (r *Repository) UpdateFlashcardContent(cardID, prompt, answer string) error {
	cardID = strings.TrimSpace(cardID)
	prompt = strings.TrimSpace(prompt)
	answer = strings.TrimSpace(answer)

	if cardID == "" {
		return fmt.Errorf("flashcard id is required")
	}
	if prompt == "" {
		return fmt.Errorf("flashcard question cannot be empty")
	}
	if answer == "" {
		return fmt.Errorf("flashcard answer cannot be empty")
	}

	res, err := r.db.Exec(`
		UPDATE fsrs_cards
		SET prompt = ?, answer = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, prompt, answer, cardID)
	if err != nil {
		return fmt.Errorf("failed to update flashcard content: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("card not found: %s", cardID)
	}
	return nil
}


