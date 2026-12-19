package llm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ai-tutor/internal/models"
)

func TestLoadConfigFromEnvForPrefixUsesPrefixedValues(t *testing.T) {
	t.Setenv("FAST_LLM_BASE_URL", "https://fast.example.com")
	t.Setenv("FAST_LLM_API_KEY", "fast-key")
	t.Setenv("FAST_LLM_MODEL", "fast-model")
	t.Setenv("FAST_LLM_TIMEOUT_MS", "1234")

	config := LoadConfigFromEnvForPrefix("FAST_LLM")

	if config.BaseURL != "https://fast.example.com" {
		t.Fatalf("unexpected BaseURL: %s", config.BaseURL)
	}
	if config.APIKey != "fast-key" {
		t.Fatalf("unexpected APIKey: %s", config.APIKey)
	}
	if config.Model != "fast-model" {
		t.Fatalf("unexpected Model: %s", config.Model)
	}
	if config.TimeoutMs != 1234 {
		t.Fatalf("unexpected TimeoutMs: %d", config.TimeoutMs)
	}
}

func TestLoadConfigFromEnvForPrefixFallsBackToLegacyVars(t *testing.T) {
	t.Setenv("LLM_BASE_URL", "https://legacy.example.com")
	t.Setenv("LLM_API_KEY", "legacy-key")
	t.Setenv("LLM_MODEL", "legacy-model")
	t.Setenv("LLM_TIMEOUT_MS", "2345")

	config := LoadConfigFromEnvForPrefix("HEAVY_LLM")

	if config.BaseURL != "https://legacy.example.com" {
		t.Fatalf("unexpected BaseURL: %s", config.BaseURL)
	}
	if config.APIKey != "legacy-key" {
		t.Fatalf("unexpected APIKey: %s", config.APIKey)
	}
	if config.Model != "legacy-model" {
		t.Fatalf("unexpected Model: %s", config.Model)
	}
	if config.TimeoutMs != 2345 {
		t.Fatalf("unexpected TimeoutMs: %d", config.TimeoutMs)
	}
}

func TestGetModelLimitsDefault(t *testing.T) {
	limits := getModelLimits()
	if limits.MaxInputTokens != 4000 {
		t.Errorf("expected default MaxInputTokens to be 4000, got %d", limits.MaxInputTokens)
	}
	if limits.MaxOutputTokens != 2500 {
		t.Errorf("expected default MaxOutputTokens to be 2500, got %d", limits.MaxOutputTokens)
	}
}

func TestGenerateAnswerMaxTokensAndTruncation(t *testing.T) {
	var capturedPayload openAIRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&capturedPayload)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.Header.Get("X-Test-Case"), "length") {
			_, _ = w.Write([]byte(`{
				"choices": [
					{
						"message": {"content": "Truncated content"},
						"finish_reason": "length"
					}
				]
			}`))
			return
		}
		_, _ = w.Write([]byte(`{
			"choices": [
				{
					"message": {"content": "OK response"},
					"finish_reason": "stop"
				}
			]
		}`))
	}))
	defer server.Close()

	cfg := &Config{
		BaseURL: server.URL,
		APIKey:  "sk-test",
		Model:   "test-model",
		Limits:  ModelLimits{MaxInputTokens: 4000, MaxOutputTokens: 2500},
	}
	provider := NewProvider(cfg)

	resp, err := provider.GenerateAnswer("Test prompt")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != "OK response" {
		t.Fatalf("expected 'OK response', got %q", resp)
	}
	if capturedPayload.MaxTokens != 0 {
		t.Fatalf("expected max_tokens not to be sent in payload (got %d), allowing model to complete freely", capturedPayload.MaxTokens)
	}

	// Test partial content return when finish_reason == "length"
	serverLength := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [
				{
					"message": {"content": "Truncated content"},
					"finish_reason": "length"
				}
			]
		}`))
	}))
	defer serverLength.Close()

	cfgLength := &Config{
		BaseURL: serverLength.URL,
		APIKey:  "sk-test",
		Model:   "test-model",
		Limits:  ModelLimits{MaxInputTokens: 4000, MaxOutputTokens: 2500},
	}
	providerLength := NewProvider(cfgLength)

	respLength, errLength := providerLength.GenerateAnswer("Test prompt")
	if errLength != nil {
		t.Fatalf("expected nil error so partial content can be recovered, got: %v", errLength)
	}
	if respLength != "Truncated content" {
		t.Fatalf("expected 'Truncated content', got: %q", respLength)
	}

	// Test truncation error when finish_reason == "length" and content is empty
	serverEmptyLength := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [
				{
					"message": {"content": ""},
					"finish_reason": "length"
				}
			]
		}`))
	}))
	defer serverEmptyLength.Close()

	cfgEmptyLength := &Config{
		BaseURL: serverEmptyLength.URL,
		APIKey:  "sk-test",
		Model:   "test-model",
		Limits:  ModelLimits{MaxInputTokens: 4000, MaxOutputTokens: 2500},
	}
	providerEmptyLength := NewProvider(cfgEmptyLength)

	_, errEmptyLength := providerEmptyLength.GenerateAnswer("Test prompt")
	if errEmptyLength == nil {
		t.Fatalf("expected error when finish_reason=length and content is empty, got nil")
	}
	if !strings.Contains(errEmptyLength.Error(), "finish_reason=length") {
		t.Fatalf("expected error mentioning finish_reason=length, got: %v", errEmptyLength)
	}
}

func TestLoadConfigLimitsOverride(t *testing.T) {
	t.Setenv("FAST_LLM_MODEL", "openai/gpt-oss-120b")
	t.Setenv("FAST_LLM_MAX_INPUT_TOKENS", "12345")
	t.Setenv("FAST_LLM_MAX_OUTPUT_TOKENS", "54321")

	config := LoadConfigFromEnvForPrefix("FAST_LLM")
	if config.Limits.MaxInputTokens != 12345 {
		t.Fatalf("expected MaxInputTokens override 12345, got %d", config.Limits.MaxInputTokens)
	}
	if config.Limits.MaxOutputTokens != 54321 {
		t.Fatalf("expected MaxOutputTokens override 54321, got %d", config.Limits.MaxOutputTokens)
	}
}

func TestLoadConfigFromSettingsLimitsOverride(t *testing.T) {
	settings := models.LLMTierSettings{
		Tier:            "fast",
		Provider:        "groq",
		Model:           "openai/gpt-oss-120b",
		MaxInputTokens:  5000,
		MaxOutputTokens: 2000,
	}
	config := LoadConfigFromSettingsForPrefix("", settings, "test-key")
	if config.Limits.MaxInputTokens != 5000 {
		t.Fatalf("expected settings MaxInputTokens 5000, got %d", config.Limits.MaxInputTokens)
	}
	if config.Limits.MaxOutputTokens != 2000 {
		t.Fatalf("expected settings MaxOutputTokens 2000, got %d", config.Limits.MaxOutputTokens)
	}
}

func TestDefaultBaseURLAndModelForGemini(t *testing.T) {
	if got := defaultBaseURLForProvider("gemini"); got != "https://generativelanguage.googleapis.com/v1beta/openai" {
		t.Fatalf("unexpected Gemini baseURL: %s", got)
	}
	if got := defaultModelForProvider("gemini"); got != "gemini-flash-lite-latest" {
		t.Fatalf("unexpected Gemini model: %s", got)
	}
}

func TestKeyFormatValidation(t *testing.T) {
	geminiCfg := &Config{
		BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai",
		APIKey:  "gsk_invalid_groq_key_sent_to_gemini",
		Model:   "gemini-flash-lite-latest",
	}
	pGemini := NewProvider(geminiCfg)
	_, errGemini := pGemini.GenerateAnswer("hi")
	if errGemini == nil || !strings.Contains(errGemini.Error(), "invalid API key for Gemini provider") {
		t.Fatalf("expected Gemini key validation error, got: %v", errGemini)
	}

	groqCfg := &Config{
		BaseURL: "https://api.groq.com/openai/v1",
		APIKey:  "AIza_invalid_gemini_key_sent_to_groq",
		Model:   "openai/gpt-oss-120b",
	}
	pGroq := NewProvider(groqCfg)
	_, errGroq := pGroq.GenerateAnswer("hi")
	if errGroq == nil || !strings.Contains(errGroq.Error(), "invalid API key for Groq provider") {
		t.Fatalf("expected Groq key validation error, got: %v", errGroq)
	}
}

func TestResolveLogsDirDevAndProd(t *testing.T) {
	t.Setenv("APP_ENV", "dev")
	if devDir := resolveLogsDir(); !strings.Contains(devDir, "dev_data") {
		t.Fatalf("expected dev_data in dev logs dir, got: %s", devDir)
	}

	t.Setenv("APP_ENV", "production")
	prodDir := resolveLogsDir()
	if strings.Contains(prodDir, "dev_data") && !strings.Contains(prodDir, "Studyloop") {
		t.Fatalf("expected production logs directory to target Studyloop, got: %s", prodDir)
	}
}

func TestGenerateAnswerLogsResponseWhenEnabled(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("APP_ENV", "production")
	t.Setenv("APPDATA", tmpDir)
	t.Setenv("XDG_CONFIG_HOME", tmpDir)
	t.Setenv("HOME", tmpDir)

	prev := IsPromptLoggingEnabled()
	SetPromptLoggingEnabled(true)
	t.Cleanup(func() { SetPromptLoggingEnabled(prev) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"recovered-answer-text"},"finish_reason":"length"}]}`))
	}))
	defer srv.Close()

	p := NewProvider(&Config{
		BaseURL: srv.URL,
		APIKey:  "test-key",
		Model:   "test-model",
	})
	got, err := p.GenerateAnswer("hello prompt")
	if err != nil {
		t.Fatalf("GenerateAnswer failed: %v", err)
	}
	if got != "recovered-answer-text" {
		t.Fatalf("unexpected response: %s", got)
	}

	logBytes, err := os.ReadFile(filepath.Join(resolveLogsDir(), "llm_prompt.log"))
	if err != nil {
		t.Fatalf("expected llm_prompt.log to be written: %v", err)
	}
	logText := string(logBytes)
	if !strings.Contains(logText, "--- PROMPT @") || !strings.Contains(logText, "hello prompt") {
		t.Fatalf("missing prompt entry in log: %s", logText)
	}
	if !strings.Contains(logText, "--- RESPONSE @") || !strings.Contains(logText, "finish_reason: length") || !strings.Contains(logText, "recovered-answer-text") || !strings.Contains(logText, "--- END RESPONSE ---") {
		t.Fatalf("missing response entry in log: %s", logText)
	}
}

