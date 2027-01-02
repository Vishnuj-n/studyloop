# AI Tutor Database Schema

## Overview

SQLite = source of truth. Current schema centered on persistent `study_queue`, with content ingestion, quiz generation, FSRS retention, profile management, + user/LLM settings in explicit tables.

Generated from + must stay synchronized with `internal/db/schema.go`. Every `CREATE TABLE IF NOT EXISTS` + `CREATE INDEX IF NOT EXISTS` in `InitSchema()` must have corresponding documented entry below.

## Table Map

| Layer         | Tables                                                                                  |
| ------------- | --------------------------------------------------------------------------------------- |
| Queue         | `study_queue`, `review_task_cards`                                                      |
| Content       | `notebooks`, `topics`, `chunks`, `notebook_topics`, `notebook_chunks`, `topic_progress` |
| Assessment    | `quiz_attempts`, `reread_attempts`, `written_questions`, `written_user_answers`         |
| Retention     | `fsrs_cards`, `fsrs_review_log`, `manual_flashcards`                                    |
| Configuration | `user_settings`, `llm_settings`, `study_profiles`, `custom_task_prompts`, `prompt_notebook_assignments` |
| Gamification  | `user_gamification`, `pending_loot_boxes`                                               |
| Utility       | `internal/utils/hash.go` — `CleanTopicTitle`, `MD5Hex`, `FileSHA256`                    |
| Analytics     | `analytics_events`                                                                      |
| Observability | `runtime_diagnostics`                                                                   |

## Queue Tables

### `study_queue`

Central task table.

| Field          | Type                                | Description                                                 |
| -------------- | ----------------------------------- | ----------------------------------------------------------- |
| `id`           | TEXT PRIMARY KEY                    | Unique task identifier                                      |
| `notebook_id`  | TEXT NOT NULL                       | Parent notebook. FK → `notebooks(id)`                       |
| `topic_id`     | TEXT                                | Optional task context. FK → `topics(id)`                    |
| `task_type`    | TEXT NOT NULL                       | `READING`, `QUIZ`, `REREAD`, `FLASHCARD_REVIEW`, `MILESTONE_EXAM`, `SOCRATIC_REMEDIAL`, `FLASHCARD_GENERATE` |
| `status`       | TEXT NOT NULL                       | `PENDING`, `ACTIVE`, `RESERVED`, `COMPLETED`, `SKIPPED`, `FAILED` |
| `priority`     | INTEGER DEFAULT 0                   | Task priority: higher = higher priority (DESC), matching notebook priority. |
| `created_at`   | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Creation time                                               |
| `activated_at` | TIMESTAMP                           | When task became active                                     |
| `completed_at` | TIMESTAMP                           | When task finished                                          |
| `payload_json` | TEXT                                | Optional task payload                                       |
| `start_page`   | INTEGER                             | Reading start page                                          |
| `end_page`     | INTEGER                             | Reading end page                                            |
| `current_page` | INTEGER                             | Current reading page cursor                                 |

**Note:** `MILESTONE_EXAM` is an aggregate exam task composed from multiple past quiz attempts for a notebook. It does not generate new questions — it reuses questions from completed quiz tasks. `FLASHCARD_GENERATE` tracks local generation retries.

**Foreign keys:** `notebook_id` → `notebooks(id)`, `topic_id` → `topics(id)`.

**Indexes**

```sql
CREATE INDEX idx_study_queue_status_priority_created ON study_queue(status, priority, created_at);
CREATE INDEX idx_study_queue_notebook_status ON study_queue(notebook_id, status);
```

### `review_task_cards`

Links flashcard review task to cards selected for that session.

| Field | Type | Description |
|---|---|---|
| `task_id` | TEXT NOT NULL | FK → `study_queue(id)` ON DELETE CASCADE |
| `card_id` | TEXT NOT NULL | FK → `fsrs_cards(id)` ON DELETE CASCADE |
| `status` | TEXT NOT NULL DEFAULT 'pending' | Per-card session state |

Primary key: `(task_id, card_id)`.

**Indexes**

```sql
CREATE INDEX idx_review_task_cards_task_status ON review_task_cards(task_id, status);
```

## Content Tables

### `notebooks`

Top-level container for uploaded study material.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Notebook identifier |
| `title` | TEXT NOT NULL | Notebook title |
| `file_path` | TEXT NOT NULL | Local file path |
| `file_type` | TEXT DEFAULT 'pdf' | File type |
| `file_hash` | TEXT DEFAULT '' | SHA256/MD5 hash of source file for deduplication & verification |
| `topic_id` | TEXT | Primary topic reference. FK → `topics(id)` |
| `priority` | INTEGER DEFAULT 5 | Notebook priority (1-10): higher = more frequent in queue (DESC). |
| `status` | TEXT DEFAULT 'uploaded' | Notebook status |
| `indexing_status` | TEXT DEFAULT 'PENDING' | Ingestion state |
| `page_count` | INTEGER | Page count if known |
| `chunk_count` | INTEGER DEFAULT 0 | Number of chunks created |
| `syllabus_draft_json` | TEXT | Draft syllabus payload |
| `exam_deadline` | TEXT | Exam date string for deadline tracking |
| `profile_id` | TEXT | Owning study profile. FK → `study_profiles(id)` ON DELETE SET NULL |
| `study_status` | TEXT DEFAULT 'dormant' | Lifecycle state (`dormant`, `active`, `completed`) |
| `extraction_engine` | TEXT DEFAULT 'standard' | Extraction pipeline used (`standard`, `deep_structured`) |
| `preferences_json` | TEXT NOT NULL DEFAULT '{}' | JSON-encoded per-notebook study preferences |
| `uploaded_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Upload time |

**Foreign keys:** `topic_id` → `topics(id)`, `profile_id` → `study_profiles(id)` ON DELETE SET NULL.

### `topics`

Topic or section container.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Topic identifier |
| `title` | TEXT NOT NULL | Topic title |
| `status` | TEXT DEFAULT 'reading' | Topic status |
| `start_page` | INTEGER DEFAULT 0 | Start page |
| `end_page` | INTEGER DEFAULT 0 | End page |
| `current_page_cursor` | INTEGER DEFAULT 0 | Latest reading cursor |
| `external_help_required` | BOOLEAN DEFAULT 0 | Whether topic requires external review after failed rescue |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Creation time |
| `updated_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Update time |

**Indexes**

```sql
CREATE INDEX idx_topics_status_updated_at ON topics(status, updated_at DESC);
CREATE INDEX idx_topics_status_created_at ON topics(status, created_at DESC);
```

### `chunks`

Granular content chunks from source document.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Unique chunk identifier |
| `topic_id` | TEXT NOT NULL | Context topic. FK → `topics(id)` |
| `chunk_text` | TEXT NOT NULL | Text snippet |
| `chunk_hash` | TEXT DEFAULT '' | SHA256 content hash of text for LSM-style embedding deduplication |
| `page_num` | INTEGER DEFAULT 0 | Page number in source document |
| `token_count` | INTEGER DEFAULT 0 | Token count |
| `compressed_text` | TEXT DEFAULT NULL | Cached token-pruned text generated by LLMLingua-2 background compressor |
| `compressed_token_count` | INTEGER DEFAULT 0 | Token count of compressed text |
| `importance_score` | REAL DEFAULT 0 | Relative importance |
| `weakness_score` | REAL DEFAULT 0 | Weakness signal |
| `embedding_ref` | TEXT | Reference used by retrieval code |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Creation time |

**Foreign keys:** `topic_id` → `topics(id)`.

**Indexes**

```sql
CREATE INDEX idx_chunks_topic_page_num ON chunks(topic_id, page_num);
```

### `notebook_topics`

Many-to-many link between notebooks + topics.

| Field | Type | Description |
|---|---|---|
| `notebook_id` | TEXT NOT NULL | FK → `notebooks(id)` ON DELETE CASCADE |
| `topic_id` | TEXT NOT NULL | FK → `topics(id)` ON DELETE CASCADE |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Link creation time |

Primary key: `(notebook_id, topic_id)`.

### `notebook_chunks`

Many-to-many link between notebooks + chunks.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Link row identifier |
| `notebook_id` | TEXT NOT NULL | FK → `notebooks(id)` |
| `chunk_id` | TEXT NOT NULL | FK → `chunks(id)` |
| `page_num` | INTEGER DEFAULT 0 | Source page |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Link creation time |

Unique constraint on `(notebook_id, chunk_id)` enforced by `idx_notebook_chunk_unique`.

**Indexes**

```sql
CREATE UNIQUE INDEX idx_notebook_chunk_unique ON notebook_chunks(notebook_id, chunk_id);
```

### `topic_progress`

Topic-level learning metadata.

| Field | Type | Description |
|---|---|---|
| `topic_id` | TEXT PRIMARY KEY | FK → `topics(id)` |
| `learned_at` | TIMESTAMP | When topic marked learned |
| `last_read_at` | TIMESTAMP | Last read time |
| `mastery_score` | REAL DEFAULT 0 | Topic mastery score |
| `review_enabled` | INTEGER DEFAULT 0 | Whether review enabled |
| `status` | TEXT DEFAULT 'active' | Topic progress lifecycle state |

## Assessment Tables

### `quiz_attempts`

Rollup of completed quiz task.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Attempt identifier |
| `task_id` | TEXT NOT NULL | FK → `study_queue(id)` ON DELETE CASCADE |
| `score` | INTEGER NOT NULL | Final score |
| `passed` | INTEGER NOT NULL | Pass/fail flag |
| `answers_json` | TEXT NOT NULL | Serialized answers |
| `feedback` | TEXT | Attempt-level feedback |
| `reflection_text` | TEXT DEFAULT '' | Optional Feynman reflection in user's own words |
| `reflection_feedback` | TEXT DEFAULT '' | Serialized LLM critique (strengths, gaps, calibration) |
| `completed_at` | INTEGER NOT NULL | Completion timestamp |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Record creation time |

**Indexes**

```sql
CREATE INDEX idx_quiz_attempts_task_completed_at ON quiz_attempts(task_id, completed_at DESC);
```

### `reread_attempts`

Per-topic remediation counter.

| Field | Type | Description |
|---|---|---|
| `topic_id` | TEXT PRIMARY KEY | FK → `topics(id)` ON DELETE CASCADE |
| `attempt_count` | INTEGER NOT NULL DEFAULT 0 | Automatic reread count |
| `last_attempt_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Last update time |

**Indexes**

```sql
CREATE INDEX idx_reread_attempts_last_attempt_at ON reread_attempts(last_attempt_at DESC);
```

### `written_questions`

Written-response prompts.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Prompt identifier |
| `topic_id` | TEXT NOT NULL | FK → `topics(id)` ON DELETE CASCADE |
| `prompt` | TEXT NOT NULL | Written prompt |
| `source_chunk_id` | TEXT | FK → `chunks(id)` ON DELETE SET NULL |
| `source_heading` | TEXT | Source heading |
| `source_page_start` | INTEGER DEFAULT 0 | Source start page |
| `source_page_end` | INTEGER DEFAULT 0 | Source end page |
| `llm_model` | TEXT | Model used for generation |
| `prompt_version` | TEXT | Prompt version |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Creation time |
| `updated_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Update time |

**Indexes**

```sql
CREATE INDEX idx_written_questions_topic_created_at ON written_questions(topic_id, created_at DESC);
```

### `written_user_answers`

Submitted written responses.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Answer identifier |
| `written_question_id` | TEXT NOT NULL | FK → `written_questions(id)` ON DELETE CASCADE |
| `user_answer` | TEXT NOT NULL | Answer text |
| `score` | INTEGER NOT NULL | Evaluation score |
| `attempt_type` | TEXT NOT NULL DEFAULT 'initial' | Attempt classification (`initial` = unassisted, `follow_up` = assisted) |
| `initial_score` | INTEGER | Unassisted initial score preserved separately on follow-up rows |
| `feedback` | TEXT | Feedback text |
| `source_heading` | TEXT | Source heading |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Submission time |

## Retention Tables

### `fsrs_cards`

Flashcards with FSRS state.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Card identifier |
| `topic_id` | TEXT NOT NULL | FK → `topics(id)` ON DELETE CASCADE |
| `source_chunk_id` | TEXT | FK → `chunks(id)` ON DELETE SET NULL |
| `prompt` | TEXT NOT NULL | Card front |
| `answer` | TEXT NOT NULL | Card back |
| `state_json` | TEXT | FSRS state payload |
| `due_at` | INTEGER | Next due timestamp |
| `suspended` | BOOLEAN DEFAULT 0 | Whether card suspended |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Creation time |
| `updated_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Update time |

**Indexes**

```sql
CREATE UNIQUE INDEX idx_fsrs_cards_topic_prompt ON fsrs_cards(topic_id, prompt);
CREATE INDEX idx_fsrs_cards_suspended_due_at ON fsrs_cards(suspended, due_at);
```

**Initial State:**
- Generated flashcards (`GenerateFSRSCardsForTopic`) start in New state (`StateCode: 0`, `Stability: 0.0`, `Difficulty: 0.0`) with an initial `due_at` offset of 1 day (24 hours) so FSRS calibrates difficulty on first review.
- Anki imports (`internal/app/app_anki.go`) preserve imported state/history when available (promoting `StateCode: 0` to `2` when `Reps > 0`); otherwise they initialize in Review state (`StateCode: 2`, `Stability: 2.0`, `Difficulty: 5.0`, `Reps: 0`, `Lapses: 0`) with staggered `due_at` offsets.
- FSRS calculates subsequent review intervals based on user ratings in active flashcard review sessions.

### `fsrs_review_log`

Immutable review log for flashcards.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Log identifier |
| `topic_id` | TEXT NOT NULL | FK → `topics(id)` ON DELETE CASCADE |
| `activity_type` | TEXT NOT NULL | Review activity type |
| `reference_id` | TEXT NOT NULL | Activity reference |
| `reviewed_at` | INTEGER NOT NULL | Review timestamp |
| `rating` | INTEGER NOT NULL | Review rating |
| `scheduled_days` | INTEGER NOT NULL | Scheduled interval |
| `state_before_json` | TEXT NOT NULL | State before review |
| `state_after_json` | TEXT NOT NULL | State after review |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Record creation time |

**Indexes**

```sql
CREATE INDEX idx_fsrs_review_log_activity_ref_reviewed_at ON fsrs_review_log(activity_type, reference_id, reviewed_at DESC);
CREATE INDEX idx_fsrs_review_log_topic_reviewed_at ON fsrs_review_log(topic_id, reviewed_at DESC);
```

### `manual_flashcards`

User-created manual flashcards.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Card identifier |
| `notebook_id` | TEXT NOT NULL | FK → `notebooks(id)` ON DELETE CASCADE |
| `prompt` | TEXT NOT NULL | Card front |
| `answer` | TEXT NOT NULL | Card back |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Creation time |

**Indexes**

```sql
CREATE INDEX idx_manual_flashcards_notebook_id ON manual_flashcards(notebook_id);
```

## Configuration Tables

### `user_settings`

Singleton table for global preferences.

| Field | Type | Description |
|---|---|---|
| `id` | INTEGER PRIMARY KEY CHECK (id = 1) | Singleton row key |
| `max_flashcards_per_session` | INTEGER NOT NULL DEFAULT 30 | Max flashcards per session |
| `study_start_time` | TEXT DEFAULT '17:00' | Study window start time (HH:MM format) |
| `study_end_time` | TEXT DEFAULT '18:00' | Study window end time (HH:MM format) |
| `study_slots_json` | TEXT DEFAULT '[]' | JSON list of custom scheduled study time slots |
| `reminders_enabled` | BOOLEAN DEFAULT 1 | Whether study reminders enabled |
| `show_reward_notifications` | BOOLEAN DEFAULT 1 | Whether reward popups & toasts are shown upon task completion |
| `ask_profile_on_startup` | BOOLEAN DEFAULT 1 | Whether "Who is studying?" profile picker prompt appears on app launch when $\ge 2$ profiles exist |
| `active_profile_id` | TEXT | Active study profile. FK → `study_profiles(id)` ON DELETE SET NULL |
| `cloud_sync_url` | TEXT DEFAULT '' | Remote sync endpoint URL |
| `cloud_api_token` | TEXT DEFAULT '' | Remote sync auth token |
| `theme` | TEXT DEFAULT 'dark-gruvbox' | UI theme selector |
| `rag_enabled` | BOOLEAN DEFAULT 0 | Master RAG toggle |
| `rag_notebook_chapter` | BOOLEAN DEFAULT 1 | RAG over notebook chapters |
| `rag_entire_notebook` | BOOLEAN DEFAULT 1 | RAG over entire notebook |
| `rag_queue_study` | BOOLEAN DEFAULT 1 | RAG over queued study content |
| `default_remedial_strategy` | TEXT DEFAULT 'FAST' | User preference for quiz failure handling (`CLASSIC` or `FAST`) |
| `classroom_code` | TEXT DEFAULT '' | Classroom code for teacher-student association in cloud sync |
| `student_username` | TEXT DEFAULT '' | Student username for cloud sync authentication |
| `last_synced_at` | INTEGER DEFAULT 0 | Timestamp of last successful cloud sync |
| `target_session_words` | INTEGER NOT NULL DEFAULT 3000 | Target word count per reading session |
| `min_session_words` | INTEGER NOT NULL DEFAULT 0 | Minimum word count per reading session (0 = auto) |
| `max_active_notebooks` | INTEGER NOT NULL DEFAULT 4 | Maximum active textbooks/decks per profile simultaneously (0 = unlimited) |
| `quiz_question_count` | INTEGER NOT NULL DEFAULT 8 | Target number of questions generated per quiz attempt (3–15) |
| `quiz_passing_score` | INTEGER NOT NULL DEFAULT 70 | Minimum percentage score required to pass topic quizzes (50–100%) |
| `tutor_style` | TEXT NOT NULL DEFAULT 'socratic' | AI remedial tutor tone/style (`socratic`, `direct`, `detailed`) |
| `analytics_enabled` | BOOLEAN DEFAULT 0 | Opt-in anonymous telemetry toggle |
| `anonymous_user_id` | TEXT DEFAULT '' | Anonymous telemetry user identifier |
| `llm_prompt_logging` | BOOLEAN DEFAULT 0 | Whether raw LLM prompt inputs and model parameters are logged to `logs/llm_prompt.log` |
| `log_level` | TEXT NOT NULL DEFAULT 'INFO' | Active diagnostic logging threshold (`DEBUG`, `INFO`, `WARN`, `ERROR`) |
| `prompt_compression_mode` | TEXT NOT NULL DEFAULT 'OVER_LIMIT' | Background prompt compression mode (`OVER_LIMIT`, `ALWAYS`, `DISABLED`) |
| `prompt_compression_rate` | REAL NOT NULL DEFAULT 0.80 | Compression rate / preserved token retention factor (0.1 to 1.0) |
| `preferred_language` | TEXT NOT NULL DEFAULT 'english' | User preferred study language for AI responses and task instructions |
| `auto_generate_study_notes` | BOOLEAN DEFAULT 0 | Automatic post-compression study note generation toggle |
| `notes_detail_level` | TEXT NOT NULL DEFAULT 'briefing' | Summary format variant (`briefing`, `exec_summary`, `concept_card`, `cheatsheet`, `feynman`, `detailed`) |
| `notes_model_tier` | TEXT NOT NULL DEFAULT 'fast' | LLM performance tier used for study notes generation (`fast` or `heavy`) |
| `show_recap_before_reading` | BOOLEAN DEFAULT 1 | Whether previous session notes recap modal automatically pops up before reading |
| `quiz_synthesis_mode` | TEXT NOT NULL DEFAULT 'quiz_only' | Quiz synthesis mode |
| `rate_limit_strategy` | TEXT NOT NULL DEFAULT 'STANDARD' | Rate limit fallback strategy (`STANDARD` or `PACED`) |
| `extension_settings` | TEXT DEFAULT '{}' | JSON string persisting user-configured extension preferences |
| `session_cache_json` | TEXT DEFAULT '' | HMAC-signed session cache blob for resilient auth restoration across updates |
| `updated_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Last update time |

**Foreign keys:** `active_profile_id` → `study_profiles(id)` ON DELETE SET NULL.

**Bootstrap:** Single row with default settings `(id=1, max_flashcards_per_session=30, study_start_time='17:00', study_end_time='18:00', reminders_enabled=1)` inserted on initial schema creation.

### `analytics_events`

| Field | Type | Description |
|---|---|---|
| `id` | INTEGER PRIMARY KEY AUTOINCREMENT | Event identifier |
| `event_type` | TEXT NOT NULL | Type of event (e.g. 'task_completed') |
| `file_hash` | TEXT DEFAULT '' | SHA256/MD5 of source material related to the event |
| `page_number` | INTEGER DEFAULT 0 | Page context when event occurred |
| `metadata` | TEXT DEFAULT '' | Additional metadata context |
| `synced` | BOOLEAN DEFAULT 0 | Cloud telemetry sync status flag |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Record creation time |

**Indexes**

```sql
CREATE INDEX idx_analytics_events_synced ON analytics_events(synced);
```

### `llm_settings`

LLM provider config per performance tier.

| Field | Type | Description |
|---|---|---|
| `tier` | TEXT PRIMARY KEY CHECK (tier IN ('fast', 'heavy')) | Performance tier identifier |
| `provider` | TEXT NOT NULL DEFAULT 'groq' | Provider name (e.g. `groq`, `openai`) |
| `base_url` | TEXT NOT NULL DEFAULT '' | API base URL |
| `model` | TEXT NOT NULL DEFAULT '' | Model identifier string |
| `timeout_ms` | INTEGER NOT NULL DEFAULT 30000 | Request timeout in milliseconds |
| `max_input_tokens` | INTEGER NOT NULL DEFAULT 4000 | Maximum input context token budget |
| `max_output_tokens` | INTEGER NOT NULL DEFAULT 2500 | Maximum output generation token limit |
| `api_key_source` | TEXT NOT NULL DEFAULT 'keyring' | Key storage backend |
| `has_api_key` | BOOLEAN DEFAULT 0 | Whether API key configured |
| `updated_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Last update time |

**Bootstrap:** Two rows inserted on initial schema creation (with `max_input_tokens=4000, max_output_tokens=2500`; legacy rows with `max_output_tokens=1000` are migrated to `2500` in `internal/db/migrations.go`):

```
('fast',  'groq', 'https://api.groq.com/openai/v1', 'openai/gpt-oss-120b', 60000, 4000, 2500, 'keyring', 0)
('heavy', 'groq', 'https://api.groq.com/openai/v1', 'openai/gpt-oss-120b', 90000, 4000, 2500, 'keyring', 0)
```

> **Note:** In `internal/db/settings_repo.go`, `defaultLLMTier()` and `normalizeLLMTierSettings()` currently still default missing/zero `MaxOutputTokens` to `1000` (diverging from the SQLite schema/migration default of `2500`).

### `custom_task_prompts`

Custom user-defined and system prompt templates across study workflows.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Unique prompt variant identifier |
| `category` | TEXT NOT NULL | Prompt workflow category (`notes`, `quiz`, `flashcard`, `tutor_duck`, `simplify`, `reader_qa`) |
| `name` | TEXT NOT NULL | Human-readable variant name |
| `template` | TEXT NOT NULL | Raw prompt template containing placeholder variables |
| `is_active` | BOOLEAN NOT NULL DEFAULT 0 | Whether variant is active globally for its category |
| `is_system` | BOOLEAN NOT NULL DEFAULT 0 | 1 if immutable/seeded system default prompt, 0 if user created |
| `created_at` | INTEGER NOT NULL | Unix epoch creation timestamp |
| `updated_at` | INTEGER NOT NULL | Unix epoch last update timestamp |

**Indexes:**
```sql
CREATE INDEX idx_custom_task_prompts_category ON custom_task_prompts(category);
```

### `prompt_notebook_assignments`

Scoped overrides mapping notebooks (books) to specific prompt variants.

| Field | Type | Description |
|---|---|---|
| `notebook_id` | TEXT NOT NULL | Target notebook identifier |
| `category` | TEXT NOT NULL | Prompt workflow category |
| `variant_id` | TEXT NOT NULL | Prompt variant identifier |
| `updated_at` | INTEGER NOT NULL | Unix epoch assignment update timestamp |

**Primary key:** `(notebook_id, category)`

**Indexes:**
```sql
CREATE INDEX idx_prompt_notebook_assignments_category ON prompt_notebook_assignments(category);
```

### `study_profiles`

Named study profiles with deadline tracking and profile-scoped study parameters. Referenced by `user_settings.active_profile_id` + `notebooks.profile_id`.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Profile identifier |
| `name` | TEXT NOT NULL | Human-readable profile name |
| `deadline_at` | INTEGER NOT NULL | Unix timestamp of target deadline |
| `classroom_code` | TEXT DEFAULT '' | Classroom code associated with profile |
| `student_username` | TEXT DEFAULT '' | Student username associated with profile |
| `cloud_api_token` | TEXT DEFAULT '' | Cloud authentication token associated with profile |
| `pomo_duration_sec` | INTEGER NOT NULL DEFAULT 1500 | Focus session length in seconds (e.g. 25 min) |
| `pomo_break_sec` | INTEGER NOT NULL DEFAULT 300 | Break session length in seconds (e.g. 5 min) |
| `pomo_music_path` | TEXT DEFAULT '' | Focus audio track path or lo-fi folder path |
| `pomo_shuffle` | BOOLEAN DEFAULT 0 | Whether to shuffle folder playback |
| `target_session_words` | INTEGER DEFAULT NULL | Reading session target word budget (null = inherit global) |
| `min_session_words` | INTEGER DEFAULT NULL | Reading session min word budget (null = inherit global) |
| `theme` | TEXT DEFAULT '' | Profile visual theme (empty = inherit global) |
| `max_flashcards_per_session` | INTEGER DEFAULT NULL | Review volume per session (null = inherit global) |
| `max_active_notebooks` | INTEGER DEFAULT NULL | Concurrent active decks/books (null = inherit global) |
| `default_remedial_strategy` | TEXT DEFAULT '' | Remedial strategy `FAST` or `CLASSIC` (empty = inherit global) |
| `quiz_question_count` | INTEGER DEFAULT NULL | Target questions per quiz (null = inherit global) |
| `quiz_passing_score` | INTEGER DEFAULT NULL | Passing score percentage (null = inherit global) |
| `tutor_style` | TEXT DEFAULT '' | Pedagogical persona style (empty = inherit global) |
| `inherited_flashcard_profile_ids_json` | TEXT DEFAULT '[]' | JSON list of other profile IDs whose due flashcards are inherited into this profile's daily review queue |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Creation time |

**Referenced by:** `user_settings.active_profile_id` (FK → `id` ON DELETE SET NULL), `notebooks.profile_id` (FK → `id` ON DELETE SET NULL).

## Gamification Tables

### `user_gamification`

Singleton table (user_id = 1) tracking XP, coins, narrative titles, streak freezes, and unlocked cosmetics.

| Field | Type | Description |
|---|---|---|
| `user_id` | INTEGER PRIMARY KEY CHECK (user_id = 1) | User identifier |
| `total_xp` | INTEGER NOT NULL DEFAULT 0 | Cumulative earned experience points |
| `coins` | INTEGER NOT NULL DEFAULT 0 | Spendable study coins balance |
| `current_title` | TEXT NOT NULL DEFAULT 'The Apprentice' | Current narrative rank title |
| `streak_freezes_owned` | INTEGER NOT NULL DEFAULT 1 | Available streak freeze shields (capped at 2 max) |
| `last_freeze_purchased_at` | INTEGER NOT NULL DEFAULT 0 | Unix timestamp of last streak freeze purchase (rate limit 1/week) |
| `frozen_dates_json` | TEXT NOT NULL DEFAULT '[]' | JSON array of dates protected by streak freeze (YYYY-MM-DD) |
| `unlocked_cosmetics_json` | TEXT NOT NULL DEFAULT '["dark-gruvbox", "light-classic"]' | JSON list of unlocked cosmetics |
| `stats_json` | TEXT NOT NULL DEFAULT '{}' | JSON map of incremental study achievement stats |
| `updated_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Last update timestamp |

### `pending_loot_boxes`

Unopened or opened mystery chests awarded upon task completion.

| Field | Type | Description |
|---|---|---|
| `id` | TEXT PRIMARY KEY | Unique loot box identifier |
| `task_id` | TEXT NOT NULL | Source study queue task ID |
| `box_tier` | TEXT NOT NULL | Tier: `BRONZE`, `SILVER`, `GOLD`, `MYTHIC` |
| `reward_type` | TEXT NOT NULL | Reward type: `XP`, `COINS`, `STREAK_FREEZE` |
| `reward_amount` | INTEGER NOT NULL | Quantity awarded upon opening |
| `opened` | BOOLEAN NOT NULL DEFAULT 0 | 0 = unopened / pending, 1 = claimed |
| `created_at` | TIMESTAMP DEFAULT CURRENT_TIMESTAMP | Creation timestamp |

**Indexes:**
```sql
CREATE INDEX idx_pending_loot_boxes_opened ON pending_loot_boxes(opened, created_at DESC);
```

## Key Relationships

### Foreign Key Graph

| Source Table | Source Column(s) | Target Table | Cascade Behavior |
|---|---|---|---|
| `study_queue` | `notebook_id` | `notebooks(id)` | None |
| `study_queue` | `topic_id` | `topics(id)` | None |
| `review_task_cards` | `task_id` | `study_queue(id)` | ON DELETE CASCADE |
| `review_task_cards` | `card_id` | `fsrs_cards(id)` | ON DELETE CASCADE |
| `chunks` | `topic_id` | `topics(id)` | None |
| `topic_progress` | `topic_id` | `topics(id)` | None (implicit) |
| `quiz_attempts` | `task_id` | `study_queue(id)` | ON DELETE CASCADE |
| `reread_attempts` | `topic_id` | `topics(id)` | ON DELETE CASCADE |
| `written_questions` | `topic_id` | `topics(id)` | ON DELETE CASCADE |
| `written_questions` | `source_chunk_id` | `chunks(id)` | ON DELETE SET NULL |
| `written_user_answers` | `written_question_id` | `written_questions(id)` | ON DELETE CASCADE |
| `notebooks` | `topic_id` | `topics(id)` | None |
| `notebooks` | `profile_id` | `study_profiles(id)` | ON DELETE SET NULL |
| `notebook_topics` | `notebook_id` | `notebooks(id)` | ON DELETE CASCADE |
| `notebook_topics` | `topic_id` | `topics(id)` | ON DELETE CASCADE |
| `notebook_chunks` | `notebook_id` | `notebooks(id)` | None |
| `notebook_chunks` | `chunk_id` | `chunks(id)` | None |
| `fsrs_cards` | `topic_id` | `topics(id)` | ON DELETE CASCADE |
| `fsrs_cards` | `source_chunk_id` | `chunks(id)` | ON DELETE SET NULL |
| `fsrs_review_log` | `topic_id` | `topics(id)` | ON DELETE CASCADE |
| `manual_flashcards` | `notebook_id` | `notebooks(id)` | ON DELETE CASCADE |
| `user_settings` | `active_profile_id` | `study_profiles(id)` | ON DELETE SET NULL |

### Semantic Relationships

- `notebooks` → `topics` through `notebook_topics` (M:N).
- `notebooks` → `chunks` through `notebook_chunks` (M:N).
- `topics` own `chunks`, `written_questions`, `fsrs_cards`, `fsrs_review_log` rows.
- `written_questions` + `fsrs_cards` can optionally reference specific `chunk` for source context.
- `quiz_attempts` records outcome of `study_queue` QUIZ task.
- `review_task_cards` binds `FLASHCARD_REVIEW` queue task to exact cards reviewed in session.
- `topic_progress` stores per-topic learning metadata (mastery, last read, review toggle).
- `study_profiles` own `notebooks` (via `profile_id`) + selected as active profile in `user_settings`.
- `llm_settings` referenced by application code at runtime to configure model providers per tier.

### `runtime_diagnostics`

Persisted runtime observability records (deduplicated recurring errors, warnings, failed Wails3 RPC calls, and critical flow/DB-write audit events). Capped to 500 issue rows and 300 flow audit rows.

| Field | Type | Description |
|---|---|---|
| `fingerprint` | TEXT PRIMARY KEY | Normalized SHA-256 prefix for deduplicating recurring issues |
| `kind` | TEXT NOT NULL DEFAULT 'error' | `error`, `warning`, `rpc_error`, or `flow_audit` |
| `level` | TEXT NOT NULL DEFAULT 'ERROR' | `INFO`, `WARN`, or `ERROR` |
| `source` | TEXT NOT NULL DEFAULT 'backend' | `backend`, `frontend`, `rpc`, `queue`, `rag`, or `db_audit` |
| `component` | TEXT NOT NULL DEFAULT '' | Subsystem, method, or flow identifier |
| `message` | TEXT NOT NULL | Error or audit summary message |
| `sample_details` | TEXT NOT NULL DEFAULT '' | Latest stack trace or contextual payload (truncated to 4 KB) |
| `count` | INTEGER NOT NULL DEFAULT 1 | Number of occurrences matching this fingerprint |
| `first_seen_at` | INTEGER NOT NULL | Unix timestamp (ms) of first occurrence |
| `last_seen_at` | INTEGER NOT NULL | Unix timestamp (ms) of most recent occurrence |
| `resolved` | INTEGER NOT NULL DEFAULT 0 | `0` = active, `1` = resolved (auto-resets to `0` if it recurs) |

**Indexes**

```sql
CREATE INDEX idx_runtime_diagnostics_kind_last_seen ON runtime_diagnostics(kind, resolved, last_seen_at DESC);
```

## Legacy Terms Removed From Current Schema

Live schema no longer uses legacy table names. Mapping (old → current):

- `blocks` → `chunks` (granular content chunks)
- `quiz_sets` → dynamically generated questions (stored in task payload JSON)
- `sources` → `notebooks` (source documents stored in `notebooks` + linked via `notebook_chunks` / `notebook_topics`)
- `app_config` → `user_settings` (singleton configuration stored in `user_settings`)
- `block_vectors` → embeddings managed by RAG embedding store; `chunks.embedding_ref` holds references to external/vector storage

These mappings documentation-only: code + live schema already use current table names. Before removing any legacy migration scripts or external references, verify no external systems (backups, ETL jobs, CI scripts) still depend on legacy names.

## Data Flow Summary

1. Ingestion creates `notebooks`, `topics`, `chunks`.
2. Study work queued through `study_queue`.
3. Quiz generation uses `written_questions` + inline payload quiz questions; answers/attempts land in `quiz_attempts` + `written_user_answers`.
4. Quiz completion rolled up in `quiz_attempts`, with `reread_attempts` tracking repeated remediation. After 1 failed reread, `SOCRATIC_REMEDIAL` rescue task inserted.
5. Socratic rescue uses `external_help_required` flag on `topics` to prevent infinite rescue cycles.
6. Long-term retention handled by `fsrs_cards`, `fsrs_review_log`, `manual_flashcards`.
7. Local generation retries use `FLASHCARD_GENERATE`. See [APP_FLOW.md](APP_FLOW.md#4b-flashcard-generation-retry).
8. Session-specific review mappings live in `review_task_cards`, canonical reading position lives in `topics.current_page_cursor`.

## Queue and configuration notes

`study_queue` is the persisted task record. Queue task IDs identify rows in `study_queue`. Content chunks have their own IDs in `chunks`. Task-specific references and generation data live in `payload_json`. See [DATA_API](DATA_API.md) for contracts and [APP_FLOW](APP_FLOW.md) for progression.

The `user_settings` defaults include `default_remedial_strategy = FAST` and `quiz_synthesis_mode = quiz_only`. Settings are persisted in SQLite.
