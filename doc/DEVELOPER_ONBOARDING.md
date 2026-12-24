# Developer Onboarding & Cloud Dashboard Handover Guide

Welcome to the **AI Tutor** codebase! This guide serves as a comprehensive starting point for new developers to set up the local environment, run the app for development, understand the underlying SQLite study queue architecture, and successfully inherit/manage the Supabase cloud dashboard.

---

## 1. Project Overview

AI Tutor is a local-first desktop application designed to guide learners through a structured study loop (Reading → Comprehension Quiz → Spaced Repetition Review). 

### Key Technical Stack:
* **Desktop Shell & Backend:** Go 1.26 + Wails v3 (`v3.2.0`)
* **Local Data & Embeddings:** SQLite + `sqlite-vec` (via `vec0` extension)
* **Frontend Apps:**
  * **Desktop Frontend:** Vue 3 (contained in `frontend/`)
  * **Teacher Cloud Dashboard:** Vue 3 + Vite (contained in `cloud-dashboard/`)
* **Spaced Repetition:** `go-fsrs/v4`
* **Local RAG Pipeline:** ONNX Runtime (`onnxruntime`) + Local INT8 Sentence Transformers model

---

## 2. Desktop App: Setup & Local Development

Follow these steps to run the core desktop client locally.

### Prerequisites
Make sure you have the following installed on your machine:
* **Go 1.26+**
* **Node.js 20+**
* **Wails v3 CLI** (`go install github.com/wailsapp/wails/v3/cmd/wails3@latest`)
* **CGO-capable compiler toolchain** (`CGO_ENABLED=1` is required for `mattn/go-sqlite3`):
  * **Windows:** MinGW-w64 (or TDM-GCC / MSYS2 GCC) on `PATH`
  * **macOS:** Xcode Command Line Tools
  * **Linux:** `build-essential`

### Step 1: Initialize Local Assets (RAG & uv)
Local capabilities require runtime dependencies (DLL/dylib/so files), the embedding model, and the `uv` package manager for Python extensions. Run the dependency sync script to download them:

* **Windows (PowerShell):**
  ```powershell
  ./scripts/windows-sync-deps.ps1
  ```
* **macOS / Linux (Shell):**
  ```bash
  ./scripts/sync-deps.sh
  ```

This script will verify your platform and download the required binary libraries (`vec0`, `onnxruntime`) and model assets into the [asset/](./asset) folder.

### Step 2: System Health Check
Run the Wails diagnostic command to ensure your developer environment is ready:
```bash
wails3 doctor
```

### Step 3: Run Development Server
Start Wails v3 in development mode (`Taskfile.yml` and `build/config.yml` automatically pass `EXTRA_TAGS=sqlite_extension` for `sqlite-vec` support and bind Vite on `127.0.0.1:9245`):
```bash
wails3 dev
```
This runs the Go backend, starts the hot-reloading Vue frontend, and launches the desktop app window.

For production builds:
* **Desktop binary:** `wails3 build`
* **Headless HTTP server mode:** `wails3 task build:server` (or `wails3 task run:server` for dev server mode)

---

## 3. SQLite Schema & Task Queue

All learning progression in the application is managed via a **deterministic queue**, backed entirely by SQLite. There are no background schedulers or hidden in-memory state machines.

Queue ordering, remediation, quiz synthesis and milestone triggers are documented in [APP_FLOW.md](APP_FLOW.md). Database definitions are documented in [SCHEMA.md](SCHEMA.md).

Review the full schema details in [SCHEMA.md](SCHEMA.md), the system design in [ARCHITECTURE.md](ARCHITECTURE.md), and module mapping in [AGENT_MAP.md](AGENT_MAP.md).

---

## 4. Cloud Sync and Dashboard Setup

The desktop app can sync classroom study data through the Go cloud server. See [Cloud Dashboard Handover](CLOUD_DASHBOARD_HANDOVER.md) for deployment and credential ownership and [DATA_API.md](DATA_API.md) for authentication and transport.

## 5. Common Verification Commands

Use these commands during onboarding to verify everything works:

* **Go Tests:** `go test ./...`
* **Mock Server Verification:** See [doc/CLOUD_SYNC_TESTING.md](./doc/CLOUD_SYNC_TESTING.md) for mock server setup (Method 1: embedded Node.js server) to test delta logs without hitting Supabase.
* **Database Inspection:** Run `sqlite3` on the client profile `.db` file in the user's local directory to manually query state if tasks become locked.
