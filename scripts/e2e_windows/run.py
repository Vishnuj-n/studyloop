"""CLI runner for the Windows Studyloop.exe E2E integration test harness."""

from __future__ import annotations

import argparse
import sys
import time
from pathlib import Path

# Allow running directly as `python scripts/e2e_windows/run.py`.
SCRIPT_DIR = Path(__file__).resolve().parent
if str(SCRIPT_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPT_DIR))

from flows import FLOW_EDGES  # noqa: E402
from harness import Harness  # noqa: E402


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Run Windows E2E tests against Studyloop.exe")
    parser.add_argument(
        "--exe",
        type=Path,
        default=None,
        help="Path to Studyloop.exe (default: STUDYLOOP_EXE env var or build/bin/Studyloop.exe)",
    )
    parser.add_argument(
        "--port",
        type=int,
        default=9222,
        help="WebView2 CDP remote debugging port (default: 9222)",
    )
    parser.add_argument(
        "--keep-data",
        action="store_true",
        help="Keep existing dev_data/Studyloop.db and crash.log instead of resetting before launch",
    )
    parser.add_argument(
        "--include-pro",
        action="store_true",
        help="Include Pro-only dialog edges",
    )
    parser.add_argument(
        "--only",
        type=str,
        default="",
        help="Comma-separated edge names to run (e.g. anki_dialog_cancel,focus_churn)",
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    only_set = {name.strip() for name in args.only.split(",") if name.strip()}

    harness = Harness(exe_path=args.exe, port=args.port, keep_data=args.keep_data)
    failed = False

    try:
        for edge in FLOW_EDGES:
            is_lifecycle = edge.name in {"launch", "select_profile_if_needed", "clean_close"}
            if only_set and not is_lifecycle and edge.name not in only_set:
                print(f"SKIP  {edge.name} (filtered by --only)")
                continue
            if edge.pro_only and not args.include_pro:
                print(f"SKIP  {edge.name} (pro_only; pass --include-pro)")
                continue

            start = time.perf_counter()
            try:
                edge.action(harness)
                if edge.name != "clean_close":
                    harness.assert_invariants(edge.name, db_check=edge.db_check)
                elapsed_ms = (time.perf_counter() - start) * 1000.0
                print(f"PASS  {edge.name} ({elapsed_ms:.0f} ms) [{edge.from_state} -> {edge.to_state}]")
            except Exception as exc:
                elapsed_ms = (time.perf_counter() - start) * 1000.0
                artifacts = harness.capture_failure_artifacts(edge.name)
                print(
                    f"FAIL  {edge.name} ({elapsed_ms:.0f} ms) [{edge.from_state} -> {edge.to_state}]: "
                    f"{exc} (artifacts: {artifacts})"
                )
                failed = True
                break
    finally:
        harness.terminate()

    return 1 if failed else 0


if __name__ == "__main__":
    raise SystemExit(main())
