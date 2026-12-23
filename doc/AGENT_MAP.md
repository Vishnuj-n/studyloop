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
internal/
  study/             # Study session logic
    service.go       # Core study service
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
  models/            # Domain types
    models.go        # Domain types
  utils/             # Shared utilities
    hash.go          # CleanTopicTitle, MD5Hex, FileSHA256
  db/                # Data persistence
    store.go         # Database initialization
    schema.go        # Table definitions
    study_queue_repo.go # Queue CRUD operations

frontend/src/pages/
  Dashboard.vue      # Task display + metrics
  Reader.vue         # Reading module
  Notes.vue          # Structured markdown notes & auto-notes settings
  Quiz.vue           # Quiz module + milestone exam UI
  Flashcards.vue     # Flashcard module
  WrittenAssessment.vue # Written assessment (Examiner)
  Socratic.vue       # Socratic tutor
  SocraticRescue.vue # Concept rescue (2-strike Socratic prompt)
  Rewards.vue        # Progression, loot boxes & Pet Sanctuary
  Notebook.vue       # Notebook management + AI cleanup fallback
  Onboarding.vue     # First-time setup
  Settings.vue       # Provider config
```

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
