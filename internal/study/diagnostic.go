package study

import (
	"encoding/json"
	"fmt"
	"strings"

	"ai-tutor/internal/embeddings"
	"ai-tutor/internal/models"
)

const diagnosticPromptSystemTemplate = `You are an expert diagnostic AI tutor.
Analyze the following set of missed multiple-choice assessment questions to identify the underlying conceptual breakdown and pattern of misunderstanding.

Respond ONLY with valid JSON matching this exact structure:
{
  "core_misconception": "1-2 sentences explaining the root mental model error connecting these missed questions.",
  "golden_rule": "A clear, memorable principle or rule from the material to remember.",
  "actionable_tip": "A concise, actionable piece of study advice.",
  "sub_concepts": [
    {
      "name": "Subtopic/Concept Name",
      "mastery_score": 35,
      "status": "Vulnerable"
    }
  ]
}

Rules:
- Do not output markdown code fences (like ` + "```json" + `). Output pure JSON.
- Synthesize the shared root cause across the questions rather than just repeating each answer.
- "status" in sub_concepts must match mastery_score: "Vulnerable" (score < 50), "Needs Review" (50 <= score < %d), or "Mastered" (score >= %d).
`

func buildDiagnosticPromptSystem(passingScore int) string {
	return fmt.Sprintf(diagnosticPromptSystemTemplate, passingScore, passingScore)
}

func expectedSubConceptStatus(score, passingScore int) string {
	if score >= passingScore {
		return "Mastered"
	}
	if score < 50 {
		return "Vulnerable"
	}
	return "Needs Review"
}

// AnalyzeQuizFailure performs an LLM-based root-cause analysis on a set of missed quiz questions.
func (s *StudyService) AnalyzeQuizFailure(bookContent string, failedQuestions []models.FailedQuestionDetail) (*models.QuizDiagnosticResult, error) {
	if len(failedQuestions) == 0 {
		return &models.QuizDiagnosticResult{
			CoreMisconception: "No missed questions detected. Full mastery demonstrated.",
			GoldenRule:        "Continue regular spaced repetition to consolidate retention.",
			ActionableTip:     "Proceed to the next chapter or challenge yourself with the viva examiner.",
			SubConcepts: []models.DiagnosticSubConcept{
				{
					Name:         "Overall Material",
					MasteryScore: 100,
					Status:       "Mastered",
				},
			},
		}, nil
	}

	if s.fastLLMProvider == nil {
		return nil, fmt.Errorf("fast LLM provider not initialized")
	}
	if s.repo == nil {
		return nil, fmt.Errorf("repository not initialized")
	}
	passingScore, err := s.resolvePassingScore("")
	if err != nil {
		return nil, err
	}
	promptSystem := buildDiagnosticPromptSystem(passingScore)

	// Build questions portion first to calculate available token budget for reference material
	var questionsBuilder strings.Builder
	questionsBuilder.WriteString("Missed Questions:\n")
	for i, fq := range failedQuestions {
		fmt.Fprintf(&questionsBuilder, "Question %d:\nPrompt: %s\n", i+1, fq.Prompt)
		if len(fq.Options) > 0 {
			fmt.Fprintf(&questionsBuilder, "Options: %s\n", strings.Join(fq.Options, " | "))
		}
		fmt.Fprintf(&questionsBuilder, "Student's Answer: %s\nCorrect Answer: %s\n\n", fq.UserAnswer, fq.CorrectAnswer)
	}
	questionsText := questionsBuilder.String()

	// Measure baseline prompt overhead (instructions + questions)
	basePromptOverhead := promptSystem + "\n\n" + questionsText
	limits := s.fastLLMProvider.GetLimits()
	overheadTokens, err := embeddings.CountTokens(basePromptOverhead)
	if err != nil {
		return nil, fmt.Errorf("failed to calculate diagnostic prompt tokens: %w", err)
	}

	reserved := 100
	availableBudget := limits.MaxInputTokens - overheadTokens - reserved
	if availableBudget < 0 {
		availableBudget = 0
	}

	trimmedBookContent := strings.TrimSpace(bookContent)
	if trimmedBookContent != "" && availableBudget > 0 {
		if truncated, err := embeddings.TruncateToTokens(trimmedBookContent, availableBudget); err == nil && strings.TrimSpace(truncated) != "" {
			trimmedBookContent = strings.TrimSpace(truncated)
		}
	} else if availableBudget <= 0 {
		trimmedBookContent = ""
	}

	var promptBuilder strings.Builder
	promptBuilder.WriteString(promptSystem)
	promptBuilder.WriteString("\n\n")

	if trimmedBookContent != "" {
		promptBuilder.WriteString("Textbook Reference Material:\n")
		promptBuilder.WriteString(trimmedBookContent)
		promptBuilder.WriteString("\n\n")
	}

	promptBuilder.WriteString(questionsText)

	rawResponse, err := s.fastLLMProvider.GenerateAnswer(promptBuilder.String())
	if err != nil {
		return nil, fmt.Errorf("failed to generate diagnostic from LLM: %w", err)
	}

	cleaned := cleanDiagnosticJSON(rawResponse)
	var result models.QuizDiagnosticResult
	if err := json.Unmarshal([]byte(cleaned), &result); err != nil {
		return nil, fmt.Errorf("failed to parse diagnostic JSON: %w (raw response: %s)", err, rawResponse)
	}

	if err := validateQuizDiagnosticResult(&result, passingScore); err != nil {
		return nil, fmt.Errorf("invalid diagnostic response: %w", err)
	}

	return &result, nil
}

func validateQuizDiagnosticResult(r *models.QuizDiagnosticResult, passingScore int) error {
	if r == nil {
		return fmt.Errorf("result is nil")
	}
	if strings.TrimSpace(r.CoreMisconception) == "" {
		return fmt.Errorf("core_misconception is required")
	}
	if strings.TrimSpace(r.GoldenRule) == "" {
		return fmt.Errorf("golden_rule is required")
	}
	if strings.TrimSpace(r.ActionableTip) == "" {
		return fmt.Errorf("actionable_tip is required")
	}
	for i, sc := range r.SubConcepts {
		if strings.TrimSpace(sc.Name) == "" {
			return fmt.Errorf("sub_concept[%d] name is required", i)
		}
		if sc.MasteryScore < 0 || sc.MasteryScore > 100 {
			return fmt.Errorf("sub_concept[%d] mastery_score %d out of valid range [0, 100]", i, sc.MasteryScore)
		}
		switch sc.Status {
		case "Mastered", "Needs Review", "Vulnerable":
		default:
			return fmt.Errorf("sub_concept[%d] unsupported status %q", i, sc.Status)
		}
		expectedStatus := expectedSubConceptStatus(sc.MasteryScore, passingScore)
		if sc.Status != expectedStatus {
			return fmt.Errorf("sub_concept[%d] status %q does not match mastery_score %d (expected %q for passing_score %d)", i, sc.Status, sc.MasteryScore, expectedStatus, passingScore)
		}
	}
	return nil
}

func cleanDiagnosticJSON(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)

	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start != -1 && end != -1 && end > start {
		return raw[start : end+1]
	}
	return raw
}
