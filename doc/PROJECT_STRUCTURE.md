# Project Structure

Directory organization and package ownership. For architecture, see `ARCHITECTURE.md`.

---

## Backend (Go + Wails)

### Top-Level Files

| File | Responsibility |
|------|----------------|
| `main.go` | Wails v3 bootstrap (`application.New`, `application.Service`, native `WindowsOptions.AdditionalBrowserArgs`) |
| `Taskfile.yml`, `build/config.yml` | Wails v3 Taskfile build, dev mode, and server mode configuration |

Wails application methods live in `internal/app/` (registered as an `application.Service` with `ServiceStartup`/`ServiceShutdown` hooks, generating typed JS bindings into `frontend/bindings/`).

### Internal Packages

```
internal/
  app/                # Wails API bridge endpoints and app lifecycle (12 files)
    app.go            # Central application receiver and bridge initialization
    app_study.go      # Study task execution and queue endpoints
    app_study_reading.go # Reading endpoints
    app_study_cards.go # Flashcard endpoints
    app_settings.go   # Profile and global settings endpoints
    notebook_endpoints.go # Ingestion and notebook management

  db/                 # Data persistence (24 files)
    store.go          # Database init + connection
    schema.go         # Table definitions + migrations
    study_queue_repo.go # Queue CRUD
    reader_repo.go    # Reader state queries
    flashcard_repo.go # Flashcard operations
    topics_repo.go    # Topic/chunk queries
    notebooks_repo.go # Notebook management
    vector_repo.go    # Embedding vector storage
    tx.go             # Transaction helpers
    types.go          # Shared DB types

  study/              # Study session logic (9 files)
    service.go        # Core study service + LLM routing
    flashcard.go      # Flashcard generation
    examiner.go       # Written assessment
    quiz_sync.go      # Sync quiz generation + scoring
    reader_ai.go      # Reader AI interactions
    socratic.go       # Socratic tutor (in-app + retrieval)
    review_session.go # Review session + suspend
    sync.go           # Classroom sync and analytics transport
    queue_transition.go # Unified task transition switchboard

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

  pomodoro/           # Focus timer & audio background services (3 files)
    pomodoro.go       # Pomodoro timer lifecycle
    audio.go          # Lo-fi audio playback engine

  telemetry/          # Opt-in usage metrics and analytics (2 files)
    telemetry.go      # Local metrics collection
    sync.go           # Anonymous metrics dispatcher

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
    Settings.vue         # Provider config, themes, profiles

  components/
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

  services/
    appApi.js            # Wails v3 backend bridge (imports generated frontend/bindings/ + @wailsio/runtime)
    markdown.js          # Markdown rendering utilities
```

Sidebar: Dashboard, Reader, Notes, Notebooks, Quiz, Flashcards, Examiner, Tutor, Rewards, Extensions. Settings + Sync at bottom.

---

## Queue Contract

The ordering and lifecycle are documented in [APP_FLOW.md](APP_FLOW.md). The query is in `internal/db/study_queue_queries.go`. Queue fields and relationships are documented in [SCHEMA.md](SCHEMA.md).

---

## Debugging

**UI data wrong:** Check `study_queue` table → check queue router logs → check module API response.

**Flow stuck:** Check task status in `study_queue` → check completion errors.

**RAG fails:** Check `chunks` table → check sqlite-vec for embeddings → verify notebook, topic and page bounds in task context.
