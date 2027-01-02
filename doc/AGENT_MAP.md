# Agent Map: Component Responsibilities

## Overview

Strict module boundaries for Persistent Queue Architecture. Each module has exactly one responsibility. Queue router intentionally thin — task routing only, no orchestration engine.

Canonical checkpoint flow:
Dashboard -> Reader -> Quiz -> Dashboard

The Reader requests completion through the backend. The backend prepares the quiz payload and persists the follow-up task. The UI can then open that task or return to the Dashboard.

- **Reading Layer**: Reading, Quiz, Reread (immediate comprehension validation).
- **Retention Layer**: Flashcards, Examiner, FSRS (long-term retention scheduling).

See [APP_FLOW.md](APP_FLOW.md#1-queue-loop-primary-flow) for queue rules and [PROJECT_STRUCTURE.md](PROJECT_STRUCTURE.md) for code locations.

---

## Queue and study services

`internal/study/service.go` coordinates queue access. `queue_transition.go` handles explicit task transitions and follow-up insertion. Task identity and payload determine session context.

### Reader and quiz

`frontend/src/pages/Reader.vue` renders the assigned material and calls the backend to complete reading. `internal/study/quiz_sync.go` generates scoped quizzes and evaluates submissions. The UI presents the resulting task and submits answers. See [APP_FLOW](APP_FLOW.md) for the reading, quiz and remediation paths.

### Flashcards and FSRS

`internal/study/flashcard.go` generates cards. `review_session.go` handles session ratings and persistence. See [APP_FLOW.md](APP_FLOW.md#5-flashcards--fsrs) for first-review timing and [local generation retry](APP_FLOW.md#4b-flashcard-generation-retry).

### Examiner and Socratic tutoring

`internal/study/examiner.go` handles written assessment. `milestone.go` compiles eligible prior quiz questions for milestone exams. `socratic.go` supports tutoring; the external rescue flow provides a prompt and records completion before a fresh quiz.

### Ingestion and retrieval

`internal/notebook/` handles document and video ingestion, chapter detection and chunk creation. `internal/retrieval/` handles context retrieval. `internal/llm/` provides model access and credentials handling.

### Dashboard and persistence

`frontend/src/pages/Dashboard.vue` displays queue and progress data. `internal/db/` owns SQLite persistence and transactions. [SCHEMA](SCHEMA.md) owns tables and settings, [DATA_API](DATA_API.md) describes contracts, and [APP_FLOW](APP_FLOW.md) owns progression and milestone triggers.

## Code Organization

```
cmd/
  studyloop-mcp/     # Standalone stdio MCP server (2 non-test files, 3 total)
    main.go          # MCP server bootstrap and DB/RAG initialization
    tools.go         # Registered Studyloop MCP tool handlers

internal/
  app/               # Wails API bridge & app lifecycle (18 non-test files, 34 total)
    app.go           # Central application receiver and bridge initialization
    app_anki.go      # Anki deck picker and import endpoints
    app_auth.go      # Clerk authentication callback and session endpoints
    app_constants.go # Shared bridge constants and error strings
    app_extension.go # Extension DTOs and lifecycle endpoints
    app_notifications.go # Wails v3 native notification service attachment
    app_observability.go # Async diagnostic slog hook, client error logging, and telemetry
    app_pomodoro.go  # Pomodoro timer and audio Wails bridge methods
    app_prompt_studio.go # Prompt Studio template/variant management endpoints
    app_settings.go  # Profile and global settings endpoints
    app_study.go     # Study task execution and queue endpoints
    app_study_cards.go # Flashcard endpoints
    app_study_diagnostic.go # Quiz failure LLM root-cause diagnostic endpoint
    app_study_reading.go # Reading endpoints
    app_update.go    # Embedded version/release notes and update checker
    app_update_other.go # Non-Windows installer launch fallback
    app_update_windows.go # Windows detached silent installer launcher
    notebook_endpoints.go # Ingestion and notebook management
  study/             # Study session logic (20 non-test files, 40 total)
    service.go       # Core study service
    audio_overview.go # Text cleanup and Edge TTS audio overview streaming
    compression_service.go # Background prompt compression payloads and results
    diagnostic.go    # LLM root-cause analysis for failed quiz questions
    milestone.go     # Milestone exam payload compilation and correctness scoring
    parsers.go       # Shared LLM JSON repair and response parsers
    prompt_budget.go # Page-bounded chunk context builder and token budgeting
    prompt_service.go # Prompt categories, defaults, and multi-language instructions
    reflection.go    # Feynman own-words reflection evaluation
    rewards.go       # Base XP/coin and mystery chest reward calculation
    simplifier.go    # Comprehension-level text simplification prompts and generation
    study_notes_service.go # Structured study notes generation & disk persistence
    flashcard.go     # Flashcard review session
    examiner.go      # Written assessment session
    quiz_sync.go     # Synchronous quiz generation + scoring
    reader_ai.go     # Reader AI interactions
    socratic.go       # Socratic tutor session
    review_session.go # Review session management
    sync.go           # Classroom sync and analytics transport
    queue_transition.go # Unified task transition switchboard
  scheduler/         # Scheduling algorithms
    fsrs.go          # FSRS spaced repetition algorithm
    service.go       # Scheduler service wrapper
  notebook/          # Upload + ingestion
    upload.go        # PDF upload handling
    ingestion.go     # PDF processing pipeline
    pdfcpu.go        # PDF bookmark metadata helper
    syllabus.go      # Chapter boundary detection
  embeddings/        # Local embedding inference
    onnx.go          # ONNX Runtime embedding model
    text.go          # Text preprocessing
  retrieval/         # RAG retrieval pipeline
    engine.go        # Search + retrieval engine
    indexer.go       # Index management
    queue.go         # Queue-based retrieval
  llm/               # LLM provider adapter
    provider.go      # OpenAI-compatible client
    keyring.go       # OS keyring for API keys
  runtime/           # Application bootstrap
    boot.go          # Startup initialization
    asset_manager.go # Asset validation
  pomodoro/          # Focus timer & audio services (7 non-test files, 9 total)
    domain/          # audio.go, profile.go, session.go, settings.go
    infra/events/    # emitter.go (Wails event emitter abstraction)
    services/audio/  # service.go (MP3 playback service)
    services/timer/  # service.go (countdown timer service)
  telemetry/         # Opt-in anonymous heartbeat telemetry (1 non-test file, 2 total)
    heartbeat.go     # Non-blocking startup and error heartbeat sender
  filepicker/        # Native OS file/folder dialog helper (1 non-test file, 2 total)
    filepicker.go    # Wails v3 single-selection dialog wrapper
  models/            # Domain types
    models.go        # Domain types
  utils/             # Shared utilities
    hash.go          # CleanTopicTitle, MD5Hex, FileSHA256
  db/                # Data persistence (26 non-test files, 41 total)
    store.go         # Database initialization
    schema.go        # Table definitions & indexes
    migrations.go    # Idempotent forward schema migrations and backfills
    analytics_repo.go # Anonymous analytics event persistence
    assessment_repo.go # Written assessment question repository
    backup.go        # Compressed timestamped SQLite backups
    diagnostics_repo.go # Runtime diagnostics event persistence
    extension_cgo.go # CGO sqlite-vec extension loader
    extension_nocgo.go # Non-CGO stub for Windows builds
    flashcard_repo.go # Flashcard operations
    gamification_repo.go # XP, levels, ranks, and rewards persistence
    notebook_certificate.go # Aggregated study stats for completed notebook certificates
    notebooks_repo.go # Notebook management
    prompt_repo.go   # Custom prompt variants persistence
    reader_repo.go   # Reader state queries
    review_session_repo.go # Due review card and task queries
    settings_repo.go # Profile and user settings queries
    study_queue_milestones.go # Milestone/remedial quiz payload queries
    study_queue_queries.go # Queue lookup and deterministic ordering queries
    study_queue_reading_logs.go # Reading task history and session rollback queries
    study_queue_repo.go # Queue CRUD operations
    testhelper.go    # Test-only demo data seeding helper
    topics_repo.go   # Topic/chunk queries
    tx.go            # Transaction helpers
    types.go         # Shared DB types
    vector_repo.go   # Embedding vector storage

frontend/src/
  features/<name>/   # Convention for ALL new UI (currently: observability/, quiz/)
  pages/             # Legacy flat route views (15 .vue + 9 .spec.js; see Frontend Feature Map)
  components/        # Legacy flat shared + feature components (70 .vue incl. icons/ + 12 .spec.js)
  composables/       # Shared reactive state & hooks (14 .js + 6 .spec.js)
  services/          # API, auth, markdown, and importer clients (6 .js + 3 .spec.js)
  config/            # App branding and pet config (branding.js, pets.js)
  router/            # Vue Router setup (index.js)
  utils/             # Shared UI/date/audio/theme helpers (6 .js)
  assets/            # Shared CSS, fonts, icons index, images
```

---

## Frontend Feature Map

Existing frontend files remain in `pages/`, `components/`, `composables/`, and `services/`. **Convention for new UI:** place any new feature-specific pages, components, composables, and `.spec.js` files under `frontend/src/features/<name>/` instead of growing the flat `components/` folder (leave existing files where they are unless actively refactoring).

| Feature | Pages (`pages/`) | Components (`components/`) | Composables & Services (`composables/`, `services/`) | Features (`features/`) |
| --- | --- | --- | --- | --- |
| **Dashboard, Queue & Focus** | `Dashboard.vue` | `DashboardBanners.vue`, `FocusHeroCard.vue`, `ReviewHeroCard.vue`, `TaskCard.vue`, `TelemetryWidget.vue`, `StudyPaceModal.vue`, `PreviousSessionRecapModal.vue`, `StreakCalendar.vue`, `StreakFreezeModal.vue`, `ForecastChart.vue`, `PomodoroWidget.vue` | `calendarService.js`, `pomodoroApi.js` | — |
| **Reader & Simplification** | `Reader.vue`, `Simplify.vue` | `MarkdownReader.vue`, `PdfViewer.vue`, `PdfPage.vue`, `YouTubeReader.vue`, `ReaderChat.vue`, `CompressionBadge.vue` | `useReaderBase.js`, `useReaderFocus.js`, `markdown.js` | — |
| **Notes** | `Notes.vue` | `MilestoneNoteReviewModal.vue` | `useStudyNotes.js` | — |
| **Flashcards** | `Flashcards.vue` | `FlashcardDeckManagerModal.vue`, `AnkiImportModal.vue` | — | — |
| **Quiz & Assessment** | `Quiz.vue`, `WrittenAssessment.vue` | `MilestoneCelebrationModal.vue` | — | `quiz/QuizRemediationPanel.vue` |
| **Socratic / Chat** | `Socratic.vue`, `SocraticRescue.vue` | — | `useChat.js` | — |
| **Notebooks & Ingestion** | `Notebook.vue` | `NotebookCard.vue`, `NotebookUpload.vue`, `NotebookSyllabusModal.vue`, `NotebookTopicSelector.vue`, `NotebookCertificateModal.vue`, `AudioOverviewBar.vue`, `YoutubeImportModal.vue` | `useRAG.js`, `importerRegistry.js` | — |
| **Rewards & Gamification** | `Rewards.vue` | `RewardsOverviewView.vue`, `RewardsShopModal.vue`, `RewardToast.vue`, `AchievementsView.vue`, `RankRoadmapView.vue`, `MysteryChestModal.vue`, `PetSanctuaryView.vue`, `PetAvatar.vue`, `FloatingPet.vue`, `icons/GamificationIcon.vue` | `usePet.js` | — |
| **Settings & Prompt Studio** | `Settings.vue` | `SettingsAccount.vue`, `SettingsAIProvider.vue`, `SettingsDeveloperPanel.vue`, `SettingsExtensions.vue`, `SettingsProfileModal.vue`, `SettingsProfilesPanel.vue`, `SettingsPromptStudio.vue`, `SettingsQuizRescue.vue`, `SettingsRagModal.vue`, `SettingsRagRetrieval.vue`, `SettingsStudyBudget.vue`, `SettingsTextbooksPanel.vue`, `SettingsTheme.vue`, `SettingsToggle.vue`, `SettingsUpdate.vue`, `TimeRangeInput.vue` | `useSettings.js`, `useLLM.js` | — |
| **Observability** | — | — | — | `observability/ObservabilityPanel.vue`, `observability/useDevMode.js` |
| **Auth, Onboarding & Profiles** | `Onboarding.vue`, `ProfileSelect.vue` | `OnboardingCard.vue`, `ProfileSwitcher.vue`, `ProfileCommandPalette.vue`, `PrivacyNoticeModal.vue` | `useAuth.js`, `useProfiles.js`, `clerkAuth.js` | — |
| **Extensions** | `Extensions.vue` | `ExtensionSetupModal.vue`, `ExtensionSetupToast.vue` | `useExtensions.js` | — |
| **Shared UI / Shell** | — | `Sidebar.vue`, `StudyPageLayout.vue`, `BaseButton.vue`, `BaseIcon.vue`, `AppToast.vue`, `ConfirmModal.vue`, `ErrorMessage.vue`, `StatusBanner.vue`, `RateLimitBanner.vue`, `ReleaseNotesModal.vue` | `useDialog.js`, `useShortcuts.js`, `useToast.js`, `appApi.js` | — |

*(Co-located `*.spec.js` unit tests sit alongside their respective `.vue` / `.js` files.)*

---

## Testing Boundaries

Each module tested independently:

- **Reader:** Mock task context, test rendering
- **Quiz:** Mock quiz set, test scoring
- **Flashcards:** Mock cards, test rating flow
- **Queue Router:** Mock database, test routing
- **FSRS:** Pure algorithm, test scheduling math

## Contract ownership

[SCHEMA](SCHEMA.md) owns persisted tables and settings, [DATA_API](DATA_API.md) owns API contracts, and [APP_FLOW](APP_FLOW.md) owns progression and milestone triggers. The Socratic tutor and external rescue are distinct paths.
