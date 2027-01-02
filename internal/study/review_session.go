package study

import (
	"ai-tutor/internal/db"
	"ai-tutor/internal/models"
	"ai-tutor/internal/scheduler"
	"ai-tutor/internal/utils"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (s *StudyService) GetReviewSession(taskID string) (*models.ReviewSession, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, fmt.Errorf("task ID is required")
	}
	session, err := s.repo.GetReviewSession(taskID)
	if err != nil || session == nil {
		return session, err
	}

	now := time.Now()
	cardIDs := make([]string, len(session.Cards))
	for i := range session.Cards {
		cardIDs[i] = session.Cards[i].CardID
	}
	statesByID, statesErr := s.repo.GetFlashcardStatesByIDs(cardIDs)
	if statesErr != nil {
		statesByID = map[string]models.FlashcardState{}
	}
	lastReviewedByID, _ := s.repo.GetLastFlashcardReviewTimesByIDs(cardIDs)

	for i := range session.Cards {
		cardID := session.Cards[i].CardID
		state, ok := statesByID[cardID]
		if !ok {
			fsrsCard := scheduler.FlashcardStateToCard(models.FlashcardState{}, 0, 0)
			intervals := scheduler.CalculateNextIntervals(fsrsCard, now)
			session.Cards[i].Intervals = (*models.NextReviewIntervals)(&intervals)
			continue
		}
		lastReviewedAt := lastReviewedByID[cardID]
		fsrsCard := scheduler.FlashcardStateToCard(state, session.Cards[i].DueAt, lastReviewedAt)
		intervals := scheduler.CalculateNextIntervals(fsrsCard, now)
		session.Cards[i].Intervals = (*models.NextReviewIntervals)(&intervals)
	}

	if session.NextPendingIdx >= 0 && session.NextPendingIdx < len(session.Cards) {
		session.CurrentCard = &session.Cards[session.NextPendingIdx]
	}

	return session, nil
}


func (s *StudyService) applyFlashcardReview(tx *sql.Tx, cardID string, ratingCode int) (*models.Flashcard, *models.FlashcardState, string, error) {
	var (
		card  *models.Flashcard
		state *models.FlashcardState
		err   error
	)
	if tx != nil {
		card, state, err = s.repo.GetFlashcardByIDTx(tx, cardID)
	} else {
		card, state, err = s.repo.GetFlashcardByID(cardID)
	}
	if err != nil {
		return nil, nil, "", err
	}
	if card == nil || state == nil {
		return nil, nil, "", fmt.Errorf("flashcard not found")
	}
	stateBeforeJSONBytes, err := json.Marshal(state)
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to encode flashcard state: %w", err)
	}
	now := time.Now().Unix()
	elapsedSeconds := now - card.DueAt
	elapsedDays := 0
	if elapsedSeconds > 0 {
		elapsedDays = int(elapsedSeconds / (24 * 60 * 60))
	}
	state.ElapsedDays = elapsedDays

	var lastReviewedAt int64
	if tx != nil {
		lastReviewedAt, err = s.repo.GetLastFlashcardReviewTimeTx(tx, cardID)
	} else {
		lastReviewedAt, err = s.repo.GetLastFlashcardReviewTime(cardID)
	}
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to retrieve last reviewed time: %w", err)
	}

	fsrsCard := scheduler.FlashcardStateToCard(*state, card.DueAt, lastReviewedAt)
	originalLastReview := fsrsCard.LastReview
	tNow := time.Now()

	nextFsrsCard, err := scheduler.NextFSRSState(fsrsCard, ratingCode, tNow)
	if err != nil {
		return nil, nil, "", err
	}
	nextState := models.CardToFlashcardState(nextFsrsCard)

	// Calculate ElapsedDays
	if !originalLastReview.IsZero() {
		elapsedDays = int(tNow.Sub(originalLastReview).Hours() / 24)
		if elapsedDays < 0 {
			elapsedDays = 0
		}
		nextState.ElapsedDays = elapsedDays
	}
	dueAt := now + int64(nextState.ScheduledDays)*24*60*60
	if !nextFsrsCard.Due.IsZero() {
		dueAt = nextFsrsCard.Due.Unix()
	} else if nextState.ScheduledDays == 0 {
		dueAt = now
	}
	stateAfterJSONBytes, err := json.Marshal(nextState)
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to encode updated flashcard state: %w", err)
	}
	reviewLog := models.FSRSReviewLog{
		ID:              uuid.NewString(),
		TopicID:         card.TopicID,
		ActivityType:    "flashcard",
		ReferenceID:     card.ID,
		ReviewedAt:      time.Now().Unix(),
		Rating:          ratingCode,
		ScheduledDays:   nextState.ScheduledDays,
		StateBeforeJSON: string(stateBeforeJSONBytes),
		StateAfterJSON:  string(stateAfterJSONBytes),
	}
	if tx != nil {
		if err := s.repo.UpdateFlashcardReviewTx(tx, cardID, dueAt, card.DueAt, string(stateBeforeJSONBytes), nextState, reviewLog); err != nil {
			return nil, nil, "", err
		}
	} else {
		if err := s.repo.UpdateFlashcardReview(cardID, dueAt, card.DueAt, string(stateBeforeJSONBytes), nextState, reviewLog); err != nil {
			return nil, nil, "", err
		}
	}
	card.DueAt = dueAt
	return card, &nextState, reviewLog.ID, nil
}

func (s *StudyService) RecordCardReview(taskID, cardID string, rating int) (int, error) {
	taskID = strings.TrimSpace(taskID)
	cardID = strings.TrimSpace(cardID)
	if taskID == "" || cardID == "" {
		return 0, fmt.Errorf("task ID and card ID are required")
	}
	if rating < scheduler.Again || rating > scheduler.Easy {
		return 0, fmt.Errorf("rating must be between 1 and 4")
	}

	keptPending := rating == scheduler.Again
	remaining, err := s.withFlashcardTaskTx(taskID, func(tx *sql.Tx) error {
		if !keptPending {
			if err := s.repo.MarkReviewTaskCardReviewedTx(tx, taskID, cardID); err != nil {
				return err
			}
		}
		if _, _, _, err := s.applyFlashcardReview(tx, cardID, rating); err != nil {
			return err
		}
		return nil
	})
	if err == nil {
		utils.Infof("[REVIEW_SESSION] card_review_outcome taskID=%s cardID=%s rating=%d kept_pending=%t", taskID, cardID, rating, keptPending)
	}
	return remaining, err
}



// SuspendFlashcard marks a card as suspended, removing it from future reviews.
// Returns the remaining pending card count in the current session.
func (s *StudyService) SuspendFlashcard(taskID, cardID string) (int, error) {
	taskID = strings.TrimSpace(taskID)
	cardID = strings.TrimSpace(cardID)
	if taskID == "" || cardID == "" {
		return 0, fmt.Errorf("task ID and card ID are required")
	}

	return s.withFlashcardTaskTx(taskID, func(tx *sql.Tx) error {
		if err := s.repo.SuspendFlashcardTx(tx, cardID); err != nil {
			return err
		}
		if err := s.repo.MarkReviewTaskCardReviewedTx(tx, taskID, cardID); err != nil && !errors.Is(err, db.ErrReviewLinkNotPending) {
			return err
		}
		return nil
	})
}

func (s *StudyService) withFlashcardTaskTx(taskID string, fn func(tx *sql.Tx) error) (int, error) {
	tx, err := s.repo.Begin()
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	task, err := s.repo.GetTaskByIDTx(tx, taskID)
	if err != nil {
		return 0, err
	}
	if task.TaskType != models.StudyTaskTypeFlashcardReview {
		return 0, fmt.Errorf("task %s is not a flashcard review task", taskID)
	}
	// ponytail: self-healing activation if task is PENDING
	if task.Status == models.StudyTaskStatusPending {
		if err := s.repo.ActivateTaskTx(tx, taskID); err != nil {
			return 0, err
		}
	} else if task.Status != models.StudyTaskStatusActive {
		return 0, db.ErrTaskNotActive
	}

	if err := fn(tx); err != nil {
		return 0, err
	}

	remaining, err := s.repo.RemainingReviewTaskCardsTx(tx, taskID)
	if err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	committed = true
	return remaining, nil
}


