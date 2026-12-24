"""Declarative state-transition flow graph for Studyloop.exe E2E checks."""

from __future__ import annotations

import sqlite3
import time
from dataclasses import dataclass
from typing import Any, Callable

import os_bridge
from harness import CRASH_LOG_PATH, DBCheck, Harness, InvariantError


@dataclass(frozen=True)
class Edge:
    from_state: str
    name: str
    to_state: str
    action: Callable[[Harness], None]
    db_check: DBCheck | None = None
    pro_only: bool = False


def _invoke_async_binding(harness: Harness, method_name: str) -> None:
    """Trigger a Wails Go binding without blocking Playwright on native modal dialogs."""
    assert harness.page is not None, "CDP page is not connected"
    harness.page.evaluate(
        """(method) => {
            window.__e2eBindingResult = { done: false, value: null, error: null };
            const fn = window.go && window.go.app && window.go.app.App && window.go.app.App[method];
            if (typeof fn !== "function") {
                window.__e2eBindingResult = { done: true, value: null, error: "missing binding: " + method };
                return;
            }
            Promise.resolve()
                .then(() => fn())
                .then((value) => { window.__e2eBindingResult = { done: true, value, error: null }; })
                .catch((err) => { window.__e2eBindingResult = { done: true, value: null, error: String(err) }; });
        }""",
        method_name,
    )


def _await_binding_result(harness: Harness, timeout: float = 5.0) -> dict[str, Any]:
    assert harness.page is not None, "CDP page is not connected"
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        res = harness.page.evaluate("() => window.__e2eBindingResult")
        if isinstance(res, dict) and res.get("done"):
            return res
        time.sleep(0.1)
    raise TimeoutError(f"Timed out waiting for Wails binding result after {timeout:.1f}s")


def _edge_launch(harness: Harness) -> None:
    harness.launch()


def _edge_focus_churn(harness: Harness) -> None:
    assert harness.main_win is not None, "UIA main window is not connected"
    os_bridge.churn_focus(harness.main_win)


def _run_dialog_cancel(
    harness: Harness,
    method_name: str,
    dialog_title: str,
    expect_canceled_dict: bool = False,
) -> None:
    assert harness.uia_app is not None, "UIA app is not connected"
    _invoke_async_binding(harness, method_name)
    dialog = os_bridge.wait_for_dialog(harness.uia_app, dialog_title, timeout=8.0)
    os_bridge.cancel_dialog(dialog, main_win=harness.main_win)
    res = _await_binding_result(harness, timeout=5.0)
    if res.get("error"):
        raise AssertionError(f"{method_name} returned error: {res['error']}")
    if expect_canceled_dict:
        value = res.get("value")
        if not isinstance(value, dict) or not value.get("canceled"):
            raise AssertionError(
                f"Expected {method_name} to return canceled=true after cancel, got: {value!r}"
            )


def _edge_anki_dialog_cancel(harness: Harness) -> None:
    _run_dialog_cancel(
        harness,
        method_name="SelectAnkiFile",
        dialog_title="Select Anki Deck Package",
        expect_canceled_dict=True,
    )


def _edge_pomodoro_mp3_dialog_cancel(harness: Harness) -> None:
    _run_dialog_cancel(
        harness,
        method_name="PomodoroPickMusicFile",
        dialog_title="Select MP3 file",
        expect_canceled_dict=False,
    )


def _edge_pdf_dialog_cancel(harness: Harness) -> None:
    _run_dialog_cancel(
        harness,
        method_name="UploadStructuredPDF",
        dialog_title="Select PDF for Deep Structured Analysis",
        expect_canceled_dict=True,
    )


def _edge_pomodoro_folder_dialog_cancel(harness: Harness) -> None:
    _run_dialog_cancel(
        harness,
        method_name="PomodoroPickMusicFolder",
        dialog_title="Select music folder",
        expect_canceled_dict=False,
    )


def _check_core_schema(conn: sqlite3.Connection) -> None:
    required_tables = {
        "study_profiles",
        "notebooks",
        "notebook_topics",
        "study_queue",
        "fsrs_cards",
        "user_settings",
        "llm_settings",
    }
    rows = conn.execute("SELECT name FROM sqlite_master WHERE type='table'").fetchall()
    existing = {row[0] for row in rows}
    missing = sorted(required_tables - existing)
    if missing:
        raise InvariantError(f"Missing required SQLite tables after boot: {missing}")


def _edge_db_schema_sanity(harness: Harness) -> None:
    assert harness.page is not None, "CDP page is not connected"
    notebooks = harness.page.evaluate('() => window.go.app.App.GetNotebooks("", "")')
    if notebooks is None or not isinstance(notebooks, list):
        raise AssertionError(f"Expected GetNotebooks to return a list, got: {notebooks!r}")


def _edge_clean_close(harness: Harness) -> None:
    code = harness.close_cleanly(timeout=10.0)
    if code != 0:
        raise InvariantError(f"Expected clean exit code 0, got {code}")
    if CRASH_LOG_PATH.exists() and CRASH_LOG_PATH.stat().st_size > 0:
        raise InvariantError(f"crash.log created during shutdown: {CRASH_LOG_PATH}")


FLOW_EDGES: list[Edge] = [
    Edge("closed", "launch", "home", _edge_launch),
    Edge("home", "focus_churn", "home", _edge_focus_churn),
    Edge("home", "anki_dialog_cancel", "home", _edge_anki_dialog_cancel),
    Edge("home", "pomodoro_mp3_dialog_cancel", "home", _edge_pomodoro_mp3_dialog_cancel),
    Edge("home", "pdf_dialog_cancel", "home", _edge_pdf_dialog_cancel, pro_only=True),
    Edge(
        "home",
        "pomodoro_folder_dialog_cancel",
        "home",
        _edge_pomodoro_folder_dialog_cancel,
        pro_only=True,
    ),
    Edge(
        "home",
        "db_schema_sanity",
        "notebook_ready",
        _edge_db_schema_sanity,
        db_check=_check_core_schema,
    ),
    Edge("any", "clean_close", "closed", _edge_clean_close),
]
