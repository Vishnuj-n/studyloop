# Studyloop MCP Server (`studyloop-mcp`)

**Date:** 2026-12-22  
**Package:** `cmd/studyloop-mcp`

## Overview

Added a standalone Model Context Protocol (MCP) server (`studyloop-mcp`) over stdio (`mcp.StdioTransport`) that exposes read-only Studyloop study state, library metadata, study logs, and optional semantic RAG search to external MCP clients.

- **Server Identity:** `studyloop` (`v1.0.0`)
- **Transport:** JSON-RPC over stdio (`log.SetOutput(os.Stderr)` keeps `stdout` strictly reserved for JSON-RPC messages).
- **Files:**
  - `cmd/studyloop-mcp/main.go` — CLI entrypoint, DB path resolution, `sqlite-vec` / ONNX RAG initialization, and stdio server startup.
  - `cmd/studyloop-mcp/tools.go` — Tool registration, handlers, streak calculation, and portable JSON schema normalization.
  - `cmd/studyloop-mcp/tools_test.go` — Unit/integration tests for streak calculation, tool handlers, secret-redaction checks, conditional `search_knowledge` registration, and schema portability (`assertNoArrayTypes`).

---

## Capabilities & Exposed Tools

All tools are read-only and exclude sensitive credentials (e.g. `cloud_api_token` is never returned).

### 1. `get_study_status`
Returns a compact snapshot of the current study state for an optional `profile_id` (defaults to `user_settings.active_profile_id`):
- **Streak & Gamification:** `current_streak_days`, `completed_today`, `streak_freezes_owned`, `total_xp`, `level`, `current_title`
- **Queue & Flashcards:** `due_flashcards`, `pending_tasks`, `active_tasks`, and `next_task` (if a pending/next task exists)
- **7-Day Pace & Library:** `reading_sessions_past_7_days`, `reading_words_past_7_days`, `active_notebooks`
- **Non-Sensitive Settings (`schedule_and_goals`):** `study_start_time`, `study_end_time`, `study_slots_json`, `reminders_enabled`, `target_session_words`, `max_flashcards_per_session`, `max_active_notebooks`, `rag_enabled`, `rag_search_available`

### 2. `list_books`
Lists notebooks/books with optional `status` (case-insensitive match against `study_status` or `status`) and `profile_id` filters. Returns `count` and `books[]` with:
- `id`, `title`, `file_type`, `status`, `study_status`, `indexing_status`, `priority`, `page_count`, `chunk_count`, `flashcard_count`, `uploaded_at`, `exam_deadline`, `profile_id`

### 3. `list_tasks` *(v1.1)*
Lists active and/or pending tasks in the deterministic study queue (active first, then queue priority order) for daily/adaptive planning:
- Optional `notebook_id`, `status` (`"pending"`, `"active"`, or omitted for both), and `limit` (default `10`, capped at `50`).
- Returns `total_matching`, `count`, and `tasks[]` (`id`, `notebook_id`, `topic_id`, `task_type`, `status`, `priority`, `title`, `start_page`, `end_page`, `page_span`, `created_at`). Omits `payload_json` to keep responses compact.

### 4. `list_profiles` *(v1.1)*
Lists non-sensitive study profiles so callers can discover `profile_id` values for `get_study_status` and `list_books`:
- Returns `active_profile_id`, `count`, and `profiles[]` (`id`, `name`, `is_active`, `deadline_at`, `created_at`).
- Explicitly omits credentials and private settings (`cloud_api_token`, `classroom_code`, `student_username`, prompt/music settings).

### 5. `get_study_logs`
Returns recent study activity, optionally scoped by `notebook_id` (with `limit` defaulting to `20`, capped at `100`, and `offset` for unfiltered reading logs):
- **Date filtering *(v1.1)*:** Optional mutually exclusive `days` (rolling local calendar days: `1` = today, `7` = past 7 days) or `since` (`YYYY-MM-DD` local time or RFC3339). When set, fetches up to 100 recent rows per section from `internal/db` and filters in-memory, echoing `filter_since` (RFC3339) in the response.
- `total_reading_logs` and `reading_logs[]` (from `GetReadingTaskHistory`)
- `quiz_attempts[]` (from `GetRecentQuizAttempts`)

### 6. `get_due_flashcard_summary` *(v1.2)*
Returns exact due flashcard totals (`unlinked_due`, `in_session_pending`, `total_due` — matching `get_study_status`) plus a compact per-book/deck breakdown (`decks[]`: `notebook_id`, `notebook_title`, `total_cards`, `due_cards`, `suspended_cards`, `is_all_suspended`) sorted by `due_cards` descending. Card prompts, answers, and `state_json` are omitted.

### 7. `update_study_schedule` *(v1.2 — write)*
Updates daily study schedule configuration and optional targets while preserving all unrelated settings (including `cloud_api_token`):
- Accepts either `slots[]` (`{name, start, end}` in 24-hour `HH:MM`, synced to `study_start_time`/`study_end_time` from `slots[0]`) **or** legacy `study_start_time`/`study_end_time` (only allowed when 0–1 slots are configured, to avoid desyncing `study_slots_json`).
- Accepts optional `reminders_enabled` (controls OS-level study schedule notifications), `target_session_words` (> 0), and `max_flashcards_per_session` (> 0).
- Returns updated `schedule_and_goals` and a note that a running desktop app picks up schedule changes on next Settings refresh or restart (since `syncScheduler()` runs in memory inside the desktop app).

### 8. `update_book_priority` *(v1.2 — write)*
Updates a notebook's queue priority (`1`–`10`, validated strictly with no silent clamping). Returns an error if the notebook does not exist.

### 9. `update_book_status` *(v1.2 — write)*
Updates a notebook's `study_status` (`active`, `dormant`, or `completed`). Activating enforces the configured `max_active_notebooks` limit via `UpdateNotebookStudyStatus`.

### 10. `search_knowledge` *(conditional)*
Semantic RAG search over indexed book/notebook chunks. **Registered only when RAG is enabled and ready** (otherwise omitted from `ListTools`):
- Requires `query` and at least one of `notebook_id` or `topic_id` (`top_k` defaults to `5`, capped at `20`).
- Returns `count` and `results[]` (`chunk_id`, `topic_id`, `page_num`, `score`, `text`).
- **Activation requirements (`initRAGIfEnabled` in `cmd/studyloop-mcp/main.go`):**
  1. `rag_enabled` is `true` in `user_settings`.
  2. `sqlite-vec` extension is loaded (`STUDYLOOP_VEC0_PATH` / `repo.IsVecExtensionLoaded()`).
  3. All three ONNX environment variables are set and valid: `STUDYLOOP_ONNX_MODEL_PATH`, `STUDYLOOP_ONNX_TOKENIZER_PATH`, and `STUDYLOOP_ONNX_RUNTIME_PATH`.

---

## Database Resolution & Environment Configuration

`studyloop-mcp` selects which SQLite database to open in two steps:

1. **Explicit override (`cmd/studyloop-mcp/main.go`):**
   - If `STUDYLOOP_DB_PATH` is set in the environment, it opens that path directly.
2. **Automatic resolution (`ResolveDBPath` / `ResolveAppDir` in `internal/runtime/boot.go`):**
   - Calls `loadEnv()` (`godotenv.Load()`), which loads `.env` from the current working directory without overwriting environment variables already set by the parent process.
   - If `APP_ENV=dev`, it resolves to `<cwd>/dev_data/Studyloop.db`.
   - Otherwise (if `APP_ENV` is unset—which defaults to `"production"`—or set to anything else), it resolves to `<os.UserConfigDir()>/Studyloop/Studyloop.db` (on Windows, `%APPDATA%\Studyloop\Studyloop.db`).

### Pointing an MCP Client to Production vs. Dev DB
- When launched with the repository root as the working directory (e.g., from MCP Inspector), `godotenv.Load()` picks up `APP_ENV=dev` from `.env` and uses `dev_data/Studyloop.db`.
- To target the production database instead, configure the MCP client's `env` block to either:
  - Set `STUDYLOOP_DB_PATH` to the exact production `Studyloop.db` path, **or**
  - Set `APP_ENV=production` (since `godotenv.Load()` will not overwrite an already-set environment variable).

---

## Portable Output Schema Normalization

`github.com/google/jsonschema-go` (used by `mcp.AddTool` to infer `OutputSchema`) emits array-valued `type` fields such as `["null", "object"]`, `["null", "array"]`, and `["null", "string"]` for Go pointer and slice fields. MCP clients that map schemas to single-type dialects (such as Gemini function declarations) can reject or drop constraints on those fields (previously triggering 5 warnings in MCP Inspector across `get_study_status.next_task`, `list_books.books`, `list_books.books.items.properties.exam_deadline`, `get_study_logs.reading_logs`, and `get_study_logs.quiz_attempts`).

- **Fix (`cmd/studyloop-mcp/tools.go`):** Added `portableOutputSchema[T]()` and `normalizePortableSchema()` to rewrite any array-valued `type` into single-type `anyOf` branches (e.g. `{"anyOf": [{"type": "null"}, {"type": "object", ...}]}`), preserving `description` and `title` at the outer level and moving type-specific constraints into the non-null branch(es). Wired into `OutputSchema` for all 4 tools.
- **Test (`cmd/studyloop-mcp/tools_test.go`):** Added `assertNoArrayTypes` to verify registered tool output schemas contain no array `type` values.

---

## Client Configuration Example

Minimal MCP client config targeting the production database with optional RAG enabled:

```json
{
  "mcpServers": {
    "studyloop": {
      "command": "path/to/studyloop-mcp",
      "args": [],
      "env": {
        "APP_ENV": "production",
        "STUDYLOOP_DB_PATH": "C:\\Users\\<user>\\AppData\\Roaming\\Studyloop\\Studyloop.db",
        "STUDYLOOP_VEC0_PATH": "path/to/vec0.dll",
        "STUDYLOOP_ONNX_MODEL_PATH": "path/to/model.onnx",
        "STUDYLOOP_ONNX_TOKENIZER_PATH": "path/to/tokenizer.json",
        "STUDYLOOP_ONNX_RUNTIME_PATH": "path/to/onnxruntime.dll"
      }
    }
  }
}
```

Omit `STUDYLOOP_VEC0_PATH` and `STUDYLOOP_ONNX_*` if RAG search is not needed (`search_knowledge` is cleanly omitted from `ListTools`).

---

## Verification

Run the MCP package tests (including handler tests, secret-redaction checks, conditional `search_knowledge` registration, and `assertNoArrayTypes`):

```powershell
go test ./cmd/studyloop-mcp/...
```

---

## Scope, Secret Redaction & Planned Extensions (v1.1)

- **Read-only v1 scope:** The server is intentionally read-only to preserve the queue and explicit SQLite state-mutation invariants. If write tools are added later, start with low-risk, reversible actions (e.g., adjusting notebook priority, updating `exam_deadline`, or creating a flashcard).
- **Secret-redaction boundary:** Sensitive credentials (e.g., `cloud_api_token`) are excluded from `get_study_status` and must remain excluded from any future `list_profiles` tool.

### Shipped in v1.1 vs. Deferred

**Shipped (zero `internal/db` changes):**
- **`list_tasks`** — backed by existing `GetAllActiveTasks()` and `GetAllPendingTasks()`.
- **`list_profiles`** — backed by existing `GetProfiles()`, redacting `cloud_api_token` and other non-planning fields.
- **`get_study_logs` date filtering (`days` / `since`)** — in-tool filtering over up to 100 recent records per section with `filter_since` echoed.

**Deferred (outside LifeOS check-in/scheduling scope or requires repo refactors):**

| Deferred Addition | Reason |
| --- | --- |
| **`list_topics`** *(`notebook_id`)* | Mainly targets `search_knowledge` during tutoring; `list_tasks` and `list_books` already expose notebook/task titles for planning. |
| **`get_chunks`** *(`notebook_id`, `start_page`, `end_page`)* | High token cost; meant for reading/tutoring raw pages rather than daily evidence or scheduling. |
| **`get_flashcard_overview`** | `GetAllFlashcardsDeckOverview` loads all card prompts/answers/`state_json` rows; `due_flashcards` and per-book `flashcard_count` already cover LifeOS planning. |
| **SQL-level `offset` / `total_quiz_attempts` on `get_study_logs`** | Requires modifying `GetRecentQuizAttempts` in `internal/db/study_queue_reading_logs.go`; current `days`/`since` filtering covers daily/weekly check-ins. |
| **Cross-library `search_knowledge`** | Requires modifying `internal/retrieval` and `internal/db/vector_repo.go`; RAG is optional and not required for LifeOS scheduling/accountability. |
