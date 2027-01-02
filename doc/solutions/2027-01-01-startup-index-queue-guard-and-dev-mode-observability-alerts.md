# Startup `initIndexQueue` Guard & Dev Mode Live Observability Alerts

**Date:** 2027-01-01

## Problem
An Observability panel audit surfaced 4 entries:
1. `WARN — embeddings unavailable, skipping vector index queue initialization` (5×)
2. `App.GetDiagnosticsSummary is not a function` (3×)
3. `App.TailLogFile is not a function` (1×)
4. `App.ListDiagnostics is not a function` (4×)

Additionally, there was no proactive in-app notification when new `ERROR` or `rpc_error` entries occurred while studying—`unresolvedErrorCount` in `useDevMode.js` only refreshed on manual `refreshErrorBadge()` calls or when opening the Observability panel.

## Root Cause Analysis

### 1. Active Bug — Startup Vector Index Queue Warning (5×)
In `app.go`, `startup()` called `a.initIndexQueue(boot.Repo)` synchronously before `go a.warmAIBackground()` finished initializing the ONNX embedder (`boot.Embedder` is always `nil` on launch). That logged the warning on every startup, even though `OnnxEmbedder` initialized cleanly ~2–3s later and started the vector index queue inside `warmAIBackground()`.

### 2–4. Stale Records — Missing Wails Bindings
The three `App.* is not a function` errors were recorded before the Wails v3 bindings were regenerated and before `appApi.js` added the `callObsMethod` guard (stack trace referenced `appApi.js?t=1798821713297:838:14`). All three methods exist in `app_observability.go`, are generated in `app.js` (lines 522, 980, 1633), and are routed through `callObsMethod` in `appApi.js`. These entries can be resolved or cleared from the Observability panel.

### Follow-Up Q&A Notes
- **Keep the Observability panel?** Yes. It already captures unhandled JS/Vue errors and promise rejections, failed Wails3 RPC calls (via the `appApi.js` proxy), backend `WARN`/`ERROR` logs (persisted in SQLite with counts & deduplication), flow/DB integrity checks (`sqlite_rw`, `study_queue_invariants`, `flashcard_integrity`, `quiz_consistency`), and a copyable JSON diagnostic bundle + log tail. Keep the signal clean by eliminating noisy false warnings.
- **Unrelated gap noted:** `warmAIBackground()` creates `a.indexQueue` inline instead of calling `initIndexQueue()`, so it does not enqueue `GetPendingNotebookIDs()` on launch if any notebooks were left pending. Left untouched to keep the fix minimal.
- **Silent logic bugs:** Errors that do not throw or warn still rely on Flow & DB Audits and health checks rather than automatic error logging.

## Key Changes

### Backend
- `app.go`: Guarded the startup call with `if boot.Embedder != nil { a.initIndexQueue(boot.Repo) }`.

### Frontend (Dev Mode–Only Live Alerts & Sidebar Badge)
- `useDevMode.js`:
  - Polls `getDiagnosticsSummary()` every 15s (`ERROR_BADGE_POLL_INTERVAL_MS`) only while Dev Mode is enabled via `startErrorBadgePolling()` / `stopErrorBadgePolling()`.
  - Tracks a baseline (`hasLoadedBaseline`) so the initial launch fetch does not spam a toast for old unresolved issues.
  - Whenever `unresolved_errors` increases after the baseline, shows an `Observability Alert` error toast via `useToast().showError(...)` reporting how many new runtime issues were detected.
  - Resets the count, baseline, and timer immediately when Dev Mode is turned off.
- `Sidebar.vue`:
  - Displays a red pill badge (matching the Settings → Observability rail badge style) on the Settings nav link whenever `devModeEnabled && unresolvedErrorCount > 0`.
  - Starts/stops polling on mount, unmount, and when `devModeEnabled` is toggled.
- `useDevMode.spec.js`:
  - Added 3 unit tests covering: no polling/toasting when Dev Mode is off, silent baseline + toast on increase (no toast on same/decrease), and interval polling start/stop.

## Notification Scope Preference
- **Decision / Follow-up:** An in-app toast alert is sufficient rather than adding native desktop notifications.

## Verification
- Backend: `go test -short ./internal/...`
  - `ai-tutor/internal/app` passed (`6.051s`), along with all other packages except `ai-tutor/internal/runtime`.
  - `ai-tutor/internal/runtime` failed 3 tests (`TestResolveAppDir_Prod`, `TestResolveAppDir_UnsetDefaultsToProd`, `TestResolvePaths`) due to sandbox write access denied on `C:\Users\vishn\AppData\Roaming\Studyloop` (unrelated to this change).
- Frontend: `npm --prefix frontend run test`
  - 30 test files passed (168 tests passed), including `useDevMode.spec.js` (3/3).
