package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"ai-tutor/internal/db"
	"ai-tutor/internal/extension"
	"ai-tutor/internal/filepicker"
	"ai-tutor/internal/models"
	"ai-tutor/internal/notebook"
	"ai-tutor/internal/utils"

	"github.com/google/uuid"
)

const ingestionEventName = "ingestion-progress"

const (
	statusUploaded   = "uploaded"
	statusProcessing = "processing"
	statusDraftReady = "draft_ready"
	statusChunked    = "chunked"
	statusFailed     = "failed"
	statusAnalyzing  = "analyzing"
)

// ponytail: per-notebook mutex prevents double-confirm / confirm-delete races
var notebookOpLocks sync.Map

func getNotebookOpLock(id string) *sync.Mutex {
	l, _ := notebookOpLocks.LoadOrStore(id, &sync.Mutex{})
	return l.(*sync.Mutex)
}

type ingestionProgressPayload struct {
	NotebookID   string `json:"notebook_id"`
	TopicID      string `json:"topic_id"`
	Status       string `json:"status"`
	Message      string `json:"message"`
	Phase        string `json:"phase"`
	Processed    int    `json:"processed"`
	Total        int    `json:"total"`
	IndexedCount int    `json:"indexed_count"`
	FailedCount  int    `json:"failed_count"`
	Percent      int    `json:"percent"`
}

// UploadNotebook handles file upload and creates notebook record
func (a *App) UploadNotebook(fileData []byte, fileName string) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	if a.notebookService == nil {
		return map[string]interface{}{
			"error": "notebook service not initialized",
		}
	}

	uploadResult, err := a.notebookService.SaveUploadedFile(fileData, fileName)
	if err != nil {
		return map[string]interface{}{
			"error": err.Error(),
		}
	}

	return a.finalizeNotebookUpload(uploadResult)
}

// UploadNotebookFromPicker opens a native OS file picker for PDF, Markdown, or Text files
// and streams the selected file directly from disk with no WebView memory overhead or size cap.
func (a *App) UploadNotebookFromPicker() map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	if a.notebookService == nil {
		return map[string]interface{}{
			"error": "notebook service not initialized",
		}
	}

	selectedPath, cancelled, err := filepicker.PickSinglePath(filepicker.Options{
		Title: "Select Study Material",
		Filters: []filepicker.Filter{
			{DisplayName: "Study Materials (*.pdf, *.md, *.txt)", Pattern: "*.pdf;*.md;*.markdown;*.txt"},
			{DisplayName: "PDF Files (*.pdf)", Pattern: "*.pdf"},
			{DisplayName: "Markdown Files (*.md)", Pattern: "*.md;*.markdown"},
			{DisplayName: "Text Files (*.txt)", Pattern: "*.txt"},
		},
	})
	if err != nil {
		if errors.Is(err, filepicker.ErrApplicationNotInitialized) {
			return map[string]interface{}{"error": err.Error()}
		}
		return map[string]interface{}{"error": fmt.Sprintf("failed to open file dialog: %v", err)}
	}
	if cancelled {
		return map[string]interface{}{"canceled": true}
	}

	uploadResult, err := a.notebookService.SaveUploadedFileFromPath(selectedPath)
	if err != nil {
		return map[string]interface{}{
			"error": err.Error(),
		}
	}

	return a.finalizeNotebookUpload(uploadResult)
}

// UploadStructuredPDF opens a native OS file picker and initiates background deep structured PDF extraction.
// This is zero-copy and instant on desktop without browser DOM file array serialization.
func (a *App) UploadStructuredPDF() map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	if a.notebookService == nil {
		return map[string]interface{}{"error": "notebook service not initialized"}
	}

	var ext *extension.Extension
	if a.extManager != nil {
		ext, _ = a.extManager.Get("deep_pdf")
		if ext != nil && extension.GetEffectiveTier(ext) == "pro" && !a.IsProUser() {
			return map[string]interface{}{
				"error":        "Deep Structured PDF Ingestion is a Pro feature. Please upgrade your plan to unlock.",
				"requires_pro": true,
			}
		}
	}

	selectedPath, cancelled, err := filepicker.PickSinglePath(filepicker.Options{
		Title: "Select PDF for Deep Structured Analysis",
		Filters: []filepicker.Filter{
			{DisplayName: "PDF Files (*.pdf)", Pattern: "*.pdf"},
		},
	})
	if err != nil {
		if errors.Is(err, filepicker.ErrApplicationNotInitialized) {
			return map[string]interface{}{"error": err.Error()}
		}
		return map[string]interface{}{"error": fmt.Sprintf("failed to open file dialog: %v", err)}
	}
	if cancelled {
		// User canceled the file dialog
		return map[string]interface{}{"canceled": true}
	}

	uploadResult, err := a.notebookService.SaveUploadedFileFromPath(selectedPath)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}

	return a.finalizeDeepStructuredPDFUpload(uploadResult, ext)
}

func (a *App) finalizeDeepStructuredPDFUpload(uploadResult *notebook.UploadResult, ext *extension.Extension) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}

	fileHash, hashErr := utils.FileSHA256(uploadResult.FilePath)
	if hashErr != nil {
		_ = a.notebookService.DeleteFile(uploadResult.FilePath)
		return map[string]interface{}{
			"error": fmt.Sprintf("failed to compute file hash: %v", hashErr),
		}
	}

	profileID := a.resolveExplicitActiveProfileID()
	title := strings.TrimSpace(uploadResult.FileName)
	if title == "" {
		title = filepath.Base(uploadResult.FilePath)
	}

	// Check for duplicate document in the current profile (or global)
	existingNb, findErr := repo.FindNotebookByFileHash(fileHash, profileID)
	if findErr != nil {
		utils.Warnf("finalizeDeepStructuredPDFUpload: error checking duplicate file_hash: %v", findErr)
	} else if existingNb != nil {
		_ = a.notebookService.DeleteFile(uploadResult.FilePath)
		return map[string]interface{}{
			"id":          existingNb.ID,
			"file_name":   existingNb.Title,
			"file_type":   existingNb.FileType,
			"page_count":  existingNb.PageCount,
			"chunk_count": existingNb.ChunkCount,
			"status":      existingNb.Status,
			"duplicate":   true,
			"existing_id": existingNb.ID,
			"message":     fmt.Sprintf("Document already exists as '%s'", existingNb.Title),
		}
	}

	// Register notebook immediately in SQLite
	err := repo.CreateNotebook(uploadResult.ID, title, uploadResult.FilePath, uploadResult.FileType, "", fileHash, 0, profileID)
	if err != nil {
		_ = a.notebookService.DeleteFile(uploadResult.FilePath)
		return map[string]interface{}{
			"error": err.Error(),
		}
	}
	_ = repo.UpdateNotebookStatus(uploadResult.ID, "uploaded")

	// Run deep extraction asynchronously in background — zero main thread blocking
	a.runDeepPDFExtraction(uploadResult.ID, uploadResult.FilePath, title, ext, "uploaded", "dormant")

	return map[string]interface{}{
		"id":            uploadResult.ID,
		"file_name":     title,
		"file_type":     uploadResult.FileType,
		"size":          uploadResult.Size,
		"page_count":    0,
		"word_count":    0,
		"chunk_count":   0,
		"indexed_count": 0,
		"failed_count":  0,
		"status":        "processing",
	}
}

func (a *App) handleDeepPDFFailure(repo *db.Repository, nbID, prevStatus, prevStudyStatus, msg string) {
	fallbackStatus := statusFailed
	if nb, err := repo.GetNotebookByID(nbID); err == nil && nb != nil && nb.ChunkCount > 0 {
		fallbackStatus = prevStatus
	}
	_ = repo.UpdateNotebookStatus(nbID, fallbackStatus)
	_ = repo.UpdateNotebookStudyStatus(nbID, prevStudyStatus)
	emitIngestionProgress(a, ingestionProgressPayload{
		NotebookID: nbID,
		Status:     fallbackStatus,
		Message:    msg,
	})
}

func (a *App) runDeepPDFExtraction(nbID, filePath, fileName string, extObj *extension.Extension, prevStatus, prevStudyStatus string) {
	repo := a.getRepo()
	if repo == nil {
		return
	}

	_ = repo.UpdateNotebookStatus(nbID, statusProcessing)

	go func() {
		emitIngestionProgress(a, ingestionProgressPayload{
			NotebookID: nbID,
			Status:     statusProcessing,
			Message:    "Initializing extraction...",
			Phase:      "extraction",
			Percent:    0,
		})

		defer func() {
			if r := recover(); r != nil {
				utils.Errorf("[DEEP_PDF] Panic during background extraction for %s (%s): %v", fileName, nbID, r)
				a.handleDeepPDFFailure(repo, nbID, prevStatus, prevStudyStatus, fmt.Sprintf("Extraction failed: internal panic (%v)", r))
			}
		}()
		// ponytail: no artificial timeout ceiling; background PDF processing runs until done
		ctx := context.Background()

		lastLoggedPercent := -1
		onProgress := func(processed, total, percent int, message string) {
			if lastLoggedPercent == -1 || percent >= lastLoggedPercent+10 || percent == 100 || processed == total {
				utils.Infof("[DEEP_PDF] %s (%s): %s (%d%%)", fileName, nbID, message, percent)
				lastLoggedPercent = percent
			}
			emitIngestionProgress(a, ingestionProgressPayload{
				NotebookID: nbID,
				Status:     statusProcessing,
				Message:    message,
				Phase:      "extraction",
				Processed:  processed,
				Total:      total,
				Percent:    percent,
			})
		}

		doc, result, extErr := a.notebookService.IngestDeepPDFWithProgress(ctx, filePath, a.extRunner, extObj, onProgress)
		if extErr != nil {
			utils.Warnf("[DEEP_PDF] Extraction failed for %s (%s): %v", fileName, nbID, extErr)
			a.handleDeepPDFFailure(repo, nbID, prevStatus, prevStudyStatus, fmt.Sprintf("Extraction failed: %v", extErr))
			return
		}

		if err := repo.UpdateNotebookPageCount(nbID, doc.PageCount); err != nil {
			utils.Warnf("[DEEP_PDF] Failed to update page count for %s (%s): %v", fileName, nbID, err)
		}

		var chaptersDraft []models.SyllabusChapterDraft
		fallbackUsed := false
		if res, err := a.notebookService.DraftSyllabusChapters("pdf", filePath, doc, nil); err == nil && len(res.Chapters) > 0 {
			chaptersDraft = res.Chapters
			fallbackUsed = res.FallbackUsed
		} else {
			chaptersDraft = notebook.ExtractSyllabusChaptersFromMarkdown(result.Markdown, doc.PageCount)
		}

		if len(chaptersDraft) == 0 {
			chaptersDraft = []models.SyllabusChapterDraft{
				{
					Title:     fileName,
					StartPage: 1,
					EndPage:   doc.PageCount,
				},
			}
			fallbackUsed = true
		}

		if err := persistSyllabusDraft(repo, nbID, doc.PageCount, chaptersDraft, fallbackUsed); err != nil {
			utils.Warnf("[DEEP_PDF] Failed to persist syllabus draft for %s (%s): %v", fileName, nbID, err)
			a.handleDeepPDFFailure(repo, nbID, prevStatus, prevStudyStatus, fmt.Sprintf("Failed to save syllabus draft: %v", err))
			return
		}

		if err := repo.UpdateNotebookExtractionEngine(nbID, "deep_structured"); err != nil {
			utils.Warnf("[DEEP_PDF] Failed to update extraction engine for %s (%s): %v", fileName, nbID, err)
		}

		emitIngestionProgress(a, ingestionProgressPayload{
			NotebookID: nbID,
			Status:     statusDraftReady,
			Message:    "Syllabus draft ready",
		})
	}()
}

// UploadYouTubeNotebook handles YouTube video URL ingestion, extracting metadata and chapters via the YouTube extension.
func (a *App) UploadYouTubeNotebook(videoURL string) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	if a.notebookService == nil {
		return map[string]interface{}{
			"error": "notebook service not initialized",
		}
	}

	cleanURL := strings.TrimSpace(videoURL)
	if cleanURL == "" {
		return map[string]interface{}{"error": "YouTube URL or video ID is required"}
	}

	var ext *extension.Extension
	if a.extManager != nil {
		ext, _ = a.extManager.Get("youtube")
		if ext != nil && extension.GetEffectiveTier(ext) == "pro" && !a.IsProUser() {
			return map[string]interface{}{
				"error":        "YouTube Ingestion is a Pro feature. Please upgrade your plan to unlock.",
				"requires_pro": true,
			}
		}
	}

	var downloadQuality string
	var autoDownload bool
	if extJSON, err := repo.GetExtensionConfig(); err == nil && extJSON != "" && extJSON != "{}" {
		var extCfg map[string]map[string]interface{}
		if err := json.Unmarshal([]byte(extJSON), &extCfg); err == nil {
			if ytCfg, ok := extCfg["youtube"]; ok {
				if ad, ok := ytCfg["auto_download"].(bool); ok {
					autoDownload = ad
				}
				if dq, ok := ytCfg["download_quality"].(string); ok {
					downloadQuality = dq
				}
			}
		}
	}
	utils.Infof("[YOUTUBE_INGEST] Settings resolved -> auto_download: %v, download_quality: %q", autoDownload, downloadQuality)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	doc, result, err := a.notebookService.IngestYouTubeVideo(ctx, cleanURL, a.extRunner, ext)
	if err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Failed to ingest YouTube video: %v", err),
		}
	}

	notebookID := uuid.New().String()
	jsonFileName := fmt.Sprintf("%s.json", notebookID)
	jsonFilePath := filepath.Join(a.notebookUploadDir, jsonFileName)

	jsonBytes, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Failed to serialize video metadata: %v", err),
		}
	}

	if err := os.WriteFile(jsonFilePath, jsonBytes, 0o644); err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Failed to save video metadata: %v", err),
		}
	}

	fileHash := utils.MD5Hex(result.VideoID)
	profileID := a.resolveExplicitActiveProfileID()
	title := strings.TrimSpace(result.Title)
	if title == "" {
		title = "YouTube Video"
	}

	err = repo.CreateNotebook(notebookID, title, jsonFilePath, "youtube", "", fileHash, len(result.Chapters), profileID)
	if err != nil {
		_ = os.Remove(jsonFilePath)
		return map[string]interface{}{
			"error": err.Error(),
		}
	}

	_ = repo.UpdateNotebookStatus(notebookID, "uploaded")

	// Pre-create syllabus draft from chapters (1-based page numbers)
	chaptersDraft := make([]models.SyllabusChapterDraft, 0, len(result.Chapters))
	for i, ch := range result.Chapters {
		pageNum := i + 1
		chaptersDraft = append(chaptersDraft, models.SyllabusChapterDraft{
			Title:     ch.Title,
			StartPage: pageNum,
			EndPage:   pageNum,
		})
	}
	if err := persistSyllabusDraft(repo, notebookID, len(result.Chapters), chaptersDraft, false); err != nil {
		_ = os.Remove(jsonFilePath)
		_ = repo.DeleteNotebook(notebookID)
		return map[string]interface{}{
			"error": fmt.Sprintf("failed to save syllabus draft: %v", err),
		}
	}

	// Trigger non-blocking background video download if enabled
	if autoDownload {
		videoDir := filepath.Join(a.notebookUploadDir, "videos")
		if err := os.MkdirAll(videoDir, 0o755); err != nil {
			utils.Warnf("[YOUTUBE_CACHE] Failed to create video directory %s: %v", videoDir, err)
		}
		videoFilePath := filepath.Join(videoDir, fmt.Sprintf("%s.mp4", notebookID))
		if downloadQuality == "" {
			downloadQuality = "720p"
		}
		go func(vURL, outPath, qual string) {
			defer func() {
				if r := recover(); r != nil {
					utils.Errorf("[YOUTUBE_CACHE] Panic during background video download for %s: %v", notebookID, r)
				}
			}()
			dlCtx, dlCancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer dlCancel()
			utils.Infof("[YOUTUBE_CACHE] Starting background video download for %s (%s)...", notebookID, vURL)
			if err := a.notebookService.DownloadYouTubeVideo(dlCtx, vURL, outPath, qual, a.extRunner, ext); err != nil {
				utils.Warnf("[YOUTUBE_CACHE] Background video download failed for %s: %v", notebookID, err)
			} else {
				utils.Infof("[YOUTUBE_CACHE] Video successfully cached at %s", outPath)
			}
		}(cleanURL, videoFilePath, downloadQuality)
	}

	return map[string]interface{}{
		"id":            notebookID,
		"file_name":     title,
		"file_type":     "youtube",
		"page_count":    len(result.Chapters),
		"word_count":    doc.WordCount,
		"chunk_count":   0,
		"indexed_count": 0,
		"failed_count":  0,
		"status":        "draft_ready",
		"video_id":      result.VideoID,
		"uploader":      result.Uploader,
		"duration":      result.DurationSeconds,
	}
}

func (a *App) finalizeNotebookUpload(uploadResult *notebook.UploadResult) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	if uploadResult == nil {
		return map[string]interface{}{
			"error": "upload failed",
		}
	}

	// Extract lightweight metadata for page count and size details during initial upload.
	meta, err := a.notebookService.ExtractMetadata(uploadResult.FilePath, uploadResult.FileType)
	if err != nil {
		_ = a.notebookService.DeleteFile(uploadResult.FilePath)
		return map[string]interface{}{
			"error": err.Error(),
		}
	}

	// Compute file hash for cloud sync identification.
	fileHash, hashErr := utils.FileSHA256(uploadResult.FilePath)
	if hashErr != nil {
		_ = a.notebookService.DeleteFile(uploadResult.FilePath)
		return map[string]interface{}{
			"error": fmt.Sprintf("failed to compute file hash: %v", hashErr),
		}
	}

	profileID := a.resolveExplicitActiveProfileID()
	// Check for duplicate document in the current profile (or global)
	existingNb, findErr := repo.FindNotebookByFileHash(fileHash, profileID)
	if findErr != nil {
		utils.Warnf("finalizeNotebookUpload: error checking duplicate file_hash: %v", findErr)
	} else if existingNb != nil {
		_ = a.notebookService.DeleteFile(uploadResult.FilePath)
		return map[string]interface{}{
			"id":          existingNb.ID,
			"file_name":   existingNb.Title,
			"file_type":   existingNb.FileType,
			"page_count":  existingNb.PageCount,
			"chunk_count": existingNb.ChunkCount,
			"status":      existingNb.Status,
			"duplicate":   true,
			"existing_id": existingNb.ID,
			"message":     fmt.Sprintf("Document already exists as '%s'", existingNb.Title),
		}
	}

	// Create notebook record as unlinked; Sprint 11 uses a draft/confirm ingestion flow.
	err = repo.CreateNotebook(uploadResult.ID, uploadResult.FileName, uploadResult.FilePath, uploadResult.FileType, "", fileHash, meta.PageCount, profileID)
	if err != nil {
		_ = a.notebookService.DeleteFile(uploadResult.FilePath)
		return map[string]interface{}{
			"error": err.Error(),
		}
	}

	status := "uploaded"
	_ = repo.UpdateNotebookStatus(uploadResult.ID, status)

	return map[string]interface{}{
		"id":            uploadResult.ID,
		"file_name":     uploadResult.FileName,
		"file_type":     uploadResult.FileType,
		"size":          uploadResult.Size,
		"page_count":    meta.PageCount,
		"word_count":    meta.WordCount,
		"chunk_count":   0,
		"indexed_count": 0,
		"failed_count":  0,
		"status":        status,
	}
}

// resolveExplicitActiveProfileID returns the active profile ID from user settings
// only when an explicit active profile has been set — no fallback to oldest profile.
func (a *App) resolveExplicitActiveProfileID() string {
	repo := a.getRepo()
	if repo == nil {
		return ""
	}
	s, err := repo.GetUserSettings()
	if err == nil && s != nil && s.ActiveProfileID != "" {
		return s.ActiveProfileID
	}
	return ""
}

// DraftNotebookSyllabus creates editable chapter ranges for HITL verification.
func (a *App) getNotebookAndRepo(notebookID string) (*db.Repository, *models.Notebook, map[string]interface{}) {
	repo := a.getRepo()
	if repo == nil {
		return nil, nil, map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return nil, nil, map[string]interface{}{"error": "notebook id is required"}
	}
	if a.notebookService == nil {
		return nil, nil, map[string]interface{}{"error": "notebook service not initialized"}
	}

	nb, err := repo.GetNotebookByID(notebookID)
	if err != nil {
		return nil, nil, map[string]interface{}{"error": err.Error()}
	}
	if nb == nil {
		return nil, nil, map[string]interface{}{"error": "notebook not found"}
	}
	return repo, nb, nil
}

func persistSyllabusDraft(repo *db.Repository, notebookID string, pageCount int, chapters []models.SyllabusChapterDraft, fallbackUsed bool) error {
	draftJSON, err := json.Marshal(models.SyllabusDraft{PageCount: pageCount, Chapters: chapters, FallbackUsed: fallbackUsed})
	if err != nil {
		return fmt.Errorf("failed to marshal draft: %w", err)
	}
	if err := repo.UpdateNotebookSyllabusDraft(notebookID, string(draftJSON)); err != nil {
		return fmt.Errorf("failed to persist syllabus draft: %w", err)
	}
	if err := repo.UpdateNotebookStatus(notebookID, "draft_ready"); err != nil {
		return fmt.Errorf("failed to update status to draft_ready: %w", err)
	}
	return nil
}

// DraftNotebookSyllabus creates editable chapter ranges for HITL verification.
// Uses bookmark extraction only (no LLM) for fast default response.
// If regenerate=true, runs full extraction+LLM (same as AICleanupNotebookSyllabus).
// If regenerate=false and a draft exists in DB, returns the persisted draft.
func (a *App) DraftNotebookSyllabus(notebookID string, regenerate bool) map[string]interface{} {
	repo, nb, errResp := a.getNotebookAndRepo(notebookID)
	if errResp != nil {
		return errResp
	}

	if strings.EqualFold(strings.TrimSpace(nb.FileType), "anki") {
		return map[string]interface{}{
			"error": "Anki decks are standalone flashcard decks and do not require chapter ingestion.",
		}
	}

	var segments interface{}
	if strings.EqualFold(strings.TrimSpace(nb.FileType), "youtube") {
		if segList, err := a.notebookService.GetYouTubeSegmentTimestamps(nb.FilePath); err == nil {
			segments = segList
		}
	}

	annotateInQueue := func(chapters []models.SyllabusChapterDraft) []models.SyllabusChapterDraft {
		existingTopics, err := repo.GetNotebookTopicsWithBounds(notebookID)
		if err != nil || len(existingTopics) == 0 {
			return chapters
		}
		annotated := make([]models.SyllabusChapterDraft, len(chapters))
		for i, ch := range chapters {
			annotated[i] = ch
			for _, et := range existingTopics {
				// Match if exact page bounds match OR page ranges overlap
				if (et.StartPage == ch.StartPage && et.EndPage == ch.EndPage) ||
					(ch.StartPage > 0 && et.StartPage > 0 && ch.EndPage >= et.StartPage && ch.StartPage <= et.EndPage) {
					annotated[i].InQueue = true
					break
				}
			}
		}
		return annotated
	}

	// Try to load persisted draft if not regenerating
	if !regenerate {
		draftJSON, err := repo.GetNotebookSyllabusDraft(notebookID)
		if err != nil {
			return map[string]interface{}{"error": err.Error()}
		}
		if draftJSON != "" {
			var persistedDraft models.SyllabusDraft
			if err := json.Unmarshal([]byte(draftJSON), &persistedDraft); err == nil {
				resp := map[string]interface{}{
					"notebook_id":   notebookID,
					"page_count":    persistedDraft.PageCount,
					"chapters":      annotateInQueue(persistedDraft.Chapters),
					"status":        "draft_ready",
					"fallback_used": persistedDraft.FallbackUsed,
				}
				if segments != nil {
					resp["segments"] = segments
				}
				return resp
			}
		}
	}

	// Extract lightweight document sample for page count
	doc, err := a.notebookService.ExtractDocumentSample(nb.FilePath, nb.FileType, 30)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}

	if doc.PageCount <= 0 {
		doc.PageCount = 1
	}

	if err := repo.UpdateNotebookStatus(notebookID, "analyzing"); err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("failed to update notebook status: %v", err)}
	}

	if !regenerate {
		var chapters []models.SyllabusChapterDraft
		fallbackUsed := false

		if res, err := a.notebookService.DraftSyllabusChapters(nb.FileType, nb.FilePath, doc, nil); err == nil && len(res.Chapters) > 0 {
			chapters = res.Chapters
			fallbackUsed = res.FallbackUsed
		}

		if len(chapters) == 0 {
			fallbackUsed = true
			title := strings.TrimSpace(nb.Title)
			if title == "" {
				title = "General"
			}
			chapters = []models.SyllabusChapterDraft{{Title: title, StartPage: 1, EndPage: doc.PageCount}}
		}

		if err := persistSyllabusDraft(repo, notebookID, doc.PageCount, chapters, fallbackUsed); err != nil {
			return map[string]interface{}{"error": err.Error()}
		}
		resp := map[string]interface{}{
			"notebook_id":   notebookID,
			"page_count":    doc.PageCount,
			"chapters":      annotateInQueue(chapters),
			"status":        "draft_ready",
			"fallback_used": fallbackUsed,
		}
		if segments != nil {
			resp["segments"] = segments
		}
		return resp
	}

	// regenerate=true: full extraction + LLM (used by AI Clean Up)
	// Stop and return error if LLM is unavailable or draft generation fails.
	a.aiMutex.Lock()
	heavyLLM := a.heavyLLMProvider
	a.aiMutex.Unlock()

	if heavyLLM == nil {
		_ = repo.UpdateNotebookStatus(notebookID, statusDraftReady)
		return map[string]interface{}{"error": "heavy LLM provider is not available for AI cleanup"}
	}

	result, llmErr := a.notebookService.DraftSyllabusChapters(nb.FileType, nb.FilePath, doc, heavyLLM)
	if llmErr != nil {
		_ = repo.UpdateNotebookStatus(notebookID, "draft_ready")
		return map[string]interface{}{"error": fmt.Sprintf("AI extraction failed: %v", llmErr)}
	}
	if len(result.Chapters) == 0 {
		_ = repo.UpdateNotebookStatus(notebookID, "draft_ready")
		return map[string]interface{}{"error": "AI extraction returned no chapters"}
	}

	if err := persistSyllabusDraft(repo, notebookID, doc.PageCount, result.Chapters, result.FallbackUsed); err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	resp := map[string]interface{}{
		"notebook_id":   notebookID,
		"page_count":    doc.PageCount,
		"chapters":      annotateInQueue(result.Chapters),
		"status":        "draft_ready",
		"fallback_used": result.FallbackUsed,
	}
	if segments != nil {
		resp["segments"] = segments
	}
	return resp
}

// CleanSyllabus re-runs chapter extraction with LLM to improve bookmark-based drafts.
// Explicit user action — not called automatically.
func (a *App) CleanSyllabus(notebookID string) map[string]interface{} {
	return a.DraftNotebookSyllabus(notebookID, true)
}

// ConfirmNotebookSyllabus commits notebook ingestion from user-confirmed chapter bounds.
func (a *App) ConfirmNotebookSyllabus(notebookID string, chapters []models.SyllabusChapterDraft) map[string]interface{} {
	notebookID = strings.TrimSpace(notebookID)
	mu := getNotebookOpLock(notebookID)
	mu.Lock()
	defer mu.Unlock()

	repo, nb, errResp := a.getNotebookAndRepo(notebookID)
	if errResp != nil {
		return errResp
	}

	// Extract document only when a full re-ingest is necessary. We'll try to detect
	// whether a metadata-only or topic-metadata-only update is sufficient.
	normalized := notebook.NormalizeSyllabusChapters(chapters, nb.PageCount)
	if len(normalized) == 0 {
		return map[string]interface{}{"error": "at least one valid chapter is required"}
	}
	sort.SliceStable(normalized, func(i, j int) bool {
		return normalized[i].StartPage < normalized[j].StartPage
	})

	// Attempt to fetch existing topics/bounds for this notebook to decide path
	existingTopics, etErr := repo.GetNotebookTopicsWithBounds(notebookID)
	if len(existingTopics) > 0 {
		sort.SliceStable(existingTopics, func(i, j int) bool {
			if existingTopics[i].StartPage != existingTopics[j].StartPage {
				return existingTopics[i].StartPage < existingTopics[j].StartPage
			}
			return existingTopics[i].TopicID < existingTopics[j].TopicID
		})
	}
	existingTopicIDs := make(map[string]struct{}, len(existingTopics))
	for _, et := range existingTopics {
		existingTopicIDs[et.TopicID] = struct{}{}
	}
	if etErr != nil {
		// Log but continue with conservative full re-ingest flow
		utils.Warnf("ConfirmNotebookSyllabus: unable to load existing topics for %s: %v", notebookID, etErr)
	}

	// If notebook already chunked and we have existing topic info, compare bounds/titles
	if nb.Status == statusChunked && len(existingTopics) > 0 {
		boundsChanged := false
		titlesChanged := false

		if len(existingTopics) != len(normalized) {
			boundsChanged = true
		} else {
			for i := range normalized {
				if existingTopics[i].StartPage != normalized[i].StartPage || existingTopics[i].EndPage != normalized[i].EndPage {
					boundsChanged = true
					break
				}
				if strings.TrimSpace(existingTopics[i].Title) != strings.TrimSpace(normalized[i].Title) {
					titlesChanged = true
				}
			}
		}

		if !boundsChanged && !titlesChanged {
			// Nothing changed (no chapter or title changes) — treat as metadata_only/no-op
			utils.Infof("ConfirmNotebookSyllabus: metadata_only (no chapter/title changes) for %s", notebookID)
			a.reconcileConfirmedNotebookTask(repo, notebookID, nb.ProfileID, nb.StudyStatus)
			return map[string]interface{}{
				"success":     true,
				"status":      nb.Status,
				"notebook_id": notebookID,
				"mode":        "metadata_only",
			}
		}

		if !boundsChanged && titlesChanged {
			// Only titles changed — update topic titles in-place and preserve chunks/vectors
			utils.Infof("ConfirmNotebookSyllabus: topic_metadata_only for %s — updating topic titles only", notebookID)

			topicItems := make([]db.TopicBatchItem, 0, len(existingTopics))
			topicIDs := make([]string, 0, len(existingTopics))
			for i, et := range existingTopics {
				topicItems = append(topicItems, db.TopicBatchItem{TopicID: et.TopicID, Title: normalized[i].Title})
				topicIDs = append(topicIDs, et.TopicID)
			}

			if err := repo.EnsureTopicsBatch(topicItems); err != nil {
				_ = repo.UpdateNotebookStatus(notebookID, statusFailed)
				return map[string]interface{}{"error": "failed to update topics: " + err.Error()}
			}

			if len(topicIDs) > 0 {
				_ = repo.UpdateNotebookTopic(notebookID, topicIDs[0])
			}

			a.reconcileConfirmedNotebookTask(repo, notebookID, nb.ProfileID, nb.StudyStatus)

			// Return without running extraction/ingestion or embedding updates
			return map[string]interface{}{
				"success":     true,
				"status":      nb.Status,
				"notebook_id": notebookID,
				"mode":        "topic_metadata_only",
				"topic_ids":   topicIDs,
			}
		}
		// If boundsChanged==true fall through to full re-ingest
	}

	// Full re-ingest path (extract document and rebuild chunks)
	doc, err := a.notebookService.ExtractDocument(nb.FilePath, nb.FileType)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}

	// Re-normalize with real page count from document
	normalized = notebook.NormalizeSyllabusChapters(chapters, doc.PageCount)
	if len(normalized) == 0 {
		return map[string]interface{}{"error": "at least one valid chapter is required"}
	}
	sort.SliceStable(normalized, func(i, j int) bool {
		return normalized[i].StartPage < normalized[j].StartPage
	})

	// Collect all topics and bounds for batch processing
	topicItems := make([]db.TopicBatchItem, 0, len(normalized))
	boundsItems := make([]db.TopicPageBoundsBatchItem, 0, len(normalized))
	topicIDs := make([]string, 0, len(normalized))

	for i, ch := range normalized {
		chTitle := strings.TrimSpace(ch.Title)
		if chTitle == "" {
			chTitle = fmt.Sprintf("Chapter %d", i+1)
		}
		// Keep topic identity stable when a user renames a chapter. Titles are
		// mutable metadata; queue tasks and chunks must not lose their lineage.
		topicID := fmt.Sprintf("nb-%s-ch-%02d", notebookID, i+1)
		if i < len(existingTopics) && strings.TrimSpace(existingTopics[i].TopicID) != "" {
			topicID = existingTopics[i].TopicID
		}
		topicIDs = append(topicIDs, topicID)

		topicItems = append(topicItems, db.TopicBatchItem{
			TopicID: topicID,
			Title:   chTitle,
		})

		boundsItems = append(boundsItems, db.TopicPageBoundsBatchItem{
			TopicID:   topicID,
			StartPage: ch.StartPage,
			EndPage:   ch.EndPage,
		})
	}

	// Batch create/update topics
	if err := repo.EnsureTopicsBatch(topicItems); err != nil {
		_ = repo.UpdateNotebookStatus(notebookID, "failed")
		return map[string]interface{}{"error": "failed to create topics: " + err.Error()}
	}

	// Batch update page bounds
	if err := repo.UpdateTopicPageBoundsBatch(boundsItems); err != nil {
		_ = repo.UpdateNotebookStatus(notebookID, "failed")
		// Cleanup only topics provably created in this request; skip cleanup if existing-topic lookup failed.
		if etErr == nil {
			var toDelete []string
			for _, item := range topicItems {
				if _, existed := existingTopicIDs[item.TopicID]; !existed {
					toDelete = append(toDelete, item.TopicID)
				}
			}
			_ = repo.DeleteTopics(toDelete)
		}
		return map[string]interface{}{"error": "failed to persist topic bounds: " + err.Error()}
	}

	if len(topicIDs) > 0 {
		_ = repo.UpdateNotebookTopic(notebookID, topicIDs[0])
	}

	// Track which topic IDs were newly created for cleanup
	var newlyCreatedTopicIDs []string
	if etErr == nil {
		for _, item := range topicItems {
			if _, existed := existingTopicIDs[item.TopicID]; !existed {
				newlyCreatedTopicIDs = append(newlyCreatedTopicIDs, item.TopicID)
			}
		}
	}

	groups, allChunks := notebook.BuildTopicGroupsFromChapters(notebookID, doc, topicIDs, normalized)
	if len(groups) == 0 || len(allChunks) == 0 {
		_ = repo.UpdateNotebookStatus(notebookID, "failed")
		// Cleanup: delete only newly created topic rows to avoid orphaned records
		_ = repo.DeleteTopics(newlyCreatedTopicIDs)
		return map[string]interface{}{"error": "confirmed chapters produced no chunks"}
	}

	utils.Infof("ConfirmNotebookSyllabus: full_reingest for %s — creating %d chunks", notebookID, len(allChunks))

	emitIngestionProgress(a, ingestionProgressPayload{
		NotebookID: notebookID,
		Status:     "chunking",
		Message:    fmt.Sprintf("Creating %d chunks for confirmed chapters", len(allChunks)),
		Phase:      "chunking",
		Processed:  0,
		Total:      len(allChunks),
		Percent:    20,
	})

	if err := repo.IngestNotebookContentByTopic(notebookID, groups); err != nil {
		_ = repo.UpdateNotebookStatus(notebookID, "failed")
		// Cleanup: delete only newly created topic rows to avoid orphaned records
		_ = repo.DeleteTopics(newlyCreatedTopicIDs)
		emitIngestionProgress(a, ingestionProgressPayload{
			NotebookID: notebookID,
			Status:     "failed",
			Message:    "Chunk ingestion failed",
			Phase:      "chunking",
			Processed:  0,
			Total:      len(allChunks),
			Percent:    100,
		})
		return map[string]interface{}{"error": "chunk ingestion failed: " + err.Error()}
	}

	// Link new topics to notebook in database
	if err := repo.LinkNotebookTopics(notebookID, topicIDs); err != nil {
		_ = repo.UpdateNotebookStatus(notebookID, "failed")
		// Cleanup: delete newly created topic rows (cascades to chunks, cards, etc.) to avoid orphaned records
		_ = repo.DeleteTopics(newlyCreatedTopicIDs)
		return map[string]interface{}{"error": "failed to link notebook topics: " + err.Error()}
	}
	if err := repo.ReconcileReadingTasksForNotebook(notebookID); err != nil {
		_ = repo.UpdateNotebookStatus(notebookID, "failed")
		return map[string]interface{}{"error": "failed to reconcile reading tasks: " + err.Error()}
	}

	// Delete old orphaned topics that are no longer part of the new syllabus
	if etErr == nil {
		newTopicIDsMap := make(map[string]bool)
		for _, tid := range topicIDs {
			newTopicIDsMap[tid] = true
		}
		var orphanedTopicIDs []string
		for _, et := range existingTopics {
			if !newTopicIDsMap[et.TopicID] {
				orphanedTopicIDs = append(orphanedTopicIDs, et.TopicID)
			}
		}
		_ = repo.DeleteTopics(orphanedTopicIDs)
	}

	status := "chunked"
	emitIngestionProgress(a, ingestionProgressPayload{
		NotebookID: notebookID,
		Status:     status,
		Message:    "Chunking complete",
		Phase:      "complete",
		Processed:  len(allChunks),
		Total:      len(allChunks),
		Percent:    100,
	})

	_ = repo.UpdateNotebookStatus(notebookID, status)

	a.reconcileConfirmedNotebookTask(repo, notebookID, nb.ProfileID, nb.StudyStatus)

	ragEnabled, err := repo.GetRAGEnabled()
	if err == nil && ragEnabled && a.indexQueue != nil {
		a.indexQueue.Enqueue(notebookID)
	}

	return map[string]interface{}{
		"success":     true,
		"status":      status,
		"notebook_id": notebookID,
		"mode":        "full_reingest",
		"topic_ids":   topicIDs,
		"chunk_count": len(allChunks),
	}
}

func (a *App) reconcileConfirmedNotebookTask(repo *db.Repository, notebookID, profileID, currentStudyStatus string) {
	isActivated := currentStudyStatus == "active"
	// Initial ingestion may auto-activate when capacity is available. Deep re-ingestion
	// preserves the user's existing active/dormant choice; activation remains explicit.
	deepReingest := false
	if currentNotebook, err := repo.GetNotebookByID(notebookID); err == nil && currentNotebook != nil {
		deepReingest = currentNotebook.ExtractionEngine == "deep_structured"
	}
	if (currentStudyStatus == "dormant" || currentStudyStatus == "") && !deepReingest {
		settings, err := repo.GetUserSettings()
		maxActive := 4
		targetProfileID := profileID
		if err == nil && settings != nil {
			if settings.MaxActiveNotebooks > 0 {
				maxActive = settings.MaxActiveNotebooks
			}
			if targetProfileID == "" {
				targetProfileID = settings.ActiveProfileID
			}
		}
		activeCount, countErr := repo.CountExactActiveNotebooksForProfile(targetProfileID)
		if countErr != nil {
			utils.Warnf("[INGESTION] failed to count active notebooks for profile %s: %v", targetProfileID, countErr)
		} else if activeCount < maxActive {
			if err := repo.UpdateNotebookStudyStatus(notebookID, "active"); err != nil {
				utils.Warnf("[INGESTION] failed to auto-activate notebook %s: %v", notebookID, err)
			} else {
				isActivated = true
			}
		}
	}

	// Seed initial READING task into study_queue if active
	if isActivated {
		settings, err := repo.GetUserSettings()
		targetWords := 3000
		minWords := 0
		if err != nil {
			utils.Warnf("[INGESTION] failed to load user settings for notebook %s, using default: %v", notebookID, err)
		} else if settings != nil && settings.TargetSessionWords > 0 {
			targetWords = settings.TargetSessionWords
			minWords = settings.MinSessionWords
		}

		if err := repo.EnsurePendingReadingTaskForNotebook(notebookID, targetWords, minWords); err != nil {
			utils.Warnf("[INGESTION] failed to ensure initial reading task for %s: %v", notebookID, err)
		}
	}
}

// GetNotebooks retrieves all notebooks, optionally filtered by topic and profile.
// When profileID is empty, returns all notebooks (backward compatible).
// When profileID is set, returns only notebooks belonging to that profile or unassigned notebooks.
func (a *App) GetNotebooks(topicID, profileID string) []map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return []map[string]interface{}{{"error": errDatabaseNotInitialized}}
	}
	notebooks, err := repo.GetNotebooks(topicID, profileID)
	if err != nil {
		return []map[string]interface{}{
			{"error": err.Error()},
		}
	}

	result := make([]map[string]interface{}, 0, len(notebooks))
	for _, nb := range notebooks {
		result = append(result, map[string]interface{}{
			"id":              nb.ID,
			"title":           nb.Title,
			"file_type":       nb.FileType,
			"topic_id":        nb.TopicID,
			"status":          nb.Status,
			"indexing_status": nb.IndexingStatus,
			"page_count":      nb.PageCount,
			"chunk_count":     nb.ChunkCount,
			"priority":        nb.Priority,
			"exam_deadline":   nb.ExamDeadline,
			"uploaded_at":     nb.UploadedAt,
			"profile_id":      nb.ProfileID,
			"study_status":    nb.StudyStatus,
			"start_page":      nb.StartPage,
			"end_page":        nb.EndPage,
			"flashcard_count":    nb.FlashcardCount,
			"extraction_engine":  nb.ExtractionEngine,
			"completion_percent": nb.CompletionPercent,
		})
	}

	return result
}

// GetNotebookTopicTree returns notebook-scoped topic options for hierarchical selectors.
// Includes notebooks from the active profile and any linked/inherited flashcard profiles so
// that inherited flashcards can navigate to their source PDF pages and notes.
func (a *App) GetNotebookTopicTree() ([]models.NotebookTopicTreeNode, error) {
	repo := a.getRepo()
	if repo == nil {
		return nil, errors.New(errDatabaseNotInitialized)
	}
	profileID := a.resolveExplicitActiveProfileID()
	var profileIDs []string
	if profileID != "" {
		profileIDs = []string{profileID}
	}
	tree, err := repo.GetNotebookTopicTree(profileIDs)
	if err != nil {
		return nil, err
	}

	return tree, nil
}

func emitIngestionProgress(a *App, payload ingestionProgressPayload) {
	if a == nil {
		return
	}
	a.emitEvent(ingestionEventName, payload)
}

// UpdateNotebookTitle updates notebook metadata for user edits before re-ingestion.
func (a *App) UpdateNotebookTitle(notebookID string, title string) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	notebookID = strings.TrimSpace(notebookID)
	title = strings.TrimSpace(title)
	if notebookID == "" {
		return map[string]interface{}{"error": "notebook id is required"}
	}
	if title == "" {
		return map[string]interface{}{"error": "title is required"}
	}

	if err := repo.UpdateNotebookTitle(notebookID, title); err != nil {
		return map[string]interface{}{"error": err.Error()}
	}

	return map[string]interface{}{"success": true}
}

// UpdateNotebookPriority updates the notebook priority level (1-10).
func (a *App) UpdateNotebookPriority(notebookID string, priority int) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	notebookID = strings.TrimSpace(notebookID)
	if notebookID == "" {
		return map[string]interface{}{"error": "notebook id is required"}
	}
	// Clamp priority to valid range 1-10
	if priority < 1 {
		priority = 1
	}
	if priority > 10 {
		priority = 10
	}

	if err := repo.UpdateNotebookPriority(notebookID, priority); err != nil {
		return map[string]interface{}{"error": err.Error()}
	}

	return map[string]interface{}{"success": true}
}

// DeleteNotebook removes a notebook and its associated file
func (a *App) DeleteNotebook(notebookID string) map[string]interface{} {
	notebookID = strings.TrimSpace(notebookID)
	mu := getNotebookOpLock(notebookID)
	mu.Lock()
	defer mu.Unlock()

	repo, nb, errResp := a.getNotebookAndRepo(notebookID)
	if errResp != nil {
		return errResp
	}

	// 1. Delete associated physical file from disk ONLY if it resides in the internal upload sandbox.
	// ponytail: never delete user's original external files (e.g. Downloads, Documents, Desktop)
	if nb.FilePath != "" && a.notebookService != nil {
		if err := a.notebookService.DeleteFile(nb.FilePath); err != nil && !os.IsNotExist(err) {
			// If error was ErrFileOutsideUploadDir, ignore it safely — external file must remain untouched!
			if !errors.Is(err, notebook.ErrFileOutsideUploadDir) && !strings.Contains(err.Error(), "outside upload directory") {
				return map[string]interface{}{
					"error": fmt.Sprintf("failed to delete notebook file %s: %v", nb.FilePath, err),
				}
			}
		}
	}

	// 2. Clean up internal extracted media cache and cached YouTube video for this notebook if present
	mediaDir := filepath.Join(a.GetNotebookUploadDir(), "media", notebookID)
	_ = os.RemoveAll(mediaDir)
	videoPath := filepath.Join(a.GetNotebookUploadDir(), "videos", fmt.Sprintf("%s.mp4", notebookID))
	_ = os.Remove(videoPath)

	// 3. Delete database record and all associated chunks/topics/tasks
	if err := repo.DeleteNotebook(notebookID); err != nil {
		return map[string]interface{}{
			"error": err.Error(),
		}
	}

	return map[string]interface{}{
		"success": true,
	}
}

// GetProfileDailyPace calculates and returns the daily study pace to meet the profile deadline.
func (a *App) GetProfileDailyPace(profileID string) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return map[string]interface{}{"error": "profile id is required"}
	}

	p, err := repo.GetProfileByID(profileID)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	if p == nil {
		return map[string]interface{}{"error": "profile not found"}
	}

	remainingWords, err := repo.GetProfileRemainingWords(profileID)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}

	if p.DeadlineAt <= 0 {
		return map[string]interface{}{
			"has_deadline":     false,
			"deadline":         "",
			"daily_pace":       0,
			"remaining_words":  remainingWords,
			"days_remaining":   0,
			"sessions_per_day": 0,
			"pace_label":       "",
		}
	}

	deadlineTime := time.Unix(p.DeadlineAt, 0).UTC()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	deadlineDate := time.Date(deadlineTime.Year(), deadlineTime.Month(), deadlineTime.Day(), 0, 0, 0, 0, time.UTC)

	daysRemaining := int(deadlineDate.Sub(today).Hours() / 24)

	var dailyPace int
	if daysRemaining > 0 {
		dailyPace = int(math.Ceil(float64(remainingWords) / float64(daysRemaining)))
	} else {
		dailyPace = remainingWords
	}

	settings, err := repo.GetUserSettings()
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("failed to load user settings: %v", err)}
	}
	if settings == nil {
		return map[string]interface{}{"error": "user settings not found"}
	}

	var targetWords int
	if p.TargetSessionWords != nil && *p.TargetSessionWords > 0 {
		targetWords = *p.TargetSessionWords
	} else if settings.TargetSessionWords > 0 {
		targetWords = settings.TargetSessionWords
	} else {
		return map[string]interface{}{"error": "invalid target_session_words in user settings"}
	}

	// Workload in sessions
	remainingSessions := 0
	if remainingWords > 0 && targetWords > 0 {
		remainingSessions = int(math.Ceil(float64(remainingWords) / float64(targetWords)))
	}

	// Planning helper: scheduled study windows remaining before deadline
	slotsPerDay := 1
	var parsedSlots []struct {
		Name  string `json:"name"`
		Start string `json:"start"`
		End   string `json:"end"`
	}
	if strings.TrimSpace(settings.StudySlotsJSON) != "" && settings.StudySlotsJSON != "[]" {
		if err := json.Unmarshal([]byte(settings.StudySlotsJSON), &parsedSlots); err == nil && len(parsedSlots) > 0 {
			slotsPerDay = len(parsedSlots)
		}
	}
	windowDays := daysRemaining
	if windowDays < 0 {
		windowDays = 0
	}
	remainingWindows := windowDays * slotsPerDay
	uncoveredSessions := remainingSessions - remainingWindows
	if uncoveredSessions < 0 {
		uncoveredSessions = 0
	}

	// Pure 7-day rolling average pace & projected finish
	wordsPast7Days, sessionsPast7Days, _ := repo.GetProfileCompletedReadingStatsPastNDays(profileID, 7)

	requiredDailySessions := 0.0
	if daysRemaining > 0 && remainingSessions > 0 {
		requiredDailySessions = float64(remainingSessions) / float64(daysRemaining)
	} else if daysRemaining == 0 && remainingSessions > 0 {
		requiredDailySessions = float64(remainingSessions)
	}
	currentDailySessions := float64(sessionsPast7Days) / 7.0

	var feasibilityStatus string
	projectedFinishStr := ""
	weeksToFinish := 0.0
	daysGap := 0

	if sessionsPast7Days > 0 && remainingSessions > 0 {
		weeksToFinish = float64(remainingSessions) / float64(sessionsPast7Days)
		daysToFinish := int(math.Ceil(weeksToFinish * 7.0))
		projectedFinishDate := today.AddDate(0, 0, daysToFinish)
		projectedFinishStr = projectedFinishDate.Format(dateFormatYYYYMMDD)
		daysGap = int(deadlineDate.Sub(projectedFinishDate).Hours() / 24)
	}

	switch {
	case daysRemaining < 0 && remainingSessions > 0:
		feasibilityStatus = "DEADLINE_PASSED"
	case remainingSessions == 0:
		feasibilityStatus = "ON_TRACK"
	case daysRemaining == 0:
		feasibilityStatus = "AT_RISK"
	case sessionsPast7Days < 2:
		feasibilityStatus = "NO_DATA"
	case currentDailySessions >= requiredDailySessions:
		feasibilityStatus = "ON_TRACK"
	default:
		feasibilityStatus = "AT_RISK"
	}

	// Friendly human pace label
	paceLabel := ""
	switch feasibilityStatus {
	case "DEADLINE_PASSED":
		paceLabel = "Target deadline has passed"
	case "NO_DATA":
		paceLabel = "Estimating pace"
	case "AT_RISK":
		if daysRemaining == 0 {
			paceLabel = "Due today — finish remaining sessions"
		} else {
			paceLabel = "Behind pace — below 7-day target"
		}
	case "ON_TRACK":
		if remainingSessions == 0 {
			paceLabel = "All reading completed"
		} else {
			paceLabel = "On track for deadline"
		}
	}

	return map[string]interface{}{
		"has_deadline":            true,
		"deadline":                deadlineTime.Format(dateFormatYYYYMMDD),
		"daily_pace":              dailyPace,
		"remaining_words":         remainingWords,
		"remaining_sessions":      remainingSessions,
		"target_session_words":    targetWords,
		"days_remaining":          daysRemaining,
		"days_gap":                daysGap,
		"slots_per_day":           slotsPerDay,
		"remaining_windows":       remainingWindows,
		"uncovered_sessions":      uncoveredSessions,
		"sessions_past_7_days":    sessionsPast7Days,
		"words_past_7_days":       wordsPast7Days,
		"weeks_to_finish":         math.Round(weeksToFinish*10) / 10,
		"sessions_per_day":        math.Round(requiredDailySessions*10) / 10,
		"required_daily_sessions": math.Round(requiredDailySessions*10) / 10,
		"current_daily_sessions":  math.Round(currentDailySessions*10) / 10,
		"feasibility_status":      feasibilityStatus,
		"projected_finish":        projectedFinishStr,
		"pace_label":              paceLabel,
		"study_slots_json":        settings.StudySlotsJSON,
	}
}

// UpgradeNotebookToStructuredPDF re-extracts an existing PDF using the deep_pdf (PyMuPDF) engine.
func (a *App) UpgradeNotebookToStructuredPDF(notebookID string) map[string]interface{} {
	_, nb, errResp := a.getNotebookAndRepo(notebookID)
	if errResp != nil {
		return errResp
	}

	if !strings.EqualFold(nb.FileType, "pdf") {
		return map[string]interface{}{"error": "only PDF documents can be upgraded with Deep PDF"}
	}

	var ext *extension.Extension
	if a.extManager != nil {
		ext, _ = a.extManager.Get("deep_pdf")
	}
	effectiveTier := "pro"
	if ext != nil {
		effectiveTier = extension.GetEffectiveTier(ext)
	}
	if effectiveTier == "pro" && !a.IsProUser() {
		return map[string]interface{}{
			"error":        "Deep Structured PDF Ingestion is a Pro feature. Please upgrade your plan to unlock.",
			"requires_pro": true,
		}
	}

	// Delegate to unified extraction worker
	a.runDeepPDFExtraction(nb.ID, nb.FilePath, nb.Title, ext, nb.Status, nb.StudyStatus)

	return map[string]interface{}{
		"success":     true,
		"notebook_id": nb.ID,
		"status":      "processing",
	}
}

// GetNotebookCertificateStats retrieves aggregated study stats and unlock criteria for a notebook certificate.
func (a *App) GetNotebookCertificateStats(notebookID string) (*db.NotebookCertificateStats, error) {
	repo := a.getRepo()
	if repo == nil {
		return nil, errors.New("database not initialized")
	}
	return repo.GetNotebookCertificateStats(notebookID)
}

