package study

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"ai-tutor/internal/db"
	"ai-tutor/internal/models"
	"ai-tutor/internal/utils"

	"github.com/google/uuid"
)

// GenerateComprehensiveExam generates a short-answer written assessment question
// synthesized from quiz questions or from the raw text of a notebook's page range (no RAG / ONNX).
func (s *StudyService) GenerateComprehensiveExam(notebookID string, startPage, endPage int) map[string]interface{} {
	return s.GenerateVivaExam(notebookID, startPage, endPage, "")
}

// GenerateVivaExam generates a viva question from either a quiz task or page range.
func (s *StudyService) GenerateVivaExam(notebookID string, startPage, endPage int, quizTaskID string) map[string]interface{} {
	notebookID = strings.TrimSpace(notebookID)
	quizTaskID = strings.TrimSpace(quizTaskID)
	if notebookID == "" && quizTaskID == "" {
		return map[string]interface{}{"error": "notebook ID or quiz task ID is required"}
	}

	notebookTitle := notebookID
	var quizQuestions []models.QuizTaskQuestion

	// If quizTaskID is provided, attempt to load questions from the quiz task
	if quizTaskID != "" {
		task, err := s.repo.GetTaskByID(quizTaskID)
		if err == nil {
			if notebookID == "" {
				notebookID = task.NotebookID
			}
			if startPage <= 0 {
				startPage = task.StartPage
			}
			if endPage <= 0 {
				endPage = task.EndPage
			}

			if task.TaskType == models.StudyTaskTypeMilestoneExam {
				if compiledPayload, cErr := CompileMilestonePayload(s.repo, &task); cErr == nil && len(compiledPayload.Questions) > 0 {
					quizQuestions = compiledPayload.Questions
				}
			} else if strings.TrimSpace(task.PayloadJSON) != "" {
				var payload models.QuizTaskPayload
				if uErr := json.Unmarshal([]byte(task.PayloadJSON), &payload); uErr == nil && len(payload.Questions) > 0 {
					quizQuestions = payload.Questions
				}
			}
		}
	}

	if nb, nbErr := s.repo.GetNotebookByID(notebookID); nbErr == nil && nb != nil && strings.TrimSpace(nb.Title) != "" {
		notebookTitle = strings.TrimSpace(nb.Title)
	}

	var prompt string
	var llm LLMProvider
	var tier string

	if len(quizQuestions) > 0 {
		// MCQ-derived Viva Synthesis
		rawContextText := buildContextTextFromQuizQuestions(quizQuestions)
		llm, tier = s.selectLLM(rawContextText)
		if llm == nil {
			return map[string]interface{}{"error": "no LLM provider available (tier: " + tier + ")"}
		}

		limits := llm.GetLimits()
		templatePrompt := buildVivaFromQuizPrompt(notebookTitle, startPage, endPage, "")
		availableBudget, err := CalculateAvailableContextBudget(limits.MaxInputTokens, templatePrompt)
		if err != nil {
			return map[string]interface{}{"error": err.Error()}
		}

		contextText, err := BudgetTextSample(rawContextText, availableBudget)
		if err != nil {
			return map[string]interface{}{"error": err.Error()}
		}
		if strings.TrimSpace(contextText) == "" {
			return map[string]interface{}{"error": fmt.Sprintf("no quiz context fits within configured Max Input Tokens (%d)", limits.MaxInputTokens)}
		}

		prompt = buildVivaFromQuizPrompt(notebookTitle, startPage, endPage, contextText)
	} else {
		if startPage <= 0 || endPage <= 0 || endPage < startPage {
			return map[string]interface{}{"error": fmt.Sprintf("invalid page range: start=%d end=%d", startPage, endPage)}
		}

		contextChunks, tokenCount, err := s.buildPageBoundedContext(notebookID, startPage, endPage)
		if err != nil {
			return map[string]interface{}{"error": err.Error()}
		}
		if len(contextChunks) == 0 {
			nb, nbErr := s.repo.GetNotebookByID(notebookID)
			if nbErr == nil && nb != nil && nb.StartPage > 0 && nb.EndPage > 0 {
				return map[string]interface{}{
					"error": fmt.Sprintf("no content found in page range %d-%d (notebook content is on pages %d-%d)", startPage, endPage, nb.StartPage, nb.EndPage),
				}
			}
			return map[string]interface{}{"error": fmt.Sprintf("no content found in page range %d-%d", startPage, endPage)}
		}

		rawContextText := buildContextTextFromChunks(contextChunks)
		llm, tier = s.selectLLM(rawContextText)
		if llm == nil {
			return map[string]interface{}{"error": "no LLM provider available (tier: " + tier + ")"}
		}

		limits := llm.GetLimits()
		templatePrompt := buildComprehensiveExamPrompt(notebookTitle, startPage, endPage, "")
		availableBudget, err := CalculateAvailableContextBudget(limits.MaxInputTokens, templatePrompt)
		if err != nil {
			return map[string]interface{}{"error": err.Error()}
		}

		budgetedChunks, err := BudgetChunksToLimit(contextChunks, availableBudget)
		if err != nil {
			return map[string]interface{}{"error": err.Error()}
		}
		if len(budgetedChunks) == 0 {
			return map[string]interface{}{"error": fmt.Sprintf("no content chunks fit within configured Max Input Tokens (%d)", limits.MaxInputTokens)}
		}
		contextText := buildContextTextFromChunks(budgetedChunks)

		utils.Warnf("[EXAMINER] generate_exam notebookID=%s page_range=%d-%d total_chunks=%d included_chunks=%d est_tokens=%d max_input=%d tier=%s model=%s",
			notebookID, startPage, endPage, len(contextChunks), len(budgetedChunks), tokenCount, limits.MaxInputTokens, tier, providerModelName(llm))

		prompt = buildComprehensiveExamPrompt(notebookTitle, startPage, endPage, contextText)
	}

	raw, err := llm.GenerateAnswer(prompt)
	if err != nil {
		formattedErr := s.FormatLLMError(err, tier)
		return map[string]interface{}{"error": formattedErr.Error()}
	}
	parsed, err := parseShortAnswerPromptLLMResponse(raw)
	if err != nil {
		return map[string]interface{}{"error": "exam prompt parsing failed: " + err.Error()}
	}
	questionPrompt := strings.TrimSpace(parsed.Prompt)
	if questionPrompt == "" {
		return map[string]interface{}{"error": "exam prompt generation returned empty question"}
	}

	tx, err := s.repo.Begin()
	if err != nil {
		return map[string]interface{}{"error": "failed to start database transaction: " + err.Error()}
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	syntheticTopicID := fmt.Sprintf("comprehensive-%s-p%d-%d", notebookID, startPage, endPage)

	if err := s.repo.EnsureTopicsBatchTx(tx, []db.TopicBatchItem{{
		TopicID: syntheticTopicID,
		Title:   fmt.Sprintf("Comprehensive %s p%d-%d", notebookID, startPage, endPage),
	}}); err != nil {
		utils.Warnf("failed to create synthetic topic %s for comprehensive exam in notebook %s: %v", syntheticTopicID, notebookID, err)
		return map[string]interface{}{"error": "failed to create synthetic topic for comprehensive exam: " + err.Error()}
	}

	question := models.WrittenQuestion{
		ID:              uuid.NewString(),
		TopicID:         syntheticTopicID,
		Prompt:          questionPrompt,
		SourcePageStart: startPage,
		SourcePageEnd:   endPage,
		LLMModel:        providerModelName(llm),
		PromptVersion:   "comprehensive-exam-v2",
	}
	if err := s.repo.CreateWrittenQuestionTx(tx, question); err != nil {
		return map[string]interface{}{"error": "failed to persist comprehensive exam question: " + err.Error()}
	}

	if err := tx.Commit(); err != nil {
		return map[string]interface{}{"error": "failed to commit database transaction: " + err.Error()}
	}
	committed = true

	return map[string]interface{}{
		"questionID":        question.ID,
		"prompt":            question.Prompt,
		"topicID":           syntheticTopicID,
		"notebook_id":       notebookID,
		"start_page":        startPage,
		"end_page":          endPage,
		"llm_tier":          tier,
		"source_page_start": startPage,
		"source_page_end":   endPage,
	}
}

func buildContextTextFromQuizQuestions(questions []models.QuizTaskQuestion) string {
	var b strings.Builder
	for i, q := range questions {
		fmt.Fprintf(&b, "Question %d: %s\n", i+1, strings.TrimSpace(q.Prompt))
		if strings.TrimSpace(q.CorrectAnswer) != "" {
			fmt.Fprintf(&b, "Correct Answer: %s\n", strings.TrimSpace(q.CorrectAnswer))
		}
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

func buildVivaFromQuizPrompt(notebookTitle string, startPage, endPage int, quizContext string) string {
	var b strings.Builder
	b.WriteString("You are an expert AI tutor conducting an oral viva examination.\n")
	fmt.Fprintf(&b, "The student just answered the following multiple-choice questions from pages %d-%d of notebook '%s'.\n\n",
		startPage, endPage, notebookTitle)

	b.WriteString(`Return STRICT JSON only in this shape: {"prompt":"..."}.` + "\n")
	b.WriteString("Your task is to synthesize ONE open-ended spoken viva question based on the concepts tested in these questions.\n")
	b.WriteString("The viva question must test deep conceptual understanding and intuition—requiring the student to explain the underlying mechanism, why/how a principle works, or how concepts connect in plain words, without asking for mathematical formula memorization.\n\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Ask exactly one clear synthesis question.\n")
	b.WriteString("- Target core concepts, intuition, mechanisms, and cause-and-effect.\n")
	b.WriteString("- Avoid asking for mathematical derivations, formulas, or pure rote recall.\n")
	b.WriteString("- Avoid simple repetition of a multiple-choice question.\n")
	b.WriteString("- Encourage a 30–90 second spoken explanation.\n")
	b.WriteString("- Maximum 35 words.\n")
	b.WriteString("- Do not include answer choices, rubric, hints, preamble, or markdown.\n")
	b.WriteString("\n=== QUIZ QUESTIONS AND CONCEPTS ===\n")
	b.WriteString(quizContext)

	return b.String()
}

func buildComprehensiveExamPrompt(notebookTitle string, startPage, endPage int, contextText string) string {
	var b strings.Builder
	b.WriteString("You are an AI tutor generating one oral viva question.\n")
	fmt.Fprintf(&b, "Generate exactly ONE high-quality question based ONLY on the supplied material from pages %d-%d of notebook '%s'.\n",
		startPage, endPage, notebookTitle)

	b.WriteString(`Return STRICT JSON only in this shape: {"prompt":"..."}.` + "\n")
	b.WriteString("Test genuine conceptual understanding and intuition rather than definition or formula recall. Target the most important concept or mechanism in the material. Require the student to explain WHY/HOW, apply the concept, predict an outcome, or explain cause and effect in plain terms.\n\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Ask exactly one clear question.\n")
	b.WriteString("- Focus on conceptual understanding, mechanisms, and intuition, not formulas or mathematical derivations.\n")
	b.WriteString("- Use ONLY information supported by the supplied material; do not rely on outside knowledge.\n")
	b.WriteString("- Avoid trivial factual recall, yes/no questions, and questions answerable by copying a sentence.\n")
	b.WriteString("- Encourage a 30–90 second spoken explanation.\n")
	b.WriteString("- Maximum 35 words.\n")
	b.WriteString("- Do not include answer choices, rubric, hints, preamble, or markdown.\n")
	b.WriteString("\n=== SOURCE MATERIAL ===\n")
	b.WriteString(contextText)

	return b.String()
}

// CreateInstantExamQuestion persists a caller-supplied generic teach-back prompt
// with zero LLM calls so it shares the exact same Examiner grading and follow-up pipeline.
func (s *StudyService) CreateInstantExamQuestion(notebookID string, startPage, endPage int, prompt string) map[string]interface{} {
	notebookID = strings.TrimSpace(notebookID)
	prompt = strings.TrimSpace(prompt)
	if notebookID == "" {
		return map[string]interface{}{"error": "notebook ID is required"}
	}
	if startPage <= 0 || endPage <= 0 || endPage < startPage {
		return map[string]interface{}{"error": fmt.Sprintf("invalid page range: start=%d end=%d", startPage, endPage)}
	}
	if prompt == "" {
		return map[string]interface{}{"error": "prompt is required"}
	}

	tx, err := s.repo.Begin()
	if err != nil {
		return map[string]interface{}{"error": "failed to start database transaction: " + err.Error()}
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	syntheticTopicID := fmt.Sprintf("comprehensive-%s-p%d-%d", notebookID, startPage, endPage)
	if err := s.repo.EnsureTopicsBatchTx(tx, []db.TopicBatchItem{{
		TopicID: syntheticTopicID,
		Title:   fmt.Sprintf("Comprehensive %s p%d-%d", notebookID, startPage, endPage),
	}}); err != nil {
		return map[string]interface{}{"error": "failed to create synthetic topic for instant prompt: " + err.Error()}
	}

	question := models.WrittenQuestion{
		ID:              uuid.NewString(),
		TopicID:         syntheticTopicID,
		Prompt:          prompt,
		SourcePageStart: startPage,
		SourcePageEnd:   endPage,
		LLMModel:        "instant-prompt",
		PromptVersion:   "instant-teachback-v1",
	}
	if err := s.repo.CreateWrittenQuestionTx(tx, question); err != nil {
		return map[string]interface{}{"error": "failed to persist instant prompt question: " + err.Error()}
	}
	if err := tx.Commit(); err != nil {
		return map[string]interface{}{"error": "failed to commit database transaction: " + err.Error()}
	}
	committed = true

	return map[string]interface{}{
		"questionID":        question.ID,
		"prompt":            question.Prompt,
		"topicID":           syntheticTopicID,
		"notebook_id":       notebookID,
		"start_page":        startPage,
		"end_page":          endPage,
		"llm_tier":          "instant",
		"source_page_start": startPage,
		"source_page_end":   endPage,
	}
}

func (s *StudyService) loadQuestionSourceContext(question *models.WrittenQuestion, tokenBudget int) (string, error) {
	if question == nil || question.SourcePageStart <= 0 || question.SourcePageEnd < question.SourcePageStart {
		return "", nil
	}
	suffix := fmt.Sprintf("-p%d-%d", question.SourcePageStart, question.SourcePageEnd)
	topicID := strings.TrimSpace(question.TopicID)
	if !strings.HasPrefix(topicID, "comprehensive-") || !strings.HasSuffix(topicID, suffix) {
		return "", nil
	}
	notebookID := strings.TrimSuffix(strings.TrimPrefix(topicID, "comprehensive-"), suffix)
	if notebookID == "" {
		return "", fmt.Errorf("could not resolve notebook ID for page-bounded question %s", question.ID)
	}
	chunks, err := s.repo.GetChunksWithContextByNotebookPageRange(notebookID, question.SourcePageStart, question.SourcePageEnd)
	if err != nil {
		return "", fmt.Errorf("failed to load source context for pages %d-%d: %w", question.SourcePageStart, question.SourcePageEnd, err)
	}
	if len(chunks) == 0 {
		return "", fmt.Errorf("no source context found for pages %d-%d", question.SourcePageStart, question.SourcePageEnd)
	}
	substantive := make([]models.ChunkWithContext, 0, len(chunks))
	for _, c := range chunks {
		if !isFrontMatterChunk(c.Text) {
			substantive = append(substantive, c)
		}
	}
	if len(substantive) > 0 {
		chunks = substantive
	}
	if tokenBudget > 0 {
		budgeted, bErr := BudgetChunksToLimit(chunks, tokenBudget)
		if bErr != nil {
			return "", fmt.Errorf("failed to budget source context: %w", bErr)
		}
		if len(budgeted) == 0 {
			return "", fmt.Errorf("no source chunks fit within available token budget (%d)", tokenBudget)
		}
		chunks = budgeted
	}
	return buildContextTextFromChunks(chunks), nil
}

func (s *StudyService) resolvePassingScore(payloadJSON string) (int, error) {
	if strings.TrimSpace(payloadJSON) != "" {
		var payload struct {
			PassingScore int `json:"passing_score"`
		}
		if err := json.Unmarshal([]byte(payloadJSON), &payload); err == nil && payload.PassingScore > 0 {
			return payload.PassingScore, nil
		}
	}
	settings, err := s.repo.GetUserSettings()
	if err != nil {
		return 0, fmt.Errorf("failed to load user settings for passing score: %w", err)
	}
	if settings == nil || settings.QuizPassingScore <= 0 {
		return 0, fmt.Errorf("quiz_passing_score is not configured in user settings")
	}
	return settings.QuizPassingScore, nil
}

// ScoreShortAnswer scores one persisted short-answer prompt and persists the graded answer.
func (s *StudyService) ScoreShortAnswer(questionID, userAnswer string) map[string]interface{} {
	questionID = strings.TrimSpace(questionID)
	userAnswer = strings.TrimSpace(userAnswer)
	if questionID == "" || userAnswer == "" {
		return map[string]interface{}{"error": "question ID and user answer are required"}
	}
	if s.fastLLMProvider == nil {
		return map[string]interface{}{"error": "FAST_LLM provider not initialized"}
	}

	passingScore, err := s.resolvePassingScore("")
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	probeThreshold := int(math.Ceil(float64(passingScore) / 10.0))

	question, err := s.repo.GetWrittenQuestionByID(questionID)
	if err != nil {
		return map[string]interface{}{"error": "failed to fetch written question: " + err.Error()}
	}
	if question == nil {
		return map[string]interface{}{"error": "written question not found"}
	}

	buildScorePrompt := func(sourceBlock string) string {
		return fmt.Sprintf(`You are grading a student's answer in a conceptual assessment.
Return STRICT JSON only in this shape: {"score":number,"probe_hint":"...","probe_question":"...","feedback":"..."}.

Scoring Philosophy & Rubric:
- Score must be an integer from 1 to 10.
- Focus strictly on CONCEPTUAL UNDERSTANDING, intuitive reasoning, and core principles—NOT formulas, equations, math derivations, or rote jargon.
- Do NOT penalize the student for omitting mathematical formulas or textbook jargon if their conceptual explanation is sound.
- Verify every claim strictly against the Source Material below. Do NOT award points for confident assertions or plausible-sounding claims that are not supported by or contradict the source material.
- 1-3 = major conceptual misunderstanding.
- 4-5 = partially correct intuition with notable gaps.
- 6-7 = partial grasp with important missing nuance.
- 8-10 = clear, accurate, and insightful understanding.

Follow-up Probe Rules (generate BEFORE writing feedback, for score < %d):
- If score < %d, provide:
  - "probe_hint": ONE short sentence nudging which criterion or angle was under-explained WITHOUT revealing expected-answer keywords or the missing facts.
  - "probe_question": ONE crisp, targeted follow-up question forcing the student to retrieve the missing piece from memory without leaking expected-answer keywords.
- If score >= %d, set both "probe_hint" and "probe_question" to "".

Feedback Guidelines:
- Keep the feedback CONCISE, direct, and easy to read (avoid lengthy walls of text or unnecessary fluff).
- Format in clean Markdown with clear headers and bullet points.
- Use plain language and intuitive mental models. Format key terms with inline backticks (e.g., `+"`term`"+`).
- If any math is strictly needed, use $inline$ or $$display$$—never bare parentheses for math equations.
- Feedback structure (keep each section concise, 2-4 sentences or short bullet points):
  ### Evaluation
  - **What was done well**: Key concepts or intuitions the student understood correctly.
  - **Gaps and misunderstandings**: Specific conceptual gaps or misconceptions (do not critique lack of formulas).
  ### Expected Answer
  A concise, intuitive explanation of the core concept and mechanism in plain English (2-4 sentences max).
%s
Question: %s
Student answer: %s`, probeThreshold, probeThreshold, probeThreshold, sourceBlock, question.Prompt, userAnswer)
	}

	limits := s.fastLLMProvider.GetLimits()
	templatePrompt := buildScorePrompt("")
	availableBudget, err := CalculateAvailableContextBudget(limits.MaxInputTokens, templatePrompt)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}

	sourceCtx, err := s.loadQuestionSourceContext(question, availableBudget)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	sourceBlock := ""
	if sourceCtx != "" {
		sourceBlock = fmt.Sprintf("\nSource Material (authoritative truth — verify every claim strictly against this):\n%s\n", sourceCtx)
	}

	scorePrompt := buildScorePrompt(sourceBlock)

	raw, err := s.fastLLMProvider.GenerateAnswer(scorePrompt)
	if err != nil {
		formattedErr := s.FormatLLMError(err, "fast")
		return map[string]interface{}{"error": formattedErr.Error()}
	}
	parsed, err := parseShortAnswerScoreLLMResponse(raw)
	if err != nil {
		return map[string]interface{}{"error": "short-answer scoring parse failed: " + err.Error()}
	}
	score := *parsed.Score
	probeHint := ""
	probeQuestion := ""
	if score*10 < passingScore {
		probeHint = strings.TrimSpace(parsed.ProbeHint)
		probeQuestion = strings.TrimSpace(parsed.ProbeQuestion)
	}

	tx, err := s.repo.Begin()
	if err != nil {
		return map[string]interface{}{"error": "failed to begin transaction: " + err.Error()}
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	writtenAnswer := db.WrittenAnswerRecord{
		QuestionID:    question.ID,
		Score:         score,
		AttemptType:   "initial",
		InitialScore:  &score,
		Feedback:      strings.TrimSpace(parsed.Feedback),
		UserAnswer:    userAnswer,
		SourceHeading: question.SourceHeading,
	}
	if err := s.repo.SaveWrittenAnswerAttemptTx(tx, writtenAnswer); err != nil {
		return map[string]interface{}{"error": "failed to save written answer: " + err.Error()}
	}
	if err := tx.Commit(); err != nil {
		return map[string]interface{}{"error": "failed to commit transaction: " + err.Error()}
	}
	committed = true

	return map[string]interface{}{
		"question_id":       question.ID,
		"prompt":            question.Prompt,
		"score":             score,
		"attempt_type":      "initial",
		"passing_score":     passingScore,
		"feedback":          strings.TrimSpace(parsed.Feedback),
		"probe_hint":        probeHint,
		"probe_question":    probeQuestion,
		"source_page_start": question.SourcePageStart,
		"source_page_end":   question.SourcePageEnd,
		"source_heading":    question.SourceHeading,
	}
}

// ScoreShortAnswerFollowUp grades a single ephemeral follow-up turn strictly against
// the source material without rewarding confident pushback that contradicts the text.
func (s *StudyService) ScoreShortAnswerFollowUp(questionID, initialAnswer, followUpAnswer, priorProbe string) map[string]interface{} {
	questionID = strings.TrimSpace(questionID)
	initialAnswer = strings.TrimSpace(initialAnswer)
	followUpAnswer = strings.TrimSpace(followUpAnswer)
	priorProbe = strings.TrimSpace(priorProbe)
	if questionID == "" || initialAnswer == "" || followUpAnswer == "" {
		return map[string]interface{}{"error": "question ID, initial answer, and follow-up answer are required"}
	}
	if s.fastLLMProvider == nil {
		return map[string]interface{}{"error": "FAST_LLM provider not initialized"}
	}

	question, err := s.repo.GetWrittenQuestionByID(questionID)
	if err != nil {
		return map[string]interface{}{"error": "failed to fetch written question: " + err.Error()}
	}
	if question == nil {
		return map[string]interface{}{"error": "written question not found"}
	}

	buildFollowUpPrompt := func(sourceBlock string) string {
		return fmt.Sprintf(`You are re-grading a student's conceptual explanation after ONE targeted follow-up turn.
Return STRICT JSON only in this shape: {"score":number,"feedback":"..."}.

Strict Anti-Sycophancy Rules:
- Score must be an integer from 1 to 10 based on the combined accuracy of Attempt 1 + Attempt 2.
- If the student pushes back or disagrees with your prior evaluation, verify strictly against the Source Material above. Do NOT raise the score just because the student sounds confident—only raise it if the claim is genuinely supported by the source material.
- Do NOT penalize for omitting formulas or textbook jargon when intuition is sound.

Feedback structure (concise Markdown):
### Evaluation
- **What improved**: Key points clarified or corrected in Attempt 2.
- **Remaining gaps**: Any conceptual gaps or inaccuracies still present (say "None" if fully accurate).
### Expected Answer
A concise, intuitive explanation in plain English (2-4 sentences max).
%s
Original Question: %s
Attempt 1: %s
Follow-up Probe Asked: %s
Attempt 2 (Follow-up / Clarification): %s`, sourceBlock, question.Prompt, initialAnswer, priorProbe, followUpAnswer)
	}

	limits := s.fastLLMProvider.GetLimits()
	templatePrompt := buildFollowUpPrompt("")
	availableBudget, err := CalculateAvailableContextBudget(limits.MaxInputTokens, templatePrompt)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}

	sourceCtx, err := s.loadQuestionSourceContext(question, availableBudget)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	sourceBlock := ""
	if sourceCtx != "" {
		sourceBlock = fmt.Sprintf("\nSource Material (authoritative truth — verify every claim and pushback strictly against this):\n%s\n", sourceCtx)
	}

	scorePrompt := buildFollowUpPrompt(sourceBlock)

	raw, err := s.fastLLMProvider.GenerateAnswer(scorePrompt)
	if err != nil {
		formattedErr := s.FormatLLMError(err, "fast")
		return map[string]interface{}{"error": formattedErr.Error()}
	}
	parsed, err := parseShortAnswerScoreLLMResponse(raw)
	if err != nil {
		return map[string]interface{}{"error": "follow-up scoring parse failed: " + err.Error()}
	}
	score := *parsed.Score

	var initialScore *int
	if initAns, initErr := s.repo.GetInitialWrittenAnswerByQuestionID(question.ID); initErr == nil && initAns != nil {
		v := initAns.Score
		initialScore = &v
	}

	combinedAnswer := initialAnswer + "\n\n[Follow-up]\n" + followUpAnswer
	tx, err := s.repo.Begin()
	if err != nil {
		return map[string]interface{}{"error": "failed to begin transaction: " + err.Error()}
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	writtenAnswer := db.WrittenAnswerRecord{
		QuestionID:    question.ID,
		Score:         score,
		AttemptType:   "follow_up",
		InitialScore:  initialScore,
		Feedback:      strings.TrimSpace(parsed.Feedback),
		UserAnswer:    combinedAnswer,
		SourceHeading: question.SourceHeading,
	}
	if err := s.repo.SaveWrittenAnswerAttemptTx(tx, writtenAnswer); err != nil {
		return map[string]interface{}{"error": "failed to save follow-up written answer: " + err.Error()}
	}
	if err := tx.Commit(); err != nil {
		return map[string]interface{}{"error": "failed to commit transaction: " + err.Error()}
	}
	committed = true

	resp := map[string]interface{}{
		"question_id":       question.ID,
		"prompt":            question.Prompt,
		"score":             score,
		"attempt_type":      "follow_up",
		"feedback":          strings.TrimSpace(parsed.Feedback),
		"source_page_start": question.SourcePageStart,
		"source_page_end":   question.SourcePageEnd,
		"source_heading":    question.SourceHeading,
	}
	if initialScore != nil {
		resp["initial_score"] = *initialScore
	}
	return resp
}

// CompleteExaminerTask completes a queued examiner_only check task using the latest
// persisted Examiner WrittenAnswer score (server-side authoritative) and applies full
// completion/remediation side effects.
func (s *StudyService) CompleteExaminerTask(taskID, questionID string) map[string]interface{} {
	taskID = strings.TrimSpace(taskID)
	questionID = strings.TrimSpace(questionID)
	if taskID == "" {
		return map[string]interface{}{"error": "task ID is required"}
	}
	if questionID == "" {
		return map[string]interface{}{"error": "question ID is required"}
	}

	task, err := s.repo.GetTaskByID(taskID)
	if err != nil {
		return map[string]interface{}{"error": "failed to load task: " + err.Error()}
	}
	if task.Status != models.StudyTaskStatusActive && task.Status != models.StudyTaskStatusPending {
		return map[string]interface{}{"error": fmt.Sprintf("task %s is not active (status=%s)", taskID, task.Status)}
	}

	latestAnswer, err := s.repo.GetLatestWrittenAnswerAttemptByQuestionID(questionID)
	if err != nil {
		return map[string]interface{}{"error": "failed to load written answer: " + err.Error()}
	}
	if latestAnswer == nil {
		return map[string]interface{}{"error": fmt.Sprintf("no graded written answer found for question %s", questionID)}
	}
	if latestAnswer.Score < 1 || latestAnswer.Score > 10 {
		return map[string]interface{}{"error": fmt.Sprintf("invalid persisted score %d for question %s", latestAnswer.Score, questionID)}
	}

	// Preserve the unassisted initial score for mastery/pass evaluation so a
	// follow-up assisted turn cannot silently overwrite the independent score.
	isAssisted := latestAnswer.AttemptType == "follow_up"
	initialScore := latestAnswer.Score
	if isAssisted {
		if initAns, initErr := s.repo.GetInitialWrittenAnswerByQuestionID(questionID); initErr == nil && initAns != nil {
			if initAns.Score < 1 || initAns.Score > 10 {
				return map[string]interface{}{"error": fmt.Sprintf("invalid persisted initial score %d for question %s", initAns.Score, questionID)}
			}
			initialScore = initAns.Score
		} else if latestAnswer.InitialScore != nil {
			if *latestAnswer.InitialScore < 1 || *latestAnswer.InitialScore > 10 {
				return map[string]interface{}{"error": fmt.Sprintf("invalid persisted initial score %d for question %s", *latestAnswer.InitialScore, questionID)}
			}
			initialScore = *latestAnswer.InitialScore
		}
	}

	passingScore, err := s.resolvePassingScore(task.PayloadJSON)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}

	percent := initialScore * 10
	passed := percent >= passingScore

	isRescueRequiz := false
	if strings.TrimSpace(task.PayloadJSON) != "" {
		var payloadMap map[string]interface{}
		if err := json.Unmarshal([]byte(task.PayloadJSON), &payloadMap); err == nil {
			if source, ok := payloadMap["source"].(string); ok && source == "socratic_rescue_requiz" {
				isRescueRequiz = true
			}
		}
	}

	strategy, _ := s.repo.GetRemedialStrategy()
	correctCount := 0
	if passed {
		correctCount = 1
	}
	scoreRes := quizScoringResult{
		correctCount: correctCount,
		totalCount:   1,
		score:        percent,
		passed:       passed,
	}

	tx, err := s.repo.Begin()
	if err != nil {
		return map[string]interface{}{"error": "failed to begin transaction: " + err.Error()}
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if task.Status == models.StudyTaskStatusPending {
		if err := s.repo.ActivateTaskTx(tx, task.ID); err != nil {
			return map[string]interface{}{"error": "failed to activate examiner task: " + err.Error()}
		}
	}

	attempt := models.QuizAttemptRecord{
		ID:          uuid.NewString(),
		TaskID:      task.ID,
		Score:       percent,
		Passed:      passed,
		AnswersJSON: "[]",
		Feedback:    strings.TrimSpace(latestAnswer.Feedback),
		CompletedAt: time.Now().Unix(),
	}

	remediation, err := s.planRemediation(tx, task, &attempt, scoreRes, strategy, isRescueRequiz)
	if err != nil {
		return map[string]interface{}{"error": "failed to plan examiner remediation: " + err.Error()}
	}
	if attempt.Feedback == "" {
		attempt.Feedback = remediation.feedback
	}

	if err := s.repo.SaveQuizAttemptTx(tx, attempt); err != nil {
		return map[string]interface{}{"error": "failed to save examiner attempt: " + err.Error()}
	}

	if err := s.repo.CompleteTaskTx(tx, task.ID, models.CompletionResult{
		Status:    remediation.completionStatus,
		Payload:   "",
		FollowUps: remediation.followUps,
	}); err != nil {
		return map[string]interface{}{"error": "failed to complete examiner task: " + err.Error()}
	}
	if err := tx.Commit(); err != nil {
		return map[string]interface{}{"error": "failed to commit transaction: " + err.Error()}
	}
	committed = true

	var rewards *models.RewardPayload
	if passed {
		if err := s.repo.IncrementStat("quizzes_passed", 1); err != nil {
			utils.Warnf("[EXAMINER] failed to increment quizzes_passed stat: %v", err)
		}
		rewards = s.awardCompletionRewards(task.ID, models.StudyTaskTypeQuiz, percent, percent >= 100)
	} else if isRescueRequiz && task.TopicID != "" {
		settings, sErr := s.repo.GetUserSettings()
		targetWords := 3000
		minWords := 0
		if sErr == nil && settings != nil && settings.TargetSessionWords > 0 {
			targetWords = settings.TargetSessionWords
			minWords = settings.MinSessionWords
		}
		if ensureErr := s.repo.EnsurePendingReadingTaskForNotebook(task.NotebookID, targetWords, minWords); ensureErr != nil {
			utils.Warnf("[EXAMINER] failed to seed next reading task after failed requiz notebookID=%s: %v", task.NotebookID, ensureErr)
		}
	}

	remediationAction := "none"
	followUpTaskID := ""
	if !passed {
		if isRescueRequiz {
			remediationAction = "external_help_required"
		} else if remediation.socraticTaskID != "" {
			remediationAction = "socratic_rescue"
			followUpTaskID = remediation.socraticTaskID
		} else if remediation.rereadTaskID != "" {
			remediationAction = "reread"
			followUpTaskID = remediation.rereadTaskID
		}
	}

	resp := map[string]interface{}{
		"task_id":            task.ID,
		"score":              percent,
		"initial_score":      percent,
		"attempt_type":       latestAnswer.AttemptType,
		"is_assisted":        isAssisted,
		"passed":             passed,
		"passing_score":      passingScore,
		"flashcards_pending": passed && task.TopicID != "" && task.NotebookID != "",
		"remediation_action": remediationAction,
		"follow_up_task_id":  followUpTaskID,
		"rewards":            rewards,
	}
	if isAssisted {
		resp["follow_up_score"] = latestAnswer.Score * 10
	}
	return resp
}
