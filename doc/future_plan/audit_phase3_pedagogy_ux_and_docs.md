# Phase 3 Plan: Pedagogy, Habit Design, Assessment Depth & Docs Sync

**Source:** 6-specialist multidisciplinary audit (2026-12-18).

Track as separate feature/doc PRs after Phase 1 (`feat/examiner-only-recall`) and Phase 2 (`fix/retention-and-scoring-integrity`).

---

## 1. Pedagogy & Curriculum Depth

1. **MCQ explanations, page links, relaxed option cap & `{DIFFICULTY}` wiring**
   - **Files:** `internal/study/prompt_service.go:70-82,123-145,642-649`, `internal/study/quiz_sync.go:633-645,788-823,1217-1228`, `frontend/src/pages/Quiz.vue:186-218`, `frontend/src/pages/QuizAnalysis.vue:459-475`
   - Persist and display `explanation` + `page`/`source_chunk_id` on every MCQ item; relax 4–10 word option cap to ~8–22 words for Application/Analysis; wire `{DIFFICULTY}` to actual mastery/attempt state.

2. **Replace terminal-failure flashcards with Mentor Diagnostic Brief**
   - **Files:** `frontend/src/pages/Quiz.vue:492-536,1002-1008`, `internal/study/quiz_sync.go:885-889,1075-1095`
   - On failing the Socratic rescue re-quiz (`external_help_required`), stop recommending FSRS flashcards (which create guaranteed leeches). Generate an exportable 1-page diagnostic brief (missed concepts, page range, prerequisite questions) + deferred revisit check.

3. **Redesign Milestone Exams for novel transfer (no verbatim reuse, no pre-exam priming)**
   - **Files:** `internal/study/milestone.go:53-77`, `internal/db/study_queue_milestones.go:41-78`, `frontend/src/components/MilestoneNoteReviewModal.vue:18-21,54-107`
   - Replace verbatim recycled MCQs with novel cross-chapter synthesis/application questions (or written Examiner prompts). Swap pre-exam note reading for a 2-minute closed-book brain dump.

4. **Examiner depth & cognitive scaffolding upgrades**
   - **Files:** `internal/study/examiner.go:68-92,217-260,374-405,491-514`, `internal/db/schema.go:115-124`, `internal/llm/provider.go:288-292`
   - **Score-banded probing:** `1–3/10` → scaffolded re-teach + concrete check (don't withhold explanations from novices); `4–7/10` → 1-turn non-spoiling probe with `probe_strength`; `8–10/10` → full feedback + optional transfer stretch.
   - **Optional Analytical / Exam-Style mode:** Toggle between **Quick Viva (30–90s oral intuition)** and **Analytical Long-Form** (rubric-weighted for claim, mechanism/formulas, edge-cases, exact terminology — for *DDIA*/UPSC Mains).
   - **Judge determinism & schema migration:** Add `system` role, `temperature: 0`, and structured JSON `response_format` in `internal/llm/provider.go`; persist `task_id`, `attempt_kind` (`initial`/`followup`), `parent_answer_id`, `initial_score`, `probe_hint`, `probe_question`, and `grader_model` on `written_user_answers`. Pin Attempt 1 and Attempt 2 to the same model/tier (no silent `fast` → `heavy` swap).
   - **Examiner FSRS coupling & Milestone support:** Update FSRS / schedule targeted remediation cards from Examiner gaps; add cumulative written Milestone synthesis exams for `examiner_only`.

5. **Fix diagnostic hallucinated percentages & note chunk ordering**
   - **Files:** `internal/study/diagnostic.go:12-33,121-148`, `frontend/src/pages/QuizAnalysis.vue:101-121,645`, `internal/study/study_notes_service.go:397-404`, `internal/study/prompt_service.go:100-121`
   - Compute sub-concept mastery ratios from actual tagged items (or use qualitative misconception tags) and align `>= 70` vs `> 70`. Select top-K note chunks by `ImportanceScore`, then **re-sort ascending by `PageNum`** to preserve textbook causal order; add a collapsed "Self-Test Without Looking" section to default notes.

6. **Memory blind spots (6-month retention promise)**
   - Delayed initial recall option (next session / 24h after reading).
   - Optional typed/spoken free-recall box on `Hard`/lapsed or high-stability flashcards (`30d+`).
   - 30d / 90d / 180d 1-question synthesis Examiner re-checks across mastered topics.
   - True cross-notebook interleaved daily `FLASHCARD_REVIEW` sessions.
   - Confidence rating before answer reveal (hypercorrection tracking) and leech detection (`Again >= 6`).

---

## 2. Habit Design, Motivation & IA

1. **Onboarding & Day-1 activation**
   - **Files:** `frontend/src/pages/Onboarding.vue:35,327,513-529,744-746,808-809`, `frontend/src/components/DashboardBanners.vue:3-17`, `frontend/src/App.vue:443-445`
   - Allow `"Self-paced (no deadline)"` directly in Onboarding Step 1; warn/require API key or explicit `"Skip AI setup"` choice; detect OS for RAG message; add optional 1-page sample deck/chapter for a <90s first win; delay GitHub star banner to 20+ completed tasks; serialize startup modals.

2. **Compassionate streaks & anti-burnout pacing**
   - **Files:** `frontend/src/components/StreakCalendar.vue:97-113,151-178`, `internal/app/app_study.go:256,518-566`, `frontend/src/components/ReviewHeroCard.vue:14-18`, `frontend/src/components/Dashboard.vue:272-287`, `frontend/src/components/PomodoroWidget.vue:282-306`
   - Replace 8 PM pulsing red danger triangle with calm `"5-min review saves today"`; add a 3-day absence `"Welcome back"` repair/cap option (spread overdue backlog); cap `Up Next` visually to 3 items; don't starve `EXAMINER` below `READING`; offer `"Start 5m break / +5m to finish"` instead of auto-starting break.

3. **Ethical gamification & multi-profile clarity**
   - **Files:** `internal/study/rewards.go:45-148`, `frontend/src/components/RewardToast.vue:35-42`, `internal/db/gamification_repo.go:103,537-545,964`
   - Defer loot-chest prompts until end of a full Read+Recall cycle; publish drop odds; rebalance cosmetic prices (1,000–2,500 coins) and exponential achievement curves (`2^tier`); clarify/scope global `user_id = 1` economy vs multi-profiles.

4. **Sidebar & Settings IA cleanup**
   - **Files:** `frontend/src/components/Sidebar.vue:12,40,176-187,434-457`, `frontend/src/components/SettingsQuizRescue.vue:4`, `frontend/src/components/SettingsStudyBudget.vue:55-86`, `frontend/src/App.vue:801-804`
   - Group sidebar into **Study Queue** vs **Practice Tools**, drop duplicate `Rewards` text link, add collapse drawer at `<= 960px`; split `"End-of-Reading Recall Check"` out of `"Quiz Failure Rescue"`; dim/annotate quiz-only controls (`Questions per Quiz`, `Passing Score`) when `examiner_only` is active; unify learner-facing naming (`Examiner` vs `Written Assessment`).

5. **Reading completion & deferred quiz debt guard**
   - **Files:** `frontend/src/pages/Reader.vue:57-90`, `internal/app/app_study_reading.go:345-348`
   - Soft self-attestation or progress cue on `"Complete Session"`, gentle cap on stacked deferred quizzes per notebook, and recoverable `"Defer Chapter"` instead of erasing unread pages.

6. **Event-driven companion pet & modal z-index**
   - **Files:** `frontend/src/components/FloatingPet.vue:148,223-226,323-343`
   - Replace blind 12s random timer with reactions to real learning events (passed recall, comeback after absence, follow-up gain); lower `z-index` below modals.

---

## 3. Systems & SSoT Docs Sync

Reconcile concrete contradictions between code and docs (`doc/ARCHITECTURE.md`, `doc/APP_FLOW.md`, `doc/RAG.md`, `doc/SCHEMA.md`):
- **Missing promised features:** Implement or remove claims for "5 reviews → 1 reading" starvation protection (`ARCHITECTURE.md:523-524`). **Decision:** 30-minute `ACTIVE` crash recovery (`ARCHITECTURE.md:515`, `APP_FLOW.md:56`) is **not needed** — delete from docs rather than building.
- **Priority direction & Examiner tier:** Docs say `sq.priority ASC` and `EXAMINER` tier 7 in one section; SQL is `DESC` and `EXAMINER` tier 0.
- **Remedial default:** `APP_FLOW.md:112` says `Classic`; code defaults to `FAST`.
- **Milestone trigger:** `ARCHITECTURE.md:348,591,715` says every 10 quizzes; code triggers at chapter end with `>= 3` passed quizzes.
- **RAG & CGO claims:** `RAG.md:117,121` claims no degraded fallback and CGO required; code degrades to lexical TF-cosine and Windows uses `extension_nocgo.go`.
- **Background goroutines:** `ARCHITECTURE.md:757-768` claims strictly synchronous / no goroutines; `app_study_reading.go:100-114,334-342` spawns async note/compression goroutines.
- **Hardcoded defaults / drift:** Unify `MaxOutputTokens` (`1000` in `settings_repo.go:615,645` vs `2500` elsewhere), remove silent `3000`/`2500` fallbacks, update `SCHEMA.md:395` (`quiz_synthesis_mode` default `'quiz_only'`), and migrate legacy values in `notebooks.preferences_json`.
