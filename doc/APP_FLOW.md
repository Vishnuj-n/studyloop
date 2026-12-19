# AI Tutor App Flow

**Legacy note:** `blocks` → `chunks`. API still uses `block_id`. See `doc/SCHEMA.md`.

Queue-driven progression is deterministic. Manual entry points also supported. Both use SQLite as source of truth.

**Canonical flow:** Dashboard → Reader → Quiz → Dashboard

---

## 1. Queue Loop (Primary Flow)

```
Dashboard fetches next PENDING task
→ User clicks → status ACTIVE
→ Mount correct module
→ User completes/skips
→ Mark COMPLETED/SKIPPED/FAILED
→ Insert follow-up tasks
→ Repeat
```

**Multi-Notebook Priority:** Notebooks have `priority INTEGER DEFAULT 5` (1-10). Higher = more frequent. This is a deterministic bias, not adaptive scheduling.

**Queue Ordering:**

| Order | Task Type |
|-------|-----------|
| 7 | `FLASHCARD_GENERATE` |
| 6 | `SOCRATIC_REMEDIAL` |
| 5 | `FLASHCARD_REVIEW` |
| 4 | `REREAD` |
| 3 | `QUIZ` |
| 2 | `MILESTONE_EXAM` |
| 1 | `READING` |
| 0 | `EXAMINER` |

Then apply notebook priority bias within each tier.

**How:**
1. Dashboard queries `study_queue` for next PENDING task
2. User clicks → status ACTIVE, `activated_at` set
3. Router opens module with context
4. Module renders content from `task_type` + `block_id`
5. User completes → `CompleteTask(taskID, result)`
6. Backend marks status, inserts follow-ups
7. Dashboard refreshes

**Task Lifecycle:**
```
PENDING → ACTIVE → COMPLETED
           ↓
        SKIPPED / FAILED
```

Crash recovery: ACTIVE tasks > 30 min revert to PENDING on startup.

---

## 2. Ingestion Pipeline

### Standard & Deep PDF Ingestion
Document upload → Chapter selection → Sliding window / Markdown chunking → READING tasks inserted

1. **PDF Upload:** Standard (pdfcpu) or Deep Structured (`fast_pdf` / PyMuPDF4LLM into Markdown).
2. **Chapter Selection:** User reviews/prunes chapters (or uses AI chapter cleanup with bookmark fallback).
3. **Chunking:** 2500-word reading sessions, 500-word embedding chunks, deterministic headings & table preservation.
4. **Queue Seeding:** `READING` tasks inserted into `study_queue` (one per session chunk).

### YouTube Video Ingestion
YouTube URL/ID input → `yt-dlp` extraction → Chapter mapping → Embedded video reader & transcripts

1. **URL Input:** User pastes video link or ID.
2. **Extraction:** Python `youtube` extension fetches metadata, duration, timestamped chapters, and subtitles/transcripts.
3. **Chapter Normalization:** Chapters mapped 1:1 into canonical `ExtractedDocument` sections with time bounds `(MM:SS - MM:SS)`.
4. **Study & Playback:** Renders via dedicated `YouTubeReader.vue` with embedded player, segment timestamps, offline video support, and downstream Quiz/Flashcard task generation.

---

## 3. Reading Flow

Reading completion → Backend generates QUIZ task

**Trust-based:** User decides when done. Complete Session button always enabled. No page-completion validation. No timers or tracking.

1. User clicks Complete Session
2. Frontend shows loading spinner
3. Backend calls LLM synchronously
4. Reading closes reading task only (not mastery signal)
5. Backend inserts + activates QUIZ task
6. Dashboard surfaces quiz as next task

**Quiz Generation States:** `GENERATING` → `READY` or `FAILED`

Reader does not route to Quiz. Only generated follow-up quiz tasks transition through queue.

---

## 4. Quiz Flow & Remediation

**Pass:**
```
QUIZ → COMPLETED
→ Insert FLASHCARD_REVIEW or move to next task
→ Dashboard shows next
```

**Fail (below threshold):**

Depends on `default_remedial_strategy`:

**Classic (default):**
```
QUIZ → COMPLETED → Insert REREAD task (if under max attempts)
→ Generate AI feedback → Dashboard shows REREAD
```

**Fast (direct rescue):**
```
QUIZ → COMPLETED → Skip REREAD, insert SOCRATIC_REMEDIAL directly
→ Delete FSRS flashcards → Dashboard shows Concept Rescue
```

User can complete or skip REREAD. No forced loops.

---

## 4a. Socratic Rescue (2-Strike)

**Strike 1 (quiz fail):**
```
QUIZ → COMPLETED → Insert REREAD (if reread_attempt ≤ max)
→ Dashboard shows REREAD
```

**Strike 2 (quiz fail again):**
```
QUIZ → COMPLETED → Insert SOCRATIC_REMEDIAL (blocks queue)
→ Delete FSRS flashcards → Dashboard shows Concept Rescue
```

**Rescue session:**
1. Student opens SocraticRescue page → source text + Socratic prompt
2. Option A: In-app Socratic tutor (interactive chat)
3. Option B: Copy prompt to external LLM
4. Clicks "I've Completed the Session"
5. SOCRATIC_REMEDIAL → COMPLETED, fresh QUIZ task inserted

**Re-quiz:** Pass → flashcards generated, topic mastered. Fail → `external_help_required` flag set, queue unblocks.

Key behaviors: SOCRATIC_REMEDIAL blocks queue, single rescue cycle only, no flashcards for failed concepts, `external_help_required` prevents further rescue.

---

## 4b. FLASHCARD_GENERATE (Cloud Sync Recovery)

On sync failure after retries → `FLASHCARD_GENERATE` task inserted (priority tier 7). Resolved when sync succeeds. Prevents data loss.

---

## 5. Flashcards & FSRS

**FSRS = scheduling algorithm only** for long-term retention. Quizzes do NOT update FSRS state.

**One `FLASHCARD_REVIEW` task = one review session per block** (not per flashcard). Prevents queue explosion.

1. Reviews become due (per FSRS) → `FLASHCARD_REVIEW` task inserted
2. Dashboard fetches review task
3. User reviews all due cards in block
4. FSRS calculates next interval
5. New task scheduled for future due date

---

## 6. Milestone Exam

Aggregate exam from past quiz attempts for a chapter. Triggered at chapter completion:
- **Chapter Completion Trigger**: When a learner completes the final quiz of a chapter (`task.EndPage >= topic.EndPage`) and there are $\ge 3$ passed quizzes for that chapter.

**Flow:**
1. After quiz completion and flashcard generation, backend checks if the quiz completed the chapter (`task.EndPage >= topic.EndPage`).
2. If unexamined passed quizzes for the chapter $\ge 3$ → `MILESTONE_EXAM` task inserted with compact correctness flags. If $< 3$, no milestone exam is generated and the learner progresses to the next chapter.
3. Milestone exam reuses questions from unexamined quiz attempts (no new LLM generation).
4. User completes the aggregate exam → score evaluated and telemetry (`milestone_exam_complete`) tracked.
5. Pass → rewards awarded and queue progression continues.

**Key behaviors:**
- Minimum volume guard ($\ge 3$ passed quizzes) prevents redundant milestone exams for micro-chapters.
- Reuses existing quiz questions (no LLM call for generation).
- Deduplicates: prevents duplicate milestone exams for same quiz attempt.
- Priority tier 2 (between QUIZ at tier 3 and READING at tier 1).
- Skips corrupt quiz attempts gracefully.

---

## 6a. Examiner Mode

Written free-recall assessment (`frontend/src/pages/WrittenAssessment.vue`) supporting both **End-of-Reading Recall** (`quiz_synthesis_mode = examiner_only`) and **on-demand** practice (lowest queue priority, tier 0, when manually queued).

- **Question Mode toggle:** `AI Custom` (LLM-generated from page range) or `Simple` (instant non-AI recall prompt), persisted locally in `examiner_prompt_mode`.
- **Scoring:** Initial score (`1–10`) is scaled to percent (`score × 10`), returning concise feedback (`What was done well`, `What you missed`, and collapsible `Expected Answer`). Pass/fail and rewards always use this score (no separate follow-up probe; **Concept Rescue** / **Reread** handles remediation).
- **Pass (≥ passing score):** Learner clicks **Generate Flashcards & Continue** → flashcards created, task marked `COMPLETED`, returns to Dashboard.
- **Fail (< passing score):** Uses the same `planRemediation()` logic as Quiz:
  - **Classic:** inserts `REREAD` task first; failing again triggers `SOCRATIC_REMEDIAL` (Concept Rescue).
  - **Fast:** skips `REREAD` and inserts `SOCRATIC_REMEDIAL` directly.

---

## 6b. Dashboard Streak Calendar

Monthly calendar widget tracks study consistency. Timezone-aware, highlights active days, shows current/longest streak, fire icon pulses on today's completion.

---

## 6c. Cloud Sync

Stable SHA-256 file hashes + page numbers replace local IDs for cross-student analytics. Delta sync (only unsent logs). `classroom_code` for teacher-student association.

---

## 6d. Structured Study Notes & Session Recap Flow

1. **Pre-Reading Session Recap**:
   - When a user enters a reading session from the queue or notebook list, `show_recap_before_reading` is checked.
   - If enabled and prior session notes exist, `PreviousSessionRecapModal` renders the prior session's high-yield summary before diving into new material.
   - Users can proceed directly or toggle "Don't show again" to disable the automatic popup.
2. **Post-Reading / In-Session Auto Notes Generation**:
   - When `auto_generate_study_notes` is active, notes are generated synchronously from the read text/chunks.
   - Preserves user additions under `## My Notes` on regeneration.
   - Allows inline image pasting and markdown rendering.
   - Notes are saved on disk under `dev_data/notes/<Notebook>/<Topic>/pages_<start>_<end>.md`.

---

## 6e. Rewards, Gamification & Pet Companion

1. **XP & Progression**:
   - Completing reading sessions, quizzes, reviews, and exams awards XP and coins (`user_gamification`).
   - Reaching XP thresholds dynamically promotes the user across narrative titles (Apprentice, Scholar, Master, Archon).
2. **Mystery Loot Boxes**:
   - Task completion triggers drop evaluations (`pending_loot_boxes`) with bronze, silver, gold, and mythic chests.
   - Users open chests in the Rewards page (`Rewards.vue`) to claim bonus coins, XP, and streak freeze shields.
3. **Pet Sanctuary & Floating Companion**:
   - Floating companion avatar (`FloatingPet.vue`) accompanies the learner during active sessions.
   - Companion sanctuary (`PetSanctuaryView.vue`) allows unlocking and selecting pets (cat, dog, fox, dragon) and custom skins using coins.

---

## 7. Navigation

Left sidebar: Dashboard, Reader, Notes, Notebooks, Quiz, Flashcards, Examiner, Tutor, Rewards, Extensions. Settings + Sync at bottom. Dashboard queue is primary workflow.

---

## 8. Synchronous Generation

All AI generation sync. Click Complete → Spinner → LLM call → Response → Task inserted.

---

## 9. Error and State Feedback

- Loading: spinner for LLM calls
- Empty queue: "All caught up! Upload a new PDF."
- AI unavailable: explicit error, no fallback
- Queue state: always visible via SQLite
- AI cleanup failed: graceful fallback to bookmark chapters or single "General" chapter
- Quiz gen failed: explicit error, retry available

**Skip semantics:**
| Status | Can Resurface |
|--------|---------------|
| COMPLETED | No |
| SKIPPED | Yes (manual retry) |
| FAILED | Yes (can retry) |

---

## 10. Module Boundaries

**Reader:** Renders PDF, trust-based completion, no orchestration, no completion gating.

**Quiz:** Displays quiz, scores, drives follow-up through queue results, no orchestration.

**Flashcards:** Renders cards, captures ratings, no orchestration.

**Examiner:** Renders assessments, no orchestration.

**SocraticRescue:** Source text preview + prompt, "Copy to Clipboard", "I've Completed" → `CompleteSocraticRescue(taskID)`, inserts QUIZ.

**Queue Router only:** fetch next task, mount module, mark complete, insert follow-ups.
