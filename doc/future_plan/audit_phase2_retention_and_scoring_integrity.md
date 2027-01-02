# Phase 2 Plan: Retention & Scoring Integrity (`fix/retention-and-scoring-integrity`)

**Source:** 6-specialist multidisciplinary audit (2026-12-18) — Cognitive Psychologist, Master Educator, Behavioral Psychologist, Psychometrician, UX Researcher, and Systems Integrity Auditor.

Keep these fixes in a **separate branch/PR** from `feat/examiner-only-recall`, split into 3 isolated, bisectable commits.

---

## Commit A — FSRS & Flashcard Retention Integrity

1. **Multi-session chapters silently drop all flashcards after Session 1 (Critical)**
   - **Files:** `internal/db/flashcard_repo.go:272-310`, `internal/study/flashcard.go:94`
   - **Bug:** `GetOrCreateFlashcardsForTopicTx` checks `COUNT(*) FROM fsrs_cards WHERE topic_id = ? AND suspended = 0`. If >0, it discards every newly generated card from Sessions 2–4 after paying the LLM call.
   - **Fix:** Scope idempotency to the reading page range / source-chunk overlap, not bare `topic_id`.

2. **Clicking `Again` never re-queues the card in-session (Critical)**
   - **Files:** `internal/study/review_session.go:158-163`, `internal/db/review_session_repo.go:445-450`, `frontend/src/pages/Flashcards.vue:678-698`, `internal/scheduler/fsrs.go:49,72`
   - **Bug:** `RecordCardReview` marks `review_task_cards.status = 'reviewed'` even on `rating == 1` (`Again`), and the UI advances `reviewIndex` while promising `<10m` re-appearance.
   - **Fix:** Leave lapsed (`Again`) cards `'pending'` (or re-append to the tail of the session queue) until answered `Hard`/`Good`/`Easy`, honoring FSRS `RemainingSteps`.

3. **Production cards bypass FSRS `New` state and hardcode `RequestRetention = 0.9` (Critical)**
   - **Files:** `internal/study/flashcard.go:78-86`, `internal/scheduler/fsrs.go:108-111,147-159`, `internal/scheduler/fsrs_test.go:24`
   - **Bug:** Production cards initialize as `StateCode: 2 (Review), Stability: 1.0, Difficulty: 5.0`, diverging from unit tests (`StateCode: 0`) and crushing item-difficulty calibration.
   - **Fix:** Initialize as `StateCode: 0 (New), Stability: 0, Difficulty: 0` (keeping optional 24h `DueAt` delay). Move `RequestRetention` to user settings.

4. **Socratic Rescue wipes *all* FSRS cards for the topic (High)**
   - **Files:** `internal/study/quiz_sync.go:885`
   - **Bug:** `DeleteFSRSCardsByTopicIDTx` wipes mastered cards from earlier sessions of the same chapter.
   - **Fix:** Scope deletion/suspension strictly to chunks inside `[task.StartPage, task.EndPage]`.

5. **Flashcard generation ignores missed concepts & caps at 5 cards (High)**
   - **Files:** `internal/study/flashcard.go:179-184`, `internal/study/quiz_sync.go:47-103`
   - **Fix:** Pass failed MCQ items and Examiner `gaps` into flashcard generation; scale card cap by substantive chunk/concept count.

6. **Optimistic review error silently skips unsaved cards (Critical UX)**
   - **Files:** `frontend/src/pages/Flashcards.vue:678-692`
   - **Fix:** Await `recordCardReview()` before advancing, or roll back `reviewIndex`/`sessionRemaining`/`flipped` on `res?.error`.

---

## Commit B — Assessment, Milestone & Socratic Rescue Integrity

1. **`CompleteMilestoneExam` silently auto-scores `100%` + Ace loot (Critical)**
   - **Files:** `internal/app/app_study_cards.go:17-29`, `internal/study/queue_transition.go:166-176`, `frontend/src/pages/Quiz.vue:346-353`
   - **Bug:** `if score <= 0 { score = 100 }; passed := score >= 70` grants fabricated mastery and maximum rewards on empty/uncompiled milestones.
   - **Fix:** Fail fast on empty payloads / missing attempt records; compute score server-side inside `SubmitQuizAttemptWithReflection`.

2. **Socratic Rescue is honor-system gated and pays 3× more XP than passing (Critical)**
   - **Files:** `frontend/src/pages/Socratic.vue:23-25`, `frontend/src/pages/SocraticRescue.vue:138-146`, `internal/study/queue_transition.go:308`, `internal/study/rewards.go:23-60`
   - **Bug:** Completing rescue with 0 messages awards `150 XP / 35 coins / 100% boosted chest` vs `50 XP / 10 coins / 30% chest` for passing normally.
   - **Fix:** Require ≥1 diagnostic check attempt for in-app rescue (label external rescue as self-attested without Ace loot). Award recovery XP strictly below first-try mastery (or grant bonus only on passing the re-quiz).

3. **Socratic Rescue turn-1 RAG queries boilerplate, drops context, contradicts `TutorDuck` wrapper, and ignores `route.query.prompt` (Critical)**
   - **Files:** `internal/study/socratic.go:20-38,102-117,274-344,459-479`, `internal/study/prompt_service.go:166-184`, `frontend/src/features/quiz/QuizRemediationPanel.vue`, `frontend/src/pages/Socratic.vue:303-313`
   - **Fix:** Seed turn-1 RAG with actual failed question prompts + answers; keep a compact missed-concept checklist across turns; bypass `TutorDuck` wrapper when using explicit `direct`/`detailed`/`rescue` instructions; wire `route.query.prompt` in `Socratic.vue`.

4. **`EvaluateFeynmanReflection` still silently returns `"Solid Understanding"` on malformed JSON (High)**
   - **Files:** `internal/study/reflection.go:78-87`, `internal/study/quiz_sync.go:1451-1459`
   - **Fix:** Return an explicit parse error (fail fast) instead of false mastery feedback. Also replace `contextText[:6000]` byte slicing at line `43-45`.

5. **Truncated 1-question MCQ passes as `100%` + score rounding mismatch (Medium)**
   - **Files:** `internal/study/quiz_sync.go:283-289,849-853,1241`, `internal/study/parsers.go:319-339`, `frontend/src/pages/Quiz.vue:873,1138`
   - **Fix:** Enforce a minimum question count (fail fast/retry otherwise) and standardize backend vs frontend rounding (`correct/total` alongside `%`).

---

## Commit C — Quick Trust & Accessibility Wins

1. **Deceptive streak-freeze loot conversion (High)**
   - **Files:** `internal/db/gamification_repo.go:357-361`, `frontend/src/components/MysteryChestModal.vue:33,88-112`
   - **Bug:** At 2/2 freezes, winning another freeze silently converts to `100 coins` in SQLite while the modal still displays `+1 Streak Freeze`.
   - **Fix:** Return the actual converted payout from `ClaimLootBox` and display it honestly.

2. **`SocraticRescue.vue` copy mismatch (Medium)**
   - **Files:** `frontend/src/pages/SocraticRescue.vue:6`
   - **Fix:** Don't hardcode `"Failed quiz twice"` when `FAST` track (default) routes there after 1 failure.

3. **`Reader.vue` unlabeled trash-can Skip button (Medium)**
   - **Files:** `frontend/src/pages/Reader.vue:247-255`
   - **Fix:** Replace trash-can icon with `skip-forward` icon + visible `"Skip"` label / `aria-label` and confirm/recoverable defer semantics.

4. **Keyboard & screen-reader gaps (Medium)**
   - **Files:** `frontend/src/pages/Flashcards.vue:149-208,256-261`, `frontend/src/pages/Settings.vue:14-48`, `frontend/src/App.vue:488-540`
   - **Fix:** Add `aria-label` to Suspend/search controls, make Flashcards shortcut legend keyboard/click-accessible, add `aria-current`, and add `role="dialog"`/`aria-modal`/`Escape`/focus trap to Update modal.

5. **Plain-language copy cleanup (Low/Medium)**
   - **Files:** `frontend/src/pages/Dashboard.vue:54-55`, `frontend/src/pages/Socratic.vue:262`, `frontend/src/pages/Onboarding.vue:187`, `frontend/src/components/SettingsAIProvider.vue:8`
   - **Fix:** Remove developer jargon (`SQLite`, `RAG`, `OS credential manager`) from learner-facing loading/help copy.
