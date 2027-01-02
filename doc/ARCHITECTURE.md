# AI Tutor Architecture

## 1. Architecture Goals: Persistent Queue Model

### What

**Persistent Guided Study Queue** — NOT autonomous AI tutor, hidden orchestration engine, or proactive scheduling system. Queue is recommended guided progression path, but manual/exploratory entry points supported when reusing same canonical bootstrap + topic ownership semantics.

Advanced learning systems = **"Data, not Engines."** Create queue tasks but no orchestration control.

- **Reading Layer**: Validates immediate comprehension + progression readiness (Reading → Quiz → pass/fail → reread or progress).
- **Retention Layer**: Long-term retention via spaced retrieval (Flashcards / Examiner → FSRS update → adaptive review scheduling).
- **Rescue Layer**: 2-strike Socratic rescue for repeated quiz failures (Quiz fail #1 → REREAD → Quiz fail #2 → SOCRATIC_REMEDIAL → re-quiz → mastery or external help).

Canonical checkpoint flow:
Dashboard -> Reader -> Quiz -> Dashboard

Reader completes reading task only. Backend generates + inserts a `PENDING` QUIZ follow-up task. Dashboard regains ownership after quiz submission + evaluation. Reader → Quiz transition allowed only for generated follow-up quiz tasks and only through queue loop.

**SQLite = source of truth.**

### Why

- **Deterministic**: Predictable, inspectable flow
- **Debuggable**: Queue state = queryable SQL
- **Resumable**: No runtime-only state vanishes on restart
- **Simple**: Solo dev requires low-complexity architecture

### How

- Go + Wails v3 (`v3.2.0`) `application.Service` host core services + desktop runtime (with native `AdditionalBrowserArgs` in `main.go`, multi-window, global shortcuts, OS notifications, system tray, and optional headless server mode via `wails3 task build:server`)
- Vue multi-page UI invokes typed backend commands via generated `frontend/bindings/` and `@wailsio/runtime`
- **SQLite `study_queue` table drives all user flows**
- SQLite + sqlite-vec store topic-scoped embeddings locally
- ONNX Runtime for local embedding inference via `yalue/onnxruntime_go`
- OpenAI-compatible API for reasoning tasks only

---

## 1.1 The Queue Loop (Core Pattern)

```
┌─────────────┐     ┌──────────────┐     ┌─────────────┐
│  Dashboard  │────▶│  Fetch Next  │────▶│  Mount      │
│             │     │  PENDING Task│     │  Module     │
└─────────────┘     └──────────────┘     └─────────────┘
                                                 │
                    ┌──────────────┐            ▼
                    │  Insert      │◄────┌─────────────┐
                    │  Follow-up   │     │  Complete   │
                    │  Tasks       │     │  Task       │
                    └──────────────┘     └─────────────┘
```

Queue router ONLY, for queue-driven progression:
- Fetches next pending task from `study_queue` (deterministic ordering)
- Mounts correct module/view based on `task_type`
- Marks tasks complete
- Inserts follow-up queue tasks (explicit rules only)

Reading task producing quiz checkpoint → generated QUIZ task may activate immediately as next queue item. Queue transition, not direct module-to-module orchestration.

Manual study entry points may invoke same module bootstrap + retrieval helpers directly. Must not introduce separate lifecycle implementations.

Router does NOT:
- Manage hidden state machines
- Proactively schedule flows
- Own remediation logic
- Run autonomous pipelines
- Mutate queue in background without trigger

## 2. High-Level Component Design

### What

Core components:
- Desktop shell + backend services
- Frontend pages + sidebar navigation
- Local data layer (SQLite + embedding index)
- LLM provider adapter
- Scheduler services (Reading follow-up + Retention/FSRS)

### Why

Separates concerns while keeping boundaries simple.

### How

- UI sends command-style requests to backend
- Backend executes retrieval, scheduling, + persistence
- AI requests stateless, scoped to current topic only

## 3. Frontend Structure (Vue Multi-Page)

### What

Sidebar sections:

1. Dashboard
2. Reader
3. Notes
4. Notebooks
5. Quiz
6. Flashcards
7. Examiner (WrittenAssessment)
8. Tutor (Socratic)
9. Rewards (Gamification & Pet Sanctuary)
10. Extensions
11. Settings (bottom)
12. Sync (bottom)

Pages open from queue task or manual exploratory action; both converge on same initialization pipeline.

Reader followed immediately by Quiz when backend generates follow-up quiz task. Only Reader → Quiz path allowed.

### Why

Enforces guided flow, keeps AI contextual rather than conversational.

### How

- Dashboard reads daily task queue from scheduler service
- Reader renders parsed sections + Ask AI panel
- Quiz loads topic quiz sets + shows generation status
- Flashcards run FSRS reviews + optional Explain
- Settings stores provider config securely in local app config
- Notebooks manage uploaded PDFs + processing status
- Examiner provides written assessments for long-term retention
- Socratic Tutor enables conversational learning mode

## 4. Data Model

### What

Relational structure with JSON extensions, centered on **persistent queue**.

### Why

- SQL tables → strong queryability for scheduling + progress
- JSON → flexible quiz + card payloads
- **Queue persistence** → resumable, debuggable flows

### Core Tables

See [SCHEMA.md](SCHEMA.md) for the queue and supporting tables. Queue tasks carry notebook and topic identifiers, page bounds where applicable, and task-specific JSON in `payload_json`.

### What Queue Replaces

- Runtime-only queues
- Hidden orchestrators
- In-memory session engines
- Proactive scheduling systems
- Complex state machines

## 5. Chunking & Ingestion: Sliding Window & Multi-Modal (Deterministic)

### What

**Deterministic Chunking & Multi-Modal Ingestion Pipeline** — converts PDFs, structured Markdown, and YouTube video lectures into standard `ExtractedDocument` structures with deterministic session boundaries.

### Ingestion Engines

1. **Standard PDF Ingestion**: `ledongthuc/pdf` extracts text from standard PDFs with bookmark-aware or deterministic chapter boundaries.
2. **Deep Structured PDF Ingestion (`deep_pdf` / PyMuPDF4LLM)**: Pro-tiered extension parser converts complex PDFs into structured Markdown. Preserves tables (`|---|`) and code fences (` ``` `), running heading-aligned markdown chunking (`SplitMarkdownIntoChunks`).
3. **YouTube Video Lecture Ingestion (`youtube` / `yt-dlp`)**: Free-tiered extension extracts video metadata, timestamped chapters, and subtitles/transcripts, mapping chapters 1:1 into canonical `ExtractedDocument` sections with time markers `(MM:SS - MM:SS)`. Enables embedded playback with timestamp navigation and offline video playback.
4. **Anki Deck Package Ingestion (`anki_importer`)**: Free-tiered extension unpacks `.apkg` and `.colpkg` archives (including modern zstd `.anki21b` SQLite collections), normalizes cloze deletions `{{c1::...}}` and HTML markup into prompt/answer pairs, and seeds immediate FSRS review flashcards (`fsrs_cards`). Supports standalone flashcard notebooks (`page_count: 0`) and existing notebook attachment.

### Why

Intentionally removed:
- Semantic topic chunking
- AI-generated chunk boundaries
- Advanced syllabus graphing
- Autonomous chunk orchestration

**Reason**: Deterministic chunking simpler, inspectable, sufficient for MVP.

### How

**Sliding Window Parameters:**
- **Embedding Chunk size**: 500 words (bounds: 350–650 words)
- **Reading Session Window**: configurable, default 3,000 words
- **Overlap**: Sentence / paragraph boundary aware (no arbitrary mid-sentence cuts)
- **Code & Markdown**: Tables and code blocks kept intact via markdown chunking

Deterministic chunking pipeline:
1. Ingest PDF / Markdown / YouTube Transcripts
2. Split into ~500-word deterministic chunks (preserving headings, tables, code, or chapter time bounds)
3. Sliding Window / Heading Chunking → Deterministic boundaries (no AI)
4. **Insert READING tasks** → Sized for study sessions into `study_queue`

**AI Cleanup Fallback (2026-07-11):**
When user clicks "AI Clean Up" on notebook chapters, three-tier fallback on LLM failure:
1. Try LLM — if it works, use LLM chapters
2. If LLM fails/unavailable, try bookmark-based chapters (call `DraftSyllabusChapters` with nil provider)
3. If no bookmarks either, create single "General" chapter covering all pages
Status always ends `"draft_ready"`. No error returned to frontend.

**CleanTopicTitle Utility (`internal/utils/hash.go`):**
Formats raw topic IDs like `nb-uuid-ch-01-chapter-1` into clean user-facing titles like "Chapter 1: Chapter 1". Used across repository layer, scheduler, and app_study.go for consistent display.

**Block Storage (chunks table):**

| Field | Purpose |
|-------|---------|
| `id` | Unique chunk identifier |
| `topic_id` | Topic reference |
| `chunk_text` | Text content |
| `page_num` | Page provenance |
| `token_count` | Word/token count |
| `embedding_ref` | Vector store reference |

### Retrieval

RAG pipeline remains topic-scoped:
1. Validate active topic context
2. Embed user query
3. Retrieve top-k chunks within the selected notebook, topic, or page scope
4. Build prompt with retrieved context
5. Execute one LLM request

## 6. RAG Pipeline (Topic-Scoped)

### What

Deterministic single-turn pipeline for Ask AI + Explain use cases.

### Why

Maintains control, cost, + predictable behavior.

### How

1. Validate active topic context
2. Embed user query
3. Retrieve top-k chunks within topic scope
4. Build structured prompt with:
   - User question
   - Topic metadata
   - Retrieved context chunks
   - Output constraints
5. Execute one LLM request
6. Return response with citations

Constraints:
- No global retrieval by default
- Strict token budget at prompt assembly stage
- Stateless requests, no conversation memory

## 6.1 Local Embedding Runtime Dependencies

### What

Embedding pipeline depends on local model/runtime assets in `asset/` folder.

### Why

Embedding generation must be deterministic + available without external vector services.

### How

- Required assets (must exist in `asset/` folder):
  - `asset/tokenizer.json`
  - `asset/model_int8.onnx`
  - `asset/onnxruntime.dll` (Windows runtime)
  - `asset/vec0.dll` (sqlite-vec extension on Windows builds)
- Validate assets at startup before enabling ingestion/retrieval features.
- Missing dependency → explicit setup guidance + clear failure.

## 6.2 SQLite Connection Pool + vec0 Extension Management

### What

SQLite maintains single persistent connection with sqlite-vec (vec0) extension loaded.

### Why

SQLite extensions are connection-scoped. Multiple DB connections → only first has extension loaded. Subsequent connections fail with "no such module: vec0" errors.

### How

- **Single Connection Pool:** `SetMaxOpenConns(1)` + `SetMaxIdleConns(1)` enforce exactly one active DB connection.
- **Extension Loading:** At `db.Init()`, SQLite connection loads vec0 via driver-level `sqliteConn.LoadExtension()` (not SQL `LOAD_EXTENSION`).
- **Vector Table Storage:** All vectors stored in vec0 virtual table with integer rowids (not string IDs). Chunk IDs mapped to SQLite rowids before insert/query.
- **Vector Serialization:** Float32 embedding vectors serialized to JSON strings before binding to DB parameters, since `database/sql` doesn't support slice types directly.

**Architectural Constraints:**
- Never increase `MaxOpenConns` from 1; permanent requirement.
- All vector ops must resolve string chunk IDs → integer rowids first (via `lookupChunkRowID()`).
- All embeddings must be JSON-serialized before DB binding (via `vectorToJSON()`).

**Resource Cleanup:**
- Call `db.Close()` in test cleanup handlers to release connection before temp directory removal (prevents Windows file lock errors).
- On shutdown, connection automatically closed by DB driver.

## 7. Study Queue

[APP_FLOW.md](APP_FLOW.md) owns task ordering, review balancing, and reading selection. [SCHEMA.md](SCHEMA.md) defines persisted queue fields.

### Dashboard Streak Calendar (2026-06-28)

**Monthly Streak Calendar widget** in dashboard sidebar tracks study consistency:

**Implementation:**
- **Database Layer**: `GetCompletedTaskTimes()` in `internal/db/study_queue_repo.go` queries all completed task timestamps
- **Backend Logic**: Unexported `getStreakState(timezoneOffsetMinutes int)` in `app_study.go` computes streaks with timezone alignment and is bundled into `GetDashboardOverview`
- **Frontend**: Calendar widget in `Dashboard.vue` with dynamic month layout, active day highlighting, streak metrics

**Features:**
- Highlights days with completed study tasks (reading, quiz, socratic tutor, review sessions)
- Tracks `current_streak` + `longest_streak`
- Timezone-aware: converts UTC timestamps to local day boundaries
- Glowing fire icon pulses when user completes task today
- Custom tooltip overlays showing activity details on hover

**Dashboard Layout Optimizations:**
- Flashcard Reviews Hero Card: High-priority widget showing due count + overdue deck size
- Action Contexts: "Continue Reading" titles with "Resume" buttons for active readings
- Telemetry Widget Relocation: Profile Study Pacing moved to bottom of main column

### Structured Study Notes & Auto-Generation System

**Deterministic File-Based Notes Architecture:**
- **Storage**: Clean Markdown files organized hierarchically on disk in `dev_data/notes/<Notebook>/<Topic>_<topicID>/` (dev) or `%APPDATA%/Studyloop/notes/` (prod). Falls back to legacy `<Notebook>/<Topic>/` if the legacy folder already exists and the suffixed folder does not.
- **Session Note Granularity**: Notes are keyed to deterministic reading session page ranges (`pages_<start>_<end>.md`) or whole-topic summaries (`chapter_summary.md`), with dedicated nested `assets/` folders for pasted images and diagrams.
- **YAML Frontmatter Metadata**: Files embed standardized frontmatter (`id`, `notebook_id`, `notebook_title`, `topic_id`, `topic_title`, `start_page`, `end_page`, `last_reviewed_at`, `created_at`, `updated_at`).
- **User Annotation Preservation**: When regenerating notes with AI, any user-authored content under `## My Notes` or manual annotations is detected and preserved automatically.
- **Configurable Auto-Notes Generation**:
  - Automatically generates structured study notes on session start and completion when `auto_generate_study_notes` is enabled.
  - **Detail Level Variants**: `briefing` (default: 300–450 words balanced mid-size briefing document), `exec_summary` (150–200 words high-density summary), `concept_card` (180–220 words core mechanism card), `cheatsheet` (120–180 words dense formula/rule bullet points), `feynman` (180–260 words first-principles intuition), `detailed` (500–800 words exhaustive deep dive).
  - **LLM Tier Selector**: Configurable model tier (`fast` vs `heavy`) based on user preferences in `user_settings.notes_model_tier`.
- **Previous Session Recap Flow**:
  - When starting a new reading session, if previous notes exist for the topic/notebook and `show_recap_before_reading` is enabled (default `1`), a `PreviousSessionRecapModal` automatically presents the prior session's high-yield summary.
  - Includes a "Don't show again" toggle and dedicated setting switch to suppress or re-enable the recap modal.

### Rewards, Gamification & Pet Companion System

**Dual-Track Progression & Economy:**
- **XP & Narrative Rank Titles**: Experience points earned from completing reading sessions, passing quizzes, reviewing flashcards, and milestone exams (`user_gamification.total_xp`). Levels scale dynamically, unlocking 9 narrative title tiers (each with sub-tiers `I`–`X`): `The Apprentice`, `The Scholar`, `The Inquisitor`, `The Archivist`, `The Polymath`, `The Grandmaster`, `The Paragon`, `The Luminary`, and `The Mythic Sage`.
- **Study Coins & Rewards Shop**: Earned via daily tasks and loot chests, spendable on cosmetic themes, streak freeze shields (capped at 2 max, rate-limited to 1/week), and companion pet unlocks.
- **Mystery Loot Boxes**: Task completions award tier-based loot boxes (`pending_loot_boxes`: `BRONZE`, `SILVER`, `GOLD`, `MYTHIC`) with drop animations and random distributions of XP, coins, or streak freeze items.
- **Floating Study Pet Companion**:
  - Interactive companion avatar rendered on screen during study sessions (`FloatingPet.vue`, `PetAvatar.vue`).
  - **Pet Sanctuary**: Dedicated sanctuary hub (`PetSanctuaryView.vue`) supporting 3 companion species (`cat` / Mochi, `dog` / Buster, `fox` / Rusty) with customizable unlockable skins and idle/study mood animations.
  - **Mood & Interaction**: Pet reacts dynamically to active study timers, quiz success streaks, and focus milestones.

### Cloud Sync with Stable Identifiers (2026-06-28)

**Cloud sync payload uses stable identifiers** instead of local database IDs for cross-student analytics:

**Changes:**
- **SyncPayload.Logs** now uses `[]SyncLogEntry` with `FileHash` (SHA-256 file hash) + `Filename` (plain filename from `filepath.Base()`) + `PageNumber` fields
- Replaces `[]FSRSReviewLog` with local IDs (`topic_id`, `reference_id`)
- Local `FSRSReviewLog` struct unchanged for internal use
- Server receives stable identifiers for dashboard analytics

**Data Chain for File Identification:**
`review_log.reference_id` → `flashcards.id` (get `source_chunk_id`) → `chunks.id` (get `page_num`) → `notebook_topics.topic_id` (get `notebook_id`) → `notebooks.file_path` (get `filepath.Base()`)

**Delta Sync:**
- `GetReviewLogsSince()` and `GetReviewLogsSinceWithFileInfo()` in `internal/db/flashcard_repo.go` fetch only unsent events (`reviewed_at > since`), with the latter joining chunk and notebook data for `file_hash` and `page_num`
- Eliminates duplicates + provides file hash + page number for cloud sync
- `SetLastSyncedAt()` updates timestamp after successful sync

**Classroom Integration:**
- `classroom_code` field in sync payload for teacher-student association
- [DATA_API.md](DATA_API.md) describes classroom sessions and desktop Clerk authentication.

### Task Lifecycle Semantics

Explicit state transitions:

```
PENDING → ACTIVE (when user opens task)
ACTIVE → RESERVED (when reserved via ReserveTask)
RESERVED → ACTIVE (reverted via RevertTaskReservation or RecoverReservedTasks after unexpected exit)
ACTIVE → COMPLETED (on successful completion)
ACTIVE → SKIPPED (on user bypass)
ACTIVE → FAILED (on quiz generation error)
```

### Study Transitions

[APP_FLOW.md](APP_FLOW.md) describes review balancing, remediation, and quiz generation. [SCHEMA.md](SCHEMA.md) defines the stored statuses and defaults.

### Adaptive Token-Budget Reading Windows

Problem:
Fixed page-count scheduling produced inconsistent workloads because page density varies across textbooks, slides, OCR PDFs, technical content.

Solution:
Scheduler uses token-budget-driven adaptive page windows.

Core flow:
reading minutes
    -> token budget
    -> adaptive page accumulation
    -> page window
    -> token-aware workload estimation

Key behaviors:
- Dense pages -> fewer pages
- Sparse slides -> more pages
- OCR/query failures -> page-based fallback

Constants:
- WordsPerMinute = 200
- TargetSessionWords = 3000
- MinMinutesPerPage = 1.0
- MinutesPerPage = 2.5 (legacy fallback only)

Adaptive Window Logic:
1. Convert reading budget into token budget
2. Incrementally accumulate pages using per-page token counts
3. Stop once accumulated tokens approach target workload
4. **Semantic window extension**: `ensurePendingReadingTaskForNotebookInternal` (`internal/db/study_queue_repo.go`) checks up to `+3` additional pages and absorbs a next page when it has at least `50` words (when known), stays within the word ceiling, and `GetPageBoundaryCosineSimilarityTx >= 0.85`
4. Preserve ClampWindowPages behavior near topic end
5. Fall back to page heuristics if token data unavailable

Estimation Logic:
- Actual task minutes estimated from extracted token counts
- Sparse content uses minimum page floors
- OCR/query failures use legacy page heuristics

Determinism:
- Same chunk data -> same adaptive windows
- No AI/runtime learning
- Pure query-driven scheduling

### Written Assessment and Socratic Rescue

The written assessment supports examiner-only reading synthesis and manual practice. The rescue UI supports the in-app tutor and an external prompt. See [APP_FLOW.md](APP_FLOW.md) for triggers, follow-ups, and queue placement.

### Unified Queue Transition Router
All study queue task transitions and completions are strictly routed through `StudyService.TransitionTask` in `internal/study/queue_transition.go` as the single switchboard:

| Event | Source Task | Target / Result | Pipeline Actions |
| :--- | :--- | :--- | :--- |
| `COMPLETE_READING` | `READING` / `REREAD` | `QUIZ` (Pending) | Generates quiz questions and transitions task |
| `SUBMIT_QUIZ` | `QUIZ` | `QuizResult` | Evaluates attempt, schedules reread/rescue/re-quiz/cards |
| `COMPLETE_FLASHCARDS`| `FLASHCARD_GENERATE` | Terminal | Completes local flashcard generation |
| `COMPLETE_FLASHCARD_REVIEW` | `FLASHCARD_REVIEW` | `COMPLETED` | Verifies zero remaining due cards and completes review session |
| `COMPLETE_SOCRATIC_RESCUE` | `SOCRATIC_REMEDIAL` | `QUIZ` (Re-quiz) | Completes rescue session & inserts follow-up re-quiz |
| `COMPLETE_MILESTONE_EXAM` | `MILESTONE_EXAM` | `COMPLETED` | Finalizes active milestone exam |
| `FAIL_TASK` | Any | `FAILED` | Transactionally marks task status as failed |

### Flashcard Generation and Milestone Exams

See [APP_FLOW.md](APP_FLOW.md) for local flashcard generation and chapter-end milestone eligibility.

### Reading Completion (Trust-Based)

Reading tasks use trust-based completion:

- User decides when reading complete
- Complete Session button stays enabled during active reading task
- StartPage authoritative for opening context
- EndPage informational only
- No enforced page-completion validation
- No surveillance logic, reading timers, or engagement tracking
- Lightweight MVP approach

Reading completion does not measure quality or mastery. Only closes reading task + allows backend to generate follow-up quiz checkpoint.

### Skip Semantics

Explicit terminal states preserve audit trail:

| Status | Meaning | Resurfacing |
|--------|---------|-------------|
| `COMPLETED` | Successfully finished | No |
| `SKIPPED` | User bypassed | Possible (manual retry) |
| `FAILED` | Error/generation failure | Can retry |

Skipped tasks auditable, can resurface if needed. Do NOT silently mark skipped tasks as completed.

### No Proactive Scheduling

- Background indexing and ingestion may run independently of explicit queue transitions scanning for "what's next"
- No autonomous flow engines
- Queue = **only** source of next actions
- Deterministic MVP > premature optimization

## 8. LLM Layer

### What

Minimal provider interface for OpenAI-compatible APIs. **Interactive generation generally waits for the provider response. Embedding indexing, optional prompt compression, and deep PDF extraction can run in the background.** Dual-tier LLM system with Fast + Heavy models.

### Why

- Background indexing, ingestion, chunk compression, and auto-generated study notes may run in background goroutines (e.g., `InitializeReadingSession` / `CompleteReading` in `internal/app/app_study_reading.go`) independently of explicit queue transitions
- No async queue orchestration
- Deterministic MVP > premature optimization
- Cost optimization via model tiering

### How

**Provider presets:**
- Groq (fast, free tier)
- OpenAI (balanced)
- OpenRouter (flexible)
- Custom (user-configured)

**Dual-tier LLM:**
- **Fast**: Quick responses for RAG, explanations, simple tasks
- **Heavy**: Complex reasoning, quiz generation, detailed analysis

**Provider config fields:**
- base_url
- api_key (stored in OS keyring)
- model
- timeout_ms

**Synchronous Flow:**

| Step | Action |
|------|--------|
| 1 | User clicks Complete |
| 2 | Frontend shows loading spinner |
| 3 | Backend calls LLM synchronously |
| 4 | Content returned in response |
| 5 | Task inserted into `study_queue` |

**Interface operations:**
- `generate_answer(prompt)` - RAG responses
- `generate_quiz(topic_context)` - Quiz creation

**Debug Logging (2026-06-26):**
- All LLM calls flow through `Provider.GenerateAnswer()`
- Single debug write at `provider.go:277-279` covers all call sites
- Writes to `dev_data/logs/llm_prompt.log` with timestamp + model name
- Format: `[TIMESTAMP] MODEL_NAME\nPROMPT\n---\n`
- Enables prompt inspection for debugging + optimization

**Non-goals:**
- No LangChain
- No autonomous agents
- No multi-step orchestration framework
- Background work includes retrieval indexing and deep PDF ingestion

## 9. Offline Strategy

### What

Offline-first core with explicit online-only AI operations.

### Why

Users must keep studying even without network access.

### How

**Offline enabled:**
- Reading from `chunks` table
- FSRS review cycles (queue-driven)
- Queue progress tracking

**Online required:**
- Ask AI (RAG + LLM)
- Quiz generation (interactive LLM call)

**Failure mode:**
- Immediate, explicit UI error
- No hidden fallback models
- No synthetic placeholder answers

**Queue Persistence Enables Offline:**
- `study_queue` local SQLite
- Task state survives app restarts
- No runtime-only queues that vanish

## 9.1 Retention Policy

### What

Keep durable learning state, prune transient operational artifacts.

### Why

Preserves learning continuity while controlling local growth.

### How

Retain:
- FSRS card state
- Topic progress
- User-facing summaries

Prune:
- Debug logs
- Intermediate AI outputs
- Temporary retrieval traces

## 10. Queue Router (Thin Task Router)

### What

Queue router = **query-and-route layer**, not flow engine or orchestration system.

### Responsibilities

Router ONLY:
1. **Fetch next pending task** from `study_queue` (deterministic ordering rules)
2. **Mount correct module** based on `task_type`
3. **Pass context** (task ID, notebook ID, topic ID, and task-specific payload) to module
4. **Mark tasks complete** when module signals completion
5. **Insert follow-up tasks** based on explicit completion rules

Generated follow-up quiz tasks may mount immediately after Reader completion if next pending queue item. Router still owns transition; Reader does not.

### What It Does NOT Do

- Manage hidden state machines
- Proactively schedule flows
- Own remediation logic
- Run autonomous pipelines
- Control dual timer engines
- Manage event buses

### Hard Invariant: No Background Queue Mutation

**"No background queue mutation without explicit trigger."**

All queue mutations MUST originate from:
- Explicit user actions (clicking complete, skip)
- Synchronous completion flows (task A completes → task B inserted)

**Prohibited:**
- Daemon loops scanning + modifying queue
- Auto-balancers running on timers
- Hidden startup repair jobs
- Autonomous queue injectors
- Event-driven queue mutation

### Example: Quiz Completion Flow

```
Quiz Module reports score: 60% (below threshold)
→ Queue router marks QUIZ task COMPLETED
→ Queue router inserts REREAD task + other follow-up tasks as needed
→ Dashboard regains ownership + shows next pending task
```

User can complete or skip REREAD task. Queue router does NOT force loops.

---

## 11. Technical Debt Strategy

### Context

Previous architecture review identified `internal/app/app.go` + `notebook_endpoints.go` as potentially oversized coordination files.

### Current State

After cleanup + modularization:
- `internal/app/app.go`: application coordination; entry point is `main.go`
- `notebook_endpoints.go`: ~600-700 lines (acceptable MVP scale)

### Decision

**Do NOT aggressively split further during Sprint 1.**

Extract further only if:
- Duplication increases
- Navigation degrades
- Responsibilities become unclear

**Avoid premature fragmentation.**

### Acceptance Criteria

- Files remain under ~800 lines
- Clear separation of concerns maintained
- No action required unless complexity metrics degrade

---

## 12. Task-to-Page Execution Contract

### What

Dashboard tasks open target pages with context preloaded.

### Why

Guided tutor must convert queue tasks into immediate action.

### How

1. Dashboard queries `study_queue` for next `PENDING` task
2. Task card displays `task_type` + context
3. User clicks task → Router navigates to module
4. Module receives the task ID and relevant notebook, topic, and payload context
5. Module loads content + renders

Reader completion may immediately surface generated Quiz task as next queue item. Dashboard/queue-router handoff, not direct Reader-to-Quiz module route.

**Example:**
- Task: `QUIZ` with a queue task ID
- Click → Quiz module mounts
- Quiz module loads the questions for that queue task
- User completes → Queue router marks complete → Next task appears

## 13. Extension System Runtime (uv-powered)

### What
Optional capabilities (e.g. YouTube audio extraction, advanced scraping) can be added dynamically using Python extensions without modifying core backend code.

### Why
- **Python Ecosystem**: The AI/ML ecosystem moves fast in Python; trying to rewrite all tools in Go is inefficient.
- **Isolating Fragile Dependencies**: Heavy Python dependencies (`yt-dlp`, `edge-tts`) shouldn't pollute the core Go backend.
- **Zero Global Pollution**: By using `uv`, we avoid modifying system-level Python environments and keep all dependencies sandboxed per-extension.

### How
- **Engine**: We use Astral's `uv` executable, bundled alongside our binary or downloaded on demand. `uv` resolves packages incredibly fast (10-100x faster than `pip`).
- **Isolation**: Each Python extension receives its own dedicated virtual environment, stored typically in `%APPDATA%/Studyloop/extensions/<ext_id>/.venv` (Windows) or equivalent.
- **PyArmor Protection**: To protect intellectual property (such as proprietary parsing algorithms), extension Python scripts can be distributed via PyArmor obfuscation, while remaining executable via the standard Python interpreter created by `uv`.
- **Pre-Toggle Verification**: Before enabling an extension in the UI, the Go backend runs a readiness check (smoke test). If `uv` fails to build the virtual environment or dependencies are missing, the UI gracefully blocks the toggle, preventing runtime crashes.
- **Interface**: Wails Go API handles downloading the ZIP manifest, setting up `uv venv`, and delegating input/output to the python entry point. The extension merely prints structured data (or status) to STDOUT.

## 14. Studyloop MCP Server (`cmd/studyloop-mcp/`)

Standalone stdio MCP server (`github.com/modelcontextprotocol/go-sdk/mcp`, server name `"studyloop"`, version `1.0.0`) that exposes the local SQLite study database (`STUDYLOOP_DB_PATH` or `appRuntime.ResolveDBPath()`) to external MCP clients without requiring the desktop GUI.

**Always-registered tools:**
- `get_study_status` — compact snapshot of streak, XP/level, due flashcards, queue counts, next task, 7-day pace, active notebooks, and schedule/goals
- `list_books` — notebooks/books with status, indexing status, priority, and counts
- `list_tasks` — active and/or pending study queue tasks in priority order
- `list_profiles` — non-sensitive study profiles
- `get_study_logs` — recent reading task history and quiz attempts
- `get_due_flashcard_summary` — exact due totals and per-deck breakdown
- `update_study_schedule` — update daily study slots/times, reminders, and targets
- `update_book_priority` — update a notebook's queue priority (1–10)
- `update_book_status` — update a notebook's `study_status` (`active`, `dormant`, `completed`)

**Conditionally registered tool:**
- `search_knowledge` — semantic RAG search over indexed chunks; registered only when `rag_enabled` is true in `user_settings`, `sqlite-vec` is loaded, and `STUDYLOOP_ONNX_MODEL_PATH`, `STUDYLOOP_ONNX_TOKENIZER_PATH`, and `STUDYLOOP_ONNX_RUNTIME_PATH` are configured and loadable.
