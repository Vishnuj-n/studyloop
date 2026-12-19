package study

import (
	"path/filepath"
	"strings"
	"testing"

	"ai-tutor/internal/db"
	"ai-tutor/internal/models"
)

func TestBuildDiagnosticPromptSystem_UsesPassingScoreBoundary(t *testing.T) {
	prompt := buildDiagnosticPromptSystem(80)
	if !strings.Contains(prompt, `"Needs Review" (50 <= score < 80)`) {
		t.Fatalf("expected prompt to use < 80 boundary for Needs Review, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, `"Mastered" (score >= 80)`) {
		t.Fatalf("expected prompt to use >= 80 boundary for Mastered, got:\n%s", prompt)
	}
	if strings.Contains(prompt, "50-70") || strings.Contains(prompt, "> 70") {
		t.Fatalf("expected prompt not to contain hardcoded 70 boundary, got:\n%s", prompt)
	}
}

func TestValidateQuizDiagnosticResult_StatusMatchesMasteryScore(t *testing.T) {
	base := func(score int, status string) *models.QuizDiagnosticResult {
		return &models.QuizDiagnosticResult{
			CoreMisconception: "Confuses correlation with causation.",
			GoldenRule:        "Always check for confounding variables.",
			ActionableTip:     "Review experimental design.",
			SubConcepts: []models.DiagnosticSubConcept{
				{Name: "Confounders", MasteryScore: score, Status: status},
			},
		}
	}

	validCases := []struct {
		name         string
		score        int
		status       string
		passingScore int
	}{
		{"vulnerable_49", 49, "Vulnerable", 70},
		{"needs_review_50", 50, "Needs Review", 70},
		{"needs_review_69", 69, "Needs Review", 70},
		{"mastered_70", 70, "Mastered", 70},
		{"needs_review_79_at_80", 79, "Needs Review", 80},
		{"mastered_80_at_80", 80, "Mastered", 80},
		{"mastered_at_50_when_passing_50", 50, "Mastered", 50},
	}

	for _, tc := range validCases {
		t.Run("valid_"+tc.name, func(t *testing.T) {
			if err := validateQuizDiagnosticResult(base(tc.score, tc.status), tc.passingScore); err != nil {
				t.Fatalf("expected valid result for score=%d status=%q passing=%d, got err: %v", tc.score, tc.status, tc.passingScore, err)
			}
		})
	}

	invalidCases := []struct {
		name         string
		score        int
		status       string
		passingScore int
	}{
		{"70_marked_needs_review", 70, "Needs Review", 70},
		{"69_marked_mastered", 69, "Mastered", 70},
		{"75_marked_mastered_at_80", 75, "Mastered", 80},
		{"49_marked_needs_review", 49, "Needs Review", 70},
		{"50_marked_vulnerable", 50, "Vulnerable", 70},
	}

	for _, tc := range invalidCases {
		t.Run("invalid_"+tc.name, func(t *testing.T) {
			if err := validateQuizDiagnosticResult(base(tc.score, tc.status), tc.passingScore); err == nil {
				t.Fatalf("expected error for mismatched score=%d status=%q passing=%d, got nil", tc.score, tc.status, tc.passingScore)
			}
		})
	}
}

func TestAnalyzeQuizFailure_FailsFastWithoutRepo(t *testing.T) {
	svc := &StudyService{
		fastLLMProvider: &mockNotesLLM{dummyLLM: dummyLLM{model: "test-fast"}},
	}
	_, err := svc.AnalyzeQuizFailure("ref", []models.FailedQuestionDetail{
		{Prompt: "Q1", UserAnswer: "A", CorrectAnswer: "B"},
	})
	if err == nil || !strings.Contains(err.Error(), "repository not initialized") {
		t.Fatalf("expected repository not initialized error, got: %v", err)
	}
}

func TestAnalyzeQuizFailure_UsesConfiguredPassingScore(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "diagnostic_test.db")
	repo, err := db.Init(dbPath, "")
	if err != nil {
		t.Fatalf("failed to init db: %v", err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	settings, err := repo.GetUserSettings()
	if err != nil {
		t.Fatalf("failed to get settings: %v", err)
	}
	settings.QuizPassingScore = 80
	if err := repo.UpdateUserSettings(*settings); err != nil {
		t.Fatalf("failed to update settings: %v", err)
	}

	failed := []models.FailedQuestionDetail{
		{Prompt: "What causes inflation?", Options: []string{"A", "B"}, UserAnswer: "A", CorrectAnswer: "B"},
	}

	// Mismatched against configured passing score 80 -> must fail fast.
	llmMismatch := &mockNotesLLM{
		dummyLLM: dummyLLM{model: "test-fast"},
		response: `{"core_misconception":"m","golden_rule":"g","actionable_tip":"a","sub_concepts":[{"name":"Macro","mastery_score":75,"status":"Mastered"}]}`,
	}
	svc := &StudyService{repo: repo, fastLLMProvider: llmMismatch}
	if _, err := svc.AnalyzeQuizFailure("Some context", failed); err == nil {
		t.Fatalf("expected error when status Mastered disagrees with mastery_score 75 at passing_score 80")
	}
	if !strings.Contains(llmMismatch.lastPrompt, `"Mastered" (score >= 80)`) {
		t.Fatalf("expected prompt to include configured passing score 80, got:\n%s", llmMismatch.lastPrompt)
	}

	// Matching configured passing score 80 -> must succeed.
	llmValid := &mockNotesLLM{
		dummyLLM: dummyLLM{model: "test-fast"},
		response: `{"core_misconception":"m","golden_rule":"g","actionable_tip":"a","sub_concepts":[{"name":"Macro","mastery_score":80,"status":"Mastered"}]}`,
	}
	svc.fastLLMProvider = llmValid
	res, err := svc.AnalyzeQuizFailure("Some context", failed)
	if err != nil {
		t.Fatalf("expected valid diagnostic at boundary score=80, got err: %v", err)
	}
	if len(res.SubConcepts) != 1 || res.SubConcepts[0].Status != "Mastered" {
		t.Fatalf("unexpected diagnostic result: %+v", res)
	}
}
