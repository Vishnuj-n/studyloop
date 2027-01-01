package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ai-tutor/internal/db"
	"ai-tutor/internal/extension"
	"ai-tutor/internal/models"
	"ai-tutor/internal/utils"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type ankiExtensionOutput struct {
	DeckName   string `json:"deck_name"`
	TotalCards int    `json:"total_cards"`
	Cards      []struct {
		Prompt     string  `json:"prompt"`
		Answer     string  `json:"answer"`
		DueAt      int64   `json:"due_at,omitempty"`
		Stability  float64 `json:"stability,omitempty"`
		Difficulty float64 `json:"difficulty,omitempty"`
		Reps       int     `json:"reps,omitempty"`
		Lapses     int     `json:"lapses,omitempty"`
		StateCode  int     `json:"state_code,omitempty"`
	} `json:"cards"`
	Error string `json:"error,omitempty"`
}

// isDialogCancelled reports whether a Wails v3 native file dialog error
// represents the user dismissing the dialog (Cancel / Escape / Close).
func isDialogCancelled(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "cancelled by user") || strings.Contains(msg, "canceled by user")
}

// SelectAnkiFile opens a native desktop file picker for .apkg / .colpkg files.
func (a *App) SelectAnkiFile() map[string]interface{} {
	wailsApp := application.Get()
	if wailsApp == nil {
		return map[string]interface{}{"error": "application not initialized"}
	}
	selectedPath, err := wailsApp.Dialog.OpenFile().
		SetTitle("Select Anki Deck Package").
		AddFilter("Anki Packages (*.apkg, *.colpkg)", "*.apkg;*.colpkg").
		PromptForSingleSelection()
	if err != nil {
		if isDialogCancelled(err) {
			return map[string]interface{}{"canceled": true}
		}
		return map[string]interface{}{"error": fmt.Sprintf("failed to open file dialog: %v", err)}
	}

	selectedPath = strings.TrimSpace(selectedPath)
	if selectedPath == "" {
		return map[string]interface{}{"canceled": true}
	}

	return map[string]interface{}{
		"file_path": selectedPath,
		"file_name": filepath.Base(selectedPath),
	}
}

// ImportAnkiDeck imports an Anki deck (.apkg / .colpkg) either as a standalone notebook or into an existing notebook/topic.
func (a *App) ImportAnkiDeck(filePath string, targetNotebookID string, targetTopicID string, preserveHistory bool) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	if a.extManager == nil || a.extRunner == nil {
		return map[string]interface{}{"error": "extension runtime not initialized"}
	}

	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return map[string]interface{}{"error": "file path is required"}
	}
	if _, err := os.Stat(filePath); err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("file not found: %s", filePath)}
	}

	ext, ok := a.extManager.Get("anki_importer")
	if !ok {
		return map[string]interface{}{"error": "anki_importer extension not found. Please enable it in Settings."}
	}

	venvDir := extension.ResolveExtensionVenvDir(ext)
	pyExe := extension.GetVenvPython(venvDir)
	if info, sErr := os.Stat(pyExe); sErr != nil || info.IsDir() {
		return map[string]interface{}{"error": "Anki Importer environment not initialized. Please click Setup in Settings."}
	}

	profileID := a.resolveExplicitActiveProfileID()
	targetNotebookID = strings.TrimSpace(targetNotebookID)
	targetTopicID = strings.TrimSpace(targetTopicID)

	var finalNotebookID string
	var isStandalone bool
	if targetNotebookID != "" {
		// Validate target notebook exists
		nb, err := repo.GetNotebookByID(targetNotebookID)
		if err != nil || nb == nil {
			return map[string]interface{}{"error": fmt.Sprintf("target notebook not found: %s", targetNotebookID)}
		}
		finalNotebookID = targetNotebookID
	} else {
		finalNotebookID = uuid.NewString()
		isStandalone = true
	}

	// Prepare media directory under uploadDir/media/{finalNotebookID}
	// ponytail: stage extracted media separately, move on success or clean staged on error
	mediaDir := filepath.Join(a.GetNotebookUploadDir(), "media", finalNotebookID)
	stagingDir := filepath.Join(a.GetNotebookUploadDir(), "media", fmt.Sprintf("staging_%s_%d", finalNotebookID, time.Now().UnixNano()))
	_ = os.MkdirAll(stagingDir, 0755)
	defer func() {
		// Clean up staging directory if it still exists
		_ = os.RemoveAll(stagingDir)
	}()

	mediaPrefix := fmt.Sprintf("/notebooks/media/%s/", finalNotebookID)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	args := []string{
		ext.EntrypointPath(),
		"--file", filePath,
		"--media-dir", stagingDir,
		"--media-prefix", mediaPrefix,
	}
	output, err := a.extRunner.Run(ctx, ext, pyExe, args...)
	if err != nil {
		return map[string]interface{}{
			"error":  fmt.Sprintf("Anki parser error: %v", err),
			"output": string(output),
		}
	}

	var parsed ankiExtensionOutput
	if uErr := json.Unmarshal(output, &parsed); uErr != nil {
		return map[string]interface{}{
			"error":  fmt.Sprintf("Failed to parse Anki importer JSON output: %v", uErr),
			"output": string(output),
		}
	}

	if parsed.Error != "" {
		return map[string]interface{}{"error": parsed.Error}
	}

	if len(parsed.Cards) == 0 {
		return map[string]interface{}{"error": "No valid flashcards found in Anki package."}
	}

	var finalTopicID string
	var deckTitle string
	var activate bool

	if !isStandalone {
		// Importing into existing notebook
		if targetTopicID != "" {
			finalTopicID = targetTopicID
		} else {
			finalTopicID = fmt.Sprintf("topic-anki-%s", uuid.NewString()[:8])
		}
		deckTitle = parsed.DeckName
		if deckTitle == "" {
			deckTitle = "Anki Flashcards"
		}
	} else {
		// Standalone Notebook Creation (page_count = 0, no reading tasks)
		deckTitle = parsed.DeckName
		if strings.TrimSpace(deckTitle) == "" {
			deckTitle = strings.TrimSuffix(filepath.Base(filePath), filepath.Ext(filePath))
		}
		if deckTitle == "" {
			deckTitle = "Anki Deck"
		}

		finalTopicID = fmt.Sprintf("topic-%s", finalNotebookID[:8])

		// Auto-activate in the active lane if the profile has less than max_active_notebooks
		// ponytail: matches textbook ingestion behavior using exact profile counting
		settings, _ := repo.GetUserSettings()
		maxActive := 4
		if settings != nil {
			maxActive = settings.MaxActiveNotebooks
		}
		if activeCount, err := repo.CountExactActiveNotebooksForProfile(profileID); err == nil && (maxActive <= 0 || activeCount < maxActive) {
			activate = true
		}
	}

	// Prepare cards and initial FSRS states.
	// Drip cards across days using MaxFlashcardsPerSession as the batch size so
	// the forecast graph shows a natural ramp instead of a pile-up spike on day 1.
	now := time.Now().Unix()
	const secsPerDay = int64(86400)

	dripRate := 30 // default: matches scheduler fallback
	if allSettings, sErr := repo.GetUserSettings(); sErr == nil && allSettings != nil && allSettings.MaxFlashcardsPerSession > 0 {
		dripRate = allSettings.MaxFlashcardsPerSession
	}

	cardsToInsert := make([]models.Flashcard, 0, len(parsed.Cards))
	statesToInsert := make(map[string]models.FlashcardState, len(parsed.Cards))

	for i, c := range parsed.Cards {
		cardID := uuid.NewString()
		var cardDueAt int64
		var cardState models.FlashcardState

		if preserveHistory && c.DueAt > 0 {
			cardDueAt = c.DueAt
			stab := c.Stability
			if stab <= 0 {
				stab = 2.0
			}
			diff := c.Difficulty
			if diff <= 0 {
				diff = 5.0
			}
			stCode := c.StateCode
			if stCode == 0 && c.Reps > 0 {
				stCode = 2
			}
			cardState = models.FlashcardState{
				Stability:     stab,
				Difficulty:    diff,
				ElapsedDays:   0,
				ScheduledDays: 0,
				Reps:          c.Reps,
				Lapses:        c.Lapses,
				StateCode:     stCode,
			}
		} else {
			dayOffset := int64(i/dripRate) * secsPerDay // cards 0..dripRate-1 → today, next batch → tomorrow, etc.
			cardDueAt = now + dayOffset
			cardState = models.FlashcardState{
				Stability:     2.0,
				Difficulty:    5.0,
				ElapsedDays:   0,
				ScheduledDays: 0,
				Reps:          0,
				Lapses:        0,
				StateCode:     2, // Review state
			}
		}

		cardsToInsert = append(cardsToInsert, models.Flashcard{
			ID:        cardID,
			TopicID:   finalTopicID,
			Prompt:    c.Prompt,
			Answer:    c.Answer,
			DueAt:     cardDueAt,
			Suspended: false,
		})
		statesToInsert[cardID] = cardState
	}

	fileHash, _ := utils.FileSHA256(filePath)

	createdCards, err := repo.PersistAnkiDeckImport(db.AnkiDeckImportInput{
		IsStandalone: isStandalone,
		NotebookID:   finalNotebookID,
		TopicID:      finalTopicID,
		DeckTitle:    deckTitle,
		FilePath:     filePath,
		FileHash:     fileHash,
		ProfileID:    profileID,
		Activate:     activate,
		Cards:        cardsToInsert,
		CardStates:   statesToInsert,
	})
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Failed to persist Anki deck: %v", err)}
	}

	// Promote staged media to final notebook media directory
	if entries, err := os.ReadDir(stagingDir); err == nil && len(entries) > 0 {
		_ = os.MkdirAll(mediaDir, 0755)
		for _, entry := range entries {
			srcPath := filepath.Join(stagingDir, entry.Name())
			destPath := filepath.Join(mediaDir, entry.Name())
			// Move or copy file
			if renErr := os.Rename(srcPath, destPath); renErr != nil {
				if content, rErr := os.ReadFile(srcPath); rErr == nil {
					_ = os.WriteFile(destPath, content, 0644)
				}
			}
		}
	}

	return map[string]interface{}{
		"success":      true,
		"notebook_id":  finalNotebookID,
		"topic_id":     finalTopicID,
		"deck_name":    parsed.DeckName,
		"cards_count":  len(createdCards),
		"message":      fmt.Sprintf("Successfully imported %d flashcards from Anki deck %q", len(createdCards), parsed.DeckName),
	}
}
