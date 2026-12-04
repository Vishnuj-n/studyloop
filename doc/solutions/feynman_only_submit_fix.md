# Feynman-Only Teach-Back Check (`feynman_only`)

## Feature Overview
`feynman_only` ("Instant Recall Only (No Quiz)" in Settings → Quiz & Rescue) replaces post-reading multiple-choice quizzes with a **0-latency Teach-Back Check**. Right after completing a reading session, the student explains the core mechanism or argument in their own words (via voice STT or typing), and the LLM evaluates their mental model without waiting for MCQ generation.

---

## What Was Implemented

### 1. Queue & Submission Validation (`internal/study/queue_transition.go`)
- **`EventSubmitQuiz`**: Updated the submission guard to accept empty `QuizAnswers` when `ReflectionText` is non-empty:
  ```go
  if len(req.QuizAnswers) == 0 && strings.TrimSpace(req.ReflectionText) == "" {
      return TransitionResult{}, fmt.Errorf("quiz answers or reflection are required to submit quiz")
  }
  ```
- **`EventCompleteSocraticRescue`**: Checks `s.repo.GetEffectiveQuizSynthesisMode(task.NotebookID)`. When `"feynman_only"`, it skips `GenerateQuizSync` and inserts a `feynman_only` follow-up `QUIZ` task (`source: "socratic_rescue_requiz"`, `questions: []`) instead of switching the notebook to MCQs.

### 2. Calibration-Based Pass / Fail & Non-Blocking Fallback (`internal/study/quiz_sync.go`)
- `SubmitQuizAttemptWithReflection` runs `EvaluateFeynmanReflection` to obtain structured feedback (`strengths`, `gaps`, `calibration`, `summary`):
  - `"Solid Understanding"` or `"Partially Clear"` → **Pass** (`score = 100`, `passed = true`).
  - `"Misaligned / Needs Review"` → **Fail** (`score = 0`, `passed = false`), triggering `planRemediation` (`REREAD` or `SOCRATIC_RESCUE`).
  - **LLM / network error fallback**: If `EvaluateFeynmanReflection` fails or returns `nil`, `passed` remains `true` so API outages never lock the study queue.

### 3. Frontend Teach-Back Component & `Quiz.vue` Hardening
- **`frontend/src/components/FeynmanTeachBack.vue`**: Extracted the Teach-Back input card with rotating prompts (starting with *"Assume you're teaching me this section from scratch—explain how it works in your own words."*), `"Switch prompt"`, and per-task `localStorage` draft persistence (`feynman_draft_${taskId}`).
- **`frontend/src/pages/Quiz.vue`**:
  - Displays **`Teach-Back Check`** as the page title when `quizMode === 'feynman_only'`.
  - Updates the empty-input footer hint to *"Explain the section in your own words to submit."* and clears `localStorage` drafts on submission.
  - Hides the numeric `%` score line (`result-panel__score`), the MCQ-only `"Detailed Performance Breakdown & Socratic Prompts"` button (`result-panel__analysis-action`), and the Viva Examiner Challenge banner (`quizMode !== 'feynman_only'`) on `feynman_only` results.
  - Guards `loadQuizTask()` on `ErrTaskCompleted` and `task.status === 'COMPLETED' || task.status === 'FAILED'`, showing a friendly `"This assessment is already finished — return to Dashboard."` state with a `Return to Dashboard` action instead of raw error codes or a re-editable form.

### 4. Tests
- **`internal/study/feynman_only_test.go`**: Verifies calibration pass/fail (`Solid Understanding`, `Partially Clear`, `Misaligned / Needs Review`), non-blocking LLM error fallback, and Socratic Rescue `feynman_only` follow-up creation.
- **`frontend/src/pages/Quiz.spec.js`**: Verifies `Teach-Back Check` title, prompt switching, `localStorage` draft lifecycle, hidden `%` / analysis / Viva UI on `feynman_only` results, and finished-task revisit guard.

---

## Verification
- Backend: `go test -short ./internal/study/... ./internal/app/...` passed.
- Frontend: `npm --prefix frontend run test` passed (26 test files, 121 tests).

---

## What We Suggest Next
- **Refactor `Quiz.vue` results panel (later, when expanding Quiz/Teach-Back)**: Extract `QuizResultsPanel.vue` from `Quiz.vue` (currently ~2,300 lines) so `Quiz.vue` acts as a thin coordinator (~300–400 lines) rather than mixing manual generation, milestone pre-review, active assessment, and results/remediation orchestration.
- **Optional 1-shot refine before hard remedial**: If `"Misaligned / Needs Review"` triggers too aggressively on messy voice STT transcripts in live usage, add an inline `"Refine Explanation"` retry before falling through to `REREAD` / `SOCRATIC_RESCUE`.
