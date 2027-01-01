package study



import (

	"database/sql"

	"encoding/json"

	"fmt"

	"math/rand/v2"

	"strconv"

	"strings"

	"time"



	"ai-tutor/internal/db"

	"ai-tutor/internal/embeddings"

	"ai-tutor/internal/models"

	"ai-tutor/internal/utils"



	"github.com/google/uuid"

)



const maxAutomaticRereadAttempts = 1



// GenerateFlashcardsAfterQuiz generates flashcards after successful quiz completion.

// New cards are future-dated and intentionally excluded from immediate review materialization.

func (s *StudyService) GenerateFlashcardsAfterQuiz(notebookID, topicID string, startPage, endPage int) (int, error) {

	utils.Warnf("[FLASHCARD_PIPELINE] flashcard_generation_started source=quiz_completion notebookID=%s topicID=%s startPage=%d endPage=%d pipeline=fsrs_cards_direct", notebookID, topicID, startPage, endPage)



	// Validate inputs

	notebookID = strings.TrimSpace(notebookID)

	topicID = strings.TrimSpace(topicID)

	if notebookID == "" || topicID == "" {

		utils.Warnf("[FLASHCARD_PIPELINE] flashcard_generation_skipped reason=invalid_inputs notebookID=%s topicID=%s", notebookID, topicID)

		return 0, fmt.Errorf("notebook ID and topic ID are required")

	}

	if startPage <= 0 || endPage <= 0 || endPage < startPage {

		utils.Warnf("[FLASHCARD_PIPELINE] flashcard_generation_skipped reason=invalid_page_range notebookID=%s topicID=%s startPage=%d endPage=%d", notebookID, topicID, startPage, endPage)

		return 0, fmt.Errorf("invalid page range")

	}



	utils.Warnf("[FLASHCARD_PIPELINE] flashcard_auto_flow_confirmation using_page_bounded_context=true page_range=%d-%d no_topic_aggregation=true", startPage, endPage)



	// Generate FSRS flashcards for the topic (bypassing manual sandbox)

	cards, _, _, _, err := s.GenerateFSRSCardsForTopic(topicID, notebookID, startPage, endPage)

	if err != nil {

		utils.Warnf("[FLASHCARD_PIPELINE] flashcard_generation_failed notebookID=%s topicID=%s error=%v", notebookID, topicID, err)

		return 0, err

	}



	cardCount := len(cards)

	utils.Warnf("[FLASHCARD_PIPELINE] flashcard_generation_completed notebookID=%s topicID=%s cardCount=%d", notebookID, topicID, cardCount)

	utils.Warnf("[FLASHCARD_PIPELINE] review_session_skipped notebookID=%s topicID=%s reason=deferred_new_cards_excluded", notebookID, topicID)

	return cardCount, nil

}



// GenerateQuizForPageRange generates a quiz from a notebook's page range.

// This is the manual entry point for exploratory quiz generation.

func (s *StudyService) GenerateQuizForPageRange(notebookID string, startPage, endPage int) map[string]interface{} {

	notebookID = strings.TrimSpace(notebookID)

	if notebookID == "" {

		return map[string]interface{}{"error": "notebook ID is required"}

	}

	if startPage <= 0 || endPage <= 0 || endPage < startPage {

		return map[string]interface{}{"error": fmt.Sprintf("invalid page range: start=%d end=%d", startPage, endPage)}

	}



	contextChunks, tokenCount, err := s.buildPageBoundedContext(notebookID, startPage, endPage)

	if err != nil {

		return map[string]interface{}{"error": err.Error()}

	}

	if len(contextChunks) == 0 {

		return map[string]interface{}{"error": "no content found in page range"}

	}



	// Create synthetic topic for manual quiz

	syntheticTopicID := fmt.Sprintf("quiz-manual-%s-p%d-%d", notebookID, startPage, endPage)

	err = s.repo.EnsureTopicsBatch([]db.TopicBatchItem{{TopicID: syntheticTopicID, Title: fmt.Sprintf("Quiz %s p%d-%d", notebookID, startPage, endPage)}})

	if err != nil {

		return map[string]interface{}{"error": fmt.Sprintf("failed to create synthetic topic: %s", err.Error())}

	}



	// Extract chunk IDs and build chunk text map from context chunks

	chunkIDs := make([]string, 0, len(contextChunks))

	chunkTextByID := make(map[string]string, len(contextChunks))

	for _, chunk := range contextChunks {

		chunkIDs = append(chunkIDs, chunk.ChunkID)

		chunkTextByID[chunk.ChunkID] = strings.TrimSpace(chunk.Text)

	}



	// Use canonical GenerateQuizSync for actual generation

	payload, err := s.GenerateQuizSync(syntheticTopicID, chunkIDs, chunkTextByID)

	if err != nil {

		return map[string]interface{}{"error": fmt.Sprintf("quiz generation failed: %s", err.Error())}

	}



	return map[string]interface{}{

		"questions":     payload.Questions,

		"passing_score": payload.PassingScore,

		"topic_id":      syntheticTopicID,

		"notebook_id":   notebookID,

		"start_page":    startPage,

		"end_page":      endPage,

		"chunk_count":   len(chunkIDs),

		"token_count":   tokenCount,

	}

}



func (s *StudyService) resolveNotebookTitle(topicID string) string {

	notebookTitle := topicID

	if nbID, err := s.repo.GetNotebookIDByTopic(topicID); err != nil || nbID == "" {

		if err != nil {

			utils.Debugf("[QUIZ_PIPELINE] failed to resolve notebook ID for topic %s: %v", topicID, err)

		}

	} else {

		if nb, err := s.repo.GetNotebookByID(nbID); err != nil || nb == nil || nb.Title == "" {

			if err != nil {

				utils.Debugf("[QUIZ_PIPELINE] failed to get notebook by ID %s: %v", nbID, err)

			}

		} else {

			notebookTitle = nb.Title

		}

	}

	return notebookTitle

}



func normalizeChunkIDs(chunkIDs []string) ([]string, error) {

	normalizedChunkIDs := make([]string, 0, len(chunkIDs))

	seen := make(map[string]struct{}, len(chunkIDs))

	for _, id := range chunkIDs {

		trimmed := strings.TrimSpace(id)

		if trimmed == "" {

			continue

		}

		if _, ok := seen[trimmed]; ok {

			continue

		}

		seen[trimmed] = struct{}{}

		normalizedChunkIDs = append(normalizedChunkIDs, trimmed)

	}

	if len(normalizedChunkIDs) == 0 {

		return nil, fmt.Errorf("at least one chunk ID is required")

	}



	const maxChunks = 24

	if len(normalizedChunkIDs) > maxChunks {

		normalizedChunkIDs = normalizedChunkIDs[:maxChunks]

	}

	return normalizedChunkIDs, nil

}



// SelectChunkText selects trimmed compressed or raw chunk text according to PromptCompressionMode.

func SelectChunkText(chunk models.Chunk, mode string) string {

	cleanMode := strings.ToUpper(strings.TrimSpace(mode))

	switch cleanMode {

	case "DISABLED":

		return strings.TrimSpace(chunk.Text)

	case "AUTO", "DYNAMIC", "EXTRACTIVE", "COMPRESSED", "OVER_LIMIT", "ALWAYS", "":

		if text := strings.TrimSpace(chunk.CompressedText); text != "" {

			return text

		}

		return strings.TrimSpace(chunk.Text)

	default:

		// Fall back to raw text on unknown mode

		return strings.TrimSpace(chunk.Text)

	}

}



func (s *StudyService) loadChunkTextFallback(topicID string, mode string) (map[string]string, error) {

	chunks, err := s.repo.GetChunksForTopic(topicID)

	if err != nil {

		return nil, fmt.Errorf("failed to load topic chunks: %w", err)

	}

	chunkTextByID := make(map[string]string, len(chunks))

	for _, chunk := range chunks {

		chunkTextByID[chunk.ID] = SelectChunkText(chunk, mode)

	}

	return chunkTextByID, nil

}



type quizContextResult struct {

	contextParts   []string

	totalWordCount int

	currentTokens  int

	truncatedCount int

}



// isFrontMatterChunk returns true if text consists predominantly of front matter or metadata

// such as copyright notices, ISBN numbers, publisher information, or table of contents listings.

func isFrontMatterChunk(text string) bool {

	lower := strings.ToLower(text)

	if strings.Contains(lower, "licensed to ") || strings.Contains(lower, "manning publications") || strings.Contains(lower, "all rights reserved") {

		return true

	}

	if strings.Contains(lower, "isbn:") || strings.Contains(lower, "development editor:") || strings.Contains(lower, "production editor:") {

		return true

	}

	if strings.Contains(lower, "contents") && strings.Count(lower, "chapter ") >= 2 {

		return true

	}

	return false

}



func buildQuizContext(

	normalizedChunkIDs []string,

	chunkTextByID map[string]string,

	availableBudget int,

) (quizContextResult, error) {

	totalWordCount := 0

	currentTokens := 0

	contextParts := make([]string, 0, len(normalizedChunkIDs))

	truncatedCount := 0



	// Separate substantive chunks from front matter chunks

	substantiveIDs := make([]string, 0, len(normalizedChunkIDs))

	frontMatterIDs := make([]string, 0, len(normalizedChunkIDs))



	for _, chunkID := range normalizedChunkIDs {

		text := strings.TrimSpace(chunkTextByID[chunkID])

		if text == "" {

			continue

		}

		if isFrontMatterChunk(text) {

			frontMatterIDs = append(frontMatterIDs, chunkID)

		} else {

			substantiveIDs = append(substantiveIDs, chunkID)

		}

	}



	targetIDs := substantiveIDs

	// Only fall back to front matter if there were genuinely NO substantive chunks in the entire input

	if len(substantiveIDs) == 0 {

		targetIDs = frontMatterIDs

	}



	for _, chunkID := range targetIDs {

		text := strings.TrimSpace(chunkTextByID[chunkID])

		if text == "" {

			continue

		}

		chunkLine := text + "\n"

		chunkTokens, err := embeddings.CountTokens(chunkLine)

		if err != nil {

			return quizContextResult{}, fmt.Errorf("failed to count tokens for chunk %s: %w", chunkID, err)

		}



		if currentTokens+chunkTokens > availableBudget {

			truncatedCount++

			continue

		}



		totalWordCount += len(strings.Fields(text))

		// ponytail: raw text without chunk_id prefix saves prompt tokens

		contextParts = append(contextParts, text)

		currentTokens += chunkTokens

	}



	if len(contextParts) == 0 {

		if truncatedCount > 0 {

			return quizContextResult{}, fmt.Errorf("all available substantive chunks exceeded token budget (%d)", availableBudget)

		}

		return quizContextResult{}, fmt.Errorf("no chunk context found for quiz generation")

	}



	return quizContextResult{

		contextParts:   contextParts,

		totalWordCount: totalWordCount,

		currentTokens:  currentTokens,

		truncatedCount: truncatedCount,

	}, nil

}



func buildQuizPrompt(notebookTitle string, targetCount int, contextParts []string) string {

	return strings.Join([]string{

		"Generate a multiple-choice comprehension quiz.",

		fmt.Sprintf("Notebook: \"%s\"", notebookTitle),

		fmt.Sprintf("Generate exactly %d questions grounded in the context.", targetCount),

		"",

		"Format each question using this token-efficient syntax (no markdown, no extra commentary):",

		"Q: <concise question focusing on mechanisms, why/how, under 25 words>",

		"+ <exact correct answer (4-10 words)>",

		"- <plausible incorrect distractor 1 (4-10 words)>",

		"- <plausible incorrect distractor 2 (4-10 words)>",

		"- <plausible incorrect distractor 3 (4-10 words)>",

		"",

		"Rules:",

		"1. Exactly 1 correct answer marked with '+' and 3 distractors marked with '-'.",

		"2. Anti-guessing: Keep all 4 options roughly equal length. Never make the correct answer the only detailed option.",

		"3. Focus on mechanisms ('why', 'how', cause-and-effect), not trivia.",

		"",

		"Context:",

		strings.Join(contextParts, "\n"),

	}, "\n")

}



const (

	defaultQuizQuestionCount = 8

	defaultQuizPassingScore  = 70

)



func validateAndConvertQuestions(parsed *quizLLMResponse) []models.QuizTaskQuestion {

	if parsed == nil {

		return nil

	}

	questions := make([]models.QuizTaskQuestion, 0, len(parsed.Questions))

	for _, q := range parsed.Questions {

		if strings.TrimSpace(q.Prompt) == "" || len(q.Options) != 4 || strings.TrimSpace(q.CorrectAnswer) == "" {

			continue

		}

		matchedOption, ok := ResolveCorrectOption(q.CorrectAnswer, q.Options)

		if !ok {

			continue

		}

		shuffledOptions := make([]string, len(q.Options))

		copy(shuffledOptions, q.Options)

		// rand.Shuffle from math/rand/v2 provides fast pseudorandom option shuffling for UI display without crypto overhead

		rand.Shuffle(len(shuffledOptions), func(i, j int) {

			shuffledOptions[i], shuffledOptions[j] = shuffledOptions[j], shuffledOptions[i]

		})

		questions = append(questions, models.QuizTaskQuestion{

			ID:            "q_" + uuid.NewString(),

			Prompt:        strings.TrimSpace(q.Prompt),

			Options:       shuffledOptions,

			CorrectAnswer: matchedOption,

			SourceChunkID: strings.TrimSpace(q.SourceChunkID),

		})

	}

	return questions

}



func (s *StudyService) GenerateQuizSync(topicID string, chunkIDs []string, chunkTextByID map[string]string) (models.QuizTaskPayload, error) {

	topicID = strings.TrimSpace(topicID)

	if topicID == "" {

		return models.QuizTaskPayload{}, fmt.Errorf("topic ID is required")

	}

	if s.fastLLMProvider == nil {

		return models.QuizTaskPayload{}, fmt.Errorf("FAST_LLM provider not initialized")

	}



	notebookTitle := s.resolveNotebookTitle(topicID)



	normalizedChunkIDs, err := normalizeChunkIDs(chunkIDs)

	if err != nil {

		return models.QuizTaskPayload{}, fmt.Errorf("invalid chunk IDs: %w", err)

	}



	// ponytail: fall back to DB lookup if chunkTextByID is nil or empty

	if len(chunkTextByID) == 0 {

		mode := ""

		if userSettings, err := s.repo.GetUserSettings(); err == nil && userSettings != nil {

			mode = userSettings.PromptCompressionMode

		}

		chunkTextByID, err = s.loadChunkTextFallback(topicID, mode)

		if err != nil {

			return models.QuizTaskPayload{}, fmt.Errorf("failed to load fallback chunk text: %w", err)

		}

	}



	// ponytail: select LLM tier dynamically based on combined chunk context size

	var combinedText strings.Builder

	for _, id := range normalizedChunkIDs {

		if text, ok := chunkTextByID[id]; ok {

			combinedText.WriteString(text)

			combinedText.WriteString("\n")

		}

	}



	// Load user settings for quiz preferences (fallback to defaults: 8 questions, 70% passing)

	userQuizCount := defaultQuizQuestionCount

	userPassingScore := defaultQuizPassingScore

	userSettings, err := s.repo.GetUserSettings()

	if err != nil {

		return models.QuizTaskPayload{}, fmt.Errorf("failed to get user settings: %w", err)

	}

	if userSettings != nil {

		if userSettings.QuizQuestionCount > 0 {

			userQuizCount = userSettings.QuizQuestionCount

		}

		if userSettings.QuizPassingScore > 0 {

			userPassingScore = userSettings.QuizPassingScore

		}

	}



	llm, tier := s.selectLLM(combinedText.String())

	if llm == nil {

		return models.QuizTaskPayload{}, fmt.Errorf("no LLM provider available")

	}

	modelName := providerModelName(llm)

	limits := llm.GetLimits()

	maxInputTokens := limits.MaxInputTokens

	utils.Warnf("[QUIZ_PIPELINE] model_limits tier=%s model=%s max_input=%d", tier, modelName, maxInputTokens)



	notebookID := ""
	if s.repo != nil {
		if resolvedID, rErr := s.repo.GetNotebookIDByTopic(topicID); rErr == nil {
			notebookID = resolvedID
		}
	}

	var templatePrompt string
	if s.promptService != nil {
		templatePrompt, _ = s.promptService.BuildPromptWithScope(PromptCategoryQuiz, map[string]string{
			"{CONTENT}":       "",
			"{NUM_QUESTIONS}": fmt.Sprintf("%d", userQuizCount),
			"{TOPIC}":         notebookTitle,
		}, notebookID)
	}
	if templatePrompt == "" {
		templatePrompt = buildQuizPrompt(notebookTitle, userQuizCount, nil)
	}

	availableBudget, err := CalculateAvailableContextBudget(maxInputTokens, templatePrompt)
	if err != nil {
		return models.QuizTaskPayload{}, fmt.Errorf("insufficient token budget: %w", err)
	}

	ctxRes, err := buildQuizContext(normalizedChunkIDs, chunkTextByID, availableBudget)
	if err != nil {
		return models.QuizTaskPayload{}, fmt.Errorf("failed to build quiz context: %w", err)
	}

	utils.Infof("[QUIZ_PIPELINE] built context parts=%d total_words=%d tokens=%d available_budget=%d topic=%s",
		len(ctxRes.contextParts), ctxRes.totalWordCount, ctxRes.currentTokens, availableBudget, topicID)

	if ctxRes.truncatedCount > 0 {
		utils.Warnf("[QUIZ_PIPELINE] chunk_trimming total_chunks=%d included=%d truncated=%d budget_used=%d available=%d",
			len(normalizedChunkIDs), len(ctxRes.contextParts), ctxRes.truncatedCount, ctxRes.currentTokens, availableBudget)
	}

	joinedContext := strings.Join(ctxRes.contextParts, "\n")
	var prompt string
	if s.promptService != nil {
		prompt, _ = s.promptService.BuildPromptWithScope(PromptCategoryQuiz, map[string]string{
			"{CONTENT}":       joinedContext,
			"{NUM_QUESTIONS}": fmt.Sprintf("%d", userQuizCount),
			"{TOPIC}":         notebookTitle,
		}, notebookID)
	}
	if prompt == "" {
		prompt = buildQuizPrompt(notebookTitle, userQuizCount, ctxRes.contextParts)
	}

	raw, err := llm.GenerateAnswer(prompt)

	if err != nil {

		return models.QuizTaskPayload{}, s.FormatLLMError(err, tier)

	}

	parsed, err := parseQuizLLMResponse(raw)

	if err != nil {

		return models.QuizTaskPayload{}, fmt.Errorf("quiz parsing failed: %w", err)

	}



	questions := validateAndConvertQuestions(parsed)

	if len(questions) == 0 {

		return models.QuizTaskPayload{}, fmt.Errorf("no valid questions generated")

	}

	minRequired := userQuizCount
	if minRequired > 3 {
		minRequired = 3
	}
	if len(questions) < minRequired {
		return models.QuizTaskPayload{}, fmt.Errorf("quiz generation returned too few valid questions (%d, minimum %d required)", len(questions), minRequired)
	}



	return models.QuizTaskPayload{Questions: questions, PassingScore: userPassingScore}, nil

}



func (s *StudyService) triggerSocraticRescueHandoffTx(

	tx *sql.Tx,

	task models.StudyQueueTask,

	attempt *models.QuizAttemptRecord,

	failedQuestions []models.FailedQuestionDetail,

) (string, string, bool, models.StudyQueueTask) {

	feedback := "Concept rescue activated. Complete the Socratic session to retry."

	attempt.Feedback = feedback

	manualReviewRecommended := false



	// Safety transaction: Delete only FSRS cards within the failed task's page range
	// to protect purity from rote clutter without wiping other reading sessions.
	var beforeCount, afterCount int
	if countErr := tx.QueryRow(`SELECT COUNT(*) FROM fsrs_cards WHERE topic_id = ?`, task.TopicID).Scan(&beforeCount); countErr != nil {
		utils.Warnf("[SOCRATIC_RESCUE] failed to count FSRS cards before cleanup topicID=%s: %v", task.TopicID, countErr)
	}
	if task.StartPage > 0 && task.EndPage >= task.StartPage {
		if err := s.repo.DeleteFSRSCardsByPageRangeTx(tx, task.TopicID, task.StartPage, task.EndPage); err != nil {
			utils.Warnf("[SOCRATIC_RESCUE] failed to clean up FSRS cards topicID=%s pages=%d-%d: %v — continuing with socratic rescue creation", task.TopicID, task.StartPage, task.EndPage, err)
		}
	} else {
		utils.Warnf("[SOCRATIC_RESCUE] skipping FSRS card cleanup topicID=%s taskID=%s: no valid page range (%d-%d)", task.TopicID, task.ID, task.StartPage, task.EndPage)
	}
	if countErr := tx.QueryRow(`SELECT COUNT(*) FROM fsrs_cards WHERE topic_id = ?`, task.TopicID).Scan(&afterCount); countErr != nil {
		utils.Warnf("[SOCRATIC_RESCUE] failed to count FSRS cards after cleanup topicID=%s: %v", task.TopicID, countErr)
	} else {
		deleted := beforeCount - afterCount
		if deleted < 0 {
			deleted = 0
		}
		utils.Infof("[SOCRATIC_RESCUE] fsrs_cleanup_outcome topicID=%s pages=%d-%d deleted=%d remaining_in_topic=%d", task.TopicID, task.StartPage, task.EndPage, deleted, afterCount)
	}



	// Shift session into Socratic Rescue Lane by generating a SOCRATIC_REMEDIAL task

	socraticTaskID := uuid.NewString()

	socraticPayload, _ := json.Marshal(map[string]interface{}{

		"feedback":         feedback,

		"lane":             "socratic_rescue",

		"mode":             "external_prompt",

		"failed_questions": failedQuestions,

	})

	followUp := models.StudyQueueTask{

		ID:          socraticTaskID,

		NotebookID:  task.NotebookID,

		TopicID:     task.TopicID,

		TaskType:    models.StudyTaskTypeSocraticRemedial,

		Status:      models.StudyTaskStatusPending,

		Priority:    0,

		PayloadJSON: string(socraticPayload),

		StartPage:   task.StartPage,

		EndPage:     task.EndPage,

	}



	return socraticTaskID, feedback, manualReviewRecommended, followUp

}



type quizScoringResult struct {

	correctCount    int

	totalCount      int

	score           int

	passed          bool

	failedQuestions []models.FailedQuestionDetail

}



type remediationOutcome struct {

	followUps               []models.StudyQueueTask

	feedback                string

	rereadTaskID            string

	socraticTaskID          string

	manualReviewRecommended bool

	rereadAttemptCount      int

	completionStatus        models.StudyTaskStatus

}



func (s *StudyService) planRemediation(

	tx *sql.Tx,

	task models.StudyQueueTask,

	attempt *models.QuizAttemptRecord,

	scoreRes quizScoringResult,

	strategy string,

	isRescueRequiz bool,

) (remediationOutcome, error) {

	outcome := remediationOutcome{

		feedback:         "Review the missed concepts and retry the material.",

		completionStatus: models.StudyTaskStatusCompleted,

	}



	if scoreRes.passed {

		outcome.feedback = "Strong work. You can move forward."

		if task.TopicID != "" {

			if err := s.repo.ResetRereadAttemptCountTx(tx, task.TopicID); err != nil {

				return outcome, fmt.Errorf("failed to reset reread attempts: %w", err)

			}

			// Only mark topic as completed if all pages in the topic have been read and completed

			fullyRead, err := s.repo.IsTopicFullyReadTx(tx, task.TopicID)

			if err != nil {

				return outcome, fmt.Errorf("failed to check topic completion: %w", err)

			}

			if fullyRead {

				if err := s.repo.MarkTopicCompletedTx(tx, task.TopicID); err != nil {

					return outcome, fmt.Errorf("failed to mark topic completed: %w", err)

				}

			}

			if task.NotebookID != "" {

				outcome.followUps = append(outcome.followUps, models.StudyQueueTask{

					ID:         uuid.NewString(),

					NotebookID: task.NotebookID,

					TopicID:    task.TopicID,

					TaskType:   models.StudyTaskTypeFlashcardGenerate,

					Status:     models.StudyTaskStatusPending,

					Priority:   0,

					Title:      task.Title,

					StartPage:  task.StartPage,

					EndPage:    task.EndPage,

				})

			}

		}

		return outcome, nil

	}



	if task.TopicID == "" {

		return outcome, nil

	}



	if isRescueRequiz {

		outcome.manualReviewRecommended = true

		outcome.feedback = "This concept requires external review. Your next reading task has been unlocked."

		attempt.Feedback = outcome.feedback



		if err := s.repo.MarkTopicExternalHelpRequiredForRangeTx(tx, task.TopicID, task.EndPage); err != nil {

			return outcome, fmt.Errorf("failed to mark topic as requiring external help: %w", err)

		}

		utils.Warnf("[SOCRATIC_RESCUE] requiz_failed topicID=%s — external help required", task.TopicID)

		return outcome, nil

	}



	if strategy == "FAST" {

		socraticTaskID, feedback, manualReview, followUp := s.triggerSocraticRescueHandoffTx(tx, task, attempt, scoreRes.failedQuestions)

		outcome.socraticTaskID = socraticTaskID

		outcome.feedback = feedback

		outcome.manualReviewRecommended = manualReview

		outcome.followUps = append(outcome.followUps, followUp)

		return outcome, nil

	}



	rereadAttemptCount, err := s.repo.IncrementRereadAttemptCountTx(tx, task.TopicID)

	if err != nil {

		return outcome, fmt.Errorf("failed to increment reread attempts: %w", err)

	}

	outcome.rereadAttemptCount = rereadAttemptCount



	if rereadAttemptCount <= maxAutomaticRereadAttempts {

		rereadTaskID := uuid.NewString()

		feedbackPayload, _ := json.Marshal(map[string]string{"feedback": outcome.feedback})

		outcome.rereadTaskID = rereadTaskID

		outcome.followUps = append(outcome.followUps, models.StudyQueueTask{

			ID:          rereadTaskID,

			NotebookID:  task.NotebookID,

			TopicID:     task.TopicID,

			TaskType:    models.StudyTaskTypeReread,

			Status:      models.StudyTaskStatusPending,

			Priority:    0,

			PayloadJSON: string(feedbackPayload),

			StartPage:   task.StartPage,

			EndPage:     task.EndPage,

		})

		return outcome, nil

	}



	// Strike 3: SOCRATIC_REMEDIAL rescue

	socraticTaskID, feedback, manualReview, followUp := s.triggerSocraticRescueHandoffTx(tx, task, attempt, scoreRes.failedQuestions)

	outcome.socraticTaskID = socraticTaskID

	outcome.feedback = feedback

	outcome.manualReviewRecommended = manualReview

	outcome.followUps = append(outcome.followUps, followUp)

	return outcome, nil

}



func calculateQuizScore(questions []models.QuizTaskQuestion, answers []models.QuizAnswer, passingScore int) quizScoringResult {

	selectedByQuestionID := make(map[string]string, len(answers))

	for _, answer := range answers {

		questionID := strings.TrimSpace(answer.QuestionID)

		if questionID == "" {

			continue

		}

		selectedByQuestionID[questionID] = strings.TrimSpace(answer.Selected)

	}



	correctCount := 0

	var failedQuestions []models.FailedQuestionDetail

	for _, question := range questions {

		selected := strings.TrimSpace(selectedByQuestionID[question.ID])

		if strings.EqualFold(strings.TrimSpace(question.CorrectAnswer), selected) {

			correctCount++

		} else {

			failedQuestions = append(failedQuestions, models.FailedQuestionDetail{

				Prompt:        question.Prompt,

				Options:       question.Options,

				CorrectAnswer: question.CorrectAnswer,

				UserAnswer:    selected,

			})

		}

	}



	totalCount := len(questions)

	score := 0

	if totalCount > 0 {

		score = (correctCount * 100) / totalCount

	}

	passed := score >= passingScore



	return quizScoringResult{

		correctCount:    correctCount,

		totalCount:      totalCount,

		score:           score,

		passed:          passed,

		failedQuestions: failedQuestions,

	}

}



func buildQuizResultPayload(

	taskID string,

	scoreRes quizScoringResult,

	passingScore int,

	feedback string,

	manualReviewRecommended bool,

	rereadAttemptCount int,

	rereadTaskID string,

	socraticTaskID string,

	attemptID string,

	flashcardsPending bool,

) models.QuizResult {

	return models.QuizResult{

		TaskID:                  taskID,

		Score:                   scoreRes.score,

		Passed:                  scoreRes.passed,

		CorrectCount:            scoreRes.correctCount,

		TotalCount:              scoreRes.totalCount,

		PassingScore:            passingScore,

		Feedback:                feedback,

		ManualReviewRecommended: manualReviewRecommended,

		RereadAttemptCount:      rereadAttemptCount,

		MaxRereadAttempts:       maxAutomaticRereadAttempts,

		RereadTaskID:            rereadTaskID,

		SocraticTaskID:          socraticTaskID,

		AttemptRecord:           attemptID,

		FlashcardsPending:       flashcardsPending,

	}

}



func (s *StudyService) SubmitQuizAttempt(taskID string, answers []models.QuizAnswer) (models.QuizResult, error) {

	return s.SubmitQuizAttemptWithReflection(taskID, answers, "")

}



func (s *StudyService) SubmitQuizAttemptWithReflection(taskID string, answers []models.QuizAnswer, reflectionText string) (models.QuizResult, error) {

	taskID = strings.TrimSpace(taskID)

	if taskID == "" {

		return models.QuizResult{}, fmt.Errorf("task ID is required")

	}

	task, err := s.repo.GetTaskByID(taskID)

	if err != nil {

		return models.QuizResult{}, err

	}

	if task.TaskType != models.StudyTaskTypeQuiz && task.TaskType != models.StudyTaskTypeMilestoneExam {

		return models.QuizResult{}, fmt.Errorf("task is not a QUIZ or MILESTONE_EXAM task")

	}

	if task.TaskType == models.StudyTaskTypeMilestoneExam {

		quizPayload, err := CompileMilestonePayload(s.repo, &task)

		if err != nil {

			return models.QuizResult{}, err

		}

		if len(quizPayload.Questions) > 0 {

			quizPayloadJSON, mErr := json.Marshal(quizPayload)

			if mErr != nil {

				return models.QuizResult{}, fmt.Errorf("failed to build milestone exam payload: %w", mErr)

			}

			task.PayloadJSON = string(quizPayloadJSON)

		}

	}

	if task.Status != models.StudyTaskStatusActive {

		return models.QuizResult{}, db.ErrTaskNotActive

	}

	if strings.TrimSpace(task.PayloadJSON) == "" {

		return models.QuizResult{}, fmt.Errorf("quiz payload missing")

	}



	var payload models.QuizTaskPayload

	if err := json.Unmarshal([]byte(task.PayloadJSON), &payload); err != nil {

		return models.QuizResult{}, fmt.Errorf("invalid quiz payload: %w", err)

	}

	if payload.PassingScore <= 0 {

		payload.PassingScore = 70

	}

	if len(payload.Questions) == 0 && payload.Mode != "examiner_only" {

		return models.QuizResult{}, fmt.Errorf("quiz contains no questions")

	}

	scoreRes := calculateQuizScore(payload.Questions, answers, payload.PassingScore)
	if payload.Mode == "examiner_only" {
		// Examiner-only tasks are graded strictly by Examiner (no default-pass 100 hack).
		return models.QuizResult{}, fmt.Errorf("examiner_only tasks must be completed via Examiner")
	}



	answersJSONBytes, err := json.Marshal(answers)

	if err != nil {

		return models.QuizResult{}, fmt.Errorf("failed to encode answers: %w", err)

	}

	attemptID := uuid.NewString()



	strategy, _ := s.repo.GetRemedialStrategy()



	// Evaluate feynman reflection BEFORE opening the database transaction

	// to prevent SQLite connection pool exhaustion / deadlocks during DB reads or LLM calls.

	var reflectionFeedback *models.FeynmanReflectionFeedback

	var reflectionFeedbackJSON string

	if strings.TrimSpace(reflectionText) != "" {
		fb, fbErr := s.EvaluateFeynmanReflection(task.NotebookID, task.StartPage, task.EndPage, reflectionText)
		if fbErr != nil {
			utils.Warnf("[FEYNMAN_REFLECTION] skipping reflection feedback for task %s: %v", task.ID, fbErr)
		} else if fb != nil {
			reflectionFeedback = fb
			if fbBytes, mErr := json.Marshal(fb); mErr == nil {
				reflectionFeedbackJSON = string(fbBytes)
			}
		}
	}





	tx, err := s.repo.Begin()

	if err != nil {

		return models.QuizResult{}, fmt.Errorf("failed to begin quiz transaction: %w", err)

	}

	defer func() { _ = tx.Rollback() }()



	isRescueRequiz := false

	if task.PayloadJSON != "" {

		var payloadMap map[string]interface{}

		if err := json.Unmarshal([]byte(task.PayloadJSON), &payloadMap); err == nil {

			if source, ok := payloadMap["source"].(string); ok && source == "socratic_rescue_requiz" {

				isRescueRequiz = true

			}

		}

	}



	attempt := models.QuizAttemptRecord{

		ID:                 attemptID,

		TaskID:             task.ID,

		Score:              scoreRes.score,

		Passed:             scoreRes.passed,

		AnswersJSON:        string(answersJSONBytes),

		Feedback:           "",

		ReflectionText:     strings.TrimSpace(reflectionText),

		ReflectionFeedback: reflectionFeedbackJSON,

		CompletedAt:        time.Now().Unix(),

	}



	remediation, err := s.planRemediation(tx, task, &attempt, scoreRes, strategy, isRescueRequiz)

	if err != nil {

		return models.QuizResult{}, err

	}

	attempt.Feedback = remediation.feedback



	if err := s.repo.SaveQuizAttemptTx(tx, attempt); err != nil {

		return models.QuizResult{}, fmt.Errorf("failed to save quiz attempt: %w", err)

	}



	if err := s.repo.CompleteTaskTx(tx, task.ID, models.CompletionResult{

		Status:    remediation.completionStatus,

		Payload:   "", // ponytail: preserve original questions payload in study_queue for milestone exams

		FollowUps: remediation.followUps,

	}); err != nil {

		return models.QuizResult{}, err

	}

	// Flashcards are generated AFTER user clicks Continue (not during quiz submission)

	// This prevents blocking the UI on "Scoring..." during flashcard generation

	flashcardsPending := scoreRes.passed && task.TopicID != ""



	if err := tx.Commit(); err != nil {

		return models.QuizResult{}, fmt.Errorf("failed to commit quiz transaction: %w", err)

	}



	// Log quiz scoring completed immediately

	utils.Warnf("[QUIZ] quiz_scoring_completed taskID=%s score=%d passed=%t rereadTaskID=%s flashcardsPending=%t", task.ID, scoreRes.score, scoreRes.passed, remediation.rereadTaskID, flashcardsPending)



	// Log after successful commit to ensure consistency with persisted state

	if scoreRes.passed {

		utils.LogQuizResult(task.ID, scoreRes.score, true, "")

	} else if task.TopicID != "" {

		if isRescueRequiz {

			utils.LogQuizResult(task.ID, scoreRes.score, false, "")

			utils.Warnf("[QUIZ] quiz_failed_requiz_failed notebookID=%s topicID=%s — external help marked", task.NotebookID, task.TopicID)

			settings, sErr := s.repo.GetUserSettings()

			targetWords := 3000

			minWords := 0

			if sErr == nil && settings != nil && settings.TargetSessionWords > 0 {

				targetWords = settings.TargetSessionWords

				minWords = settings.MinSessionWords

			}

			if ensureErr := s.repo.EnsurePendingReadingTaskForNotebook(task.NotebookID, targetWords, minWords); ensureErr != nil {

				utils.Warnf("[QUIZ] failed to seed next reading task after failed requiz notebookID=%s: %v", task.NotebookID, ensureErr)

			}

		} else if remediation.socraticTaskID != "" {

			utils.LogQuizResult(task.ID, scoreRes.score, false, "")

			utils.Warnf("[QUIZ] quiz_failed_socratic_rescue_created notebookID=%s topicID=%s socraticTaskID=%s", task.NotebookID, task.TopicID, remediation.socraticTaskID)

		} else if remediation.rereadTaskID != "" {

			utils.LogRereadInsertion(remediation.rereadTaskID, task.TopicID, strconv.Itoa(remediation.rereadAttemptCount), strconv.Itoa(maxAutomaticRereadAttempts))

			utils.LogQuizResult(task.ID, scoreRes.score, false, remediation.rereadTaskID)

			utils.Warnf("[QUIZ] quiz_failed_reread_created notebookID=%s topicID=%s rereadTaskID=%s", task.NotebookID, task.TopicID, remediation.rereadTaskID)

		} else {

			utils.LogQuizResult(task.ID, scoreRes.score, false, "")

		}

	}



	resultPayload := buildQuizResultPayload(

		task.ID,

		scoreRes,

		payload.PassingScore,

		remediation.feedback,

		remediation.manualReviewRecommended,

		remediation.rereadAttemptCount,

		remediation.rereadTaskID,

		remediation.socraticTaskID,

		attemptID,

		flashcardsPending,

	)

	resultPayload.ReflectionText = strings.TrimSpace(reflectionText)

	resultPayload.ReflectionFeedback = reflectionFeedback

	return resultPayload, nil

}

