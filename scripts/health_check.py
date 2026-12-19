#!/usr/bin/env python3
"""Read-only SQLite health check for Studyloop databases.

Scans dev_data/Studyloop.db and %APPDATA%/Studyloop/Studyloop.db (if present),
opened strictly read-only via SQLite URI mode=ro.
"""

from __future__ import annotations

import argparse
import os
import sqlite3
import sys
from pathlib import Path
from typing import Iterable


def candidate_dbs() -> list[Path]:
    repo_root = Path(__file__).resolve().parent.parent
    paths = [repo_root / "dev_data" / "Studyloop.db"]

    appdata = os.environ.get("APPDATA")
    if appdata:
        paths.append(Path(appdata) / "Studyloop" / "Studyloop.db")
    else:
        paths.append(Path.home() / "AppData" / "Roaming" / "Studyloop" / "Studyloop.db")

    return paths


def connect_readonly(db_path: Path) -> sqlite3.Connection:
    uri = f"{db_path.resolve().as_uri()}?mode=ro"
    conn = sqlite3.connect(uri, uri=True)
    conn.row_factory = sqlite3.Row
    return conn


def print_table(rows: Iterable[sqlite3.Row], headers: list[str]) -> None:
    materialized = [[str(row[h]) for h in headers] for row in rows]
    if not materialized:
        print("  (none)")
        return
    widths = [len(h) for h in headers]
    for r in materialized:
        for i, cell in enumerate(r):
            widths[i] = max(widths[i], len(cell))
    fmt = "  " + " | ".join(f"{{:<{w}}}" for w in widths)
    print(fmt.format(*headers))
    print("  " + "-+-".join("-" * w for w in widths))
    for r in materialized:
        print(fmt.format(*r))


def check_db(db_path: Path) -> int:
    print("=" * 72)
    print(f"DB: {db_path}")
    print("=" * 72)

    if not db_path.exists():
        print("  [SKIP] File not found.\n")
        return 0

    violations = 0
    conn = connect_readonly(db_path)
    try:
        cur = conn.cursor()

        # 1. Chapters with completed_readings >= 2 and fsrs_cards <= 6
        print("\n1. Chapters with completed_readings >= 2 and fsrs_cards <= 6")
        cur.execute(
            """
            SELECT
                t.id AS topic_id,
                t.title AS title,
                COALESCE(r.completed_readings, 0) AS completed_readings,
                COALESCE(c.fsrs_cards, 0) AS fsrs_cards
            FROM topics t
            LEFT JOIN (
                SELECT topic_id, COUNT(*) AS completed_readings
                FROM study_queue
                WHERE task_type = 'READING'
                  AND status = 'COMPLETED'
                  AND topic_id IS NOT NULL
                  AND topic_id != ''
                GROUP BY topic_id
            ) r ON r.topic_id = t.id
            LEFT JOIN (
                SELECT topic_id, COUNT(*) AS fsrs_cards
                FROM fsrs_cards
                GROUP BY topic_id
            ) c ON c.topic_id = t.id
            WHERE COALESCE(r.completed_readings, 0) >= 2
              AND COALESCE(c.fsrs_cards, 0) <= 6
            ORDER BY completed_readings DESC, fsrs_cards ASC
            """
        )
        rows = cur.fetchall()
        print(f"  [WARN] count={len(rows)} (heuristic — does not fail --strict)")
        print_table(rows, ["topic_id", "title", "completed_readings", "fsrs_cards"])

        # 2. Notebooks with cards / completed_readings < 3
        print("\n2. Notebooks with fsrs_cards / completed_readings < 3")
        cur.execute(
            """
            SELECT
                n.id AS notebook_id,
                n.title AS title,
                COALESCE(r.completed_readings, 0) AS completed_readings,
                COALESCE(c.fsrs_cards, 0) AS fsrs_cards,
                ROUND(CAST(COALESCE(c.fsrs_cards, 0) AS REAL) / r.completed_readings, 2) AS ratio
            FROM notebooks n
            LEFT JOIN (
                SELECT notebook_id, COUNT(*) AS completed_readings
                FROM study_queue
                WHERE task_type = 'READING'
                  AND status = 'COMPLETED'
                GROUP BY notebook_id
            ) r ON r.notebook_id = n.id
            LEFT JOIN (
                SELECT nt.notebook_id, COUNT(fc.id) AS fsrs_cards
                FROM notebook_topics nt
                JOIN fsrs_cards fc ON fc.topic_id = nt.topic_id
                GROUP BY nt.notebook_id
            ) c ON c.notebook_id = n.id
            WHERE COALESCE(r.completed_readings, 0) > 0
              AND (CAST(COALESCE(c.fsrs_cards, 0) AS REAL) / r.completed_readings) < 3.0
            ORDER BY ratio ASC
            """
        )
        rows = cur.fetchall()
        print(f"  [WARN] count={len(rows)} (heuristic — does not fail --strict)")
        print_table(rows, ["notebook_id", "title", "completed_readings", "fsrs_cards", "ratio"])

        # 3. Orphan fsrs_cards (source_chunk_id not in chunks)
        print("\n3. Orphan fsrs_cards (source_chunk_id not in chunks)")
        cur.execute(
            """
            SELECT id, topic_id, source_chunk_id
            FROM fsrs_cards
            WHERE source_chunk_id IS NOT NULL
              AND source_chunk_id != ''
              AND source_chunk_id NOT IN (SELECT id FROM chunks)
            ORDER BY topic_id, id
            """
        )
        orphan_rows = cur.fetchall()
        cur.execute(
            """
            SELECT COUNT(*) AS cnt
            FROM fsrs_cards
            WHERE source_chunk_id IS NULL OR source_chunk_id = ''
            """
        )
        null_chunk_count = cur.fetchone()["cnt"]
        violations += len(orphan_rows)
        print(f"  [ERROR] missing_chunk_ref_count={len(orphan_rows)} null_or_empty_source_chunk_id_count={null_chunk_count}")
        print_table(orphan_rows[:20], ["id", "topic_id", "source_chunk_id"])
        if len(orphan_rows) > 20:
            print(f"  ... ({len(orphan_rows) - 20} more rows omitted)")

        # 4. Impossible scores (< 0 or > 100)
        print("\n4. Impossible scores (< 0 or > 100)")
        cur.execute(
            """
            SELECT 'quiz_attempts' AS source_table, id, score
            FROM quiz_attempts
            WHERE score < 0 OR score > 100
            UNION ALL
            SELECT 'written_user_answers' AS source_table, id, score
            FROM written_user_answers
            WHERE score < 0 OR score > 100
            """
        )
        bad_scores = cur.fetchall()
        violations += len(bad_scores)
        print(f"  [ERROR] count={len(bad_scores)}")
        print_table(bad_scores, ["source_table", "id", "score"])

        # 5. Total Again ratings vs remaining pending review cards
        print("\n5. Total Again ratings vs remaining pending review cards")
        cur.execute(
            """
            SELECT COUNT(*) AS cnt
            FROM fsrs_review_log
            WHERE rating = 1
            """
        )
        again_count = cur.fetchone()["cnt"]
        cur.execute(
            """
            SELECT COUNT(*) AS cnt
            FROM review_task_cards
            WHERE status = 'pending'
            """
        )
        pending_count = cur.fetchone()["cnt"]
        print(f"  again_ratings={again_count} pending_review_cards={pending_count}")
        print()
        return violations
    finally:
        conn.close()


def main() -> int:
    parser = argparse.ArgumentParser(description="Read-only SQLite health check for Studyloop databases.")
    parser.add_argument("--strict", action="store_true", help="Exit with code 1 if any invariant violation is found.")
    args = parser.parse_args()

    total_violations = 0
    for db_path in candidate_dbs():
        total_violations += check_db(db_path)

    if args.strict and total_violations > 0:
        print(f"[STRICT] Failing with {total_violations} total violation(s).")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
