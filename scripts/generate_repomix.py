#!/usr/bin/env python3
"""
Hybrid Repomix context pack generator for ai-tutor.

Output layout (under repomix/):
  Overview (compressed):
    - repomix/overview/backend-compressed.xml
    - repomix/overview/frontend-compressed.xml  (no CSS/tests)
    - repomix/overview/tests-compressed.xml

  Deep-dive (uncompressed, source + tests):
    - repomix/deep-dive/00-bootstrap.xml   (bootstrap)
    - repomix/deep-dive/01-queue.xml       (queue)
    - repomix/deep-dive/02-ingestion.xml   (ingestion)
    - repomix/deep-dive/03-scheduler.xml   (scheduler)
    - repomix/deep-dive/04-rag.xml         (rag)
    - repomix/deep-dive/05-llm.xml         (llm)
    - repomix/deep-dive/06-assessment.xml  (assessment)
    - repomix/deep-dive/07-fsrs.xml        (fsrs)
    - repomix/deep-dive/08-database.xml    (database)
    - repomix/deep-dive/09-cloud.xml       (cloud)

Usage:
  python scripts/generate_repomix.py                  # default: overview
  python scripts/generate_repomix.py overview         # 3 compressed overview packs
  python scripts/generate_repomix.py module <name>    # 1 uncompressed deep-dive pack
  python scripts/generate_repomix.py module all       # all 10 uncompressed deep-dive packs
  python scripts/generate_repomix.py deep-dive        # alias for 'module all'
  python scripts/generate_repomix.py list             # list available deep-dive modules
"""

import argparse
import subprocess
import sys
from pathlib import Path

ROOT_DIR = Path(__file__).resolve().parent.parent

COMMON_IGNORES = [
    "repomix/**",
    "repomix-*.xml",
    "repomix-*.md",
    "**/repomix-output.*",
    "**/tokenizer.json",
    "**/testdata/**",
    "**/*.onnx",
    "**/*.bin",
    "**/*.safetensors",
    "**/*.pt",
    "**/*.pth",
    "asset/*.dll",
    "asset/*.onnx",
    "**/node_modules/**",
    "**/dist/**",
    "**/build/**",
    "**/coverage/**",
    "**/__pycache__/**",
    "**/.venv/**",
    "**/venv/**",
    "bin/**",
    "dev_data/**",
    "**/dev_data/**",
    "*.db",
    "*.db-shm",
    "*.db-wal",
    "*.sqlite",
    "*.sqlite3",
    "**/*.db",
    "**/.env",
    "**/.env.*",
    "unvibecode_results/**",
    "**/*.html",
    "benchmarks/**",
    ".vscode/**",
    ".kilo/**",
    ".mimocode/**",
    ".agents/**",
    ".obsidian/**",
    "*.log",
]

TEST_IGNORES = [
    "**/*_test.go",
    "main_test.go",
    "**/*.spec.js",
    "**/*.test.js",
    "**/*.spec.ts",
    "**/*.test.ts",
    "**/*.spec.jsx",
    "**/*.test.jsx",
    "**/*.spec.tsx",
    "**/*.test.tsx",
    "**/test_*.py",
    "**/*_test.py",
    "**/conftest.py",
    "**/tests/**",
    "**/__tests__/**",
]

STYLE_IGNORES = [
    "**/*.css",
    "**/*.scss",
    "**/*.sass",
    "**/*.less",
]

OVERVIEW_PACKS = [
    {
        "name": "Backend (compressed)",
        "output": "repomix/overview/backend-compressed.xml",
        "include": [
            "main.go",
            "go.mod",
            "wails.json",
            "cmd/**",
            "internal/**",
            "extensions/**",
            "cloud-dashboard/supabase/**",
        ],
        "ignore": COMMON_IGNORES + TEST_IGNORES,
        "compress": True,
    },
    {
        "name": "Frontend (compressed, no CSS/tests)",
        "output": "repomix/overview/frontend-compressed.xml",
        "include": [
            "frontend/src/**",
            "frontend/index.html",
            "frontend/package.json",
            "frontend/vite.config.js",
            "cloud-dashboard/src/**",
            "cloud-dashboard/package.json",
            "cloud-dashboard/vite.config.js",
        ],
        "ignore": COMMON_IGNORES + TEST_IGNORES + STYLE_IGNORES,
        "compress": True,
    },
    {
        "name": "Tests (compressed)",
        "output": "repomix/overview/tests-compressed.xml",
        "include": [
            "**/*_test.go",
            "main_test.go",
            "**/*.spec.js",
            "**/*.test.js",
            "**/*.spec.ts",
            "**/*.test.ts",
            "**/test_*.py",
            "**/*_test.py",
            "**/tests/**",
            "**/__tests__/**",
        ],
        "ignore": COMMON_IGNORES,
        "compress": True,
    },
]

DEEP_DIVE_MODULES = {
    "bootstrap": {
        "name": "Deep-dive: Bootstrap, Startup & Dependency Injection",
        "description": "Wails entrypoint, App lifecycle/DI, runtime boot, asset manager, store & core service wiring",
        "output": "repomix/deep-dive/00-bootstrap.xml",
        "include": [
            "main.go",
            "main_test.go",
            "go.mod",
            "wails.json",
            "internal/app/app.go",
            "internal/app/app_constants.go",
            "internal/app/app_dialogs.go",
            "internal/app/app_dialogs_test.go",
            "internal/app/app_notifications.go",
            "internal/app/app_notifications_test.go",
            "internal/app/app_settings.go",
            "internal/app/app_settings_test.go",
            "internal/app/app_update.go",
            "internal/app/app_update_other.go",
            "internal/app/app_update_windows.go",
            "internal/app/app_update_test.go",
            "internal/app/app_test.go",
            "internal/runtime/boot.go",
            "internal/runtime/boot_test.go",
            "internal/runtime/asset_manager.go",
            "internal/runtime/asset_manager_test.go",
            "internal/utils/file.go",
            "internal/utils/hash.go",
            "internal/utils/hash_test.go",
            "internal/utils/logging.go",
            "internal/utils/logging_test.go",
            "internal/db/store.go",
            "internal/db/store_integration_test.go",
            "internal/study/service.go",
            "internal/study/service_test.go",
            "internal/scheduler/service.go",
            "internal/scheduler/service_test.go",
            "frontend/src/composables/useSettings.spec.js",
            "frontend/src/composables/useToast.spec.js",
        ],
        "ignore": COMMON_IGNORES + STYLE_IGNORES,
        "compress": False,
    },
    "queue": {
        "name": "Deep-dive: Study Queue & Milestones",
        "description": "Study queue transitions, milestones, reading logs, loop invariants, and queue repositories",
        "output": "repomix/deep-dive/01-queue.xml",
        "include": [
            "internal/study/queue_transition.go",
            "internal/study/milestone.go",
            "internal/study/milestone_test.go",
            "internal/study/rewards.go",
            "internal/study/rewards_test.go",
            "internal/study/service.go",
            "internal/study/service_test.go",
            "internal/study/loop_invariant_test.go",
            "internal/study/scoring_integrity_test.go",
            "internal/db/study_queue_repo.go",
            "internal/db/study_queue_repo_test.go",
            "internal/db/study_queue_queries.go",
            "internal/db/study_queue_milestones.go",
            "internal/db/study_queue_reading_logs.go",
            "internal/app/app_study.go",
            "internal/app/app_study_reading.go",
            "internal/retrieval/queue.go",
            "frontend/src/components/TaskCard.vue",
            "frontend/src/components/FocusHeroCard.vue",
            "frontend/src/components/MilestoneCelebrationModal.vue",
            "frontend/src/components/MilestoneNoteReviewModal.vue",
            "frontend/src/components/MilestoneNoteReviewModal.spec.js",
            "frontend/src/pages/Dashboard.vue",
            "frontend/src/pages/Dashboard.spec.js",
        ],
        "ignore": COMMON_IGNORES + STYLE_IGNORES,
        "compress": False,
    },
    "ingestion": {
        "name": "Deep-dive: Notebook & Content Ingestion",
        "description": "PDF/Markdown/YouTube/Anki ingestion, extensions manager/runner, and notebook upload endpoints",
        "output": "repomix/deep-dive/02-ingestion.xml",
        "include": [
            "internal/notebook/**",
            "internal/extension/**",
            "internal/filepicker/**",
            "internal/app/app_dialogs.go",
            "internal/app/app_dialogs_test.go",
            "internal/app/notebook_endpoints.go",
            "internal/app/notebook_endpoints_test.go",
            "internal/app/notebook_upload_test.go",
            "internal/app/app_anki.go",
            "internal/app/app_anki_test.go",
            "internal/app/app_extension.go",
            "internal/app/app_extension_test.go",
            "internal/db/notebooks_repo.go",
            "internal/db/topics_repo.go",
            "internal/db/reader_repo.go",
            "extensions/deep_pdf/**",
            "extensions/youtube/**",
            "extensions/anki_importer/**",
            "frontend/src/components/NotebookUpload.vue",
            "frontend/src/components/YoutubeImportModal.vue",
            "frontend/src/components/AnkiImportModal.vue",
            "frontend/src/pages/Notebook.vue",
            "frontend/src/pages/Notebook.spec.js",
        ],
        "ignore": COMMON_IGNORES + STYLE_IGNORES,
        "compress": False,
    },
    "scheduler": {
        "name": "Deep-dive: Study Scheduler & Pomodoro",
        "description": "Scheduler service, review sessions, pomodoro timer/audio domain, and study pace/calendar",
        "output": "repomix/deep-dive/03-scheduler.xml",
        "include": [
            "internal/scheduler/**",
            "internal/pomodoro/**",
            "internal/study/review_session.go",
            "internal/study/review_session_test.go",
            "internal/study/service.go",
            "internal/study/service_test.go",
            "internal/db/review_session_repo.go",
            "internal/app/app_pomodoro.go",
            "frontend/src/components/PomodoroWidget.vue",
            "frontend/src/components/StudyPaceModal.vue",
            "frontend/src/components/SettingsStudyBudget.vue",
            "frontend/src/services/calendarService.js",
            "frontend/src/services/calendarService.spec.js",
            "frontend/src/services/pomodoroApi.js",
        ],
        "ignore": COMMON_IGNORES + STYLE_IGNORES,
        "compress": False,
    },
    "rag": {
        "name": "Deep-dive: RAG, Embeddings & Retrieval",
        "description": "Hybrid retrieval engine, indexer, ONNX embeddings, tokenizer, vector repo, and reader AI",
        "output": "repomix/deep-dive/04-rag.xml",
        "include": [
            "internal/retrieval/**",
            "internal/embeddings/**",
            "internal/db/vector_repo.go",
            "internal/study/reader_ai.go",
            "internal/notebook/markdown_chunker.go",
            "internal/notebook/markdown_chunker_test.go",
            "frontend/src/composables/useRAG.js",
            "frontend/src/components/SettingsRagModal.vue",
            "frontend/src/components/SettingsRagRetrieval.vue",
            "frontend/src/components/ReaderChat.vue",
        ],
        "ignore": COMMON_IGNORES + STYLE_IGNORES,
        "compress": False,
    },
    "llm": {
        "name": "Deep-dive: LLM Providers, Prompts & Compression",
        "description": "LLM provider/keyring, prompt budget/studio, compression service, parsers, simplifier, and audio overview",
        "output": "repomix/deep-dive/05-llm.xml",
        "include": [
            "internal/llm/**",
            "internal/study/prompt_budget.go",
            "internal/study/prompt_budget_test.go",
            "internal/study/prompt_service.go",
            "internal/study/prompt_service_test.go",
            "internal/study/compression_service.go",
            "internal/study/compression_test.go",
            "internal/study/parsers.go",
            "internal/study/parsers_test.go",
            "internal/study/simplifier.go",
            "internal/study/simplifier_test.go",
            "internal/study/audio_overview.go",
            "internal/study/audio_overview_test.go",
            "internal/app/app_prompt_studio.go",
            "internal/app/app_compression_test.go",
            "internal/db/prompt_repo.go",
            "extensions/prompt_compressor/**",
            "extensions/audio_overview/**",
            "cmd/test-llm/**",
            "frontend/src/composables/useLLM.js",
            "frontend/src/components/SettingsAIProvider.vue",
            "frontend/src/components/SettingsPromptStudio.vue",
        ],
        "ignore": COMMON_IGNORES + STYLE_IGNORES,
        "compress": False,
    },
    "assessment": {
        "name": "Deep-dive: Assessment, Socratic & Diagnostics",
        "description": "Diagnostic, examiner/viva, Socratic rescue, Feynman, quizzes, reflection, and study notes",
        "output": "repomix/deep-dive/06-assessment.xml",
        "include": [
            "internal/study/diagnostic.go",
            "internal/study/diagnostic_test.go",
            "internal/study/examiner.go",
            "internal/study/examiner_viva_test.go",
            "internal/study/socratic.go",
            "internal/study/socratic_test.go",
            "internal/study/feynman_only_test.go",
            "internal/study/reflection.go",
            "internal/study/scoring_integrity_test.go",
            "internal/study/quiz_sync.go",
            "internal/study/quiz_sync_test.go",
            "internal/study/study_notes_service.go",
            "internal/study/study_notes_test.go",
            "internal/app/app_study_diagnostic.go",
            "internal/app/quiz_flashcard_test.go",
            "internal/app/remedial_strategy_test.go",
            "internal/app/socratic_remedial_prompt_test.go",
            "internal/app/study_workflows_integration_test.go",
            "internal/app/study_workflows_live_test.go",
            "internal/db/assessment_repo.go",
            "internal/db/assessment_repo_test.go",
            "internal/db/study_notes_repo_test.go",
            "frontend/src/pages/Quiz.vue",
            "frontend/src/pages/Quiz.spec.js",
            "frontend/src/features/quiz/QuizRemediationPanel.vue",
            "frontend/src/features/quiz/QuizRemediationPanel.spec.js",
            "frontend/src/pages/WrittenAssessment.vue",
            "frontend/src/pages/Socratic.vue",
            "frontend/src/pages/SocraticRescue.vue",
            "frontend/src/pages/SocraticRescue.spec.js",
        ],
        "ignore": COMMON_IGNORES + STYLE_IGNORES,
        "compress": False,
    },
    "fsrs": {
        "name": "Deep-dive: FSRS & Flashcards",
        "description": "FSRS algorithm, simulation tests, flashcard service/repo, and flashcard UI",
        "output": "repomix/deep-dive/07-fsrs.xml",
        "include": [
            "internal/scheduler/fsrs.go",
            "internal/scheduler/fsrs_test.go",
            "internal/scheduler/service.go",
            "internal/scheduler/service_test.go",
            "internal/db/fsrs_simulation_test.go",
            "internal/db/flashcard_repo.go",
            "internal/db/flashcard_repo_test.go",
            "internal/db/review_session_repo.go",
            "internal/study/flashcard.go",
            "internal/study/flashcard_test.go",
            "internal/study/review_session.go",
            "internal/study/review_session_test.go",
            "internal/app/app_study_cards.go",
            "internal/app/app_study_cards_test.go",
            "frontend/src/pages/Flashcards.vue",
            "frontend/src/pages/Flashcards.spec.js",
            "frontend/src/components/ReviewHeroCard.vue",
            "frontend/src/components/ForecastChart.vue",
        ],
        "ignore": COMMON_IGNORES + STYLE_IGNORES,
        "compress": False,
    },
    "database": {
        "name": "Deep-dive: SQLite Database & Models",
        "description": "All SQLite repositories, schema, migrations, transactions, backups, and domain models",
        "output": "repomix/deep-dive/08-database.xml",
        "include": [
            "internal/db/**",
            "internal/models/**",
        ],
        "ignore": COMMON_IGNORES,
        "compress": False,
    },
    "cloud": {
        "name": "Deep-dive: Cloud Server, Sync, Telemetry & Dashboard",
        "description": "Cloud server, MCP server, Supabase schemas, cloud dashboard, sync, auth, and telemetry",
        "output": "repomix/deep-dive/09-cloud.xml",
        "include": [
            "cmd/cloud-server/**",
            "cmd/studyloop-mcp/**",
            "cloud-dashboard/src/**",
            "cloud-dashboard/supabase/**",
            "cloud-dashboard/SCHEMA.md",
            "cloud-dashboard/package.json",
            "cloud-dashboard/vite.config.js",
            "internal/study/sync.go",
            "internal/study/sync_test.go",
            "internal/telemetry/**",
            "internal/app/app_observability.go",
            "internal/db/diagnostics_repo.go",
            "internal/db/diagnostics_repo_test.go",
            "frontend/src/features/observability/**",
            "frontend/src/services/appApi.js",
            "frontend/src/services/appApi.spec.js",
            "internal/app/app_auth.go",
            "internal/app/app_auth_test.go",
            "frontend/src/composables/useAuth.js",
            "frontend/src/services/clerkAuth.js",
            "frontend/src/components/SettingsAccount.vue",
        ],
        "ignore": COMMON_IGNORES + STYLE_IGNORES,
        "compress": False,
    },
}


def run_pack(pack: dict) -> bool:
    out_path = ROOT_DIR / pack["output"]
    out_path.parent.mkdir(parents=True, exist_ok=True)

    cmd = ["repomix", "--output", pack["output"]]
    if pack.get("compress"):
        cmd.append("--compress")
    if pack.get("include"):
        cmd.extend(["--include", ",".join(pack["include"])])
    if pack.get("ignore"):
        cmd.extend(["--ignore", ",".join(pack["ignore"])])

    print(f"\n=== Generating {pack['name']} -> {pack['output']} ===")
    result = subprocess.run(cmd, cwd=ROOT_DIR, shell=True)
    if result.returncode != 0:
        print(f"ERROR: Failed to generate {pack['output']}", file=sys.stderr)
        return False

    if out_path.exists():
        print(f"Created {pack['output']} ({out_path.stat().st_size:,} bytes)")
    return True


def clean_stale_root_packs() -> None:
    for pattern in ("repomix-*.xml", "repomix-*.md"):
        for old_file in ROOT_DIR.glob(pattern):
            old_file.unlink()
            print(f"Removed stale {old_file.name}")


def cmd_overview() -> int:
    clean_stale_root_packs()
    for pack in OVERVIEW_PACKS:
        if not run_pack(pack):
            return 1
    print("\nAll overview repomix packs generated successfully.")
    return 0


def cmd_module(target: str) -> int:
    if target == "all":
        for key, pack in DEEP_DIVE_MODULES.items():
            if not run_pack(pack):
                return 1
        print("\nAll deep-dive repomix packs generated successfully.")
        return 0

    pack = DEEP_DIVE_MODULES.get(target)
    if pack is None:
        available = ", ".join(DEEP_DIVE_MODULES.keys())
        print(
            f"ERROR: Unknown module '{target}'. Available modules: {available}, all",
            file=sys.stderr,
        )
        return 2

    if not run_pack(pack):
        return 1
    print(f"\nDeep-dive pack '{target}' generated successfully.")
    return 0


def cmd_list() -> int:
    print("Available deep-dive modules (uncompressed, source + tests):")
    for key, pack in DEEP_DIVE_MODULES.items():
        print(f"  {key:<12} -> {pack['output']}  ({pack['description']})")
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Generate hybrid Repomix overview and deep-dive context packs for ai-tutor."
    )
    subparsers = parser.add_subparsers(dest="command")

    subparsers.add_parser(
        "overview",
        help="Generate the 3 compressed overview packs (default when no args).",
    )

    mod_parser = subparsers.add_parser(
        "module",
        help="Generate an uncompressed deep-dive pack for a module (or 'all').",
    )
    mod_parser.add_argument(
        "name",
        help=f"Module name ({', '.join(DEEP_DIVE_MODULES.keys())}, or 'all')",
    )

    subparsers.add_parser(
        "deep-dive",
        help="Alias for 'module all' (generate all 10 uncompressed deep-dive packs).",
    )

    subparsers.add_parser(
        "list",
        help="List available deep-dive module names and descriptions.",
    )
    return parser


def main() -> int:
    parser = build_parser()
    args = parser.parse_args()

    if args.command is None or args.command == "overview":
        return cmd_overview()
    if args.command == "module":
        return cmd_module(args.name)
    if args.command == "deep-dive":
        return cmd_module("all")
    if args.command == "list":
        return cmd_list()

    parser.print_help()
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
