package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"ai-tutor/internal/extension"
	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	extensionRunTimeout    = 60 * time.Second
	maxExtensionInputBytes = 256 * 1024 // 256 KB safety limit for CLI argument passing
)

// ExtensionDTO represents an extension serialized for the frontend.
type ExtensionDTO struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Version      string `json:"version"`
	Runtime      string `json:"runtime"`
	Tier         string `json:"tier"`
	Description  string `json:"description"`
	Category     string `json:"category"`
	DownloadSize string `json:"download_size"`
	SetupNotice  string `json:"setup_notice"`
	Dir          string `json:"dir"`
}

// baseCtxWithTimeout derives a timeout context from the application root context if active,
// falling back to context.Background().
func (a *App) baseCtxWithTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	base := a.ctx
	if base == nil {
		base = context.Background()
	}
	return context.WithTimeout(base, d)
}

// ListExtensions returns all discovered local extensions.
func (a *App) ListExtensions() ([]ExtensionDTO, error) {
	if a.extManager == nil {
		if a.extInitError != "" {
			return nil, fmt.Errorf("extension manager not initialized: %s", a.extInitError)
		}
		return nil, fmt.Errorf("extension manager not initialized")
	}
	if _, err := a.extManager.Discover(); err != nil {
		return nil, fmt.Errorf("failed to discover extensions: %w", err)
	}
	exts := a.extManager.List()

	dtos := make([]ExtensionDTO, 0, len(exts))
	for _, ext := range exts {
		dtos = append(dtos, ExtensionDTO{
			ID:           ext.ID(),
			Name:         ext.Name(),
			Version:      ext.Version(),
			Runtime:      ext.Runtime(),
			Tier:         extension.GetEffectiveTier(ext),
			Description:  ext.Manifest.Description,
			Category:     ext.Manifest.Category,
			DownloadSize: ext.Manifest.DownloadSize,
			SetupNotice:  ext.Manifest.SetupNotice,
			Dir:          ext.Dir,
		})
	}
	return dtos, nil
}

// RunExtension executes an extension by ID.
// If the extension is marked "pro" and active session is not Pro, it returns an entitlement error.
func (a *App) RunExtension(id string, input string) map[string]interface{} {
	if len(input) > maxExtensionInputBytes {
		return map[string]interface{}{
			"error": fmt.Sprintf("input payload exceeds maximum allowable size of %d bytes", maxExtensionInputBytes),
			"id":    id,
		}
	}

	if a.extManager == nil || a.extRunner == nil {
		if a.extInitError != "" {
			return map[string]interface{}{"error": fmt.Sprintf("extension system not initialized: %s", a.extInitError), "id": id}
		}
		return map[string]interface{}{"error": "extension system not initialized", "id": id}
	}

	ext, ok := a.extManager.Get(id)
	if !ok {
		if a.extInitError != "" {
			return map[string]interface{}{"error": fmt.Sprintf("extension %q not found (initialization error: %s)", id, a.extInitError), "id": id}
		}
		return map[string]interface{}{"error": fmt.Sprintf("extension %q not found", id), "id": id}
	}

	effectiveTier := extension.GetEffectiveTier(ext)
	// Authoritative security guard for pro extensions using backend session check
	if effectiveTier == "pro" && !a.IsProUser() {
		return map[string]interface{}{
			"error":           fmt.Sprintf("extension %q requires a Pro subscription", ext.Name()),
			"is_pro_required": true,
			"id":              id,
		}
	}

	ctx, cancel := a.baseCtxWithTimeout(extensionRunTimeout)
	defer cancel()

	var output []byte
	var err error

	runtimeType := strings.ToLower(strings.TrimSpace(ext.Runtime()))
	switch runtimeType {
	case "internal", "builtin":
		if ext.ID() == "text_simplifier" {
			sampleText := strings.TrimSpace(input)
			if sampleText == "" {
				sampleText = "StudyLoop is an intelligent study queue platform designed to help students master complex subjects through active recall, spaced repetition, and clear conceptual explanations."
			}
			res := a.SimplifyReadingContent(sampleText, "")
			if errStr, ok := res["error"].(string); ok && errStr != "" {
				return map[string]interface{}{"error": errStr, "id": id}
			}
			if simplified, ok := res["simplified"].(string); ok {
				return map[string]interface{}{"output": simplified, "id": id}
			}
			return map[string]interface{}{"output": "No output generated", "id": id}
		}
		return map[string]interface{}{"output": "Built-in extension executed successfully.", "id": id}
	case "python", "py":
		venvDir := extension.ResolveExtensionVenvDir(ext)
		pyExe := extension.GetVenvPython(venvDir)
		if info, sErr := os.Stat(pyExe); sErr != nil || info.IsDir() {
			return map[string]interface{}{"error": fmt.Sprintf("Python virtual environment not initialized for extension %q. Please initialize environment via Setup.", ext.Name()), "id": id}
		}
		var args []string
		args = append(args, ext.EntrypointPath())
		if strings.TrimSpace(input) != "" {
			args = append(args, strings.TrimSpace(input))
		}
		output, err = a.extRunner.Run(ctx, ext, pyExe, args...)
	case "binary", "executable", "exe":
		var args []string
		if strings.TrimSpace(input) != "" {
			args = append(args, strings.TrimSpace(input))
		}
		output, err = a.extRunner.Run(ctx, ext, ext.EntrypointPath(), args...)
	default:
		output, err = a.extRunner.Run(ctx, ext, ext.EntrypointPath())
	}

	if err != nil {
		return map[string]interface{}{
			"error":  err.Error(),
			"output": string(output),
			"id":     id,
		}
	}

	return map[string]interface{}{
		"output": string(output),
		"id":     id,
	}
}

// CheckExtensionReadiness inspects an extension's environment, virtual environment, and smoke test status.
func (a *App) CheckExtensionReadiness(id string) extension.ReadinessStatus {
	if a.extManager == nil {
		return extension.ReadinessStatus{
			ID:      id,
			IsReady: false,
			Error:   "extension manager not initialized",
		}
	}

	ext, ok := a.extManager.Get(id)
	if !ok {
		return extension.ReadinessStatus{
			ID:      id,
			IsReady: false,
			Error:   fmt.Sprintf("extension %q not found", id),
		}
	}

	ctx, cancel := a.baseCtxWithTimeout(extensionRunTimeout)
	defer cancel()

	return extension.CheckReadiness(ctx, ext)
}

// CancelExtensionSetup aborts any ongoing extension environment setup.
func (a *App) CancelExtensionSetup() map[string]interface{} {
	a.extSetupMu.Lock()
	wasRunning := a.extSetupCancel != nil
	if a.extSetupCancel != nil {
		a.extSetupCancel()
		a.extSetupCancel = nil
		a.extSetupToken = ""
	}
	a.extSetupMu.Unlock()
	return map[string]interface{}{"success": true, "was_running": wasRunning}
}

// SetupExtension automatically provisions the Python virtual environment via uv,
// installs requirements, and runs verification self-tests.
func (a *App) SetupExtension(id string) map[string]interface{} {
	if a.extManager == nil {
		return map[string]interface{}{"error": "extension manager not initialized", "id": id}
	}

	ext, ok := a.extManager.Get(id)
	if !ok {
		return map[string]interface{}{"error": fmt.Sprintf("extension %q not found", id), "id": id}
	}

	// ponytail: cancelable context without arbitrary hardcoded timeout limit; cancel via user action or new setup
	myToken := uuid.NewString()

	a.extSetupMu.Lock()
	if a.extSetupCancel != nil {
		a.extSetupCancel()
	}
	baseCtx := a.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	a.extSetupCancel = cancel
	a.extSetupToken = myToken
	a.extSetupMu.Unlock()

	defer func() {
		a.extSetupMu.Lock()
		if a.extSetupToken == myToken {
			a.extSetupCancel = nil
			a.extSetupToken = ""
		}
		a.extSetupMu.Unlock()
		cancel()
	}()

	var logs []string
	currentStep := 1
	logCallback := func(line string) {
		logs = append(logs, line)
		if a.ctx != nil {
			if strings.Contains(line, "Step 2/3") || strings.Contains(line, "Installing extension dependencies") {
				currentStep = 2
			} else if strings.Contains(line, "Step 3/3") || strings.Contains(line, "Running extension verification") {
				currentStep = 3
			}
			if wailsApp := application.Get(); wailsApp != nil {
				wailsApp.Event.Emit("extension:setup:progress", map[string]interface{}{
					"id":   id,
					"log":  line,
					"logs": logs,
					"step": currentStep,
				})
			}
		}
	}

	err := extension.SetupExtensionEnv(ctx, ext, logCallback)
	if err != nil {
		if errors.Is(err, extension.ErrSetupCanceled) || ctx.Err() == context.Canceled {
			return map[string]interface{}{
				"success":  false,
				"canceled": true,
				"error":    "setup canceled by user",
				"logs":     logs,
				"id":       id,
			}
		}
		return map[string]interface{}{
			"success": false,
			"error":   err.Error(),
			"logs":    logs,
			"id":      id,
		}
	}

	return map[string]interface{}{
		"success": true,
		"logs":    logs,
		"id":      id,
		"name":    ext.Name(),
	}
}

// SimplifyReadingContent takes dense text content and simplifies it using the LLM
// while preserving all core technical concepts, formulas, and definitions.
func (a *App) SimplifyReadingContent(content string, level string) map[string]interface{} {
	if a.studyService == nil {
		return map[string]interface{}{"error": "study service not available"}
	}

	normalizedLevel := strings.ToLower(strings.TrimSpace(level))
	baseCtx := a.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	simplified, err := a.studyService.SimplifyReadingContent(baseCtx, content, normalizedLevel)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{
		"simplified": simplified,
	}
}

// GetExtensionConfig retrieves the persisted JSON extension configuration.
func (a *App) GetExtensionConfig() (string, error) {
	if a.repo == nil {
		return "{}", errors.New("repository not initialized")
	}
	return a.repo.GetExtensionConfig()
}

// SaveExtensionConfig persists the serialized JSON extension configuration to SQLite.
func (a *App) SaveExtensionConfig(configJSON string) error {
	if a.repo == nil {
		return errors.New("repository not initialized")
	}
	var js json.RawMessage
	if err := json.Unmarshal([]byte(configJSON), &js); err != nil {
		return fmt.Errorf("invalid JSON config: %w", err)
	}
	return a.repo.SaveExtensionConfig(configJSON)
}

