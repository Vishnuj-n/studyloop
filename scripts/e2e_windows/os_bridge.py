"""Native Windows UI Automation helpers via pywinauto (UIA backend)."""

from __future__ import annotations

import time
from typing import Any


def _import_pywinauto() -> tuple[Any, Any]:
    try:
        from pywinauto import Application  # type: ignore[import-not-found]
        from pywinauto.timings import TimeoutError as PywinautoTimeout  # type: ignore[import-not-found]
    except ImportError as exc:
        raise RuntimeError(
            "pywinauto is required for Windows UI Automation. "
            "Install with: python -m pip install -r scripts/e2e_windows/requirements.txt"
        ) from exc
    return Application, PywinautoTimeout


def connect_main_window(pid: int, title: str = "Studyloop", timeout: float = 20.0) -> tuple[Any, Any]:
    """Attach pywinauto (UIA) to the main Studyloop window owned by ``pid``."""
    Application, _ = _import_pywinauto()
    deadline = time.monotonic() + timeout
    last_err: Exception | None = None

    while time.monotonic() < deadline:
        try:
            app = Application(backend="uia").connect(process=pid, timeout=2.0)
            win = app.window(title=title, top_level_only=True)
            if win.exists(timeout=1.0):
                win.wait("visible", timeout=2.0)
                return app, win
        except Exception as exc:  # pragma: no cover - runtime UIA polling
            last_err = exc
        time.sleep(0.25)

    raise TimeoutError(
        f"Timed out waiting for main window '{title}' (pid={pid}): {last_err}"
    )


def wait_for_dialog(app: Any, title: str, timeout: float = 8.0) -> Any:
    """Wait for a native Win32 dialog with the given title."""
    deadline = time.monotonic() + timeout
    last_err: Exception | None = None

    while time.monotonic() < deadline:
        try:
            dlg = app.window(title=title)
            if dlg.exists(timeout=0.5) and dlg.is_visible():
                return dlg
        except Exception as exc:  # pragma: no cover - runtime UIA polling
            last_err = exc
        time.sleep(0.15)

    raise TimeoutError(f"Timed out waiting for dialog '{title}' after {timeout:.1f}s: {last_err}")


def _wait_dialog_closed(dialog: Any, timeout: float = 5.0) -> None:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            if not dialog.exists(timeout=0.1):
                return
        except Exception:
            return
        time.sleep(0.1)
    raise TimeoutError(f"Dialog did not close within {timeout:.1f}s")


def cancel_dialog(dialog: Any, main_win: Any | None = None, timeout: float = 5.0) -> None:
    """Dismiss a native dialog via Cancel button (fallback: ESC) and verify close."""
    dismissed = False
    try:
        cancel_btn = dialog.child_window(title="Cancel", control_type="Button")
        if cancel_btn.exists(timeout=0.5):
            try:
                cancel_btn.invoke()
            except Exception:
                cancel_btn.click_input()
            dismissed = True
    except Exception:
        dismissed = False

    if not dismissed:
        dialog.set_focus()
        dialog.type_keys("{ESC}")

    _wait_dialog_closed(dialog, timeout=timeout)

    if main_win is not None:
        try:
            main_win.set_focus()
        except Exception:
            pass


def pick_file(dialog: Any, path: str, timeout: float = 5.0) -> None:
    """Type a fixture file path into a native Open dialog and confirm with Enter."""
    dialog.set_focus()
    try:
        edit = dialog.child_window(title="File name:", control_type="Edit")
        if edit.exists(timeout=1.0):
            edit.set_edit_text(path)
            edit.type_keys("{ENTER}")
            _wait_dialog_closed(dialog, timeout=timeout)
            return
    except Exception:
        pass

    # Fallback: type path directly into the focused filename box.
    dialog.type_keys(path, with_spaces=True)
    dialog.type_keys("{ENTER}")
    _wait_dialog_closed(dialog, timeout=timeout)


def churn_focus(main_win: Any) -> None:
    """Run minimize -> restore -> set_focus sequence to stress WebView2 MoveFocus."""
    main_win.minimize()
    time.sleep(0.25)
    main_win.restore()
    time.sleep(0.25)
    main_win.set_focus()
    time.sleep(0.25)
