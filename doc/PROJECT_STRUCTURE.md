# Project Structure

Directory organization and package ownership. For architecture, see `ARCHITECTURE.md`.

---

## Backend (Go + Wails)

### Top-Level Files

| File | Responsibility |
|------|----------------|
| `main.go` | Wails v3 bootstrap (`application.New`, `application.Service`, native `WindowsOptions.AdditionalBrowserArgs`) |
| `Taskfile.yml`, `build/config.yml` | Wails v3 Taskfile build, dev mode, and server mode configuration |
| `cmd/studyloop-mcp/` | Standalone stdio MCP server (`main.go`, `tools.go`; 2 non-test files, 3 total) exposing Studyloop DB/RAG tools |

Wails application methods live in `internal/app/` (registered as an `application.Service` with `ServiceStartup`/`ServiceShutdown` hooks, generating typed JS bindings into `frontend/bindings/`).

### Internal Packages

```
internal/
  app/                # Wails API bridge endpoints and app lifecycle (18 non-test files, 34 total)
    app.go            # Central application receiver and bridge initialization
    app_anki.go       # Native Anki deck (.apkg/.colpkg) picker and import endpoints
    app_auth.go       # Clerk authentication callback and session endpoints
    app_constants.go  # Shared bridge constants and error strings
    app_extension.go  # Extension DTOs and lifecycle endpoints
    app_notifications.go # Wails v3 native notification service attachment
    app_observability.go # Async diagnostic slog hook, client error logging, and telemetry endpoints
    app_pomodoro.go   # Pomodoro timer and audio Wails bridge methods
    app_prompt_studio.go # Prompt Studio template/variant management endpoints
    app_settings.go   # Profile and global settings endpoints
    app_study.go      # Study task execution and queue endpoints
    app_study_cards.go # Flashcard endpoints
    app_study_diagnostic.go # Quiz failure LLM root-cause diagnostic endpoint
    app_study_reading.go # Reading endpoints
    app_update.go     # Embedded VERSION/RELEASE_NOTES and update checker
    app_update_other.go # Non-Windows installer launch fallback
    app_update_windows.go # Windows detached silent installer launcher
    notebook_endpoints.go # Ingestion and notebook management

  db/                 # Data persistence (26 non-test files, 41 total)
    store.go          # Database init + connection
    schema.go         # Table definitions + indexes
    migrations.go     # Idempotent forward schema migrations and backfills
    analytics_repo.go # Anonymous analytics event persistence
    assessment_repo.go # Written assessment question repository
    backup.go         # Compressed timestamped SQLite backups
    diagnostics_repo.go # Runtime diagnostics event persistence
    extension_cgo.go  # CGO sqlite-vec extension loader
    extension_nocgo.go # Non-CGO stub for Windows builds
    flashcard_repo.go # Flashcard operations
    gamification_repo.go # XP, levels, ranks, and rewards persistence
    notebook_certificate.go # Aggregated study stats for completed notebook certificates
    notebooks_repo.go # Notebook management
    prompt_repo.go    # Custom prompt variants persistence
    reader_repo.go    # Reader state queries
    review_session_repo.go # Due review card and task queries
    settings_repo.go  # Profile and user settings queries
    study_queue_milestones.go # Milestone/remedial quiz payload queries
    study_queue_queries.go # Queue lookup and deterministic ordering queries
    study_queue_reading_logs.go # Reading task history and session rollback queries
    study_queue_repo.go # Queue CRUD
    testhelper.go     # Test-only demo data seeding helper
    topics_repo.go    # Topic/chunk queries
    tx.go             # Transaction helpers
    types.go          # Shared DB types
    vector_repo.go    # Embedding vector storage

  study/              # Study session logic (20 non-test files, 40 total)
    service.go        # Core study service + LLM routing
    audio_overview.go # Text cleanup and Edge TTS audio overview streaming
    compression_service.go # Background prompt compression payloads and results
    diagnostic.go     # LLM root-cause analysis for failed quiz questions
    examiner.go       # Written assessment
    flashcard.go      # Flashcard generation
    milestone.go      # Milestone exam payload compilation and correctness scoring
    parsers.go        # Shared LLM JSON repair and response parsers
    prompt_budget.go  # Page-bounded chunk context builder and token budgeting
    prompt_service.go # Prompt categories, defaults, and multi-language instructions
    queue_transition.go # Unified task transition switchboard
    quiz_sync.go      # Sync quiz generation + scoring
    reader_ai.go      # Reader AI interactions
    reflection.go     # Feynman own-words reflection evaluation
    review_session.go # Review session + suspend
    rewards.go        # Base XP/coin and mystery chest reward calculation
    simplifier.go     # Comprehension-level text simplification prompts and generation
    socratic.go       # Socratic tutor (in-app + retrieval)
    study_notes_service.go # Structured study notes generation and disk persistence
    sync.go           # Classroom sync and analytics transport

  notebook/           # Upload + ingestion (7 files)
    upload.go         # PDF upload
    ingestion.go      # Document processing pipeline
    pdfcpu.go         # PDF bookmark metadata helper
    syllabus.go       # Chapter boundary detection
    deep_pdf.go       # Fast PyMuPDF4LLM Markdown extraction
    markdown_chunker.go # Heading & table preserving Markdown chunking
    youtube.go        # YouTube lecture transcript ingestion & video downloader

  scheduler/          # Scheduling algorithms (2 files)
    fsrs.go           # FSRS spaced repetition
    service.go        # Scheduler service wrapper

  embeddings/         # Local embedding inference (3 files)
    onnx.go           # ONNX Runtime embedding model
    text.go           # Text preprocessing
    tokenizer_utils.go # Tokenizer utilities

  retrieval/          # RAG retrieval pipeline (3 files)
    engine.go         # Search + retrieval engine
    indexer.go        # Index management
    queue.go          # Queue-based retrieval

  llm/                # LLM provider adapter (2 files)
    provider.go       # OpenAI-compatible client
    keyring.go        # OS keyring for API keys

  pomodoro/           # Focus timer & audio background services (7 non-test files, 9 total)
    domain/           # audio.go, profile.go, session.go, settings.go
    infra/events/     # emitter.go (Wails event emitter abstraction)
    services/audio/   # service.go (MP3 playback service)
    services/timer/   # service.go (countdown timer service)

  telemetry/          # Opt-in anonymous heartbeat telemetry (1 non-test file, 2 total)
    heartbeat.go      # Non-blocking startup and error heartbeat sender

  runtime/            # Application bootstrap (2 files)
    boot.go           # Startup initialization
    asset_manager.go  # Asset validation + management

  extension/          # Extension engine (uv-powered Python sandbox)
    manager.go        # Extension discovery and lifecycle
    runner.go         # Execution and isolation context
    uv.go             # UV binary locator and env setup
    checker.go        # Readiness smoke tests
    installer.go      # Zip extraction and manifest parsing
    tiers.go          # Access control (free/pro)

  models/             # Domain types (1 file)
    models.go         # Task, Block, Quiz types

  filepicker/         # Native OS file/folder dialog helper (1 non-test file, 2 total)
    filepicker.go     # Wails v3 single-selection dialog wrapper

  utils/              # Shared utilities (2 files)
    hash.go           # Hashing functions
    logging.go        # Structured logging
```

### Package Rules

One responsibility per package. No cross-package orchestration. State in SQLite, not code. Handlers are thin.

---

## Frontend (Vue)

```
frontend/src/
  pages/
    Dashboard.vue        # Pending tasks from queue
    Reader.vue           # PDF reading module
    Simplify.vue         # AI simplified reading view
    Notes.vue            # Structured markdown notes & auto-notes configuration
    Quiz.vue             # Quiz generation + scoring
    Flashcards.vue       # Flashcard review with FSRS
    WrittenAssessment.vue # Written assessment (Examiner)
    Socratic.vue         # Socratic tutor chat (in-app)
    SocraticRescue.vue   # Concept rescue (dual-lane)
    Rewards.vue          # XP progression, loot boxes & Pet Sanctuary
    Extensions.vue       # Extension marketplace & uv runtime status
    Notebook.vue         # Notebook management
    Onboarding.vue       # First-time setup
    ProfileSelect.vue    # Study profile picker
    Settings.vue         # Provider config, themes, profiles

  components/            # Selected key components (70 .vue total incl. icons/; full map in AGENT_MAP.md)
    Sidebar.vue          # Navigation sidebar with progression pill
    BaseButton.vue       # Reusable button
    ErrorMessage.vue     # Error display
    ReaderChat.vue       # Ask AI panel for Reader & inline image pasting
    StudyPageLayout.vue  # Shared study page layout
    YouTubeReader.vue    # Embedded video player & transcript drawer
    MarkdownReader.vue   # Structured Markdown reader for deep PDF ingestion
    NotebookUpload.vue   # PDF / Deep PDF / YouTube upload modal
    FloatingPet.vue      # Interactive floating study pet companion
    PetAvatar.vue        # Animated SVG avatar for pet species & skins
    PetSanctuaryView.vue # Pet companion collection & skin management
    PreviousSessionRecapModal.vue # Pre-reading high-yield previous session recap
    CompressionBadge.vue # LLMLingua-2 background prompt compression stats

  composables/           # Shared reactive state & hooks (14 files)

  features/
    observability/
      ObservabilityPanel.vue # Diagnostics & flow health checks panel
      useDevMode.js      # Dev mode toggle & unresolved error badge polling
    quiz/
      QuizRemediationPanel.vue # Quiz remediation UI

  config/                # Branding & pet definitions (branding.js, pets.js)
  router/                # Vue Router configuration (index.js)

  services/
    appApi.js            # Wails v3 backend bridge (imports generated frontend/bindings/ + @wailsio/runtime)
    calendarService.js   # External calendar sync & Web Audio study chime
    clerkAuth.js         # Browser auth session state & verification
    importerRegistry.js  # Extension-backed notebook source importer registry
    markdown.js          # Markdown rendering utilities
    pomodoroApi.js       # Pomodoro timer, audio & profile bridge

  utils/                 # Shared helpers (audioJuice, clipboard, confettiCelebration, dateFormat, gamification, theme)
  assets/                # Shared CSS, fonts, icons index, images
```

Sidebar: Dashboard, Reader, Notes, Notebooks, Quiz, Flashcards, Examiner, Tutor, Rewards, Extensions. Settings + Sync at bottom.

---

## Cloud Dashboard (Vue + Supabase)

```
cloud-dashboard/
  src/
    App.vue              # Root shell
    main.js              # Entry point
    style.css            # Global styles
    router/index.js      # Dashboard routes
    components/
      Navbar.vue         # Top navigation bar
    composables/
      useDashboard.js    # Dashboard data & state composable
    pages/
      Overview.vue       # Classroom overview metrics
      Students.vue       # Student roster & progress
      Assignments.vue    # Assignments management
      Login.vue          # Authentication view
  supabase/              # SQL schema files (01_tables–04_rls_and_storage, analytics_schema, telemetry_schema)
```

---

## Queue Contract

The ordering and lifecycle are documented in [APP_FLOW.md](APP_FLOW.md). The query is in `internal/db/study_queue_queries.go`. Queue fields and relationships are documented in [SCHEMA.md](SCHEMA.md).

---

## Debugging

**UI data wrong:** Check `study_queue` table → check queue router logs → check module API response.

**Flow stuck:** Check task status in `study_queue` → check completion errors.

**RAG fails:** Check `chunks` table → check sqlite-vec for embeddings → verify notebook, topic and page bounds in task context.
