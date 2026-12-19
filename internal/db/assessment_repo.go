package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"ai-tutor/internal/models"

	"github.com/google/uuid"
)


func (r *Repository) CreateWrittenQuestion(question models.WrittenQuestion) error {
	return r.withTx(func(tx *sql.Tx) error {
		return r.CreateWrittenQuestionTx(tx, question)
	})
}

func (r *Repository) CreateWrittenQuestionTx(tx *sql.Tx, question models.WrittenQuestion) error {
	question.ID = strings.TrimSpace(question.ID)
	question.TopicID = strings.TrimSpace(question.TopicID)
	question.Prompt = strings.TrimSpace(question.Prompt)
	if question.ID == "" {
		return fmt.Errorf("question id is required")
	}
	if question.TopicID == "" {
		return fmt.Errorf("topic id is required")
	}
	if question.Prompt == "" {
		return fmt.Errorf("prompt is required")
	}

	var sourceChunkID interface{}
	if strings.TrimSpace(question.SourceChunkID) == "" {
		sourceChunkID = nil
	} else {
		sourceChunkID = strings.TrimSpace(question.SourceChunkID)
	}
	_, err := tx.Exec(`
		INSERT INTO written_questions (
			id, topic_id, prompt, source_chunk_id, source_heading, source_page_start, source_page_end,
			llm_model, prompt_version, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
	`, question.ID, question.TopicID, question.Prompt, sourceChunkID, question.SourceHeading, question.SourcePageStart,
		question.SourcePageEnd, question.LLMModel, question.PromptVersion)
	return err
}

func (r *Repository) GetWrittenQuestionByID(questionID string) (*models.WrittenQuestion, error) {
	questionID = strings.TrimSpace(questionID)
	if questionID == "" {
		return nil, fmt.Errorf("question id is required")
	}

	var question models.WrittenQuestion
	err := r.db.QueryRow(`
		SELECT id, topic_id, prompt, COALESCE(source_chunk_id, ''), COALESCE(source_heading, ''), COALESCE(source_page_start, 0),
			COALESCE(source_page_end, 0), COALESCE(llm_model, ''), COALESCE(prompt_version, '')
		FROM written_questions
		WHERE id = ?
	`, questionID).Scan(&question.ID, &question.TopicID, &question.Prompt, &question.SourceChunkID, &question.SourceHeading,
		&question.SourcePageStart, &question.SourcePageEnd, &question.LLMModel, &question.PromptVersion)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &question, nil
}

// WrittenAnswerRecord persists a written answer along with attempt classification
// so independent (initial) scores remain separate from assisted (follow_up) scores.
type WrittenAnswerRecord struct {
	QuestionID    string
	Score         int
	AttemptType   string // "initial" or "follow_up"
	InitialScore  *int
	Feedback      string
	UserAnswer    string
	SourceHeading string
}

func (r *Repository) saveWrittenAnswerRepoTx(tx *sql.Tx, answer WrittenAnswerRecord) error {
	if tx == nil {
		return errors.New("transaction not initialized")
	}
	attemptType := strings.TrimSpace(answer.AttemptType)
	if attemptType == "" {
		attemptType = "initial"
	}
	var initialScore interface{}
	if answer.InitialScore != nil {
		initialScore = *answer.InitialScore
	} else if attemptType == "initial" {
		initialScore = answer.Score
	}
	_, err := tx.Exec(`
		INSERT INTO written_user_answers (id, written_question_id, user_answer, score, attempt_type, initial_score, feedback, source_heading)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`,
		uuid.NewString(),
		answer.QuestionID,
		answer.UserAnswer,
		answer.Score,
		attemptType,
		initialScore,
		answer.Feedback,
		answer.SourceHeading,
	)
	return err
}

// SaveWrittenAnswerAttemptTx stores a scored written response with attempt metadata within a transaction.
func (r *Repository) SaveWrittenAnswerAttemptTx(tx *sql.Tx, answer WrittenAnswerRecord) error {
	answer.QuestionID = strings.TrimSpace(answer.QuestionID)
	if answer.QuestionID == "" {
		return fmt.Errorf("question id is required")
	}
	trimmedAnswer := strings.TrimSpace(answer.UserAnswer)
	if trimmedAnswer == "" {
		return fmt.Errorf("user answer is required")
	}
	if tx == nil {
		return errors.New("transaction not initialized")
	}
	return r.saveWrittenAnswerRepoTx(tx, answer)
}

// SaveWrittenAnswerTx stores a scored unassisted written response within a transaction.
func (r *Repository) SaveWrittenAnswerTx(tx *sql.Tx, answer models.WrittenAnswer) error {
	score := answer.Score
	return r.SaveWrittenAnswerAttemptTx(tx, WrittenAnswerRecord{
		QuestionID:    answer.QuestionID,
		Score:         answer.Score,
		AttemptType:   "initial",
		InitialScore:  &score,
		Feedback:      answer.Feedback,
		UserAnswer:    answer.UserAnswer,
		SourceHeading: answer.SourceHeading,
	})
}

// GetLatestWrittenAnswerAttemptByQuestionID returns the most recently persisted graded answer with attempt metadata.
func (r *Repository) GetLatestWrittenAnswerAttemptByQuestionID(questionID string) (*WrittenAnswerRecord, error) {
	questionID = strings.TrimSpace(questionID)
	if questionID == "" {
		return nil, fmt.Errorf("question id is required")
	}

	var answer WrittenAnswerRecord
	var initialScore sql.NullInt64
	err := r.db.QueryRow(`
		SELECT written_question_id, user_answer, score, COALESCE(attempt_type, 'initial'), initial_score, COALESCE(feedback, ''), COALESCE(source_heading, '')
		FROM written_user_answers
		WHERE written_question_id = ?
		ORDER BY created_at DESC, rowid DESC
		LIMIT 1
	`, questionID).Scan(&answer.QuestionID, &answer.UserAnswer, &answer.Score, &answer.AttemptType, &initialScore, &answer.Feedback, &answer.SourceHeading)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if initialScore.Valid {
		v := int(initialScore.Int64)
		answer.InitialScore = &v
	}
	return &answer, nil
}

// GetInitialWrittenAnswerByQuestionID returns the unassisted initial graded answer for a written question.
func (r *Repository) GetInitialWrittenAnswerByQuestionID(questionID string) (*models.WrittenAnswer, error) {
	questionID = strings.TrimSpace(questionID)
	if questionID == "" {
		return nil, fmt.Errorf("question id is required")
	}

	var answer models.WrittenAnswer
	err := r.db.QueryRow(`
		SELECT written_question_id, user_answer, score, COALESCE(feedback, ''), COALESCE(source_heading, '')
		FROM written_user_answers
		WHERE written_question_id = ? AND COALESCE(attempt_type, 'initial') = 'initial'
		ORDER BY created_at ASC, rowid ASC
		LIMIT 1
	`, questionID).Scan(&answer.QuestionID, &answer.UserAnswer, &answer.Score, &answer.Feedback, &answer.SourceHeading)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &answer, nil
}

// GetLatestWrittenAnswerByQuestionID returns the most recently persisted graded answer for a written question.
func (r *Repository) GetLatestWrittenAnswerByQuestionID(questionID string) (*models.WrittenAnswer, error) {
	rec, err := r.GetLatestWrittenAnswerAttemptByQuestionID(questionID)
	if err != nil || rec == nil {
		return nil, err
	}
	return &models.WrittenAnswer{
		QuestionID:    rec.QuestionID,
		Score:         rec.Score,
		Feedback:      rec.Feedback,
		UserAnswer:    rec.UserAnswer,
		SourceHeading: rec.SourceHeading,
	}, nil
}
