# Data API Contracts

Desktop UI calls Go methods through the Wails bridge. Cloud dashboard HTTP APIs and cloud sync are separate interfaces. See [APP_FLOW](APP_FLOW.md) for user flow and [SCHEMA](SCHEMA.md) for persisted fields.

---

## Desktop study contracts

The Wails bridge exposes Go methods to the desktop UI. Task records carry an ID, notebook and optional topic IDs, type, status, priority, page bounds and JSON payload. See [SCHEMA](SCHEMA.md) for storage and [APP_FLOW](APP_FLOW.md) for transitions.

### Reading and quizzes

- `GetDashboardOverview(timezoneOffsetMinutes int)` is the Dashboard's consolidated primary loader (called by `Dashboard.vue`), bundling settings, profiles, `GetTodayPlan`, unexported `getStreakState`, and pending ingestion state. `GetTodayPlan(timezoneOffsetMinutes ...int)` returns the underlying daily queue plan directly. `ActivateTask(taskID)` starts a selected task. `GetTask` and `GetTaskContext` load its persisted data.
- `CompleteReading(taskID, splitPage)` restricts a split session to the completed pages. It reserves the task (`ACTIVE → RESERVED`), generates and validates the quiz payload before completing reading and inserting the `PENDING` follow-up, and reverts the reservation on failure. Examiner-only mode builds a written-assessment payload without calling the quiz generator.
- `SkipReadingTask(taskID)` skips a reading task. `GetReadingTaskHistory(notebookID, limit, offset)`, `RevertReadingTaskSession(taskID)`, and `ReturnToReading(quizTaskID)` (`internal/app/app_study_reading.go`) support reading history inspection, session rollback, and restarting a reading session after a rescue-quiz failure.
- `SubmitQuizAttemptWithReflection(taskID, answers, reflectionText)` evaluates the attempt and applies remediation when appropriate.

### Flashcards

`GenerateFlashcards(taskID)` creates local cards and can queue a retry. `RetryFlashcardGeneration(taskID)` retries that work. `GenerateManualFlashcards(notebookID, startPage, endPage)` creates sandbox flashcards for a page range. Review sessions use `GetReviewSession`, `RecordCardReview`, and `CompleteReviewSession`. Deck and card management use `GetFlashcardsDeckOverview`, `ToggleCardSuspension`, `ToggleNotebookCards`, `UpdateFlashcardContent`, `DeleteFlashcard`, and `SuspendFlashcard`. `GetFlashcardDueTimeline(timezoneOffsetMinutes)` returns upcoming due-card counts. [Flashcard flow](APP_FLOW.md#5-flashcards--fsrs) · [Stored review data](SCHEMA.md)

### Gamification & Notes (`internal/app/app_study.go`)

- **Gamification**: `BuyStreakFreeze()`, `GetGamificationStore()`, `ClaimAchievement(achievementID)`.
- **Study Notes**: `IsTopicNoteGenerating(topicID, notebookID, startPage, endPage)`, `ReorderTopicStudyNotes(topicID, slots)`, `SaveNoteImage(topicID, notebookID, fileName, fileData)`, `GetNotesByNotebook(notebookID)`, `MarkTopicReviewed(topicID, startPage, endPage)`, `UnmarkTopicReviewed(topicID, startPage, endPage)`, `OpenNotesFolder(notebookID, topicID)`.

### Ask AI

`AskReaderAI` takes notebook and topic IDs, the question, scope, and page context. The separate `AskSocratic` binding accepts conversation history. [Retrieval scopes](RAG.md)

---

## Extension API (uv Runtime)

### ListExtensions
Returns a list of all discovered local extensions.

### RunExtension
Executes an extension by ID. Validates `pro` entitlement before execution. Input is passed to the extension runner. Returns execution output or error.

### SetupExtension
Automatically provisions the Python virtual environment via `uv`, installs requirements, and runs readiness self-tests.

### CheckExtensionReadiness
Inspects an extension's virtual environment and executes a smoke test to ensure all dependencies are met before allowing the UI toggle.

### SelectAnkiFile
Opens desktop native file dialog filtering for `.apkg` and `.colpkg` Anki archives.

### ImportAnkiDeck
Runs `anki_importer` extension to parse Anki package, extracts cards & cloze deletions, creates standalone Notebook (status `ready`, `page_count: 0`) or attaches to existing topic, and stores cards in `fsrs_cards` initialized in clean review state.

---

## Milestone Exam API

`GetTask(taskID)` compiles the `MILESTONE_EXAM` payload and questions from stored quiz attempts via `CompileMilestonePayload`. (`GetTaskContext(taskID)` only populates `external_prompt` for `SOCRATIC_REMEDIAL`.) The quiz UI evaluates the answers and passes the score to `CompleteMilestoneExam(taskID, score)`, which records completion and returns success and rewards. See [APP_FLOW.md](APP_FLOW.md#6-milestone-exam) for the trigger.

## Socratic Rescue API

`GetTopicSectionsContent(topicID, notebookID)` provides the source text. `AskSocratic` supports the in-app lane, and the UI can copy a prompt for the external lane. `CompleteRescue(taskID)` completes the rescue and inserts the follow-up quiz (internally dispatching `EventCompleteSocraticRescue`).

## Diagnostic Quiz Failure API

`AnalyzeQuizFailure(notebookID, topicID, startPage, endPage, failedQuestionsJSON, includeBookText)` generates an LLM-based root cause analysis for missed quiz questions (`result`). When `includeBookText` is `true` and valid page bounds are provided, textbook chunks from `[startPage..endPage]` are included as context. Requires the local AI runtime and study service to be initialized.

## Examiner / Written Assessment API

Backed by `internal/app/app_study_cards.go` (called via `frontend/src/services/appApi.js` and `WrittenAssessment.vue`):

- `GenerateVivaExam(notebookID string, startPage, endPage int, quizTaskID string)` — generates a written exam question for the given page range (wrapped as `generateComprehensiveExam` in `appApi.js`; there is no exported `GenerateComprehensiveExam` Go method).
- `CreateInstantExamQuestion(notebookID string, startPage, endPage int, prompt string)` — creates a user-supplied instant exam question for the given page range.
- `ScoreShortAnswer(questionID, userAnswer string)` — scores a short-answer response against the persisted question prompt.
- `ScoreShortAnswerFollowUp(questionID, initialAnswer, followUpAnswer, priorProbe string)` — scores a follow-up clarification response; retained for backward compatibility after removing the follow-up probe UI from `WrittenAssessment.vue`.
- `CompleteExaminerTask(taskID, questionID string)` — finalizes the queued examiner task for the given question.

## Observability & Diagnostics API

Backed by `internal/app/app_observability.go`:

- `GetDiagnosticsSummary()` returns aggregated counts (`summary`) for the Observability KPI strip and tab badge.
- `ListDiagnostics(kind, includeResolved, limit)` returns persisted diagnostic events (`records`) ordered by last seen descending.
- `ResolveDiagnostic(fingerprint, resolved)` marks a recurring diagnostic fingerprint as resolved or active again (`ok`).
- `ClearDiagnostics(mode)` clears diagnostic rows by mode: `"resolved"`, `"audits"`, or `"all"` (`ok`).
- `RecordClientDiagnostic(kind, level, component, message, details)` persists a frontend runtime or Wails3 RPC failure into `runtime_diagnostics` (no return value).
- `TailLogFile(fileName, maxLines, levelFilter, search)` returns the latest filtered lines (`file`, `lines`) from an allow-listed log file.
- `RunFlowHealthChecks()` runs proactive DB/flow invariant checks and returns pass/warn/fail results (`checks`, `checked_at`).
- `BuildDiagnosticBundle()` produces a copyable JSON report (`json`) combining summary, issues, flow audits, health checks, and recent `app.log` / `queue.log` tails.

## Prompt Studio API

Backed by `internal/app/app_prompt_studio.go`:

- `GetPromptStudioTemplates()` returns default template, active template, variants, notebook assignments, and placeholder specifications for all categories (`notes`, `quiz`, `flashcard`, `tutor_duck`, `simplify`, `reader_qa`), plus active profile notebooks (`ok`, `templates`, `notebooks`).
- `GetPromptVariants(category)` returns variants for a given category (`ok`, `category`, `variants`).
- `SetPromptNotebookAssignment(notebookID, category, variantID)` assigns or unassigns a specific prompt variant to a notebook (`ok`, `notebook_id`, `category`, `variant_id`).
- `SavePromptVariant(variant)` validates template placeholders and saves a named `models.CustomTaskPromptVariant` (`ok`, `variant`).
- `SetActivePromptVariant(category, variantID)` activates a prompt variant for a category (`ok`, `category`, `variant_id`).
- `DeletePromptVariant(variantID)` removes a custom prompt variant (`ok`, `variant_id`).

## Settings API

`GetUserSettings()` reads the current settings. `UpdateUserSettings(settings)` persists changes. See [SCHEMA.md](SCHEMA.md) for field definitions and defaults.

---

## Study Notes API

### GenerateStudyNote / GenerateStudyNoteForRange
Generates structured study note with YAML frontmatter from candidate chunks for a topic or specific reading session page range $[start\_page \dots end\_page]$. Preserves user's `## My Notes` section on regeneration.

### GetStudyNote / GetStudyNoteForRange / GetTopicStudyNoteSlots
Retrieves existing topic study notes and all session slot notes stored on disk.

### UpdateStudyNote
Saves/updates a structured markdown note with frontmatter to disk under `dev_data/notes/<Notebook>/<Topic>_<topicID>/pages_<start>_<end>.md` (falling back to legacy `<Notebook>/<Topic>/` when it already exists and the suffixed folder does not).

### CreateStudyNote
Creates a note for a chapter and page range. Returns an error if that range already has a note or an active generation. Editing an existing range uses UpdateStudyNote.

---

## Gamification & Rewards API

### GetGamificationState
Returns user's cumulative XP, study coins balance, current narrative title, streak freeze status, and pending unopened loot boxes.

### ClaimLootBox
Opens a pending mystery loot box (`BRONZE`, `SILVER`, `GOLD`, `MYTHIC`), rolls rewards (XP, coins, freeze), and updates state.

### UnlockCosmeticItem
Spends coins in the rewards shop to unlock UI themes, pet skins, or streak freeze shields.

---

## Ingestion & Notebook API

### UploadNotebook / ConfirmNotebookSyllabus

`UploadNotebook(fileData, fileName)` saves the file and creates a notebook. `ConfirmNotebookSyllabus(notebookID, chapters)` confirms page boundaries and processes the chapters into study material.

### UploadYouTubeNotebook
Ingests YouTube video URL or ID via the `youtube` extension (`yt-dlp`), extracts timestamped chapter transcripts into canonical `ExtractedDocument` sections, persists video metadata JSON, and creates a notebook with syllabus chapters.

### UploadStructuredPDF
Performs deep structured PDF ingestion via the `deep_pdf` (PyMuPDF4LLM) engine. Converts documents to structured Markdown, preserving tables and code blocks, and runs markdown-aware semantic chunking.

---

## Type Definitions

See [SCHEMA.md](SCHEMA.md) for queue task types and statuses.

### Milestone Exam Payload
```go
type MilestoneExamPayload struct {
    Quizzes      map[string][]int `json:"quizzes"`      // attempt_id → correctness flags
    PassingScore int              `json:"passing_score"` // e.g. 70
    QuizCount    int              `json:"quiz_count"`    // number of quizzes aggregated
}
```

---

## Cloud Sync Payload

`SyncPayload` in `internal/study/sync.go` and the Supabase RPC `handle_cloud_sync` (`cloud-dashboard/supabase/03_sync.sql`) serialize `p_`-prefixed top-level keys:

```json
{
  "p_user_token": "<api_token>",
  "p_classroom_code": "CLS101",
  "p_notebooks": [
    {
      "file_hash": "a1b2c3...",
      "filename": "textbook_chapter3.pdf",
      "title": "My Notebook",
      "study_status": "active",
      "external_help_required": false
    }
  ],
  "p_logs": [
    {
      "file_hash": "a1b2c3d4e5f6...",
      "page_number": 15,
      "activity_type": "review",
      "reference_id": "card-uuid",
      "reviewed_at": 1234567890,
      "rating": 3,
      "scheduled_days": 5,
      "state_before_json": "{}",
      "state_after_json": "{}"
    }
  ]
}
```

> **Known mismatch:** `cmd/cloud-server/main.go` (`handleSync`) currently decodes non-`p_` top-level JSON keys (`user_token`, `classroom_code`, `notebooks`, `logs`) instead of the `p_`-prefixed keys sent by `SyncPayload` and expected by `handle_cloud_sync`.

Data chain: `reference_id → flashcards.id → chunks.id → notebook_topics.topic_id → notebooks.file_path → filepath.Base()`

---

## Studyloop MCP Server

`cmd/studyloop-mcp` exposes a stdio MCP server (`studyloop` v1.0.0) backed directly by the SQLite database (`STUDYLOOP_DB_PATH` or `appRuntime.ResolveDBPath()`; optional `STUDYLOOP_VEC0_PATH`):

- `get_study_status` — compact snapshot of current study state (streak, XP/level, due flashcards, next queue task, active/pending counts, 7-day reading pace, active book count vs. limit, and non-sensitive schedule/goals).
- `list_books` — list notebooks/books with study status, indexing status, priority, page/chunk/flashcard counts, and upload timestamp.
- `list_tasks` — list active and/or pending tasks in the deterministic study queue (ordered active first, then queue priority order).
- `list_profiles` — list non-sensitive study profiles (ID, name, deadline, active flag).
- `get_study_logs` — get recent reading task history (with detected page-range anomalies) and recent quiz attempt scores, optionally filtered by `notebook_id`, `days`, or `since`.
- `get_due_flashcard_summary` — get exact due flashcard totals (`unlinked_due`, `in_session_pending`, `total_due`) plus a per-book/deck breakdown without card contents.
- `update_study_schedule` — update daily study schedule slots (or single start/end times), `reminders_enabled`, and optional daily targets while preserving unrelated settings.
- `update_book_priority` — update a notebook/book's queue priority (1–10).
- `update_book_status` — update a notebook/book's `study_status` (`'active'`, `'dormant'`, or `'completed'`).
- `search_knowledge` *(conditional)* — semantic RAG search over indexed book/notebook chunks; exposed only when `rag_enabled` is true, `sqlite-vec` is loaded, and `STUDYLOOP_ONNX_MODEL_PATH`, `STUDYLOOP_ONNX_TOKENIZER_PATH`, and `STUDYLOOP_ONNX_RUNTIME_PATH` are configured.

---

## App Lifecycle & Update API

### CheckForUpdates
Checks latest version tag from repository and returns whether update is available.

### DownloadAndApplyUpdate
Downloads latest release installer binary to temporary directory, emits `update:progress` events to frontend, launches detached installer process waiting on main application PID exit, and terminates current application instance cleanly.

---

## Error Handling

Study bindings that return result maps report failures through an `error` field. Read the binding's result before refreshing state or navigating to a follow-up task. HTTP routes use HTTP status codes.

---

## Authentication

Local study calls use Wails bindings. Desktop account and entitlement sign-in uses Clerk. Classroom dashboard login issues a separate session token. Its HTTP requests use `x-session-token` where required, and the Go cloud server applies CORS rules configured by `CORS_ALLOWED_ORIGINS`. See [CLOUD_DASHBOARD_HANDOVER.md](CLOUD_DASHBOARD_HANDOVER.md) for Supabase keys and deployment.
