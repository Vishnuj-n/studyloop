# Data API Contracts

Desktop UI calls Go methods through the Wails bridge. Cloud dashboard HTTP APIs and cloud sync are separate interfaces. See [APP_FLOW](APP_FLOW.md) for user flow and [SCHEMA](SCHEMA.md) for persisted fields.

---

## Desktop study contracts

The Wails bridge exposes Go methods to the desktop UI. Task records carry an ID, notebook and optional topic IDs, type, status, priority, page bounds and JSON payload. See [SCHEMA](SCHEMA.md) for storage and [APP_FLOW](APP_FLOW.md) for transitions.

### Reading and quizzes

- `GetTodayPlan(timezoneOffsetMinutes ...int)` loads the Dashboard plan. `ActivateTask(taskID)` starts a selected task. `GetTask` and `GetTaskContext` load its persisted data.
- `CompleteReading(taskID, splitPage)` restricts a split session to the completed pages. It generates and validates the quiz payload before the transition completes reading and inserts the pending follow-up. Examiner-only mode builds a written-assessment payload without calling the quiz generator.
- `SubmitQuizAttemptWithReflection(taskID, answers, reflectionText)` evaluates the attempt and applies remediation when appropriate.

### Flashcards

`GenerateFlashcards(taskID)` creates local cards and can queue a retry. `RetryFlashcardGeneration(taskID)` retries that work. Review sessions use `GetReviewSession`, `RecordCardReview`, and `CompleteReviewSession`. [Flashcard flow](APP_FLOW.md#5-flashcards--fsrs) · [Stored review data](SCHEMA.md)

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

`GetTaskContext(taskID)` provides the milestone's questions and task payload. The backend reconstructs the questions from stored quiz attempts. The quiz UI evaluates the answers and passes the score to `CompleteMilestoneExam(taskID, score)`, which records completion and returns success and rewards. See [APP_FLOW.md](APP_FLOW.md#6-milestone-exam) for the trigger.

## Socratic Rescue API

`GetTopicSectionsContent(topicID, notebookID)` provides the source text. `AskSocratic` supports the in-app lane, and the UI can copy a prompt for the external lane. `CompleteRescue(taskID)` completes the rescue and inserts the follow-up quiz.

## Settings API

`GetUserSettings()` reads the current settings. `UpdateUserSettings(settings)` persists changes. See [SCHEMA.md](SCHEMA.md) for field definitions and defaults.

---

## Study Notes API

### GenerateStudyNote / GenerateStudyNoteForRange
Generates structured study note with YAML frontmatter from candidate chunks for a topic or specific reading session page range $[start\_page \dots end\_page]$. Preserves user's `## My Notes` section on regeneration.

### GetStudyNote / GetStudyNoteForRange / GetTopicStudyNoteSlots
Retrieves existing topic study notes and all session slot notes stored on disk.

### UpdateStudyNote
Saves/updates a structured markdown note with frontmatter to disk under `dev_data/notes/<Notebook>/<Topic>/pages_<start>_<end>.md`.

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

```json
{
  "user_token": "<api_token>",
  "classroom_code": "CLS101",
  "notebooks": [
    {
      "file_hash": "a1b2c3...",
      "filename": "textbook_chapter3.pdf",
      "title": "My Notebook",
      "study_status": "active",
      "external_help_required": false
    }
  ],
  "logs": [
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

Data chain: `reference_id → flashcards.id → chunks.id → notebook_topics.topic_id → notebooks.file_path → filepath.Base()`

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
