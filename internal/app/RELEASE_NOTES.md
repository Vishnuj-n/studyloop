## ✨ Features

- **Create Study Notes without Overwrites**  
  You can now add new study notes while keeping existing ones intact. The UI now highlights successful actions and warnings with distinct theming.

- **Studyloop MCP Server (read‑only)**
  - A new standalone **`studyloop-mcp`** server is shipped with the app, exposing study state, library metadata, and logs via a simple CLI/API.
  - Built‑in tools include:
    - `get_study_status` – snapshot of streak, XP, due flashcards, etc.  
    - `list_books` – view all notebooks/books and their metadata.  
    - `list_tasks` & `list_profiles` – discover tasks and user profiles (sensitive data excluded).  
    - `get_study_logs` – retrieve recent reading and quiz logs with date filters.  
    - `search_knowledge` – semantic RAG search (available when RAG is enabled).  

- **Hybrid Context Pack Generation**  
  The new `generate_repomix` script lets power users create hybrid context packs for advanced study workflows.

- **New Recall Modes & Flashcard Management**  
  Additional recall modes give you more flexibility in spaced‑repetition practice, and flashcard handling has been refined for smoother review sessions.

## 🚀 Improvements

- **Robust Error Handling & Telemetry** – Enhanced logging throughout the app makes crashes easier to diagnose and improves overall stability.  
- **Task Flow Simplification** – The obsolete “examiner” task type has been removed, streamlining the task list you see.  
- **Database Concurrency** – Switched to WAL journal mode, delivering better performance when multiple operations run simultaneously.  
- **UI Theming** – New CSS variables for success and warning states give a clearer visual feedback.  
- **Build Process** – MCP server is now compiled automatically before the Wails UI build, ensuring a smoother installation experience.  
- **Performance Tweaks** – Optimized internal map initialization for faster data handling.

## 🐛 Bug Fixes & Issue Resolutions

- Fixed a bug that could overwrite existing study notes during creation.  
- Added a recovery mechanism that automatically clears tasks left in **RESERVED** status after an unexpected exit.  
- Resolved schema normalization issues that affected MCP client compatibility.  
- Patched edge‑case errors in the new study tools (status, books, logs, knowledge search).  
- Corrected map initialization logic to prevent unnecessary memory overhead.

---

*Thanks for using Studyloop!*
