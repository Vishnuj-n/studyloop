package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ai-tutor/internal/db"
	"ai-tutor/internal/models"
	studypkg "ai-tutor/internal/study"
	"ai-tutor/internal/utils"
)

// CompleteMilestoneExam completes an active MILESTONE_EXAM task via Unified Transition Router.
// ponytail: simplest way to complete milestone task with no flashcard generation.
func (a *App) CompleteMilestoneExam(taskID string, score int) map[string]interface{} {
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	res, err := a.studyService.TransitionTask(context.Background(), studypkg.TransitionRequest{
		TaskID: taskID,
		Event:  studypkg.EventCompleteMilestoneExam,
		Score:  score,
	})
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{"ok": true, "rewards": res.Rewards}
}

func (a *App) GetTask(taskID string) map[string]interface{} {
	repo, errMap := requireRepo(a)
	if errMap != nil {
		return errMap
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return map[string]interface{}{"error": "task ID is required", "code": 400}
	}
	task, err := repo.GetTaskByID(taskID)
	if err != nil {
		return mapTaskError(err)
	}

	// Dynamic compile for MILESTONE_EXAM questions
	if task.TaskType == models.StudyTaskTypeMilestoneExam {
		if quizPayload, err := studypkg.CompileMilestonePayload(repo, &task); err == nil && len(quizPayload.Questions) > 0 {
			if quizPayloadJSON, mErr := json.Marshal(quizPayload); mErr == nil {
				task.PayloadJSON = string(quizPayloadJSON)
			}
		}
	}

	return map[string]interface{}{"task": task}
}

func (a *App) GetTaskContext(taskID string) map[string]interface{} {
	repo, errMap := requireRepo(a)
	if errMap != nil {
		return errMap
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return map[string]interface{}{"error": errTaskIDRequired, "code": 400}
	}
	task, err := repo.GetTaskByID(taskID)
	if err != nil {
		return mapTaskError(err)
	}
	externalPrompt := ""
	if task.TaskType == models.StudyTaskTypeSocraticRemedial {
		var promptErr error
		externalPrompt, promptErr = buildSocraticRemedialPrompt(repo, task)
		if promptErr != nil {
			return map[string]interface{}{"error": promptErr.Error()}
		}
	}

	return map[string]interface{}{
		"task": task,
		"topic": map[string]interface{}{
			"id": task.TopicID,
		},
		"notebook": map[string]interface{}{
			"id": task.NotebookID,
		},
		"external_prompt": externalPrompt,
	}
}

func buildSocraticRemedialPrompt(repo *db.Repository, task models.StudyQueueTask) (string, error) {
	bundle, err := repo.GetReaderTopicBundle(task.TopicID, task.NotebookID)
	if err != nil {
		return "", fmt.Errorf("failed to get reader topic bundle for task %s: %w", task.ID, err)
	}

	var sectionsContent []string
	for _, s := range bundle.Sections {
		if s.Content != "" {
			sectionsContent = append(sectionsContent, s.Content)
		}
	}
	sourceText := strings.Join(sectionsContent, "\n\n")

	bookContext := ""
	notebookTitle := bundle.NotebookTitle
	if notebookTitle != "" {
		bookContext = fmt.Sprintf("Book: %s\n", notebookTitle)
	}

	materialName := "my material"
	if notebookTitle != "" {
		materialName = fmt.Sprintf(`"%s"`, notebookTitle)
	}

	tutorStyle := "socratic"
	userSettings, err := repo.GetUserSettings()
	if err != nil {
		return "", fmt.Errorf("failed to get user settings for task %s: %w", task.ID, err)
	}
	if userSettings != nil && userSettings.TutorStyle != "" {
		tutorStyle = userSettings.TutorStyle
	}

	var directive string
	switch tutorStyle {
	case "direct":
		directive = `You are a direct, concise AI Tutor.

Goal: Help me quickly master the concepts behind my missed quiz questions without fluff.

Instructions:
1. Break down why my answers were incorrect and why the correct answers are right.
2. Clearly explain the missing core rules/definitions in 2-3 bullet points per concept.
3. Finish with 1 targeted check question to verify I understand.`
	case "detailed":
		directive = `You are an expert, comprehensive AI Tutor.

Goal: Provide deep conceptual mastery for the topics I struggled with on my quiz.

Instructions:
1. Pattern Analysis: Group my missed questions by underlying theme/concept.
2. Step-by-step Teaching: Teach each concept in-depth using intuitive analogies, concrete examples, and mental models.
3. Misconception Deconstruction: Walk through why my chosen answers were misleading and clarify the nuances.
4. Active Recall: Ask me 2 new scenario-based practice questions (one at a time) to test my understanding.`
	default: // "socratic" / "adaptive"
		directive = `You are an expert, encouraging, and highly adaptive AI Tutor (Feynman / Socratic method).

My goal is to master the concepts behind the questions I missed on my recent quiz.

Please guide me through an interactive learning session following these steps:

1. Identify the Patterns:
   Analyze the questions I got wrong. Identify the core concepts, misconceptions, or knowledge gaps that caused these mistakes.

2. Teach the Missing Concepts:
   Explain the target concepts simply and clearly. Use relatable analogies, short real-world examples, or mental models so it sticks. Avoid overwhelming jargon and focus strictly on what I missed (do not reteach what I already know).

3. Check for Understanding (Active Recall):
   After explaining, give me ONE brand-new, relevant practice question to test my understanding. Do not give away the answer.

4. Interactive Feedback:
   Wait for my response. Tell me if I am right or wrong, clarify any remaining confusion, and guide me forward step-by-step.

Let's begin with Step 1 and Step 2!`
	}

	promptText := fmt.Sprintf("I studied the material provided below from %s and took an assessment.\n\n%s\n\n", materialName, directive)

	promptText = appendFailedQuestionsSection(promptText, task)

	return promptText + bookContext + "---\n" + sourceText + "\n---", nil
}

func appendFailedQuestionsSection(promptText string, task models.StudyQueueTask) string {
	var payload struct {
		FailedQuestions []models.FailedQuestionDetail `json:"failed_questions"`
	}
	if task.PayloadJSON != "" {
		if err := json.Unmarshal([]byte(task.PayloadJSON), &payload); err != nil {
			utils.Warnf("failed to unmarshal failed questions for task %s: %v", task.ID, err)
		}
	}

	if len(payload.FailedQuestions) > 0 {
		var builder strings.Builder
		builder.WriteString(promptText)
		builder.WriteString("Here are the questions I got wrong:\n")
		for idx, q := range payload.FailedQuestions {
			fmt.Fprintf(&builder, "%d. Question: %s\n", idx+1, q.Prompt)
			if len(q.Options) > 0 {
				fmt.Fprintf(&builder, "   Options: %s\n", strings.Join(q.Options, ", "))
			}
			userAns := q.UserAnswer
			if userAns == "" {
				userAns = "(No answer)"
			}
			fmt.Fprintf(&builder, "   My Answer: %s\n", userAns)
			if feedback := strings.TrimSpace(q.Feedback); feedback != "" {
				fmt.Fprintf(&builder, "   AI Feedback (what I missed): %s\n\n", feedback)
			} else if correct := strings.TrimSpace(q.CorrectAnswer); correct != "" {
				fmt.Fprintf(&builder, "   Correct Answer: %s\n\n", correct)
			} else {
				builder.WriteString("\n")
			}
		}
		return builder.String()
	}
	return promptText
}

func (a *App) GenerateQuizForPageRange(notebookID string, startPage, endPage int) map[string]interface{} {
	if _, errMap := requireRepo(a); errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	return a.studyService.GenerateQuizForPageRange(notebookID, startPage, endPage)
}

func (a *App) SubmitQuizAttemptWithReflection(taskID string, answers []models.QuizAnswer, reflectionText string) map[string]interface{} {
	if _, errMap := requireRepo(a); errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	transitionRes, err := a.studyService.TransitionTask(context.Background(), studypkg.TransitionRequest{
		TaskID:         taskID,
		Event:          studypkg.EventSubmitQuiz,
		QuizAnswers:    answers,
		ReflectionText: reflectionText,
	})
	if err != nil {
		a.recordFlowAudit("ERROR", "quiz_submit", "Quiz submission failed", fmt.Sprintf("taskID=%s err=%v", taskID, err))
		return mapTaskError(err)
	}
	result := transitionRes.QuizResult
	if result == nil {
		a.recordFlowAudit("ERROR", "quiz_submit", "Quiz result missing after transition", fmt.Sprintf("taskID=%s", taskID))
		return map[string]interface{}{"error": "quiz result missing"}
	}
	a.recordFlowAudit("INFO", "quiz_submit", "Quiz attempt submitted", fmt.Sprintf("taskID=%s score=%d passed=%t", taskID, result.Score, result.Passed))
	return map[string]interface{}{
		"result":  *result,
		"rewards": transitionRes.Rewards,
	}
}

// GenerateFlashcards generates flashcards based on a passed quiz task.
// Newly generated cards are future-dated and do not create an immediate review task.
func (a *App) GenerateFlashcards(taskID string) map[string]interface{} {
	repo, errMap := requireRepo(a)
	if errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}

	task, err := repo.GetTaskByID(taskID)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	if task.TaskType != models.StudyTaskTypeQuiz {
		return map[string]interface{}{"error": "task is not a quiz"}
	}

	utils.Warnf("[FLASHCARD_PIPELINE] continue_button_flashcard_generation_started taskID=%s topicID=%s notebookID=%s", taskID, task.TopicID, task.NotebookID)

	cardCount, err := a.studyService.GenerateFlashcardsAfterQuiz(task.NotebookID, task.TopicID, task.StartPage, task.EndPage)
	if err != nil {
		a.recordFlowAudit("ERROR", "flashcard_save", "Flashcard generation failed", fmt.Sprintf("taskID=%s topicID=%s err=%v", taskID, task.TopicID, err))
		utils.Warnf("[FLASHCARD_PIPELINE] flashcard_generation_failed taskID=%s reason=%v", taskID, err)
		if ensureErr := repo.EnsurePendingFlashcardGenerateTask(task.NotebookID, task.TopicID, task.StartPage, task.EndPage, task.Title); ensureErr != nil {
			utils.Warnf("[FLASHCARD_PIPELINE] failed to insert FLASHCARD_GENERATE retry task: %v", ensureErr)
			return map[string]interface{}{"error": fmt.Sprintf("failed to generate flashcards: %v; failed to insert retry task: %v", err, ensureErr)}
		}
		return map[string]interface{}{"error": "failed to generate flashcards: " + err.Error()}
	}
	if cardCount == 0 {
		a.recordFlowAudit("WARN", "flashcard_save", "Flashcard generation persisted 0 cards", fmt.Sprintf("taskID=%s topicID=%s notebookID=%s", taskID, task.TopicID, task.NotebookID))
	} else {
		a.recordFlowAudit("INFO", "flashcard_save", "Flashcards persisted after quiz", fmt.Sprintf("taskID=%s topicID=%s cards=%d", taskID, task.TopicID, cardCount))
	}

	transitionRes, transitionErr := a.studyService.TransitionTask(context.Background(), studypkg.TransitionRequest{
		TaskID:     taskID,
		Event:      studypkg.EventCompleteFlashcards,
		TopicID:    task.TopicID,
		NotebookID: task.NotebookID,
		CardCount:  cardCount,
	})
	if transitionErr != nil {
		utils.Warnf("[FLASHCARD_PIPELINE] failed to execute flashcards transition: %v", transitionErr)
		return map[string]interface{}{"error": "failed to complete transition: " + transitionErr.Error()}
	}

	checkAndInsertMilestoneExam(repo, task)

	utils.Warnf("[FLASHCARD_PIPELINE] flashcard_generation_completed taskID=%s reviewTaskID=%s cardsScheduled=%d", taskID, "", transitionRes.CardsScheduled)
	utils.Warnf("[DASHBOARD] dashboard_redirect_after_generation taskID=%s reviewTaskID=%s cardsScheduled=%d", taskID, "", transitionRes.CardsScheduled)

	return map[string]interface{}{
		"review_task_id":    "",
		"cards_scheduled":   transitionRes.CardsScheduled,
		"flashcards_gen_ok": true,
		"rewards":           transitionRes.Rewards,
	}
}

func checkAndInsertMilestoneExam(repo *db.Repository, task models.StudyQueueTask) {
	if task.NotebookID == "" || task.TopicID == "" {
		return
	}

	if repo.GetEffectiveQuizSynthesisMode(task.NotebookID) == "examiner_only" {
		return
	}

	// Chapter Completion Trigger: only trigger when no PENDING/ACTIVE READING or QUIZ tasks remain for this topic
	hasRemaining, err := repo.HasRemainingTopicStudyTasks(task.TopicID)
	if err != nil || hasRemaining {
		return
	}

	unexamined, err := repo.GetUnexaminedPassedQuizAttemptsByTopic(task.NotebookID, task.TopicID)
	if err != nil || len(unexamined) < 3 {
		return
	}

	insertMilestoneForAttempts(repo, task.NotebookID, unexamined)
}

func insertMilestoneForAttempts(repo *db.Repository, notebookID string, attempts []db.QuizAttemptWithPayload) {
	if len(attempts) == 0 {
		return
	}

	var representativeAttemptID string
	quizzes := make(map[string][]int, len(attempts))
	passingScore := 70
	for _, attempt := range attempts {
		flags, flagErr := studypkg.ComputeCorrectnessFlags(attempt.QuizPayload, attempt.AnswersJSON)
		if flagErr != nil || flags == nil {
			utils.Warnf("[MILESTONE_EXAM] skipped_corrupt_attempt notebookID=%s attemptID=%s err=%v", notebookID, attempt.ID, flagErr)
			continue
		}
		quizzes[attempt.ID] = flags
		if representativeAttemptID == "" {
			representativeAttemptID = attempt.ID
			if attempt.PassingScore > 0 {
				passingScore = attempt.PassingScore
			}
		}
	}

	if len(quizzes) < 3 || representativeAttemptID == "" {
		return
	}

	payload := models.MilestoneExamPayload{
		Quizzes:      quizzes,
		PassingScore: passingScore,
		QuizCount:    len(quizzes),
	}
	inserted, insertErr := repo.InsertMilestoneExamTaskIfMissing(notebookID, representativeAttemptID, payload)
	if insertErr != nil {
		utils.Warnf("[MILESTONE_EXAM] insertion_failed notebookID=%s err=%v", notebookID, insertErr)
	} else if inserted {
		utils.Warnf("[MILESTONE_EXAM] inserted notebookID=%s quizCount=%d", notebookID, len(quizzes))
	}
}


// ---------- Manual Mode endpoints ----------

func (a *App) GenerateManualFlashcards(notebookID string, startPage, endPage int) map[string]interface{} {
	if _, errMap := requireRepo(a); errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	return a.studyService.GenerateManualFlashcards(notebookID, startPage, endPage)
}

func (a *App) GenerateVivaExam(notebookID string, startPage, endPage int, quizTaskID string) map[string]interface{} {
	if _, errMap := requireRepo(a); errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	return a.studyService.GenerateVivaExam(notebookID, startPage, endPage, quizTaskID)
}

func (a *App) GetReviewSession(taskID string, notebookID string) map[string]interface{} {
	if _, errMap := requireRepo(a); errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}

	session, err := a.studyService.GetReviewSession(taskID)
	if err != nil {
		return mapTaskError(err)
	}
	return map[string]interface{}{"session": session}
}

func (a *App) RecordCardReview(taskID, cardID string, rating int) map[string]interface{} {
	if _, errMap := requireRepo(a); errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	remaining, err := a.studyService.RecordCardReview(taskID, cardID, rating)
	if err != nil {
		return mapTaskError(err)
	}
	return map[string]interface{}{"ok": true, "remaining": remaining}
}

// CompleteReviewSession finalizes an active review task and marks it completed via Unified Transition Router.
func (a *App) CompleteReviewSession(taskID string) map[string]interface{} {
	if _, errMap := requireRepo(a); errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	res, err := a.studyService.TransitionTask(context.Background(), studypkg.TransitionRequest{
		TaskID: taskID,
		Event:  studypkg.EventCompleteFlashcardReview,
	})
	if err != nil {
		return mapTaskError(err)
	}
	return map[string]interface{}{"ok": true, "rewards": res.Rewards}
}

// GetFlashcardsDeckOverview returns all flashcards grouped by notebook and topic, along with retention metrics.
func (a *App) GetFlashcardsDeckOverview() map[string]interface{} {
	repo, errMap := requireRepo(a)
	if errMap != nil {
		return errMap
	}
	profileID := a.resolveExplicitActiveProfileID()
	overview, err := repo.GetAllFlashcardsDeckOverview(profileID, db.LocalEndOfDayUnix(time.Now()))
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{
		"metrics":   overview.Metrics,
		"notebooks": overview.Notebooks,
	}
}

// ToggleCardSuspension updates suspension state for an individual flashcard.
func (a *App) ToggleCardSuspension(cardID string, suspended bool) map[string]interface{} {
	repo, errMap := requireRepo(a)
	if errMap != nil {
		return errMap
	}
	if err := repo.SetCardSuspension(cardID, suspended); err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{"ok": true, "card_id": cardID, "suspended": suspended}
}

// ToggleNotebookCards updates suspension state for all flashcards in a notebook.
func (a *App) ToggleNotebookCards(notebookID string, suspended bool) map[string]interface{} {
	repo, errMap := requireRepo(a)
	if errMap != nil {
		return errMap
	}
	if err := repo.SetNotebookCardsSuspension(notebookID, suspended); err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{"ok": true, "notebook_id": notebookID, "suspended": suspended}
}

// UpdateFlashcardContent updates the question and answer of a flashcard.
func (a *App) UpdateFlashcardContent(cardID, prompt, answer string) map[string]interface{} {
	repo, errMap := requireRepo(a)
	if errMap != nil {
		return errMap
	}
	if err := repo.UpdateFlashcardContent(cardID, prompt, answer); err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{"ok": true, "card_id": cardID, "prompt": prompt, "answer": answer}
}

// DeleteFlashcard permanently deletes a flashcard and cleans queue session links.
func (a *App) DeleteFlashcard(cardID string) map[string]interface{} {
	repo, errMap := requireRepo(a)
	if errMap != nil {
		return errMap
	}
	if err := repo.DeleteFlashcardByID(cardID); err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{"ok": true, "card_id": cardID}
}

func (a *App) SuspendFlashcard(taskID, cardID string) map[string]interface{} {
	if _, errMap := requireRepo(a); errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	remaining, err := a.studyService.SuspendFlashcard(taskID, cardID)
	if err != nil {
		return mapTaskError(err)
	}
	return map[string]interface{}{"ok": true, "remaining": remaining}
}

func (a *App) ScoreShortAnswer(questionID, userAnswer string) map[string]interface{} {
	if _, errMap := requireRepo(a); errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	return a.studyService.ScoreShortAnswer(questionID, userAnswer)
}

func (a *App) CreateInstantExamQuestion(notebookID string, startPage, endPage int, prompt string) map[string]interface{} {
	if _, errMap := requireRepo(a); errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	return a.studyService.CreateInstantExamQuestion(notebookID, startPage, endPage, prompt)
}

func (a *App) ScoreShortAnswerFollowUp(questionID, initialAnswer, followUpAnswer, priorProbe string) map[string]interface{} {
	if _, errMap := requireRepo(a); errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	return a.studyService.ScoreShortAnswerFollowUp(questionID, initialAnswer, followUpAnswer, priorProbe)
}

func (a *App) CompleteExaminerTask(taskID, questionID string) map[string]interface{} {
	if _, errMap := requireRepo(a); errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	return a.studyService.CompleteExaminerTask(taskID, questionID)
}


// CompleteRescue completes the socratic rescue session and inserts a re-quiz via Unified Transition Router.
func (a *App) CompleteRescue(taskID string) map[string]interface{} {
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	res, err := a.studyService.TransitionTask(context.Background(), studypkg.TransitionRequest{
		TaskID: taskID,
		Event:  studypkg.EventCompleteSocraticRescue,
	})
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{
		"ok":           true,
		"quiz_task_id": res.NextTaskID,
		"rewards":      res.Rewards,
	}
}

// RetryFlashcardGeneration retries generating flashcards for a failed FLASHCARD_GENERATE task.
func (a *App) RetryFlashcardGeneration(taskID string) map[string]interface{} {
	repo, errMap := requireRepo(a)
	if errMap != nil {
		return errMap
	}
	if a.studyService == nil {
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}

	task, err := repo.GetTaskByID(taskID)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	if task.TaskType != models.StudyTaskTypeFlashcardGenerate {
		return map[string]interface{}{"error": "task is not a flashcard generation retry task"}
	}

	topicID, startPage, endPage, resolveErr := resolveRetryTopicAndBounds(repo, task)
	if resolveErr != nil {
		utils.Warnf("[FLASHCARD_PIPELINE] retry_flashcard_generation_failed taskID=%s reason=no_topics_for_notebook notebookID=%s", taskID, task.NotebookID)
		return map[string]interface{}{"error": resolveErr.Error()}
	}

	utils.Warnf("[FLASHCARD_PIPELINE] retry_flashcard_generation_started taskID=%s topicID=%s notebookID=%s", taskID, topicID, task.NotebookID)

	cardCount, err := a.studyService.GenerateFlashcardsAfterQuiz(task.NotebookID, topicID, startPage, endPage)

	if err != nil {
		utils.Warnf("[FLASHCARD_PIPELINE] retry_flashcard_generation_failed taskID=%s reason=%v", taskID, err)
		_, _ = a.studyService.TransitionTask(context.Background(), studypkg.TransitionRequest{
			TaskID:      taskID,
			Event:       studypkg.EventFailTask,
			ErrorReason: err.Error(),
		})
		return map[string]interface{}{"error": "failed to generate flashcards: " + err.Error()}
	}

	if _, completeErr := a.studyService.TransitionTask(context.Background(), studypkg.TransitionRequest{
		TaskID:     taskID,
		Event:      studypkg.EventCompleteFlashcards,
		TopicID:    topicID,
		NotebookID: task.NotebookID,
		CardCount:  cardCount,
	}); completeErr != nil {
		utils.Warnf("[FLASHCARD_PIPELINE] retry_flashcard_completion_failed taskID=%s reason=%v", taskID, completeErr)
		return map[string]interface{}{"error": "failed to complete flashcard task: " + completeErr.Error()}
	}
	checkAndInsertMilestoneExam(repo, task)
	utils.Infof("[FLASHCARD_PIPELINE] retry_flashcard_generation_completed taskID=%s topicID=%s cardsScheduled=%d", taskID, topicID, cardCount)

	return map[string]interface{}{
		"ok":              true,
		"cards_scheduled": cardCount,
	}
}

func resolveRetryTopicAndBounds(repo *db.Repository, task models.StudyQueueTask) (string, int, int, error) {
	topicID := task.TopicID
	startPage := task.StartPage
	endPage := task.EndPage
	if topicID != "" && startPage > 0 && endPage > 0 && endPage >= startPage {
		return topicID, startPage, endPage, nil
	}

	topics, topicsErr := repo.GetNotebookTopicsWithBounds(task.NotebookID)
	if topicsErr != nil || len(topics) == 0 {
		return "", 0, 0, fmt.Errorf("no topics found for notebook, cannot generate flashcards")
	}
	firstTopic := topics[0]
	if topicID == "" {
		topicID = firstTopic.TopicID
	}
	if startPage <= 0 {
		startPage = firstTopic.StartPage
		if startPage <= 0 {
			startPage = 1
		}
	}
	if endPage <= 0 || endPage < startPage {
		endPage = firstTopic.EndPage
		if endPage <= 0 || endPage < startPage {
			endPage = startPage
		}
	}
	return topicID, startPage, endPage, nil
}
