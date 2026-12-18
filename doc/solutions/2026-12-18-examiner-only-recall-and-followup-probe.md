# Examiner-Only Recall Mode & 1-Turn Follow-Up Probe

**Date:** 2026-12-18  
**Branch:** `feat/examiner-only-recall`

## Problem
The post-reading recall settings had grown into 4 overlapping modes under `quiz_synthesis_mode`:
1. `feynman` (MCQ quiz + optional 2–4 sentence reflection)
2. `feynman_only` (separate parallel pipeline with 5 hardcoded generic prompts, default-pass `score=100`, and silent fallback to `"Solid Understanding"` on JSON parse failure)
3. `viva` (MCQ quiz + *"Want to gamble for better loot?"* banner linking to Examiner)
4. `off` (standard MCQ quiz only)

This caused three issues:
- **Redundancy:** `feynman_only` duplicated Examiner (`WrittenAssessment.vue` + `internal/study/examiner.go`) across 15+ files just to avoid generating one question.
- **Weak retention:** Generic prompts invited vague summaries, `feynman_only` passed almost anything by default, and one-shot grading gave no chance to retrieve missing nuances.
- **UX friction:** Stacking an MCQ quiz *and* a spoken/written explanation after every reading session was exhausting.

## Design Decision
Replace the 4 overlapping modes with **2 mutually exclusive recall modes**:
- **`quiz_only`**: Standard MCQ quiz only (no extra reflection prompt or Viva loot banner).
- **`examiner_only`**: Skips MCQ generation and routes queued tasks straight into Examiner.

### Key Examiner Refinements (4-Judge Panel + Phase 1 Audit Fixes)
1. **Non-spoiling 1-turn follow-up probe aligned to dynamic passing score:** Withhold the full gap breakdown on attempt 1 when `score*10 < passingScore` (resolved from task payload / `user_settings.quiz_passing_score`, never hardcoded `70`); emit `probe_hint` and `probe_question` **before** `feedback` in the JSON schema to reduce autoregressive keyword leakage. Show the original question, collapsible Attempt-1 answer, compact dictation hint, and `"Show full feedback"` escape hatch during the probe.
2. **Honest score display:** Keep both scores visible (`Initial: X/10 → Follow-up: Y/10`) rather than overwriting unassisted recall in the UI.
3. **Anti-sycophancy source grounding & fail-fast parsing:** Both Attempt 1 (`ScoreShortAnswer`) and Attempt 2 (`ScoreShortAnswerFollowUp`) ground grading in **raw** (uncompressed) token-budgeted source pages (`BudgetChunksToLimit`, no UTF-8-unsafe `raw[:6000]` slicing). Missing source context fails fast for page-bounded questions. `Score` is `*int`; missing, out-of-range (`< 1 || > 10`), or empty-feedback responses fail fast.
4. **Server-authoritative completion & full queue side effects:** `CompleteExaminerTask(taskID, questionID)` loads the latest persisted `WrittenAnswer` from SQLite (never trusts client-supplied `score`/`feedback`), activates `PENDING` tasks cleanly, and reuses `planRemediation` inside the transaction:
   - **On pass:** Resets reread count, marks topic complete when fully read, persists a `PENDING FLASHCARD_GENERATE` task atomically (so flashcards survive reload/navigation), increments `quizzes_passed`, and awards completion XP/coins/loot boxes.
   - **On fail:** Routes through `REREAD` / `SOCRATIC_REMEDIAL` (and handles `socratic_rescue_requiz` by setting `external_help_required` and seeding the next reading task).
   - Stores `AnswersJSON: "[]"` so `ComputeCorrectnessFlags` never hits malformed `"{}"`.
5. **0-wait option kept inside Examiner:** Retain the 5 generic teach-back prompts behind `"Skip waiting — explain freely"` (remains clickable *while* generation is loading, guarded by a request token against stale responses), persisted via `CreateInstantExamQuestion`.
6. **No multi-turn DB bloat:** Keep the follow-up turn ephemeral (capped at 1 retry turn, no new schema tables). Active session draft/probe state is persisted in `sessionStorage` keyed by `activeTaskId` so accidental refreshes don't wipe work.

## Key Changes

### Backend
- `internal/db/assessment_repo.go`: Added `GetLatestWrittenAnswerByQuestionID`.
- `internal/db/settings_repo.go`: Added `NormalizeQuizSynthesisMode` (`examiner_only` / `feynman_only` → `examiner_only`; everything else → `quiz_only`); updated stale `COALESCE(quiz_synthesis_mode, 'feynman')` → `'quiz_only'`; fixed `SetNotebookQuizSynthesisMode` to normalize on write and return DB/JSON errors instead of swallowing them.
- `internal/db/schema.go` & `internal/db/migrations.go`: Default `quiz_synthesis_mode` updated to `'quiz_only'` plus explicit migration of legacy `user_settings` rows.
- `internal/app/app_settings.go`, `internal/app/app_study_reading.go`, `internal/app/app_study_cards.go`, `internal/db/study_queue_repo.go`, `internal/study/queue_transition.go`, `internal/study/quiz_sync.go`: Removed `feynman_only` default-pass/calibration branches, switched queue routing to `examiner_only`, replaced hardcoded `PassingScore: 70` with dynamic `user_settings.QuizPassingScore`, and used local `repo` in `CompleteReading`.
- `internal/study/parsers.go`: Changed `shortAnswerScoreLLMResponse.Score` to `*int`, moved `probe_hint` / `probe_question` before `feedback`, and failed fast on missing/out-of-range score or empty feedback.
- `internal/study/examiner.go`: Added `CreateInstantExamQuestion`, token-budgeted fail-fast `loadQuestionSourceContext`, `ScoreShortAnswerFollowUp`, and server-authoritative `CompleteExaminerTask(taskID, questionID)` wired through `planRemediation`, atomic `FLASHCARD_GENERATE`, `quizzes_passed`, and `awardCompletionRewards`. Added anti-sycophancy grounding to `ScoreShortAnswer` and fixed stale `"updates FSRS"` comment.
- `internal/app/app_study_cards.go`: Exposed Wails bindings for `CreateInstantExamQuestion`, `ScoreShortAnswerFollowUp`, and `CompleteExaminerTask(taskID, questionID)`.

### Frontend
- `frontend/src/components/SettingsQuizRescue.vue`: Collapsed 4 radio cards to 2 (`quiz_only` vs `examiner_only`), wrapped radio groups in semantic `<fieldset>` / `<legend>`, and added `:focus-visible` / `:focus-within` outlines.
- `frontend/src/composables/useSettings.js`: Default `quiz_synthesis_mode` updated to `'quiz_only'`.
- `frontend/src/pages/Quiz.vue`: Removed Viva loot banner, `FeynmanTeachBack` card, and dead `feynman`/`viva` refs, templates, handlers, and CSS; redirects `examiner_only` (and legacy `feynman_only`) tasks directly to `/examiner`.
- `frontend/src/components/FeynmanTeachBack.vue`: Deleted (no longer referenced).
- `frontend/src/services/appApi.js`: Updated `completeExaminerTask(taskID, questionID)`.
- `frontend/src/pages/WrittenAssessment.vue`: Unified `activeTaskId` (`taskId || quizTaskId`), locked notebook/page inputs during queued tasks, enabled `"Skip waiting — explain freely"` during loading (with stale-response guard), added `sessionStorage` draft/probe persistence, preserved original question + collapsible Attempt-1 answer + dictation hint on probe, checked `genResult?.error` before navigating, scoped red hover to `.ghost-btn--danger` (`Discard` only), added draft-wipe confirmation, surfaced remediation status lines, and emitted `study-reward-earned`.

### Tests Updated / Added
- `internal/app/app_test.go`: Updated `TestApp_GetUserSettings_IncludesAllConfiguredFields` for `"examiner_only"` and added normalization assertions for legacy `"viva"` → `"quiz_only"` and `"feynman_only"` → `"examiner_only"`.
- `internal/study/feynman_only_test.go`: Removed obsolete `feynman_only` default-pass tests; updated `TestTransitionTask_CompleteSocraticRescueExaminerOnly`; added `TestParseShortAnswerScoreLLMResponse_FailFast`, `TestCompleteExaminerTask_ServerAuthoritativeAndSideEffects`, `TestCompleteExaminerTask_RescueRequizFailMarksExternalHelp`, `TestScoreShortAnswer_DynamicProbeThresholdAndSchemaOrder`, and `TestScoreShortAnswer_FailsFastOnMissingSourceContext`.
- `frontend/src/pages/Quiz.spec.js`: Verified `examiner_only` redirect to `/examiner` with `notebookID`, `startPage`, `endPage`, `quizTaskId`, and `autoGenerate: 'true'`.

## Verification
- `go test -run=^$ ./internal/...` — PASS
- `go test -short ./internal/app ./internal/db ./internal/study` — PASS (`internal/app` 3.635s, `internal/db` 12.014s, `internal/study` 3.935s)
- `npm --prefix frontend run test` (Vitest) — PASS (**26/26 test files, 121/121 tests**)

## Follow-Up Work (Out of Scope for This Branch)
- Phase 2 (retention & scoring integrity): `doc/future_plan/audit_phase2_retention_and_scoring_integrity.md`
- Phase 3 (pedagogy, habit design, assessment depth & docs sync): `doc/future_plan/audit_phase3_pedagogy_ux_and_docs.md`
