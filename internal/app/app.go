package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"

	"ai-tutor/internal/db"
	"ai-tutor/internal/embeddings"
	"ai-tutor/internal/extension"
	"ai-tutor/internal/llm"
	"ai-tutor/internal/models"
	"ai-tutor/internal/notebook"
	"ai-tutor/internal/retrieval"
	"ai-tutor/internal/runtime"
	"ai-tutor/internal/scheduler"
	"ai-tutor/internal/study"
	"ai-tutor/internal/telemetry"
	"ai-tutor/internal/utils"
	pomoevents "ai-tutor/internal/pomodoro/infra/events"
	pomoaudio "ai-tutor/internal/pomodoro/services/audio"
	pomotimer "ai-tutor/internal/pomodoro/services/timer"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// App is the thin Wails bridge — no business logic lives here.
type App struct {
	ctx       context.Context
	repo      *db.Repository
	repoMutex sync.RWMutex
	readyChan chan struct{}
	// aiMutex guards aiReady, aiInitError, embedder, retrievalEngine, and studyService
	// which are written by the InitializeRAG goroutine and read by handler methods.
	aiMutex           sync.Mutex
	embedder          *embeddings.OnnxEmbedder
	retrievalEngine   *retrieval.Engine
	fastLLMProvider   llm.LLMProvider
	heavyLLMProvider  llm.LLMProvider
	scheduler         scheduler.Service
	notebookService   *notebook.Service
	studyService      *study.StudyService
	extManager        *extension.Manager
	extRunner         *extension.Runner
	notebookUploadDir string
	notesDir          string
	aiReady           bool
	aiInitError       string
	extInitError      string
	indexQueue          *retrieval.VectorIndexQueue
	audioOverviewMu     sync.Mutex
	audioOverviewCancel context.CancelFunc
	audioOverviewGenID  string
	extSetupMu          sync.Mutex
	extSetupCancel      context.CancelFunc
	extSetupToken       string
	pomoTimer           *pomotimer.Service
	pomoAudio           *pomoaudio.Service
	notifSvc            *notifications.NotificationService
	sessionMu           sync.RWMutex
	sessionUserID       string
	sessionEmail        string
	sessionIsPro        bool
	sessionGraceExpired bool
	sessionVerifiedAt   int64
}

func NewApp() *App {
	mgr := extension.NewManager()
	var extInitErr string
	if _, err := mgr.Discover(); err != nil {
		extInitErr = err.Error()
	}
	audioSvc := pomoaudio.New()
	return &App{
		readyChan:    make(chan struct{}),
		extManager:   mgr,
		extRunner:    extension.NewRunner(),
		extInitError: extInitErr,
		pomoTimer:    pomotimer.New(),
		pomoAudio:    audioSvc,
	}
}

func (a *App) waitForReady() {
	if a.readyChan != nil {
		<-a.readyChan
	}
}

func (a *App) getRepo() *db.Repository {
	a.waitForReady()
	a.repoMutex.RLock()
	defer a.repoMutex.RUnlock()
	return a.repo
}

// getRepoDirect returns the repository reference without blocking on readyChan.
func (a *App) getRepoDirect() *db.Repository {
	a.repoMutex.RLock()
	defer a.repoMutex.RUnlock()
	return a.repo
}

func initLogging() {
	appDir, err := runtime.ResolveAppDir()
	if err != nil {
		log.Printf("Failed to resolve app directory: %v", err)
		return
	}
	if logErr := utils.InitMultiFileLogger(appDir); logErr != nil {
		log.Printf("Failed to initialize multi-file logger: %v", logErr)
	}
}

func (a *App) initIndexQueue(repo *db.Repository) {
	a.aiMutex.Lock()
	emb := a.embedder
	if emb == nil {
		a.aiMutex.Unlock()
		utils.Warnf("embeddings unavailable, skipping vector index queue initialization")
		return
	}
	if a.indexQueue != nil {
		a.indexQueue.Stop()
	}
	a.indexQueue = retrieval.NewVectorIndexQueue(repo, emb, func(event string, payload any) {
		a.emitEvent(event, payload)
	})
	a.indexQueue.Start()
	q := a.indexQueue
	a.aiMutex.Unlock()

	pendingIDs, err := repo.GetPendingNotebookIDs()
	if err != nil {
		utils.Warnf("failed to retrieve pending notebooks for indexing queue: %v", err)
		return
	}
	for _, id := range pendingIDs {
		q.Enqueue(id)
	}
}

// ServiceStartup is called when Wails v3 initializes the service.
func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.startup(ctx)
	return nil
}

// Startup is kept as a convenience entrypoint for tests/legacy callers.
func (a *App) Startup(ctx context.Context) {
	a.startup(ctx)
}

func (a *App) emitEvent(name string, data ...any) {
	if wailsApp := application.Get(); wailsApp != nil {
		wailsApp.Event.Emit(name, data...)
	}
}

func (a *App) focusWindows() {
	if wailsApp := application.Get(); wailsApp != nil {
		for _, w := range wailsApp.Window.GetAll() {
			w.UnMinimise()
			w.Show()
		}
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx

	// Initialize the structured logging pipeline first using the resolved app data directory
	initLogging()
	a.initDiagnosticHook()

	boot, err := runtime.Bootstrap(ctx)
	if err != nil {
		a.aiInitError = err.Error()
		a.aiReady = false
		if a.readyChan != nil {
			select {
			case <-a.readyChan:
			default:
				close(a.readyChan)
			}
		}
		return
	}

	// Direct, thin structural assignment handoff under lock
	a.repoMutex.Lock()
	a.repo = boot.Repo
	a.repoMutex.Unlock()

	if a.readyChan != nil {
		select {
		case <-a.readyChan:
		default:
			close(a.readyChan)
		}
	}

	a.fastLLMProvider = boot.FastLLMProvider
	a.heavyLLMProvider = boot.HeavyLLMProvider
	a.scheduler = boot.Scheduler
	a.notebookService = boot.NotebookService
	a.notebookUploadDir = boot.NotebookUploadDir
	a.notesDir = boot.NotesDir

	a.aiMutex.Lock()
	a.embedder = boot.Embedder
	a.retrievalEngine = boot.RetrievalEngine
	a.studyService = boot.StudyService
	a.aiReady = boot.AiReady
	a.aiInitError = boot.AiInitError
	a.aiMutex.Unlock()

	if boot.Embedder != nil {
		a.initIndexQueue(boot.Repo)
	}

	// Warm up RAG assets and ONNX embedder silently in background if RAG is enabled
	go a.warmAIBackground()

	// Send minimal anonymous heartbeat ping asynchronously on launch
	telemetry.SendHeartbeat(boot.Repo, getAppVersion())

	if ctx != nil {
		emitter := pomoevents.NewWailsEmitter()
		if a.pomoTimer != nil {
			a.pomoTimer.SetEmitter(emitter)
		}
		if a.pomoAudio != nil {
			a.pomoAudio.SetEmitter(emitter)
		}
	}
}

// ServiceShutdown is called when Wails v3 shuts down the service.
func (a *App) ServiceShutdown() error {
	a.shutdown()
	return nil
}

// Shutdown is kept as a convenience entrypoint for tests/legacy callers.
func (a *App) Shutdown(_ context.Context) {
	a.shutdown()
}

func (a *App) shutdown() {
	if a.pomoAudio != nil {
		a.pomoAudio.Stop()
	}
	if a.pomoTimer != nil {
		a.pomoTimer.Stop()
	}
	a.StopTopicAudioOverview()
	a.aiMutex.Lock()
	if a.indexQueue != nil {
		a.indexQueue.Stop()
		a.indexQueue = nil
	}
	a.aiMutex.Unlock()
	utils.CloseMultiFileLogger()
}

// GetCtx returns the application context.
func (a *App) GetCtx() context.Context {
	return a.ctx
}

// GetNotebookUploadDir returns the uploaded notebook files directory path.
func (a *App) GetNotebookUploadDir() string {
	return a.notebookUploadDir
}

// GetNotesDir returns the study notes and assets directory path.
func (a *App) GetNotesDir() string {
	if a.notesDir != "" {
		return a.notesDir
	}
	a.aiMutex.Lock()
	svc := a.studyService
	a.aiMutex.Unlock()
	if svc != nil {
		return svc.NotesBaseDir()
	}
	return study.NotesBaseDir()
}

// LogFrontendEvent accepts a structured log event from the frontend and writes it to the queue logger.
func (a *App) LogFrontendEvent(level string, component string, event string, details string) {
	switch strings.ToLower(level) {
	case "debug":
		utils.QueueLogger.Debug("frontend_event", "component", component, "event", event, "details", details)
	case "warn":
		utils.QueueLogger.Warn("frontend_event", "component", component, "event", event, "details", details)
	case "error":
		utils.QueueLogger.Error("frontend_event", "component", component, "event", event, "details", details)
	default:
		utils.QueueLogger.Info("frontend_event", "component", component, "event", event, "details", details)
	}
}

func (a *App) GetReaderTopicBundle(topicID string, notebookID string) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	bundle, err := repo.GetReaderTopicBundle(topicID, notebookID)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	topicStartPage, topicEndPage, boundsErr := repo.GetTopicPageBounds(topicID)
	if boundsErr != nil {
		topicStartPage, topicEndPage = 0, 0
	}

	lightSections := make([]map[string]interface{}, 0, len(bundle.Sections))
	for _, s := range bundle.Sections {
		lightSections = append(lightSections, map[string]interface{}{
			"id": s.ID, "heading": s.Heading, "page_num": s.PageNum, "order": s.Order,
		})
	}
	return map[string]interface{}{
		"topic_id": bundle.TopicID, "topic_title": bundle.TopicTitle,
		"topic_start_page": topicStartPage, "topic_end_page": topicEndPage,
		"notebook_id": bundle.NotebookID, "notebook_title": bundle.NotebookTitle,
		"notebook_url": bundle.NotebookURL, "file_type": bundle.FileType,
		"page_count": bundle.PageCount, "sections": lightSections,
		"notebook_file_hash": bundle.NotebookFileHash,
	}
}

// GetTopicSectionsContent returns the joined text content of all sections in a topic, along with the notebook title.
func (a *App) GetTopicSectionsContent(topicID string, notebookID string) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	bundle, err := repo.GetReaderTopicBundle(topicID, notebookID)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}

	var sectionsContent []string
	for _, s := range bundle.Sections {
		if s.Content != "" {
			sectionsContent = append(sectionsContent, s.Content)
		}
	}

	fullText := strings.Join(sectionsContent, "\n\n")
	return map[string]interface{}{
		"content":          fullText,
		"sections_content": fullText,
		"notebook_title":   bundle.NotebookTitle,
		"topic_title":      bundle.TopicTitle,
	}
}

// GetTopicCompressionStats returns token metrics and compression status for a topic,
// optionally bounded to a specific page range (e.g. for reading sessions).
func (a *App) GetTopicCompressionStats(topicID string, startPage, endPage int) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return map[string]interface{}{"error": "topic ID is required"}
	}

	var chunks []models.Chunk
	var err error
	if startPage > 0 && endPage >= startPage {
		chunks, err = repo.GetChunksForTopicPageRange(topicID, startPage, endPage)
	} else {
		chunks, err = repo.GetChunksForTopic(topicID)
	}
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}

	totalRawTokens := 0
	totalCompressedTokens := 0
	compressedCount := 0
	activeRawTokens := 0
	activeCompressedTokens := 0

	for _, c := range chunks {
		rawTokens, err := embeddings.CountTokens(c.Text)
		if err != nil || rawTokens <= 0 {
			rawTokens = len(strings.Fields(c.Text))
		}
		totalRawTokens += rawTokens

		if strings.TrimSpace(c.CompressedText) != "" {
			compressedCount++
			compTokens, err := embeddings.CountTokens(c.CompressedText)
			if err != nil || compTokens <= 0 {
				if c.CompressedTokenCount > 0 {
					compTokens = c.CompressedTokenCount
				} else {
					compTokens = len(strings.Fields(c.CompressedText))
				}
			}
			if compTokens > rawTokens {
				compTokens = rawTokens
			}
			totalCompressedTokens += compTokens
			activeRawTokens += rawTokens
			activeCompressedTokens += compTokens
		} else {
			totalCompressedTokens += rawTokens
		}
	}

	isCompressed := compressedCount > 0 && len(chunks) > 0
	savedTokens := totalRawTokens - totalCompressedTokens
	savedPct := 0.0
	if totalRawTokens > 0 && savedTokens > 0 {
		savedPct = (float64(savedTokens) / float64(totalRawTokens)) * 100.0
	}

	activeSavedTokens := activeRawTokens - activeCompressedTokens
	activeSavedPct := 0.0
	if activeRawTokens > 0 && activeSavedTokens > 0 {
		activeSavedPct = (float64(activeSavedTokens) / float64(activeRawTokens)) * 100.0
	}

	isCompressing := false
	if a.studyService != nil {
		isCompressing = a.studyService.IsTopicCompressing(topicID)
	}

	return map[string]interface{}{
		"topic_id":                 topicID,
		"chunk_count":              len(chunks),
		"compressed_chunk_count":   compressedCount,
		"is_compressed":            isCompressed,
		"is_compressing":           isCompressing,
		"raw_tokens":               totalRawTokens,
		"compressed_tokens":        totalCompressedTokens,
		"tokens_saved":             savedTokens,
		"saved_percentage":         savedPct,
		"active_raw_tokens":        activeRawTokens,
		"active_compressed_tokens": activeCompressedTokens,
		"active_tokens_saved":      activeSavedTokens,
		"active_saved_percentage":  activeSavedPct,
	}
}

func (a *App) GetAvailableTopics() []map[string]string {
	repo := a.getRepo()
	if repo == nil {
		return []map[string]string{}
	}
	topics, err := repo.GetAllTopics()
	if err != nil {
		return []map[string]string{}
	}
	return topics
}

// checkNotebookIndexingStatus checks if a notebook is currently indexing and returns a progress status map if it is not ready.
func (a *App) checkNotebookIndexingStatus(notebookID, topicID string) (map[string]interface{}, bool) {
	repo := a.getRepo()
	if repo == nil {
		return nil, false
	}

	// Resolve notebook ID if not provided but topic ID is present
	if notebookID == "" && topicID != "" {
		if resolvedID, err := repo.GetNotebookIDByTopic(topicID); err == nil && resolvedID != "" {
			notebookID = resolvedID
		}
	}

	if notebookID == "" {
		return nil, false
	}

	indexed, total, status, err := repo.GetNotebookIndexingProgress(notebookID)
	if err != nil {
		return map[string]interface{}{"error": "failed to check notebook indexing progress: " + err.Error()}, true
	}

	if status != "READY" {
		progress := 0
		if total > 0 {
			progress = (indexed * 100) / total
		}
		return map[string]interface{}{
			"status":   "indexing",
			"progress": progress,
			"error":    "AI features are disabled while this notebook is indexing.",
		}, true
	}

	return nil, false
}

func (a *App) AskSocratic(notebookID string, topicID string, question string, conversationHistory []map[string]string) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	if payload, isIndexing := a.checkNotebookIndexingStatus(notebookID, topicID); isIndexing {
		return payload
	}
	a.aiMutex.Lock()
	if !a.aiReady {
		reason := a.aiInitError
		a.aiMutex.Unlock()
		if reason == "" {
			reason = errLocalAIRuntimeNotReady
		}
		return map[string]interface{}{"error": "Socratic Tutor unavailable: " + reason}
	}
	if a.studyService == nil {
		a.aiMutex.Unlock()
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	svc := a.studyService
	a.aiMutex.Unlock()
	res, err := svc.AskSocratic(notebookID, topicID, question, conversationHistory)
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return res
}

func (a *App) AskReaderAI(topicID, notebookID, question, scope string, currentPage, chapterStartPage, chapterEndPage int) map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	if payload, isIndexing := a.checkNotebookIndexingStatus(notebookID, topicID); isIndexing {
		return payload
	}
	a.aiMutex.Lock()
	if !a.aiReady {
		reason := a.aiInitError
		a.aiMutex.Unlock()
		if reason == "" {
			reason = errLocalAIRuntimeNotReady
		}
		return map[string]interface{}{"error": "Reader AI unavailable: " + reason}
	}
	if a.studyService == nil {
		a.aiMutex.Unlock()
		return map[string]interface{}{"error": errStudyServiceNotInitialized}
	}
	svc := a.studyService
	a.aiMutex.Unlock()
	return svc.AnswerReaderQuestion(study.ReaderAIRequest{
		TopicID:          topicID,
		NotebookID:       notebookID,
		Question:         question,
		Scope:            study.ReaderRetrievalScope(strings.ToLower(strings.TrimSpace(scope))),
		CurrentPage:      currentPage,
		ChapterStartPage: chapterStartPage,
		ChapterEndPage:   chapterEndPage,
	})
}

// Global state variables for RAG initialization lock
var ragSetupMutex sync.Mutex
var isRagSettingUp bool

func (a *App) InitializeRAG() map[string]interface{} {
	repo := a.getRepo()
	if repo == nil {
		return map[string]interface{}{"error": errDatabaseNotInitialized}
	}
	ragSetupMutex.Lock()
	if isRagSettingUp {
		ragSetupMutex.Unlock()
		return map[string]interface{}{"error": "RAG initialization is already in progress"}
	}
	isRagSettingUp = true
	ragSetupMutex.Unlock()

	go a.performAsyncRAGSetup()
	return map[string]interface{}{"status": "RAG initialization started"}
}

func (a *App) performAsyncRAGSetup() {
	defer func() {
		if r := recover(); r != nil {
			errStr := fmt.Sprintf("panic during RAG setup: %v", r)
			utils.Errorf("%s", errStr)
			a.setAIInitError(errStr)
			emitRagSetupFailed(a, errStr)
		}
		ragSetupMutex.Lock()
		isRagSettingUp = false
		ragSetupMutex.Unlock()
	}()

	am, err := runtime.NewAssetManager(a.ctx)
	if err != nil {
		emitRagSetupFailed(a, fmt.Sprintf("failed to create asset manager: %v", err))
		return
	}

	if err := a.acquireAndStageAssets(am); err != nil {
		emitRagSetupFailed(a, err.Error())
		return
	}

	dbPath, err := runtime.ResolveDBPath()
	if err != nil {
		emitRagSetupFailed(a, fmt.Sprintf("failed to resolve database path: %v", err))
		return
	}

	newRepo, err := db.Init(dbPath, am.Vec0DllPath())
	if err != nil {
		emitRagSetupFailed(a, fmt.Sprintf("failed to initialize vector DB: %v", err))
		return
	}
	if !newRepo.IsVecExtensionLoaded() {
		_ = newRepo.Close()
		emitRagSetupFailed(a, "sqlite-vec extension is missing or failed to load (requires CGO and vec0 binary)")
		return
	}

	emb, err := a.initEmbedder(am)
	if err != nil {
		_ = newRepo.Close()
		emitRagSetupFailed(a, err.Error())
		return
	}

	if err := a.applyVectorDBAndEmbedder(newRepo, emb); err != nil {
		_ = emb.Close()
		_ = newRepo.Close()
		errMsg := fmt.Sprintf("failed to apply vector DB: %v", err)
		a.setAIInitError(errMsg)
		emitRagSetupFailed(a, errMsg)
		return
	}

	if err := a.reloadRetrievalEngine(); err != nil {
		errMsg := fmt.Sprintf("failed to reload retrieval engine: %v", err)
		a.setAIInitError(errMsg)
		emitRagSetupFailed(a, errMsg)
		return
	}

	if err := a.buildVectorIndex(emb); err != nil {
		utils.Errorf("vector indexing failed after RAG enable: %v", err)
		errMsg := fmt.Sprintf("vector indexing failed: %v", err)
		a.setAIInitError(errMsg)
		emitRagSetupFailed(a, errMsg)
		return
	}

	if err := a.enableRAGUserSettings(); err != nil {
		errMsg := err.Error()
		a.setAIInitError(errMsg)
		emitRagSetupFailed(a, errMsg)
		return
	}

	a.finalizeRAGSetup()
}

// warmAIBackground checks if RAG is enabled and silently warms up assets, ONNX embedder, and vector DB.
func (a *App) warmAIBackground() {
	ragSetupMutex.Lock()
	if isRagSettingUp {
		ragSetupMutex.Unlock()
		return
	}
	isRagSettingUp = true
	ragSetupMutex.Unlock()

	defer func() {
		ragSetupMutex.Lock()
		isRagSettingUp = false
		ragSetupMutex.Unlock()
	}()

	repo := a.getRepo()
	if repo == nil {
		return
	}

	ragEnabled, err := repo.GetRAGEnabled()
	if err != nil || !ragEnabled {
		return
	}

	am, err := runtime.NewAssetManager(a.ctx)
	if err != nil {
		a.setAIInitError(fmt.Sprintf("Asset manager init failed: %v", err))
		return
	}

	if err := am.EnsureAssetsReady(); err != nil {
		a.setAIInitError(fmt.Sprintf("RAG assets not ready: %v", err))
		return
	}

	if _, err := am.StageDLLs(); err != nil {
		a.setAIInitError(fmt.Sprintf("failed to stage DLLs: %v", err))
		return
	}

	dbPath, err := runtime.ResolveDBPath()
	if err != nil {
		a.setAIInitError(fmt.Sprintf("failed to resolve database path: %v", err))
		return
	}

	newRepo, err := db.Init(dbPath, am.Vec0DllPath())
	if err != nil {
		a.setAIInitError(fmt.Sprintf("failed to initialize vector DB: %v", err))
		return
	}
	if !newRepo.IsVecExtensionLoaded() {
		_ = newRepo.Close()
		a.setAIInitError("sqlite-vec extension is missing or failed to load")
		return
	}

	emb, err := a.initEmbedder(am)
	if err != nil {
		_ = newRepo.Close()
		a.setAIInitError(err.Error())
		return
	}

	if err := a.applyVectorDBAndEmbedder(newRepo, emb); err != nil {
		_ = emb.Close()
		_ = newRepo.Close()
		a.setAIInitError(fmt.Sprintf("failed to apply vector DB: %v", err))
		return
	}

	if err := a.reloadRetrievalEngine(); err != nil {
		a.setAIInitError(fmt.Sprintf("failed to reload retrieval engine: %v", err))
		return
	}

	a.aiMutex.Lock()
	a.aiReady = true
	a.aiInitError = ""
	if a.indexQueue != nil {
		a.indexQueue.Stop()
	}
	a.indexQueue = retrieval.NewVectorIndexQueue(a.getRepo(), a.embedder, func(event string, payload any) {
		a.emitEvent(event, payload)
	})
	a.indexQueue.Start()
	a.aiMutex.Unlock()

	utils.Infof("[AI_WARMUP] Background RAG and ONNX embedder initialization complete.")
}

func (a *App) setAIInitError(errMsg string) {
	a.aiMutex.Lock()
	a.aiReady = false
	a.aiInitError = errMsg
	a.aiMutex.Unlock()
}

func (a *App) enableRAGUserSettings() error {
	repo := a.getRepo()
	if repo == nil {
		return errors.New(errDatabaseNotInitialized)
	}
	settings, err := repo.GetUserSettings()
	if err != nil {
		return fmt.Errorf("failed to read user settings: %v", err)
	}
	settings.RAGEnabled = true
	if err := repo.UpdateUserSettings(*settings); err != nil {
		return fmt.Errorf("failed to update user settings: %v", err)
	}
	return nil
}


// -----------------------------------------------------------------------------
// RAG Setup Sub-Routines (Helpers for InitializeRAG)
// -----------------------------------------------------------------------------

func (a *App) acquireAndStageAssets(am *runtime.AssetManager) error {
	err := am.AcquireAssets(func(status string, percent int, msg, detail string) {
		a.emitEvent(eventRAGSetupProgress, map[string]interface{}{
			"status":  status,
			"percent": percent,
			"message": msg,
			"detail":  detail,
		})
	})
	if err != nil {
		return fmt.Errorf("acquisition failed: %v", err)
	}

	if _, err := am.StageDLLs(); err != nil {
		return fmt.Errorf("failed to stage DLLs: %v", err)
	}
	return nil
}


func (a *App) initEmbedder(am *runtime.AssetManager) (*embeddings.OnnxEmbedder, error) {
	emb, err := embeddings.NewOnnxEmbedder(am.ModelPath(), am.TokenizerPath(), am.OnnxRuntimePath())
	if err != nil {
		return nil, fmt.Errorf("failed to load ONNX embedder: %v", err)
	}

	if err := embeddings.InitPromptTokenizer(am.TokenizerPath()); err != nil {
		_ = emb.Close()
		return nil, fmt.Errorf("could not initialize prompt tokenizer: %v", err)
	}

	return emb, nil
}

func (a *App) applyVectorDBAndEmbedder(newRepo *db.Repository, emb *embeddings.OnnxEmbedder) error {
	repo := a.getRepo()
	a.repoMutex.Lock()
	oldDB := repo.SwapDB(newRepo)
	if oldDB != nil {
		_ = oldDB.Close()
	}
	a.scheduler = scheduler.New(repo, scheduler.Dependencies{})
	a.repoMutex.Unlock()

	if err := repo.InitWithVectorDimension(emb.GetDimension()); err != nil {
		return fmt.Errorf("could not initialize vector table: %w", err)
	}

	a.aiMutex.Lock()
	a.embedder = emb
	a.aiReady = false
	a.aiInitError = ""
	a.aiMutex.Unlock()
	return nil
}

func (a *App) buildVectorIndex(emb *embeddings.OnnxEmbedder) error {
	a.emitEvent(eventRAGSetupProgress, map[string]interface{}{
		"status":  "indexing",
		"percent": 98,
		"message": "Indexing topics for AI retrieval...",
		"detail":  "Building vector index",
	})

	indexer := retrieval.NewVectorIndexer(a.getRepo(), emb, retrieval.IndexerConfig{RecomputeOnHashMismatch: true}, func(event string, payload any) {
		a.emitEvent(event, payload)
	})
	if err := indexer.IndexAllTopics(); err != nil {
		return err
	}
	return nil
}

func (a *App) finalizeRAGSetup() {
	a.aiMutex.Lock()
	a.aiReady = true
	a.aiInitError = ""
	if a.indexQueue != nil {
		a.indexQueue.Stop()
	}
	a.indexQueue = retrieval.NewVectorIndexQueue(a.getRepo(), a.embedder, func(event string, payload any) {
		a.emitEvent(event, payload)
	})
	a.indexQueue.Start()
	a.aiMutex.Unlock()

	a.emitEvent(eventRAGSetupProgress, map[string]interface{}{
		"status":  "ready",
		"percent": 100,
		"message": "Local AI retrieval is fully ready!",
		"detail":  "RAG engine active",
	})
}

// -----------------------------------------------------------------------------
// Existing Retrieval & Error Methods
// -----------------------------------------------------------------------------

func (a *App) reloadRetrievalEngine() error {
	a.aiMutex.Lock()
	emb := a.embedder
	a.aiMutex.Unlock()

	repo := a.getRepo()
	if repo == nil {
		return fmt.Errorf("reloadRetrievalEngine: repository not initialized")
	}

	engine := retrieval.NewEngine(repo, emb)
	topicIDs, err := repo.GetAllTopicIDs()
	if err != nil {
		return fmt.Errorf("reloadRetrievalEngine: GetAllTopicIDs: %w", err)
	}
	chunksByTopic, err := repo.GetChunksForTopics(topicIDs)
	if err != nil {
		return fmt.Errorf("reloadRetrievalEngine: GetChunksForTopics: %w", err)
	}
	for _, tid := range topicIDs {
		for _, c := range chunksByTopic[tid] {
			engine.AddChunk(c)
		}
	}

	notesDir, _ := runtime.ResolveNotesDir()
	// Recreate study service to bind the new engine; update both under lock.
	newSvc := study.NewStudyService(study.Config{
		Repo:             repo,
		FastLLMProvider:  a.fastLLMProvider,
		HeavyLLMProvider: a.heavyLLMProvider,
		RetrievalEngine:  engine,
		NotesDir:         notesDir,
	})
	a.aiMutex.Lock()
	a.retrievalEngine = engine
	a.studyService = newSvc
	a.aiMutex.Unlock()
	return nil
}

func emitRagSetupFailed(a *App, reason string) {
	utils.Errorf("RAG setup failed: %s", reason)
	a.emitEvent(eventRAGSetupProgress, map[string]interface{}{
		"status":      "failed",
		"percent":     100,
		"message":     "RAG initialization failed",
		"detail":      reason,
		"errorReason": reason,
	})
}

// StartTopicAudioOverview initiates streaming audio overview generation for a topic.
func (a *App) StartTopicAudioOverview(topicID string, notebookID string, startPage int, endPage int, voice string) map[string]interface{} {
	a.waitForReady()
	a.aiMutex.Lock()
	studySvc := a.studyService
	a.aiMutex.Unlock()

	if studySvc == nil {
		return map[string]interface{}{"error": "study service not initialized"}
	}

	generationID := uuid.NewString()

	a.audioOverviewMu.Lock()
	if a.audioOverviewCancel != nil {
		a.audioOverviewCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.audioOverviewCancel = cancel
	a.audioOverviewGenID = generationID
	a.audioOverviewMu.Unlock()

	go func() {
		defer func() {
			a.audioOverviewMu.Lock()
			// ponytail: only clear if this goroutine is still the active session
			if a.audioOverviewGenID == generationID {
				a.audioOverviewCancel = nil
				a.audioOverviewGenID = ""
			}
			a.audioOverviewMu.Unlock()
		}()

		a.emitEvent("audio:overview:start", map[string]interface{}{
			"topic_id":      topicID,
			"generation_id": generationID,
		})

		err := studySvc.GenerateAudioOverview(ctx, topicID, notebookID, startPage, endPage, voice, func(chunk study.AudioChunk) error {
			chunk.GenerationID = generationID
			a.emitEvent("audio:overview:chunk", chunk)
			return nil
		})

		if err != nil {
			if ctx.Err() == context.Canceled {
				return
			}
			a.emitEvent("audio:overview:error", map[string]interface{}{
				"error":         err.Error(),
				"topic_id":      topicID,
				"generation_id": generationID,
			})
			return
		}

		a.emitEvent("audio:overview:complete", map[string]interface{}{
			"topic_id":      topicID,
			"generation_id": generationID,
		})
	}()

	return map[string]interface{}{"status": "started", "topic_id": topicID, "generation_id": generationID}
}

// StopTopicAudioOverview stops any active audio overview streaming session.
func (a *App) StopTopicAudioOverview() map[string]interface{} {
	a.audioOverviewMu.Lock()
	defer a.audioOverviewMu.Unlock()
	if a.audioOverviewCancel != nil {
		a.audioOverviewCancel()
		a.audioOverviewCancel = nil
		a.audioOverviewGenID = ""
	}
	return map[string]interface{}{"status": "stopped"}
}

const maxClientErrorStackLen = 4096

// LogClientError logs frontend runtime/UI errors to the backend application log
// and reports an anonymous error event if telemetry is available.
func (a *App) LogClientError(source, message, stack string) {
	if len(stack) > maxClientErrorStackLen {
		stack = stack[:maxClientErrorStackLen] + "...(truncated)"
	}
	utils.Errorf("[CLIENT_ERROR] source=%s message=%s stack=%s", source, message, stack)
	a.RecordClientDiagnostic("error", "ERROR", source, message, stack)
	telemetry.SendErrorEvent(a.getRepoDirect(), getAppVersion(), source)
}
