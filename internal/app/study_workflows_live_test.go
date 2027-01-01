//go:build live_llm

package app

import (
	"testing"

	"ai-tutor/internal/llm"

	"github.com/joho/godotenv"
)

// newLiveWorkflowTestApp swaps only the LLM providers to the live endpoints in
// ../../.env while reusing the exact same workflow suite and SQLite test DB.
func newLiveWorkflowTestApp(t *testing.T) *App {
	t.Helper()

	if err := godotenv.Load("../../.env"); err != nil {
		t.Fatalf("failed to load ../../.env: %v", err)
	}

	fastCfg := llm.LoadConfigFromEnvForPrefix("FAST_LLM")
	heavyCfg := llm.LoadConfigFromEnvForPrefix("HEAVY_LLM")
	if fastCfg.BaseURL == "" || fastCfg.APIKey == "" || fastCfg.Model == "" {
		t.Fatalf("FAST_LLM config incomplete in .env (need FAST_LLM_BASE_URL, FAST_LLM_API_KEY, FAST_LLM_MODEL)")
	}
	if heavyCfg.BaseURL == "" || heavyCfg.APIKey == "" || heavyCfg.Model == "" {
		t.Fatalf("HEAVY_LLM config incomplete in .env (need HEAVY_LLM_BASE_URL, HEAVY_LLM_API_KEY, HEAVY_LLM_MODEL)")
	}

	t.Logf("FAST_LLM: model=%s base_url=%s", fastCfg.Model, fastCfg.BaseURL)
	t.Logf("HEAVY_LLM: model=%s base_url=%s", heavyCfg.Model, heavyCfg.BaseURL)

	fastProvider := llm.NewProvider(fastCfg)
	heavyProvider := llm.NewProvider(heavyCfg)
	return newWorkflowAppWithProviders(t, fastProvider, heavyProvider)
}

func TestLiveWorkflow_StandardReadingQuizFlashcardsReview(t *testing.T) {
	runWorkflowStandardQuizFlashcardsReview(t, newLiveWorkflowTestApp(t), "live-wf")
}

func TestLiveWorkflow_ExaminerOnlyReadingAndWrittenAssessment(t *testing.T) {
	runWorkflowExaminerOnlyWrittenAssessment(t, newLiveWorkflowTestApp(t), "live-wf", nil)
}

func TestLiveWorkflow_FastFlowFailedQuizSocraticRescue(t *testing.T) {
	runWorkflowFastFlowFailedQuizSocraticRescue(t, newLiveWorkflowTestApp(t), "live-wf")
}

func TestLiveWorkflow_ClassicFlowFailedQuizRereadAndDiagnosis(t *testing.T) {
	runWorkflowClassicFlowFailedQuizRereadAndDiagnosis(t, newLiveWorkflowTestApp(t), "live-wf")
}

func TestLiveWorkflow_FeynmanReflectionAndStudyNotes(t *testing.T) {
	runWorkflowFeynmanReflectionAndStudyNotes(t, newLiveWorkflowTestApp(t), "live-wf")
}
