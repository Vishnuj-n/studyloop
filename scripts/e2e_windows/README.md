# Windows E2E Integration Test Harness

Playwright (WebView2 CDP) + `pywinauto` (UI Automation) harness for testing the
compiled `Studyloop.exe` desktop binary against real native Win32 dialogs,
focus transitions, log/crash invariants, and SQLite state.

## Setup

```powershell
python -m pip install -r scripts/e2e_windows/requirements.txt
```

> **Note:** This harness attaches to WebView2's CDP port via
> `chromium.connect_over_cdp(...)`. You do **not** need
> `playwright install chromium` unless you also want Playwright-bundled browsers
> for other scripts.

## Build the binary

Build `build/bin/Studyloop.exe` first (e.g., `wails build` or your CI artifact).

## Run

```powershell
python scripts/e2e_windows/run.py
```

### Common flags

- `--exe PATH`: Override executable path (default: `STUDYLOOP_EXE` env var or `build/bin/Studyloop.exe`).
- `--port PORT`: WebView2 remote debugging port (default: `9222`).
- `--keep-data`: Do not remove `dev_data/Studyloop.db` (`-wal`/`-shm`) and `dev_data/logs/crash.log` before launch.
- `--include-pro`: Include Pro-only edges (`pdf_dialog_cancel`, `pomodoro_folder_dialog_cancel`).
- `--only NAME[,NAME...]`: Run only edges matching the given names (launch/close lifecycle still runs as needed).

Failure artifacts (screenshot, new `app.log` tail, and `crash.log` if present)
are saved to `scripts/e2e_windows/out/`.
