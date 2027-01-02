"""Process lifecycle, CDP/UIA attachment, and invariant checks for Studyloop.exe."""

from __future__ import annotations

import os
import re
import sqlite3
import subprocess
import time
from pathlib import Path
from typing import Any, Callable

import os_bridge

REPO_ROOT = Path(__file__).resolve().parents[2]
DEFAULT_EXE = REPO_ROOT / "build" / "bin" / "Studyloop.exe"
DEV_DATA_DIR = REPO_ROOT / "dev_data"
DB_PATH = DEV_DATA_DIR / "Studyloop.db"
LOGS_DIR = DEV_DATA_DIR / "logs"
APP_LOG_PATH = LOGS_DIR / "app.log"
CRASH_LOG_PATH = LOGS_DIR / "crash.log"
OUT_DIR = Path(__file__).resolve().parent / "out"

FATAL_LOG_PATTERN = re.compile(
    r"\bPANIC\b|\[WAILS:FATAL\]|fatal error:|panic recovered|runtime error:|os\.Exit",
    re.IGNORECASE,
)

DBCheck = Callable[[sqlite3.Connection], None]


class InvariantError(AssertionError):
    """Raised when a runtime, log, crash, or database invariant fails."""


class Harness:
    """Manages launching, inspecting, and tearing down Studyloop.exe."""

    def __init__(
        self,
        exe_path: Path | None = None,
        port: int = 9222,
        keep_data: bool = False,
        window_title: str = "Studyloop",
    ) -> None:
        env_exe = os.environ.get("STUDYLOOP_EXE")
        self.exe_path = Path(exe_path) if exe_path else (Path(env_exe) if env_exe else DEFAULT_EXE)
        self.port = port
        self.keep_data = keep_data
        self.window_title = window_title

        self.proc: subprocess.Popen[Any] | None = None
        self.playwright: Any = None
        self.browser: Any = None
        self.page: Any = None
        self.uia_app: Any = None
        self.main_win: Any = None

        self._app_log_offset: int = 0
        self._last_new_log: str = ""

    def reset_dev_data(self) -> None:
        """Remove disposable SQLite DB/WAL/SHM and crash log unless --keep-data is set."""
        if self.keep_data:
            return
        for target in (
            DB_PATH,
            DB_PATH.with_name(DB_PATH.name + "-wal"),
            DB_PATH.with_name(DB_PATH.name + "-shm"),
            CRASH_LOG_PATH,
        ):
            if target.exists():
                target.unlink()

    def _record_log_offset(self) -> None:
        if APP_LOG_PATH.exists():
            self._app_log_offset = APP_LOG_PATH.stat().st_size
        else:
            self._app_log_offset = 0

    def _read_new_app_log(self) -> str:
        if not APP_LOG_PATH.exists():
            return ""
        size = APP_LOG_PATH.stat().st_size
        if size < self._app_log_offset:
            self._app_log_offset = 0
        with APP_LOG_PATH.open("r", encoding="utf-8", errors="replace") as f:
            f.seek(self._app_log_offset)
            data = f.read()
            self._app_log_offset = f.tell()
        self._last_new_log = data
        return data

    def launch(self, ready_timeout: float = 30.0) -> None:
        """Start Studyloop.exe with APP_ENV=dev and WebView2 CDP enabled."""
        if not self.exe_path.is_file():
            raise FileNotFoundError(
                f"Studyloop executable not found at {self.exe_path}. "
                "Build it first or pass --exe / set STUDYLOOP_EXE."
            )

        self.reset_dev_data()
        LOGS_DIR.mkdir(parents=True, exist_ok=True)
        self._record_log_offset()

        env = os.environ.copy()
        env["APP_ENV"] = "dev"
        env["STUDYLOOP_WEBVIEW_ARGS"] = f"--remote-debugging-port={self.port}"
        webview_data_dir = DEV_DATA_DIR / "webview2_e2e"
        webview_data_dir.mkdir(parents=True, exist_ok=True)
        env["STUDYLOOP_WEBVIEW_DATA_DIR"] = str(webview_data_dir)

        print(f"      launching {self.exe_path} (CDP port {self.port})...", flush=True)
        self.proc = subprocess.Popen(
            [str(self.exe_path)],
            cwd=str(REPO_ROOT),
            env=env,
        )

        print("      attaching UIA main window...", flush=True)
        self.uia_app, self.main_win = os_bridge.connect_main_window(
            self.proc.pid, title=self.window_title, timeout=ready_timeout
        )
        print(f"      attaching Playwright CDP at http://127.0.0.1:{self.port}...", flush=True)
        self._connect_cdp(timeout=ready_timeout)

    def _connect_cdp(self, timeout: float = 30.0) -> None:
        try:
            from playwright.sync_api import sync_playwright  # type: ignore[import-not-found]
        except ImportError as exc:
            raise RuntimeError(
                "playwright is required for CDP attachment. "
                "Install with: python -m pip install -r scripts/e2e_windows/requirements.txt"
            ) from exc

        self.playwright = sync_playwright().start()
        endpoint = f"http://127.0.0.1:{self.port}"
        deadline = time.monotonic() + timeout
        last_err: Exception | None = None

        while time.monotonic() < deadline:
            if self.proc is not None and self.proc.poll() is not None:
                raise InvariantError(
                    f"Studyloop.exe exited early with code {self.proc.returncode} before CDP attached."
                )
            try:
                self.browser = self.playwright.chromium.connect_over_cdp(endpoint)
                for ctx in self.browser.contexts:
                    for page in ctx.pages:
                        if page.url.startswith("devtools://"):
                            continue
                        self.page = page
                        self.page.wait_for_function(
                            """() => Boolean(
                                window._wails &&
                                document.querySelector('#app') &&
                                document.querySelector('#app').children.length > 0
                            )""",
                            timeout=10_000,
                        )
                        return
            except Exception as exc:
                last_err = exc
            time.sleep(0.35)

        raise TimeoutError(f"Timed out connecting Playwright CDP to {endpoint}: {last_err}")

    def assert_invariants(self, step_name: str, db_check: DBCheck | None = None) -> None:
        """Check process liveness, absence of crash.log, clean app.log tail, and optional DB check."""
        if self.proc is None:
            raise InvariantError(f"[{step_name}] Process has not been launched.")

        exit_code = self.proc.poll()
        if exit_code is not None:
            raise InvariantError(
                f"[{step_name}] Studyloop.exe exited unexpectedly with code {exit_code}."
            )

        if CRASH_LOG_PATH.exists() and CRASH_LOG_PATH.stat().st_size > 0:
            raise InvariantError(f"[{step_name}] crash.log exists at {CRASH_LOG_PATH}.")

        new_log = self._read_new_app_log()
        match = FATAL_LOG_PATTERN.search(new_log)
        if match:
            raise InvariantError(
                f"[{step_name}] Fatal/panic marker found in app.log: {match.group(0)!r}"
            )

        if db_check is not None:
            if not DB_PATH.exists():
                raise InvariantError(f"[{step_name}] Expected database at {DB_PATH}, but it is missing.")
            uri = f"file:{DB_PATH.as_posix()}?mode=ro"
            conn = sqlite3.connect(uri, uri=True, timeout=5.0)
            try:
                db_check(conn)
            finally:
                conn.close()

    def capture_failure_artifacts(self, step_name: str) -> Path:
        """Save screenshot, new app.log tail, and crash.log (if any) into scripts/e2e_windows/out/."""
        OUT_DIR.mkdir(parents=True, exist_ok=True)
        safe_name = re.sub(r"[^a-zA-Z0-9_-]+", "_", step_name).strip("_") or "failure"
        stamp = time.strftime("%Y%m%d_%H%M%S")
        prefix = OUT_DIR / f"{stamp}_{safe_name}"

        if self.page is not None:
            try:
                self.page.screenshot(path=str(prefix) + ".png", timeout=5_000)
            except Exception:
                pass

        log_tail = self._last_new_log or ""
        if APP_LOG_PATH.exists() and self._app_log_offset > 0:
            try:
                # Include any lines written after the last invariant check as well.
                tail_extra = self._read_new_app_log()
                if tail_extra:
                    log_tail += tail_extra
            except Exception:
                pass
        if len(log_tail) > 16_000:
            log_tail = "[truncated to last 16000 chars]\n" + log_tail[-16_000:]
        (Path(str(prefix) + "_app.log")).write_text(log_tail, encoding="utf-8", errors="replace")

        if CRASH_LOG_PATH.exists():
            try:
                crash_text = CRASH_LOG_PATH.read_text(encoding="utf-8", errors="replace")
                (Path(str(prefix) + "_crash.log")).write_text(crash_text, encoding="utf-8", errors="replace")
            except Exception:
                pass

        return prefix

    def close_cleanly(self, timeout: float = 10.0) -> int:
        """Close the main window cleanly and return exit code."""
        if self.proc is None:
            return 0

        if self.proc.poll() is None and self.main_win is not None:
            try:
                self.main_win.close()
            except Exception:
                pass

        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            code = self.proc.poll()
            if code is not None:
                self._disconnect_cdp()
                return code
            time.sleep(0.2)

        self.terminate()
        raise TimeoutError(f"Studyloop.exe did not close cleanly within {timeout:.1f}s.")

    def _disconnect_cdp(self) -> None:
        if self.browser is not None:
            try:
                self.browser.close()
            except Exception:
                pass
            self.browser = None
        if self.playwright is not None:
            try:
                self.playwright.stop()
            except Exception:
                pass
            self.playwright = None
        self.page = None

    def terminate(self) -> None:
        """Force-clean CDP handles and terminate the child process if still running."""
        self._disconnect_cdp()
        if self.proc is not None and self.proc.poll() is None:
            try:
                self.proc.terminate()
                self.proc.wait(timeout=5.0)
            except Exception:
                try:
                    self.proc.kill()
                    self.proc.wait(timeout=3.0)
                except Exception:
                    pass
