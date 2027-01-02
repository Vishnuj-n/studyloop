# Product Scope

## Core study workflows

- The Wails desktop app guides reading, quizzes, written assessments, remediation, and spaced repetition. SQLite persists the local study queue and its progress. [Study flows and queue policy](APP_FLOW.md)
- Ingestion supports standard PDF extraction, structured Markdown, and additional sources through extensions. Retrieval chunks and reading sessions have separate size settings. [Ingestion architecture](ARCHITECTURE.md) · [Database and settings](SCHEMA.md)
- The app supports multiple notebooks, optional written assessments, and dashboard balancing. [Task ordering and reading selection](APP_FLOW.md)
- Contextual help uses hybrid semantic and lexical search scoped to the requested study material. [Retrieval pipeline](RAG.md)

## Additional implemented features

| Feature | Implementation |
|---------|----------------|
| Rewards and gamification | XP, streaks, achievements, cosmetics, and study pets |
| Extensions | A uv-managed runtime for capabilities such as deep PDF extraction and importing Anki decks |
| Cloud sync and classroom collaboration | Students can sync supported study records and receive assignments through the classroom service. Teachers can review classroom progress in the web dashboard. |
| Focus tools | Pomodoro timer, study schedules, and reminders |
| Background work | Embedding indexing, optional prompt compression, and deep PDF extraction |
| MCP server | Stdio server (`cmd/studyloop-mcp`) exposing study status, books, tasks, profiles, logs, due flashcards, schedule/book updates, and optional RAG search (`search_knowledge`) |

[System architecture](ARCHITECTURE.md) · [Cloud setup and deployment](CLOUD_DASHBOARD_HANDOVER.md)

## Architecture boundaries

Study progression follows explicit queue rules and user actions. Background workers prepare data for application workflows. Classroom sync covers the records listed in the cloud contract. General-purpose social networking, full replication of local study databases, and autonomous AI scheduling are outside this scope. [API contracts](DATA_API.md)
