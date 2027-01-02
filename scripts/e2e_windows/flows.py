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


WAILS_APP_FQN_PREFIX = "ai-tutor/internal/app.App."


def _invoke_async_binding(harness: Harness, method_name: str, *args: Any) -> None:
    """Trigger a Wails v3 Go binding without blocking Playwright on native modal dialogs."""
    assert harness.page is not None, "CDP page is not connected"
    fqn = method_name if "." in method_name else f"{WAILS_APP_FQN_PREFIX}{method_name}"
    harness.page.evaluate(
        """({ methodName, args }) => {
            window.__e2eBindingResult = { done: false, value: null, error: null };
            const callId = "e2e-" + Date.now() + "-" + Math.random().toString(36).slice(2, 10);
            const url = window.location.origin + "/wails/runtime";
            const headers = {
                "Content-Type": "application/json",
                "x-wails-client-id": callId,
            };
            const body = JSON.stringify({
                object: 0,
                method: 0,
                args: {
                    "call-id": callId,
                    methodName,
                    args,
                },
            });
            fetch(url, { method: "POST", headers, body })
                .then(async (resp) => {
                    const ct = resp.headers.get("Content-Type") || "";
                    const payload = ct.includes("application/json")
                        ? await resp.json()
                        : await resp.text();
                    if (!resp.ok) {
                        const msg = payload && typeof payload === "object" && payload.message
                            ? payload.message
                            : String(payload);
                        window.__e2eBindingResult = { done: true, value: null, error: msg };
                        return;
                    }
                    window.__e2eBindingResult = { done: true, value: payload, error: null };
                })
                .catch((err) => {
                    window.__e2eBindingResult = { done: true, value: null, error: String(err) };
                });
        }""",
        {"methodName": fqn, "args": list(args)},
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


def _invoke_binding(harness: Harness, method_name: str, *args: Any, timeout: float = 10.0) -> Any:
    _invoke_async_binding(harness, method_name, *args)
    res = _await_binding_result(harness, timeout=timeout)
    if res.get("error"):
        raise AssertionError(f"{method_name} returned error: {res['error']}")
    return res.get("value")


def _edge_launch(harness: Harness) -> None:
    harness.launch()


def _edge_select_profile_if_needed(harness: Harness) -> None:
    """If the startup profile chooser (/select-profile) is shown, select a profile."""
    assert harness.page is not None, "CDP page is not connected"
    harness.page.wait_for_function(
        """() => {
            const hash = window.location.hash || '';
            return (
                hash.startsWith('#/select-profile') ||
                hash.startsWith('#/onboarding') ||
                sessionStorage.getItem('studyloop_profile_picker_shown') === 'true'
            );
        }""",
        timeout=10_000,
    )

    current_hash = harness.page.evaluate("() => window.location.hash || ''")
    if not current_hash.startswith("#/select-profile"):
        return

    card_selector = ".profile-picker-card.is-active"
    if harness.page.locator(card_selector).count() == 0:
        card_selector = ".profile-picker-card:not(.add-profile-card)"

    card = harness.page.locator(card_selector).first
    card.wait_for(state="visible", timeout=5_000)
    card.click()
    harness.page.wait_for_function(
        "() => !(window.location.hash || '').startsWith('#/select-profile')",
        timeout=10_000,
    )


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
    notebooks = _invoke_binding(harness, "GetNotebooks", "", "")
    if notebooks is None or not isinstance(notebooks, list):
        raise AssertionError(f"Expected GetNotebooks to return a list, got: {notebooks!r}")


_E2E_PROFILE_NAME = "E2E Roundtrip Profile"
_E2E_PROFILE_UPDATED_NAME = "E2E Roundtrip Updated"


def _check_no_e2e_profile_leftover(conn: sqlite3.Connection) -> None:
    row = conn.execute(
        "SELECT COUNT(*) FROM study_profiles WHERE name IN (?, ?)",
        (_E2E_PROFILE_NAME, _E2E_PROFILE_UPDATED_NAME),
    ).fetchone()
    if row is None or row[0] != 0:
        raise InvariantError(f"Expected 0 leftover E2E profiles in study_profiles, found: {row!r}")


def _edge_profile_db_roundtrip(harness: Harness) -> None:
    """Verify non-LLM Create -> Read -> Update -> Delete round-trip over Wails bindings + SQLite."""
    settings_resp = _invoke_binding(harness, "GetUserSettings")
    if not isinstance(settings_resp, dict) or settings_resp.get("error"):
        raise AssertionError(f"GetUserSettings failed: {settings_resp!r}")
    prev_active_id = settings_resp.get("active_profile_id") or ""

    created = _invoke_binding(harness, "CreateProfile", _E2E_PROFILE_NAME, "2027-12-31")
    if not isinstance(created, dict) or not created.get("ok"):
        raise AssertionError(f"CreateProfile failed: {created!r}")
    profile = created.get("profile")
    if not isinstance(profile, dict) or not profile.get("id"):
        raise AssertionError(f"CreateProfile missing profile.id: {created!r}")
    profile_id = profile["id"]

    try:
        # Confirm row is actually persisted in SQLite.
        from harness import DB_PATH

        uri = f"file:{DB_PATH.as_posix()}?mode=ro"
        conn = sqlite3.connect(uri, uri=True, timeout=5.0)
        try:
            row = conn.execute(
                "SELECT name FROM study_profiles WHERE id = ?",
                (profile_id,),
            ).fetchone()
        finally:
            conn.close()
        if not row or row[0] != _E2E_PROFILE_NAME:
            raise InvariantError(f"Created profile not found in SQLite: {row!r}")

        updated = _invoke_binding(
            harness, "UpdateProfile", profile_id, _E2E_PROFILE_UPDATED_NAME, "2028-01-15"
        )
        if not isinstance(updated, dict) or not updated.get("ok"):
            raise AssertionError(f"UpdateProfile failed: {updated!r}")

        profiles_resp = _invoke_binding(harness, "GetProfiles")
        if not isinstance(profiles_resp, dict) or profiles_resp.get("error"):
            raise AssertionError(f"GetProfiles failed: {profiles_resp!r}")
        profiles = profiles_resp.get("profiles") or []
        matching = [p for p in profiles if isinstance(p, dict) and p.get("id") == profile_id]
        if not matching or matching[0].get("name") != _E2E_PROFILE_UPDATED_NAME:
            raise AssertionError(
                f"Expected updated profile {_E2E_PROFILE_UPDATED_NAME!r} in GetProfiles, got: {matching!r}"
            )
    finally:
        deleted = _invoke_binding(harness, "DeleteProfile", profile_id)
        if not isinstance(deleted, dict) or not deleted.get("ok"):
            raise AssertionError(f"DeleteProfile cleanup failed: {deleted!r}")
        if not prev_active_id:
            _invoke_binding(harness, "SetActiveProfileID", "")


def _edge_clean_close(harness: Harness) -> None:
    code = harness.close_cleanly(timeout=10.0)
    if code != 0:
        raise InvariantError(f"Expected clean exit code 0, got {code}")
    if CRASH_LOG_PATH.exists() and CRASH_LOG_PATH.stat().st_size > 0:
        raise InvariantError(f"crash.log created during shutdown: {CRASH_LOG_PATH}")


FLOW_EDGES: list[Edge] = [
    Edge("closed", "launch", "launched", _edge_launch),
    Edge("launched", "select_profile_if_needed", "home", _edge_select_profile_if_needed),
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
    Edge(
        "notebook_ready",
        "profile_db_roundtrip",
        "notebook_ready",
        _edge_profile_db_roundtrip,
        db_check=_check_no_e2e_profile_leftover,
    ),
    Edge("any", "clean_close", "closed", _edge_clean_close),
]
